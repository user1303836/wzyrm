package unfurl

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/net/html"

	"github.com/user1303836/wzyrm/internal/db"
)

type visualPlan struct {
	styles       visualStyles
	units        map[*html.Node]visualUnit
	mounts       map[*html.Node]string
	skipNodes    map[*html.Node]bool
	needsBrowser bool
	anchor       string
	bundle       visualBundle
	styleAsset   InlineAsset
}

type visualUnit struct {
	caption, svg, legend *html.Node
	alt                  string
}

type visualEvidence struct {
	primary                                *html.Node
	label                                  string
	svgs, images, boxes, bars              int
	layouts, painted, controls             int
	text, staticLabel, role, legend, group bool
	prose, native, blocked, figure         bool
}

var (
	visualActionHint = regexp.MustCompile(`(?i)(?:^|[\s_-])(?:share|sharing|social|actions?|toolbar|sharebuttons|sharelinks)(?:[\s_-]|$)`)
	visualLayoutHint = regexp.MustCompile(`(?i)(?:^|;)\s*(?:display\s*:\s*(?:inline-)?(?:flex|grid)\b|grid(?:-area|-template(?:-areas|-columns|-rows)?)?\s*:)`)
	visualPaintHint  = regexp.MustCompile(`(?i)(?:^|;)\s*(?:background(?:-color|-image)?|border(?:-color)?|outline|box-shadow|fill|stroke)\s*:`)
	visualBarHint    = regexp.MustCompile(`(?i)(?:^|;)\s*(?:width|height|inline-size|block-size|flex-basis)\s*:\s*[.0-9]+%`)
)

func newVisualPlan(doc, root *html.Node, base *url.URL, sheets []StyleSheetInput, skipNodes map[*html.Node]bool) *visualPlan {
	p := &visualPlan{
		styles:    collectVisualStyles(sheets),
		units:     make(map[*html.Node]visualUnit),
		mounts:    make(map[*html.Node]string),
		skipNodes: skipNodes,
		anchor:    strings.TrimSuffix(BuildReservedFigureURL(base, ""), db.ReservedFigureFragmentPrefix),
	}
	p.inspect(root, false)
	if len(p.units) == 0 {
		return p
	}
	p.styleAsset = p.blob(db.ReservedStyleBundleFragmentPrefix, VisualStyleMIME, []byte(p.styles.css))
	p.bundle = visualBundle{
		Schema: VisualBundleSchema, StyleBlobURL: "/api/v1/blobs/" + p.styleAsset.SHA256,
		ThemeSupport: p.styles.theme, ThemeHooks: p.styles.hooks,
		HTMLAttrs: visualRootAttrs(findFirstElement(doc, "html")),
		BodyAttrs: visualRootAttrs(findFirstElement(doc, "body")),
		Capsules:  make(map[string]visualCapsule),
	}
	return p
}

func visualRootAttrs(n *html.Node) map[string]string {
	if n == nil || len(n.Attr) > svgAttrLimit {
		return map[string]string{}
	}
	attrs := visualAttrs(n)
	for k := range attrs {
		switch k {
		case "class", "id", "lang", "dir", "style":
		default:
			if !strings.HasPrefix(k, "data-") {
				delete(attrs, k)
			}
		}
	}
	return attrs
}

func visualAncestors(n *html.Node) []visualAncestor {
	out := make([]visualAncestor, 0, 8)
	for a := n.Parent; a != nil && len(out) < 16 && a.Data != "body" && a.Data != "html"; a = a.Parent {
		if a.Type != html.ElementNode {
			continue
		}
		tag := a.Data
		switch tag {
		case "div", "section", "article", "main", "aside", "figure", "span", "header", "footer":
		default:
			tag = "div"
		}
		out = append(out, visualAncestor{Tag: tag, Attrs: visualRootAttrs(a)})
	}
	slices.Reverse(out)
	return out
}

func (v visualStyles) hints(n *html.Node) (layout, paint bool) {
	style := getAttr(n, "style")
	layout, paint = visualLayoutHint.MatchString(style), visualPaintHint.MatchString(style)
	add := func(key string) {
		layout = layout || v.layout[key]
		paint = paint || v.paint[key]
	}
	for _, key := range strings.Fields(getAttr(n, "class")) {
		add("." + key)
	}
	for _, a := range n.Attr {
		if a.Key == "id" {
			add("#" + a.Val)
		}
		if strings.HasPrefix(a.Key, "data-") {
			add("[" + a.Key)
		}
	}
	return
}

func visualRole(n *html.Node) bool {
	switch strings.ToLower(strings.TrimSpace(getAttr(n, "role"))) {
	case "img", "figure", "graphics-document", "graphics-object":
		return true
	}
	return false
}

