package unfurl

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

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
	if len(got.Links) != 1 || !strings.Contains(got.Links[0].ArticleMarkdown, "Cassette Saturation Notes") {
		t.Fatalf("expected stored article_markdown, got %+v", got.Links)
	}

	results, err := database.Search(ctx, db.ParseSearchQuery("uniquePhraseMagnetophon"))
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(results) != 1 || results[0].ID != item.ID {
		t.Fatalf("expected FTS5 search to match archived article body, got %d results", len(results))
	}
}
