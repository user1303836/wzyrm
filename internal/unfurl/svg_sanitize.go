package unfurl

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"io"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/net/html"
)

// CompiledSVG contains only the self-contained, revalidated representation.
// FailedNote is safe to show in place of a rejected diagram.
type CompiledSVG struct {
	Bytes       []byte
	Width       int
	Height      int
	Transparent bool
	AltText     string
	SHA256      string
	FailedNote  string
}

const (
	svgNS              = "http://www.w3.org/2000/svg"
	svgXlinkNS         = "http://www.w3.org/1999/xlink"
	svgInlineLimit     = 1 << 20
	svgStandaloneLimit = 5 << 20
	svgDepthLimit      = 64
	svgNodeLimit       = 10000
	svgAttrLimit       = 128
	svgExpansionLimit  = 100000
)

var (
	errSVGInvalid   = errors.New("Invalid SVG diagram")
	errSVGTooLarge  = errors.New("SVG diagram exceeds processing limits")
	errSVGReference = errors.New("Unsafe SVG reference graph")
	errSVGEmpty     = errors.New("No supported SVG drawing content")
)

func svgFailure(err error) (CompiledSVG, error) {
	return CompiledSVG{FailedNote: err.Error()}, err
}

// SanitizeStandaloneSVG accepts one bounded XML document, never a DTD or
// external entity. The caller's byte limit applies before parsing.
func SanitizeStandaloneSVG(raw []byte, maxBytes int) (CompiledSVG, error) {
	if len(raw) > min(maxBytes, svgStandaloneLimit) {
		return svgFailure(errSVGTooLarge)
	}
	root, err := svgParseXML(raw)
	if err != nil {
		return svgFailure(err)
	}
	return svgCompile(root, nil, svgStandaloneLimit)
}

// CompileInlineSVG preserves document ancestry for selector matching. Neither
// the source tree nor the compiled stylesheet is modified.
func CompileInlineSVG(svgNode *html.Node, styles *CompiledStyleSheet) (CompiledSVG, error) {
	return svgCompile(svgNode, styles, svgInlineLimit)
}

func svgParseXML(raw []byte) (*html.Node, error) {
	d := xml.NewDecoder(bytes.NewReader(bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))))
	var root, parent *html.Node
	depth := 0
	for tokens := 0; ; tokens++ {
		if tokens > svgNodeLimit*3 {
			return nil, errSVGTooLarge
		}
		tok, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, errSVGInvalid
		}
		switch v := tok.(type) {
		case xml.Directive:
			return nil, errSVGInvalid
		case xml.ProcInst:
			if tokens != 0 || v.Target != "xml" {
				return nil, errSVGInvalid
			}
		case xml.StartElement:
			depth++
			if depth > svgDepthLimit || len(v.Attr) > svgAttrLimit {
				return nil, errSVGTooLarge
			}
			n := &html.Node{Type: html.ElementNode, Data: v.Name.Local, Namespace: v.Name.Space}
			if n.Namespace == svgNS {
				n.Namespace = "svg"
			} else if n.Namespace != "" {
				n.Namespace = "foreign"
			}
			seen := make(map[xml.Name]bool)
			for _, a := range v.Attr {
				if seen[a.Name] {
					return nil, errSVGInvalid
				}
				seen[a.Name] = true
				if a.Name.Space == "xmlns" || a.Name.Local == "xmlns" {
					continue
				}
				ns := a.Name.Space
				if ns == svgXlinkNS {
					ns = "xlink"
				} else if ns != "" {
					continue
				}
				n.Attr = append(n.Attr, html.Attribute{Namespace: ns, Key: a.Name.Local, Val: a.Value})
			}
			if parent == nil {
				if root != nil || n.Data != "svg" || n.Namespace == "foreign" {
					return nil, errSVGInvalid
				}
				root = n
			} else {
				parent.AppendChild(n)
			}
			parent = n
		case xml.CharData:
			if parent == nil {
				if len(bytes.TrimSpace(v)) != 0 {
					return nil, errSVGInvalid
				}
			} else {
				parent.AppendChild(&html.Node{Type: html.TextNode, Data: string(v)})
			}
		case xml.EndElement:
			if parent == nil {
				return nil, errSVGInvalid
			}
			parent = parent.Parent
			depth--
		}
	}
	if root == nil || depth != 0 {
		return nil, errSVGInvalid
	}
	return root, nil
}

