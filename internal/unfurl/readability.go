package unfurl

import (
	"io"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/net/html"
)

const (
	minArticleChars     = 120
	maxArticleMarkdown  = 200 * 1024
	maxArticlePlainText = 150 * 1024
)

var (
	noisePattern    = regexp.MustCompile(`(?i)(^|[\s_-])(nav|navbar|sidebar|footer|header|cookie|consent|banner|modal|popup|comment|comments|share|social|promo|newsletter|subscribe|breadcrumb|breadcrumbs|menu|related|recommend|advert|ad-slot|sponsor|signup|login|paywall)([\s_-]|$)`)
	positivePattern = regexp.MustCompile(`(?i)(article|content|main|post|entry|story|prose|markdown|body-text|rich-text)`)
	langClassRe     = regexp.MustCompile(`(?i)(?:lang|language)-([a-z0-9_+-]+)`)
	multiSpaceRe    = regexp.MustCompile(`[ \t\r\f]+`)
	multiBlankRe    = regexp.MustCompile(`\n{3,}`)
)

func ExtractArticle(r io.Reader, base *url.URL) (markdown string, plainText string) {
	doc, err := html.Parse(r)
	if err != nil {
		return "", ""
	}
	return extractArticleFromNode(doc, base)
}

func extractArticleFromNode(doc *html.Node, base *url.URL) (string, string) {
	root := selectContentRoot(doc)
	if root == nil {
		return "", ""
	}

	var md strings.Builder
	var plain strings.Builder
	renderBlock(root, base, &md, &plain, 0)

	markdown := cleanMarkdown(md.String())
	plainText := cleanPlainText(plain.String())
	if len(plainText) < minArticleChars {
		return "", ""
	}
	if len(markdown) > maxArticleMarkdown {
		markdown = markdown[:maxArticleMarkdown]
	}
	if len(plainText) > maxArticlePlainText {
		plainText = plainText[:maxArticlePlainText]
	}
	return markdown, plainText
}

