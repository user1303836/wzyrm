package unfurl

import (
	"crypto/rand"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/unicode/norm"

	"github.com/user1303836/wzyrm/internal/db"
)

const (
	minArticleChars     = 120
	maxArticleMarkdown  = 200 * 1024
	maxArticlePlainText = 150 * 1024
	maxNoscriptBytes    = 64 * 1024
	maxMathScriptBytes  = 16 * 1024
	maxTableColSpan     = 20
	maxTableRowSpan     = 50
)

var (
	noisePattern          = regexp.MustCompile(`(?i)(^|[\s_-])(nav|navbar|sidebar|footer|header|cookie|consent|banner|modal|popup|comment|comments|share|social|promo|newsletter|subscribe|breadcrumb|breadcrumbs|menu|related|recommend|advert|ad-slot|sponsor|signup|login|paywall)([\s_-]|$)`)
	metadataPattern       = regexp.MustCompile(`(?i)(^|[\s_-])(byline|author|read(?:ing)?-?time|published-date|(?:post|article|entry)[_-]?(?:meta(?:data|inline)?|byline|footer|actions)|comments-section|button-wrapper|noprint)([\s_-]|$)`)
	positivePattern       = regexp.MustCompile(`(?i)(article|content|main|post|entry|story|prose|markdown|body-text|rich-text)`)
	langClassRe           = regexp.MustCompile(`(?i)(?:lang|language)-([a-z0-9_+#.-]+)`)
	hljsLangRe            = regexp.MustCompile(`(?i)(?:^|\s)(?:hljs|sourceCode)\s+([a-z0-9_+#.-]+)`)
	brushLangRe           = regexp.MustCompile(`(?i)brush:\s*([a-z0-9_+#.-]+)`)
	languageRe            = regexp.MustCompile(`(?i)^[a-z0-9_+#.-]{1,32}$`)
	backticksRe           = regexp.MustCompile("`+")
	nonTitleRe            = regexp.MustCompile("^(```|!\\[|>|- |[0-9]+\\. |---$|\\||<details>)")
	lineGutterRe          = regexp.MustCompile(`(?i)(^|\s)(ln|lnt|lntd|line-?num(?:ber)?s?|gutter|code-gutter|linenos?|hljs-ln-numbers|prism-line-numbers|rouge-gutter|code-line-number)(\s|$)`)
	codeHeaderRe          = regexp.MustCompile(`(?i)(^|[\s_-])(docs-code-header|code-header|code-title|code-toolbar-header)([\s_-]|$)`)
	calloutClassRe        = regexp.MustCompile(`(?i)(^|[\s_-])(callout|admonition|markdown-alert|alert|notice|note|tip|warning|caution|important|info|sidenote)([\s_-]|$)`)
	sidebarAsideRe        = regexp.MustCompile(`(?i)(^|[\s_-])(rail|site-rail|sidebar|toc|outline|related|share|promo|newsletter|subscribe|ad|advert|sponsor|nav|menu)([\s_-]|$)`)
	chartStrongRe         = regexp.MustCompile(`(?i)(^|[\s_-])(recharts-wrapper|js-plotly-plot|plotly-graph-div|vega-embed|echarts|highcharts-figure|highcharts-container|observablehq|bokeh|chartjs-render-monitor)([\s_-]|$)`)
	chartTokenRe          = regexp.MustCompile(`(?i)(^|[\s_-])(chart|graph|plot|sparkline|diagram|dataviz|visualization)([\s_-]|$)`)
	svgDiagramRe          = regexp.MustCompile(`(?i)(^|[\s_-])(mermaid|flowchart|diagram|chart|graph|plot|figure)([\s_-]|$)`)
	svgIconClassRe        = regexp.MustCompile(`(?i)(^|[\s_-])(icon|chevron|caret|spinner|copy-icon|btn-icon|nav-icon|arrow-icon)([\s_-]|$)`)
	adIframeRe            = regexp.MustCompile(`(?i)(googletagmanager|doubleclick|googlesyndication|adservice|adsystem|facebook\.com/plugins|platform\.twitter\.com/widgets|recaptcha|hcaptcha|analytics|beacon|pixel|about:blank)`)
	omittedDirectiveAnyRe = regexp.MustCompile(`(?i)\[!OMITTED:`)
	omittedAfterBracketRe = regexp.MustCompile(`(?i)^!OMITTED:`)
	omittedAfterBangRe    = regexp.MustCompile(`(?i)^OMITTED:`)
	detailsOpenLineRe     = regexp.MustCompile(`(?i)^[ \t]*<details(?:\s+[^>]*)?>[ \t]*(?:<summary(?:\s+[^>]*)?>.*</summary>[ \t]*)?$`)
	detailsCloseLineRe    = regexp.MustCompile(`(?i)^[ \t]*</details>[ \t]*$`)
	textAlignRe           = regexp.MustCompile(`(?i)text-align\s*:\s*(left|center|right)`)
	loadingOnlyRe         = regexp.MustCompile(`(?i)^(loading(?:\s+(?:chart|graph|data|visualization|embed))?\.{0,3}|interactive\s+chart|please\s+wait\.{0,3})$`)
	genericJSOnlyRe       = regexp.MustCompile(`(?i)^(?:please\s+)?enable\s+javascript`)
)

func ExtractArticle(r io.Reader, base *url.URL) (markdown string, plainText string) {
	res := ExtractArticleWithOptions(r, base, ExtractOptions{})
	return res.Markdown, res.PlainText
}

// ExtractArticleWithOptions extracts Markdown, plain text, and sanitized inline
// assets (inline SVGs + data-URI images) deterministically without network I/O
// when opts.Styles is nil (collecting inline <style> blocks automatically).
func ExtractArticleWithOptions(r io.Reader, base *url.URL, opts ExtractOptions) ArticleExtract {
	doc, err := html.Parse(r)
	if err != nil {
		return ArticleExtract{}
	}
	if opts.StyleSheets == nil && (opts.EnableCapsules || opts.Styles == nil) {
		opts.StyleSheets = collectDocumentStylesheets(nil, doc, nil, nil)
	}
	if opts.Styles == nil && len(opts.StyleSheets) > 0 {
		opts.Styles = CompileDocumentStyles(opts.StyleSheets)
	}
	meta := parseHTMLMetaNode(doc, base)
	return extractArticleRichFromNode(doc, meta.baseURL, meta.Title, opts)
}

func extractArticleFromNode(doc *html.Node, base *url.URL, title string) (string, string) {
	var opts ExtractOptions
	if inlineSheets := collectDocumentStylesheets(nil, doc, nil, nil); len(inlineSheets) > 0 {
		opts.Styles = CompileDocumentStyles(inlineSheets)
	}
	res := extractArticleRichFromNode(doc, base, title, opts)
	return res.Markdown, res.PlainText
}

func extractArticleRichFromNode(doc *html.Node, base *url.URL, title string, opts ExtractOptions) ArticleExtract {
	root := selectContentRoot(doc)
	if root == nil {
		return ArticleExtract{}
	}

	state := &articleState{
		base:           base,
		styles:         opts.Styles,
		assetsByHash:   make(map[string]InlineAsset),
		emittedImgURLs: make(map[string]bool),
		skipNodes:      make(map[*html.Node]bool),
	}
	if opts.EnableCapsules {
		state.visual = newVisualPlan(doc, root, base, opts.StyleSheets, state.skipNodes)
	}
	w := articleWriter{base: base, state: state}
	w.render(root)
	markdown, plainText := w.md.String(), w.plain.String()

	hasRichContent := len(state.assets) > 0 || state.tableCount > 0 || state.omissionCount > 0 || state.chartFallbackCount > 0
	hasCapsules := state.visual != nil && len(state.visual.bundle.Capsules) > 0
	if len(plainText) < minArticleChars && !hasCapsules && !(hasRichContent && isSemanticRoot(root)) {
		return ArticleExtract{NeedsBrowserCapture: state.visual != nil &&
			(state.visual.needsBrowser || hasExecutableScript(doc) && looksLikeEmptySPAShell(doc, ArticleExtract{}))}
	}

	if key := titleKey(title); key != "" {
		line, rest, _ := strings.Cut(strings.TrimLeft(plainText[w.coverText:], "\n"), "\n")
		first, body, _ := strings.Cut(strings.TrimLeft(markdown[w.coverMD:], "\n"), "\n")
		if !nonTitleRe.MatchString(first) && titleKey(line) == key {
			markdown = strings.Trim(markdown[:w.coverMD]+"\n\n"+strings.TrimLeft(body, "\n"), "\n")
			plainText = strings.Trim(plainText[:w.coverText]+"\n\n"+strings.TrimLeft(rest, "\n"), "\n")
		}
	}

	mdSan := normalizeUTF8Text(state.restoreAssetMarkers(markdown))
	plainSan := normalizeUTF8Text(plainText)
	truncated := opts.HTMLTruncated || len(mdSan) > maxArticleMarkdown || len(plainSan) > maxArticlePlainText

	if truncated {
		state.omissionCount++
		notice := fmt.Sprintf("> [!OMITTED:truncated id=om-%d] Article exceeded archive size limit", state.omissionCount)
		markdown = truncateMarkdownBalanced(mdSan, maxArticleMarkdown, notice)
	} else {
		markdown = mdSan
	}
	plainText = limitText(plainSan, maxArticlePlainText)

	result := ArticleExtract{
		Markdown:     markdown,
		PlainText:    plainText,
		InlineAssets: state.assets,
		Truncated:    truncated,
	}
	if state.visual != nil {
		state.visual.finish(&result)
	}
	return result
}

func isSemanticRoot(n *html.Node) bool {
	if n == nil || n.Type != html.ElementNode {
		return false
	}
	return n.Data == "article" || n.Data == "main" || strings.EqualFold(getAttr(n, "role"), "main") ||
		positivePattern.MatchString(getAttr(n, "id")+" "+getAttr(n, "class"))
}

func normalizeUTF8Text(s string) string {
	if utf8.ValidString(s) {
		return s
	}
	var text strings.Builder
	text.Grow(len(s))
	for len(s) > 0 {
		r, n := utf8.DecodeRuneInString(s)
		if r == utf8.RuneError && n == 1 {
			r = charmap.Windows1252.DecodeByte(s[0])
		}
		text.WriteRune(r)
		s = s[n:]
	}
	return text.String()
}

func computeTruncationCloseTail(prefix string) string {
	if prefix == "" {
		return ""
	}
	lines := strings.Split(prefix, "\n")
	var mask []bool
	var openFenceCloser string
	if strings.Contains(prefix, "```") || strings.Contains(prefix, "~~~") {
		mask, openFenceCloser = db.FencedLineMaskAndOpenCloser(lines)
	}
	var tail strings.Builder
	if openFenceCloser != "" {
		tail.WriteByte('\n')
		tail.WriteString(openFenceCloser)
	}
	detailsDepth := 0
	for i, line := range lines {
		if mask != nil && mask[i] {
			continue
		}
		if detailsOpenLineRe.MatchString(line) {
			detailsDepth++
		} else if detailsCloseLineRe.MatchString(line) && detailsDepth > 0 {
			detailsDepth--
		}
	}
	for i := 0; i < detailsDepth; i++ {
		tail.WriteString("\n\n</details>")
	}
	return tail.String()
}

