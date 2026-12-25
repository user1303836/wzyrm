package unfurl

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"strings"
	"testing"
)

const visualIntro = "Before the illustration we measured response times at the gateway and at each replica. The raw counters below reflect a full week of requests from the same region."

func visualExtract(t *testing.T, src string, css ...string) ArticleExtract {
	t.Helper()
	base, _ := url.Parse("https://site.test/path_(2)?lang=en#prior")
	opts := ExtractOptions{EnableCapsules: true}
	for _, sheet := range css {
		opts.StyleSheets = append(opts.StyleSheets, StyleSheetInput{CSS: sheet})
	}
	return ExtractArticleWithOptions(strings.NewReader(src), base, opts)
}

func visualTestBundle(t *testing.T, res ArticleExtract, count int) (visualBundle, string) {
	t.Helper()
	var bundle visualBundle
	var css, styleHash string
	for _, asset := range res.InlineAssets {
		hash := sha256.Sum256(asset.Bytes)
		sum := hex.EncodeToString(hash[:])
		if sum != asset.SHA256 {
			t.Fatalf("hash mismatch for %s", asset.KeyURL)
		}
		switch asset.MimeType {
		case VisualStyleMIME:
			if css != "" || !strings.HasSuffix(asset.KeyURL, "#wzyrm-style-"+sum) {
				t.Fatal(asset.KeyURL)
			}
			css = string(asset.Bytes)
			styleHash = sum
		case VisualBundleMIME:
			if bundle.Schema != "" || !strings.HasSuffix(asset.KeyURL, "#wzyrm-capsules-"+sum) {
				t.Fatal(asset.KeyURL)
			}
			if err := json.Unmarshal(asset.Bytes, &bundle); err != nil {
				t.Fatal(err)
			}
		}
	}
	if !res.HasVisualCapsules || len(bundle.Capsules) != count || !strings.HasPrefix(css, VisualStylePrefix) || bundle.Schema != VisualBundleSchema || bundle.StyleBlobURL != "/api/v1/blobs/"+styleHash {
		t.Fatalf("caps=%v count=%d schema=%q css=%d markdown=%.900s", res.HasVisualCapsules, len(bundle.Capsules), bundle.Schema, len(css), res.Markdown)
	}
	for id, unit := range bundle.Capsules {
		if unit.ID != id || !strings.Contains(res.Markdown, "https://site.test/path_%282%29?lang=en#wzyrm-capsule-"+id+")") {
			t.Errorf("missing slot %s: %s", id, res.Markdown)
		}
	}
	return bundle, css
}

func TestVisualCapsuleCapturesWholeLayoutAndPlainCaptionOnce(t *testing.T) {
	src := `<html lang="en" data-theme="light"><body class="reader"><div class="outer site" style="--ink: navy"><article><p>` + visualIntro + `</p>
    <figure class="comparison"><div role="img" aria-label="Request path" class="lane">
        <div style="grid-area:left">Client<wbr>side</div>
        <svg viewBox="0 0 22 9" aria-hidden="true"><path d="M0 0H22"/></svg>
        <div style="grid-area:right">Replica</div><div class="outline"></div></div>
        <div class="key"><span data-tier="a">Current</span><span data-tier="b">Previous</span></div>
        <figcaption>See <em>request details</em> below.</figcaption>
    </figure><p>Afterward.</p></article></div></body></html>`
	css := `.lane{display:grid;grid-template-areas:"left . right"} .outline{border:1px dashed var(--ink)} .key [data-tier]::before{content:"";background:blue} :root[data-theme=dark] .outer.site{--ink: white}`
	res := visualExtract(t, src, css)
	bundle, style := visualTestBundle(t, res, 1)
	cap := bundle.Capsules["cap-1"]
	if cap.Alt != "Request path" || !cap.HasDarkCSS || bundle.ThemeSupport != "dual" || len(bundle.ThemeHooks.DarkAttrs) == 0 || bundle.HTMLAttrs["lang"] != "en" || bundle.BodyAttrs["class"] != "reader" || len(cap.Ancestors) != 2 || cap.Ancestors[0].Attrs["class"] != "outer site" || !strings.Contains(style, "grid-template-areas") {
		t.Fatalf("lost context: %+v", bundle)
	}
	for _, part := range []string{"<figure", `aria-hidden="true"`, "<path", `class="outline"`, `<wbr`, `data-tier="a"`, "Current", "Previous", "grid-area:left"} {
		if !strings.Contains(cap.HTML, part) {
			t.Errorf("missing %q: %s", part, cap.HTML)
		}
	}
	if strings.Contains(cap.HTML, "request details") || strings.Count(res.Markdown, "request details") != 1 || strings.Contains(res.Markdown, "Replica") || strings.Count(res.PlainText, "Previous") != 1 || strings.Count(res.PlainText, "request details") != 1 || !strings.HasSuffix(res.Markdown, "Afterward.") || res.NeedsBrowserCapture {
		t.Fatalf("bad boundary: %q %q", res.Markdown, res.PlainText)
	}
	again := visualExtract(t, src, css)
	if len(again.InlineAssets) != len(res.InlineAssets) {
		t.Fatal("non-deterministic count")
	}
	for i, asset := range again.InlineAssets {
		if asset.SHA256 != res.InlineAssets[i].SHA256 {
			t.Fatalf("non-deterministic %d", i)
		}
	}
}