var (
	svgDecimal    = regexp.MustCompile(`^[+-]?(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)(?:[eE][+-]?[0-9]+)?`)
	svgID         = regexp.MustCompile(`^[a-zA-Z0-9_:.-]{1,160}$`)
	svgLocalURL   = regexp.MustCompile(`(?i)^url\(\s*(?:#([a-z0-9_:.-]+)|"#([a-z0-9_:.-]+)"|'#([a-z0-9_:.-]+)')\s*\)$`)
	svgFontFamily = regexp.MustCompile(`^[\p{L}\p{N} _,'".-]{1,512}$`)
	svgAspect     = regexp.MustCompile(`^(?:none|x(?:Min|Mid|Max)Y(?:Min|Mid|Max))(?:\s+(?:meet|slice))?$`)
)

func svgNumber(s string) (float64, bool) {
	if len(s) == 0 || len(s) > 32 || svgDecimal.FindString(s) != s {
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	return v, err == nil && math.Abs(v) <= 1e7
}

func svgFormat(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

func svgLength(s string) bool {
	n := svgDecimal.FindString(s)
	if _, ok := svgNumber(n); !ok {
		return false
	}
	switch s[len(n):] {
	case "", "px", "pt", "em", "rem", "%", "ex", "cm", "mm", "in", "pc":
		return true
	}
	return false
}

func svgList(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' || r == '\n' || r == '\r' })
}

func svgEnum(value, options string) string {
	if svgHasToken(options, value) {
		return value
	}
	return ""
}

// Only literal typed values and local fragment references reach attributes.
// CSS text, escapes, arbitrary functions and URL fallbacks never pass through.
func svgSafeProperty(k, v, current string) string {
	v = strings.TrimSpace(v)
	if v == "" || len(v) > svgCSSMaxValue {
		return ""
	}
	switch k {
	case "fill", "stroke", "clip-path", "mask", "marker-start", "marker-mid", "marker-end":
		if v == "none" {
			return v
		}
		if m := svgLocalURL.FindStringSubmatch(v); m != nil {
			id := m[1] + m[2] + m[3]
			if svgID.MatchString(id) {
				return "url(#" + id + ")"
			}
		}
		if k != "fill" && k != "stroke" {
			return ""
		}
		fallthrough
	case "color", "stop-color", "background-color":
		if c, ok := svgColor(v, current, 0); ok {
			return svgColorString(c)
		}
	case "opacity", "fill-opacity", "stroke-opacity", "stop-opacity":
		if n, ok := svgNumber(strings.TrimSuffix(v, "%")); ok {
			if strings.HasSuffix(v, "%") {
				n /= 100
			}
			return svgFormat(min(1, max(0, n)))
		}
	case "stroke-miterlimit":
		if n, ok := svgNumber(v); ok && n >= 1 && n <= 1000 {
			return v
		}
	case "stroke-dasharray":
		if v == "none" {
			return v
		}
		vals := svgList(v)
		if len(vals) == 0 || len(vals) > 128 {
			return ""
		}
		for _, part := range vals {
			if !svgLength(part) || part[0] == '-' {
				return ""
			}
		}
		return v
	case "font-size", "stroke-width", "stroke-dashoffset", "letter-spacing", "word-spacing", "baseline-shift":
		if svgLength(v) {
			return v
		}
		if k == "baseline-shift" {
			return svgEnum(v, "baseline sub super")
		}
		if k == "letter-spacing" || k == "word-spacing" {
			return svgEnum(v, "normal")
		}
	case "font-family":
		if svgFontFamily.MatchString(v) {
			return v
		}
	case "font-weight":
		if n, ok := svgNumber(v); ok && n >= 1 && n <= 1000 {
			return v
		}
		return svgEnum(v, "normal bold bolder lighter")
	case "font-style":
		return svgEnum(v, "normal italic oblique")
	case "text-anchor":
		return svgEnum(v, "start middle end")
	case "fill-rule", "clip-rule":
		return svgEnum(v, "nonzero evenodd")
	case "stroke-linecap":
		return svgEnum(v, "butt round square")
	case "stroke-linejoin":
		return svgEnum(v, "miter round bevel arcs miter-clip")
	case "visibility":
		return svgEnum(v, "visible hidden collapse")
	case "display":
		return svgEnum(v, "inline block none")
	case "vector-effect":
		return svgEnum(v, "none non-scaling-stroke")
	case "dominant-baseline", "alignment-baseline":
		return svgEnum(v, "auto baseline middle central hanging alphabetic mathematical ideographic text-before-edge text-after-edge before-edge after-edge text-top text-bottom")
	case "paint-order":
		if v == "normal" {
			return v
		}
		parts := strings.Fields(v)
		if len(parts) > 3 {
			return ""
		}
		for _, p := range parts {
			if svgEnum(p, "fill stroke markers") == "" {
				return ""
			}
		}
		return strings.Join(parts, " ")
	case "text-decoration":
		return svgEnum(v, "none underline overline line-through")
	case "direction":
		return svgEnum(v, "ltr rtl")
	case "writing-mode":
		return svgEnum(v, "horizontal-tb vertical-rl vertical-lr tb lr")
	case "shape-rendering":
		return svgEnum(v, "auto optimizeSpeed crispEdges geometricPrecision")
	case "text-rendering":
		return svgEnum(v, "auto optimizeSpeed optimizeLegibility geometricPrecision")
	}
	return ""
}

func svgPath(s string, path bool) bool {
	if len(s) == 0 || len(s) > 512<<10 {
		return false
	}
	if path && s[0] != 'm' && s[0] != 'M' {
		return false
	}
	n := 0
	for s != "" {
		if strings.IndexByte(" \r\n\t,", s[0]) >= 0 {
			s = s[1:]
			continue
		}
		if path && strings.IndexByte("MmZzLlHhVvCcSsQqTtAa", s[0]) >= 0 {
			s = s[1:]
		} else {
			num := svgDecimal.FindString(s)
			if _, ok := svgNumber(num); !ok {
				return false
			}
			s = s[len(num):]
		}
		n++
		if n > 65536 {
			return false
		}
	}
	return n >= 2
}

func svgTransform(s string) bool {
	for i := 0; s != ""; i++ {
		if i >= 32 {
			return false
		}
		op, rest, ok := strings.Cut(s, "(")
		if !ok {
			return false
		}
		body, tail, ok := strings.Cut(rest, ")")
		if !ok {
			return false
		}
		args := svgList(body)
		switch strings.TrimSpace(op) {
		case "matrix":
			if len(args) != 6 {
				return false
			}
		case "scale", "translate":
			if len(args) < 1 || len(args) > 2 {
				return false
			}
		case "rotate":
			if len(args) != 1 && len(args) != 3 {
				return false
			}
		case "skewX", "skewY":
			if len(args) != 1 {
				return false
			}
		default:
			return false
		}
		for _, arg := range args {
			if _, ok := svgNumber(arg); !ok {
				return false
			}
		}
		s = strings.TrimLeft(tail, " ,\t\r\n")
	}
	return true
}

func svgGeometry(tag, k, v string) string {
	if len(v) == 0 || (len(v) > svgCSSMaxValue && k != "d" && k != "points") {
		return ""
	}
	switch k {
	case "id":
		if svgID.MatchString(v) {
			return v
		}
	case "href":
		if svgEnum(tag, "use textPath linearGradient radialGradient pattern") != "" && strings.HasPrefix(v, "#") && svgID.MatchString(v[1:]) {
			return v
		}
	case "d", "points":
		if (k == "d" && tag == "path" || k == "points" && (tag == "polygon" || tag == "polyline")) && svgPath(v, k == "d") {
			return v
		}
	case "x", "y", "dx", "dy", "rotate":
		parts := svgList(v)
		if len(parts) > 256 {
			return ""
		}
		for _, p := range parts {
			if !svgLength(p) {
				return ""
			}
		}
		return strings.Join(parts, " ")
	case "x1", "y1", "x2", "y2", "width", "height", "cx", "cy", "r", "rx", "ry", "fx", "fy", "fr", "offset", "refX", "refY",
		"markerWidth", "markerHeight", "textLength", "startOffset", "pathLength":
		if svgLength(v) {
			return v
		}
	case "orient":
		if _, ok := svgNumber(strings.TrimSuffix(v, "deg")); ok {
			return v
		}
		return svgEnum(v, "auto auto-start-reverse")
	case "lengthAdjust":
		return svgEnum(v, "spacing spacingAndGlyphs")
	case "preserveAspectRatio":
		if svgAspect.MatchString(v) {
			return v
		}
	case "viewBox":
		if _, ok := svgViewBox(v); ok {
			return v
		}
	case "transform", "patternTransform", "gradientTransform":
		if svgTransform(v) {
			return v
		}
	case "markerUnits":
		return svgEnum(v, "strokeWidth userSpaceOnUse")
	case "gradientUnits", "patternUnits", "patternContentUnits", "maskUnits", "maskContentUnits", "clipPathUnits":
		return svgEnum(v, "userSpaceOnUse objectBoundingBox")
	case "spreadMethod":
		return svgEnum(v, "pad reflect repeat")
	}
	return ""
}

func svgViewBox(raw string) ([4]float64, bool) {
	var box [4]float64
	values := svgList(raw)
	if len(values) != 4 {
		return box, false
	}
	for i, s := range values {
		n, ok := svgNumber(s)
		if !ok {
			return box, false
		}
		box[i] = n
	}
	return box, box[2] > 0 && box[3] > 0
}

func svgPixels(s string) float64 {
	v, ok := svgNumber(strings.TrimSuffix(strings.TrimSpace(s), "px"))
	if !ok {
		return 0
	}
	return v
}

func svgDimensions(n *html.Node) (box [4]float64, w, h int, err error) {
	raw := getAttr(n, "viewBox")
	box, valid := svgViewBox(raw)
	if raw != "" && !valid {
		return box, 0, 0, errSVGInvalid
	}
	width, height := svgPixels(getAttr(n, "width")), svgPixels(getAttr(n, "height"))
	if valid {
		switch {
		case width == 0 && height == 0:
			width, height = box[2], box[3]
		case width == 0:
			width = height * box[2] / box[3]
		case height == 0:
			height = width * box[3] / box[2]
		}
	} else {
		if width == 0 {
			width = 300
		}
		if height == 0 {
			height = 150
		}
		box = [4]float64{0, 0, width, height}
	}
	if !(width > 0 && height > 0 && width <= 32768 && height <= 32768 && width*height <= 64e6) {
		return box, 0, 0, errSVGTooLarge
	}
	return box, max(1, int(math.Round(width))), max(1, int(math.Round(height))), nil
}

type svgElement struct {
	tag      string
	attrs    map[string]string
	children []*svgElement
	text     string
}

func (e *svgElement) encode(enc *xml.Encoder) error {
	if e.tag == "" {
		return enc.EncodeToken(xml.CharData(e.text))
	}
	start := xml.StartElement{Name: xml.Name{Local: e.tag}}
	for _, k := range slices.Sorted(maps.Keys(e.attrs)) {
		start.Attr = append(start.Attr, xml.Attr{Name: xml.Name{Local: k}, Value: e.attrs[k]})
	}
	if err := enc.EncodeToken(start); err != nil {
		return err
	}
	for _, child := range e.children {
		if err := child.encode(enc); err != nil {
			return err
		}
	}
	return enc.EncodeToken(start.End())
}

type svgCompiler struct {
	cascade        svgCascade
	ids            map[string]*svgElement
	box            [4]float64
	remaining      int
	background     string
	light, dark    int
	drawn, covered bool
}

// Enforce limits before matching any rules, including on discarded subtrees.
func svgInspect(n *html.Node, styles *CompiledStyleSheet, limit int) ([]StyleSheetInput, error) {
	var extra []StyleSheetInput
	count := 0
	var walk func(*html.Node, int) error
	walk = func(cur *html.Node, depth int) error {
		count++
		limit -= len(cur.Data) + 2
		for _, a := range cur.Attr {
			limit -= len(a.Key) + len(a.Val) + 4
		}
		if count > svgNodeLimit || depth > svgDepthLimit || limit < 0 || len(cur.Attr) > svgAttrLimit {
			return errSVGTooLarge
		}
		if cur.Type == html.DoctypeNode {
			return errSVGInvalid
		}
		if cur.Type == html.ElementNode && cur.Data == "style" && cur.Namespace != "foreign" {
			var b strings.Builder
			for ch := cur.FirstChild; ch != nil; ch = ch.NextSibling {
				if ch.Type == html.TextNode {
					b.WriteString(ch.Data)
				}
			}
			s := strings.TrimSpace(b.String())
			media := getAttr(cur, "media")
			if s != "" && (media == "" || svgLightMedia(media)) && (styles == nil || !styles.inline[s]) {
				extra = append(extra, StyleSheetInput{CSS: s, IsInline: true})
			}
		}
		for ch := cur.FirstChild; ch != nil; ch = ch.NextSibling {
			if err := walk(ch, depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	err := walk(n, 1)
	return extra, err
}

func svgCompile(n *html.Node, styles *CompiledStyleSheet, limit int) (CompiledSVG, error) {
	if n == nil || n.Type != html.ElementNode || n.Data != "svg" || n.Namespace != "" && n.Namespace != "svg" {
		return svgFailure(errSVGInvalid)
	}
	extra, err := svgInspect(n, styles, limit)
	if err != nil {
		return svgFailure(err)
	}
	box, w, h, err := svgDimensions(n)
	if err != nil {
		return svgFailure(err)
	}
	c := svgCompiler{
		cascade: svgCascade{sheets: []*CompiledStyleSheet{styles}, budget: 2_000_000},
		ids:     make(map[string]*svgElement), box: box, remaining: limit,
	}
	if len(extra) > 0 {
		c.cascade.sheets = append(c.cascade.sheets, CompileDocumentStyles(extra))
	}
	var ancestors []*html.Node
	for p := n.Parent; p != nil && p.Type == html.ElementNode; p = p.Parent {
		if len(ancestors) >= 128 || len(p.Attr) > 256 || len(getAttr(p, "style")) > 64<<10 {
			return svgFailure(errSVGTooLarge)
		}
		ancestors = append(ancestors, p)
	}
	var st svgStyle
	for _, p := range slices.Backward(ancestors) {
		st = c.cascade.style(p, st)
	}
	root, err := c.build(n, st, "", false)
	if err != nil {
		return svgFailure(err)
	}
	if root == nil {
		return svgFailure(errSVGEmpty)
	}
	root.attrs["xmlns"] = svgNS
	root.attrs["width"] = strconv.Itoa(w)
	root.attrs["height"] = strconv.Itoa(h)
	if root.attrs["viewBox"] == "" {
		root.attrs["viewBox"] = "0 0 " + svgFormat(box[2]) + " " + svgFormat(box[3])
	}
	if err := c.references(root); err != nil {
		return svgFailure(err)
	}
	if !c.drawn {
		return svgFailure(errSVGEmpty)
	}
	if !c.covered {
		bg := c.background
		if bg == "" && c.light > 0 && c.dark == 0 {
			bg = "#16181d"
		}
		if bg != "" {
			back := &svgElement{tag: "rect", attrs: map[string]string{
				"x": svgFormat(box[0]), "y": svgFormat(box[1]), "width": svgFormat(box[2]), "height": svgFormat(box[3]),
				"fill": bg, "stroke": "none",
			}}
			root.children = append([]*svgElement{back}, root.children...)
			c.covered = true
		}
	}
	var buf bytes.Buffer
	enc := xml.NewEncoder(&buf)
	if root.encode(enc) != nil || enc.Close() != nil {
		return svgFailure(errSVGInvalid)
	}
	if buf.Len() > limit {
		return svgFailure(errSVGTooLarge)
	}
	if _, err := svgParseXML(buf.Bytes()); err != nil {
		return svgFailure(err)
	}
	hash := sha256.Sum256(buf.Bytes())
	return CompiledSVG{Bytes: buf.Bytes(), Width: w, Height: h, Transparent: !c.covered, AltText: c.alt(n, root), SHA256: hex.EncodeToString(hash[:])}, nil
}

func svgText(e *svgElement, b *strings.Builder) {
	if b.Len() >= 4096 {
		return
	}
	b.WriteString(e.text)
	for _, child := range e.children {
		svgText(child, b)
	}
	if e.tag == "text" || e.tag == "title" || e.tag == "desc" {
		b.WriteByte(' ')
	}
}

func (c *svgCompiler) alt(n *html.Node, root *svgElement) string {
	clean := func(s string) string { return limitText(strings.Join(strings.Fields(s), " "), 1024) }
	if label := clean(getAttr(n, "aria-label")); label != "" {
		return label
	}
	var b strings.Builder
	for id := range strings.FieldsSeq(getAttr(n, "aria-labelledby")) {
		if e := c.ids[id]; e != nil {
			svgText(e, &b)
			b.WriteByte(' ')
		}
		if b.Len() > 4096 {
			break
		}
	}
	if label := clean(b.String()); label != "" {
		return label
	}
	for _, tag := range []string{"title", "desc"} {
		for _, child := range root.children {
			if child.tag == tag {
				b.Reset()
				svgText(child, &b)
				if label := clean(b.String()); label != "" {
					return label
				}
			}
		}
	}
	b.Reset()
	svgText(root, &b)
	return clean(b.String())
}

func svgIsText(tag string) bool {
	return tag == "text" || tag == "tspan" || tag == "textPath" || tag == "title" || tag == "desc"
}

func svgForeignLabel(n *html.Node) string {
	var b strings.Builder
	var collect func(*html.Node)
	collect = func(node *html.Node) {
		if b.Len() >= 8192 {
			return
		}
		if node.Type == html.TextNode {
			b.WriteString(node.Data)
			return
		}
		if node.Type != html.ElementNode {
			return
		}
		switch strings.ToLower(node.Data) {
		case "script", "style", "iframe", "object", "embed", "noscript", "template", "svg", "math":
			return
		case "br", "div", "p", "li":
			b.WriteByte(' ')
		}
		for ch := node.FirstChild; ch != nil; ch = ch.NextSibling {
			collect(ch)
		}
	}
	collect(n)
	return limitText(strings.Join(strings.Fields(b.String()), " "), 4096)
}

func (c *svgCompiler) build(n *html.Node, parent svgStyle, parentTag string, hidden bool) (*svgElement, error) {
	if n.Type == html.TextNode && svgIsText(parentTag) {
		return &svgElement{text: n.Data}, nil
	}
	if n.Type != html.ElementNode || n.Namespace != "" && n.Namespace != "svg" {
		return nil, nil
	}
	tag := n.Data
	switch tag {
	case "svg", "g", "title", "desc", "path", "rect", "line", "polyline", "polygon", "circle", "ellipse", "text", "tspan", "textPath", "use":
	case "defs", "symbol", "linearGradient", "radialGradient", "stop", "pattern", "clipPath", "marker", "mask":
		hidden = true
	case "a":
		tag = "g"
		if svgIsText(parentTag) {
			tag = "tspan"
		}
	case "foreignObject":
		tag = "text"
	default:
		return nil, nil
	}
	st := c.cascade.style(n, parent)
	if c.cascade.budget <= 0 {
		return nil, errSVGTooLarge
	}
	props := st.local
	if parentTag == "" {
		props = st.props
		if bg, ok := svgColor(props["background-color"], "", 0); ok && bg.A == 255 {
			c.background = svgColorString(bg)
		}
	}
	e := &svgElement{tag: tag, attrs: make(map[string]string)}
	for k, v := range props {
		if svgPresentation(k) {
			e.attrs[k] = v
		}
	}
	for _, a := range n.Attr {
		if a.Namespace != "" && !(a.Namespace == "xlink" && a.Key == "href") {
			continue
		}
		if val := svgGeometry(tag, a.Key, strings.TrimSpace(a.Val)); val != "" {
			e.attrs[a.Key] = val
		}
	}
	if tag == "use" && e.attrs["href"] == "" {
		return nil, nil
	}
	if id := e.attrs["id"]; id != "" {
		if c.ids[id] != nil {
			return nil, errSVGReference
		}
		c.ids[id] = e
	}
	hidden = hidden || st.props["display"] == "none" || st.props["visibility"] == "hidden" || st.props["opacity"] == "0"
	if n.Data == "foreignObject" {
		label := svgForeignLabel(n)
		if label == "" {
			return nil, nil
		}
		for _, pair := range [][2]string{{"x", "width"}, {"y", "height"}} {
			e.attrs[pair[0]] = svgFormat(svgPixels(e.attrs[pair[0]]) + svgPixels(e.attrs[pair[1]])/2)
			delete(e.attrs, pair[1])
		}
		e.attrs["text-anchor"] = "middle"
		e.attrs["dominant-baseline"] = "middle"
		if st.props["color"] != "" {
			e.attrs["fill"] = st.props["color"]
		} else if st.props["fill"] == "none" {
			e.attrs["fill"] = "#000000"
		}
		e.children = []*svgElement{{text: label}}
	} else {
		for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
			child, err := c.build(ch, st, tag, hidden)
			if err != nil {
				return nil, err
			}
			if child != nil {
				e.children = append(e.children, child)
			}
		}
	}
	for k, v := range e.attrs {
		c.remaining -= len(k) + len(v) + 4
	}
	if c.remaining < 0 {
		return nil, errSVGTooLarge
	}
	if !hidden {
		c.observe(e, st.props, parentTag)
	}
	return e, nil
}

func (c *svgCompiler) observe(e *svgElement, props map[string]string, parentTag string) {
	switch e.tag {
	case "svg":
		if parentTag != "" {
			c.drawn = true
		}
		return
	case "path":
		if e.attrs["d"] == "" {
			return
		}
	case "text", "tspan", "textPath":
		if !slices.ContainsFunc(e.children, func(ch *svgElement) bool { return strings.TrimSpace(ch.text) != "" }) {
			return
		}
	case "polygon", "polyline":
		if e.attrs["points"] == "" {
			return
		}
	case "use":
		if e.attrs["href"] == "" {
			return
		}
	case "rect", "circle", "ellipse", "line":
	default:
		return
	}
	c.drawn = true
	for _, key := range []string{"fill", "stroke"} {
		paint := props[key]
		if e.attrs[key] != "" {
			paint = e.attrs[key]
		}
		if key == "fill" {
			if e.tag == "line" {
				continue
			}
			if paint == "" {
				paint = "#000000"
			}
		}
		if props[key+"-opacity"] == "0" {
			continue
		}
		col, ok := svgColor(paint, "", 0)
		if !ok || col.A == 0 {
			continue
		}
		if e.tag == "rect" && key == "fill" && parentTag == "svg" && col.A == 255 && c.covers(e, props) {
			c.covered = true
		}
		if 0.2126*float64(col.R)+0.7152*float64(col.G)+0.0722*float64(col.B) >= 180 {
			c.light++
		} else {
			c.dark++
		}
	}
}

func (c *svgCompiler) covers(e *svgElement, props map[string]string) bool {
	for _, k := range []string{"opacity", "fill-opacity"} {
		if props[k] != "" && props[k] != "1" {
			return false
		}
	}
	for _, k := range []string{"transform", "clip-path", "mask", "rx", "ry"} {
		if e.attrs[k] != "" {
			return false
		}
	}
	for i, key := range []string{"x", "y"} {
		origin := svgPixels(e.attrs[key])
		raw := e.attrs[[]string{"width", "height"}[i]]
		length := svgPixels(raw)
		if raw == "100%" {
			length = c.box[2+i]
		}
		if origin > c.box[i] || origin+length < c.box[i]+c.box[2+i] {
			return false
		}
	}
	return true
}

func svgTargetAllowed(tag, attr, target string) bool {
	switch attr {
	case "fill", "stroke":
		return svgEnum(target, "linearGradient radialGradient pattern") != ""
	case "marker-start", "marker-mid", "marker-end":
		return target == "marker"
	case "mask":
		return target == "mask"
	case "clip-path":
		return target == "clipPath"
	case "href":
		switch tag {
		case "use":
			return svgEnum(target, "svg symbol use g rect path circle line ellipse text polygon polyline") != ""
		case "textPath":
			return target == "path"
		case "pattern":
			return target == "pattern"
		case "linearGradient", "radialGradient":
			return target == "linearGradient" || target == "radialGradient"
		}
	}
	return false
}

// Include containment edges as well as references. A use of an ancestor is
// recursive, and a small acyclic use tree can still expand exponentially.
func (c *svgCompiler) references(root *svgElement) error {
	cost := make(map[*svgElement]int)
	height := make(map[*svgElement]int)
	var visit func(*svgElement, int) (int, error)
	visit = func(e *svgElement, depth int) (int, error) {
		if depth+height[e] > svgDepthLimit || cost[e] < 0 {
			return 0, errSVGReference
		}
		if cost[e] > 0 {
			return cost[e], nil
		}
		cost[e] = -1
		total := 1 + len(e.attrs["d"])/16 + len(e.attrs["points"])/16
		edges := e.children
		for _, key := range []string{"href", "fill", "stroke", "clip-path", "mask", "marker-start", "marker-mid", "marker-end"} {
			v := e.attrs[key]
			var id string
			switch {
			case key == "href" && strings.HasPrefix(v, "#"):
				id = v[1:]
			case strings.HasPrefix(v, "url(#"):
				id = v[5 : len(v)-1]
			default:
				continue
			}
			target := c.ids[id]
			if target == nil || !svgTargetAllowed(e.tag, key, target.tag) {
				if e.tag == "use" && key == "href" {
					return 0, errSVGReference
				}
				delete(e.attrs, key)
				continue
			}
			edges = append(edges, target)
		}
		for _, next := range edges {
			n, err := visit(next, depth+1)
			if err != nil {
				return 0, err
			}
			height[e] = max(height[e], 1+height[next])
			total += n
			if total > svgExpansionLimit {
				return 0, errSVGTooLarge
			}
		}
		cost[e] = total
		return total, nil
	}
	_, err := visit(root, 0)
	return err
}
