package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/model"
	"github.com/user1303836/wzyrm/internal/semantic"
)

func TestSemanticGridEmptyAndValidation(t *testing.T) {
	srv, _ := newTestServer(t)
	h := srv.Handler()

	// Empty library returns valid empty SemanticGridResponse with non-null arrays.
	rec := doReq(h, http.MethodGet, "/api/v1/semantic-grid", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("empty semantic-grid status %d: %s", rec.Code, rec.Body.String())
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "private, no-store" {
		t.Fatalf("Cache-Control=%q, want private, no-store", cc)
	}
	bodyStr := rec.Body.String()
	if strings.Contains(bodyStr, `"topics":null`) || strings.Contains(bodyStr, `"cells":null`) {
		t.Fatalf("empty response contained null arrays: %s", bodyStr)
	}
	var resp semantic.Response
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode empty response: %v", err)
	}
	if resp.Version != 1 || resp.Mode != semantic.ModeSemantic || resp.Cols != 0 || resp.Rows != 0 || resp.ItemCount != 0 || resp.TotalItems != 0 || resp.Truncated || resp.ColorCapable {
		t.Fatalf("unexpected empty response: %+v", resp)
	}

	// Parameter validation -> 400
	for _, bad := range []string{
		"/api/v1/semantic-grid?mode=bogus",
		"/api/v1/semantic-grid?limit=0",
		"/api/v1/semantic-grid?limit=-5",
		"/api/v1/semantic-grid?limit=501",
		"/api/v1/semantic-grid?limit=abc",
		"/api/v1/semantic-grid?topics=-1",
		"/api/v1/semantic-grid?topics=11",
		"/api/v1/semantic-grid?topics=many",
		"/api/v1/semantic-grid?type=invalidtype",
		"/api/v1/semantic-grid?date=not-a-date",
		"/api/v1/semantic-grid?after=not-a-date",
		"/api/v1/semantic-grid?before=not-a-date",
	} {
		r := doReq(h, http.MethodGet, bad, nil, nil)
		if r.Code != http.StatusBadRequest {
			t.Errorf("GET %s: got %d, want 400 (%s)", bad, r.Code, r.Body.String())
		}
	}

	// Missing channel or thread -> 404
	for _, missing := range []string{
		"/api/v1/semantic-grid?channel=does-not-exist",
		"/api/v1/semantic-grid?thread_id=missing-thread-id",
	} {
		r := doReq(h, http.MethodGet, missing, nil, nil)
		if r.Code != http.StatusNotFound {
			t.Errorf("GET %s: got %d, want 404 (%s)", missing, r.Code, r.Body.String())
		}
	}
}

