package unfurl

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/user1303836/wzyrm/internal/config"
	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/events"
	"github.com/user1303836/wzyrm/internal/model"
	"github.com/user1303836/wzyrm/internal/storage"
)

func TestExtractArticleCleanMarkdownAndStripChrome(t *testing.T) {
	rawHTML := `<!doctype html>
<html>
<head>
  <title>Analog Filters Guide</title>
  <style>.nav { color: red; }</style>
</head>
<body>
  <header><nav><a href="/home">Home</a><a href="/pricing">Pricing</a></nav></header>
  <aside class="sidebar">Subscribe to our newsletter right now!</aside>
  <article>
    <h1>Designing Zero-Delay Feedback Filters</h1>
    <p>Modern audio DSP relies on <strong>zero-delay feedback</strong> topologies for crisp resonance and musical saturation across frequencies.</p>
    <h2>Key Properties</h2>
    <ul>
      <li>Preserves <em>analog</em> frequency warping characteristics</li>
      <li>Stable under rapid modulation of cutoff and Q</li>
    </ul>
    <blockquote>Always measure impulse responses against hardware references before shipping.</blockquote>
    <pre><code class="language-go">func step(x float64) float64 { return x * 0.5 }</code></pre>
    <p>Read the <a href="/notes/math">companion notes</a> for derivations.</p>
  </article>
  <footer>Copyright 2026 Noise Corp</footer>
  <script>console.log("hidden script text")</script>
</body>
</html>`

	base, _ := url.Parse("https://dsp.example.com/posts/zdf")
	md, plain := ExtractArticle(strings.NewReader(rawHTML), base)

	if !strings.Contains(md, "# Designing Zero-Delay Feedback Filters") {
		t.Fatalf("expected H1 heading in markdown:\n%s", md)
	}
	if !strings.Contains(md, "**zero-delay feedback**") || !strings.Contains(md, "*analog*") {
		t.Fatalf("expected inline formatting preserved:\n%s", md)
	}
	if !strings.Contains(md, "- Preserves") || !strings.Contains(md, "> Always measure") {
		t.Fatalf("expected list and blockquote preserved:\n%s", md)
	}
	if !strings.Contains(md, "```go\nfunc step(x float64)") {
		t.Fatalf("expected fenced code block with language:\n%s", md)
	}
	if !strings.Contains(md, "[companion notes](https://dsp.example.com/notes/math)") {
		t.Fatalf("expected resolved markdown link:\n%s", md)
	}
	for _, stripped := range []string{"Subscribe to our newsletter", "Copyright 2026", "hidden script text", "Pricing"} {
		if strings.Contains(md, stripped) || strings.Contains(plain, stripped) {
			t.Errorf("expected chrome %q stripped from extracted article", stripped)
		}
	}
}

func TestExtractArticleStructuredProse(t *testing.T) {
	base, _ := url.Parse("https://example.org/writing/notes")
	page := `<title>Site name</title><meta property="og:title" content="The Dawn of Liquid Software">
	<main><article class="post"><div class="post-header">
	  <h1>The Dawn of <span>LIQUID</span> Software!</h1>
	  <div class="post-byline"><a href="/author">Author</a> 3 min read</div>
	</div>
	<div class="article-body"><section class="prose">
	  <p>When editing <strong>software</strong> becomes <em>cheap</em>, the question is what to keep.</p>
	  <p>Read the <a href="../guide">guide</a> and try <code>run()</code> in a clean workspace.</p>
	  <h2 class="section-header"><a href="#ui">Liquid <!-- -->UI</a><a href="#ui">#</a></h2>
	  <ul><li>A design system</li><li><strong>Components</strong><ul><li>Inputs</li></ul></li></ul>
	  <ol start="3"><li><p>Sketch</p></li><li>Test</li></ol>
	  <blockquote><p>Keep this.</p><p>And <em>that</em>.</p></blockquote>
	  <pre><code class="language-go">if ready {
    run()
}</code></pre>
	  <hr><figure><img src="/ui.png" alt="Diagram"><figcaption>One possible layout.</figcaption></figure>
	</section></div></article><div class="comments">More discussion</div></main>`
	md, text := ExtractArticle(strings.NewReader(page), base)
	wantMD := "When editing **software** becomes *cheap*, the question is what to keep.\n\n" +
		"Read the [guide](https://example.org/guide) and try `run()` in a clean workspace.\n\n" +
		"## Liquid UI\n\n- A design system\n- **Components**\n  - Inputs\n\n3. Sketch\n4. Test\n\n" +
		"> Keep this.\n>\n> And *that*.\n\n```go\nif ready {\n    run()\n}\n```\n\n---\n\n" +
		"![Diagram](https://example.org/ui.png)\n\n*One possible layout.*"
	wantText := "When editing software becomes cheap, the question is what to keep.\n\n" +
		"Read the guide and try run() in a clean workspace.\n\nLiquid UI\n\n" +
		"- A design system\n- Components\n  - Inputs\n\n3. Sketch\n4. Test\n\n" +
		"Keep this.\n\nAnd that.\n\nif ready {\n    run()\n}\n\nOne possible layout."
	if md != wantMD || text != wantText {
		t.Fatalf("unexpected article\nmarkdown: %q\nplain: %q", md, text)
	}
}