func selectContentRoot(doc *html.Node) *html.Node {
	var body, bestSemantic, bestScored *html.Node
	bestSemanticScore := 0.0
	bestScore := 0.0

	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			tag := strings.ToLower(n.Data)
			if isSkippedElement(n) {
				return
			}
			if tag == "body" {
				body = n
			}
			if tag == "article" || tag == "main" || strings.EqualFold(getAttr(n, "role"), "main") {
				sc := scoreNode(n)
				if sc > bestSemanticScore {
					bestSemanticScore = sc
					bestSemantic = n
				}
			}
			if tag == "div" || tag == "section" || tag == "article" || tag == "main" {
				sc := scoreNode(n)
				if sc > bestScore {
					bestScore = sc
					bestScored = n
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)

	if bestSemantic != nil && bestSemanticScore >= float64(minArticleChars) {
		return bestSemantic
	}
	if bestScored != nil && bestScore >= float64(minArticleChars) {
		return bestScored
	}
	return body
}

func scoreNode(root *html.Node) float64 {
	var totalText, linkText, pText, pCount, commas int
	var walk func(*html.Node, bool, bool)
	walk = func(n *html.Node, inLink, inParagraph bool) {
		if n.Type == html.ElementNode {
			if isSkippedElement(n) {
				return
			}
			tag := strings.ToLower(n.Data)
			if tag == "a" {
				inLink = true
			}
			if tag == "p" || tag == "pre" || tag == "blockquote" || tag == "li" {
				inParagraph = true
				if tag == "p" {
					pCount++
				}
			}
		} else if n.Type == html.TextNode {
			t := strings.TrimSpace(n.Data)
			if t != "" {
				l := len(t)
				totalText += l
				if inLink {
					linkText += l
				}
				if inParagraph {
					pText += l
					commas += strings.Count(t, ",") + strings.Count(t, ".")
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c, inLink, inParagraph)
		}
	}
	walk(root, false, false)

	if totalText == 0 {
		return 0
	}
	linkDensity := float64(linkText) / float64(totalText)
	if linkDensity > 0.55 {
		return 0
	}
	baseScore := float64(pText)
	if baseScore < float64(totalText)*0.25 {
		baseScore = float64(totalText) * 0.5
	}
	score := (baseScore + float64(pCount*25) + float64(commas*8)) * (1.0 - linkDensity)
	idClass := getAttr(root, "id") + " " + getAttr(root, "class")
	if positivePattern.MatchString(idClass) {
		score *= 1.25
	}
	return score
}

func isSkippedElement(n *html.Node) bool {
	if n.Type != html.ElementNode {
		return false
	}
	tag := strings.ToLower(n.Data)
	switch tag {
	case "script", "style", "noscript", "template", "iframe", "svg", "canvas",
		"nav", "header", "footer", "aside", "form", "button", "input", "select", "textarea", "dialog", "menu":
		return true
	}
	if strings.EqualFold(getAttr(n, "aria-hidden"), "true") || hasAttr(n, "hidden") {
		return true
	}
	role := strings.ToLower(strings.TrimSpace(getAttr(n, "role")))
	switch role {
	case "navigation", "banner", "contentinfo", "complementary", "search", "dialog", "alertdialog", "menubar", "toolbar":
		return true
	}
	if tag != "body" && tag != "html" && tag != "main" && tag != "article" {
		idClass := getAttr(n, "id") + " " + getAttr(n, "class")
		if idClass != " " && noisePattern.MatchString(idClass) && !positivePattern.MatchString(idClass) {
			return true
		}
	}
	return false
}

func hasAttr(n *html.Node, key string) bool {
	for _, a := range n.Attr {
		if strings.EqualFold(a.Key, key) {
			return true
		}
	}
	return false
}

func renderBlock(n *html.Node, base *url.URL, md, plain *strings.Builder, listDepth int) {
	if n.Type == html.ElementNode && isSkippedElement(n) {
		return
	}
	if n.Type == html.TextNode {
		t := normalizeInlineSpace(n.Data)
		if t != "" {
			md.WriteString(t)
			plain.WriteString(t)
		}
		return
	}
	if n.Type != html.ElementNode {
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			renderBlock(c, base, md, plain, listDepth)
		}
		return
	}

	tag := strings.ToLower(n.Data)
	switch tag {
	case "h1", "h2", "h3", "h4", "h5", "h6":
		level := int(tag[1] - '0')
		var imd, ip strings.Builder
		renderChildrenInline(n, base, &imd, &ip)
		txt := strings.TrimSpace(imd.String())
		ptxt := strings.TrimSpace(ip.String())
		if txt != "" {
			ensureBlankLine(md)
			md.WriteString(strings.Repeat("#", level) + " " + txt + "\n\n")
			plain.WriteString(ptxt + "\n")
		}
	case "p":
		var imd, ip strings.Builder
		renderChildrenInline(n, base, &imd, &ip)
		txt := strings.TrimSpace(imd.String())
		ptxt := strings.TrimSpace(ip.String())
		if txt != "" {
			ensureBlankLine(md)
			md.WriteString(txt + "\n\n")
			plain.WriteString(ptxt + "\n")
		}
	case "pre":
		codeText, lang := extractCodeBlock(n)
		codeText = strings.Trim(codeText, "\n")
		if strings.TrimSpace(codeText) != "" {
			ensureBlankLine(md)
			md.WriteString("```" + lang + "\n" + codeText + "\n```\n\n")
			plain.WriteString(codeText + "\n")
		}
	case "blockquote":
		var bmd, bp strings.Builder
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			renderBlock(c, base, &bmd, &bp, listDepth)
		}
		inner := strings.TrimSpace(cleanMarkdown(bmd.String()))
		if inner != "" {
			ensureBlankLine(md)
			for _, line := range strings.Split(inner, "\n") {
				if strings.TrimSpace(line) == "" {
					md.WriteString(">\n")
				} else {
					md.WriteString("> " + line + "\n")
				}
			}
			md.WriteString("\n")
			plain.WriteString(strings.TrimSpace(bp.String()) + "\n")
		}
	case "ul", "ol":
		if listDepth == 0 {
			ensureBlankLine(md)
		}
		idx := 1
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if c.Type != html.ElementNode || !strings.EqualFold(c.Data, "li") || isSkippedElement(c) {
				continue
			}
			indent := strings.Repeat("  ", listDepth)
			bullet := "- "
			if tag == "ol" {
				bullet = strconv.Itoa(idx) + ". "
				idx++
			}
			var itemMD, itemP strings.Builder
			var nested []*html.Node
			for lc := c.FirstChild; lc != nil; lc = lc.NextSibling {
				if lc.Type == html.ElementNode && (strings.EqualFold(lc.Data, "ul") || strings.EqualFold(lc.Data, "ol")) {
					nested = append(nested, lc)
					continue
				}
				renderInline(lc, base, &itemMD, &itemP)
			}
			line := strings.TrimSpace(itemMD.String())
			if line != "" {
				md.WriteString(indent + bullet + line + "\n")
				plain.WriteString(strings.TrimSpace(itemP.String()) + "\n")
			}
			for _, nl := range nested {
				renderBlock(nl, base, md, plain, listDepth+1)
			}
		}
		if listDepth == 0 {
			md.WriteString("\n")
		}
	case "hr":
		ensureBlankLine(md)
		md.WriteString("---\n\n")
	case "img":
		if imgMD := formatMarkdownImage(n, base); imgMD != "" {
			ensureBlankLine(md)
			md.WriteString(imgMD + "\n\n")
		}
	case "br":
		md.WriteString("\n")
		plain.WriteString(" ")
	case "a", "strong", "b", "em", "i", "code", "span", "mark", "small", "sub", "sup", "time":
		renderInline(n, base, md, plain)
	default:
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			renderBlock(c, base, md, plain, listDepth)
		}
	}
}