func (e *visualEvidence) include(c visualEvidence) {
	if e.primary == nil {
		e.primary = c.primary
	}
	if e.label == "" {
		e.label = c.label
	}
	e.svgs += c.svgs
	e.images += c.images
	e.boxes += c.boxes
	e.bars += c.bars
	e.layouts += c.layouts
	e.painted += c.painted
	e.controls += c.controls
	e.text = e.text || c.text
	e.staticLabel = e.staticLabel || c.staticLabel
	e.role = e.role || c.role
	e.legend = e.legend || c.legend
	e.prose = e.prose || c.prose
	e.native = e.native || c.native
	e.blocked = e.blocked || c.blocked
	e.figure = e.figure || c.figure
}

// Summarize once, bottom up. During the normal top-down article walk the
// outermost qualifying wrapper consumes its descendants as one visual.
func (p *visualPlan) inspect(n *html.Node, inFigure bool) (e visualEvidence) {
	if n.Type == html.TextNode {
		e.text = strings.TrimSpace(n.Data) != ""
		e.staticLabel = e.text && strings.ContainsFunc(n.Data, func(r rune) bool {
			return unicode.IsLetter(r) || unicode.IsNumber(r)
		})
		return
	}
	if n.Type != html.ElementNode || hasAttr(n, "hidden") || hasHiddenInlineStyle(getAttr(n, "style")) {
		return
	}
	role := visualRole(n)
	switch n.Data {
	case "button":
		e.controls = 1
		return
	case "style", "script", "template", "noscript", "nav", "header", "footer", "form", "dialog", "input", "select", "textarea":
		return
	case "svg":
		e.svgs = 1
		meaningful := isMeaningfulInlineSVG(n)
		if meaningful || role || inFigure {
			prims, labels := countSVGPrimitives(n)
			if prims == 0 && !labels && findFirstElement(n, "image") == nil {
				if meaningful || role || inFigure && !isElementVisuallyHidden(n) {
					p.mounts[n] = "svg_failed"
					e.blocked = true
				}
				return
			}
		}
		if meaningful {
			e.primary = n
			e.label = extractInlineSVGAlt(n)
			if p.styles.css != VisualStylePrefix || getAttr(n, "style") != "" {
				p.units[n] = visualUnit{svg: n, alt: e.label}
			}
		}
		return
	case "img":
		e.images = 1
		e.label = getAttr(n, "alt")
		return
	case "canvas", "iframe", "video", "audio":
		e.blocked = isVisibleUnsupportedVisual(n)
		if n.Data == "canvas" && e.blocked {
			p.mounts[n] = "canvas"
		}
		return
	case "table", "blockquote", "pre", "ul", "ol", "dl", "math", "mjx-container", "aside":
		e.native = true
	case "p", "h1", "h2", "h3", "h4", "h5", "h6":
		e.prose = true
	}
	figure := n.Data == "figure"
	if role || figure {
		e.label = getAttr(n, "aria-label")
	}
	e.role = role
	layout, paint := p.styles.hints(n)
	if layout {
		e.layouts++
	}
	if paint {
		e.painted++
	}
	var caption, previous *html.Node
	children, parts, groups, labels := 0, 0, 0, 0
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		child := p.inspect(c, inFigure || figure || role)
		if p.skipNodes[c] {
			continue
		}
		if c.Type == html.TextNode && child.text {
			previous = nil
		}
		if c.Type == html.ElementNode {
			if !figure && child.legend && previous != nil && previous.Data == "svg" && previous == e.primary {
				p.units[previous] = visualUnit{svg: previous, legend: c, alt: extractInlineSVGAlt(previous)}
			}
			previous = c
			if c.Data == "figcaption" && caption == nil && !child.legend && !child.group {
				caption = c
				continue
			}
			if c.Data != "script" && c.Data != "style" && c.Data != "template" {
				children++
			}
			switch c.Data {
			case "span", "i", "b", "small":
				labels++
				parts++
			case "div", "section", "picture", "img", "svg":
				parts++
			}
			if child.group {
				groups++
			}
		}
		e.include(child)
	}
	// Control icons and separators can look like a grid. A chart toolbar
	// can also contain static labels that need to stay with the graphic.
	hasGraphic := figure || e.figure || e.role || e.primary != nil || e.images > 0 || e.bars > 0
	if !hasGraphic && !e.blocked && !e.native {
		controlRole := strings.ToLower(strings.TrimSpace(getAttr(n, "role")))
		if n.Data == "a" || controlRole == "button" || controlRole == "link" {
			return visualEvidence{controls: 1, text: e.text}
		}
		if e.controls > 0 && !e.legend && !e.prose && e.svgs == 0 && !isSemanticRootTag(n) {
			hint := getAttr(n, "id") + " " + getAttr(n, "class") + " " + getAttr(n, "aria-label")
			if !e.staticLabel && (controlRole == "toolbar" || visualActionHint.MatchString(hint)) {
				p.skipNodes[n] = true
				return visualEvidence{}
			}
			if !e.staticLabel && e.controls >= 2 || n.Data == "span" && e.boxes == 0 {
				return visualEvidence{controls: e.controls, text: e.text, staticLabel: e.staticLabel}
			}
		}
	}
	if !e.text && children == 0 && (n.Data == "div" || n.Data == "span" || n.Data == "i" || n.Data == "b") {
		if paint || getAttr(n, "class") != "" || getAttr(n, "style") != "" {
			e.boxes++
		}
		if visualBarHint.MatchString(getAttr(n, "style")) {
			e.bars++
		}
	}
	e.group = parts >= 2 && (layout || groups >= 2 || e.layouts >= 2 || e.bars >= 2 || e.boxes >= 2)
	if isLegendContainer(n) || (labels >= 2 || n.Data == "figcaption" && parts >= 2) && e.text && (e.painted > 0 || e.boxes > 0) {
		e.legend = true
	}
	if n.Data == "figcaption" {
		return
	}
	if !e.blocked && e.images+e.svgs == 0 && !e.native && e.boxes < 2 && e.painted == 0 &&
		(isEmptyChartMount(n) || !e.text && (role || hasAttr(n, "data-chart")) && !isElementVisuallyHidden(n)) {
		p.mounts[n] = "interactive_chart"
		e.blocked = true
	}
	if e.blocked || e.figure || isSemanticRootTag(n) {
		return
	}
	if figure {
		e.figure = true
	}
	if !role && !figure && n.Data != "div" && n.Data != "section" && n.Data != "span" {
		return
	}
	if !figure && !role && (isSkippedElement(n) || e.prose || e.native) {
		return
	}
	if isKaTeXContainer(n) || isMathJaxSpan(n) || isMermaidContainer(n) || isCalloutContainer(n) {
		return
	}

	styledGroup := e.group && (e.painted > 0 || e.svgs > 0 || e.boxes >= 2 || e.bars >= 2 || e.images >= 2 || e.layouts >= 2)
	hasLayout := styledGroup || e.bars >= 2 || (e.layouts > 0 && (e.svgs > 0 || e.boxes >= 2))
	content := e.text || e.svgs > 0 || e.boxes > 0 || e.painted > 0 || e.images > 0
	capture := role && content || figure && (e.role || hasLayout || e.images >= 2 || e.legend && (e.svgs+e.images > 0))
	if !figure && !role {
		capture = styledGroup || (e.legend && (e.svgs+e.images > 0 || e.role)) || (e.images >= 2 && parts >= 2)
	}
	if figure && e.primary != nil && (p.styles.css != VisualStylePrefix || getAttr(n, "style") != "" || getAttr(e.primary, "style") != "" || children > 1) {
		capture = true
	}
	if capture {
		unit := visualUnit{caption: caption, alt: e.label}
		if e.svgs == 1 {
			unit.svg = e.primary
		}
		p.units[n] = unit
	}
	return
}