func TestExtractArticleWhitespaceAndHeadings(t *testing.T) {
	page := `<title>Field &amp; Studio</title><main>
	  <div><div>Field — studio</div>
	    <div>Words<span> around </span><strong>  inline </strong><span> elements</span>.<br>
	    <br><br>Another&nbsp; paragraph<br>with a line break.</div>
	    <div><span>One</span> <span>two</span> <span>three</span>,<em> spaced </em>correctly.</div>
	    <div>More <a href="https://example.org"> links </a>here.</div>
	  </div>
	  <h1>Part I</h1><h2><a href="#next">¶</a>Next</h2><h3>Further</h3>
	  <h4>Depth</h4><h5>Details</h5><h6>Footnotes</h6>
	  <p>Field &amp; Studio</p>
	</main>`
	md, text := ExtractArticle(strings.NewReader(page), nil)
	wantMD := "Words around **inline** elements.\n\nAnother paragraph  \nwith a line break.\n\n" +
		"One two three, *spaced* correctly.\n\nMore [links](https://example.org) here.\n\n" +
		"# Part I\n\n## Next\n\n### Further\n\n#### Depth\n\n##### Details\n\n###### Footnotes\n\nField & Studio"
	wantText := "Words around inline elements.\n\nAnother paragraph\nwith a line break.\n\n" +
		"One two three, spaced correctly.\n\nMore links here.\n\n" +
		"Part I\n\nNext\n\nFurther\n\nDepth\n\nDetails\n\nFootnotes\n\nField & Studio"
	if md != wantMD || text != wantText {
		t.Fatalf("unexpected whitespace\nmarkdown: %q\nplain: %q", md, text)
	}
}

func TestExtractArticlePreservesLiteralCode(t *testing.T) {
	code := "    let a = 1;  \n\n\n\t// ```\n  return a;"
	page := `<article><pre data-language="TS"><code><span>` + code + `</span><br>done</code></pre>
	  <p>Here is <code>a` + "`" + `b</code> and an <a href="javascript:void(0)">unlinked label</a>.
	  A few more words to make this an article with a standalone code sample.</p></article>`
	md, text := ExtractArticle(strings.NewReader(page), nil)
	if !strings.HasPrefix(md, "````ts\n"+code+"\ndone\n````\n\nHere is ``a`b`` and an unlinked label.") ||
		!strings.HasPrefix(text, code+"\ndone\n\nHere is a`b and an unlinked label.") {
		t.Fatalf("code or spacing changed: %q / %q", md, text)
	}
}

func TestExtractArticleHighlightedCode(t *testing.T) {
	page := `<article><p>Examples from both code highlighters should retain their comments, empty lines and indentation.</p>
	<pre data-language="sh"><code><div class="ec-line"><div class="code"><span class="token comment"># first</span></div></div><div class="ec-line"><div class="code">  echo 1</div></div><div class="ec-line"><div class="code">
</div></div><div class="ec-line"><div class="code">echo 2</div></div></code></pre>
	<div data-agent-language="Ts"><div><pre><code><span data-line="">let a = 1</span>
<span data-line="">let b = 2</span><span data-line="">let c = a + b</span><button>Copy</button></code></pre></div></div>
	</article>`
	md, text := ExtractArticle(strings.NewReader(page), nil)
	first := "# first\n  echo 1\n\necho 2"
	second := "let a = 1\nlet b = 2\nlet c = a + b"
	if !strings.HasSuffix(md, "```sh\n"+first+"\n```\n\n```ts\n"+second+"\n```") ||
		!strings.HasSuffix(text, first+"\n\n"+second) {
		t.Fatalf("lost highlighted code: %q / %q", md, text)
	}
}

func TestExtractArticleLeadingMediaAndMetadata(t *testing.T) {
	prose := strings.Repeat("The main text of the article. ", 6)
	page := `<title>ÉTUDE</title><article>
	<figure><img src="https://example.org/cover.png"><figcaption>Opening scene</figcaption></figure>
	<h3>Étude!</h3><p class="postMetaInline">By an author</p><p>` + prose + `</p>
	<div class="postFooter--simple2">Share or subscribe</div></article>`
	md, text := ExtractArticle(strings.NewReader(page), nil)
	if md != "![](https://example.org/cover.png)\n\n*Opening scene*\n\n"+strings.TrimSpace(prose) ||
		text != "Opening scene\n\n"+strings.TrimSpace(prose) {
		t.Fatalf("unexpected lead or footer: %q / %q", md, text)
	}
	for _, first := range []string{"<ul><li>Settings</li></ul>", "<ol><li>Settings</li></ol>", "<blockquote>Settings</blockquote>", "<pre>Settings</pre>"} {
		page := "<title>Settings</title><article>" + first + "<p>" + prose + "</p></article>"
		md, text := ExtractArticle(strings.NewReader(page), nil)
		if !strings.Contains(md, "Settings") || !strings.Contains(text, "Settings") {
			t.Errorf("mistook %q for the title", first)
		}
	}
}

