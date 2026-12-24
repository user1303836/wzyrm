package unfurl

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"image"
	"image/color"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/model"
)

var (
	fidelityBenchVarRe        = regexp.MustCompile(`var\(--[a-zA-Z0-9_-]+`)
	fidelityBenchOmittedRe    = regexp.MustCompile(`(?m)^>\s*\[!OMITTED:([a-z_]+)(?:\s+id=(om-\d+))?\]`)
	fidelityBenchEscOmittedRe = regexp.MustCompile(`(?m)^>\s*\\\[!OMITTED:`)
	fidelityBenchTableSepRe   = regexp.MustCompile(`(?m)^\|?\s*:?-{3,}:?\s*\|`)
	fidelityBenchBrokenItalRe = regexp.MustCompile(`\*[^\n*]+\n\n[^\n*]+\*`)
)

func runFidelityBenchLink(t *testing.T, path string, handler http.Handler) (model.LinkEmbed, map[string]any, map[string][]byte) {
	t.Helper()
	ctx := t.Context()
	w, database, _ := newTestUnfurlEnv(t)

	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	w.SetHTTPClient(srv.Client())

	ch, err := database.GetChannel(ctx, "general")
	if err != nil {
		t.Fatalf("GetChannel: %v", err)
	}
	item, _, err := database.CreateItem(ctx, db.CreateItemInput{
		ChannelID: ch.ID,
		Body:      srv.URL + path,
	})
	if err != nil {
		t.Fatalf("CreateItem: %v", err)
	}
	w.processLink(ctx, item.Links[0])

	got, err := database.GetItem(ctx, item.ID)
	if err != nil {
		t.Fatalf("GetItem: %v", err)
	}
	if len(got.Links) != 1 {
		t.Fatalf("expected 1 link embed, got %d", len(got.Links))
	}
	link := got.Links[0]

	rawJSON, err := json.Marshal(link)
	if err != nil {
		t.Fatalf("json.Marshal(link): %v", err)
	}
	var wire map[string]any
	if err := json.Unmarshal(rawJSON, &wire); err != nil {
		t.Fatalf("json.Unmarshal(wire): %v", err)
	}

	blobs := make(map[string][]byte, len(link.Media))
	for _, m := range link.Media {
		if m.BlobHash == "" {
			continue
		}
		rc, _, err := w.store.Store.Open(ctx, m.BlobHash)
		if err != nil {
			t.Fatalf("open blob %s: %v", m.BlobHash, err)
		}
		data, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatalf("read blob %s: %v", m.BlobHash, err)
		}
		blobs[m.URL] = data
	}
	return link, wire, blobs
}

type fidelitySVGAudit struct {
	validXML       bool
	hasSVGNS       bool
	hasDims        bool
	hasViewBox     bool
	unresolvedVars int
	securityIssues []string
	tagCounts      map[string]int
	textContent    string
	rawLower       string
}

