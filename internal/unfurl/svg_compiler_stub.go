package unfurl

// Temporary drop-in stub for the locked SVG/CSS compiler contract (#300).
// Remove this single file when codex-persist-arch's svg_css.go + svg_sanitize.go
// land on hillclimb/article-fidelity.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/net/html"
)

const (
	stubSVGNamespace = "http://www.w3.org/2000/svg"
	stubMaxSVGDepth  = 64
	stubMaxUseCount  = 512
)

type CompiledSVG struct {
	Bytes       []byte
	Width       int
	Height      int
	Transparent bool
	AltText     string
	SHA256      string
	FailedNote  string
}

type StyleSheetInput struct {
	CSS      string
	IsInline bool
}

type CompiledStyleSheet struct {
	Sheets []StyleSheetInput
}

func CompileDocumentStyles(sheets []StyleSheetInput) *CompiledStyleSheet {
	copied := make([]StyleSheetInput, len(sheets))
	copy(copied, sheets)
	return &CompiledStyleSheet{Sheets: copied}
}

func CompileInlineSVG(svgNode *html.Node, styles *CompiledStyleSheet) (CompiledSVG, error) {
	if svgNode == nil || svgNode.Type != html.ElementNode || !strings.EqualFold(svgNode.Data, "svg") {
		return CompiledSVG{}, errors.New("not an svg element")
	}
	alt := extractInlineSVGAlt(svgNode)
	var raw bytes.Buffer
	if err := serializeHTMLSVGNode(&raw, svgNode, 0, true); err != nil {
		return CompiledSVG{AltText: alt, FailedNote: err.Error()}, err
	}
	res, err := SanitizeStandaloneSVG(raw.Bytes(), maxInlineSVGBytes)
	if err != nil {
		res.AltText = alt
		if res.FailedNote == "" {
			res.FailedNote = err.Error()
		}
		return res, err
	}
	if res.AltText == "" {
		res.AltText = alt
	}
	return res, nil
}

var (
	stubBlockedTagSet = map[string]bool{
		"script": true, "foreignobject": true, "iframe": true, "object": true,
		"embed": true, "applet": true, "audio": true, "video": true, "canvas": true,
		"animate": true, "animatemotion": true, "animatetransform": true, "set": true,
		"handler": true, "listener": true, "image": true, "feimage": true, "style": true,
	}
	stubAllowedTagMap = map[string]string{
		"svg": "svg", "g": "g", "defs": "defs", "symbol": "symbol",
		"title": "title", "desc": "desc", "switch": "switch",
		"path": "path", "rect": "rect", "circle": "circle", "ellipse": "ellipse",
		"line": "line", "polyline": "polyline", "polygon": "polygon",
		"text": "text", "tspan": "tspan", "textpath": "textPath",
		"lineargradient": "linearGradient", "radialgradient": "radialGradient",
		"stop": "stop", "pattern": "pattern", "clippath": "clipPath",
		"mask": "mask", "marker": "marker", "use": "use",
	}
	stubCanonicalAttr = map[string]string{
		"viewbox": "viewBox", "preserveaspectratio": "preserveAspectRatio",
		"patternunits": "patternUnits", "patterntransform": "patternTransform",
		"patterncontentunits": "patternContentUnits", "gradientunits": "gradientUnits",
		"gradienttransform": "gradientTransform", "spreadmethod": "spreadMethod",
		"markerwidth": "markerWidth", "markerheight": "markerHeight",
		"markerunits": "markerUnits", "refx": "refX", "refy": "refY",
		"clippathunits": "clipPathUnits", "maskunits": "maskUnits",
		"maskcontentunits": "maskContentUnits", "textlength": "textLength",
		"lengthadjust": "lengthAdjust", "startoffset": "startOffset",
		"pathlength": "pathLength",
	}
	stubLocalIDRe   = regexp.MustCompile(`^#[A-Za-z_][A-Za-z0-9_.:-]*$`)
	stubCSSURLRe    = regexp.MustCompile(`(?i)url\(\s*['"]?([^)'"]*)['"]?\s*\)`)
	stubUnsafeCSSRe = regexp.MustCompile(`(?i)(javascript:|vbscript:|data:|expression\s*\(|@import|-moz-binding|behavior\s*:)`)
)