func renderChildrenInline(n *html.Node, base *url.URL, md, plain *strings.Builder) {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		renderInline(c, base, md, plain)
	}
}

func renderInline(n *html.Node, base *url.URL, md, plain *strings.Builder) {
	if n.Type == html.ElementNode && isSkippedElement(n) {
		return
	}
	if n.Type == html.TextNode {
		t := normalizeInlineSpace(n.Data)
		if t != "" {
			md.WriteString(t)
			plain.WriteString(t)
		}
		return
	}
	if n.Type != html.ElementNode {
		return
	}

	tag := strings.ToLower(n.Data)
	switch tag {
	case "br":
		md.WriteString("  \n")
		plain.WriteString(" ")
	case "code":
		raw := strings.TrimSpace(collectRawText(n))
		if raw != "" {
			md.WriteString("`" + strings.ReplaceAll(raw, "`", "'") + "`")
			plain.WriteString(raw)
		}
	case "strong", "b":
		var imd, ip strings.Builder
		renderChildrenInline(n, base, &imd, &ip)
		txt := strings.TrimSpace(imd.String())
		if txt != "" {
			md.WriteString("**" + txt + "**")
			plain.WriteString(ip.String())
		}
	case "em", "i":
		var imd, ip strings.Builder
		renderChildrenInline(n, base, &imd, &ip)
		txt := strings.TrimSpace(imd.String())
		if txt != "" {
			md.WriteString("*" + txt + "*")
			plain.WriteString(ip.String())
		}
	case "a":
		var imd, ip strings.Builder
		renderChildrenInline(n, base, &imd, &ip)
		label := strings.TrimSpace(imd.String())
		href := resolveURL(base, strings.TrimSpace(getAttr(n, "href")))
		if label != "" && href != "" {
			md.WriteString("[" + label + "](" + href + ")")
			plain.WriteString(ip.String())
		} else if label != "" {
			md.WriteString(label)
			plain.WriteString(ip.String())
		}
	case "img":
		if imgMD := formatMarkdownImage(n, base); imgMD != "" {
			md.WriteString(imgMD)
		}
	case "p", "div":
		renderChildrenInline(n, base, md, plain)
		md.WriteString(" ")
		plain.WriteString(" ")
	default:
		renderChildrenInline(n, base, md, plain)
	}
}

func extractCodeBlock(pre *html.Node) (string, string) {
	lang := ""
	if m := langClassRe.FindStringSubmatch(getAttr(pre, "class")); len(m) == 2 {
		lang = strings.ToLower(m[1])
	}
	for c := pre.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && strings.EqualFold(c.Data, "code") {
			if lang == "" {
				if m := langClassRe.FindStringSubmatch(getAttr(c, "class")); len(m) == 2 {
					lang = strings.ToLower(m[1])
				}
			}
			return collectRawText(c), lang
		}
	}
	return collectRawText(pre), lang
}

func collectRawText(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(cur *html.Node) {
		if cur.Type == html.TextNode {
			b.WriteString(cur.Data)
		}
		for c := cur.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return b.String()
}

func formatMarkdownImage(img *html.Node, base *url.URL) string {
	src := strings.TrimSpace(getAttr(img, "src"))
	if src == "" || strings.HasPrefix(strings.ToLower(src), "data:") {
		return ""
	}
	if w, err := strconv.Atoi(getAttr(img, "width")); err == nil && w > 0 && w <= 32 {
		return ""
	}
	if h, err := strconv.Atoi(getAttr(img, "height")); err == nil && h > 0 && h <= 32 {
		return ""
	}
	resolved := resolveURL(base, src)
	if resolved == "" {
		return ""
	}
	alt := strings.ReplaceAll(strings.TrimSpace(getAttr(img, "alt")), "]", "")
	return "![" + alt + "](" + resolved + ")"
}

func normalizeInlineSpace(s string) string {
	s = strings.ReplaceAll(s, "\n", " ")
	s = multiSpaceRe.ReplaceAllString(s, " ")
	return s
}

func ensureBlankLine(b *strings.Builder) {
	s := b.String()
	if s == "" || strings.HasSuffix(s, "\n\n") {
		return
	}
	if strings.HasSuffix(s, "\n") {
		b.WriteByte('\n')
		return
	}
	b.WriteString("\n\n")
}

func cleanMarkdown(s string) string {
	lines := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	for i := range lines {
		lines[i] = strings.TrimRight(lines[i], " \t")
	}
	joined := strings.Join(lines, "\n")
	joined = multiBlankRe.ReplaceAllString(joined, "\n\n")
	return strings.TrimSpace(joined)
}

func cleanPlainText(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		t := strings.TrimSpace(multiSpaceRe.ReplaceAllString(line, " "))
		if t != "" {
			out = append(out, t)
		}
	}
	return strings.Join(out, "\n")
}
