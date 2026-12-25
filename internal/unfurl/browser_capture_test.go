package unfurl

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/storage"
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

func TestSafeCaptureRedirectLocation(t *testing.T) {
	base, _ := url.Parse("https://example.org/blog/post")

	goodCases := []struct {
		raw  string
		want string
	}{
		{"/blog/v2", "https://example.org/blog/v2"},
		{"https://cdn.example.org/chart.js", "https://cdn.example.org/chart.js"},
		{"http://example.org/legacy", "http://example.org/legacy"},
	}
	for _, tc := range goodCases {
		got, ok := safeCaptureRedirectLocation(base, tc.raw)
		if !ok || got != tc.want {
			t.Errorf("safeCaptureRedirectLocation(%q) = (%q, %v), want (%q, true)", tc.raw, got, ok, tc.want)
		}
	}

	badCases := []string{
		"",
		"file:///etc/passwd",
		"javascript:alert(1)",
		"data:text/html,<script>alert(1)</script>",
		"chrome://settings",
		"about:blank",
		"ftp://example.org/file",
		"https://user:pass@example.org/secret",
		"https://example.org/ok\r\nX-Injected: 1",
	}
	for _, raw := range badCases {
		if got, ok := safeCaptureRedirectLocation(base, raw); ok {
			t.Errorf("safeCaptureRedirectLocation(%q) unexpectedly allowed -> %q", raw, got)
		}
	}
}