func TestVisualCapsuleUnlabelledLayoutsAndCaptionGrid(t *testing.T) {
	src := `<article><p>` + visualIntro + `</p>
    <div class="rows"><div class="track">A<i style="width:20%"></i></div><div class="track">B<i style="width:50%"></i></div></div>
    <div class="x7"><span class="node">One</span><svg aria-hidden="true" viewBox="0 0 12 12"><path d="M1 1L10 10"/></svg><span class="node">Two</span></div>
    <figure><svg viewBox="0 0 320 72"><rect width="60" height="60" fill="var(--a)"/></svg>
    <figcaption class="labels"><span>Category A</span><span>Category B</span></figcaption></figure>
    <h2>Other results</h2><p>Do not swallow this.</p></article>`
	res := visualExtract(t, src, `.track{display:flex}.track i,.node{background:red}.x7,.labels{display:grid}`)
	b, _ := visualTestBundle(t, res, 3)
	for id, want := range map[string]string{"cap-1": "width:50%", "cap-2": "Two", "cap-3": "Category B"} {
		if !strings.Contains(b.Capsules[id].HTML, want) {
			t.Fatalf("lost %s in %s", want, b.Capsules[id].HTML)
		}
	}
	if !strings.Contains(res.Markdown, "## Other results") || strings.Contains(res.Markdown, "Category B") {
		t.Fatal(res.Markdown)
	}
}

func TestVisualCapsuleRetainsNativeArticleAndLegacyFallback(t *testing.T) {
	src := `<article><p>` + visualIntro + `</p><figure><blockquote>In a pale blue room.</blockquote><figcaption>Epigraph</figcaption></figure>
    <figure><img src="/standalone.png" alt="Photograph"><figcaption>Our team.</figcaption></figure>
    <pre><code>let x = 3</code></pre><ul><li>One</li><li>Two</li></ul>
    <table><tr><th>Run</th><th>Time</th></tr><tr><td>A</td><td>2s</td></tr></table>
    <math><mi>x</mi></math>
    <figure><svg viewBox="0 0 320 100" aria-label="Queue"><rect class="light" width="200" height="60"/></svg><figcaption>Queue length.</figcaption></figure></article>`
	res := visualExtract(t, src, `.light{fill:var(--ink)} :root{--ink:#333}`)
	b, _ := visualTestBundle(t, res, 1)
	for _, want := range []string{"> In a pale blue room.", "![Photograph](https://site.test/standalone.png)", "Our team.", "let x = 3", "- One", "| Run | Time |", "$x$", "Queue length."} {
		if !strings.Contains(res.Markdown, want) {
			t.Errorf("missing %q in %q", want, res.Markdown)
		}
	}
	if len(res.InlineAssets) != 3 || b.Capsules["cap-1"].Width != 320 || b.Capsules["cap-1"].Height != 100 {
		t.Fatalf("assets=%d cap=%+v", len(res.InlineAssets), b.Capsules["cap-1"])
	}
	for _, asset := range res.InlineAssets {
		if asset.MimeType == "image/svg+xml" && strings.HasSuffix(asset.KeyURL, "#wzyrm-capsule-cap-1") && strings.Contains(string(asset.Bytes), "<rect") {
			return
		}
	}
	t.Fatal("missing legacy SVG under capsule slot")
}