func truncateMarkdownBalanced(s string, maxBytes int, notice string) string {
	suffix := "\n\n" + notice
	if len(suffix) >= maxBytes {
		return limitText(notice, maxBytes)
	}
	trimmedAll := strings.TrimRight(s, "\n")
	if strings.TrimSpace(trimmedAll) == "" {
		return limitText(notice, maxBytes)
	}
	if fullTail := computeTruncationCloseTail(trimmedAll); len(trimmedAll)+len(fullTail)+len(suffix) <= maxBytes {
		return trimmedAll + fullTail + suffix
	}

	budget := maxBytes - len(suffix)
	for iter := 0; iter < 16 && budget > 0; iter++ {
		cut := budget
		if cut > len(s) {
			cut = len(s)
		}
		for cut > 0 && !utf8.RuneStart(s[cut]) {
			cut--
		}
		prefix := s[:cut]
		// Prefer breaking at a block or line boundary when available near the cut.
		if idx := strings.LastIndex(prefix, "\n\n"); idx > cut*3/4 {
			prefix = prefix[:idx]
		} else if idx := strings.LastIndexByte(prefix, '\n'); idx > cut*7/8 {
			prefix = prefix[:idx]
		}
		prefix = strings.TrimRight(prefix, "\n")
		closeTail := computeTruncationCloseTail(prefix)
		if len(prefix)+len(closeTail)+len(suffix) <= maxBytes {
			return prefix + closeTail + suffix
		}
		nextBudget := maxBytes - len(closeTail) - len(suffix)
		if nextBudget >= budget {
			nextBudget = budget - 1
		}
		budget = nextBudget
	}
	return limitText(notice, maxBytes)
}