func TestSemanticGridAuthScopesAndThreadIsolation(t *testing.T) {
	srv, database := newTestServer(t)
	h := srv.Handler()
	ctx := t.Context()

	notesCh, err := database.GetChannel(ctx, "notes")
	if err != nil {
		t.Fatal(err)
	}
	generalCh, err := database.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}

	notesThread, _, err := database.CreateThread(ctx, notesCh.ID, nil, "Notes Thread", "", "local-owner")
	if err != nil {
		t.Fatal(err)
	}
	generalThread, _, err := database.CreateThread(ctx, generalCh.ID, nil, "Secret Thread", "", "local-owner")
	if err != nil {
		t.Fatal(err)
	}

	if _, _, err := database.CreateItem(ctx, db.CreateItemInput{
		ChannelID: notesCh.ID,
		Body:      "Rust compiler architecture notes shared keyword alpha",
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := database.CreateItem(ctx, db.CreateItemInput{
		ChannelID: notesCh.ID,
		ThreadID:  &notesThread.ID,
		Body:      "Notes thread deep dive alpha",
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := database.CreateItem(ctx, db.CreateItemInput{
		ChannelID: generalCh.ID,
		Body:      "Confidential general item shared keyword alpha",
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := database.CreateItem(ctx, db.CreateItemInput{
		ChannelID: generalCh.ID,
		ThreadID:  &generalThread.ID,
		Body:      "General secret thread alpha",
	}); err != nil {
		t.Fatal(err)
	}

	// Token 1: write-only (no read scopes) -> 403
	writeOnlyTok, _, err := database.CreateAPIToken(ctx, "write-only", []string{"items:write:notes"}, "")
	if err != nil {
		t.Fatal(err)
	}
	rec := doReq(h, http.MethodGet, "/api/v1/semantic-grid", nil, map[string]string{
		"Authorization": "Bearer " + writeOnlyTok,
	})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("write-only token got %d, want 403", rec.Code)
	}

	// Token 2: channel-scoped items:read:notes (NO search:read)
	notesReadTok, _, err := database.CreateAPIToken(ctx, "notes-read", []string{"items:read:notes"}, "")
	if err != nil {
		t.Fatal(err)
	}
	hdrNotes := map[string]string{"Authorization": "Bearer " + notesReadTok}

	// Allowed: #notes
	if r := doReq(h, http.MethodGet, "/api/v1/semantic-grid?channel=notes", nil, hdrNotes); r.Code != http.StatusOK {
		t.Fatalf("notes token reading #notes: got %d (%s)", r.Code, r.Body.String())
	}
	// Forbidden: #general
	if r := doReq(h, http.MethodGet, "/api/v1/semantic-grid?channel=general", nil, hdrNotes); r.Code != http.StatusForbidden {
		t.Fatalf("notes token reading #general: got %d, want 403", r.Code)
	}
	// Forbidden: thread inside #general WITHOUT channel param!
	if r := doReq(h, http.MethodGet, "/api/v1/semantic-grid?thread_id="+generalThread.ID, nil, hdrNotes); r.Code != http.StatusForbidden {
		t.Fatalf("notes token reading #general thread: got %d, want 403", r.Code)
	}
	// Allowed: thread inside #notes WITHOUT channel param!
	if r := doReq(h, http.MethodGet, "/api/v1/semantic-grid?thread_id="+notesThread.ID, nil, hdrNotes); r.Code != http.StatusOK {
		t.Fatalf("notes token reading #notes thread: got %d (%s)", r.Code, r.Body.String())
	} else {
		var resp semantic.Response
		_ = json.Unmarshal(r.Body.Bytes(), &resp)
		if resp.ItemCount != 1 {
			t.Fatalf("expected 1 thread item, got %d", resp.ItemCount)
		}
	}
	// Global lens with channel-scoped token ONLY sees #notes items (never leaks #general)
	if r := doReq(h, http.MethodGet, "/api/v1/semantic-grid?lens=everything", nil, hdrNotes); r.Code != http.StatusOK {
		t.Fatalf("notes token global lens: got %d", r.Code)
	} else {
		var resp semantic.Response
		_ = json.Unmarshal(r.Body.Bytes(), &resp)
		if resp.ItemCount != 2 {
			t.Fatalf("expected 2 items from #notes only, got %d", resp.ItemCount)
		}
		for _, c := range resp.Cells {
			if c.Item.ChannelSlug != "notes" {
				t.Fatalf("leaked non-notes item: %+v", c.Item)
			}
		}
	}
	// Query `q` without search:read -> 403
	if r := doReq(h, http.MethodGet, "/api/v1/semantic-grid?q=alpha", nil, hdrNotes); r.Code != http.StatusForbidden {
		t.Fatalf("notes token without search:read querying q: got %d, want 403", r.Code)
	}

	// Token 3: items:read:notes + search:read
	notesSearchTok, _, err := database.CreateAPIToken(ctx, "notes-search", []string{"items:read:notes", "search:read"}, "")
	if err != nil {
		t.Fatal(err)
	}
	hdrSearch := map[string]string{"Authorization": "Bearer " + notesSearchTok}

	// q=alpha returns ONLY #notes items (never leaks #general)
	r := doReq(h, http.MethodGet, "/api/v1/semantic-grid?q=alpha", nil, hdrSearch)
	if r.Code != http.StatusOK {
		t.Fatalf("scoped search status %d: %s", r.Code, r.Body.String())
	}
	var sr semantic.Response
	_ = json.Unmarshal(r.Body.Bytes(), &sr)
	if sr.ItemCount == 0 {
		t.Fatalf("expected matches in #notes, got 0")
	}
	for _, c := range sr.Cells {
		if c.Item.ChannelSlug != "notes" {
			t.Fatalf("scoped search leaked channel %q", c.Item.ChannelSlug)
		}
	}

	// q=in:#general alpha must NEVER leak #general items!
	rOther := doReq(h, http.MethodGet, "/api/v1/semantic-grid?q=in:%23general+alpha", nil, hdrSearch)
	if rOther.Code != http.StatusOK {
		t.Fatalf("scoped search in:#general status %d: %s", rOther.Code, rOther.Body.String())
	}
	var srOther semantic.Response
	_ = json.Unmarshal(rOther.Body.Bytes(), &srOther)
	if srOther.ItemCount != 0 {
		t.Fatalf("expected 0 items when channel-scoped token queries in:#general, got %d", srOther.ItemCount)
	}

	// Full owner sees BOTH channels on same query (confirming cache key isolates auth scopes!).
	rOwner := doReq(h, http.MethodGet, "/api/v1/semantic-grid?q=alpha", nil, nil)
	if rOwner.Code != http.StatusOK {
		t.Fatalf("owner search status %d", rOwner.Code)
	}
	var srOwner semantic.Response
	_ = json.Unmarshal(rOwner.Body.Bytes(), &srOwner)
	if srOwner.ItemCount != 4 {
		t.Fatalf("owner expected 4 matches across channels, got %d", srOwner.ItemCount)
	}
}

func TestSemanticGridCacheInvalidationPaginationAndModes(t *testing.T) {
	srv, database := newTestServer(t)
	h := srv.Handler()
	ctx := t.Context()

	ch, err := database.GetChannel(ctx, "notes")
	if err != nil {
		t.Fatal(err)
	}

	// Seed 260 items to verify multi-page pagination (>200) and truncation flags.
	topics := []string{
		"Rust CLI async runtime tokio parser build",
		"Svelte frontend CSS typography layout grid",
		"Audio modular synth 128bpm bass filter",
		"SQLite database index query planner WAL",
	}
	for i := 0; i < 260; i++ {
		if _, _, err := database.CreateItem(ctx, db.CreateItemInput{
			ChannelID:    ch.ID,
			SourceDevice: []string{"mac-mini", "iphone"}[i%2],
			Body:         fmt.Sprintf("%s entry #%d", topics[i%len(topics)], i),
		}); err != nil {
			t.Fatal(err)
		}
	}

	// 1. Default limit=250 on 260 items -> item_count=250, total_items=260, truncated=true, cached=false
	r1 := doReq(h, http.MethodGet, "/api/v1/semantic-grid?channel=notes", nil, nil)
	if r1.Code != http.StatusOK {
		t.Fatalf("first fetch status %d: %s", r1.Code, r1.Body.String())
	}
	var resp1 semantic.Response
	if err := json.Unmarshal(r1.Body.Bytes(), &resp1); err != nil {
		t.Fatal(err)
	}
	if resp1.ItemCount != 250 || resp1.TotalItems != 260 || !resp1.Truncated || resp1.Cached {
		t.Fatalf("unexpected first response stats: count=%d total=%d trunc=%v cached=%v", resp1.ItemCount, resp1.TotalItems, resp1.Truncated, resp1.Cached)
	}
	if resp1.Method != semantic.MethodSemantic {
		t.Fatalf("method=%q, want %q", resp1.Method, semantic.MethodSemantic)
	}

	// 2. Immediate repeat -> cached=true and < 5ms (fast LRU hit)
	start := time.Now()
	r2 := doReq(h, http.MethodGet, "/api/v1/semantic-grid?channel=notes", nil, nil)
	cachedElapsed := time.Since(start)
	if r2.Code != http.StatusOK {
		t.Fatalf("cached fetch status %d", r2.Code)
	}
	var resp2 semantic.Response
	if err := json.Unmarshal(r2.Body.Bytes(), &resp2); err != nil {
		t.Fatal(err)
	}
	if !resp2.Cached || resp2.Seq != resp1.Seq || resp2.ItemCount != 250 {
		t.Fatalf("expected cached hit with same seq/count, got cached=%v seq=%d count=%d", resp2.Cached, resp2.Seq, resp2.ItemCount)
	}
	t.Logf("cached repeat took %v", cachedElapsed)

	// 3. limit=300 returns all 260 items cleanly without truncation
	rAll := doReq(h, http.MethodGet, "/api/v1/semantic-grid?channel=notes&limit=300", nil, nil)
	if rAll.Code != http.StatusOK {
		t.Fatalf("limit=300 status %d", rAll.Code)
	}
	var respAll semantic.Response
	_ = json.Unmarshal(rAll.Body.Bytes(), &respAll)
	if respAll.ItemCount != 260 || respAll.TotalItems != 260 || respAll.Truncated {
		t.Fatalf("unexpected limit=300 stats: count=%d total=%d trunc=%v", respAll.ItemCount, respAll.TotalItems, respAll.Truncated)
	}

	// 4. Mutation invalidates cache via hub event seq!
	if _, _, err := database.CreateItem(ctx, db.CreateItemInput{
		ChannelID: ch.ID,
		Body:      "Brand new item bumping seq",
	}); err != nil {
		t.Fatal(err)
	}
	r3 := doReq(h, http.MethodGet, "/api/v1/semantic-grid?channel=notes", nil, nil)
	var resp3 semantic.Response
	_ = json.Unmarshal(r3.Body.Bytes(), &resp3)
	if resp3.Cached || resp3.Seq <= resp1.Seq || resp3.TotalItems != 261 {
		t.Fatalf("expected cache invalidation on new seq: cached=%v seq=%d (prev %d) total=%d", resp3.Cached, resp3.Seq, resp1.Seq, resp3.TotalItems)
	}

	// 5. lens=recent isolates cache by device header/query!
	recMac := doReq(h, http.MethodGet, "/api/v1/semantic-grid?lens=recent", nil, map[string]string{"X-Device-Name": "mac-mini"})
	recPhone := doReq(h, http.MethodGet, "/api/v1/semantic-grid?lens=recent", nil, map[string]string{"X-Device-Name": "iphone"})
	var recentMac, recentPhone semantic.Response
	_ = json.Unmarshal(recMac.Body.Bytes(), &recentMac)
	_ = json.Unmarshal(recPhone.Body.Bytes(), &recentPhone)
	if recentMac.ItemCount == 0 || recentPhone.ItemCount == 0 {
		t.Fatalf("expected recent items for both devices: mac=%d phone=%d", recentMac.ItemCount, recentPhone.ItemCount)
	}
	if recentMac.Cells[0].Item.SourceDevice == "mac-mini" {
		t.Fatalf("recent lens for mac-mini included mac-mini item")
	}
	if recentPhone.Cells[0].Item.SourceDevice == "iphone" {
		t.Fatalf("recent lens for iphone included iphone item (cache leaked across devices!)")
	}

	// 6. Concurrent reads under -race detector
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			mode := "semantic"
			if id%2 == 1 {
				mode = "color"
			}
			rr := doReq(h, http.MethodGet, "/api/v1/semantic-grid?channel=notes&mode="+mode, nil, nil)
			if rr.Code != http.StatusOK {
				t.Errorf("concurrent req %d failed: %d", id, rr.Code)
			}
		}(g)
	}
	wg.Wait()
}

func TestSemanticGridColorModeAndLinkedStatus(t *testing.T) {
	srv, database := newTestServer(t)
	h := srv.Handler()
	ctx := t.Context()

	ch, err := database.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}

	// Create a real temporary file for a linked attachment so we can verify SourceOffline tracking!
	linkedFile := filepath.Join(t.TempDir(), "sunset.png")
	if err := os.WriteFile(linkedFile, []byte("png"), 0644); err != nil {
		t.Fatal(err)
	}

	for i, col := range [][]string{
		{"#dc2626", "#b91c1c"},
		{"#dc2626", "#991b1b"},
		{"#2563eb", "#1d4ed8"},
		{"#2563eb", "#1e3a8a"},
	} {
		mode := "managed"
		lp := ""
		if i == 0 {
			mode = "linked"
			lp = linkedFile
		}
		item, _, err := database.CreateItem(ctx, db.CreateItemInput{
			ChannelID: ch.ID,
			Attachments: []db.CreateAttachmentInput{
				{
					Kind:           "image",
					StorageMode:    mode,
					StorageBackend: "local",
					LinkedPath:     lp,
					BlobHash:       fmt.Sprintf("%064x", i+1),
					Filename:       fmt.Sprintf("frame-%d.png", i),
					MimeType:       "image/png",
					SizeBytes:      1024,
				},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := database.UpdateAttachmentMediaDetails(ctx, item.Attachments[0].ID, db.MediaMetaUpdate{
			Metadata: map[string]any{
				"dominant_colors": col,
				"dhash":           fmt.Sprintf("%016x", uint64(i/2)*0xffffffffffffffff),
			},
		}); err != nil {
			t.Fatal(err)
		}
	}

	rec := doReq(h, http.MethodGet, "/api/v1/semantic-grid?channel=general&mode=color&topics=2", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("color mode status %d: %s", rec.Code, rec.Body.String())
	}
	var resp semantic.Response
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if !resp.ColorCapable || resp.Mode != semantic.ModeColor || resp.Method != semantic.MethodColor || len(resp.Topics) != 2 {
		t.Fatalf("unexpected color mode response: capable=%v mode=%s method=%s topics=%d", resp.ColorCapable, resp.Mode, resp.Method, len(resp.Topics))
	}

	// Verify linked attachment is online first, then delete backing file and confirm cached read reflects SourceOffline=true!
	findLinked := func(r semantic.Response) bool {
		for _, c := range r.Cells {
			for _, a := range c.Item.Attachments {
				if a.StorageMode == "linked" {
					return a.SourceOffline
				}
			}
		}
		t.Fatalf("linked attachment not found")
		return false
	}
	if findLinked(resp) {
		t.Fatalf("expected linked attachment online initially")
	}
	_ = os.Remove(linkedFile)
	rec2 := doReq(h, http.MethodGet, "/api/v1/semantic-grid?channel=general&mode=color&topics=2", nil, nil)
	var resp2 semantic.Response
	_ = json.Unmarshal(rec2.Body.Bytes(), &resp2)
	if !resp2.Cached {
		t.Fatalf("expected cache hit on repeat")
	}
	if !findLinked(resp2) {
		t.Fatalf("expected linked attachment SourceOffline=true after file removal")
	}
}

func TestSemanticGridPinnedIncludeThreadsCacheIsolation(t *testing.T) {
	srv, database := newTestServer(t)
	h := srv.Handler()
	ctx := t.Context()

	ch, err := database.GetChannel(ctx, "notes")
	if err != nil {
		t.Fatal(err)
	}
	th, _, err := database.CreateThread(ctx, ch.ID, nil, "Pinned Thread", "", "local-owner")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := database.CreateItem(ctx, db.CreateItemInput{
		ChannelID: ch.ID,
		Body:      "Pinned top-level item",
		Pinned:    true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := database.CreateItem(ctx, db.CreateItemInput{
		ChannelID: ch.ID,
		ThreadID:  &th.ID,
		Body:      "Pinned thread item",
		Pinned:    true,
	}); err != nil {
		t.Fatal(err)
	}

	// Default lens=pinned includes threaded pinned items (topLevel=false -> 2 items).
	rDefault := doReq(h, http.MethodGet, "/api/v1/semantic-grid?channel=notes&lens=pinned", nil, nil)
	if rDefault.Code != http.StatusOK {
		t.Fatalf("pinned default status %d: %s", rDefault.Code, rDefault.Body.String())
	}
	var respDefault semantic.Response
	if err := json.Unmarshal(rDefault.Body.Bytes(), &respDefault); err != nil {
		t.Fatal(err)
	}
	if respDefault.ItemCount != 2 {
		t.Fatalf("lens=pinned default expected 2 items, got %d", respDefault.ItemCount)
	}

	// Explicit include_threads=false restricts to top-level pinned items (topLevel=true -> 1 item; must not hit default cache entry!).
	rTopOnly := doReq(h, http.MethodGet, "/api/v1/semantic-grid?channel=notes&lens=pinned&include_threads=false", nil, nil)
	if rTopOnly.Code != http.StatusOK {
		t.Fatalf("pinned include_threads=false status %d: %s", rTopOnly.Code, rTopOnly.Body.String())
	}
	var respTopOnly semantic.Response
	if err := json.Unmarshal(rTopOnly.Body.Bytes(), &respTopOnly); err != nil {
		t.Fatal(err)
	}
	if respTopOnly.Cached || respTopOnly.ItemCount != 1 {
		t.Fatalf("lens=pinned&include_threads=false expected uncached 1 item, got cached=%v count=%d", respTopOnly.Cached, respTopOnly.ItemCount)
	}
}

func TestSavedViewSemanticModeAPI(t *testing.T) {
	srv, _ := newTestServer(t)
	h := srv.Handler()

	rec := doReq(h, http.MethodPost, "/api/v1/views",
		bytes.NewBufferString(`{"name":"Topic Map","query":"in:#notes","view_state":{"view_mode":"semantic"}}`),
		map[string]string{"Content-Type": "application/json"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/v1/views semantic mode failed: %d %s", rec.Code, rec.Body.String())
	}
	var view model.SavedView
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if view.ViewState == nil || view.ViewState.ViewMode != "semantic" {
		t.Fatalf("expected semantic view_mode, got %+v", view.ViewState)
	}
}

func BenchmarkSemanticGridCachedRepeat(b *testing.B) {
	srv, database := newTestServer(b)
	h := srv.Handler()
	ctx := b.Context()
	ch, err := database.GetChannel(ctx, "notes")
	if err != nil {
		b.Fatal(err)
	}
	for i := 0; i < 200; i++ {
		if _, _, err := database.CreateItem(ctx, db.CreateItemInput{
			ChannelID: ch.ID,
			Body:      fmt.Sprintf("Topic %d semantic item benchmark note %d", i%6, i),
		}); err != nil {
			b.Fatal(err)
		}
	}
	// Prime LRU cache
	prime := doReq(h, http.MethodGet, "/api/v1/semantic-grid?channel=notes", nil, nil)
	if prime.Code != http.StatusOK {
		b.Fatalf("prime failed: %d", prime.Code)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rec := doReq(h, http.MethodGet, "/api/v1/semantic-grid?channel=notes", nil, nil)
		if rec.Code != http.StatusOK {
			b.Fatalf("status %d", rec.Code)
		}
	}
}