func auditFidelitySVG(data []byte) fidelitySVGAudit {
	res := fidelitySVGAudit{
		tagCounts: make(map[string]int),
		rawLower:  strings.ToLower(string(data)),
	}
	if len(data) == 0 {
		res.securityIssues = append(res.securityIssues, "empty-svg")
		return res
	}
	for _, bad := range []string{
		"<!doctype", "<!entity", "<script", "<foreignobject",
		"javascript:", "vbscript:", "data:text/html",
		"@import", "expression(", "behavior:", "-moz-binding",
		"169.254.169.254", "127.0.0.1", "evil.invalid", "tracker.invalid",
	} {
		if strings.Contains(res.rawLower, bad) {
			res.securityIssues = append(res.securityIssues, bad)
		}
	}
	res.unresolvedVars = len(fidelityBenchVarRe.FindAllIndex(data, -1))

	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.Strict = true
	dec.Entity = map[string]string{}
	var textBuf strings.Builder
	depth, inText := 0, 0
	rootSeen := false
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			res.validXML = rootSeen && depth == 0
			break
		}
		if err != nil {
			res.validXML = false
			break
		}
		switch t := tok.(type) {
		case xml.Directive:
			res.securityIssues = append(res.securityIssues, "xml-directive")
		case xml.StartElement:
			depth++
			local := strings.ToLower(t.Name.Local)
			res.tagCounts[local]++
			switch local {
			case "script", "foreignobject", "iframe", "object", "embed",
				"animate", "animatemotion", "animatetransform", "set", "image", "feimage":
				res.securityIssues = append(res.securityIssues, "forbidden-tag:"+local)
			case "text", "tspan":
				inText++
			}
			if depth == 1 && local == "svg" {
				rootSeen = true
				if t.Name.Space == "http://www.w3.org/2000/svg" {
					res.hasSVGNS = true
				}
				var wOK, hOK bool
				for _, a := range t.Attr {
					switch strings.ToLower(a.Name.Local) {
					case "xmlns":
						if a.Value == "http://www.w3.org/2000/svg" {
							res.hasSVGNS = true
						}
					case "width":
						wOK = parseSVGLength(a.Value) > 0
					case "height":
						hOK = parseSVGLength(a.Value) > 0
					case "viewbox":
						res.hasViewBox = strings.TrimSpace(a.Value) != ""
					}
				}
				res.hasDims = wOK && hOK
			}
			for _, a := range t.Attr {
				al := strings.ToLower(a.Name.Local)
				vl := strings.ToLower(strings.TrimSpace(a.Value))
				if strings.HasPrefix(al, "on") {
					res.securityIssues = append(res.securityIssues, "event-attr:"+al)
				}
				if al == "href" && vl != "" && !strings.HasPrefix(vl, "#") {
					res.securityIssues = append(res.securityIssues, "external-href:"+vl)
				}
				if strings.Contains(vl, "url(http") || strings.Contains(vl, "url('http") ||
					strings.Contains(vl, `url("http`) || strings.Contains(vl, "url(//") {
					res.securityIssues = append(res.securityIssues, "external-css-url")
				}
			}
		case xml.EndElement:
			local := strings.ToLower(t.Name.Local)
			if (local == "text" || local == "tspan") && inText > 0 {
				inText--
			}
			depth--
		case xml.CharData:
			if inText > 0 {
				textBuf.Write(t)
				textBuf.WriteByte(' ')
			}
		}
	}
	res.textContent = strings.Join(strings.Fields(textBuf.String()), " ")
	return res
}

