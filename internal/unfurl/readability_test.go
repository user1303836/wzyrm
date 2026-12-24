package unfurl

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/user1303836/wzyrm/internal/config"
	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/events"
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
