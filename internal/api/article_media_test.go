package api

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/user1303836/wzyrm/internal/backup"
	"github.com/user1303836/wzyrm/internal/config"
	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/events"
	"github.com/user1303836/wzyrm/internal/model"
	"github.com/user1303836/wzyrm/internal/plugins"
	"github.com/user1303836/wzyrm/internal/storage"
	"github.com/user1303836/wzyrm/internal/unfurl"
)

func newTestServerWithUnfurl(t *testing.T, client *http.Client) (*Server, *db.DB) {
	t.Helper()
	cfg := config.Default()
	cfg.SetDataDir(t.TempDir())
	cfg.Media.EnableUnfurl = true
	database, err := db.Open(cfg.DBPath())
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	storeMgr, err := storage.NewManager(cfg)
	if err != nil {
		t.Fatalf("storage.NewManager: %v", err)
	}
	bus := events.NewBus()
	unfurlW := unfurl.NewWorker(true, database, storeMgr, bus)
	if client != nil {
		unfurlW.SetHTTPClient(client)
	}
	srv := NewServer(cfg, database, storeMgr, bus, nil, unfurlW, plugins.NewManager(cfg.PluginsDir(), bus), nil)
	return srv, database
}

func makeTestPNGBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 30, G: 120, B: 220, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func makeTestAVIFBytes() []byte {
	var b bytes.Buffer
	_ = binary.Write(&b, binary.BigEndian, uint32(24))
	b.WriteString("ftypavif")
	_ = binary.Write(&b, binary.BigEndian, uint32(0))
	b.WriteString("mif1avif")
	return b.Bytes()
}

func TestMergedArticleBlobScopesCopyAndTrash(t *testing.T) {
	ctx := t.Context()
	s, d := newTestServer(t)
	h := s.Handler()
	a := createChannelForMergeTest(t, h, "Essays")
	b := createChannelForMergeTest(t, h, "Sketches")
	other := createChannelForMergeTest(t, h, "Reading")
	post, _, err := d.CreateItem(ctx, db.CreateItemInput{ChannelID: a.ID, Body: "https://example.org/essay"})
	if err != nil {
		t.Fatal(err)
	}
	hash, size, err := s.store.Store.Put(ctx, bytes.NewReader(makeTestPNGBytes(t, 20, 32)))
	if err != nil {
		t.Fatal(err)
	}
	link, _, err := d.SaveLinkEmbedMedia(ctx, post.Links[0].ID, []model.LinkMedia{{
		URL: "https://example.org/figure.png", BlobHash: hash, SizeBytes: size, MimeType: "image/png",
	}})
	if err != nil {
		t.Fatal(err)
	}
	reader := func(name string, scopes ...string) map[string]string {
		token := createTokenForTest(t, h, name, append(scopes, "channels:read", "attachments:read"))
		return map[string]string{"Authorization": "Bearer " + token}
	}
	partial := reader("partial", "items:read:essays")
	both := reader("both", "items:read:essays", "items:read:sketches")
	outside := reader("outside", "items:read:reading", "items:write:reading")
	check := func(label string, headers map[string]string, want int) {
		t.Helper()
		rec := doReq(h, "GET", link.Media[0].BlobURL, nil, headers)
		if rec.Code != want {
			t.Errorf("%s: blob returned %d, want %d", label, rec.Code, want)
		}
	}
	check("source", partial, 200)
	check("outside", outside, 404)
	check("global", reader("all", "items:read:*"), 200)
	check("legacy", reader("legacy"), 200)
	postJSONMergeTest(t, h, "/api/v1/channels/merge", map[string]any{
		"source_channel_ids": []string{a.ID, b.ID}, "name": "Library",
	}, nil, 200, nil)
	check("downgraded", partial, 403)
	check("all sources", both, 200)
	check("retired scope", reader("retired", "channels:read:essays"), 404)
	check("still outside", outside, 404)

	path := "/api/v1/channels/" + other.ID + "/items/copy"
	body := map[string]any{"entries": []db.CopyEntry{{ItemID: post.ID}}}
	postJSONMergeTest(t, h, path, body, outside, 403, nil)
	var copies []model.Item
	copier := reader("copier", "items:read:library", "items:write:reading")
	postJSONMergeTest(t, h, path, body, copier, 201, &copies)
	check("readable copy", outside, 200)
	before, err := d.LatestSeq(ctx)
	if err != nil {
		t.Fatal(err)
	}
	postJSONMergeTest(t, h, path, map[string]any{
		"entries": []db.CopyEntry{{ItemID: copies[0].ID}, {ItemID: post.ID}},
	}, outside, 403, nil)
	if after, err := d.LatestSeq(ctx); err != nil || after != before {
		t.Fatalf("mixed copy was not atomic: %d to %d, %v", before, after, err)
	}
	if _, err := d.SoftDeleteItem(ctx, copies[0].ID, "test"); err != nil {
		t.Fatal(err)
	}
	check("trashed copy", outside, 404)
	check("original", both, 200)
	if _, _, err := d.Restore(ctx, "item", copies[0].ID, "test"); err != nil {
		t.Fatal(err)
	}
	check("restored copy", outside, 200)
	if _, err := d.SoftDeleteItem(ctx, post.ID, "test"); err != nil {
		t.Fatal(err)
	}
	if rec := doReq(h, "DELETE", "/api/v1/trash/item/"+post.ID, nil, nil); rec.Code != 200 {
		t.Fatal(rec.Code, rec.Body.String())
	}
	check("purged original", both, 404)
	check("copy after purge", outside, 200)
}