func SanitizeStandaloneSVG(raw []byte, maxBytes int) (CompiledSVG, error) {
	if maxBytes <= 0 {
		maxBytes = maxArticleSVGBytes
	}
	if len(raw) == 0 || len(raw) > maxBytes {
		return CompiledSVG{FailedNote: "svg_size_invalid"}, errors.New("svg size out of bounds")
	}
	lower := strings.ToLower(string(raw))
	if strings.Contains(lower, "<!entity") || (strings.Contains(lower, "<!doctype") && (strings.Contains(lower, "[") || strings.Contains(lower, "system") || strings.Contains(lower, "public"))) {
		return CompiledSVG{FailedNote: "svg_dtd_rejected"}, errors.New("svg doctype/entity rejected")
	}

	dec := xml.NewDecoder(bytes.NewReader(raw))
	dec.Strict = true
	dec.Entity = nil

	var out bytes.Buffer
	enc := xml.NewEncoder(&out)

	var (
		rootSeen        bool
		depth           int
		skipDepth       int
		tokens          int
		useCount        int
		width           int
		height          int
		vbW, vbH        int
		altTitle        strings.Builder
		inTitle         bool
		stack           []string
		opaqueBack      bool
		emittedGeometry bool
		inDefs          int
	)

	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return CompiledSVG{FailedNote: "svg_xml_invalid"}, err
		}
		tokens++
		if tokens > maxSVGXMLTokens {
			return CompiledSVG{FailedNote: "svg_token_limit"}, errors.New("svg token limit exceeded")
		}

		switch t := tok.(type) {
		case xml.Directive:
			dir := strings.ToLower(string(t))
			if strings.Contains(dir, "entity") || strings.Contains(dir, "doctype") {
				return CompiledSVG{FailedNote: "svg_directive_rejected"}, errors.New("svg directive rejected")
			}
			continue
		case xml.ProcInst:
			if strings.EqualFold(t.Target, "xml") && !rootSeen {
				continue
			}
			continue
		case xml.Comment:
			continue
		case xml.CharData:
			if depth == 0 {
				if len(bytes.TrimSpace(bytes.TrimPrefix(t, []byte("\xef\xbb\xbf")))) != 0 {
					return CompiledSVG{FailedNote: "svg_trailing_data"}, errors.New("unexpected text outside svg root")
				}
				continue
			}
			if skipDepth > 0 {
				continue
			}
			if inTitle && altTitle.Len() < 300 {
				altTitle.Write(t)
			}
			if err := enc.EncodeToken(t.Copy()); err != nil {
				return CompiledSVG{}, err
			}
		case xml.StartElement:
			depth++
			if depth > stubMaxSVGDepth {
				return CompiledSVG{FailedNote: "svg_depth_limit"}, errors.New("svg nesting too deep")
			}
			local := strings.ToLower(t.Name.Local)
			if depth == 1 {
				if rootSeen || local != "svg" || (t.Name.Space != "" && t.Name.Space != stubSVGNamespace) {
					return CompiledSVG{FailedNote: "svg_root_invalid"}, errors.New("invalid svg root element")
				}
				rootSeen = true
			}
			if skipDepth > 0 {
				skipDepth++
				continue
			}
			if local == "a" {
				local = "g"
			}
			if stubBlockedTagSet[local] {
				skipDepth = 1
				continue
			}
			canonTag, ok := stubAllowedTagMap[local]
			if !ok {
				skipDepth = 1
				continue
			}
			if canonTag == "use" {
				useCount++
				if useCount > stubMaxUseCount {
					return CompiledSVG{FailedNote: "svg_use_limit"}, errors.New("svg use limit exceeded")
				}
			}

			var cleanAttrs []xml.Attr
			var hasXMLNS bool
			var rectW, rectH string
			var rectFill string
			for _, a := range t.Attr {
				keyLower := strings.ToLower(a.Name.Local)
				if keyLower == "" || strings.HasPrefix(keyLower, "on") || keyLower == "base" {
					continue
				}
				if a.Name.Space == "xmlns" || keyLower == "xmlns" {
					if keyLower == "xmlns" && a.Name.Space == "" {
						hasXMLNS = true
						cleanAttrs = append(cleanAttrs, xml.Attr{Name: xml.Name{Local: "xmlns"}, Value: stubSVGNamespace})
					}
					continue
				}
				val := strings.TrimSpace(a.Value)
				if keyLower == "href" {
					if (canonTag == "use" || canonTag == "textPath" || canonTag == "linearGradient" || canonTag == "radialGradient" || canonTag == "pattern") && stubLocalIDRe.MatchString(val) {
						cleanAttrs = append(cleanAttrs, xml.Attr{Name: xml.Name{Local: "href"}, Value: val})
					}
					continue
				}
				if !stubSafeAttrValue(keyLower, val) {
					continue
				}
				if canonTag == "svg" && depth == 1 {
					switch keyLower {
					case "width":
						width = parseSVGLength(val)
					case "height":
						height = parseSVGLength(val)
					case "viewbox":
						_, _, vw, vh := parseSVGViewBox(val)
						if vw > 0 && vh > 0 {
							vbW, vbH = int(math.Round(vw)), int(math.Round(vh))
						}
					}
				}
				if canonTag == "rect" && depth == 2 {
					switch keyLower {
					case "width":
						rectW = val
					case "height":
						rectH = val
					case "fill":
						rectFill = val
					}
				}
				attrName := a.Name.Local
				if c, mapped := stubCanonicalAttr[keyLower]; mapped {
					attrName = c
				}
				cleanAttrs = append(cleanAttrs, xml.Attr{Name: xml.Name{Local: attrName}, Value: a.Value})
			}
			if canonTag == "svg" && depth == 1 {
				if !hasXMLNS {
					cleanAttrs = append([]xml.Attr{{Name: xml.Name{Local: "xmlns"}, Value: stubSVGNamespace}}, cleanAttrs...)
				}
				if (width <= 0 || height <= 0) && vbW > 0 && vbH > 0 {
					width, height = vbW, vbH
					cleanAttrs = ensureDimAttr(cleanAttrs, "width", strconv.Itoa(width))
					cleanAttrs = ensureDimAttr(cleanAttrs, "height", strconv.Itoa(height))
				}
			}
			if canonTag == "rect" && depth == 2 && rectFill != "" && !strings.EqualFold(rectFill, "none") && !strings.EqualFold(rectFill, "transparent") && !strings.HasPrefix(strings.ToLower(rectFill), "url(") {
				if (rectW == "100%" || (width > 0 && parseSVGLength(rectW) >= width*85/100)) &&
					(rectH == "100%" || (height > 0 && parseSVGLength(rectH) >= height*85/100)) {
					opaqueBack = true
				}
			}
			if canonTag == "defs" || canonTag == "marker" || canonTag == "pattern" || canonTag == "clipPath" || canonTag == "mask" {
				inDefs++
			}
			if inDefs == 0 {
				switch canonTag {
				case "path", "rect", "circle", "ellipse", "line", "polyline", "polygon", "text", "tspan", "use":
					emittedGeometry = true
				case "svg":
					if depth > 1 {
						emittedGeometry = true
					}
				}
			}
			if canonTag == "title" && depth == 2 {
				inTitle = true
			}
			stack = append(stack, canonTag)
			if err := enc.EncodeToken(xml.StartElement{Name: xml.Name{Local: canonTag}, Attr: cleanAttrs}); err != nil {
				return CompiledSVG{}, err
			}
		case xml.EndElement:
			depth--
			if skipDepth > 0 {
				skipDepth--
				continue
			}
			if len(stack) == 0 {
				return CompiledSVG{FailedNote: "svg_unbalanced"}, errors.New("unbalanced svg end tag")
			}
			tag := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if tag == "defs" || tag == "marker" || tag == "pattern" || tag == "clipPath" || tag == "mask" {
				if inDefs > 0 {
					inDefs--
				}
			}
			if tag == "title" {
				inTitle = false
			}
			if err := enc.EncodeToken(xml.EndElement{Name: xml.Name{Local: tag}}); err != nil {
				return CompiledSVG{}, err
			}
		}
	}

	if !rootSeen || depth != 0 || len(stack) != 0 {
		return CompiledSVG{FailedNote: "svg_unbalanced"}, errors.New("incomplete svg document")
	}
	if !emittedGeometry {
		return CompiledSVG{FailedNote: "svg_no_geometry"}, errors.New("svg has no drawable geometry")
	}
	if err := enc.Flush(); err != nil {
		return CompiledSVG{}, err
	}
	cleanBytes := out.Bytes()
	if len(cleanBytes) > maxBytes {
		return CompiledSVG{FailedNote: "svg_size_invalid"}, errors.New("sanitized svg too large")
	}
	sum := sha256.Sum256(cleanBytes)
	return CompiledSVG{
		Bytes:       cleanBytes,
		Width:       width,
		Height:      height,
		Transparent: !opaqueBack,
		AltText:     strings.Join(strings.Fields(altTitle.String()), " "),
		SHA256:      hex.EncodeToString(sum[:]),
	}, nil
}