func TestExtractArticleLimitsAndNonArticles(t *testing.T) {
	if md, text := ExtractArticle(strings.NewReader("<main><p>A short preview.</p></main>"), nil); md != "" || text != "" {
		t.Fatalf("unexpected archive: %q / %q", md, text)
	}
	page := "<article><p>a" + strings.Repeat("界", maxArticleMarkdown/3+1) + "</p></article>"
	md, text := ExtractArticle(strings.NewReader(page), nil)
	if len(md) > maxArticleMarkdown || len(text) > maxArticlePlainText || len(text) < minArticleChars ||
		!utf8.ValidString(md) || !utf8.ValidString(text) {
		t.Fatalf("invalid size or encoding: %d and %d bytes", len(md), len(text))
	}
	if got := limitText("Étude \x96 “Room”", 11); got != "Étude – " {
		t.Fatalf("mixed UTF-8 and a legacy dash: %q", got)
	}
}

func TestArticleUsesDocumentBaseForRelativeResources(t *testing.T) {
	const page = `<!doctype html><head>
		<template><base href="/template/"></template>
		<base target="_blank"><base href="../edition/"><base href="/ignored/">
		<link rel="stylesheet" href="paper.css"><meta property="og:image" content="cover.png">
		</head><article><p>When driving ferric oxide tape past nominal flux levels, subtle third-order
		harmonics emerge alongside a response curve that rounds harsh digital transients.
		See the <a href="notes.html">studio notes</a> for details.</p>
		<img src="diagram.png" alt="Response curve"></article>`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/posts/guide/index.html":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, page)
		case "/posts/edition/paper.css":
			w.Header().Set("Content-Type", "text/css")
			fmt.Fprint(w, "article { color: black }")
		default:
			t.Errorf("unexpected article resource %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	worker := &Worker{client: srv.Client()}
	address := srv.URL + "/posts/guide/index.html"
	result, _, err := worker.fetchAndExtractLinkWithOptions(t.Context(), address, false)
	if err != nil {
		t.Fatal(err)
	}
	want := srv.URL + "/posts/edition/"
	if result.StyleStats.fetchedExternal != 1 {
		t.Errorf("expected to load paper.css, got %+v", result.StyleStats)
	}
	if result.ImageURL != want+"cover.png" || result.CanonicalURL != address {
		t.Errorf("cover %q, page %q", result.ImageURL, result.CanonicalURL)
	}
	base, _ := url.Parse(address)
	md, _ := ExtractArticle(strings.NewReader(page), base)
	for _, text := range []string{result.ArticleMarkdown, md} {
		if !strings.Contains(text, want+"diagram.png") || !strings.Contains(text, want+"notes.html") {
			t.Errorf("wrong article links: %s", text)
		}
	}
}

func TestUnfurlStoresArticleAndFTS5SearchesBodyText(t *testing.T) {
	ctx := context.Background()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><html><head>
			<meta property="og:title" content="Cassette Saturation Notes">
			<meta property="og:description" content="Tape hysteresis curves">
		</head><body><main>
			<h1>Cassette Saturation Notes</h1>
			<p>When driving ferric oxide tape past nominal flux levels, subtle third-order harmonics emerge alongside a uniquePhraseMagnetophon response curve that rounds harsh digital transients.</p>
		</main></body></html>`))
	}))
	defer srv.Close()

	cfg := config.Default()
	cfg.SetDataDir(t.TempDir())
	database, err := db.Open(cfg.DBPath())
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer database.Close()

	storeMgr, err := storage.NewManager(cfg)
	if err != nil {
		t.Fatalf("storage.NewManager: %v", err)
	}
	bus := events.NewBus()
	w := NewWorker(true, database, storeMgr, bus)
	w.client = srv.Client()

	ch, _ := database.GetChannel(ctx, "notes")
	item, _, err := database.CreateItem(ctx, db.CreateItemInput{
		ChannelID: ch.ID,
		Body:      "Read later " + srv.URL + "/tape-guide",
	})
	if err != nil {
		t.Fatalf("CreateItem: %v", err)
	}

	w.drain(ctx)

	got, err := database.GetItem(ctx, item.ID)
	if err != nil {
		t.Fatalf("GetItem: %v", err)
	}
	if len(got.Links) != 1 || got.Links[0].Title != "Cassette Saturation Notes" ||
		!strings.HasPrefix(got.Links[0].ArticleMarkdown, "When driving") ||
		!strings.HasPrefix(got.Links[0].ArticleText, "When driving") {
		t.Fatalf("expected a separate title and stored article body, got %+v", got.Links)
	}

	for _, term := range []string{"uniquePhraseMagnetophon", "Cassette"} {
		results, err := database.Search(ctx, db.ParseSearchQuery(term))
		if err != nil {
			t.Fatalf("Search: %v", err)
		}
		if len(results) != 1 || results[0].ID != item.ID {
			t.Fatalf("expected FTS5 search for %q to match archived article, got %d results", term, len(results))
		}
	}
}

func TestExtractArticleRichTablesMathMermaidCalloutsDetailsOmissionsAndTruncation(t *testing.T) {
	base, _ := url.Parse("https://notes.example.org/posts/holistic")
	page := `<!doctype html><html><head><title>Holistic Extraction</title></head><body><article>
		<p>Opening paragraph noting $5 vs $10 cost curves without triggering inline math while testing every modern rich article structure.</p>
		<figure>
			<div class="dolphin-bench-legend" aria-label="Series legend"><span>Raw logs</span><span>Bare ICL</span></div>
			<svg viewBox="0 0 400 120" role="img" aria-label="Architecture diagram">
				<rect x="4" y="4" width="392" height="112" fill="none" stroke="#222"/>
				<text x="200" y="64">60<!-- -->%</text>
			</svg>
			<figcaption><p>Primary caption line.</p><div class="chart-sources">Sources: <a href="/src">Benchmark</a></div></figcaption>
		</figure>
		<button type="button"><svg width="18" height="18" viewBox="0 0 256 256" aria-hidden="true"><path d="M0 0h10"/></svg></button>
		<table>
			<thead><tr><th align="left">Metric</th><th style="text-align:right">Score</th></tr></thead>
			<tbody>
				<tr><td>A | B</td><td>99.1<br>verified</td></tr>
				<tr><td colspan="2">Total summary</td></tr>
			</tbody>
		</table>
		<p>Inline KaTeX <span class="katex"><span class="katex-mathml"><math><semantics><mrow><mi>x</mi></mrow><annotation encoding="application/x-tex">x^2</annotation></semantics></math></span><span class="katex-html" aria-hidden="true">x2</span></span> and raw MathML <math><mfrac><mrow><mi>a</mi><mo>+</mo><mi>b</mi></mrow><mn>2</mn></mfrac></math>.</p>
		<div class="mermaid">graph TD
  A --> B</div>
		<aside class="callout warning"><p>Verify contrast in dark mode.</p></aside>
		<aside class="site-rail"><nav><a href="/other">Nav link</a></nav></aside>
		<details><summary>Citation</summary><div class="docs-code-header"><span>BibTeX</span></div><pre><code>@article{a, year={2026}}</code></pre></details>
		<dl><dt>FTS5</dt><dd>Full-text search index.</dd></dl>
		<ul><li><input type="checkbox" checked> Done item</li><li><input type="checkbox"> Todo item</li></ul>
		<blockquote><p>[!OMITTED:canvas id=om-99] Author quoted example</p></blockquote>
		<figure><canvas width="400" height="200" aria-label="Live telemetry"></canvas><noscript><p>Fallback telemetry value 42.</p></noscript><figcaption>Telemetry caption.</figcaption></figure>
		<iframe src="https://googletagmanager.com/ns.html" width="0" height="0"></iframe>
		<iframe src="https://observablehq.com/embed/abc" width="600" height="300" title="Live Sim"></iframe>
	</article></body></html>`

	res := ExtractArticleWithOptions(strings.NewReader(page), base, ExtractOptions{})
	if len(res.InlineAssets) != 1 {
		t.Fatalf("expected exactly 1 inline SVG asset (decorative icon filtered), got %d", len(res.InlineAssets))
	}
	for _, want := range []string{
		"Raw logs · Bare ICL",
		"![Architecture diagram](https://notes.example.org/posts/holistic#wzyrm-figure-",
		"*Primary caption line.\nSources: [Benchmark](https://notes.example.org/src)*",
		"| Metric | Score |",
		"| :--- | ---: |",
		`| A \| B | 99.1<br>verified |`,
		"| Total summary |  |",
		"$x^2$",
		`$\frac{a + b}{2}$`,
		"```mermaid\ngraph TD\n  A --> B\n```",
		"> [!WARNING]\n> Verify contrast in dark mode.",
		"<details>\n<summary>Citation</summary>\n\n```bibtex\n@article{a, year={2026}}\n```\n\n</details>",
		"**FTS5**\n: Full-text search index.",
		"- [x] Done item\n- [ ] Todo item",
		`> \[!OMITTED:canvas id=om-99] Author quoted example`,
		"> [!OMITTED:canvas id=om-1] Live telemetry",
		"Fallback telemetry value 42.",
		"> [!OMITTED:embed id=om-2] Live Sim ([Open original](https://observablehq.com/embed/abc))",
	} {
		if !strings.Contains(res.Markdown, want) {
			t.Errorf("markdown missing %q\nfull markdown:\n%s", want, res.Markdown)
		}
	}
	if strings.Contains(res.Markdown, "Nav link") || strings.Contains(res.Markdown, "googletagmanager") {
		t.Errorf("chrome or tracker leaked into markdown:\n%s", res.Markdown)
	}
	if strings.Contains(res.PlainText, "id=om-1") || strings.Contains(res.PlainText, "id=om-2") ||
		!strings.Contains(res.PlainText, "Author quoted example") ||
		!strings.Contains(res.PlainText, "Fallback telemetry value 42.") ||
		!strings.Contains(res.PlainText, "Telemetry caption.") {
		t.Errorf("plainText parity violated:\n%s", res.PlainText)
	}

	// Verify HTML truncation sentinel appends balanced truncation marker within caps.
	trunc := ExtractArticleWithOptions(strings.NewReader(page), base, ExtractOptions{HTMLTruncated: true})
	if !trunc.Truncated || !strings.Contains(trunc.Markdown, "> [!OMITTED:truncated ") || len(trunc.Markdown) > maxArticleMarkdown {
		t.Fatalf("expected balanced truncation marker, got truncated=%v len=%d", trunc.Truncated, len(trunc.Markdown))
	}
}

func TestTruncateMarkdownBalancedFourBacktickFenceAndNestedDetails(t *testing.T) {
	base, _ := url.Parse("https://notes.example.org/posts/trunc")

	// 1. 4-backtick code fence (triggered by literal mid-line ``` inside pre > code.language-md).
	var codeBuf strings.Builder
	codeBuf.WriteString("Example literal ``` marker mid-line\n")
	for i := 0; i < 6600; i++ {
		codeBuf.WriteString("Recorded entry plus a trace line.\n")
	}
	fencePage := `<!doctype html><html><head><title>Fence Trunc</title></head><body><article><p>Introductory paragraph with plenty of prose context for clean readability selection before the oversized fenced trace log begins.</p><pre><code class="language-md">` + codeBuf.String() + `</code></pre></article></body></html>`
	res := ExtractArticleWithOptions(strings.NewReader(fencePage), base, ExtractOptions{})
	if !res.Truncated {
		t.Fatalf("expected markdown truncation on oversized 4-backtick code block")
	}
	if len(res.Markdown) > maxArticleMarkdown || !utf8.ValidString(res.Markdown) {
		t.Fatalf("truncated markdown invalid or over cap: len=%d valid=%v", len(res.Markdown), utf8.ValidString(res.Markdown))
	}
	lines := strings.Split(res.Markdown, "\n")
	mask := db.FencedLineMask(lines)
	if mask[len(lines)-1] {
		t.Fatalf("truncation notice trapped inside unclosed code fence! tail:\n%s", strings.Join(lines[max(0, len(lines)-6):], "\n"))
	}
	if !strings.Contains(res.Markdown, "\n````\n\n> [!OMITTED:truncated ") {
		t.Fatalf("expected 4-backtick closer immediately before truncation notice; tail:\n%s", strings.Join(lines[max(0, len(lines)-6):], "\n"))
	}
	oms := db.ParseArticleOmissions(model.LinkEmbed{URL: base.String(), ArticleMarkdown: res.Markdown, Status: "ready"})
	if len(oms) != 1 || oms[0].Kind != "truncated" {
		t.Fatalf("expected exactly 1 truncated omission, got %+v", oms)
	}
	if strings.Contains(res.PlainText, "id=om-") || strings.Contains(res.PlainText, "[!OMITTED:") {
		t.Fatalf("synthetic truncation notice leaked into plain text")
	}

	// 2. Two nested <details> blocks truncated mid-body must close BOTH disclosures before notice.
	var detBuf strings.Builder
	for i := 0; i < 2800; i++ {
		fmt.Fprintf(&detBuf, "<p>Nested disclosure paragraph %d with sufficient repeatable text to cross the two hundred kilobyte markdown limit cleanly.</p>\n", i)
	}
	detailsPage := `<!doctype html><html><head><title>Nested Details</title></head><body><article><p>Opening prose explaining nested disclosures in this archived engineering document.</p><details><summary>Outer section</summary><details><summary>Inner section</summary>` + detBuf.String() + `</details></details></article></body></html>`
	dRes := ExtractArticleWithOptions(strings.NewReader(detailsPage), base, ExtractOptions{})
	if !dRes.Truncated || len(dRes.Markdown) > maxArticleMarkdown {
		t.Fatalf("expected truncated nested details within cap, got truncated=%v len=%d", dRes.Truncated, len(dRes.Markdown))
	}
	if opens, closes := strings.Count(dRes.Markdown, "<details>"), strings.Count(dRes.Markdown, "</details>"); opens != 2 || closes != 2 {
		t.Fatalf("nested details unbalanced: opens=%d closes=%d", opens, closes)
	}
	lastClose := strings.LastIndex(dRes.Markdown, "</details>")
	noticeIdx := strings.Index(dRes.Markdown, "> [!OMITTED:truncated ")
	if noticeIdx < 0 || noticeIdx < lastClose {
		t.Fatalf("truncation notice must appear after both </details> closers (lastClose=%d noticeIdx=%d)", lastClose, noticeIdx)
	}
	dOms := db.ParseArticleOmissions(model.LinkEmbed{URL: base.String(), ArticleMarkdown: dRes.Markdown, Status: "ready"})
	if len(dOms) != 1 || dOms[0].Kind != "truncated" {
		t.Fatalf("expected 1 truncated omission for nested details, got %+v", dOms)
	}
}

