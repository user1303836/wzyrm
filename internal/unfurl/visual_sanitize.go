package unfurl

import (
	"net"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"github.com/user1303836/wzyrm/internal/db"
)

var visualDataAttr = regexp.MustCompile(`^(?:aria|data)-[a-z0-9][-a-z0-9_.:]{0,80}$`)

func visualSafeID(id string) bool {
	if len(id) > 128 || !svgID.MatchString(id) {
		return false
	}
	key := strings.ToLower(id)
	if strings.HasPrefix(key, "wzyrm-") || strings.HasPrefix(key, "__") {
		return false
	}
	switch key {
	case "window", "self", "parent", "top", "opener", "frames", "frameelement", "name", "document", "location", "history", "navigator", "origin", "cookie", "defaultview", "documentelement", "body", "head", "forms", "images", "scripts", "stylesheets", "anchors", "links", "prototype", "constructor", "attributes", "children", "queryselector", "queryselectorall", "getelementbyid", "getelementsbytagname", "createelement", "createelementns", "createtextnode", "appendchild", "insertbefore", "replacechildren", "innerhtml", "outerhtml", "textcontent", "getcomputedstyle", "addeventlistener", "removeeventlistener",
		"embeds", "plugins", "all", "domain", "referrer", "title", "implementation", "firstchild", "lastchild", "parentnode", "ownerdocument", "style", "classlist", "dataset", "removechild", "setattribute", "removeattribute", "getelementsbyclassname", "getelementsbyname", "importnode", "adoptnode":
		return false
	}
	return true
}

type visualContent struct {
	html   string
	text   string
	draws  bool
	assets map[string]visualAsset
	inline []InlineAsset
}

type visualSanitizer struct {
	base                    *url.URL
	skip                    map[*html.Node]bool
	nodes, size, imageBytes int
	compiler                svgCompiler
	assetKeys               map[string]string
	content                 visualContent
}

// Rebuild from allowlisted nodes. The SVG reference budget also covers
// references between separate SVGs within the same isolated document.
func sanitizeVisual(root *html.Node, skip map[*html.Node]bool, legend *html.Node, base *url.URL) (visualContent, error) {
	s := visualSanitizer{base: base, skip: skip, assetKeys: make(map[string]string)}
	s.compiler.ids = make(map[string]*svgElement)
	s.content.assets = make(map[string]visualAsset)
	tree, err := s.build(root, "", 0)
	if err != nil {
		return visualContent{}, err
	}
	if tree == nil {
		return visualContent{}, errSVGEmpty
	}
	if legend != nil {
		key, err := s.build(legend, "", 1)
		if err != nil {
			return visualContent{}, err
		}
		if key != nil {
			tree = &svgElement{tag: "div", children: []*svgElement{tree, key}}
		}
	}
	if err := s.compiler.references(tree); err != nil {
		return visualContent{}, err
	}
	var buf, plain strings.Builder
	if err := html.Render(&buf, visualDOM(tree, "", &plain)); err != nil {
		return visualContent{}, err
	}
	if buf.Len() > maxInlineSVGBytes {
		return visualContent{}, errSVGTooLarge
	}
	s.content.html = buf.String()
	s.content.text = strings.Join(strings.Fields(plain.String()), " ")
	s.content.draws = visualDraws(tree)
	return s.content, nil
}

// A script-only SVG, an external use, or a definitions block can leave
// a valid but empty tree after sanitization. Never issue a blank SVG slot.
func visualDraws(el *svgElement) bool {
	switch el.tag {
	case "defs", "symbol", "clipPath", "pattern", "marker", "mask", "title", "desc":
		return false
	case "rect", "line", "circle", "ellipse", "image", "use":
		return true
	case "path":
		return el.attrs["d"] != "" || el.attrs["class"] != "" || el.attrs["style"] != ""
	case "polygon", "polyline":
		return el.attrs["points"] != ""
	}
	for _, child := range el.children {
		if svgIsText(el.tag) && strings.TrimSpace(child.text) != "" || visualDraws(child) {
			return true
		}
	}
	return false
}