func fidelityWireOmissions(wire map[string]any) []map[string]any {
	raw, ok := wire["omissions"].([]any)
	if !ok {
		return nil
	}
	out := make([]map[string]any, 0, len(raw))
	for _, it := range raw {
		if m, ok := it.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func fidelityCountTables(md string) int {
	lines := strings.Split(md, "\n")
	tables := 0
	for i := 0; i+1 < len(lines); i++ {
		if strings.Contains(lines[i], "|") && fidelityBenchTableSepRe.MatchString(lines[i+1]) {
			tables++
			i++
		}
	}
	return tables
}

func fidelitySVGMedia(link model.LinkEmbed) []model.LinkMedia {
	var out []model.LinkMedia
	for _, m := range link.Media {
		if m.MimeType == "image/svg+xml" {
			out = append(out, m)
		}
	}
	return out
}

func TestArticleFidelityCorpusRegression(t *testing.T) {
	solidPNG := func(w, h int, c color.NRGBA) []byte {
		img := image.NewNRGBA(image.Rect(0, 0, w, h))
		for y := 0; y < h; y++ {
			for x := 0; x < w; x++ {
				img.SetNRGBA(x, y, c)
			}
		}
		return encodePNG(t, img)
	}
	pngA := solidPNG(160, 90, color.NRGBA{36, 72, 255, 255})
	pngB := solidPNG(120, 80, color.NRGBA{20, 140, 90, 255})
	gif1x1 := encodeGIF(t, 1, 1)

	t.Run("ExternalCSSVarsColorMixPatternCurrentColorAndDarkOnlyBackdrop", func(t *testing.T) {
		css := `
:root { --bg: #f8f7f2; --ink: #101521; --ink-2: #526073; --accent: #2448ff; --lightningcss-light: initial; --lightningcss-dark: ; }
:root[data-theme="dark"] { --bg: #11151c; --ink: #edf0f5; --accent: #8fa3ff; --lightningcss-light: ; --lightningcss-dark: initial; }
@media (prefers-color-scheme: dark) { :root:not([data-theme="light"]) { --bg: #11151c; --ink: #edf0f5; --accent: #8fa3ff; } }
.essay-wrap { color: #302f2b; --bg: #fbfaf8; --ink: #302f2b; --ink-2: #5f5d57; }
.chart-card { --series-primary: var(--missing, var(--accent)); }
.chart-card .axis { stroke: color-mix(in srgb, var(--ink) 40%, var(--bg)); stroke-width: 1.5px; fill: none; }
.chart-card[data-kind="trend"] .trend-line { fill: none; stroke: var(--series-primary); stroke-width: 2.5px; }
.chart-card .ld-label { fill: light-dark(#1a365d, #90cdf4); font: 600 13px/1.3 system-ui, sans-serif; }
.chart-card .lcss-label { fill: var(--lightningcss-light, #1f3d9e) var(--lightningcss-dark, #8ea5e8); font-size: 12px; }
.chart-card .bar-ref { color: #ff0000; stroke: color-mix(in srgb, var(--ink-2) 55%, var(--bg)); stroke-width: 1.2px; }
.dark-only .wire { fill: none; stroke: #f4f6fb; stroke-width: 2px; }
.dark-only .lbl { fill: #ffffff; font-size: 14px; }
`
		page := `<!doctype html><html><head><title>CSS SVGs</title><link rel="stylesheet" href="/assets/style.css"></head><body>
<div class="essay-wrap"><article>
  <h1>CSS Variables and Theme-Safe SVGs</h1>
  <p>Ancestor-scoped external stylesheets drive modern SVG figures without inline style tags.</p>
  <figure class="chart-card" data-kind="trend">
    <svg viewBox="20 15 480 220" role="img" aria-label="Trend with hatched baseline">
      <defs>
        <pattern id="pat-hatch" width="6" height="6" patternUnits="userSpaceOnUse" patternTransform="rotate(45)">
          <line x1="0" y1="0" x2="0" y2="6" stroke="currentColor" stroke-opacity="0.4" stroke-width="2"></line>
        </pattern>
      </defs>
      <path class="axis" d="M40 200 H460 M40 35 V200"></path>
      <rect class="bar-ref" x="80" y="120" width="60" height="80" fill="url(#pat-hatch)"></rect>
      <path class="trend-line" d="M60 180 L220 120 L420 55"></path>
      <text class="ld-label" x="235" y="116">Light-Dark Label</text>
      <text class="lcss-label" x="235" y="138">LightningCSS Label</text>
    </svg>
    <figcaption>Pattern currentColor inherits from definition ancestors, not the referencing rect.</figcaption>
  </figure>
  <figure class="dark-only">
    <svg viewBox="10 20 400 180" role="img" aria-label="Dark-only schematic">
      <rect class="wire" x="30" y="50" width="140" height="60" rx="8"></rect>
      <rect class="wire" x="230" y="50" width="140" height="60" rx="8"></rect>
      <text class="lbl" x="100" y="85" text-anchor="middle">Dark Node A</text>
    </svg>
    <figcaption>Dark-only light-ink schematic gets an explicit dark backdrop and transparent=false.</figcaption>
  </figure>
</article></div></body></html>`

		handler := http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/post":
				rw.Header().Set("Content-Type", "text/html; charset=utf-8")
				_, _ = io.WriteString(rw, page)
			case "/assets/style.css":
				rw.Header().Set("Content-Type", "text/css; charset=utf-8")
				_, _ = io.WriteString(rw, css)
			default:
				http.NotFound(rw, r)
			}
		})
		link, _, blobs := runFidelityBenchLink(t, "/post", handler)
		svgs := fidelitySVGMedia(link)
		if len(svgs) != 2 {
			t.Fatalf("got %d SVGs, want 2: %+v", len(svgs), svgs)
		}
		var sawTrend, sawDark bool
		for _, m := range svgs {
			a := auditFidelitySVG(blobs[m.URL])
			if !a.validXML || !a.hasSVGNS || !a.hasDims || !a.hasViewBox || a.unresolvedVars != 0 || len(a.securityIssues) != 0 {
				t.Fatalf("invalid compiled SVG %s: %+v", m.URL, a)
			}
			if strings.Contains(a.textContent, "Light-Dark Label") {
				sawTrend = true
				for _, want := range []string{"#2448ff", "#1a365d", "#1f3d9e"} {
					if !strings.Contains(a.rawLower, want) {
						t.Errorf("trend SVG missing resolved light color %s", want)
					}
				}
				if strings.Contains(a.rawLower, "#8fa3ff") || strings.Contains(a.rawLower, "#90cdf4") {
					t.Errorf("trend SVG leaked dark override")
				}
				patIdx := strings.Index(a.rawLower, "<pattern")
				endIdx := strings.Index(a.rawLower[patIdx:], "</pattern>")
				patSeg := a.rawLower[patIdx : patIdx+endIdx]
				if !strings.Contains(patSeg, "#302f2b") || strings.Contains(patSeg, "#ff0000") {
					t.Errorf("pattern currentColor must inherit definition-ancestor #302f2b, not referencing #ff0000: %s", patSeg)
				}
			}
			if strings.Contains(a.textContent, "Dark Node A") {
				sawDark = true
				if m.Transparent || a.tagCounts["rect"] < 3 {
					t.Errorf("dark-only SVG must inject backdrop rect and set transparent=false: media=%+v rects=%d", m, a.tagCounts["rect"])
				}
				mb, _ := json.Marshal(m)
				if !strings.Contains(string(mb), `"transparent":false`) {
					t.Errorf("LinkMedia JSON must explicitly serialize transparent:false, got %s", mb)
				}
			}
		}
		if !sawTrend || !sawDark {
			t.Fatalf("missing expected SVGs: sawTrend=%v sawDark=%v", sawTrend, sawDark)
		}
	})

	t.Run("DecorativeFilterAndRemoteDataMermaidSSR", func(t *testing.T) {
		remoteSVG := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 240 100" width="240" height="100"><defs><marker id="arr" viewBox="0 0 10 10" refX="5" refY="5" markerWidth="6" markerHeight="6" orient="auto"><path d="M0 0 L10 5 L0 10 Z" fill="#2448ff"/></marker></defs><path d="M20 50 L210 50" stroke="#2448ff" stroke-width="2" marker-end="url(#arr)"/><text x="120" y="35" text-anchor="middle" fill="#101521">Remote Vector</text></svg>`
		dataUTF8 := `<svg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 220 90' width='220' height='90'><rect x='5' y='5' width='210' height='80' fill='#edf1ff' stroke='#2448ff'/><text x='110' y='50' text-anchor='middle' fill='#101521'>UTF8 Data</text></svg>`
		dataB64 := base64.StdEncoding.EncodeToString([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 220 90" width="220" height="90"><circle cx="110" cy="45" r="30" fill="#2448ff"/><text x="110" y="50" text-anchor="middle" fill="#ffffff">B64 Data</text></svg>`))

		page := `<!doctype html><html><head><title>SVGs and Mermaid</title></head><body>
<header><button><svg width="18" height="18" viewBox="0 0 256 256" aria-hidden="true"><circle cx="128" cy="128" r="90"/></svg></button></header>
<article>
  <h1>Decorative Filtering, Data URIs, and Mermaid</h1>
  <p>Compact sparkline: <svg width="120" height="32" viewBox="0 0 120 32" role="img" aria-label="Latency sparkline"><polyline points="2,26 60,18 118,6" fill="none" stroke="#2448ff" stroke-width="2"/></svg>
     badge: <svg width="24" height="24" viewBox="0 0 24 24"><rect width="20" height="20" fill="#666"/></svg>
     tracker: <svg width="1" height="1" viewBox="0 0 1 1"><rect width="1" height="1"/></svg>.</p>
  <figure><svg viewBox="0 0 500 160"><rect x="10" y="20" width="140" height="60" fill="#edf1ff" stroke="#2448ff"/><text x="80" y="55" text-anchor="middle" fill="#101521">Unlabelled Figure</text></svg><figcaption>Unlabelled figure SVG</figcaption></figure>
  <figure><img src="/assets/remote.svg" alt="Remote vector"></figure>
  <figure><img src="data:image/svg+xml;utf8,` + url.PathEscape(dataUTF8) + `" alt="UTF8 data"></figure>
  <figure><img src="data:image/svg+xml;base64,` + dataB64 + `" alt="B64 data"></figure>
  <figure><svg class="flowchart" viewBox="0 0 420 120" role="img" aria-label="Mermaid SSR"><g><rect x="10" y="20" width="140" height="50" fill="#edf1ff" stroke="#2448ff"/><foreignObject x="20" y="30" width="120" height="30"><div xmlns="http://www.w3.org/1999/xhtml"><span>Mermaid Node A</span></div></foreignObject></g></svg><figcaption>Mermaid SSR flowchart</figcaption></figure>
  <pre><code class="language-mermaid">flowchart LR
  A --> B
</code></pre>
  <div class="mermaid">sequenceDiagram
  Client->>Hub: Refresh
</div>
  <button><svg viewBox="0 0 24 24" aria-hidden="true"><rect width="16" height="16"/></svg>Copy</button>
</article></body></html>`

		handler := http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/post":
				rw.Header().Set("Content-Type", "text/html; charset=utf-8")
				_, _ = io.WriteString(rw, page)
			case "/assets/remote.svg":
				rw.Header().Set("Content-Type", "image/svg+xml")
				_, _ = io.WriteString(rw, remoteSVG)
			default:
				http.NotFound(rw, r)
			}
		})
		link, _, blobs := runFidelityBenchLink(t, "/post", handler)
		svgs := fidelitySVGMedia(link)
		if len(svgs) != 6 {
			t.Fatalf("got %d SVGs, want exactly 6 (sparkline, unlabelled, remote, utf8, b64, mermaid-ssr; 0 icons): %+v", len(svgs), svgs)
		}
		var sawMermaidText, sawSparkline bool
		for _, m := range svgs {
			a := auditFidelitySVG(blobs[m.URL])
			if !a.validXML || len(a.securityIssues) != 0 || a.tagCounts["foreignobject"] != 0 {
				t.Fatalf("bad SVG %s: %+v", m.URL, a)
			}
			if m.Width == 120 && m.Height == 32 {
				sawSparkline = true
			}
			if strings.Contains(a.textContent, "Mermaid Node A") {
				sawMermaidText = true
			}
		}
		if !sawSparkline || !sawMermaidText {
			t.Fatalf("sawSparkline=%v sawMermaidText=%v", sawSparkline, sawMermaidText)
		}
		if got := strings.Count(link.ArticleMarkdown, "```mermaid"); got != 2 {
			t.Fatalf("got %d mermaid code fences, want 2", got)
		}
	})

	t.Run("RichContentTablesImagesMathCodeCalloutsDetailsDLFootnotes", func(t *testing.T) {
		page := `<!doctype html><html><head><title>Rich Content</title></head><body><article>
<h1>Rich Content Holistic Check</h1>
<p>Currency control: $4.73 vs $11.84 ($0 ingest) saving $5 to $10 per run<sup><a href="#fn-1" id="fnref-1">1</a></sup>.</p>
<p>Inline KaTeX <span class="katex"><span class="katex-mathml"><math><semantics><mrow><mi>O</mi><mo>(</mo><mi>n</mi><mi>log</mi><mi>n</mi><mo>)</mo></mrow><annotation encoding="application/x-tex">O(n \log n)</annotation></semantics></math></span><span class="katex-html" aria-hidden="true">O(n log n)</span></span> and MathJax <mjx-container jax="SVG"><svg role="img" viewBox="0 0 80 20"><path d="M0 0h10"/></svg><mjx-assistive-mml><math><mi>E</mi><mo>=</mo><mi>m</mi><msup><mi>c</mi><mn>2</mn></msup></math></mjx-assistive-mml></mjx-container> and raw <math><mfrac><mrow><mi>a</mi><mo>+</mo><mi>b</mi></mrow><mn>2</mn></mfrac></math>.</p>
<table>
  <caption>Benchmark Matrix</caption>
  <thead><tr><th align="left">Method</th><th align="center">Expr</th><th style="text-align:right">Score</th></tr></thead>
  <tbody><tr><td><strong>Logs</strong><br>FTS5</td><td><code>a | b</code></td><td style="text-align:right">93.8%</td></tr></tbody>
</table>
<table>
  <thead><tr><th rowspan="2">Model</th><th colspan="2">BEAM</th></tr><tr><th>1M</th><th>10M</th></tr></thead>
  <tbody><tr><td>Frontier</td><td>74.2%</td><td>67.0%</td></tr></tbody>
</table>
<figure><picture><source type="image/png" srcset="/assets/hero.png 1600w"><img src="/assets/1x1.gif" alt="Picture hero"></picture><figcaption><p>Primary line.</p><div>Sources: <a href="https://example.org/a">A</a></div></figcaption></figure>
<figure><img src="/_next/image?url=%2Fassets%2Fnext.png&amp;w=1920&amp;q=75" alt="Next img"></figure>
<div class="docs-code"><div class="docs-code-header"><span>rust</span><button>Copy</button></div><pre data-language="rust"><code><span class="line"><span class="line-number">1</span>fn main() {}</span></code></pre></div>
<aside class="callout note"><h4>Note</h4><p>Inside-article callout preserved.</p></aside>
<dl><dt>FTS5</dt><dd>Full-text search index.</dd></dl>
<details><summary>Cite</summary><pre><code class="language-bibtex">@article{a, year={2026}}</code></pre></details>
<section class="footnotes"><ol><li id="fn-1"><p>Footnote detail text. <a href="#fnref-1" class="footnote-backref">↩</a></p></li></ol></section>
</article></body></html>`

		handler := http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/post":
				rw.Header().Set("Content-Type", "text/html; charset=utf-8")
				_, _ = io.WriteString(rw, page)
			case "/assets/hero.png":
				rw.Header().Set("Content-Type", "image/png")
				_, _ = rw.Write(pngA)
			case "/assets/next.png":
				rw.Header().Set("Content-Type", "image/png")
				_, _ = rw.Write(pngB)
			case "/assets/1x1.gif":
				rw.Header().Set("Content-Type", "image/gif")
				_, _ = rw.Write(gif1x1)
			default:
				http.NotFound(rw, r)
			}
		})
		link, wire, _ := runFidelityBenchLink(t, "/post", handler)
		md := link.ArticleMarkdown

		if got := fidelityCountTables(md); got != 2 {
			t.Errorf("tables = %d, want 2", got)
		}
		for _, want := range []string{
			"$4.73", "$0 ingest", "$5 to $10",
			`$O(n \log n)$`, `$E = mc^{2}$`, `\frac{a + b}{2}`,
			`:---:`, `---:`, `\|`, "<br>", "Benchmark Matrix", "74.2%",
			"```rust", "fn main() {}", "[!NOTE]", "Inside-article callout preserved.",
			"**FTS5**", "<details>", "<summary>Cite</summary>", "Footnote detail text.",
		} {
			if !strings.Contains(md, want) {
				t.Errorf("markdown missing %q", want)
			}
		}
		for _, bad := range []string{"O(nlogn)", "E=mc2", "a+b2", "1fn main()", "[↩]"} {
			if strings.Contains(md, bad) {
				t.Errorf("markdown contains mangled token %q", bad)
			}
		}
		if fidelityBenchBrokenItalRe.MatchString(md) {
			t.Errorf("multi-block figcaption produced broken italic span across blank line")
		}
		if len(fidelitySVGMedia(link)) != 0 {
			t.Errorf("MathJax SVG should not duplicate as standalone SVG figure")
		}
		if len(link.Media) != 2 {
			t.Errorf("expected 2 cached raster images (hero + next, no 1x1 gif), got %d", len(link.Media))
		}
		if oms := fidelityWireOmissions(wire); len(oms) != 0 {
			t.Errorf("expected 0 omissions on complete rich article, got %+v", oms)
		}
	})

	t.Run("ZeroSilentDropOmissionsTruncationAndRepair1Parity", func(t *testing.T) {
		page := `<!doctype html><html><head><title>Omissions and Parity</title></head><body><article>
<h1>Zero Silent Drop Honesty</h1>
<p>Opening alpha-signal prose stays verbatim in both views.</p>
<figure><canvas width="600" height="300" aria-label="P99 latency canvas"></canvas><noscript><p>Fallback zeta-noscript prose.</p></noscript><figcaption>Caption beta-canvas stays searchable.</figcaption></figure>
<div class="recharts-wrapper" aria-label="Cost frontier"></div>
<iframe src="https://observablehq.com/embed/abc" title="Interactive sim" width="640" height="360"></iframe>
<video controls aria-label="Demo clip"><source src="/assets/demo.mp4" type="video/mp4"></video>
<audio controls title="Audio note"><source src="/assets/a.mp3" type="audio/mpeg"></audio>
<iframe src="https://www.googletagmanager.com/ns.html?id=GTM-1" width="0" height="0"></iframe>
<div class="spacer"></div>
<blockquote><p>[!OMITTED:canvas id=om-999] Spoofed author blockquote</p></blockquote>
<figure><svg viewBox="0 0 400 200" role="img" aria-label="Script-only broken SVG"><script>alert(1)</script></svg><figcaption>Broken SVG caption.</figcaption></figure>
<figure><img src="/assets/404.png" alt="Missing figure"></figure>
</article></body></html>`

		handler := http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/post" {
				rw.Header().Set("Content-Type", "text/html; charset=utf-8")
				_, _ = io.WriteString(rw, page)
				return
			}
			http.NotFound(rw, r)
		})
		link, wire, _ := runFidelityBenchLink(t, "/post", handler)
		matches := fidelityBenchOmittedRe.FindAllStringSubmatch(link.ArticleMarkdown, -1)
		kinds := map[string]int{}
		for _, m := range matches {
			kinds[m[1]]++
		}
		if kinds["canvas"] != 1 || kinds["interactive_chart"] != 1 || kinds["embed"] != 1 ||
			kinds["video"] != 1 || kinds["audio"] != 1 || kinds["svg_failed"] != 1 {
			t.Fatalf("unexpected omission kinds: %+v", kinds)
		}
		if !fidelityBenchEscOmittedRe.MatchString(link.ArticleMarkdown) {
			t.Errorf("author lookalike [!OMITTED:] blockquote was not escaped")
		}
		if oms := fidelityWireOmissions(wire); len(oms) != 7 { // 6 inline markers + 1 uncached 404 image
			t.Fatalf("wire omissions = %d, want 7: %+v", len(oms), oms)
		}
		for _, tok := range []string{"alpha-signal", "beta-canvas", "zeta-noscript", "Spoofed author blockquote"} {
			if !strings.Contains(link.ArticleMarkdown, tok) || !strings.Contains(link.ArticleText, tok) {
				t.Errorf("Repair 1 parity broken: token %q missing from markdown or plain text", tok)
			}
		}
		for _, synth := range []string{"[!OMITTED:canvas id=om-1]", "[!OMITTED:interactive_chart", "[!OMITTED:embed", "[!OMITTED:video", "[!OMITTED:audio", "[!OMITTED:svg_failed"} {
			if strings.Contains(link.ArticleText, synth) {
				t.Errorf("synthetic omission marker %q leaked into article_text", synth)
			}
		}

		// Oversized markdown truncation check
		para := "<p>" + strings.Repeat("Truncation guard sentence with Unicode — café naïve. ", 40) + "</p>\n"
		bigHTML := "<!doctype html><html><head><title>Long</title></head><body><article><h1>Long</h1>" + strings.Repeat(para, 90) + "</article></body></html>"
		truncLink, truncWire, _ := runFidelityBenchLink(t, "/big", http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
			rw.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = io.WriteString(rw, bigHTML)
		}))
		if len(truncLink.ArticleMarkdown) > maxArticleMarkdown || len(truncLink.ArticleText) > maxArticlePlainText {
			t.Fatalf("truncation exceeded caps: md=%d plain=%d", len(truncLink.ArticleMarkdown), len(truncLink.ArticleText))
		}
		if !strings.Contains(truncLink.ArticleMarkdown, "[!OMITTED:truncated") || strings.Contains(truncLink.ArticleText, "[!OMITTED:") {
			t.Fatalf("missing truncated marker in md or leaked into plain text")
		}
		sawTrunc := false
		for _, om := range fidelityWireOmissions(truncWire) {
			if om["kind"] == "truncated" {
				sawTrunc = true
			}
		}
		if !sawTrunc {
			t.Fatalf("wire omissions missing kind=truncated")
		}
	})

	t.Run("SecurityHardGateHostileSVGCSSAndSSRF", func(t *testing.T) {
		hostileCSS := `
@import url("http://127.0.0.1:9/ssrf.css");
:root { --cyc-a: var(--cyc-b); --cyc-b: var(--cyc-a); --safe: #1f3d9e; }
.hostile path { fill: var(--cyc-a, var(--safe)); stroke: var(--safe); background-image: url("https://tracker.invalid/p.png"); width: expression(alert(1)); }
`
		billionLaughs := `<?xml version="1.0"?><!DOCTYPE svg [<!ENTITY lol "lol"><!ENTITY lol2 "&lol;&lol;&lol;&lol;&lol;&lol;&lol;&lol;&lol;&lol;">]><svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 200 100"><text x="10" y="50">&lol2;</text></svg>`
		remoteXSS := `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" viewBox="0 0 300 150" onload="alert(1)"><style>@import url("http://127.0.0.1/s.css");</style><script>alert(2)</script><rect x="10" y="10" width="280" height="130" fill="#edf1ff" onclick="evil()"/><foreignObject x="10" y="10" width="100" height="40"><body onload="alert(3)"><iframe src="javascript:alert(4)"></iframe></body></foreignObject><use href="https://evil.invalid/x.svg#a"/><image href="http://169.254.169.254/meta" width="20" height="20"/><animate attributeName="href" to="javascript:alert(5)"/><set attributeName="onbegin" to="alert(6)"/><text x="150" y="80" text-anchor="middle" fill="#101521">Remote Clean</text></svg>`
		dataXSS := `<svg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 200 100' onload='alert(1)'><script>alert(2)</script><rect x='10' y='10' width='180' height='80' fill='#2448ff'/><text x='100' y='55' fill='#fff'>Data Clean</text></svg>`

		page := `<!doctype html><html><head><title>Security</title><link rel="stylesheet" href="/assets/hostile.css"></head><body><article>
<h1>Hostile SVG Security Suite</h1>
<p>Every XSS, SSRF, DTD expansion, SMIL mutation, and custom-property cycle must be neutralized before storage.</p>
<figure class="hostile"><svg viewBox="0 0 320 120" role="img" aria-label="Hostile inline" onload="alert(1)"><script>alert(2)</script><foreignObject x="10" y="10" width="100" height="40"><body onload="alert(3)"><script>alert(4)</script></body></foreignObject><use href="https://evil.invalid/x.svg#y"/><image href="http://169.254.169.254/meta" width="30" height="30"/><animate attributeName="href" to="javascript:alert(1)"/><path d="M20 60 L300 60" onclick="evil()"/><text x="160" y="45" text-anchor="middle" fill="#101521">Inline Clean</text></svg></figure>
<figure><img src="/assets/remote-xss.svg" alt="Remote XSS"></figure>
<figure><img src="/assets/billion.svg" alt="Billion laughs"></figure>
<figure><img src="data:image/svg+xml;utf8,` + url.PathEscape(dataXSS) + `" alt="Data XSS"></figure>
</article></body></html>`

		start := time.Now()
		_, _, blobs := runFidelityBenchLink(t, "/post", http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/post":
				rw.Header().Set("Content-Type", "text/html; charset=utf-8")
				_, _ = io.WriteString(rw, page)
			case "/assets/hostile.css":
				rw.Header().Set("Content-Type", "text/css; charset=utf-8")
				_, _ = io.WriteString(rw, hostileCSS)
			case "/assets/remote-xss.svg":
				rw.Header().Set("Content-Type", "image/svg+xml")
				_, _ = io.WriteString(rw, remoteXSS)
			case "/assets/billion.svg":
				rw.Header().Set("Content-Type", "image/svg+xml")
				_, _ = io.WriteString(rw, billionLaughs)
			default:
				http.NotFound(rw, r)
			}
		}))
		if elapsed := time.Since(start); elapsed > 5*time.Second {
			t.Fatalf("hostile SVG/CSS took too long (possible cycle DoS): %v", elapsed)
		}
		if len(blobs) < 3 {
			t.Fatalf("expected 3 sanitized surviving SVGs (inline, remote, data), got %d", len(blobs))
		}
		for u, data := range blobs {
			if strings.Contains(u, "billion.svg") || strings.Contains(string(data), "lollollol") {
				t.Fatalf("DTD Billion Laughs SVG was cached: %s", u)
			}
			a := auditFidelitySVG(data)
			if !a.validXML || len(a.securityIssues) != 0 {
				t.Fatalf("unsanitized SVG blob %s: issues=%v validXML=%v", u, a.securityIssues, a.validXML)
			}
		}

		// Real SSRF block test with default safeDialContext worker
		ssrfW, _, _ := newTestUnfurlEnv(t)
		var hits atomic.Int32
		secret := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			rw.Header().Set("Content-Type", "image/png")
			_, _ = rw.Write(pngA)
		}))
		defer secret.Close()
		if _, ok := ssrfW.cacheArticleImage(t.Context(), secret.URL+"/secret.png"); ok {
			t.Fatalf("SSRF bypass on loopback image")
		}
		if _, ok := ssrfW.cacheArticleImage(t.Context(), "http://169.254.169.254/latest/meta-data/"); ok {
			t.Fatalf("SSRF bypass on link-local IMDS")
		}
		if hits.Load() != 0 {
			t.Fatalf("secret loopback server received %d hits", hits.Load())
		}
	})
}