func TestCDPBrowserCapturerRejectsNonHTTPRedirectLocation(t *testing.T) {
	cap := NewAutoBrowserCapturer()
	if !cap.Available() {
		t.Skip("no local headless Chromium binary installed")
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/redir-file":
			w.Header().Set("Location", "file:///etc/passwd")
			w.WriteHeader(http.StatusFound)
		case "/redir-ok":
			w.Header().Set("Location", "/final")
			w.WriteHeader(http.StatusFound)
		case "/final":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(`<!doctype html><html><head><title>Redirect OK</title></head><body><article>
				<p>Successfully followed a valid HTTP redirect to the final article destination with plenty of readable text.</p>
			</article></body></html>`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	// 1. Redirect to file:///etc/passwd MUST fail cleanly (blocked before browser navigates).
	if _, err := cap.Capture(t.Context(), srv.URL+"/redir-file", srv.Client()); err == nil {
		t.Fatalf("expected non-HTTP file:// redirect to fail capture")
	}

	// 2. Relative HTTP redirect MUST still succeed cleanly.
	got, err := cap.Capture(t.Context(), srv.URL+"/redir-ok", srv.Client())
	if err != nil {
		t.Fatalf("valid HTTP redirect failed: %v", err)
	}
	if !strings.Contains(string(got.HTML), "valid HTTP redirect") || !strings.HasSuffix(got.FinalURL, "/final") {
		t.Fatalf("unexpected redirected capture result: finalURL=%q html=%.300s", got.FinalURL, string(got.HTML))
	}
}

type stubErrorCapturer struct {
	available bool
	err       error
}

func (s stubErrorCapturer) Available() bool { return s.available }
func (s stubErrorCapturer) Capture(context.Context, string, *http.Client) (*CapturedPage, error) {
	return nil, s.err
}

type failPutBlobStore struct {
	storage.BlobStore
}

func (f failPutBlobStore) Put(context.Context, io.Reader) (string, int64, error) {
	return "", 0, errors.New("simulated blob write failure")
}

func (f failPutBlobStore) PutFromFile(context.Context, string, bool) (string, int64, string, error) {
	return "", 0, "", errors.New("simulated blob write failure")
}

// TestRefreshFailClosedOnBrowserUnavailableTimeoutBlockedDepsBlobWriteAndSourceEdit
// covers every failure mode from QA Round 1 P0 independently plus genuine source edits.
func TestRefreshFailClosedOnBrowserUnavailableTimeoutBlockedDepsBlobWriteAndSourceEdit(t *testing.T) {
	cap := NewAutoBrowserCapturer()
	if !cap.Available() {
		t.Skip("no local headless Chromium binary installed")
	}

	var (
		pageMode     atomic.Int32 // 0=dynamic canvas+d3 v1, 1=dynamic v2 edit, 2=charts removed static edit
		blockChartJS atomic.Bool
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/chart.js":
			if blockChartJS.Load() {
				http.Error(w, "script dependency blocked", http.StatusServiceUnavailable)
				return
			}
			w.Header().Set("Content-Type", "application/javascript")
			_, _ = w.Write([]byte(`
				const c = document.getElementById('qa-canvas');
				if (c) {
					const ctx = c.getContext('2d');
					ctx.fillStyle = '#3b82f6';
					ctx.fillRect(10, 12, 220, 96);
				}
				const d3Mount = document.getElementById('d3-mount');
				if (d3Mount) {
					d3Mount.innerHTML = '<svg viewBox="0 0 260 110" role="img" aria-label="Dynamic D3 line"><rect x="4" y="4" width="252" height="102" fill="#181d26"/><path d="M16 90 L90 45 L170 60 L240 20" fill="none" stroke="#8fa3ff" stroke-width="3"/></svg>';
				}
			`))
		default:
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			switch pageMode.Load() {
			case 1:
				_, _ = w.Write([]byte(`<!doctype html><html><head><title>Telemetry V2</title></head><body><article>
					<p>Updated telemetry essay versionTwoSentinel with revised dynamic histogram and line plot.</p>
					<figure><canvas id="qa-canvas" width="280" height="120" aria-label="Histogram V2"></canvas><figcaption>Histogram V2.</figcaption></figure>
					<figure><div id="d3-mount" class="recharts-wrapper"></div><figcaption>Line plot V2.</figcaption></figure>
					<script src="/chart.js"></script>
				</article></body></html>`))
			case 2:
				_, _ = w.Write([]byte(`<!doctype html><html><head><title>Telemetry Static</title></head><body><article>
					<p>Author replaced the interactive charts with static prose staticEditSentinel and a plain summary table.</p>
					<table><thead><tr><th>Metric</th><th>Value</th></tr></thead><tbody><tr><td>P99</td><td>12ms</td></tr></tbody></table>
				</article></body></html>`))
			default:
				_, _ = w.Write([]byte(`<!doctype html><html><head><title>Telemetry V1</title></head><body><article>
					<p>Original telemetry essay versionOneSentinel containing both a canvas histogram and a client-hydrated SVG line plot.</p>
					<figure><canvas id="qa-canvas" width="280" height="120" aria-label="Histogram V1"></canvas><figcaption>Histogram V1.</figcaption></figure>
					<figure><div id="d3-mount" class="recharts-wrapper"></div><figcaption>Line plot V1.</figcaption></figure>
					<script src="/chart.js"></script>
				</article></body></html>`))
			}
		}
	}))
	defer srv.Close()

	w, database, _ := newTestUnfurlEnv(t)
	w.SetHTTPClient(srv.Client())
	w.SetBrowserCapturer(cap)

	ch, err := database.GetChannel(t.Context(), "general")
	if err != nil {
		t.Fatal(err)
	}
	item, _, err := database.CreateItem(t.Context(), db.CreateItemInput{ChannelID: ch.ID, Body: srv.URL + "/telemetry"})
	if err != nil {
		t.Fatal(err)
	}
	linkID := item.Links[0].ID

	// Baseline: initial browser-captured archive succeeds cleanly with 0 omissions.
	w.processLink(t.Context(), item.Links[0])
	base, err := database.GetLinkEmbed(t.Context(), linkID)
	if err != nil {
		t.Fatal(err)
	}
	if base.CaptureMode != "browser" || len(base.Omissions) != 0 || len(base.Media) == 0 || !strings.Contains(base.ArticleText, "versionOneSentinel") {
		t.Fatalf("unexpected baseline browser archive: mode=%q media=%d bundle=%q omissions=%+v", base.CaptureMode, len(base.Media), base.VisualBundleURL, base.Omissions)
	}
	assertPreserved := func(label string) {
		t.Helper()
		cur, err := database.GetLinkEmbed(t.Context(), linkID)
		if err != nil {
			t.Fatalf("%s: GetLinkEmbed: %v", label, err)
		}
		if cur.CaptureMode != "browser" || cur.ArticleMarkdown != base.ArticleMarkdown || cur.ArticleText != base.ArticleText ||
			cur.VisualBundleURL != base.VisualBundleURL || len(cur.Media) != len(base.Media) || len(cur.Omissions) != 0 {
			t.Fatalf("%s mutated intact archive! got mode=%q media=%d bundle=%q omissions=%+v", label, cur.CaptureMode, len(cur.Media), cur.VisualBundleURL, cur.Omissions)
		}
	}

	// 1. Missing browser (WZYRM_BROWSER_BIN=off) MUST fail closed and keep intact browser archive.
	w.SetBrowserCapturer(NewCDPBrowserCapturer("/nonexistent/wzyrm-off"))
	if _, err := w.RefreshLink(t.Context(), linkID, "user:qa"); !errors.Is(err, ErrRefreshCaptureIncomplete) {
		t.Fatalf("missing browser refresh err = %v, want ErrRefreshCaptureIncomplete", err)
	}
	assertPreserved("missing browser")

	// 2. Browser capture timeout MUST fail closed and keep intact browser archive.
	w.SetBrowserCapturer(stubErrorCapturer{available: true, err: context.DeadlineExceeded})
	if _, err := w.RefreshLink(t.Context(), linkID, "user:qa"); !errors.Is(err, ErrRefreshCaptureIncomplete) {
		t.Fatalf("timeout refresh err = %v, want ErrRefreshCaptureIncomplete", err)
	}
	assertPreserved("capture timeout")

	// 3. Blocked dependent script resource (/chart.js 503) MUST fail closed and keep intact browser archive.
	w.SetBrowserCapturer(cap)
	blockChartJS.Store(true)
	if _, err := w.RefreshLink(t.Context(), linkID, "user:qa"); !errors.Is(err, ErrRefreshCaptureIncomplete) {
		t.Fatalf("blocked dep refresh err = %v, want ErrRefreshCaptureIncomplete", err)
	}
	assertPreserved("blocked dependent resource")
	blockChartJS.Store(false)

	// 4. Failed blob write during refresh MUST fail closed and keep intact browser archive.
	origStore := w.store.Store
	w.store.Store = failPutBlobStore{BlobStore: origStore}
	if _, err := w.RefreshLink(t.Context(), linkID, "user:qa"); !errors.Is(err, ErrRefreshPersistFailed) {
		w.store.Store = origStore
		t.Fatalf("failed blob write refresh err = %v, want ErrRefreshPersistFailed", err)
	}
	w.store.Store = origStore
	assertPreserved("failed blob write")

	// 5a. Genuine source edit (updated prose + updated working dynamic charts) MUST succeed.
	pageMode.Store(1)
	v2, err := w.RefreshLink(t.Context(), linkID, "user:qa")
	if err != nil {
		t.Fatalf("genuine dynamic source edit failed: %v", err)
	}
	if v2.CaptureMode != "browser" || len(v2.Omissions) != 0 || !strings.Contains(v2.ArticleText, "versionTwoSentinel") {
		t.Fatalf("unexpected v2 dynamic edit result: mode=%q omissions=%+v text=%q", v2.CaptureMode, v2.Omissions, v2.ArticleText)
	}

	// 5b. Genuine source edit removing dynamic charts completely MUST succeed even with browser off!
	pageMode.Store(2)
	w.SetBrowserCapturer(NewCDPBrowserCapturer("/nonexistent/wzyrm-off"))
	vStatic, err := w.RefreshLink(t.Context(), linkID, "user:qa")
	if err != nil {
		t.Fatalf("genuine static chart-removal edit failed: %v", err)
	}
	if vStatic.CaptureMode != "static" || len(vStatic.Omissions) != 0 || !strings.Contains(vStatic.ArticleText, "staticEditSentinel") || !strings.Contains(vStatic.ArticleMarkdown, "| P99 | 12ms |") {
		t.Fatalf("unexpected static edit result: mode=%q omissions=%+v md=%q", vStatic.CaptureMode, vStatic.Omissions, vStatic.ArticleMarkdown)
	}
}
