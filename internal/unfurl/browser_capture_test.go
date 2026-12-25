package unfurl

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/user1303836/wzyrm/internal/db"
)

func TestCDPBrowserCapturerCanvasCSSOMAndSSRFBlock(t *testing.T) {
	cap := NewAutoBrowserCapturer()
	if !cap.Available() {
		t.Skip("no local headless Chromium binary installed")
	}

	var (
		pageHits   atomic.Int32
		scriptHits atomic.Int32
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/chart.js":
			scriptHits.Add(1)
			w.Header().Set("Content-Type", "application/javascript")
			_, _ = w.Write([]byte(`
				const c = document.getElementById('plot');
				const ctx = c.getContext('2d');
				ctx.fillStyle = '#1f6feb';
				ctx.fillRect(10, 20, 120, 90);
				ctx.fillStyle = '#e5534b';
				ctx.fillRect(150, 40, 120, 70);
				// Dynamic CSSOM rule (not present in DOM textContent!)
				const st = document.createElement('style');
				document.head.appendChild(st);
				st.sheet.insertRule('.runtime-badge { color: rgb(20, 120, 220); }', 0);
				// Attempt disallowed file:// and POST egress (must be blocked by Fetch.enable!)
				fetch('/mutate', { method: 'POST', body: 'nope' }).catch(() => {});
				fetch('file:///etc/passwd').catch(() => {});
			`))
		case "/mutate":
			t.Errorf("disallowed POST request reached server!")
			http.Error(w, "forbidden", http.StatusForbidden)
		default:
			pageHits.Add(1)
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(`<!doctype html><html><head><title>Canvas Hydration</title></head><body><article>
				<p>An interactive engineering post with a client-rendered canvas benchmark plot and dynamic runtime styles.</p>
				<figure><canvas id="plot" width="320" height="140" aria-label="Throughput chart"></canvas><figcaption>Live canvas chart.</figcaption></figure>
				<div class="runtime-badge">Hydrated</div>
				<script src="/chart.js"></script>
			</article></body></html>`))
		}
	}))
	defer srv.Close()

	// 1. Authorized test client (httptest loopback allowed) captures canvas PNG + CSSOM cleanly.
	got, err := cap.Capture(t.Context(), srv.URL+"/post", srv.Client())
	if err != nil {
		t.Fatalf("Capture failed: %v", err)
	}
	if pageHits.Load() < 1 || scriptHits.Load() < 1 {
		t.Fatalf("expected page & script fetched via Go client: page=%d script=%d", pageHits.Load(), scriptHits.Load())
	}
	if got.CanvasCount != 1 {
		t.Fatalf("expected 1 captured canvas, got %d", got.CanvasCount)
	}
	htmlStr := string(got.HTML)
	if !strings.Contains(htmlStr, `data-wzyrm-canvas-snapshot="1"`) || !strings.Contains(htmlStr, `data:image/png;base64,`) {
		t.Fatalf("expected canvas replaced with PNG data URI snapshot, got: %.600s", htmlStr)
	}
	if !strings.Contains(htmlStr, `data-wzyrm-cssom="1"`) || !strings.Contains(htmlStr, `.runtime-badge`) {
		t.Fatalf("expected dynamic CSSOM rule serialized into style tag, got: %.600s", htmlStr)
	}

	// 2. Production SSRF-guarded client MUST block loopback (127.0.0.1) even inside Chromium!
	ssrfClient := &http.Client{
		Transport: &http.Transport{DialContext: safeDialContext},
	}
	prevHits := pageHits.Load()
	if _, err := cap.Capture(t.Context(), srv.URL+"/ssrf-probe", ssrfClient); err == nil {
		t.Fatalf("expected SSRF-guarded Capture to fail on loopback URL")
	}
	if pageHits.Load() != prevHits {
		t.Fatalf("SSRF violation: Chromium bypassed safeDialContext and hit loopback server!")
	}
}

func TestCDPBrowserCapturerDisabledGraceful(t *testing.T) {
	c := NewCDPBrowserCapturer("/nonexistent/wzyrm-no-browser-here")
	if c.Available() {
		t.Fatalf("expected Available()=false for nonexistent binary")
	}
	if _, err := c.Capture(context.Background(), "https://example.org", http.DefaultClient); err != ErrBrowserUnavailable {
		t.Fatalf("expected ErrBrowserUnavailable, got %v", err)
	}
}

func TestWorkerSelectiveBrowserCaptureAndGracefulFallback(t *testing.T) {
	cap := NewAutoBrowserCapturer()
	if !cap.Available() {
		t.Skip("no local headless Chromium binary installed")
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/draw.js":
			w.Header().Set("Content-Type", "application/javascript")
			_, _ = w.Write([]byte(`
				const c = document.getElementById('bench-canvas');
				const ctx = c.getContext('2d');
				ctx.fillStyle = '#2f81f7';
				ctx.fillRect(12, 16, 200, 88);
			`))
		default:
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(`<!doctype html><html><head><title>Canvas Bench</title></head><body><article>
				<p>Detailed benchmark narrative exploring throughput scaling across streaming archival workers with zero silent drops.</p>
				<figure><canvas id="bench-canvas" width="280" height="120" aria-label="Scaling plot"></canvas><figcaption>Throughput scaling.</figcaption></figure>
				<script src="/draw.js"></script>
			</article></body></html>`))
		}
	}))
	defer srv.Close()

	// 1. With browser capturer disabled -> degrades cleanly to static + honest canvas omission.
	w1, db1, _ := newTestUnfurlEnv(t)
	w1.SetHTTPClient(srv.Client())
	w1.SetBrowserCapturer(NewCDPBrowserCapturer("/nonexistent/chrome"))
	ch1, _ := db1.GetChannel(t.Context(), "general")
	it1, _, err := db1.CreateItem(t.Context(), db.CreateItemInput{ChannelID: ch1.ID, Body: srv.URL + "/post"})
	if err != nil {
		t.Fatal(err)
	}
	w1.processLink(t.Context(), it1.Links[0])
	got1, err := db1.GetLinkEmbed(t.Context(), it1.Links[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if got1.ArchiveVersion != 2 || got1.CaptureMode != "static" || len(got1.Omissions) != 1 || got1.Omissions[0].Kind != "canvas" {
		t.Fatalf("expected graceful static fallback with honest canvas omission, got: version=%d mode=%q omissions=%+v", got1.ArchiveVersion, got1.CaptureMode, got1.Omissions)
	}

	// 2. With live browser capturer enabled -> explicit PreferBrowser refresh hydrates <canvas> to archived PNG with 0 omissions!
	w1.SetBrowserCapturer(cap)
	upgraded, err := w1.RefreshLinkWithOptions(t.Context(), it1.Links[0].ID, "user:test", RefreshOptions{PreferBrowser: true})
	if err != nil {
		t.Fatalf("RefreshLinkWithOptions(PreferBrowser:true) failed: %v", err)
	}
	if upgraded.ArchiveVersion != 2 || upgraded.CaptureMode != "browser" || len(upgraded.Omissions) != 0 {
		t.Fatalf("expected browser-hydrated canvas with 0 omissions, got: version=%d mode=%q omissions=%+v md=%q", upgraded.ArchiveVersion, upgraded.CaptureMode, upgraded.Omissions, upgraded.ArticleMarkdown)
	}
	if len(upgraded.Media) == 0 || upgraded.Media[0].MimeType != "image/png" {
		t.Fatalf("expected archived PNG media from canvas snapshot, got: %+v", upgraded.Media)
	}
}