func TestShortSemanticArticlesWithFigureTableOrCanvasPreservedAndChromeRejected(t *testing.T) {
	base, _ := url.Parse("https://notes.example.org/posts/short")

	// 1. Short <article> with only an SVG figure + caption.
	svgOnly := `<!doctype html><html><head><title>Rain</title></head><body><article><h1>Rain</h1><figure><svg width="300" height="120" viewBox="0 0 300 120" role="img" aria-label="Rain chart"><rect width="300" height="120" fill="#222"/><text x="20" y="60" fill="#fff">40mm</text></svg><figcaption>Annual rainfall</figcaption></figure></article></body></html>`
	svgRes := ExtractArticleWithOptions(strings.NewReader(svgOnly), base, ExtractOptions{})
	if len(svgRes.InlineAssets) != 1 || !strings.Contains(svgRes.Markdown, "![Rain chart]") || !strings.Contains(svgRes.Markdown, "Annual rainfall") {
		t.Fatalf("short SVG article dropped: assets=%d md=%q", len(svgRes.InlineAssets), svgRes.Markdown)
	}

	// 2. Short <article> with only a 2-column table.
	tblOnly := `<!doctype html><html><head><title>Rain</title></head><body><article><h1>Rain</h1><table><thead><tr><th>Month</th><th>Rain</th></tr></thead><tbody><tr><td>Jan</td><td>10mm</td></tr></tbody></table></article></body></html>`
	tblRes := ExtractArticleWithOptions(strings.NewReader(tblOnly), base, ExtractOptions{})
	if !strings.Contains(tblRes.Markdown, "| Month | Rain |") || !strings.Contains(tblRes.Markdown, "| Jan | 10mm |") {
		t.Fatalf("short table article dropped: md=%q", tblRes.Markdown)
	}

	// 3. Short <article> with only a visible canvas + caption.
	canvasOnly := `<!doctype html><html><head><title>Rain</title></head><body><article><h1>Rain</h1><figure><canvas width="400" height="200" aria-label="Temp graph"></canvas><figcaption>Temperature over time</figcaption></figure></article></body></html>`
	canvasRes := ExtractArticleWithOptions(strings.NewReader(canvasOnly), base, ExtractOptions{})
	if !strings.Contains(canvasRes.Markdown, "> [!OMITTED:canvas id=om-1] Temp graph") || !strings.Contains(canvasRes.PlainText, "Temperature over time") {
		t.Fatalf("short canvas article dropped: md=%q plain=%q", canvasRes.Markdown, canvasRes.PlainText)
	}

	// 4. Negative control: chrome-only page with SVG in <header>, canvas in <footer>, and tiny <main> teaser MUST still be rejected.
	chromeOnly := `<!doctype html><html><head><title>Nav</title></head><body>
		<header><svg width="300" height="120" viewBox="0 0 300 120" role="img" aria-label="Logo"><rect width="300" height="120" fill="#111"/></svg></header>
		<nav><a href="/a">Home</a><a href="/b">Docs</a><a href="/c">Pricing</a></nav>
		<main><p>Short teaser.</p></main>
		<footer><canvas width="300" height="100"></canvas></footer>
	</body></html>`
	chromeRes := ExtractArticleWithOptions(strings.NewReader(chromeOnly), base, ExtractOptions{})
	if chromeRes.Markdown != "" || len(chromeRes.InlineAssets) != 0 {
		t.Fatalf("chrome-only page must remain rejected, got md=%q assets=%d", chromeRes.Markdown, len(chromeRes.InlineAssets))
	}
}