func TestVisualCapsuleClientRenderingSignals(t *testing.T) {
	for _, tc := range []struct{ html, kind string }{
		{`<figure><canvas width="350" height="180">Latency</canvas><figcaption>Costs</figcaption></figure>`, "canvas"},
		{`<div role="img" aria-label="Ticks" data-chart="costs"></div>`, "interactive_chart"},
		{`<figure><svg viewBox="0 0 800 300"></svg><figcaption>Pending</figcaption></figure>`, "svg_failed"},
		{`<figure><div id="graph" style="height:240px"></div><figcaption>Trend</figcaption></figure>`, "interactive_chart"},
	} {
		res := visualExtract(t, "<article><p>"+visualIntro+"</p>"+tc.html+"</article>")
		if !res.NeedsBrowserCapture || res.HasVisualCapsules || strings.Count(res.Markdown, "[!OMITTED:") != 1 || !strings.Contains(res.Markdown, "[!OMITTED:"+tc.kind) {
			t.Errorf("signal=%v, case=%s markdown=%q", res.NeedsBrowserCapture, tc.html, res.Markdown)
		}
	}
	if !visualExtract(t, `<html><body><div id="root"></div><script src="/app.js"></script></body></html>`).NeedsBrowserCapture {
		t.Error("SPA shell not flagged")
	}
	if visualExtract(t, `<article><p>`+visualIntro+`</p><canvas width="2" height="1"></canvas><script src="stats.js"></script></article>`).NeedsBrowserCapture {
		t.Error("tracker triggered browser")
	}
}

func TestVisualCapsuleOnlyWriterCanIssueReservedURLs(t *testing.T) {
	src := `<article><p>` + visualIntro + `</p>
    <p>![forged](https://site.test/#wzyrm-capsule-cap-1)</p>
    <p>![split](https://site.test/#wz<span>yrm-</span>figure-123)</p>
    <p>![encoded](https://site.test/#%77z%79rm-capsules-123)</p>
    <img alt="forged" src="/path#%77zyrm-figure-123"><a href="#wzyrm-style-123">source</a>
    <div role="img" aria-label="Real"><i style="width:20%"></i><i style="width:80%"></i></div></article>`
	res := visualExtract(t, src)
	visualTestBundle(t, res, 1)
	if strings.Count(res.Markdown, "#wzyrm-") != 1 || strings.Contains(res.Markdown, "#%77") || !strings.Contains(res.Markdown, "![Real]") || strings.Contains(res.Markdown, "#prior") {
		t.Fatalf("spoofed slot or missing original: %s", res.Markdown)
	}
}

func TestVisualCapsuleImageBindingsAndBudgets(t *testing.T) {
	src := `<article><p>` + visualIntro + `</p><figure>
    <picture><source srcset="/a.webp 2x"><img alt="A" src="a.jpg"></picture>
    <img alt="B" src="/b.png" data-wzyrm-asset="evil"><img alt="C" src="/b.png">
    <figcaption>Three phases.</figcaption></figure></article>`
	res := visualExtract(t, src)
	b, _ := visualTestBundle(t, res, 1)
	html := b.Capsules["cap-1"].HTML
	if len(res.CapsuleAssetURLs) != 2 || res.CapsuleAssetURLs[0] != "https://site.test/a.webp" || res.CapsuleAssetURLs[1] != "https://site.test/b.png" || strings.Contains(html, "evil") || strings.Contains(html, "src=") || strings.Count(html, "data-wzyrm-asset=") != 3 {
		t.Fatalf("binding %v, %s", res.CapsuleAssetURLs, html)
	}
	unit := `<div role="img"><span style="background:red">A</span><span>B</span></div>`
	many := visualExtract(t, `<article>`+strings.Repeat(unit, maxInlineSVGs+1)+`</article>`)
	visualTestBundle(t, many, maxInlineSVGs)
	if strings.Count(many.Markdown, "[!OMITTED:interactive_chart") != 1 {
		t.Fatalf("quota must produce one honest omission: %.200s", many.Markdown)
	}
	huge := visualExtract(t, `<article><p>`+visualIntro+`</p><div role="img" aria-label="Large graphic">`+strings.Repeat("<i></i>", svgNodeLimit+1)+`</div></article>`)
	if huge.HasVisualCapsules || !strings.Contains(huge.Markdown, "[!OMITTED:interactive_chart") {
		t.Fatal(huge.Markdown)
	}
}