func isSemanticRootTag(n *html.Node) bool {
	return n.Data == "html" || n.Data == "body" || n.Data == "main" || n.Data == "article" || strings.EqualFold(getAttr(n, "role"), "main")
}

func (p *visualPlan) blob(prefix, mime string, data []byte) InlineAsset {
	sum := sha256.Sum256(data)
	hash := hex.EncodeToString(sum[:])
	return InlineAsset{KeyURL: p.anchor + prefix + hash, MimeType: mime, Bytes: data, SHA256: hash}
}

func (w *articleWriter) renderVisual(n *html.Node) bool {
	state := w.state
	p := state.visual
	if kind := p.mounts[n]; kind != "" {
		// A hidden ancestor or discarded sidebar never reaches this walk.
		p.needsBrowser = true
		switch kind {
		case "interactive_chart":
			w.renderChartMountOmission(n)
			return true
		case "svg_failed":
			w.emitOmission(kind, extractInlineSVGAlt(n), "")
			return true
		}
	}
	unit, ok := p.units[n]
	if !ok || w.inTableCell || w.inCaption || w.heading {
		return false
	}
	if n.Data != "svg" && isSkippedElement(n) {
		return false
	}
	cover := w.md.Len() == 0
	alt := limitText(sanitizeAltText(unit.alt), 384)
	if alt == "" {
		alt = limitText(sanitizeAltText(getAttr(n, "title")), 384)
	}
	key, plain := state.addVisual(n, unit, alt)
	w.sawVisual = true
	if key == "" {
		if unit.svg != nil {
			w.renderInlineSVG(unit.svg)
		} else {
			w.emitOmission("interactive_chart", alt, "")
		}
	} else {
		if unit.legend != nil {
			state.skipNodes[unit.legend] = true
		}
		w.block("!["+alt+"]("+state.markAsset(key)+")", plain)
	}
	if unit.caption != nil {
		w.renderFigcaption(unit.caption)
	}
	if cover {
		w.coverMD, w.coverText = w.md.Len(), w.plain.Len()
	}
	return true
}