func TestMathJaxV2ExtractionInlineDisplayPreviewAndStandalone(t *testing.T) {
	base, _ := url.Parse("https://notes.example.org/posts/mathjax")
	page := `<!doctype html><html><head><title>MathJax v2</title></head><body><article>
		<p>Inline rendered equation <span class="MathJax">FORMATTED_INLINE</span><script type="math/tex">E=mc^2</script> inside prose context.</p>
		<p>Preview plus rendered equation <span class="MathJax_Preview">PREVIEW_TEXT</span><span class="MathJax">FORMATTED_PREVIEW</span><script type="math/tex">a+b=c</script> after v2.</p>
		<div class="MathJax_Display"><span class="MathJax">FORMATTED_DISP</span></div><script type="math/tex; mode=display">\int_0^1 x^2\,dx = \frac{1}{3}</script>
		<p>Standalone inline <script type="math/tex">x^n + y^n = z^n</script> and standalone display:</p>
		<script type="math/tex; mode=display">\sum_{i=1}^n i</script>
		<script>window.evil = "DO_NOT_LEAK_JS";</script>
		<script type="application/json">{"secret":"DO_NOT_LEAK_JSON"}</script>
	</article></body></html>`

	res := ExtractArticleWithOptions(strings.NewReader(page), base, ExtractOptions{})
	for _, tc := range []struct {
		md    string
		plain string
	}{
		{"$E=mc^2$", "E=mc^2"},
		{"$a+b=c$", "a+b=c"},
		{"$$\n\\int_0^1 x^2\\,dx = \\frac{1}{3}\n$$", `\int_0^1 x^2\,dx = \frac{1}{3}`},
		{"$x^n + y^n = z^n$", "x^n + y^n = z^n"},
		{"$$\n\\sum_{i=1}^n i\n$$", `\sum_{i=1}^n i`},
	} {
		if got := strings.Count(res.Markdown, tc.md); got != 1 {
			t.Errorf("markdown count for %q = %d, want 1\nmd:\n%s", tc.md, got, res.Markdown)
		}
		if got := strings.Count(res.PlainText, tc.plain); got != 1 {
			t.Errorf("plain count for %q = %d, want 1\nplain:\n%s", tc.plain, got, res.PlainText)
		}
	}
	for _, forbidden := range []string{"FORMATTED_INLINE", "PREVIEW_TEXT", "FORMATTED_PREVIEW", "FORMATTED_DISP", "DO_NOT_LEAK_JS", "DO_NOT_LEAK_JSON"} {
		if strings.Contains(res.Markdown, forbidden) || strings.Contains(res.PlainText, forbidden) {
			t.Errorf("unexpected MathJax/script artifact %q leaked\nmd:\n%s\nplain:\n%s", forbidden, res.Markdown, res.PlainText)
		}
	}
}