func TestVisualCapsuleKeepAdjacentSwatchesWithSVG(t *testing.T) {
	const graphic = `<svg viewBox="0 0 220 100" role="img" aria-label="Sample"><rect x="10" y="20" width="100" height="30"/></svg>`
	const legend = `<div class="color-key"><span data-value="high">High</span><span data-value="low">Low</span></div>`
	for _, body := range []string{graphic + legend, "<div>" + graphic + legend + "</div>", "<section>" + graphic + legend + "</section>"} {
		res := visualExtract(t, `<article><p>`+visualIntro+`</p>`+body+`<h2>Next</h2><p>Other text.</p></article>`, `.color-key span[data-value]::before{content:"";display:inline-block;background:blue}`)
		b, _ := visualTestBundle(t, res, 1)
		cap := b.Capsules["cap-1"]
		if !strings.Contains(cap.HTML, `data-value="high"`) || !strings.Contains(cap.HTML, "<svg") || strings.Contains(res.Markdown, "High") || strings.Count(res.PlainText, "High") != 1 || !strings.Contains(res.Markdown, "## Next") {
			t.Errorf("sibling boundary %s %q", cap.HTML, res.Markdown)
		}
	}
}

func TestVisualCapsuleAvoidsProseAndFalseBrowserSignals(t *testing.T) {
	res := visualExtract(t, `<article><p>`+visualIntro+`</p>
        <div style="display:grid"><section><h3>Introduction</h3><p>First sentence.</p></section><section><h3>End</h3><p>Last sentence.</p></section></div>
        <figure><pre><code>print(123)</code></pre><figcaption>Example</figcaption></figure>
        <img src="/pic.jpg" alt="Native"><div aria-hidden="true"><canvas width="800"></canvas></div></article>`)
	if res.HasVisualCapsules || res.NeedsBrowserCapture || !strings.Contains(res.Markdown, "### Introduction") || !strings.Contains(res.Markdown, "print(123)") || !strings.Contains(res.Markdown, "![Native]") {
		t.Fatalf("unexpected capture=%v browser=%v %s", res.HasVisualCapsules, res.NeedsBrowserCapture, res.Markdown)
	}
	if visualExtract(t, `<article><p>Small story</p></article><script src="/stats.js"></script>`).NeedsBrowserCapture {
		t.Fatal("a short page with analytics is not an SPA shell")
	}
}

func TestVisualCapsuleNoBlankSVGAfterSanitizing(t *testing.T) {
	res := visualExtract(t, `<article><p>`+visualIntro+`</p><figure>
      <svg role="img" viewBox="0 0 240 80" aria-label="Blocked reference">
      <defs><rect id="inactive" width="100" height="40"/></defs><use href="https://outside.invalid/bad.svg#x"/>
      </svg><figcaption>Safe caption.</figcaption></figure></article>`, `svg { color:blue }`)
	if res.HasVisualCapsules || !strings.Contains(res.Markdown, "[!OMITTED:svg_failed") || strings.Count(res.Markdown, "Safe caption.") != 1 {
		t.Fatal(res.Markdown)
	}
}

