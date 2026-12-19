package unfurl

import (
	"io"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/unicode/norm"
)

const (
	minArticleChars     = 120
	maxArticleMarkdown  = 200 * 1024
	maxArticlePlainText = 150 * 1024
)

var (
	noisePattern    = regexp.MustCompile(`(?i)(^|[\s_-])(nav|navbar|sidebar|footer|header|cookie|consent|banner|modal|popup|comment|comments|share|social|promo|newsletter|subscribe|breadcrumb|breadcrumbs|menu|related|recommend|advert|ad-slot|sponsor|signup|login|paywall)([\s_-]|$)`)
	metadataPattern = regexp.MustCompile(`(?i)(^|[\s_-])(byline|author|read(?:ing)?-?time|published-date|(?:post|article|entry)[_-]?(?:meta(?:data|inline)?|byline|footer|actions)|comments-section|button-wrapper|noprint)([\s_-]|$)`)
	positivePattern = regexp.MustCompile(`(?i)(article|content|main|post|entry|story|prose|markdown|body-text|rich-text)`)
	langClassRe     = regexp.MustCompile(`(?i)(?:lang|language)-([a-z0-9_+-]+)`)
	languageRe      = regexp.MustCompile(`(?i)^[a-z0-9_+#.-]{1,32}$`)
	backticksRe     = regexp.MustCompile("`+")
	nonTitleRe      = regexp.MustCompile("^(```|!\\[|>|- |[0-9]+\\. |---$)")
)

func ExtractArticle(r io.Reader, base *url.URL) (markdown string, plainText string) {
	doc, err := html.Parse(r)
	if err != nil {
		return "", ""
	}
	return extractArticleFromNode(doc, base, parseHTMLMetaNode(doc, base).Title)
}

func extractArticleFromNode(doc *html.Node, base *url.URL, title string) (string, string) {
	root := selectContentRoot(doc)
	if root == nil {
		return "", ""
	}

	w := articleWriter{base: base}
	w.render(root)
	markdown, plainText := w.md.String(), w.plain.String()
	if len(plainText) < minArticleChars {
		return "", ""
	}
	if key := titleKey(title); key != "" {
		line, rest, _ := strings.Cut(strings.TrimLeft(plainText[w.coverText:], "\n"), "\n")
		first, body, _ := strings.Cut(strings.TrimLeft(markdown[w.coverMD:], "\n"), "\n")
		if !nonTitleRe.MatchString(first) && titleKey(line) == key {
			markdown = strings.Trim(markdown[:w.coverMD]+"\n\n"+strings.TrimLeft(body, "\n"), "\n")
			plainText = strings.Trim(plainText[:w.coverText]+"\n\n"+strings.TrimLeft(rest, "\n"), "\n")
		}
	}
	return limitText(markdown, maxArticleMarkdown), limitText(plainText, maxArticlePlainText)
}

func titleKey(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, norm.NFKC.String(s))
}

func limitText(s string, size int) string {
	// Some older pages mix Windows-1252 punctuation into otherwise UTF-8 prose.
	if !utf8.ValidString(s) {
		var text strings.Builder
		for len(s) > 0 && text.Len() < size {
			r, n := utf8.DecodeRuneInString(s)
			if r == utf8.RuneError && n == 1 {
				r = charmap.Windows1252.DecodeByte(s[0])
			}
			text.WriteRune(r)
			s = s[n:]
		}
		s = text.String()
	}
	if len(s) <= size {
		return s
	}
	for size > 0 && !utf8.RuneStart(s[size]) {
		size--
	}
	return s[:size]
}

type articleStats struct {
	text, links, prose, paragraphs, punctuation int
}

func (s articleStats) score(root *html.Node) float64 {
	if s.text == 0 {
		return 0
	}
	linkDensity := float64(s.links) / float64(s.text)
	if linkDensity > 0.55 {
		return 0
	}
	base := float64(s.prose)
	if base < float64(s.text)*0.25 {
		base = float64(s.text) * 0.5
	}
	score := (base + float64(s.paragraphs*25+s.punctuation*8)) * (1 - linkDensity)
	if positivePattern.MatchString(getAttr(root, "id") + " " + getAttr(root, "class")) {
		score *= 1.25
	}
	if root.Data == "article" {
		score *= 1.25
	}
	return score
}