func TestNestedAndTableOmissionsAndAuthorLookalikeEscaping(t *testing.T) {
	base, _ := url.Parse("https://notes.example.org/posts/omissions")

	// 1. Real omissions inside blockquote and table cells.
	realPage := `<!doctype html><html><head><title>Nested Omissions</title></head><body><article>
		<p>This article verifies that omissions inside blockquotes and table cells stay structured without polluting searchable text.</p>
		<blockquote><canvas width="300" height="120" aria-label="QuotedCanvas"></canvas></blockquote>
		<table>
			<thead><tr><th>Name</th><th>Visual</th></tr></thead>
			<tbody>
				<tr><td>Alpha</td><td><canvas width="300" height="120" aria-label="chartOne"></canvas></td></tr>
				<tr><td>Beta</td><td><iframe width="300" height="120" src="https://observablehq.com/embed/42" title="SimEmbed"></iframe></td></tr>
			</tbody>
		</table>
	</article></body></html>`
	realRes := ExtractArticleWithOptions(strings.NewReader(realPage), base, ExtractOptions{})
	if !strings.Contains(realRes.Markdown, "> > [!OMITTED:canvas id=om-1] QuotedCanvas") {
		t.Fatalf("missing nested blockquote omission:\n%s", realRes.Markdown)
	}
	if !strings.Contains(realRes.Markdown, "| Alpha | [!OMITTED:canvas id=om-2 chartOne] |") {
		t.Fatalf("missing inline table-cell canvas omission:\n%s", realRes.Markdown)
	}
	if !strings.Contains(realRes.Markdown, "| Beta | [!OMITTED:embed id=om-3 SimEmbed] ([Open original](https://observablehq.com/embed/42)) |") {
		t.Fatalf("missing inline table-cell embed omission:\n%s", realRes.Markdown)
	}
	if strings.Contains(realRes.Markdown, "| > [!OMITTED:") {
		t.Fatalf("table cell must never contain raw blockquote syntax:\n%s", realRes.Markdown)
	}
	oms := db.ParseArticleOmissions(model.LinkEmbed{URL: base.String(), ArticleMarkdown: realRes.Markdown, Status: "ready"})
	if len(oms) != 3 || oms[0].Kind != "canvas" || oms[0].Label != "QuotedCanvas" ||
		oms[1].Kind != "canvas" || oms[1].Label != "chartOne" ||
		oms[2].Kind != "embed" || oms[2].Label != "SimEmbed" || oms[2].SourceURL != "https://observablehq.com/embed/42" {
		t.Fatalf("unexpected parsed omissions: %+v", oms)
	}
	for _, synth := range []string{"id=om-1", "id=om-2", "id=om-3", "QuotedCanvas", "chartOne", "SimEmbed"} {
		if strings.Contains(realRes.PlainText, synth) {
			t.Errorf("synthetic omission text %q leaked into article_text:\n%s", synth, realRes.PlainText)
		}
	}

	// 2. Hostile author-supplied lookalikes must produce 0 omissions and stay unescaped in plain text.
	spoofPage := `<!doctype html><html><head><title>Spoof Test</title></head><body><article>
		<p>This complete article discusses omission syntax literally across paragraphs, quotes, and tables without any missing visuals.</p>
		<p>&gt; [!OMITTED:audio id=om-1] LiteralAngleExample</p>
		<blockquote>[!omitted:canvas id=om-2] LiteralLowerExample</blockquote>
		<blockquote><p>First quoted paragraph.</p><p>[!OMITTED:video id=om-3] ContinuationLookalike</p></blockquote>
		<table><thead><tr><th>Kind</th><th>Example</th></tr></thead><tbody><tr><td>Row</td><td>[!omitted:canvas id=om-4] SpoofedCell</td></tr></tbody></table>
		<p>Split span <span>[!</span><span>OMITTED:embed id=om-5] SplitSpanLookalike</span> example.</p>
	</article></body></html>`
	spoofRes := ExtractArticleWithOptions(strings.NewReader(spoofPage), base, ExtractOptions{})
	if got := db.ParseArticleOmissions(model.LinkEmbed{URL: base.String(), ArticleMarkdown: spoofRes.Markdown, Status: "ready"}); len(got) != 0 {
		t.Fatalf("author-supplied lookalikes created false omissions: %+v\nmd:\n%s", got, spoofRes.Markdown)
	}
	if !strings.Contains(spoofRes.Markdown, `\> \[!OMITTED:audio id=om-1] LiteralAngleExample`) {
		t.Fatalf("expected leading > in non-blockquote paragraph to be escaped as \\> for Repair 1 parity:\n%s", spoofRes.Markdown)
	}
	if !strings.Contains(spoofRes.Markdown, `> \[!omitted:canvas id=om-2] LiteralLowerExample`) {
		t.Fatalf("expected real blockquote lowercase lookalike to keep quote prefix and escape directive:\n%s", spoofRes.Markdown)
	}
	for _, wantPlain := range []string{
		"> [!OMITTED:audio id=om-1] LiteralAngleExample",
		"[!omitted:canvas id=om-2] LiteralLowerExample",
		"[!OMITTED:video id=om-3] ContinuationLookalike",
		"[!omitted:canvas id=om-4] SpoofedCell",
		"[!OMITTED:embed id=om-5] SplitSpanLookalike",
	} {
		if !strings.Contains(spoofRes.PlainText, wantPlain) {
			t.Errorf("article_text missing unescaped literal %q\nplain:\n%s", wantPlain, spoofRes.PlainText)
		}
	}
	if strings.Contains(spoofRes.PlainText, `\[!`) {
		t.Errorf("escape backslash leaked into article_text:\n%s", spoofRes.PlainText)
	}
}