func TestVisualCapsuleExcludesActionClusters(t *testing.T) {
	const controls = `<button>Copy link</button><span class="sep">,</span><button>Copy text</button><span class="sep">,</span><a href="/post">Post</a><span class="sep">,</span><a href="/send">Send</a>`
	const css = `.row{display:inline-flex}.sep{background:transparent}.icon{width:14px;height:14px} .row a{border:0}`
	for _, cluster := range []string{
		`<aside class="story-meta"><time>March 7</time><div class="story-item__actions"><button>Listen</button><span class="story-item__share-inline row">` + controls + `</span></div></aside>`,
		`<div class="post-content__social-tools row"><span><a href="/post"><svg viewBox="0 0 12 12" aria-hidden="true"><path d="M0 0H9"/></svg>Post</a></span><span><a href="/send">Send</a></span></div>`,
		`<span aria-label="Share this article" class="row">` + controls + `</span>`,
		`<div class="article-actions row">` + controls + `</div>`,
	} {
		r := visualExtract(t, `<article><p>`+visualIntro+`</p>`+cluster+`<img src="/real.png" alt="Original graphic"></article>`, css)
		if r.HasVisualCapsules || r.NeedsBrowserCapture || strings.Contains(r.Markdown, "[!OMITTED") || strings.Contains(r.PlainText, "Send") || !strings.Contains(r.Markdown, "![Original graphic]") {
			t.Errorf("controls captured: %q => %q", cluster, r.Markdown)
		}
	}
}

func TestVisualCapsuleKeepsLinksNativeAndDiagramsIntact(t *testing.T) {
	const css = `.row{display:flex}.row span{background:gray}.bars{display:grid}.bars i{background:blue}`
	src := `<article><p>` + visualIntro + `</p>
    <span class="row"><span><a href="/docs">Manual</a></span><span><a href="/notes">Notes</a></span></span>
    <span class="row"><span>Read</span><span><a href="/more">More</a></span></span>
    <span class="post-share-buttons row"><button>Copy</button><span>,</span><a href="/send">Send</a></span>
    <figure><div role="img" class="bars" aria-label="Distribution"><i style="width:12%"></i><i style="width:88%"></i></div><div class="plot-actions"><button>Share</button><button>Print</button></div><figcaption>Two bars.</figcaption></figure>
    <div class="content-actions"><a href="/source"><svg viewBox="0 0 310 120" role="img" aria-label="Real chart"><path d="M0 0H120"/></svg></a></div>
    </article>`
	r := visualExtract(t, src, css)
	b, _ := visualTestBundle(t, r, 2)
	if !strings.Contains(r.Markdown, "[Manual](https://site.test/docs)") || !strings.Contains(r.Markdown, "[Notes](https://site.test/notes)") || !strings.Contains(r.Markdown, "[More](https://site.test/more)") || !strings.Contains(r.Markdown, "Two bars.") || strings.Contains(r.PlainText, "Send") {
		t.Fatal(r.Markdown)
	}
	if !strings.Contains(b.Capsules["cap-1"].HTML, "width:88%") || strings.Contains(b.Capsules["cap-1"].HTML, "Print") || !strings.Contains(b.Capsules["cap-2"].HTML, "Real chart") {
		t.Fatalf("unexpected visual boundary: %+v", b.Capsules)
	}
}

func TestVisualCapsuleRetainsChartToolbarWithStaticLegend(t *testing.T) {
	for _, key := range []string{
		`<span data-series="cost">Cost per request</span>`,
		`<span data-series="cost">Cost per request</span><span data-series="time">Latency</span>`,
	} {
		src := `<article><p>` + visualIntro + `</p><figure>
		<div class="plot-toolbar"><div class="legend">` + key + `</div>
		<div role="tablist"><button role="tab" aria-selected="true">Mean</button><button role="tab">Median</button></div></div>
		<svg viewBox="0 0 320 120" aria-label="Usage timeline"><path d="M0 10L220 40"/></svg></figure></article>`
		res := visualExtract(t, src, `.plot-toolbar{display:flex}.legend span::before{content:"";background:blue}`)
		b, _ := visualTestBundle(t, res, 1)
		if html := b.Capsules["cap-1"].HTML; !strings.Contains(html, "Cost per request") || !strings.Contains(html, "Mean") || !strings.Contains(res.PlainText, "Cost per request") {
			t.Fatalf("lost chart key or active metric: %s", html)
		}
	}
}