func stubSafeAttrValue(keyLower, val string) bool {
	if stubUnsafeCSSRe.MatchString(val) {
		return false
	}
	for _, m := range stubCSSURLRe.FindAllStringSubmatch(val, -1) {
		target := strings.TrimSpace(m[1])
		if !stubLocalIDRe.MatchString(target) {
			return false
		}
	}
	return true
}

func ensureDimAttr(attrs []xml.Attr, name, val string) []xml.Attr {
	for i := range attrs {
		if strings.EqualFold(attrs[i].Name.Local, name) {
			if parseSVGLength(attrs[i].Value) <= 0 {
				attrs[i].Value = val
			}
			return attrs
		}
	}
	return append(attrs, xml.Attr{Name: xml.Name{Local: name}, Value: val})
}

func parseSVGViewBox(raw string) (minX, minY, w, h float64) {
	parts := strings.Fields(strings.ReplaceAll(raw, ",", " "))
	if len(parts) != 4 {
		return 0, 0, 0, 0
	}
	x, err1 := strconv.ParseFloat(parts[0], 64)
	y, err2 := strconv.ParseFloat(parts[1], 64)
	vw, err3 := strconv.ParseFloat(parts[2], 64)
	vh, err4 := strconv.ParseFloat(parts[3], 64)
	if err1 != nil || err2 != nil || err3 != nil || err4 != nil || vw <= 0 || vh <= 0 || vw >= 100000 || vh >= 100000 {
		return 0, 0, 0, 0
	}
	return x, y, vw, vh
}