func visualDOM(el *svgElement, ns string, text *strings.Builder) *html.Node {
	if el.tag == "" {
		text.WriteString(el.text)
		text.WriteByte(' ')
		return &html.Node{Type: html.TextNode, Data: el.text}
	}
	if el.tag == "svg" || el.tag == "math" {
		ns = el.tag
	}
	node := &html.Node{Type: html.ElementNode, Data: el.tag, DataAtom: atom.Lookup([]byte(el.tag)), Namespace: ns}
	for key, value := range el.attrs {
		node.Attr = append(node.Attr, html.Attribute{Key: key, Val: value})
	}
	sort.Slice(node.Attr, func(i, j int) bool { return node.Attr[i].Key < node.Attr[j].Key })
	for _, ch := range el.children {
		node.AppendChild(visualDOM(ch, ns, text))
	}
	return node
}

func visualTag(n *html.Node) string {
	switch n.Namespace {
	case "":
		switch n.Data {
		case "a", "abbr", "article", "aside", "b", "bdi", "bdo", "blockquote", "br", "button", "caption", "cite", "code", "col", "colgroup", "data", "dd", "del", "details", "dfn", "div", "dl", "dt", "em", "figcaption", "figure", "footer", "h1", "h2", "h3", "h4", "h5", "h6", "header", "hr", "i", "img", "ins", "kbd", "label", "li", "main", "mark", "meter", "ol", "output", "p", "picture", "pre", "progress", "q", "rp", "rt", "ruby", "s", "samp", "section", "small", "span", "strong", "sub", "summary", "sup", "table", "tbody", "td", "tfoot", "th", "thead", "time", "tr", "u", "ul", "var", "wbr":
			return n.Data
		}
	case "svg":
		switch n.Data {
		case "svg", "a", "g", "title", "desc", "path", "rect", "line", "polyline", "polygon", "circle", "ellipse", "text", "tspan", "textPath", "use", "image", "defs", "symbol", "linearGradient", "radialGradient", "stop", "pattern", "clipPath", "marker", "mask", "switch":
			return n.Data
		case "foreignObject":
			return "text"
		}
	case "math":
		switch n.Data {
		case "math", "menclose", "mfenced", "mfrac", "mi", "mmultiscripts", "mn", "mo", "mover", "mpadded", "mphantom", "mprescripts", "mroot", "mrow", "ms", "mspace", "msqrt", "mstyle", "msub", "msubsup", "msup", "mtable", "mtd", "mtext", "mtr", "munder", "munderover", "none", "semantics":
			return n.Data
		}
	}
	return ""
}

func visualAttrs(n *html.Node) map[string]string {
	attrs := make(map[string]string)
	for _, a := range n.Attr {
		k, v := a.Key, strings.TrimSpace(a.Val)
		if a.Namespace != "" && !(a.Namespace == "xlink" && k == "href") {
			continue
		}
		if len(k) > 96 || len(v) > 4096 && k != "style" && k != "d" && k != "points" || !utf8.ValidString(v) {
			continue
		}
		switch k {
		case "id":
			if visualSafeID(v) {
				attrs[k] = v
			}
		case "class", "lang", "dir", "role", "title", "hidden":
			attrs[k] = v
		case "style":
			if style := visualInlineStyle(v); style != "" {
				attrs[k] = style
			}
		default:
			if visualDataAttr.MatchString(k) {
				if !strings.HasPrefix(k, "data-wzyrm-") && !strings.Contains(k, "src") && !strings.Contains(k, "url") && !strings.Contains(k, "href") && len(v) <= 512 && !strings.ContainsAny(v, "<>") && !strings.Contains(v, "//") && !visualResource.MatchString(v) {
					attrs[k] = v
				}
				continue
			}
			switch n.Namespace {
			case "":
				switch k {
				case "alt", "align", "valign", "scope", "headers", "open":
					attrs[k] = v
				case "height", "width", "rowspan", "colspan", "span", "start", "high", "low", "value", "min", "max", "optimum":
					if svgLength(v) {
						attrs[k] = v
					}
				}
			case "svg":
				if svgPresentation(k) || k == "color-interpolation" || k == "overflow" || k == "marker" {
					if safe := visualCSSValue(k, v); safe != "" {
						attrs[k] = safe
					}
				} else if safe := svgGeometry(n.Data, k, v); safe != "" && (k != "href" || visualSafeID(safe[1:])) {
					attrs[k] = safe
				}
			case "math":
				switch k {
				case "display", "displaystyle", "mathcolor", "mathbackground", "mathsize", "mathvariant", "stretchy", "linethickness", "columnalign", "rowalign", "columnspacing", "rowspacing", "fence", "accent", "accentunder", "movablelimits", "separator", "scriptlevel", "width", "height", "depth", "lspace", "rspace":
					if safe := visualCSSValue(k, v); safe != "" {
						attrs[k] = safe
					}
				}
			}
		}
	}
	return attrs
}