func TestCacheLinkMediaEndpointSVGSecurityAndHandoffBackup(t *testing.T) {
	ctx := t.Context()
	pngBytes := makeTestPNGBytes(t, 96, 64)
	svgBytes := []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 200 100"><script>alert(1)</script><rect width="200" height="100" fill="#111"/></svg>`)
	avifBytes := makeTestAVIFBytes()

	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/fig1.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBytes)
		case "/diag.svg":
			w.Header().Set("Content-Type", "image/svg+xml")
			_, _ = w.Write(svgBytes)
		case "/pic.avif":
			w.Header().Set("Content-Type", "image/avif")
			_, _ = w.Write(avifBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer remote.Close()

	srcSrv, srcDB := newTestServerWithUnfurl(t, remote.Client())
	ch, _ := srcDB.GetChannel(ctx, "general")
	item, _, err := srcDB.CreateItem(ctx, db.CreateItemInput{
		ChannelID: ch.ID,
		Body:      "https://example.org/essay",
	})
	if err != nil {
		t.Fatal(err)
	}
	md := "Essay intro.\n\n![Figure 1](" + remote.URL + "/fig1.png)\n\n![Vector](" + remote.URL + "/diag.svg)\n\n![AVIF](" + remote.URL + "/pic.avif)"
	if _, err := srcDB.UpdateLinkEmbedWithArticle(ctx, item.Links[0].ID, "https://example.org/essay", "example.org", "Essay", "Summary", "", "", md, "Essay intro.", "ready"); err != nil {
		t.Fatal(err)
	}

	// 1. Read-only token must be rejected on cache-media endpoint.
	roTok, _, err := srcDB.CreateAPIToken(ctx, "ro", []string{"channels:read", "items:read:*", "attachments:read"}, "bot")
	if err != nil {
		t.Fatal(err)
	}
	roRec := doReq(srcSrv.Handler(), http.MethodPost, "/api/v1/links/"+item.Links[0].ID+"/cache-media", nil, map[string]string{
		"Authorization": "Bearer " + roTok,
	})
	if roRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for read-only token, got %d: %s", roRec.Code, roRec.Body.String())
	}

	// 2. Owner request hydrates all 3 images cleanly.
	rec := doReq(srcSrv.Handler(), http.MethodPost, "/api/v1/links/"+item.Links[0].ID+"/cache-media", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("cache-media returned %d: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Link model.LinkEmbed `json:"link"`
		Item model.Item      `json:"item"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !resp.Link.MediaHydrated || len(resp.Link.Media) != 3 {
		t.Fatalf("expected 3 hydrated media entries, got %+v", resp.Link)
	}

	mediaByMime := make(map[string]model.LinkMedia)
	for _, m := range resp.Link.Media {
		mediaByMime[m.MimeType] = m
	}

	// 3. Verify served Content-Type and strict SVG sandbox/nosniff/attachment headers.
	svgRec := doReq(srcSrv.Handler(), http.MethodGet, mediaByMime["image/svg+xml"].BlobURL, nil, nil)
	if svgRec.Code != http.StatusOK {
		t.Fatalf("SVG blob GET returned %d", svgRec.Code)
	}
	if ct := svgRec.Header().Get("Content-Type"); ct != "image/svg+xml" {
		t.Fatalf("SVG Content-Type = %q, want image/svg+xml", ct)
	}
	if csp := svgRec.Header().Get("Content-Security-Policy"); csp != "sandbox" {
		t.Fatalf("SVG CSP = %q, want sandbox", csp)
	}
	if nosniff := svgRec.Header().Get("X-Content-Type-Options"); nosniff != "nosniff" {
		t.Fatalf("SVG nosniff = %q", nosniff)
	}
	if disp := svgRec.Header().Get("Content-Disposition"); disp != "attachment" {
		t.Fatalf("SVG Content-Disposition = %q, want attachment", disp)
	}
	if !strings.Contains(svgRec.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("SVG Cache-Control missing immutable: %q", svgRec.Header().Get("Cache-Control"))
	}
	svgServed := svgRec.Body.String()
	if strings.Contains(strings.ToLower(svgServed), "<script") || !strings.Contains(svgServed, "<rect") {
		t.Fatalf("served SVG blob must be sanitized (script stripped, rect kept): %s", svgServed)
	}
	if !strings.Contains(rec.Body.String(), `"transparent":false`) {
		t.Fatalf("expected explicit transparent:false on wire JSON for opaque media: %s", rec.Body.String())
	}

	avifRec := doReq(srcSrv.Handler(), http.MethodGet, mediaByMime["image/avif"].BlobURL, nil, nil)
	if avifRec.Code != http.StatusOK || avifRec.Header().Get("Content-Type") != "image/avif" {
		t.Fatalf("AVIF blob GET = %d ct=%q", avifRec.Code, avifRec.Header().Get("Content-Type"))
	}

	// The outgoing snapshot can omit a missing cache entry without losing the remaining figures.
	other := createChannelForMergeTest(t, srcSrv.Handler(), "Essays")
	var merged model.MergeChannelsResult
	postJSONMergeTest(t, srcSrv.Handler(), "/api/v1/channels/merge", map[string]any{
		"source_channel_ids": []string{ch.ID, other.ID}, "name": "Library",
	}, nil, 200, &merged)
	if _, _, err := srcDB.SaveLinkEmbedMedia(ctx, resp.Link.ID, []model.LinkMedia{{
		URL: "https://example.org/missing.png", BlobHash: strings.Repeat("b", 64),
	}}); err != nil {
		t.Fatal(err)
	}
	dstSrv, dstDB := newTestServerWithUnfurl(t, nil)
	dstTS := httptest.NewServer(dstSrv.Handler())
	defer dstTS.Close()

	srcSrv.runLibraryHandoff(dstTS.URL, "", false)
	if srcSrv.handoffState.Phase != "completed" {
		t.Fatalf("handoff failed: %+v", srcSrv.handoffState)
	}
	if id, _, err := dstDB.ResolveChannel(ctx, ch.ID); err != nil || id != merged.TargetChannel.ID {
		t.Fatalf("handoff redirect: %q, %v", id, err)
	}
	if link, err := dstDB.GetLinkEmbed(ctx, resp.Link.ID); err != nil || link.MediaHydrated || len(link.Media) != 3 {
		t.Fatalf("handoff failed to prune missing figure: %+v, %v", link, err)
	}
	if _, err := dstDB.AuthenticateToken(ctx, roTok); err != nil {
		t.Fatalf("handoff lost API token: %v", err)
	}
	for mime, m := range mediaByMime {
		gotDst := doReq(dstSrv.Handler(), http.MethodGet, m.BlobURL, nil, nil)
		if gotDst.Code != http.StatusOK {
			t.Fatalf("handoff destination missing %s blob %s: HTTP %d", mime, m.BlobURL, gotDst.Code)
		}
	}

	// 5. Verify Backup + Restore preserves inline article image blobs and DB rows!
	bDir := t.TempDir()
	bMgr := backup.NewManager(srcSrv.cfg, srcDB, srcSrv.store)
	key := bMgr.IssueKey()
	if _, err := bMgr.Configure(ctx, backup.Setup{
		BackupConfig: backup.BackupConfig{Provider: "folder", Destination: bDir},
		RecoveryKey:  key,
		KeySaved:     true,
	}); err != nil {
		t.Fatalf("backup Configure: %v", err)
	}
	_, mf, err := bMgr.Run(ctx)
	if err != nil {
		t.Fatalf("backup Run: %v", err)
	}

	restoredSrv, restoredDB := newTestServerWithUnfurl(t, nil)
	rMgr := backup.NewManager(restoredSrv.cfg, restoredDB, restoredSrv.store)
	if _, err := rMgr.Recover(ctx, backup.RestoreRequest{
		Source:         backup.Source{Provider: "folder", Path: bDir, RecoveryKey: key},
		LibraryID:      mf.LibraryID,
		Snapshot:       mf.LatestSnapshot,
		ConfirmReplace: true,
	}); err != nil {
		t.Fatalf("backup Recover: %v", err)
	}
	restoredItem, err := restoredDB.GetItem(ctx, item.ID)
	if err != nil || restoredItem.ChannelID != merged.TargetChannel.ID || len(restoredItem.Links) != 1 ||
		restoredItem.Links[0].MediaHydrated || len(restoredItem.Links[0].Media) != 3 {
		t.Fatalf("restored item missing article media: %+v err=%v", restoredItem, err)
	}
	for mime, m := range mediaByMime {
		gotRest := doReq(restoredSrv.Handler(), http.MethodGet, m.BlobURL, nil, nil)
		if gotRest.Code != http.StatusOK {
			t.Fatalf("restored hub missing %s blob %s: HTTP %d", mime, m.BlobURL, gotRest.Code)
		}
	}
}

func TestRefreshLinkEndpointAuthFailClosedAndSearch(t *testing.T) {
	ctx := t.Context()
	mode := 0 // 0=valid rich article, 1=500, 2=empty paywall
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode {
		case 1:
			http.Error(w, "boom", http.StatusInternalServerError)
		case 2:
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(`<!doctype html><html><head><title>Login</title></head><body><main><p>Sign in.</p></main></body></html>`))
		default:
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(`<!doctype html><html><head><title>Kumi Memory</title></head><body><article>
				<p>Full refreshed research post containing uniqueKumiRefreshToken and inline architecture diagrams.</p>
				<figure><svg viewBox="0 0 360 140" role="img" aria-label="Memory cycle"><rect width="360" height="140" fill="#181d26"/><text x="180" y="75" fill="#fff">Cycle</text></svg><figcaption>Cycle caption.</figcaption></figure>
				<table><thead><tr><th>Bench</th><th>Pass</th></tr></thead><tbody><tr><td>DolphinBench</td><td>85.7%</td></tr></tbody></table>
			</article></body></html>`))
		}
	}))
	defer remote.Close()

	srv, database := newTestServerWithUnfurl(t, remote.Client())
	ch, _ := database.GetChannel(ctx, "general")
	item, _, err := database.CreateItem(ctx, db.CreateItemInput{
		ChannelID: ch.ID,
		Body:      remote.URL + "/article",
	})
	if err != nil {
		t.Fatal(err)
	}
	linkID := item.Links[0].ID
	if _, err := database.SetArchivedLink(ctx, model.LinkEmbed{
		ID:              linkID,
		CanonicalURL:    remote.URL + "/article",
		Domain:          "127.0.0.1",
		Title:           "Legacy Saved Post",
		ArticleMarkdown: "Old image-free archive.",
		ArticleText:     "Old image-free archive.",
		MediaHydrated:   true,
	}); err != nil {
		t.Fatal(err)
	}

	// 1. Read-only and wrong-channel tokens are rejected with 403.
	roTok, _, err := database.CreateAPIToken(ctx, "ro-refresh", []string{"channels:read", "items:read:*"}, "bot")
	if err != nil {
		t.Fatal(err)
	}
	if rec := doReq(srv.Handler(), http.MethodPost, "/api/v1/links/"+linkID+"/refresh", nil, map[string]string{
		"Authorization": "Bearer " + roTok,
	}); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for read-only token, got %d: %s", rec.Code, rec.Body.String())
	}

	// 2. Upstream 500 -> 502 Bad Gateway, preserving old archive.
	mode = 1
	if rec := doReq(srv.Handler(), http.MethodPost, "/api/v1/links/"+linkID+"/refresh", nil, nil); rec.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 on upstream error, got %d: %s", rec.Code, rec.Body.String())
	}
	if lk, _ := database.GetLinkEmbed(ctx, linkID); lk.ArticleMarkdown != "Old image-free archive." {
		t.Fatalf("502 overwrote archive: %+v", lk)
	}

	// 3. Degraded empty/paywall page -> 422 Unprocessable Entity, preserving old archive.
	mode = 2
	if rec := doReq(srv.Handler(), http.MethodPost, "/api/v1/links/"+linkID+"/refresh", nil, nil); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 on degraded page, got %d: %s", rec.Code, rec.Body.String())
	}
	if lk, _ := database.GetLinkEmbed(ctx, linkID); lk.ArticleMarkdown != "Old image-free archive." {
		t.Fatalf("422 overwrote archive: %+v", lk)
	}

	// 4. Valid refresh upgrades pre-hydrated post with SVG + table + explicit transparent:false + FTS5.
	mode = 0
	rec := doReq(srv.Handler(), http.MethodPost, "/api/v1/links/"+linkID+"/refresh", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("refresh returned %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"transparent":false`) {
		t.Fatalf("expected explicit transparent:false on wire JSON for opaque SVG: %s", rec.Body.String())
	}
	var resp struct {
		Link model.LinkEmbed `json:"link"`
		Item model.Item      `json:"item"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Link.ID != linkID || resp.Item.ID != item.ID || len(resp.Link.Media) != 1 || resp.Link.Media[0].MimeType != "image/svg+xml" ||
		resp.Link.Media[0].Transparent || !strings.Contains(resp.Link.ArticleMarkdown, "| DolphinBench | 85.7% |") || len(resp.Link.Omissions) != 0 {
		t.Fatalf("unexpected refreshed payload: %+v", resp.Link)
	}

	// Verify served SVG blob security headers.
	svgRec := doReq(srv.Handler(), http.MethodGet, resp.Link.Media[0].BlobURL, nil, nil)
	if svgRec.Code != http.StatusOK || svgRec.Header().Get("Content-Type") != "image/svg+xml" ||
		svgRec.Header().Get("Content-Security-Policy") != "sandbox" ||
		svgRec.Header().Get("X-Content-Type-Options") != "nosniff" ||
		svgRec.Header().Get("Content-Disposition") != "attachment" {
		t.Fatalf("unexpected SVG blob headers: code=%d hdr=%v", svgRec.Code, svgRec.Header())
	}

	// Verify FTS5 finds refreshed text.
	if hits, err := database.Search(ctx, db.ParseSearchQuery("uniqueKumiRefreshToken")); err != nil || len(hits) != 1 || hits[0].ID != item.ID {
		t.Fatalf("FTS5 search failed after API refresh: len=%d err=%v", len(hits), err)
	}

	// 5. Disabled unfurl worker returns 503.
	disSrv, disDB := newTestServer(t)
	disCh, _ := disDB.GetChannel(ctx, "general")
	disItem, _, err := disDB.CreateItem(ctx, db.CreateItemInput{ChannelID: disCh.ID, Body: "https://example.org/dis"})
	if err != nil {
		t.Fatal(err)
	}
	if rec := doReq(disSrv.Handler(), http.MethodPost, "/api/v1/links/"+disItem.Links[0].ID+"/refresh", nil, nil); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when unfurl disabled, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestRefreshLinkRejectsUnsolicited206AndRetainsCachedMediaOn503(t *testing.T) {
	ctx := t.Context()
	fullPage := `<!doctype html><html><head><title>Goldfinch Study</title></head><body><article>
		<p>First introductory paragraph about long-horizon archival fidelity and deterministic extraction across complex scientific blog posts.</p>
		<p>Second introductory paragraph verifying that refresh never silently truncates a complete saved archive when an upstream sends partial content.</p>
		<p>Third introductory paragraph describing cached diagram blobs and searchable full-text indexing in SQLite FTS5.</p>
		<p>Fourth introductory paragraph leading into the primary figure and concluding observations below.</p>
		<figure><img src="/fig.svg" alt="Primary diagram"><figcaption>Primary diagram caption.</figcaption></figure>
		<figure><img src="/removable.svg" alt="Removable diagram"><figcaption>Removable diagram caption.</figcaption></figure>
		<p>Concluding paragraph containing the unique sentinel GoldfinchPreserved that must remain searchable after any partial response.</p>
	</article></body></html>`
	trimmedPage := `<!doctype html><html><head><title>Goldfinch Study</title></head><body><article>
		<p>First introductory paragraph about long-horizon archival fidelity and deterministic extraction across complex scientific blog posts.</p>
		<p>Second introductory paragraph verifying that refresh never silently truncates a complete saved archive when an upstream sends partial content.</p>
		<p>Third introductory paragraph describing cached diagram blobs and searchable full-text indexing in SQLite FTS5.</p>
		<p>Fourth introductory paragraph leading into the primary figure and concluding observations below.</p>
		<figure><img src="/fig.svg" alt="Primary diagram"><figcaption>Primary diagram caption.</figcaption></figure>
		<p>Concluding paragraph containing the unique sentinel GoldfinchPreserved with the second figure genuinely removed.</p>
	</article></body></html>`
	partialBody := fullPage[:611]
	svgBody := []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 240 120"><rect width="240" height="120" fill="#181d26"/><text x="120" y="65" fill="#fff">Fig</text></svg>`)

	var (
		pageMode atomic.Int32 // 0=full 200, 1=unsolicited 206, 2=200 with Content-Range, 3=trimmedPage (removable.svg removed)
		fig503   atomic.Bool
	)
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/fig.svg":
			if fig503.Load() {
				http.Error(w, "temporary outage", http.StatusServiceUnavailable)
				return
			}
			w.Header().Set("Content-Type", "image/svg+xml")
			_, _ = w.Write(svgBody)
		case "/removable.svg":
			w.Header().Set("Content-Type", "image/svg+xml")
			_, _ = w.Write(svgBody)
		default:
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			switch pageMode.Load() {
			case 1:
				w.Header().Set("Content-Range", "bytes 0-610/2865")
				w.WriteHeader(http.StatusPartialContent)
				_, _ = w.Write([]byte(partialBody))
			case 2:
				w.Header().Set("Content-Range", "bytes 0-610/2865")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(partialBody))
			case 3:
				_, _ = w.Write([]byte(trimmedPage))
			default:
				_, _ = w.Write([]byte(fullPage))
			}
		}
	}))
	defer remote.Close()

	srv, database := newTestServerWithUnfurl(t, remote.Client())
	ch, _ := database.GetChannel(ctx, "general")
	item, _, err := database.CreateItem(ctx, db.CreateItemInput{
		ChannelID: ch.ID,
		Body:      remote.URL + "/post",
	})
	if err != nil {
		t.Fatal(err)
	}
	linkID := item.Links[0].ID

	// Baseline complete archive via refresh.
	rec := doReq(srv.Handler(), http.MethodPost, "/api/v1/links/"+linkID+"/refresh", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("baseline refresh failed %d: %s", rec.Code, rec.Body.String())
	}
	baseLink, err := database.GetLinkEmbed(ctx, linkID)
	if err != nil {
		t.Fatal(err)
	}
	baseItem, err := database.GetItem(ctx, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	baseSeq, err := database.LatestSeq(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(baseLink.Media) != 2 || len(baseLink.Omissions) != 0 || !strings.Contains(baseLink.ArticleText, "GoldfinchPreserved") {
		t.Fatalf("unexpected baseline archive: media=%d omissions=%+v", len(baseLink.Media), baseLink.Omissions)
	}
	var figHash string
	for _, m := range baseLink.Media {
		if m.URL == remote.URL+"/fig.svg" {
			figHash = m.BlobHash
		}
	}
	if figHash == "" {
		t.Fatalf("missing baseline fig.svg blob hash: %+v", baseLink.Media)
	}

	// P0-01: Unsolicited HTTP 206 and 200+Content-Range MUST return 502 and preserve archive, media, FTS, item seq, and event seq.
	for _, m := range []int32{1, 2} {
		pageMode.Store(m)
		badRec := doReq(srv.Handler(), http.MethodPost, "/api/v1/links/"+linkID+"/refresh", nil, nil)
		if badRec.Code != http.StatusBadGateway {
			t.Fatalf("mode %d expected 502 Bad Gateway, got %d: %s", m, badRec.Code, badRec.Body.String())
		}
		gotLink, err := database.GetLinkEmbed(ctx, linkID)
		if err != nil {
			t.Fatal(err)
		}
		gotItem, err := database.GetItem(ctx, item.ID)
		if err != nil {
			t.Fatal(err)
		}
		gotSeq, err := database.LatestSeq(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if gotLink.ArticleMarkdown != baseLink.ArticleMarkdown || gotLink.ArticleText != baseLink.ArticleText ||
			len(gotLink.Media) != 2 || gotItem.Seq != baseItem.Seq || gotSeq != baseSeq {
			t.Fatalf("mode %d mutated archive! seq=%d/%d itemSeq=%d/%d media=%d", m, gotSeq, baseSeq, gotItem.Seq, baseItem.Seq, len(gotLink.Media))
		}
		if hits, err := database.Search(ctx, db.ParseSearchQuery("GoldfinchPreserved")); err != nil || len(hits) != 1 {
			t.Fatalf("mode %d lost FTS hit: len=%d err=%v", m, len(hits), err)
		}
	}

	// P1-01: Refresh where unchanged /fig.svg returns 503 retains verified existing blob, while genuinely removed /removable.svg is dropped.
	pageMode.Store(3)
	fig503.Store(true)
	rec2 := doReq(srv.Handler(), http.MethodPost, "/api/v1/links/"+linkID+"/refresh", nil, nil)
	if rec2.Code != http.StatusOK {
		t.Fatalf("refresh with 503 image failed %d: %s", rec2.Code, rec2.Body.String())
	}
	var resp2 struct {
		Link model.LinkEmbed `json:"link"`
	}
	if err := json.Unmarshal(rec2.Body.Bytes(), &resp2); err != nil {
		t.Fatal(err)
	}
	if len(resp2.Link.Media) != 1 || resp2.Link.Media[0].URL != remote.URL+"/fig.svg" || resp2.Link.Media[0].BlobURL != "/api/v1/blobs/"+figHash {
		t.Fatalf("expected verified fig.svg retained and removable.svg dropped, got media=%+v", resp2.Link.Media)
	}
	dbAfter503, err := database.GetLinkEmbed(ctx, linkID)
	if err != nil || len(dbAfter503.Media) != 1 || dbAfter503.Media[0].BlobHash != figHash {
		t.Fatalf("expected DB link_embed_media to retain figHash %s, got %+v err=%v", figHash, dbAfter503, err)
	}
	if len(resp2.Link.Omissions) != 0 {
		t.Fatalf("expected 0 omissions when existing fig.svg blob was retained, got %+v", resp2.Link.Omissions)
	}
	blobRec := doReq(srv.Handler(), http.MethodGet, resp2.Link.Media[0].BlobURL, nil, nil)
	if blobRec.Code != http.StatusOK || blobRec.Header().Get("Content-Type") != "image/svg+xml" {
		t.Fatalf("retained blob unreadable: code=%d ct=%q", blobRec.Code, blobRec.Header().Get("Content-Type"))
	}
}

func TestVisualBundleBlobSecurityHeadersACLAndRefreshOptions(t *testing.T) {
	ctx := t.Context()
	srv, database := newTestServerWithUnfurl(t, nil)
	h := srv.Handler()
	ch := createChannelForMergeTest(t, h, "Research")
	other := createChannelForMergeTest(t, h, "Private")

	item, _, err := database.CreateItem(ctx, db.CreateItemInput{
		ChannelID: ch.ID,
		Body:      "https://hatchery.build/blog/part2",
	})
	if err != nil {
		t.Fatal(err)
	}
	linkID := item.Links[0].ID

	styleBytes := []byte(unfurl.VisualStylePrefix + `:root[data-theme="dark"] .rlm-setup-grid { display: grid; }`)
	styleHash, styleSize, err := srv.store.Store.Put(ctx, bytes.NewReader(styleBytes))
	if err != nil {
		t.Fatal(err)
	}
	bundleBytes := []byte(`{"schema":"` + unfurl.VisualBundleSchema + `","style_blob_url":"/api/v1/blobs/` + styleHash + `","theme_support":"dual","capsules":{"cap-1":{"id":"cap-1","kind":"html_diagram","alt":"Grid","html":"<figure></figure>"}}}`)
	bundleHash, bundleSize, err := srv.store.Store.Put(ctx, bytes.NewReader(bundleBytes))
	if err != nil {
		t.Fatal(err)
	}

	if _, err := database.SetArchivedLink(ctx, model.LinkEmbed{
		ID:              linkID,
		CanonicalURL:    "https://hatchery.build/blog/part2",
		Domain:          "hatchery.build",
		Title:           "Part 2",
		ArticleMarkdown: "Intro.\n\n![Grid](https://hatchery.build/blog/part2#wzyrm-capsule-cap-1)",
		ArticleText:     "Intro.",
		ArchiveVersion:  2,
		CaptureMode:     "static",
		MediaHydrated:   true,
		Media: []model.LinkMedia{
			{URL: "https://hatchery.build/blog/part2#wzyrm-style-" + styleHash, BlobHash: styleHash, MimeType: unfurl.VisualStyleMIME, SizeBytes: styleSize},
			{URL: "https://hatchery.build/blog/part2#wzyrm-capsules-" + bundleHash, BlobHash: bundleHash, MimeType: unfurl.VisualBundleMIME, SizeBytes: bundleSize},
		},
	}); err != nil {
		t.Fatal(err)
	}

	// Verify item JSON projects visual_bundle_url & visual_style_url and filters them out of media[].
	itemRec := doReq(h, http.MethodGet, "/api/v1/items/"+item.ID, nil, nil)
	if itemRec.Code != http.StatusOK {
		t.Fatalf("GET item failed %d: %s", itemRec.Code, itemRec.Body.String())
	}
	var gotItem model.Item
	if err := json.Unmarshal(itemRec.Body.Bytes(), &gotItem); err != nil {
		t.Fatal(err)
	}
	if len(gotItem.Links) != 1 || gotItem.Links[0].ArchiveVersion != 2 || gotItem.Links[0].CaptureMode != "static" ||
		gotItem.Links[0].VisualStyleURL != "/api/v1/blobs/"+styleHash ||
		gotItem.Links[0].VisualBundleURL != "/api/v1/blobs/"+bundleHash ||
		len(gotItem.Links[0].Media) != 0 || len(gotItem.Links[0].Omissions) != 0 {
		t.Fatalf("unexpected wire link payload: %+v", gotItem.Links)
	}

	// Verify strict security headers on both served blobs.
	for _, tc := range []struct {
		name, url, wantCT string
	}{
		{"style", gotItem.Links[0].VisualStyleURL, "text/plain; charset=utf-8"},
		{"bundle", gotItem.Links[0].VisualBundleURL, "application/json; charset=utf-8"},
	} {
		rec := doReq(h, http.MethodGet, tc.url, nil, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s GET failed: %d", tc.name, rec.Code)
		}
		if rec.Header().Get("Content-Type") != tc.wantCT ||
			rec.Header().Get("X-Content-Type-Options") != "nosniff" ||
			rec.Header().Get("Content-Security-Policy") != "sandbox" ||
			rec.Header().Get("Content-Disposition") != "attachment" ||
			!strings.Contains(rec.Header().Get("Cache-Control"), "immutable") {
			t.Fatalf("%s unexpected headers: %v", tc.name, rec.Header())
		}
	}

	// Verify channel-scoped ACLs block unauthorized tokens from reading style/bundle blobs.
	otherTok := createTokenForTest(t, h, "other-ch", []string{"channels:read", "attachments:read", "items:read:" + other.Slug})
	allowedTok := createTokenForTest(t, h, "ok-ch", []string{"channels:read", "attachments:read", "items:read:" + ch.Slug})
	for _, blobURL := range []string{gotItem.Links[0].VisualStyleURL, gotItem.Links[0].VisualBundleURL} {
		if rec := doReq(h, http.MethodGet, blobURL, nil, map[string]string{"Authorization": "Bearer " + otherTok}); rec.Code != http.StatusNotFound {
			t.Fatalf("unauthorized channel token accessed %s: HTTP %d", blobURL, rec.Code)
		}
		if rec := doReq(h, http.MethodGet, blobURL, nil, map[string]string{"Authorization": "Bearer " + allowedTok}); rec.Code != http.StatusOK {
			t.Fatalf("authorized channel token denied %s: HTTP %d", blobURL, rec.Code)
		}
	}

	// Verify malformed JSON body on /refresh returns 400 Bad Request cleanly.
	badRec := doReq(h, http.MethodPost, "/api/v1/links/"+linkID+"/refresh", strings.NewReader("{bad-json"), nil)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on malformed refresh options, got %d: %s", badRec.Code, badRec.Body.String())
	}
}

func TestRefreshLinkEndpointFailClosedWhenBrowserUnavailable(t *testing.T) {
	cap := unfurl.NewAutoBrowserCapturer()
	if !cap.Available() {
		t.Skip("no local headless Chromium binary installed")
	}
	ctx := t.Context()

	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/chart.js":
			w.Header().Set("Content-Type", "application/javascript")
			_, _ = w.Write([]byte(`
				const c = document.getElementById('api-canvas');
				if (c) { const ctx = c.getContext('2d'); ctx.fillStyle = '#3b82f6'; ctx.fillRect(8, 8, 200, 80); }
			`))
		default:
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(`<!doctype html><html><head><title>Dynamic API Post</title></head><body><article>
				<p>API refresh fail-closed regression test verifying browser-captured canvas visuals stay intact when browser capture is later disabled.</p>
				<figure><canvas id="api-canvas" width="260" height="110" aria-label="API chart"></canvas><figcaption>API chart caption.</figcaption></figure>
				<script src="/chart.js"></script>
			</article></body></html>`))
		}
	}))
	defer remote.Close()

	srv, database := newTestServerWithUnfurl(t, remote.Client())
	srv.unfurl.SetBrowserCapturer(cap)
	ch, _ := database.GetChannel(ctx, "general")
	item, _, err := database.CreateItem(ctx, db.CreateItemInput{
		ChannelID: ch.ID,
		Body:      remote.URL + "/post",
	})
	if err != nil {
		t.Fatal(err)
	}
	linkID := item.Links[0].ID

	// Initial refresh with Chromium available captures canvas cleanly.
	okRec := doReq(srv.Handler(), http.MethodPost, "/api/v1/links/"+linkID+"/refresh", strings.NewReader(`{}`), nil)
	if okRec.Code != http.StatusOK {
		t.Fatalf("initial browser refresh failed %d: %s", okRec.Code, okRec.Body.String())
	}
	before, err := database.GetLinkEmbed(ctx, linkID)
	if err != nil || before.CaptureMode != "browser" || len(before.Media) == 0 || len(before.Omissions) != 0 {
		t.Fatalf("unexpected initial browser archive: %+v err=%v", before, err)
	}

	// Disable browser (WZYRM_BROWSER_BIN=off equivalent) -> POST /refresh MUST return 503 and preserve prior copy!
	srv.unfurl.SetBrowserCapturer(unfurl.NewCDPBrowserCapturer("/nonexistent/wzyrm-off"))
	failRec := doReq(srv.Handler(), http.MethodPost, "/api/v1/links/"+linkID+"/refresh", strings.NewReader(`{}`), nil)
	if failRec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when browser capture unavailable for dynamic refresh, got %d: %s", failRec.Code, failRec.Body.String())
	}
	if !strings.Contains(strings.ToLower(failRec.Body.String()), "kept previous") {
		t.Fatalf("expected error message reporting previous copy was kept, got: %s", failRec.Body.String())
	}
	after, err := database.GetLinkEmbed(ctx, linkID)
	if err != nil || after.CaptureMode != "browser" || after.ArticleMarkdown != before.ArticleMarkdown ||
		len(after.Media) != len(before.Media) || len(after.Omissions) != 0 {
		t.Fatalf("503 refresh mutated previous browser archive: before=%+v after=%+v", before, after)
	}
}