func rootHasCandidateSVG(root *html.Node) bool {
	if root == nil {
		return false
	}
	found := false
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if found || n == nil {
			return
		}
		if n.Type == html.ElementNode {
			if strings.EqualFold(n.Data, "svg") {
				if isMeaningfulInlineSVG(n) {
					found = true
				}
				return
			}
			if n.Data == "script" || n.Data == "style" || n.Data == "template" {
				return
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(root)
	return found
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
	text, links, prose, paragraphs, punctuation, figures, tables, omissions int
}

func (s articleStats) score(root *html.Node) float64 {
	if s.text == 0 && s.figures == 0 && s.tables == 0 && s.omissions == 0 {
		return 0
	}
	linkDensity := 0.0
	if s.text > 0 {
		linkDensity = float64(s.links) / float64(s.text)
		if linkDensity > 0.55 {
			return 0
		}
	}
	base := float64(s.prose)
	if base < float64(s.text)*0.25 {
		base = float64(s.text) * 0.5
	}
	score := (base + float64(s.paragraphs*25+s.punctuation*8+s.figures*80+s.tables*80+s.omissions*80)) * (1 - linkDensity)
	if positivePattern.MatchString(getAttr(root, "id") + " " + getAttr(root, "class")) {
		score *= 1.25
	}
	if root.Data == "article" {
		score *= 1.25
	}
	return score
}

func isVisibleUnsupportedVisual(n *html.Node) bool {
	if n == nil || n.Type != html.ElementNode || isElementVisuallyHidden(n) {
		return false
	}
	switch n.Data {
	case "canvas":
		cw := parseSVGLength(getAttr(n, "width"))
		ch := parseSVGLength(getAttr(n, "height"))
		return !((cw > 0 && cw <= 4) || (ch > 0 && ch <= 4) || (cw > 0 && ch > 0 && cw <= 32 && ch <= 32))
	case "iframe":
		iw := parseSVGLength(getAttr(n, "width"))
		ih := parseSVGLength(getAttr(n, "height"))
		if (iw > 0 && iw <= 4) || (ih > 0 && ih <= 4) || (iw > 0 && ih > 0 && iw <= 32 && ih <= 32) {
			return false
		}
		rawSrc := strings.TrimSpace(getAttr(n, "src"))
		if rawSrc == "" {
			rawSrc = strings.TrimSpace(getAttr(n, "data-src"))
		}
		return !adIframeRe.MatchString(rawSrc) && !adIframeRe.MatchString(getAttr(n, "class")+" "+getAttr(n, "id"))
	case "video", "audio":
		return true
	default:
		return false
	}
}

func selectContentRoot(doc *html.Node) *html.Node {
	var body, bestSemantic, bestRichSemantic, bestScored *html.Node
	var bestSemanticScore, bestRichSemanticScore, bestScore float64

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
		if n.Type == html.ElementNode {
			switch n.Data {
			case "svg":
				if isMeaningfulInlineSVG(n) {
					stats.figures = 1
				}
				return stats
			case "canvas", "iframe", "video", "audio":
				if isVisibleUnsupportedVisual(n) {
					stats.omissions = 1
				}
				return stats
			}
		}
		if isSkippedElement(n) {
			return stats
		}
		if isEmptyChartMount(n) {
			stats.omissions = 1
			return stats
		}
		switch n.Data {
		case "body":
			body = n
		case "a":
			inLink = true
		case "table":
			if !isCodeLayoutTable(n) && !isSingleColLayoutTable(n) {
				stats.tables++
			}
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
			stats.figures += child.figures
			stats.tables += child.tables
			stats.omissions += child.omissions
		}
		semantic := n.Data == "article" || n.Data == "main" || strings.EqualFold(getAttr(n, "role"), "main")
		if semantic || n.Data == "div" || n.Data == "section" {
			score := stats.score(n)
			if semantic && score > bestSemanticScore {
				bestSemanticScore, bestSemantic = score, n
			}
			if semantic && (stats.figures > 0 || stats.tables > 0 || stats.omissions > 0) && score > bestRichSemanticScore {
				bestRichSemanticScore, bestRichSemantic = score, n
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
	if bestRichSemantic != nil {
		return bestRichSemantic
	}
	return body
}

func hasHiddenInlineStyle(style string) bool {
	if style == "" {
		return false
	}
	for _, decl := range strings.Split(style, ";") {
		prop, val, ok := strings.Cut(decl, ":")
		if !ok {
			continue
		}
		prop = strings.ToLower(strings.TrimSpace(prop))
		val = strings.ToLower(strings.TrimSpace(val))
		if idx := strings.IndexByte(val, '!'); idx >= 0 {
			val = strings.TrimSpace(val[:idx])
		}
		if (prop == "display" && val == "none") ||
			(prop == "visibility" && (val == "hidden" || val == "collapse")) {
			return true
		}
	}
	return false
}

func isElementVisuallyHidden(n *html.Node) bool {
	if n == nil || n.Type != html.ElementNode {
		return false
	}
	if hasAttr(n, "hidden") || strings.EqualFold(strings.TrimSpace(getAttr(n, "aria-hidden")), "true") {
		return true
	}
	return hasHiddenInlineStyle(getAttr(n, "style"))
}

func isHiddenElement(n *html.Node) bool {
	switch n.Data {
	case "script", "style", "noscript", "template", "iframe", "svg", "canvas",
		"nav", "header", "footer", "aside", "form", "button", "input", "select", "textarea", "dialog", "menu":
		return true
	}
	if isElementVisuallyHidden(n) {
		return true
	}
	role := strings.ToLower(strings.TrimSpace(getAttr(n, "role")))
	switch role {
	case "navigation", "banner", "contentinfo", "complementary", "search", "dialog", "alertdialog", "menubar", "toolbar", "tablist":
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

func hasClass(n *html.Node, want string) bool {
	if n == nil || n.Type != html.ElementNode {
		return false
	}
	for _, cls := range strings.Fields(getAttr(n, "class")) {
		if strings.EqualFold(cls, want) {
			return true
		}
	}
	return false
}

type articleState struct {
	base               *url.URL
	visual             *visualPlan
	assetMarker        string
	styles             *CompiledStyleSheet
	assets             []InlineAsset
	assetsByHash       map[string]InlineAsset
	totalAssetBytes    int
	svgCount           int
	omissionCount      int
	tableCount         int
	chartFallbackCount int
	emittedImgURLs     map[string]bool
	skipNodes          map[*html.Node]bool
}

// Only writer-issued URLs can occupy the reserved namespace. Do this after
// joining runs so markup split across several text nodes cannot forge a slot.
var authoredAssetPrefix = regexp.MustCompile(`(?i)#(?:w|%[75]7)(?:z|%[75]a)(?:y|%[75]9)(?:r|%[75]2)(?:m|%[64]d)(?:-|%2d)`)

func (s *articleState) markAsset(key string) string {
	if s.assetMarker == "" {
		s.assetMarker = "#" + rand.Text() + "-"
	}
	return strings.Replace(key, "#wzyrm-", s.assetMarker, 1)
}

func (s *articleState) restoreAssetMarkers(md string) string {
	md = authoredAssetPrefix.ReplaceAllString(md, "#source-wzyrm-")
	if s.assetMarker != "" {
		md = strings.ReplaceAll(md, s.assetMarker, "#wzyrm-")
	}
	return md
}

func (s *articleState) nextOmissionID() string {
	s.omissionCount++
	return fmt.Sprintf("om-%d", s.omissionCount)
}

func (s *articleState) registerAsset(asset InlineAsset) string {
	if asset.SHA256 == "" || len(asset.Bytes) == 0 {
		return ""
	}
	if existing, ok := s.assetsByHash[asset.SHA256]; ok {
		return existing.KeyURL
	}
	if s.totalAssetBytes+len(asset.Bytes) > maxTotalInlineAssetBytes {
		return ""
	}
	asset.KeyURL = BuildReservedFigureURL(s.base, asset.SHA256)
	s.assetsByHash[asset.SHA256] = asset
	s.assets = append(s.assets, asset)
	s.totalAssetBytes += len(asset.Bytes)
	return asset.KeyURL
}

// Delay whitespace until the next visible run. This keeps source indentation
// out of prose without normalizing the contents of code blocks.
type articleWriter struct {
	base               *url.URL
	state              *articleState
	md, plain          strings.Builder
	sep                string
	leading            bool
	heading            bool
	listItem           bool
	inInline           bool
	inCaption          bool
	inTableCell        bool
	inFootnoteSection  bool
	coverMD, coverText int
	sawVisual          bool
}

func (w *articleWriter) sub() articleWriter {
	return articleWriter{
		base:              w.base,
		state:             w.state,
		inInline:          w.inInline,
		inCaption:         w.inCaption,
		inTableCell:       w.inTableCell,
		inFootnoteSection: w.inFootnoteSection,
	}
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

func escapeAuthoredOmissionDirectives(s string) string {
	if !strings.ContainsRune(s, '[') {
		return s
	}
	return omittedDirectiveAnyRe.ReplaceAllStringFunc(s, func(match string) string {
		return `\` + match
	})
}

func escapeAuthoredBlockProse(s string) string {
	md := escapeAuthoredOmissionDirectives(s)
	if strings.HasPrefix(md, ">") {
		md = `\` + md
	}
	return md
}

func (w *articleWriter) escapeSplitOmissionBoundary(next string) {
	if w.sep != "" || w.md.Len() == 0 || next == "" {
		return
	}
	if next[0] != '!' && next[0] != 'o' && next[0] != 'O' {
		return
	}
	prev := w.md.String()
	idx := -1
	if strings.HasSuffix(prev, "[") && omittedAfterBracketRe.MatchString(next) {
		idx = len(prev) - 1
	} else if strings.HasSuffix(prev, "[!") && omittedAfterBangRe.MatchString(next) {
		idx = len(prev) - 2
	}
	if idx < 0 || (idx > 0 && prev[idx-1] == '\\') {
		return
	}
	w.md.Reset()
	w.md.WriteString(prev[:idx])
	w.md.WriteByte('\\')
	w.md.WriteString(prev[idx:])
}

func (w *articleWriter) emitOmission(kind, label, sourceURL string) {
	if w.state == nil {
		return
	}
	w.sawVisual = true
	id := w.state.nextOmissionID()
	cleanLabel := strings.Join(strings.Fields(label), " ")
	if w.inTableCell {
		cleanLabel = strings.TrimSpace(strings.NewReplacer("[", "(", "]", ")").Replace(cleanLabel))
		var tok strings.Builder
		fmt.Fprintf(&tok, "[!OMITTED:%s id=%s", kind, id)
		if cleanLabel != "" {
			tok.WriteByte(' ')
			tok.WriteString(cleanLabel)
		}
		tok.WriteByte(']')
		if sourceURL != "" {
			tok.WriteString(" ([Open original](")
			tok.WriteString(escapeMarkdownURL(sourceURL))
			tok.WriteString("))")
		}
		if w.md.Len() > 0 && w.sep == "" {
			w.space()
		}
		// Synthetic omission text NEVER enters w.plain (Repair 1 parity).
		w.write(tok.String(), "")
		w.space()
		return
	}
	var line strings.Builder
	fmt.Fprintf(&line, "> [!OMITTED:%s id=%s]", kind, id)
	if cleanLabel != "" {
		line.WriteByte(' ')
		line.WriteString(cleanLabel)
	}
	if sourceURL != "" {
		line.WriteString(" ([Open original](")
		line.WriteString(escapeMarkdownURL(sourceURL))
		line.WriteString("))")
	}
	// Synthetic omission text NEVER enters w.plain (Repair 1 parity).
	w.block(line.String(), "")
}

func (w *articleWriter) children(n *html.Node) {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		w.render(c)
	}
}

func (w *articleWriter) render(n *html.Node) {
	if n == nil {
		return
	}
	if n.Type == html.TextNode {
		first, _ := utf8.DecodeRuneInString(n.Data)
		last, _ := utf8.DecodeLastRuneInString(n.Data)
		if unicode.IsSpace(first) {
			w.space()
		}
		if s := strings.Join(strings.Fields(n.Data), " "); s != "" {
			w.escapeSplitOmissionBoundary(s)
			md := escapeAuthoredOmissionDirectives(s)
			if !w.inInline && !w.heading && !w.inCaption && !w.inTableCell && !w.listItem &&
				(w.md.Len() == 0 || strings.HasSuffix(w.sep, "\n")) &&
				strings.HasPrefix(md, ">") {
				md = `\` + md
			}
			w.write(md, s)
		}
		if unicode.IsSpace(last) {
			w.space()
		}
		return
	}
	if n.Type != html.ElementNode {
		return
	}
	if w.state != nil && w.state.skipNodes[n] {
		return
	}
	if w.state != nil && w.state.visual != nil && w.renderVisual(n) {
		return
	}

	// Recognize rich & omission-tracked elements BEFORE isHiddenElement skips them.
	switch n.Data {
	case "svg":
		w.renderInlineSVG(n)
		return
	case "canvas":
		w.renderCanvas(n)
		return
	case "iframe":
		w.renderIframe(n)
		return
	case "video", "audio":
		w.renderMediaElement(n)
		return
	case "noscript":
		w.renderNoscript(n)
		return
	case "math":
		w.renderMathML(n, strings.EqualFold(getAttr(n, "display"), "block"))
		return
	case "mjx-container":
		w.renderMathJax(n)
		return
	case "script":
		if ok, _ := isMathTeXScript(n); ok {
			w.renderMathScript(n)
		}
		return
	case "aside":
		if isSidebarNoiseAside(n) {
			return
		}
		w.renderCallout(n, detectCalloutKind(n))
		return
	}

	if isSkippedElement(n) {
		return
	}

	// Recognize special rich wrappers (KaTeX, MathJax, Mermaid, callouts, chart mounts, legends, code headers).
	if isKaTeXContainer(n) {
		w.renderKaTeX(n)
		return
	}
	if isMathJaxSpan(n) {
		w.renderMathJax(n)
		return
	}
	if isMermaidContainer(n) {
		w.renderMermaid(n)
		return
	}
	if isCodeHeaderContainer(n) {
		return
	}
	if isCalloutContainer(n) {
		w.renderCallout(n, detectCalloutKind(n))
		return
	}
	if isEmptyChartMount(n) {
		if w.state != nil && w.state.visual != nil {
			w.state.visual.needsBrowser = true
		}
		w.renderChartMountOmission(n)
		return
	}
	if isLegendContainer(n) {
		w.renderLegend(n)
		return
	}

	switch n.Data {
	case "h1", "h2", "h3", "h4", "h5", "h6":
		inner := w.sub()
		inner.heading = true
		inner.children(n)
		md, plain := inner.md.String(), inner.plain.String()
		if md == "" {
			return
		}
		md = strings.Join(strings.Fields(md), " ")
		plain = strings.Join(strings.Fields(plain), " ")
		w.block(strings.Repeat("#", int(n.Data[1]-'0'))+" "+md, plain)
	case "figcaption":
		w.renderFigcaption(n)
	case "figure":
		w.renderFigure(n)
	case "table":
		w.renderTable(n)
	case "picture":
		w.renderPicture(n)
	case "details":
		w.renderDetails(n)
	case "dl":
		w.renderDefinitionList(n)
	case "p", "div", "section", "article", "main", "address":
		prevFn := w.inFootnoteSection
		if isFootnoteSection(n) {
			w.inFootnoteSection = true
		}
		w.sep = "\n\n"
		w.children(n)
		w.sep = "\n\n"
		w.inFootnoteSection = prevFn
	case "dt", "dd", "tr":
		w.sep = "\n\n"
		w.children(n)
		w.sep = "\n\n"
	case "th", "td":
		w.space()
		w.children(n)
		w.space()
	case "br":
		if w.inTableCell {
			w.write("<br>", " ")
			return
		}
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
		inner := w.sub()
		inner.children(n)
		if inner.md.Len() > 0 {
			if w.inTableCell {
				w.block(inner.md.String(), inner.plain.String())
				return
			}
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
		if image := w.formatImageNode(n, "", false); image != "" {
			w.sawVisual = true
			w.write(image, "")
		}
	case "sup":
		if w.renderFootnoteRef(n) {
			return
		}
		w.children(n)
	case "strong", "b", "em", "i", "a", "cite":
		w.inline(n)
	default:
		w.children(n)
	}
}

func (w *articleWriter) inline(n *html.Node) {
	inner := w.sub()
	inner.heading = w.heading
	inner.inInline = true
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
		if w.inFootnoteSection && isFootnoteBackref(n, plain) {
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
		if !w.inCaption {
			label = "*" + label + "*"
		}
	case "cite":
		if !w.inCaption {
			label = "*" + label + "*"
		}
	}
	w.write(label, plain)
	if inner.sep != "" {
		w.sep = inner.sep
	}
}

func (w *articleWriter) renderFigure(n *html.Node) {
	cover := w.md.Len() == 0
	// Inspect whether this figure has a caption and whether non-caption children yield visual/substantive content.
	var captionNode *html.Node
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && c.Data == "figcaption" {
			captionNode = c
			break
		}
	}
	bodyWriter := w.sub()
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c == captionNode {
			continue
		}
		bodyWriter.render(c)
	}
	w.sep = "\n\n"
	if bodyWriter.md.Len() > 0 || bodyWriter.plain.Len() > 0 {
		w.write(bodyWriter.md.String(), bodyWriter.plain.String())
		w.sep = "\n\n"
		if bodyWriter.sawVisual {
			w.sawVisual = true
		}
	} else if captionNode != nil {
		// Universal zero-silent-drop invariant: a captioned <figure> with no extractable content.
		label := strings.Join(strings.Fields(getAttr(n, "aria-label")), " ")
		if label == "" {
			label = "Interactive figure"
		}
		w.emitOmission("interactive_chart", label, "")
	}
	if captionNode != nil {
		w.renderFigcaption(captionNode)
	}
	w.sep = "\n\n"
	if cover {
		w.coverMD, w.coverText = w.md.Len(), w.plain.Len()
	}
}

func (w *articleWriter) renderFigcaption(n *html.Node) {
	inner := w.sub()
	inner.inCaption = true
	inner.children(n)
	md, plain := inner.md.String(), inner.plain.String()
	if md == "" {
		return
	}
	// Flatten multi-paragraph breaks inside <figcaption> so *...* stays valid Markdown.
	lines := strings.Split(md, "\n")
	var collapsed []string
	for _, line := range lines {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			collapsed = append(collapsed, trimmed)
		}
	}
	if len(collapsed) == 0 {
		return
	}
	w.block("*"+strings.Join(collapsed, "\n")+"*", plain)
}

func (w *articleWriter) renderInlineSVG(n *html.Node) {
	if !isMeaningfulInlineSVG(n) {
		return
	}
	w.sawVisual = true
	alt := sanitizeAltText(extractInlineSVGAlt(n))
	if w.state == nil {
		return
	}
	if w.state.svgCount >= maxInlineSVGs {
		label := alt
		if label == "" {
			label = "Diagram (limit reached)"
		}
		w.emitOmission("svg_failed", label, "")
		return
	}
	w.state.svgCount++
	compiled, err := CompileInlineSVG(n, w.state.styles)
	if err != nil || len(compiled.Bytes) == 0 || len(compiled.Bytes) > maxInlineSVGBytes {
		label := alt
		if label == "" {
			label = sanitizeAltText(compiled.AltText)
		}
		if label == "" {
			label = "Inline SVG diagram"
		}
		w.emitOmission("svg_failed", label, "")
		return
	}
	if alt == "" {
		alt = sanitizeAltText(compiled.AltText)
	}
	keyURL := w.state.registerAsset(InlineAsset{
		MimeType:    "image/svg+xml",
		Bytes:       compiled.Bytes,
		Width:       compiled.Width,
		Height:      compiled.Height,
		Transparent: compiled.Transparent,
		Alt:         alt,
		SHA256:      compiled.SHA256,
	})
	if keyURL == "" {
		label := alt
		if label == "" {
			label = "Inline SVG diagram (size budget exceeded)"
		}
		w.emitOmission("svg_failed", label, "")
		return
	}
	w.block("!["+alt+"]("+w.state.markAsset(keyURL)+")", "")
}

func isMeaningfulInlineSVG(svg *html.Node) bool {
	if svg == nil || svg.Type != html.ElementNode || !strings.EqualFold(svg.Data, "svg") {
		return false
	}
	if hasAttr(svg, "hidden") || hasHiddenInlineStyle(getAttr(svg, "style")) {
		return false
	}
	// Reject SVGs inside interactive controls or chrome regions.
	inFigure := false
	for p := svg.Parent; p != nil; p = p.Parent {
		if p.Type != html.ElementNode {
			continue
		}
		switch p.Data {
		case "button", "summary", "nav", "header", "footer":
			return false
		case "aside":
			if isSidebarNoiseAside(p) {
				return false
			}
		case "svg":
			// Nested SVG belongs to its outermost SVG.
			return false
		case "figure":
			inFigure = true
		}
	}

	role := strings.ToLower(strings.TrimSpace(getAttr(svg, "role")))
	ariaHidden := strings.EqualFold(getAttr(svg, "aria-hidden"), "true")
	alt := extractInlineSVGAlt(svg)
	hasLabel := alt != "" || getAttr(svg, "aria-labelledby") != ""
	isImgRole := role == "img" || role == "graphics-document"
	if ariaHidden && !(inFigure && isImgRole && hasLabel) {
		return false
	}

	attrW := parseSVGLength(getAttr(svg, "width"))
	attrH := parseSVGLength(getAttr(svg, "height"))
	_, _, vbWf, vbHf := parseSVGViewBox(getAttr(svg, "viewBox"))
	vbW, vbH := int(vbWf+0.5), int(vbHf+0.5)

	// Explicit tiny dimensions beat large viewBox (e.g. 18x18 icon with viewBox 256x256).
	if (attrW > 0 && attrW <= 4) || (attrH > 0 && attrH <= 4) {
		return false
	}
	if attrW > 0 && attrH > 0 && attrW <= 32 && attrH <= 32 {
		return false
	}

	effW, effH := attrW, attrH
	if effW <= 0 {
		effW = vbW
	}
	if effH <= 0 {
		effH = vbH
	}
	if (effW > 0 && effW <= 4) || (effH > 0 && effH <= 4) {
		return false
	}
	if effW > 0 && effH > 0 && effW <= 32 && effH <= 32 {
		return false
	}

	prims, hasText := countSVGPrimitives(svg)
	if prims == 0 && !hasText {
		// An explicit diagram SVG (in <figure> or role="img" with label & diagram size)
		// that has zero drawable geometry (e.g. script-only) must reach CompileInlineSVG
		// so it fails honestly as svg_failed rather than vanishing silently.
		if (inFigure || (isImgRole && hasLabel)) && (effW > 32 || effH > 32) {
			return true
		}
		return false
	}
	if inFigure {
		return true
	}
	if isImgRole && (hasLabel || effW > 32 || effH > 32) {
		return true
	}
	idClass := getAttr(svg, "id") + " " + getAttr(svg, "class")
	if svgDiagramRe.MatchString(idClass) && (effW > 32 || effH > 32 || prims >= 2) {
		return true
	}
	if svgIconClassRe.MatchString(idClass) && effW <= 48 && effH <= 48 {
		return false
	}
	if hasLabel && (effW >= 48 || effH >= 48) {
		return true
	}
	if (effW >= 64 && effH >= 48) || (effW*effH >= 4096) {
		return prims >= 2 || hasText
	}
	return false
}

func countSVGPrimitives(svg *html.Node) (prims int, hasText bool) {
	var walk func(*html.Node, bool)
	walk = func(n *html.Node, inDefs bool) {
		if n.Type == html.ElementNode {
			local := strings.ToLower(n.Data)
			if local == "defs" || local == "marker" || local == "pattern" || local == "clippath" || local == "mask" {
				inDefs = true
			}
			if !inDefs {
				switch local {
				case "path", "rect", "circle", "ellipse", "line", "polyline", "polygon", "use":
					prims++
				case "text", "tspan":
					if strings.TrimSpace(collectPlainNodeText(n)) != "" {
						hasText = true
					}
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c, inDefs)
		}
	}
	walk(svg, false)
	return prims, hasText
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

func (w *articleWriter) renderCanvas(n *html.Node) {
	if isElementVisuallyHidden(n) {
		return
	}
	cw := parseSVGLength(getAttr(n, "width"))
	ch := parseSVGLength(getAttr(n, "height"))
	if (cw > 0 && cw <= 4) || (ch > 0 && ch <= 4) || (cw > 0 && ch > 0 && cw <= 32 && ch <= 32) {
		return
	}
	label := strings.Join(strings.Fields(getAttr(n, "aria-label")), " ")
	if label == "" {
		label = strings.Join(strings.Fields(getAttr(n, "title")), " ")
	}
	fallback := strings.Join(strings.Fields(collectPlainNodeText(n)), " ")
	w.emitOmission("canvas", label, "")
	if fallback != "" && !genericJSOnlyRe.MatchString(fallback) && !loadingOnlyRe.MatchString(fallback) {
		mdFallback := escapeAuthoredBlockProse(fallback)
		if w.inTableCell {
			mdFallback = escapeAuthoredOmissionDirectives(fallback)
		}
		w.block(mdFallback, fallback)
	}
}

func (w *articleWriter) renderIframe(n *html.Node) {
	if isElementVisuallyHidden(n) {
		return
	}
	iw := parseSVGLength(getAttr(n, "width"))
	ih := parseSVGLength(getAttr(n, "height"))
	if (iw > 0 && iw <= 4) || (ih > 0 && ih <= 4) || (iw > 0 && ih > 0 && iw <= 32 && ih <= 32) {
		return
	}
	rawSrc := strings.TrimSpace(getAttr(n, "src"))
	if rawSrc == "" {
		rawSrc = strings.TrimSpace(getAttr(n, "data-src"))
	}
	if adIframeRe.MatchString(rawSrc) || adIframeRe.MatchString(getAttr(n, "class")+" "+getAttr(n, "id")) {
		return
	}
	resolved := resolveURL(w.base, rawSrc)
	label := strings.Join(strings.Fields(getAttr(n, "title")), " ")
	if label == "" {
		label = strings.Join(strings.Fields(getAttr(n, "aria-label")), " ")
	}
	if label == "" && resolved != "" {
		if u, err := url.Parse(resolved); err == nil && u.Hostname() != "" {
			label = "Embedded content (" + cleanDomain(u) + ")"
		}
	}
	w.emitOmission("embed", label, resolved)
}

func (w *articleWriter) renderMediaElement(n *html.Node) {
	if isElementVisuallyHidden(n) {
		return
	}
	kind := n.Data // "video" or "audio"
	label := strings.Join(strings.Fields(getAttr(n, "aria-label")), " ")
	if label == "" {
		label = strings.Join(strings.Fields(getAttr(n, "title")), " ")
	}
	rawSrc := strings.TrimSpace(getAttr(n, "src"))
	if rawSrc == "" {
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if c.Type == html.ElementNode && c.Data == "source" {
				if cand := strings.TrimSpace(getAttr(c, "src")); cand != "" {
					rawSrc = cand
					break
				}
			}
		}
	}
	resolved := resolveURL(w.base, rawSrc)
	w.emitOmission(kind, label, resolved)
}

func collectNoscriptHTML(ns *html.Node) string {
	var b strings.Builder
	for c := ns.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.TextNode {
			b.WriteString(c.Data)
		} else if c.Type == html.ElementNode {
			_ = html.Render(&b, c)
		}
	}
	return b.String()
}

func (w *articleWriter) extractNoscriptFallback(n *html.Node) (images []string, prose string) {
	raw := collectNoscriptHTML(n)
	if strings.TrimSpace(raw) == "" || len(raw) > maxNoscriptBytes {
		return nil, ""
	}
	ctxNode := &html.Node{Type: html.ElementNode, Data: "div", DataAtom: atom.Div}
	nodes, err := html.ParseFragment(strings.NewReader(raw), ctxNode)
	if err != nil {
		return nil, ""
	}
	var proseBuf strings.Builder
	var walk func(*html.Node)
	walk = func(cur *html.Node) {
		if cur.Type == html.TextNode {
			proseBuf.WriteString(cur.Data)
			return
		}
		if cur.Type == html.ElementNode {
			switch cur.Data {
			case "script", "style":
				return
			case "picture":
				sub := w.sub()
				sub.renderPictureDedup(cur, true)
				if md := strings.TrimSpace(sub.md.String()); md != "" {
					images = append(images, md)
				}
				return
			case "img":
				if md := w.formatImageNode(cur, "", true); md != "" {
					images = append(images, md)
				}
				return
			case "p", "div", "br", "li":
				if proseBuf.Len() > 0 {
					proseBuf.WriteByte(' ')
				}
			}
		}
		for c := cur.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	for _, node := range nodes {
		walk(node)
	}
	cleaned := strings.Join(strings.Fields(proseBuf.String()), " ")
	if cleaned != "" && (genericJSOnlyRe.MatchString(cleaned) || loadingOnlyRe.MatchString(cleaned)) {
		cleaned = ""
	}
	return images, cleaned
}

func (w *articleWriter) renderNoscript(n *html.Node) {
	images, cleaned := w.extractNoscriptFallback(n)
	for _, md := range images {
		w.sawVisual = true
		if w.inTableCell {
			w.write(md, "")
		} else {
			w.block(md, "")
		}
	}
	if cleaned != "" {
		mdCleaned := escapeAuthoredBlockProse(cleaned)
		if w.inTableCell {
			mdCleaned = escapeAuthoredOmissionDirectives(cleaned)
		}
		w.block(mdCleaned, cleaned)
	}
}

func isEmptyChartMount(n *html.Node) bool {
	if n == nil || n.Type != html.ElementNode || (n.Data != "div" && n.Data != "section") {
		return false
	}
	if isElementVisuallyHidden(n) {
		return false
	}
	idClass := getAttr(n, "id") + " " + getAttr(n, "class")
	hasStrong := chartStrongRe.MatchString(idClass) ||
		hasAttr(n, "data-vega-spec") || hasAttr(n, "data-vega-lite") ||
		hasAttr(n, "data-plotly") || hasAttr(n, "data-echarts") ||
		hasAttr(n, "data-highcharts") || hasAttr(n, "data-chartjs") ||
		hasAttr(n, "data-chart-spec")
	if !hasStrong {
		if !chartTokenRe.MatchString(idClass) {
			return false
		}
		// Require supporting evidence (figure parent, img role, explicit chart data attr, or explicit dimensions).
		inFig := n.Parent != nil && n.Parent.Type == html.ElementNode && n.Parent.Data == "figure"
		roleImg := strings.EqualFold(getAttr(n, "role"), "img") || strings.EqualFold(getAttr(n, "role"), "figure")
		hasDims := hasAttr(n, "data-chart") || strings.Contains(strings.ToLower(getAttr(n, "style")), "height:")
		if !inFig && !roleImg && !hasDims {
			return false
		}
	}
	// If it already contains an SVG, image, table, or substantive prose, it is NOT an empty mount.
	var (
		hasStaticContent bool
		textBuf          strings.Builder
	)
	var walk func(*html.Node)
	walk = func(cur *html.Node) {
		if hasStaticContent {
			return
		}
		if cur.Type == html.TextNode {
			textBuf.WriteString(cur.Data)
			return
		}
		if cur.Type == html.ElementNode {
			switch cur.Data {
			case "svg":
				if isMeaningfulInlineSVG(cur) {
					hasStaticContent = true
					return
				}
			case "img", "picture", "table", "blockquote", "pre", "iframe":
				hasStaticContent = true
				return
			case "noscript", "script", "style":
				return
			}
		}
		for c := cur.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	if hasStaticContent {
		return false
	}
	txt := strings.Join(strings.Fields(textBuf.String()), " ")
	if txt != "" && !loadingOnlyRe.MatchString(txt) {
		return false
	}
	return true
}

func (w *articleWriter) renderChartMountOmission(n *html.Node) {
	label := strings.Join(strings.Fields(getAttr(n, "aria-label")), " ")
	if label == "" {
		label = strings.Join(strings.Fields(getAttr(n, "title")), " ")
	}
	if label == "" {
		label = strings.Join(strings.Fields(getAttr(n, "data-title")), " ")
	}
	// If this wrapper contains a single <canvas>, inherit its aria-label and emit ONE omission.
	var canvasFallback string
	var noscripts []*html.Node
	var walk func(*html.Node)
	walk = func(cur *html.Node) {
		if cur.Type == html.ElementNode {
			if cur.Data == "canvas" {
				if label == "" {
					label = strings.Join(strings.Fields(getAttr(cur, "aria-label")), " ")
				}
				if fb := strings.Join(strings.Fields(collectPlainNodeText(cur)), " "); fb != "" {
					canvasFallback = fb
				}
				return
			}
			if cur.Data == "noscript" {
				noscripts = append(noscripts, cur)
				return
			}
		}
		for c := cur.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)

	var (
		fallbackImages []string
		fallbackProse  []string
		seenProse      = make(map[string]bool)
	)
	addProse := func(s string) {
		s = strings.TrimSpace(s)
		if s == "" || seenProse[s] || genericJSOnlyRe.MatchString(s) || loadingOnlyRe.MatchString(s) {
			return
		}
		seenProse[s] = true
		fallbackProse = append(fallbackProse, s)
	}
	addProse(canvasFallback)
	for _, ns := range noscripts {
		imgs, prose := w.extractNoscriptFallback(ns)
		fallbackImages = append(fallbackImages, imgs...)
		addProse(prose)
	}

	if len(fallbackImages) > 0 {
		w.sawVisual = true
		if w.state != nil {
			w.state.chartFallbackCount++
		}
		for _, md := range fallbackImages {
			if w.inTableCell {
				w.write(md, "")
			} else {
				w.block(md, "")
			}
		}
	} else {
		w.emitOmission("interactive_chart", label, "")
	}
	for _, prose := range fallbackProse {
		mdProse := escapeAuthoredBlockProse(prose)
		if w.inTableCell {
			mdProse = escapeAuthoredOmissionDirectives(prose)
		}
		w.block(mdProse, prose)
	}
}

func isSidebarNoiseAside(n *html.Node) bool {
	if n == nil || n.Type != html.ElementNode {
		return true
	}
	idClass := getAttr(n, "id") + " " + getAttr(n, "class")
	if sidebarAsideRe.MatchString(idClass) || noisePattern.MatchString(idClass) {
		if !calloutClassRe.MatchString(idClass) {
			return true
		}
	}
	// If it contains a <nav> or is mostly links, treat as sidebar chrome.
	var textLen, linkLen int
	hasNav := false
	var walk func(*html.Node, bool)
	walk = func(cur *html.Node, inLink bool) {
		if cur.Type == html.TextNode {
			l := len(strings.TrimSpace(cur.Data))
			textLen += l
			if inLink {
				linkLen += l
			}
			return
		}
		if cur.Type == html.ElementNode {
			if cur.Data == "nav" {
				hasNav = true
				return
			}
			if cur.Data == "a" {
				inLink = true
			}
		}
		for c := cur.FirstChild; c != nil; c = c.NextSibling {
			walk(c, inLink)
		}
	}
	walk(n, false)
	if hasNav {
		return true
	}
	if textLen > 0 && float64(linkLen)/float64(textLen) > 0.55 {
		return true
	}
	return textLen == 0
}

func isCalloutContainer(n *html.Node) bool {
	if n == nil || n.Type != html.ElementNode || (n.Data != "div" && n.Data != "section") {
		return false
	}
	cls := getAttr(n, "class")
	role := strings.ToLower(strings.TrimSpace(getAttr(n, "role")))
	if role == "note" {
		return true
	}
	for _, tok := range strings.Fields(strings.ToLower(cls)) {
		switch {
		case tok == "callout", tok == "admonition", tok == "markdown-alert",
			strings.HasPrefix(tok, "markdown-alert-"),
			strings.HasPrefix(tok, "admonition-"),
			strings.HasPrefix(tok, "callout-"):
			return true
		}
	}
	return false
}

func detectCalloutKind(n *html.Node) string {
	hint := strings.ToLower(getAttr(n, "class") + " " + getAttr(n, "data-callout") + " " + getAttr(n, "data-alert") + " " + getAttr(n, "role"))
	switch {
	case strings.Contains(hint, "caution") || strings.Contains(hint, "danger") || strings.Contains(hint, "error"):
		return "CAUTION"
	case strings.Contains(hint, "warning") || strings.Contains(hint, "warn"):
		return "WARNING"
	case strings.Contains(hint, "important"):
		return "IMPORTANT"
	case strings.Contains(hint, "tip") || strings.Contains(hint, "hint") || strings.Contains(hint, "success"):
		return "TIP"
	default:
		return "NOTE"
	}
}

func (w *articleWriter) renderCallout(n *html.Node, kind string) {
	inner := w.sub()
	inner.children(n)
	md, plain := strings.TrimSpace(inner.md.String()), strings.TrimSpace(inner.plain.String())
	if md == "" {
		return
	}
	lines := strings.Split(md, "\n")
	// Avoid duplicating an existing [!NOTE]/[!WARNING] marker.
	firstLine := strings.TrimSpace(lines[0])
	alreadyTagged := strings.HasPrefix(firstLine, "[!NOTE]") ||
		strings.HasPrefix(firstLine, "[!TIP]") ||
		strings.HasPrefix(firstLine, "[!IMPORTANT]") ||
		strings.HasPrefix(firstLine, "[!WARNING]") ||
		strings.HasPrefix(firstLine, "[!CAUTION]")
	var out []string
	if !alreadyTagged {
		out = append(out, "> [!"+kind+"]")
	}
	for _, line := range lines {
		if line == "" {
			out = append(out, ">")
		} else {
			out = append(out, "> "+line)
		}
	}
	w.block(strings.Join(out, "\n"), plain)
}

func (w *articleWriter) renderDetails(n *html.Node) {
	var summaryNode *html.Node
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && c.Data == "summary" {
			summaryNode = c
			break
		}
	}
	summaryText := "Details"
	if summaryNode != nil {
		sw := w.sub()
		sw.children(summaryNode)
		if t := strings.Join(strings.Fields(sw.plain.String()), " "); t != "" {
			summaryText = t
		}
	}
	body := w.sub()
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c == summaryNode {
			continue
		}
		body.render(c)
	}
	bodyMD := strings.TrimSpace(body.md.String())
	bodyPlain := strings.TrimSpace(body.plain.String())
	if bodyMD == "" {
		return
	}
	md := "<details>\n<summary>" + summaryText + "</summary>\n\n" + bodyMD + "\n\n</details>"
	plain := summaryText + "\n\n" + bodyPlain
	w.block(md, plain)
}

func (w *articleWriter) renderDefinitionList(n *html.Node) {
	var mdParts, plainParts []string
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type != html.ElementNode || isSkippedElement(c) {
			continue
		}
		switch c.Data {
		case "dt":
			inner := w.sub()
			inner.inInline = true
			inner.children(c)
			m := strings.Join(strings.Fields(inner.md.String()), " ")
			p := strings.Join(strings.Fields(inner.plain.String()), " ")
			if m != "" {
				if len(mdParts) > 0 {
					mdParts = append(mdParts, "")
					plainParts = append(plainParts, "")
				}
				mdParts = append(mdParts, "**"+m+"**")
				plainParts = append(plainParts, p)
			}
		case "dd":
			inner := w.sub()
			inner.inInline = true
			inner.children(c)
			m := strings.TrimSpace(inner.md.String())
			p := strings.TrimSpace(inner.plain.String())
			if m != "" {
				lines := strings.Split(m, "\n")
				for i := range lines {
					if i == 0 {
						lines[i] = ": " + lines[i]
					} else if lines[i] != "" {
						lines[i] = "  " + lines[i]
					}
				}
				mdParts = append(mdParts, strings.Join(lines, "\n"))
				plainParts = append(plainParts, p)
			}
		case "div":
			// HTML5 allows <div> grouping <dt>/<dd> pairs inside <dl>.
			inner := w.sub()
			inner.renderDefinitionList(c)
			if inner.md.Len() > 0 {
				if len(mdParts) > 0 {
					mdParts = append(mdParts, "")
					plainParts = append(plainParts, "")
				}
				mdParts = append(mdParts, inner.md.String())
				plainParts = append(plainParts, inner.plain.String())
			}
		}
	}
	if len(mdParts) > 0 {
		w.block(strings.Join(mdParts, "\n"), strings.Join(plainParts, "\n"))
	}
}

func isLegendContainer(n *html.Node) bool {
	if n == nil || n.Type != html.ElementNode || n.Data != "div" {
		return false
	}
	hint := strings.ToLower(getAttr(n, "class") + " " + getAttr(n, "aria-label"))
	if !strings.Contains(hint, "legend") {
		return false
	}
	spans := 0
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && c.Data == "span" {
			spans++
		}
	}
	return spans >= 2
}

func (w *articleWriter) renderLegend(n *html.Node) {
	var mdItems, plainItems []string
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type != html.ElementNode || isSkippedElement(c) {
			continue
		}
		inner := w.sub()
		inner.inInline = true
		inner.children(c)
		m := strings.Join(strings.Fields(inner.md.String()), " ")
		p := strings.Join(strings.Fields(inner.plain.String()), " ")
		if m != "" {
			mdItems = append(mdItems, m)
			plainItems = append(plainItems, p)
		}
	}
	if len(mdItems) > 0 {
		w.block(strings.Join(mdItems, " · "), strings.Join(plainItems, " · "))
	}
}

func isMermaidContainer(n *html.Node) bool {
	if n == nil || n.Type != html.ElementNode || (n.Data != "div" && n.Data != "pre") {
		return false
	}
	return hasClass(n, "mermaid")
}

func (w *articleWriter) renderMermaid(n *html.Node) {
	// If already SSR-rendered into an <svg>, capture the SVG figure cleanly!
	var foundSVG *html.Node
	var findSVG func(*html.Node)
	findSVG = func(cur *html.Node) {
		if foundSVG != nil {
			return
		}
		if cur.Type == html.ElementNode && cur.Data == "svg" && isMeaningfulInlineSVG(cur) {
			foundSVG = cur
			return
		}
		for c := cur.FirstChild; c != nil; c = c.NextSibling {
			findSVG(c)
		}
	}
	findSVG(n)
	if foundSVG != nil {
		w.renderInlineSVG(foundSVG)
		return
	}
	src := strings.TrimSpace(collectRawText(n))
	if src == "" {
		return
	}
	fence := codeMarker(src, 3)
	w.block(fence+"mermaid\n"+src+"\n"+fence, src)
}

func isKaTeXContainer(n *html.Node) bool {
	if n == nil || n.Type != html.ElementNode {
		return false
	}
	return hasClass(n, "katex-display") || hasClass(n, "katex")
}

func (w *articleWriter) renderKaTeX(n *html.Node) {
	display := hasClass(n, "katex-display")
	tex := findTeXAnnotation(n)
	if tex != "" {
		w.emitMath(tex, display)
		return
	}
	if mathNode := findFirstElement(n, "math"); mathNode != nil {
		w.renderMathML(mathNode, display || strings.EqualFold(getAttr(mathNode, "display"), "block"))
		return
	}
	if fallback := strings.Join(strings.Fields(collectPlainNodeText(n)), " "); fallback != "" {
		w.write(fallback, fallback)
	}
}

func isMathTeXScript(n *html.Node) (ok bool, display bool) {
	if n == nil || n.Type != html.ElementNode || n.Data != "script" {
		return false, false
	}
	rawType := strings.ToLower(strings.TrimSpace(getAttr(n, "type")))
	if rawType == "math/tex" {
		return true, false
	}
	if !strings.HasPrefix(rawType, "math/tex;") {
		return false, false
	}
	for _, param := range strings.Split(rawType[len("math/tex;"):], ";") {
		k, v, hasEq := strings.Cut(param, "=")
		if hasEq && strings.TrimSpace(k) == "mode" && strings.TrimSpace(v) == "display" {
			display = true
		}
	}
	return true, display
}

func collectMathScriptText(n *html.Node) string {
	if ok, _ := isMathTeXScript(n); !ok {
		return ""
	}
	var b strings.Builder
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type != html.TextNode {
			continue
		}
		if b.Len()+len(c.Data) > maxMathScriptBytes {
			return ""
		}
		b.WriteString(c.Data)
	}
	return strings.TrimSpace(b.String())
}

func isMathJaxSpan(n *html.Node) bool {
	if n == nil || n.Type != html.ElementNode {
		return false
	}
	return hasClass(n, "MathJax") || hasClass(n, "MathJax_Display") ||
		hasClass(n, "MathJax_Preview") || hasClass(n, "MathJax_SVG") ||
		hasClass(n, "MathJax_CHTML")
}

func (w *articleWriter) renderMathJax(n *html.Node) {
	display := hasClass(n, "MathJax_Display") || strings.EqualFold(getAttr(n, "display"), "true") || strings.EqualFold(getAttr(n, "display"), "block")
	// Scan consecutive MathJax v2 siblings (e.g. .MathJax_Preview + .MathJax + <script type="math/tex">)
	// and mark siblings consumed ONLY after successfully emitting the TeX expression once.
	var pairedSibs []*html.Node
	for sib := n.NextSibling; sib != nil; sib = sib.NextSibling {
		if sib.Type == html.CommentNode || (sib.Type == html.TextNode && strings.TrimSpace(sib.Data) == "") {
			continue
		}
		if sib.Type == html.ElementNode && isMathJaxSpan(sib) {
			if hasClass(sib, "MathJax_Display") {
				display = true
			}
			pairedSibs = append(pairedSibs, sib)
			continue
		}
		if ok, scriptDisplay := isMathTeXScript(sib); ok {
			if tex := collectMathScriptText(sib); tex != "" {
				if scriptDisplay {
					display = true
				}
				w.emitMath(tex, display)
				if w.state != nil {
					for _, ps := range pairedSibs {
						w.state.skipNodes[ps] = true
					}
					w.state.skipNodes[sib] = true
				}
				return
			}
		}
		break
	}
	if tex := strings.TrimSpace(getAttr(n, "data-tex")); tex != "" {
		w.emitMath(tex, display)
		return
	}
	if tex := findTeXAnnotation(n); tex != "" {
		w.emitMath(tex, display)
		return
	}
	if mathNode := findFirstElement(n, "math"); mathNode != nil {
		w.renderMathML(mathNode, display || strings.EqualFold(getAttr(mathNode, "display"), "block"))
		return
	}
	if label := strings.TrimSpace(getAttr(n, "aria-label")); label != "" {
		w.emitMath(label, display)
	}
}

func (w *articleWriter) renderMathScript(n *html.Node) {
	ok, display := isMathTeXScript(n)
	if !ok {
		return
	}
	tex := collectMathScriptText(n)
	if tex == "" {
		return
	}
	w.emitMath(tex, display)
}

func (w *articleWriter) renderMathML(n *html.Node, display bool) {
	if tex := findTeXAnnotation(n); tex != "" {
		w.emitMath(tex, display)
		return
	}
	linear := strings.Join(strings.Fields(linearizeMathML(n)), " ")
	if linear == "" {
		return
	}
	w.emitMath(linear, display)
}

func (w *articleWriter) emitMath(tex string, display bool) {
	tex = strings.TrimSpace(tex)
	if tex == "" {
		return
	}
	if display && !w.inTableCell {
		w.block("$$\n"+tex+"\n$$", tex)
		return
	}
	single := strings.Join(strings.Fields(tex), " ")
	w.write("$"+single+"$", single)
}

func findTeXAnnotation(n *html.Node) string {
	var found string
	var walk func(*html.Node)
	walk = func(cur *html.Node) {
		if found != "" || cur == nil {
			return
		}
		if cur.Type == html.ElementNode && strings.EqualFold(cur.Data, "annotation") {
			enc := strings.ToLower(strings.TrimSpace(getAttr(cur, "encoding")))
			if enc == "application/x-tex" || enc == "tex" || enc == "latex" || enc == "" {
				if txt := strings.TrimSpace(collectPlainNodeText(cur)); txt != "" {
					found = txt
					return
				}
			}
		}
		for c := cur.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return found
}

func findFirstElement(n *html.Node, tag string) *html.Node {
	var found *html.Node
	var walk func(*html.Node)
	walk = func(cur *html.Node) {
		if found != nil || cur == nil {
			return
		}
		if cur.Type == html.ElementNode && strings.EqualFold(cur.Data, tag) {
			found = cur
			return
		}
		for c := cur.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return found
}

func mathChildElements(n *html.Node) []*html.Node {
	var out []*html.Node
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode {
			out = append(out, c)
		}
	}
	return out
}

func linearizeMathML(n *html.Node) string {
	if n == nil {
		return ""
	}
	if n.Type == html.TextNode {
		return strings.TrimSpace(n.Data)
	}
	if n.Type != html.ElementNode {
		return ""
	}
	tag := strings.ToLower(n.Data)
	switch tag {
	case "annotation", "annotation-xml":
		return ""
	case "mfrac":
		kids := mathChildElements(n)
		if len(kids) >= 2 {
			return `\frac{` + linearizeMathML(kids[0]) + `}{` + linearizeMathML(kids[1]) + `}`
		}
	case "msup":
		kids := mathChildElements(n)
		if len(kids) >= 2 {
			return linearizeMathML(kids[0]) + "^{" + linearizeMathML(kids[1]) + "}"
		}
	case "msub":
		kids := mathChildElements(n)
		if len(kids) >= 2 {
			return linearizeMathML(kids[0]) + "_{" + linearizeMathML(kids[1]) + "}"
		}
	case "msubsup":
		kids := mathChildElements(n)
		if len(kids) >= 3 {
			return linearizeMathML(kids[0]) + "_{" + linearizeMathML(kids[1]) + "}^{" + linearizeMathML(kids[2]) + "}"
		}
	case "msqrt":
		var b strings.Builder
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			b.WriteString(linearizeMathML(c))
		}
		return `\sqrt{` + b.String() + `}`
	case "mo":
		op := strings.TrimSpace(collectPlainNodeText(n))
		if op == "=" || op == "+" || op == "-" || op == "−" || op == "<" || op == ">" || op == "≤" || op == "≥" || op == "→" {
			return " " + op + " "
		}
		return op
	}
	var b strings.Builder
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		b.WriteString(linearizeMathML(c))
	}
	return b.String()
}

// --- HTML Table -> GFM Pipe Table ---

func isCodeLayoutTable(tbl *html.Node) bool {
	rows := collectTableRows(tbl)
	if len(rows) != 1 {
		return false
	}
	var cells []*html.Node
	for c := rows[0].FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && (c.Data == "td" || c.Data == "th") {
			cells = append(cells, c)
		}
	}
	if len(cells) != 2 {
		return false
	}
	firstClass := getAttr(cells[0], "class")
	if !lineGutterRe.MatchString(firstClass) && findFirstElement(cells[0], "pre") == nil {
		return false
	}
	return lineGutterRe.MatchString(firstClass) && (findFirstElement(cells[1], "pre") != nil || findFirstElement(cells[1], "code") != nil)
}

func isSingleColLayoutTable(tbl *html.Node) bool {
	if findFirstElement(tbl, "thead") != nil || findFirstElement(tbl, "th") != nil {
		return false
	}
	rows := collectTableRows(tbl)
	if len(rows) == 0 {
		return true
	}
	maxCols := 0
	for _, tr := range rows {
		cols := 0
		for c := tr.FirstChild; c != nil; c = c.NextSibling {
			if c.Type == html.ElementNode && (c.Data == "td" || c.Data == "th") {
				cols++
			}
		}
		if cols > maxCols {
			maxCols = cols
		}
	}
	return maxCols <= 1
}

func collectTableRows(tbl *html.Node) []*html.Node {
	var headRows, bodyRows, footRows []*html.Node
	var walkSection func(*html.Node, *[]*html.Node)
	walkSection = func(sec *html.Node, dst *[]*html.Node) {
		for c := sec.FirstChild; c != nil; c = c.NextSibling {
			if c.Type == html.ElementNode && c.Data == "tr" && !isSkippedElement(c) {
				*dst = append(*dst, c)
			}
		}
	}
	for c := tbl.FirstChild; c != nil; c = c.NextSibling {
		if c.Type != html.ElementNode || isSkippedElement(c) {
			continue
		}
		switch c.Data {
		case "thead":
			walkSection(c, &headRows)
		case "tbody":
			walkSection(c, &bodyRows)
		case "tfoot":
			walkSection(c, &footRows)
		case "tr":
			bodyRows = append(bodyRows, c)
		}
	}
	out := make([]*html.Node, 0, len(headRows)+len(bodyRows)+len(footRows))
	out = append(out, headRows...)
	out = append(out, bodyRows...)
	out = append(out, footRows...)
	return out
}

func (w *articleWriter) renderTable(tbl *html.Node) {
	if isCodeLayoutTable(tbl) {
		rows := collectTableRows(tbl)
		var codeCell *html.Node
		idx := 0
		for c := rows[0].FirstChild; c != nil; c = c.NextSibling {
			if c.Type == html.ElementNode && (c.Data == "td" || c.Data == "th") {
				if idx == 1 {
					codeCell = c
					break
				}
				idx++
			}
		}
		if codeCell != nil {
			if pre := findFirstElement(codeCell, "pre"); pre != nil {
				w.render(pre)
				return
			}
			code := strings.TrimSuffix(collectRawText(codeCell), "\n")
			if strings.TrimSpace(code) != "" {
				fence := codeMarker(code, 3)
				w.block(fence+"\n"+code+"\n"+fence, code)
				return
			}
		}
	}

	if isSingleColLayoutTable(tbl) {
		w.sep = "\n\n"
		w.children(tbl)
		w.sep = "\n\n"
		return
	}

	var captionMD, captionPlain string
	for c := tbl.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && c.Data == "caption" {
			cw := w.sub()
			cw.inCaption = true
			cw.children(c)
			captionMD = strings.Join(strings.Fields(cw.md.String()), " ")
			captionPlain = strings.Join(strings.Fields(cw.plain.String()), " ")
			break
		}
	}

	var headNodes, bodyNodes, footNodes []*html.Node
	for c := tbl.FirstChild; c != nil; c = c.NextSibling {
		if c.Type != html.ElementNode || isSkippedElement(c) {
			continue
		}
		switch c.Data {
		case "thead":
			for tr := c.FirstChild; tr != nil; tr = tr.NextSibling {
				if tr.Type == html.ElementNode && tr.Data == "tr" && !isSkippedElement(tr) {
					headNodes = append(headNodes, tr)
				}
			}
		case "tbody":
			for tr := c.FirstChild; tr != nil; tr = tr.NextSibling {
				if tr.Type == html.ElementNode && tr.Data == "tr" && !isSkippedElement(tr) {
					bodyNodes = append(bodyNodes, tr)
				}
			}
		case "tfoot":
			for tr := c.FirstChild; tr != nil; tr = tr.NextSibling {
				if tr.Type == html.ElementNode && tr.Data == "tr" && !isSkippedElement(tr) {
					footNodes = append(footNodes, tr)
				}
			}
		case "tr":
			bodyNodes = append(bodyNodes, c)
		}
	}
	if len(headNodes) == 0 && len(bodyNodes) > 0 && rowIsAllTH(bodyNodes[0]) {
		headNodes = append(headNodes, bodyNodes[0])
		bodyNodes = bodyNodes[1:]
	}

	allRows := make([]*html.Node, 0, len(headNodes)+len(bodyNodes)+len(footNodes))
	allRows = append(allRows, headNodes...)
	allRows = append(allRows, bodyNodes...)
	allRows = append(allRows, footNodes...)
	if len(allRows) == 0 {
		return
	}

	type gridCell struct {
		md    string
		plain string
		align string
	}
	// Expand colspan / rowspan into a normalized 2D matrix so columns never shift left.
	grid := make([][]gridCell, len(allRows))
	occupied := make([]map[int]bool, len(allRows))
	for i := range occupied {
		occupied[i] = make(map[int]bool)
	}
	maxCols := 0
	for rIdx, tr := range allRows {
		col := 0
		for c := tr.FirstChild; c != nil; c = c.NextSibling {
			if c.Type != html.ElementNode || (c.Data != "th" && c.Data != "td") || isSkippedElement(c) {
				continue
			}
			for occupied[rIdx][col] {
				col++
			}
			cs := parseSpanAttr(c, "colspan", maxTableColSpan)
			rs := parseSpanAttr(c, "rowspan", maxTableRowSpan)
			mdCell, plainCell := w.renderTableCell(c)
			align := parseCellAlign(c)
			for len(grid[rIdx]) < col+cs {
				grid[rIdx] = append(grid[rIdx], gridCell{})
			}
			grid[rIdx][col] = gridCell{md: mdCell, plain: plainCell, align: align}
			for dr := 0; dr < rs && rIdx+dr < len(allRows); dr++ {
				for dc := 0; dc < cs; dc++ {
					occupied[rIdx+dr][col+dc] = true
					for len(grid[rIdx+dr]) < col+dc+1 {
						grid[rIdx+dr] = append(grid[rIdx+dr], gridCell{})
					}
				}
			}
			col += cs
			if col > maxCols {
				maxCols = col
			}
		}
	}
	if maxCols == 0 {
		return
	}
	for rIdx := range grid {
		for len(grid[rIdx]) < maxCols {
			grid[rIdx] = append(grid[rIdx], gridCell{})
		}
	}

	// Compute column alignments from first non-empty alignment in each column.
	aligns := make([]string, maxCols)
	for col := 0; col < maxCols; col++ {
		for rIdx := range grid {
			if grid[rIdx][col].align != "" {
				aligns[col] = grid[rIdx][col].align
				break
			}
		}
	}

	// Collapse multi-row <thead> into one GFM header row; synthesize empty header for headerless tables.
	headerCells := make([]string, maxCols)
	var headerPlain []string
	dataStart := len(headNodes)
	if len(headNodes) > 0 {
		for col := 0; col < maxCols; col++ {
			var parts []string
			for rIdx := 0; rIdx < len(headNodes); rIdx++ {
				if txt := grid[rIdx][col].md; txt != "" {
					parts = append(parts, txt)
				}
			}
			headerCells[col] = strings.Join(parts, "<br>")
		}
		for rIdx := 0; rIdx < len(headNodes); rIdx++ {
			var rowPlain []string
			for col := 0; col < maxCols; col++ {
				if p := grid[rIdx][col].plain; p != "" {
					rowPlain = append(rowPlain, p)
				}
			}
			if len(rowPlain) > 0 {
				headerPlain = append(headerPlain, strings.Join(rowPlain, " "))
			}
		}
	}

	var mdOut, plainOut strings.Builder
	if captionMD != "" {
		mdOut.WriteString("*" + captionMD + "*\n\n")
		plainOut.WriteString(captionPlain + "\n\n")
	}

	writePipeRow := func(cells []string) {
		mdOut.WriteString("| ")
		mdOut.WriteString(strings.Join(cells, " | "))
		mdOut.WriteString(" |")
	}
	writePipeRow(headerCells)
	mdOut.WriteByte('\n')

	sepCells := make([]string, maxCols)
	for col, al := range aligns {
		switch al {
		case "center":
			sepCells[col] = ":---:"
		case "right":
			sepCells[col] = "---:"
		case "left":
			sepCells[col] = ":---"
		default:
			sepCells[col] = "---"
		}
	}
	writePipeRow(sepCells)

	for _, line := range headerPlain {
		if plainOut.Len() > 0 && !strings.HasSuffix(plainOut.String(), "\n") {
			plainOut.WriteByte('\n')
		}
		plainOut.WriteString(line)
	}

	for rIdx := dataStart; rIdx < len(grid); rIdx++ {
		rowMD := make([]string, maxCols)
		var rowPlain []string
		hasAny := false
		for col := 0; col < maxCols; col++ {
			rowMD[col] = grid[rIdx][col].md
			if rowMD[col] != "" {
				hasAny = true
			}
			if p := grid[rIdx][col].plain; p != "" {
				rowPlain = append(rowPlain, p)
			}
		}
		if !hasAny {
			continue
		}
		mdOut.WriteByte('\n')
		writePipeRow(rowMD)
		if len(rowPlain) > 0 {
			if plainOut.Len() > 0 && !strings.HasSuffix(plainOut.String(), "\n") {
				plainOut.WriteByte('\n')
			}
			plainOut.WriteString(strings.Join(rowPlain, " "))
		}
	}

	if w.state != nil {
		w.state.tableCount++
	}
	w.block(mdOut.String(), plainOut.String())
}

func (w *articleWriter) renderTableCell(cell *html.Node) (string, string) {
	inner := w.sub()
	inner.inTableCell = true
	inner.children(cell)
	rawMD := strings.TrimSpace(inner.md.String())
	rawPlain := strings.Join(strings.Fields(inner.plain.String()), " ")
	if rawMD == "" {
		return "", rawPlain
	}
	// Replace paragraph/line breaks with explicit <br> tokens and escape literal pipes everywhere (including inside code).
	lines := strings.Split(rawMD, "\n")
	var kept []string
	for _, line := range lines {
		if t := strings.TrimSpace(line); t != "" {
			kept = append(kept, t)
		}
	}
	md := strings.Join(kept, "<br>")
	md = strings.ReplaceAll(md, "|", `\|`)
	return md, rawPlain
}

func rowIsAllTH(tr *html.Node) bool {
	count := 0
	for c := tr.FirstChild; c != nil; c = c.NextSibling {
		if c.Type != html.ElementNode || isSkippedElement(c) {
			continue
		}
		if c.Data == "td" {
			return false
		}
		if c.Data == "th" {
			count++
		}
	}
	return count > 0
}

func parseSpanAttr(n *html.Node, attr string, maxSpan int) int {
	v, err := strconv.Atoi(strings.TrimSpace(getAttr(n, attr)))
	if err != nil || v < 1 {
		return 1
	}
	if v > maxSpan {
		return maxSpan
	}
	return v
}

func parseCellAlign(n *html.Node) string {
	if a := strings.ToLower(strings.TrimSpace(getAttr(n, "align"))); a == "left" || a == "center" || a == "right" {
		return a
	}
	if m := textAlignRe.FindStringSubmatch(getAttr(n, "style")); m != nil {
		return strings.ToLower(m[1])
	}
	return ""
}

// --- Footnotes ---

func isFootnoteSection(n *html.Node) bool {
	if n == nil || n.Type != html.ElementNode {
		return false
	}
	if strings.EqualFold(getAttr(n, "role"), "doc-endnotes") || hasAttr(n, "data-footnotes") {
		return true
	}
	idClass := strings.ToLower(getAttr(n, "id") + " " + getAttr(n, "class"))
	return strings.Contains(idClass, "footnote") || strings.Contains(idClass, "endnote")
}

func isFootnoteBackref(a *html.Node, plain string) bool {
	cls := strings.ToLower(getAttr(a, "class"))
	role := strings.ToLower(getAttr(a, "role"))
	if strings.Contains(cls, "backref") || strings.Contains(cls, "reversefootnote") || role == "doc-backlink" || hasAttr(a, "data-footnote-backref") {
		return true
	}
	trimmed := strings.TrimSpace(plain)
	return trimmed == "↩" || trimmed == "↩︎" || trimmed == "↩️" || trimmed == "↑"
}

func (w *articleWriter) renderFootnoteRef(sup *html.Node) bool {
	var a *html.Node
	for c := sup.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && c.Data == "a" {
			a = c
			break
		}
	}
	if a == nil {
		return false
	}
	href := strings.TrimSpace(getAttr(a, "href"))
	cls := strings.ToLower(getAttr(sup, "class") + " " + getAttr(a, "class"))
	role := strings.ToLower(getAttr(a, "role"))
	isFn := strings.Contains(cls, "footnote") || role == "doc-noteref" || hasAttr(a, "data-footnote-ref") ||
		strings.HasPrefix(href, "#fn") || strings.HasPrefix(href, "#footnote") || strings.HasPrefix(href, "#note-")
	if !isFn {
		return false
	}
	num := strings.Trim(strings.Join(strings.Fields(collectPlainNodeText(a)), " "), "[]()")
	if num == "" {
		return false
	}
	w.write("[^"+num+"]", "["+num+"]")
	return true
}

// --- Lists ---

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
		item := w.sub()
		item.listItem = true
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
		if w.inFootnoteSection {
			if id := strings.TrimSpace(getAttr(c, "id")); id != "" {
				if num := extractFootnoteIDNumber(id); num != "" {
					marker = "[^" + num + "]: "
				}
			}
		}
		taskPrefix := ""
		if checked, isTask := findListItemCheckbox(c); isTask {
			if checked {
				taskPrefix = "[x] "
			} else {
				taskPrefix = "[ ] "
			}
		}
		indent := "\n" + strings.Repeat(" ", len(marker))
		w.write(marker+taskPrefix+strings.ReplaceAll(item.md.String(), "\n", indent),
			marker+taskPrefix+strings.ReplaceAll(item.plain.String(), "\n", indent))
		w.sep = "\n"
	}
	w.sep = "\n\n"
}

func findListItemCheckbox(li *html.Node) (checked bool, ok bool) {
	checkChild := func(parent *html.Node) (bool, bool) {
		for c := parent.FirstChild; c != nil; c = c.NextSibling {
			if c.Type == html.TextNode && strings.TrimSpace(c.Data) == "" {
				continue
			}
			if c.Type == html.ElementNode && c.Data == "input" && strings.EqualFold(strings.TrimSpace(getAttr(c, "type")), "checkbox") {
				return hasAttr(c, "checked"), true
			}
			if c.Type == html.ElementNode && c.Data == "p" && parent == li {
				for p := c.FirstChild; p != nil; p = p.NextSibling {
					if p.Type == html.TextNode && strings.TrimSpace(p.Data) == "" {
						continue
					}
					if p.Type == html.ElementNode && p.Data == "input" && strings.EqualFold(strings.TrimSpace(getAttr(p, "type")), "checkbox") {
						return hasAttr(p, "checked"), true
					}
					break
				}
			}
			break
		}
		return false, false
	}
	return checkChild(li)
}

func extractFootnoteIDNumber(id string) string {
	lower := strings.ToLower(id)
	for _, prefix := range []string{"fn-", "fn:", "fnref-", "footnote-", "user-content-fn-"} {
		if strings.HasPrefix(lower, prefix) {
			rest := strings.TrimSpace(id[len(prefix):])
			if rest != "" && len(rest) <= 16 {
				return rest
			}
		}
	}
	return ""
}

// --- Code Blocks ---

func isCodeHeaderContainer(n *html.Node) bool {
	if n == nil || n.Type != html.ElementNode || n.Data != "div" {
		return false
	}
	if !codeHeaderRe.MatchString(getAttr(n, "class")) {
		return false
	}
	// Only suppress when a sibling contains a <pre> code block.
	for sib := n.NextSibling; sib != nil; sib = sib.NextSibling {
		if sib.Type == html.ElementNode && (sib.Data == "pre" || findFirstElement(sib, "pre") != nil) {
			return true
		}
	}
	return false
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
		cls := getAttr(n, "class")
		if m := langClassRe.FindStringSubmatch(cls); m != nil {
			return text, strings.ToLower(m[1])
		}
		if m := brushLangRe.FindStringSubmatch(cls); m != nil {
			return text, strings.ToLower(m[1])
		}
		if m := hljsLangRe.FindStringSubmatch(cls); m != nil {
			cand := strings.ToLower(m[1])
			if cand != "hljs" && cand != "sourcecode" && languageRe.MatchString(cand) {
				return text, cand
			}
		}
		for _, attr := range []string{"data-language", "data-lang", "data-agent-language"} {
			if lang := strings.TrimSpace(getAttr(n, attr)); languageRe.MatchString(lang) {
				return text, strings.ToLower(lang)
			}
		}
		// Check preceding sibling code header (e.g., <div class="docs-code-header"><span>BibTeX</span>).
		for prev := n.PrevSibling; prev != nil; prev = prev.PrevSibling {
			if prev.Type == html.TextNode && strings.TrimSpace(prev.Data) == "" {
				continue
			}
			if prev.Type == html.ElementNode && codeHeaderRe.MatchString(getAttr(prev, "class")) {
				if lbl := strings.TrimSpace(collectPlainNodeText(prev)); languageRe.MatchString(lbl) {
					return text, strings.ToLower(lbl)
				}
			}
			break
		}
	}
	return text, ""
}

func isLineNumberGutter(el *html.Node) bool {
	if el == nil || el.Type != html.ElementNode {
		return false
	}
	if lineGutterRe.MatchString(getAttr(el, "class")) {
		return true
	}
	if hasAttr(el, "data-line-number") && el.FirstChild != nil && el.FirstChild == el.LastChild && el.FirstChild.Type == html.TextNode {
		if _, err := strconv.Atoi(strings.TrimSpace(el.FirstChild.Data)); err == nil {
			return true
		}
	}
	return false
}

func collectRawText(n *html.Node) string {
	var b strings.Builder
	isLine := func(el *html.Node) bool {
		return el != nil && el.Type == html.ElementNode && (el.Data == "div" || el.Data == "tr" ||
			el.Data == "span" && (hasAttr(el, "data-line") || getAttr(el, "class") == "line"))
	}
	var walk func(*html.Node)
	walk = func(cur *html.Node) {
		if cur.Type == html.TextNode {
			b.WriteString(cur.Data)
		} else if cur.Type == html.ElementNode {
			if isHiddenElement(cur) || isLineNumberGutter(cur) {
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

// --- Images & <picture> ---

func (w *articleWriter) renderPicture(pic *html.Node) {
	w.renderPictureDedup(pic, false)
}

func (w *articleWriter) renderPictureDedup(pic *html.Node, dedupeExisting bool) {
	var (
		imgNode     *html.Node
		bestSrc     string
		fallbackSrc string
	)
	for c := pic.FirstChild; c != nil; c = c.NextSibling {
		if c.Type != html.ElementNode {
			continue
		}
		switch c.Data {
		case "img":
			if imgNode == nil {
				imgNode = c
			}
		case "source":
			mediaAttr := strings.ToLower(getAttr(c, "media"))
			if strings.Contains(mediaAttr, "prefers-color-scheme") && strings.Contains(mediaAttr, "dark") {
				continue
			}
			typ := strings.ToLower(strings.TrimSpace(getAttr(c, "type")))
			if typ != "" && typ != "image/png" && typ != "image/jpeg" && typ != "image/webp" && typ != "image/avif" && typ != "image/gif" && typ != "image/svg+xml" {
				continue
			}
			ss := strings.TrimSpace(getAttr(c, "srcset"))
			if ss == "" {
				ss = strings.TrimSpace(getAttr(c, "data-srcset"))
			}
			if cand := pickSrcsetURL(ss, w.base); cand != "" {
				if bestSrc == "" && typ != "image/avif" {
					bestSrc = cand
				} else if fallbackSrc == "" {
					fallbackSrc = cand
				}
			}
		}
	}
	if bestSrc == "" {
		bestSrc = fallbackSrc
	}
	if imgNode != nil {
		if md := w.formatImageNode(imgNode, bestSrc, dedupeExisting); md != "" {
			w.sawVisual = true
			w.write(md, "")
		}
	} else if bestSrc != "" {
		if dedupeExisting && w.state != nil && w.state.emittedImgURLs[bestSrc] {
			return
		}
		w.sawVisual = true
		if w.state != nil {
			w.state.emittedImgURLs[bestSrc] = true
		}
		w.write("![]("+escapeRemoteMarkdownURL(bestSrc)+")", "")
	}
}

func (w *articleWriter) formatImageNode(img *html.Node, overrideSrc string, dedupeExisting bool) string {
	if hasAttr(img, "usemap") {
		return ""
	}
	if iw, err := strconv.Atoi(strings.TrimSpace(getAttr(img, "width"))); err == nil && iw > 0 && iw <= 32 {
		return ""
	}
	if ih, err := strconv.Atoi(strings.TrimSpace(getAttr(img, "height"))); err == nil && ih > 0 && ih <= 32 {
		return ""
	}
	alt := sanitizeAltText(getAttr(img, "alt"))

	// Try override from <picture><source> first, then srcset / lazy attrs / src.
	src := strings.TrimSpace(overrideSrc)
	if src == "" {
		if best := pickSrcsetURL(getAttr(img, "srcset"), w.base); best != "" {
			src = best
		}
	}
	if src == "" {
		for _, attr := range []string{"data-srcset", "data-lazy-srcset"} {
			if best := pickSrcsetURL(getAttr(img, attr), w.base); best != "" {
				src = best
				break
			}
		}
	}
	rawSrc := strings.TrimSpace(getAttr(img, "src"))
	if src == "" {
		// Prefer explicit lazy-load attributes over placeholder src (e.g. src="1x1.gif" data-src="/real.png").
		for _, attr := range []string{"data-src", "data-lazy-src", "data-original", "data-actualsrc", "data-image-src", "data-url"} {
			if cand := strings.TrimSpace(getAttr(img, attr)); cand != "" && !strings.HasPrefix(strings.ToLower(cand), "data:") {
				src = cand
				break
			}
		}
	}
	if src == "" && rawSrc != "" && !strings.HasPrefix(strings.ToLower(rawSrc), "data:") {
		src = rawSrc
	}

	// If only a data:image/* URI exists (e.g., inline data:image/svg+xml or base64 PNG), decode & archive it!
	if src == "" && strings.HasPrefix(strings.ToLower(rawSrc), "data:image/") {
		if w.state != nil {
			if asset, ok := decodeDataImageURI(rawSrc, maxInlineDataImageBytes); ok {
				if alt == "" {
					alt = sanitizeAltText(asset.Alt)
				}
				if keyURL := w.state.registerAsset(asset); keyURL != "" {
					return "![" + alt + "](" + w.state.markAsset(keyURL) + ")"
				}
			}
		}
		return ""
	}

	if src == "" {
		return ""
	}
	resolved := resolveURL(w.base, src)
	if resolved == "" {
		return ""
	}
	if w.state != nil {
		if dedupeExisting && w.state.emittedImgURLs[resolved] {
			return ""
		}
		w.state.emittedImgURLs[resolved] = true
	}
	return "![" + alt + "](" + escapeRemoteMarkdownURL(resolved) + ")"
}

func escapeRemoteMarkdownURL(raw string) string {
	return strings.NewReplacer(
		"[", "%5B",
		"]", "%5D",
		" ", "%20",
		"\t", "%09",
		"\n", "",
		"\r", "",
	).Replace(strings.TrimSpace(raw))
}

func sanitizeAltText(raw string) string {
	alt := strings.Join(strings.Fields(raw), " ")
	return strings.NewReplacer("[", "", "]", "").Replace(alt)
}

func formatMarkdownImage(img *html.Node, base *url.URL) string {
	w := articleWriter{base: base}
	return w.formatImageNode(img, "", false)
}

// pickSrcsetURL selects a Retina-sharp width candidate (targeting ~1400-1600w,
// capped at 2000w) or pixel-density candidate (preferring 2x) from an HTML srcset
// attribute without breaking URLs containing commas.
func pickSrcsetURL(srcset string, base *url.URL) string {
	srcset = strings.TrimSpace(srcset)
	if srcset == "" {
		return ""
	}
	type widthCand struct {
		url   string
		width int
	}
	type densityCand struct {
		url     string
		density float64
	}
	var wCands []widthCand
	var dCands []densityCand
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
		descLower := strings.ToLower(desc)
		switch {
		case strings.HasSuffix(descLower, "w"):
			if w, err := strconv.Atoi(strings.TrimSuffix(descLower, "w")); err == nil && w > 32 {
				wCands = append(wCands, widthCand{url: resolved, width: w})
			}
		case strings.HasSuffix(descLower, "x"):
			if d, err := strconv.ParseFloat(strings.TrimSuffix(descLower, "x"), 64); err == nil && d > 0 {
				dCands = append(dCands, densityCand{url: resolved, density: d})
			}
		case descLower == "":
			dCands = append(dCands, densityCand{url: resolved, density: 1.0})
		}
	}
	if len(wCands) > 0 {
		var bestGe1200, bestLe2000, bestOver2000 widthCand
		for _, c := range wCands {
			if c.width >= 1200 && c.width <= 2000 {
				if bestGe1200.url == "" || absInt(c.width-1600) < absInt(bestGe1200.width-1600) {
					bestGe1200 = c
				}
			}
			if c.width <= 2000 && c.width > bestLe2000.width {
				bestLe2000 = c
			}
			if c.width > 2000 && (bestOver2000.url == "" || c.width < bestOver2000.width) {
				bestOver2000 = c
			}
		}
		if bestGe1200.url != "" {
			return bestGe1200.url
		}
		if bestLe2000.url != "" {
			return bestLe2000.url
		}
		if bestOver2000.url != "" {
			return bestOver2000.url
		}
	}
	if len(dCands) > 0 {
		best := dCands[0]
		for _, c := range dCands[1:] {
			// Prefer density closest to 2x (capped at 3x), breaking ties toward higher density.
			if c.density <= 3.0 && (best.density > 3.0 || absFloat(c.density-2.0) < absFloat(best.density-2.0) || (absFloat(c.density-2.0) == absFloat(best.density-2.0) && c.density > best.density)) {
				best = c
			}
		}
		return best.url
	}
	return ""
}

func absInt(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

func absFloat(x float64) float64 {
	if x < 0 {
		return -x
	}
	return x
}