func (s *visualSanitizer) build(n *html.Node, ns string, depth int) (*svgElement, error) {
	if n == nil || s.skip[n] {
		return nil, nil
	}
	s.nodes++
	if s.nodes > svgNodeLimit || depth > svgDepthLimit || len(n.Attr) > svgAttrLimit || s.size > maxInlineSVGBytes {
		return nil, errSVGTooLarge
	}
	if n.Type == html.TextNode {
		s.size += len(n.Data)
		return &svgElement{text: normalizeUTF8Text(n.Data)}, nil
	}
	if n.Type != html.ElementNode || ns != "" && ns != n.Namespace {
		return nil, nil
	}
	tag := visualTag(n)
	if tag == "" {
		return nil, nil
	}
	el := &svgElement{tag: tag, attrs: visualAttrs(n)}
	if tag == "use" && el.attrs["href"] == "" {
		return nil, nil
	}
	if tag == "img" || tag == "image" {
		key := s.image(n)
		if key == "" {
			return nil, nil
		}
		el.attrs["data-wzyrm-asset"] = key
	}
	for k, v := range el.attrs {
		s.size += len(k) + len(v)
	}
	if id := el.attrs["id"]; id != "" {
		if s.compiler.ids[id] != nil {
			delete(el.attrs, "id")
		} else {
			s.compiler.ids[id] = el
		}
	}
	if n.Data == "foreignObject" {
		if label := svgForeignLabel(n); label != "" {
			el.children = []*svgElement{{text: label}}
		}
		return el, nil
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		child, err := s.build(c, n.Namespace, depth+1)
		if err != nil {
			return nil, err
		}
		if child != nil {
			el.children = append(el.children, child)
		}
	}
	return el, nil
}

func (s *visualSanitizer) image(n *html.Node) string {
	src := visualImageSource(n, s.base)
	if src == "" || len(s.assetKeys) >= maxArticleImages {
		return ""
	}
	var asset visualAsset
	if strings.HasPrefix(strings.ToLower(src), "data:image/") {
		decoded, ok := decodeDataImageURI(src, maxInlineDataImageBytes)
		if !ok || s.imageBytes+len(decoded.Bytes) > maxTotalInlineAssetBytes {
			return ""
		}
		asset.OriginalURL = BuildReservedFigureURL(s.base, decoded.SHA256)
		asset.MimeType = decoded.MimeType
		if s.assetKeys[asset.OriginalURL] == "" {
			s.content.inline = append(s.content.inline, decoded)
			s.imageBytes += len(decoded.Bytes)
		}
	} else {
		if len(src) > 4096 || strings.HasPrefix(src, "#") {
			return ""
		}
		raw := resolveURL(s.base, src)
		u, err := url.Parse(raw)
		if err != nil || u.Hostname() == "" || u.User != nil || db.IsReservedFigureURL(raw) {
			return ""
		}
		// Do not enqueue literal local addresses. The fetcher's safe dialer
		// also validates resolved names and every redirect at request time.
		host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
		if ip := net.ParseIP(host); host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.Contains(host, "%") || ip != nil && isBlockedIP(ip) {
			return ""
		}
		asset.OriginalURL = raw
	}
	if key := s.assetKeys[asset.OriginalURL]; key != "" {
		return key
	}
	key := "asset-" + strconv.Itoa(len(s.assetKeys))
	s.assetKeys[asset.OriginalURL] = key
	s.content.assets[key] = asset
	return key
}

func visualImageSource(n *html.Node, base *url.URL) string {
	if n.Namespace == "svg" {
		return strings.TrimSpace(getAttr(n, "href"))
	}
	if n.Parent != nil && n.Parent.Data == "picture" {
		for c := n.Parent.FirstChild; c != nil && c != n; c = c.NextSibling {
			if c.Type == html.ElementNode && c.Data == "source" {
				if best := pickSrcsetURL(getAttr(c, "srcset"), base); best != "" {
					return best
				}
			}
		}
	}
	for _, k := range []string{"srcset", "data-srcset", "data-lazy-srcset"} {
		if best := pickSrcsetURL(getAttr(n, k), base); best != "" {
			return best
		}
	}
	for _, k := range []string{"data-src", "data-lazy-src", "data-original", "data-actualsrc", "data-image-src", "data-url", "src"} {
		if src := strings.TrimSpace(getAttr(n, k)); src != "" {
			return src
		}
	}
	return ""
}
