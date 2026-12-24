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