func TestHiddenVisualsExcludedAndChartNoscriptImageExtracted(t *testing.T) {
	base, _ := url.Parse("https://notes.example.org/posts/vis")

	// P2-01: hidden inline styles, hidden attr, and aria-hidden must suppress false omissions.
	hiddenPage := `<!doctype html><html><head><title>Hidden Visuals</title></head><body><article>
		<p>Complete prose article containing several hidden DOM elements that must never trigger missing-content warnings in the archive.</p>
		<canvas width="320" height="80" style="display: none;"></canvas>
		<video style="display:none" src="/hidden.mp4"></video>
		<audio style="visibility: hidden !important;" src="/hidden.mp3"></audio>
		<iframe style="DISPLAY: NONE;" width="600" height="300" src="https://example.org/embed"></iframe>
		<div class="recharts-wrapper" style="visibility: collapse"></div>
		<svg width="300" height="120" viewBox="0 0 300 120" style="display: none;"><rect width="300" height="120" fill="#111"/></svg>
	</article></body></html>`
	hiddenRes := ExtractArticleWithOptions(strings.NewReader(hiddenPage), base, ExtractOptions{})
	if len(hiddenRes.InlineAssets) != 0 {
		t.Fatalf("hidden SVG produced asset: %+v", hiddenRes.InlineAssets)
	}
	if oms := db.ParseArticleOmissions(model.LinkEmbed{URL: base.String(), ArticleMarkdown: hiddenRes.Markdown, Status: "ready"}); len(oms) != 0 {
		t.Fatalf("hidden visuals produced false omissions: %+v\nmd:\n%s", oms, hiddenRes.Markdown)
	}

	// P2-02: chart mount with <noscript><img ...><p>...</p></noscript> extracts static image + prose once without interactive_chart omission.
	chartFallbackPage := `<!doctype html><html><head><title>Chart Fallback</title></head><body><article>
		<p>Article evaluating a static fallback image provided inside a chart mount's noscript container for full offline fidelity.</p>
		<figure>
			<div class="chart"><noscript><img src="/fallback.svg" alt="Fallback graph"><p>Graph for the display.</p></noscript></div>
			<figcaption>Figure caption here.</figcaption>
		</figure>
		<figure>
			<img src="/already-shown.png" alt="Already shown">
			<div class="recharts-wrapper"><noscript><img src="/already-shown.png" alt="Already shown"><p>Duplicate fallback summary.</p></noscript></div>
		</figure>
	</article></body></html>`
	fbRes := ExtractArticleWithOptions(strings.NewReader(chartFallbackPage), base, ExtractOptions{})
	if !strings.Contains(fbRes.Markdown, "![Fallback graph](https://notes.example.org/fallback.svg)") {
		t.Fatalf("noscript fallback chart image was discarded:\n%s", fbRes.Markdown)
	}
	if got := strings.Count(fbRes.Markdown, "Graph for the display."); got != 1 {
		t.Fatalf("expected fallback prose once in markdown, got %d:\n%s", got, fbRes.Markdown)
	}
	if got := strings.Count(fbRes.PlainText, "Graph for the display."); got != 1 {
		t.Fatalf("expected fallback prose once in plain text, got %d:\n%s", got, fbRes.PlainText)
	}
	// First chart mount was satisfied by /fallback.svg; second had its duplicate img deduped against sibling.
	if strings.Count(fbRes.Markdown, "https://notes.example.org/already-shown.png") != 1 {
		t.Fatalf("sibling image was not deduplicated:\n%s", fbRes.Markdown)
	}
	// Verify first figure did NOT emit a spurious interactive_chart omission (only second deduped empty mount could, if no new image).
	firstFigEnd := strings.Index(fbRes.Markdown, "Figure caption here.")
	if firstFigEnd < 0 || strings.Contains(fbRes.Markdown[:firstFigEnd], "[!OMITTED:interactive_chart") {
		t.Fatalf("chart with valid noscript static image emitted false interactive_chart omission:\n%s", fbRes.Markdown)
	}
}