func selectContentRoot(doc *html.Node) *html.Node {
	var body, bestSemantic, bestScored *html.Node
	var bestSemanticScore, bestScore float64

	// Score deeply wrapped articles in one pass through the visible text.
	var walk func(*html.Node, bool, bool) articleStats
	walk = func(n *html.Node, inLink, inParagraph bool) articleStats {
		var stats articleStats
		if n.Type == html.TextNode {
			text := strings.TrimSpace(n.Data)
			stats.text = len(text)
			if inLink {
				stats.links = stats.text
			}
			if inParagraph {
				stats.prose = stats.text
				stats.punctuation = strings.Count(text, ",") + strings.Count(text, ".")
			}
			return stats
		}
		if isSkippedElement(n) {
			return stats
		}
		switch n.Data {
		case "body":
			body = n
		case "a":
			inLink = true
		case "p", "pre", "blockquote", "li":
			inParagraph = true
			if n.Data == "p" {
				stats.paragraphs++
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			child := walk(c, inLink, inParagraph)
			stats.text += child.text
			stats.links += child.links
			stats.prose += child.prose
			stats.paragraphs += child.paragraphs
			stats.punctuation += child.punctuation
		}
		semantic := n.Data == "article" || n.Data == "main" || strings.EqualFold(getAttr(n, "role"), "main")
		if semantic || n.Data == "div" || n.Data == "section" {
			score := stats.score(n)
			if semantic && score > bestSemanticScore {
				bestSemanticScore, bestSemantic = score, n
			}
			if score > bestScore {
				bestScore, bestScored = score, n
			}
		}
		return stats
	}
	walk(doc, false, false)
	if bestSemanticScore >= minArticleChars {
		return bestSemantic
	}
	if bestScore >= minArticleChars {
		return bestScored
	}
	return body
}

func isHiddenElement(n *html.Node) bool {
	switch n.Data {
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
	return false
}

func isSkippedElement(n *html.Node) bool {
	if n.Type != html.ElementNode {
		return false
	}
	if isHiddenElement(n) {
		return true
	}
	tag := n.Data
	if tag != "body" && tag != "html" && tag != "main" && tag != "article" {
		idClass := getAttr(n, "id") + " " + getAttr(n, "class")
		if tag == "div" || tag == "p" || tag == "section" || tag == "span" || tag == "time" {
			switch getAttr(n, "itemprop") {
			case "author", "datePublished", "dateModified":
				return true
			}
			if metadataPattern.MatchString(idClass) {
				return true
			}
		}
		if idClass != " " && !isHeading(tag) && noisePattern.MatchString(idClass) && !positivePattern.MatchString(idClass) {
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

func isHeading(tag string) bool {
	return len(tag) == 2 && tag[0] == 'h' && tag[1] >= '1' && tag[1] <= '6'
}

// Delay whitespace until the next visible run. This keeps source indentation
// out of prose without normalizing the contents of code blocks.
type articleWriter struct {
	base               *url.URL
	md, plain          strings.Builder
	sep                string
	leading            bool
	heading            bool
	listItem           bool
	coverMD, coverText int
}

func (w *articleWriter) write(md, plain string) {
	if md != "" {
		if w.md.Len() > 0 {
			w.md.WriteString(w.sep)
		}
		w.md.WriteString(md)
	}
	if plain != "" {
		if w.plain.Len() > 0 {
			w.plain.WriteString(strings.TrimPrefix(w.sep, "  "))
		}
		w.plain.WriteString(plain)
	}
	w.sep = ""
}

func (w *articleWriter) space() {
	if w.sep == "" {
		w.sep = " "
		if w.md.Len() == 0 {
			w.leading = true
		}
	}
}

func (w *articleWriter) block(md, plain string) {
	w.sep = "\n\n"
	w.write(md, plain)
	w.sep = "\n\n"
}

func (w *articleWriter) children(n *html.Node) {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		w.render(c)
	}
}

func (w *articleWriter) render(n *html.Node) {
	if n.Type == html.TextNode {
		first, _ := utf8.DecodeRuneInString(n.Data)
		last, _ := utf8.DecodeLastRuneInString(n.Data)
		if unicode.IsSpace(first) {
			w.space()
		}
		if s := strings.Join(strings.Fields(n.Data), " "); s != "" {
			w.write(s, s)
		}
		if unicode.IsSpace(last) {
			w.space()
		}
		return
	}
	if n.Type != html.ElementNode || isSkippedElement(n) {
		return
	}

	switch n.Data {
	case "h1", "h2", "h3", "h4", "h5", "h6", "figcaption":
		inner := articleWriter{base: w.base, heading: isHeading(n.Data)}
		inner.children(n)
		md, plain := inner.md.String(), inner.plain.String()
		if md == "" {
			return
		}
		if inner.heading {
			md = strings.Join(strings.Fields(md), " ")
			plain = strings.Join(strings.Fields(plain), " ")
			w.block(strings.Repeat("#", int(n.Data[1]-'0'))+" "+md, plain)
		} else {
			w.block("*"+md+"*", plain)
		}
	case "figure":
		cover := w.md.Len() == 0
		w.sep = "\n\n"
		w.children(n)
		w.sep = "\n\n"
		if cover {
			w.coverMD, w.coverText = w.md.Len(), w.plain.Len()
		}
	case "p", "div", "section", "article", "main", "address", "dl", "dt", "dd", "tr", "table":
		w.sep = "\n\n"
		w.children(n)
		w.sep = "\n\n"
	case "th", "td":
		w.space()
		w.children(n)
		w.space()
	case "br":
		if strings.HasSuffix(w.sep, "\n") {
			w.sep = "\n\n"
		} else {
			w.sep = "  \n"
		}
	case "hr":
		if w.md.Len() > 0 {
			w.block("---", "")
		}
	case "pre":
		code, lang := extractCodeBlock(n)
		code = strings.TrimSuffix(code, "\n")
		if strings.TrimSpace(code) != "" {
			fence := codeMarker(code, 3)
			w.block(fence+lang+"\n"+code+"\n"+fence, code)
		}
	case "code":
		raw := strings.Join(strings.Fields(collectRawText(n)), " ")
		if raw != "" {
			marker := codeMarker(raw, 1)
			padding := ""
			if strings.HasPrefix(raw, "`") || strings.HasSuffix(raw, "`") {
				padding = " "
			}
			w.write(marker+padding+raw+padding+marker, raw)
		}
	case "blockquote":
		inner := articleWriter{base: w.base}
		inner.children(n)
		if inner.md.Len() > 0 {
			lines := strings.Split(inner.md.String(), "\n")
			for i, line := range lines {
				if line == "" {
					lines[i] = ">"
				} else {
					lines[i] = "> " + line
				}
			}
			w.block(strings.Join(lines, "\n"), inner.plain.String())
		}
	case "ul", "ol":
		w.list(n)
	case "img":
		if image := formatMarkdownImage(n, w.base); image != "" {
			w.write(image, "")
		}
	case "strong", "b", "em", "i", "a":
		w.inline(n)
	default:
		w.children(n)
	}
}

func (w *articleWriter) inline(n *html.Node) {
	inner := articleWriter{base: w.base, heading: w.heading}
	inner.children(n)
	if inner.leading {
		w.space()
	}
	label, plain := inner.md.String(), inner.plain.String()
	if label == "" {
		return
	}
	switch n.Data {
	case "a":
		href := strings.TrimSpace(getAttr(n, "href"))
		if w.heading && (plain == "#" || plain == "¶") {
			return
		}
		if href != "" && !(w.heading && strings.HasPrefix(href, "#")) && !strings.HasPrefix(label, "![") {
			if target := resolveURL(w.base, href); target != "" {
				label = "[" + label + "](" + target + ")"
			}
		}
	case "strong", "b":
		label = "**" + label + "**"
	case "em", "i":
		label = "*" + label + "*"
	}
	w.write(label, plain)
	if inner.sep != "" {
		w.sep = inner.sep
	}
}

func (w *articleWriter) list(n *html.Node) {
	idx, err := strconv.Atoi(getAttr(n, "start"))
	if err != nil {
		idx = 1
	}
	w.sep = "\n\n"
	if w.listItem {
		w.sep = "\n"
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type != html.ElementNode || c.Data != "li" || isSkippedElement(c) {
			continue
		}
		item := articleWriter{base: w.base, listItem: true}
		item.children(c)
		if item.md.Len() == 0 {
			continue
		}
		marker := "- "
		if n.Data == "ol" {
			if value, err := strconv.Atoi(getAttr(c, "value")); err == nil {
				idx = value
			}
			marker = strconv.Itoa(idx) + ". "
			idx++
		}
		indent := "\n" + strings.Repeat(" ", len(marker))
		w.write(marker+strings.ReplaceAll(item.md.String(), "\n", indent),
			marker+strings.ReplaceAll(item.plain.String(), "\n", indent))
		w.sep = "\n"
	}
	w.sep = "\n\n"
}

func codeMarker(s string, size int) string {
	for _, ticks := range backticksRe.FindAllString(s, -1) {
		size = max(size, len(ticks)+1)
	}
	return strings.Repeat("`", size)
}

func extractCodeBlock(pre *html.Node) (string, string) {
	code := pre
	for c := pre.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && c.Data == "code" {
			code = c
			break
		}
	}
	text := collectRawText(code)
	for n, depth := code, 0; n != nil && depth < 4; n, depth = n.Parent, depth+1 {
		if m := langClassRe.FindStringSubmatch(getAttr(n, "class")); m != nil {
			return text, strings.ToLower(m[1])
		}
		for _, attr := range []string{"data-language", "data-lang", "data-agent-language"} {
			if lang := getAttr(n, attr); languageRe.MatchString(lang) {
				return text, strings.ToLower(lang)
			}
		}
	}
	return text, ""
}

func collectRawText(n *html.Node) string {
	var b strings.Builder
	isLine := func(el *html.Node) bool {
		return el != nil && el.Type == html.ElementNode && (el.Data == "div" ||
			el.Data == "span" && (hasAttr(el, "data-line") || getAttr(el, "class") == "line"))
	}
	var walk func(*html.Node)
	walk = func(cur *html.Node) {
		if cur.Type == html.TextNode {
			b.WriteString(cur.Data)
		} else if cur.Type == html.ElementNode {
			if isHiddenElement(cur) {
				return
			}
			if cur.Data == "br" {
				b.WriteByte('\n')
			}
		}
		for c := cur.FirstChild; c != nil; c = c.NextSibling {
			start := b.Len()
			walk(c)
			if isLine(c) && isLine(c.NextSibling) && !strings.HasSuffix(b.String()[start:], "\n") {
				b.WriteByte('\n')
			}
		}
	}
	walk(n)
	return b.String()
}

func formatMarkdownImage(img *html.Node, base *url.URL) string {
	src := strings.TrimSpace(getAttr(img, "src"))
	if src == "" || strings.HasPrefix(strings.ToLower(src), "data:") {
		for _, attr := range []string{"data-src", "data-lazy-src", "data-original"} {
			if cand := strings.TrimSpace(getAttr(img, attr)); cand != "" && !strings.HasPrefix(strings.ToLower(cand), "data:") {
				src = cand
				break
			}
		}
	}
	if hasAttr(img, "usemap") {
		return ""
	}
	if w, err := strconv.Atoi(getAttr(img, "width")); err == nil && w > 0 && w <= 32 {
		return ""
	}
	if h, err := strconv.Atoi(getAttr(img, "height")); err == nil && h > 0 && h <= 32 {
		return ""
	}
	if best := pickSrcsetURL(getAttr(img, "srcset"), base); best != "" {
		src = best
	} else if src == "" || strings.HasPrefix(strings.ToLower(src), "data:") {
		if best := pickSrcsetURL(getAttr(img, "data-srcset"), base); best != "" {
			src = best
		}
	}
	if src == "" {
		return ""
	}
	resolved := resolveURL(base, src)
	if resolved == "" {
		return ""
	}
	alt := strings.Join(strings.Fields(getAttr(img, "alt")), " ")
	alt = strings.NewReplacer("[", "", "]", "").Replace(alt)
	return "![" + alt + "](" + resolved + ")"
}

// pickSrcsetURL selects a Retina-sharp width candidate (targeting ~1400-1600w,
// capped at 2000w) from an HTML srcset attribute without breaking URLs containing commas.
func pickSrcsetURL(srcset string, base *url.URL) string {
	srcset = strings.TrimSpace(srcset)
	if srcset == "" {
		return ""
	}
	type candidate struct {
		url   string
		width int
	}
	var cands []candidate
	s := srcset
	for len(s) > 0 {
		s = strings.TrimLeft(s, " \t\r\n,")
		if s == "" {
			break
		}
		// URL extends until whitespace or comma-with-empty-descriptor.
		urlEnd := strings.IndexAny(s, " \t\r\n")
		var rawURL, desc string
		if urlEnd < 0 {
			rawURL = strings.TrimRight(s, ",")
			s = ""
		} else {
			rawURL = s[:urlEnd]
			if strings.HasSuffix(rawURL, ",") {
				rawURL = strings.TrimRight(rawURL, ",")
				s = s[urlEnd:]
			} else {
				rest := strings.TrimLeft(s[urlEnd:], " \t\r\n")
				comma := strings.IndexByte(rest, ',')
				if comma < 0 {
					desc = strings.TrimSpace(rest)
					s = ""
				} else {
					desc = strings.TrimSpace(rest[:comma])
					s = rest[comma+1:]
				}
			}
		}
		resolved := resolveURL(base, rawURL)
		if resolved == "" {
			continue
		}
		if strings.HasSuffix(desc, "w") {
			if w, err := strconv.Atoi(strings.TrimSuffix(desc, "w")); err == nil && w > 32 {
				cands = append(cands, candidate{url: resolved, width: w})
			}
		}
	}
	if len(cands) == 0 {
		return ""
	}
	var bestGe1200, bestLe2000 candidate
	for _, c := range cands {
		if c.width >= 1200 && c.width <= 2000 {
			// Prefer the candidate closest to 1600w inside [1200, 2000].
			if bestGe1200.url == "" || absInt(c.width-1600) < absInt(bestGe1200.width-1600) {
				bestGe1200 = c
			}
		}
		if c.width <= 2000 && c.width > bestLe2000.width {
			bestLe2000 = c
		}
	}
	if bestGe1200.url != "" {
		return bestGe1200.url
	}
	if bestLe2000.url != "" {
		return bestLe2000.url
	}
	return ""
}

func absInt(x int) int {
	if x < 0 {
		return -x
	}
	return x
}