func extractInlineSVGAlt(svg *html.Node) string {
	if label := strings.Join(strings.Fields(getAttr(svg, "aria-label")), " "); label != "" {
		return label
	}
	for c := svg.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && strings.EqualFold(c.Data, "title") {
			if txt := strings.Join(strings.Fields(collectPlainNodeText(c)), " "); txt != "" {
				return txt
			}
		}
	}
	return ""
}

func collectPlainNodeText(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(cur *html.Node) {
		if cur.Type == html.TextNode {
			b.WriteString(cur.Data)
			return
		}
		if cur.Type == html.ElementNode {
			tag := strings.ToLower(cur.Data)
			if tag == "script" || tag == "style" {
				return
			}
		}
		for c := cur.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return b.String()
}

func serializeHTMLSVGNode(buf *bytes.Buffer, n *html.Node, depth int, isRoot bool) error {
	if depth > stubMaxSVGDepth {
		return errors.New("svg nesting too deep")
	}
	switch n.Type {
	case html.TextNode:
		return xml.EscapeText(buf, []byte(n.Data))
	case html.CommentNode:
		return nil
	case html.ElementNode:
		local := strings.ToLower(n.Data)
		if local == "foreignobject" {
			txt := strings.Join(strings.Fields(collectPlainNodeText(n)), " ")
			if txt == "" {
				return nil
			}
			x, _ := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(getAttr(n, "x")), "px"), 64)
			y, _ := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(getAttr(n, "y")), "px"), 64)
			w, _ := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(getAttr(n, "width")), "px"), 64)
			h, _ := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(getAttr(n, "height")), "px"), 64)
			cx := x + w/2
			cy := y + h/2
			fmt.Fprintf(buf, `<text x="%.2f" y="%.2f" text-anchor="middle" dominant-baseline="central" font-size="13">`, cx, cy)
			_ = xml.EscapeText(buf, []byte(txt))
			buf.WriteString("</text>")
			return nil
		}
		tagName := n.Data
		if local == "a" {
			tagName = "g"
		} else if canon, ok := stubAllowedTagMap[local]; ok {
			tagName = canon
		}
		buf.WriteByte('<')
		buf.WriteString(tagName)
		hasXMLNS := false
		for _, a := range n.Attr {
			if a.Key == "" {
				continue
			}
			kLower := strings.ToLower(a.Key)
			if kLower == "xmlns" && a.Namespace == "" {
				hasXMLNS = true
			}
			if local == "a" && (kLower == "href" || kLower == "target" || kLower == "rel") {
				continue
			}
			attrKey := a.Key
			if canon, ok := stubCanonicalAttr[kLower]; ok {
				attrKey = canon
			}
			if a.Namespace == "xlink" && kLower == "href" {
				attrKey = "href"
			}
			buf.WriteByte(' ')
			buf.WriteString(attrKey)
			buf.WriteString(`="`)
			_ = xml.EscapeText(buf, []byte(a.Val))
			buf.WriteByte('"')
		}
		if isRoot && !hasXMLNS {
			buf.WriteString(` xmlns="http://www.w3.org/2000/svg"`)
		}
		buf.WriteByte('>')
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if err := serializeHTMLSVGNode(buf, c, depth+1, false); err != nil {
				return err
			}
		}
		buf.WriteString("</")
		buf.WriteString(tagName)
		buf.WriteByte('>')
	}
	return nil
}