func (s *articleState) addVisual(n *html.Node, unit visualUnit, alt string) (string, string) {
	p := s.visual
	if len(p.bundle.Capsules) >= maxInlineSVGs {
		return "", ""
	}
	if unit.caption != nil {
		s.skipNodes[unit.caption] = true
	}
	content, err := sanitizeVisual(n, s.skipNodes, unit.legend, s.base)
	if err != nil || unit.svg != nil && !content.draws {
		return "", ""
	}
	id := "cap-" + strconv.Itoa(len(p.bundle.Capsules)+1)
	key := p.anchor + db.ReservedCapsuleFragmentPrefix + id
	cap := visualCapsule{
		ID: id, Kind: "html_diagram", Alt: alt, Ancestors: visualAncestors(n),
		HTML: content.html, Assets: content.assets, HasDarkCSS: p.styles.theme == "dual" || p.styles.theme == "dark_only",
	}
	if unit.svg != nil {
		cap.Kind = "svg"
		_, cap.Width, cap.Height, _ = svgDimensions(unit.svg)
	}
	// Reserve JSON, stylesheet and image bytes before inserting any slot.
	encoded, _ := json.Marshal(cap)
	reserve := len(encoded) + len(id) + 4
	if len(p.bundle.Capsules) == 0 {
		header, _ := json.Marshal(p.bundle)
		reserve += len(header) + len(p.styleAsset.Bytes)
	}
	required := reserve
	for _, asset := range content.inline {
		if _, ok := s.assetsByHash[asset.SHA256]; !ok {
			required += len(asset.Bytes)
		}
	}
	if s.totalAssetBytes+required > maxTotalInlineAssetBytes {
		return "", ""
	}
	s.totalAssetBytes += reserve
	for _, asset := range content.inline {
		s.registerAsset(asset)
	}
	if unit.svg != nil && s.svgCount < maxInlineSVGs {
		s.svgCount++
		// A legacy Reader can still resolve this slot as a normal SVG image.
		if svg, err := CompileInlineSVG(unit.svg, s.styles); err == nil && len(svg.Bytes) > 0 && len(svg.Bytes) <= maxInlineSVGBytes && len(svg.Bytes)+s.totalAssetBytes <= maxTotalInlineAssetBytes {
			s.assets = append(s.assets, InlineAsset{KeyURL: key, MimeType: "image/svg+xml", Bytes: svg.Bytes, SHA256: svg.SHA256, Width: svg.Width, Height: svg.Height, Transparent: svg.Transparent, Alt: alt})
			s.totalAssetBytes += len(svg.Bytes)
		}
	}
	p.bundle.Capsules[id] = cap
	plain := content.text
	if alt != "" && !strings.Contains(plain, alt) {
		plain = strings.TrimSpace(alt + " " + plain)
	}
	return key, plain
}

func (p *visualPlan) finish(res *ArticleExtract) {
	res.NeedsBrowserCapture = p.needsBrowser
	if len(p.bundle.Capsules) == 0 {
		return
	}
	seen := make(map[string]bool)
	count := len(p.bundle.Capsules)
	for i := 1; i <= count; i++ {
		id := "cap-" + strconv.Itoa(i)
		if !strings.Contains(res.Markdown, db.ReservedCapsuleFragmentPrefix+id+")") {
			delete(p.bundle.Capsules, id)
			continue
		}
		assets := p.bundle.Capsules[id].Assets
		for j := 0; j < len(assets); j++ {
			asset := assets["asset-"+strconv.Itoa(j)]
			if !seen[asset.OriginalURL] && !db.IsReservedFigureURL(asset.OriginalURL) {
				res.CapsuleAssetURLs = append(res.CapsuleAssetURLs, asset.OriginalURL)
				seen[asset.OriginalURL] = true
			}
		}
	}
	if len(p.bundle.Capsules) == 0 {
		return
	}
	data, _ := json.Marshal(p.bundle)
	res.InlineAssets = append(res.InlineAssets, p.styleAsset, p.blob(db.ReservedCapsulesBundleFragmentPrefix, VisualBundleMIME, data))
	res.HasVisualCapsules = true
}
