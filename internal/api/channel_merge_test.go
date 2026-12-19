package api

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/user1303836/wzyrm/internal/config"
	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/model"
	"github.com/user1303836/wzyrm/internal/watch"
)

func createChannelForMergeTest(t *testing.T, h http.Handler, name string) model.Channel {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"name": name})
	rec := doReq(h, http.MethodPost, "/api/v1/channels", bytes.NewReader(body), map[string]string{"Content-Type": "application/json"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create channel %q returned %d: %s", name, rec.Code, rec.Body.String())
	}
	var ch model.Channel
	if err := json.Unmarshal(rec.Body.Bytes(), &ch); err != nil {
		t.Fatal(err)
	}
	return ch
}

func postJSONMergeTest(t *testing.T, h http.Handler, path string, payload any, headers map[string]string, wantStatus int, dst any) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	hdrs := map[string]string{"Content-Type": "application/json"}
	for k, v := range headers {
		hdrs[k] = v
	}
	rec := doReq(h, http.MethodPost, path, bytes.NewReader(raw), hdrs)
	if rec.Code != wantStatus {
		t.Fatalf("POST %s returned %d, want %d: %s", path, rec.Code, wantStatus, rec.Body.String())
	}
	if dst != nil {
		if err := json.Unmarshal(rec.Body.Bytes(), dst); err != nil {
			t.Fatalf("decode POST %s: %v (%s)", path, err, rec.Body.String())
		}
	}
	return rec
}

func TestMergeChannelsPreviewDryRunAndExecute(t *testing.T) {
	s, d := newTestServer(t)
	h := s.Handler()
	ctx := t.Context()

	alpha := createChannelForMergeTest(t, h, "Alpha")
	beta := createChannelForMergeTest(t, h, "Beta")
	gamma := createChannelForMergeTest(t, h, "Gamma")
	untouched := createChannelForMergeTest(t, h, "Untouched")

	aItem := uploadFileItem(t, h, alpha.Slug, "alpha.txt", []byte("alpha-data"), "from alpha")
	bItem := uploadFileItem(t, h, beta.Slug, "beta.txt", []byte("beta-data"), "from beta")
	gItem := uploadFileItem(t, h, gamma.Slug, "gamma.txt", []byte("gamma-data"), "from gamma")

	// Validation errors before mutating anything.
	postJSONMergeTest(t, h, "/api/v1/channels/merge", map[string]any{
		"source_channel_ids": []string{alpha.ID},
		"name":               "Combined",
	}, nil, http.StatusBadRequest, nil)
	postJSONMergeTest(t, h, "/api/v1/channels/merge", map[string]any{
		"source_channel_ids": []string{alpha.ID, beta.ID},
		"name":               "   ",
	}, nil, http.StatusBadRequest, nil)
	postJSONMergeTest(t, h, "/api/v1/channels/merge", map[string]any{
		"source_channel_ids": []string{alpha.ID, "_"},
		"name":               "Combined",
	}, nil, http.StatusBadRequest, nil)
	postJSONMergeTest(t, h, "/api/v1/channels/merge", map[string]any{
		"source_channel_ids": []string{alpha.ID, beta.ID},
		"name":               untouched.Name,
	}, nil, http.StatusConflict, nil)
	postJSONMergeTest(t, h, "/api/v1/channels/merge", map[string]any{
		"source_channel_ids": []string{alpha.ID, "missing-channel"},
		"name":               "Combined",
	}, nil, http.StatusNotFound, nil)

	// Token without channels:write is rejected 403.
	readTok := createTokenForTest(t, h, "reader", []string{"channels:read", "items:write:alpha", "items:write:beta"})
	postJSONMergeTest(t, h, "/api/v1/channels/merge/preview", map[string]any{
		"source_channel_ids": []string{alpha.ID, beta.ID},
		"name":               "Combined",
	}, map[string]string{"Authorization": "Bearer " + readTok}, http.StatusForbidden, nil)
	postJSONMergeTest(t, h, "/api/v1/channels/merge", map[string]any{
		"source_channel_ids": []string{alpha.ID, beta.ID},
		"name":               "Combined",
	}, map[string]string{"Authorization": "Bearer " + readTok}, http.StatusForbidden, nil)

	// Preview endpoint and dry_run flag must agree and leave DB untouched.
	var prev1, prev2 model.MergeChannelsPreview
	postJSONMergeTest(t, h, "/api/v1/channels/merge/preview", map[string]any{
		"source_channel_ids": []string{alpha.ID, beta.ID, gamma.ID},
		"name":               "Merge",
	}, nil, http.StatusOK, &prev1)
	postJSONMergeTest(t, h, "/api/v1/channels/merge", map[string]any{
		"source_channel_ids": []string{alpha.ID, beta.ID, gamma.ID},
		"name":               "Merge",
		"dry_run":            true,
	}, nil, http.StatusOK, &prev2)
	if prev1.TargetSlug != "merge" || prev2.TargetSlug != "merge" || prev1.Counts.TotalLiveItems != 3 || prev2.Counts.TotalLiveItems != 3 || len(prev1.Sources) != 3 || !prev1.NameValid {
		t.Fatalf("unexpected preview: prev1=%+v prev2=%+v", prev1, prev2)
	}

	// Execute 3-way merge into target slug "merge" (verifies route non-collision with POST /api/v1/channels/merge).
	var res model.MergeChannelsResult
	postJSONMergeTest(t, h, "/api/v1/channels/merge", map[string]any{
		"source_channel_ids": []string{alpha.ID, beta.ID, gamma.ID},
		"name":               "Merge",
	}, map[string]string{"X-Wzyrm-Client": "merge-ui"}, http.StatusOK, &res)

	if res.TargetChannel.Slug != "merge" || res.TargetChannel.ItemCount != 3 || len(res.RemovedChannelIDs) != 3 {
		t.Fatalf("unexpected merge result: %+v", res)
	}

	// Bootstrap exposes channel_redirects for both IDs and slugs.
	bootRec := doReq(h, http.MethodGet, "/api/v1/bootstrap", nil, nil)
	if bootRec.Code != http.StatusOK {
		t.Fatalf("bootstrap %d: %s", bootRec.Code, bootRec.Body.String())
	}
	var boot model.WorkspaceBootstrap
	if err := json.Unmarshal(bootRec.Body.Bytes(), &boot); err != nil {
		t.Fatal(err)
	}
	if boot.ChannelRedirects == nil || boot.ChannelRedirects.ByID[alpha.ID] != res.TargetChannel.ID || boot.ChannelRedirects.BySlug[beta.Slug] != res.TargetChannel.ID {
		t.Fatalf("missing bootstrap channel_redirects: %+v", boot.ChannelRedirects)
	}

	// Old slugs/IDs redirect cleanly on read endpoints, AND slug "merge" routes cleanly on GET/PATCH/items.
	for _, ref := range []string{alpha.ID, alpha.Slug, beta.Slug, gamma.Slug, "merge", res.TargetChannel.ID} {
		rec := doReq(h, http.MethodGet, "/api/v1/channels/"+ref+"/items", nil, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /channels/%s/items -> %d: %s", ref, rec.Code, rec.Body.String())
		}
		var items []model.Item
		if err := json.Unmarshal(rec.Body.Bytes(), &items); err != nil || len(items) != 3 {
			t.Fatalf("GET /channels/%s/items decoded %d items (err=%v)", ref, len(items), err)
		}
	}
	if rec := doReq(h, http.MethodGet, "/api/v1/channels/merge", nil, nil); rec.Code != http.StatusOK {
		t.Fatalf("GET /channels/merge -> %d: %s", rec.Code, rec.Body.String())
	}
	if rec := doReq(h, http.MethodGet, "/api/v1/channels/"+alpha.Slug+"/threads", nil, nil); rec.Code != http.StatusOK {
		t.Fatalf("GET /channels/%s/threads -> %d", alpha.Slug, rec.Code)
	}
	if rec := doReq(h, http.MethodGet, "/api/v1/files?channel="+beta.Slug, nil, nil); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "beta.txt") {
		t.Fatalf("GET /files?channel=%s -> %d %s", beta.Slug, rec.Code, rec.Body.String())
	}
	if rec := doReq(h, http.MethodGet, "/api/v1/usage?channel="+gamma.Slug, nil, nil); rec.Code != http.StatusOK {
		t.Fatalf("GET /usage?channel=%s -> %d: %s", gamma.Slug, rec.Code, rec.Body.String())
	}
	if rec := doReq(h, http.MethodGet, "/api/v1/search?q=in:"+alpha.Slug, nil, nil); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "from gamma") {
		t.Fatalf("GET /search?q=in:%s -> %d %s", alpha.Slug, rec.Code, rec.Body.String())
	}

	// Admin mutations (DELETE / PATCH) on old source IDs/slugs MUST NOT redirect onto the merged target.
	for _, oldRef := range []string{alpha.ID, alpha.Slug, beta.ID, beta.Slug} {
		if rec := doReq(h, http.MethodDelete, "/api/v1/channels/"+oldRef, nil, nil); rec.Code != http.StatusNotFound {
			t.Fatalf("DELETE /channels/%s returned %d, want 404", oldRef, rec.Code)
		}
		if rec := doReq(h, http.MethodPatch, "/api/v1/channels/"+oldRef, strings.NewReader(`{"name":"Hijacked"}`), nil); rec.Code != http.StatusNotFound {
			t.Fatalf("PATCH /channels/%s returned %d, want 404", oldRef, rec.Code)
		}
	}

	// Inspector attachment metadata points at views/merge/... and old view dirs are removed.
	for _, it := range []model.Item{aItem, bItem, gItem} {
		att := it.Attachments[0]
		rec := doReq(h, http.MethodGet, "/api/v1/attachments/"+att.ID+"/metadata", nil, nil)
		var meta struct {
			Location struct {
				Kind string `json:"kind"`
				Path string `json:"local_path"`
			} `json:"location"`
		}
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &meta) != nil || meta.Location.Kind != "view" || !strings.Contains(meta.Location.Path, filepath.Join("views", "merge")) {
			t.Fatalf("attachment %s metadata = %d %s", att.ID, rec.Code, rec.Body.String())
		}
		if _, err := os.ReadFile(meta.Location.Path); err != nil {
			t.Fatalf("view symlink %s unreadable: %v", meta.Location.Path, err)
		}
	}
	for _, oldSlug := range []string{alpha.Slug, beta.Slug, gamma.Slug} {
		if _, err := os.Lstat(filepath.Join(s.store.ViewsDir, oldSlug)); !os.IsNotExist(err) {
			t.Fatalf("old views/%s still exists: %v", oldSlug, err)
		}
	}

	// Keep-source-name merge: merge "merge" + "untouched" -> "Untouched" reuses untouched.ID.
	var keepRes model.MergeChannelsResult
	postJSONMergeTest(t, h, "/api/v1/channels/merge", map[string]any{
		"source_channel_ids": []string{res.TargetChannel.ID, untouched.ID},
		"name":               untouched.Name,
	}, nil, http.StatusOK, &keepRes)
	if keepRes.TargetChannel.ID != untouched.ID || len(keepRes.RemovedChannelIDs) != 1 || keepRes.RemovedChannelIDs[0] != res.TargetChannel.ID {
		t.Fatalf("keep-source-name merge did not reuse ID: %+v", keepRes)
	}
	if resolvedID, _, err := d.ResolveChannel(ctx, alpha.ID); err != nil || resolvedID != untouched.ID {
		t.Fatalf("chained redirect alpha -> untouched failed: id=%q err=%v", resolvedID, err)
	}
}

func TestMergeChannelsWebSocketMultiClientAndFilteredReplay(t *testing.T) {
	s, _ := newTestServer(t)
	h := s.Handler()
	alpha := createChannelForMergeTest(t, h, "Alpha")
	beta := createChannelForMergeTest(t, h, "Beta")

	ts := httptest.NewServer(h)
	t.Cleanup(ts.Close)

	dial := func(query string) (*websocket.Conn, context.Context) {
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		t.Cleanup(cancel)
		conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http")+"/api/v1/events?"+query, nil)
		if err != nil {
			t.Fatalf("ws dial %q: %v", query, err)
		}
		t.Cleanup(func() { conn.CloseNow() })
		return conn, ctx
	}
	readEv := func(ctx context.Context, conn *websocket.Conn) model.Event {
		t.Helper()
		var ev model.Event
		if err := wsjson.Read(ctx, conn, &ev); err != nil {
			t.Fatalf("ws read: %v", err)
		}
		return ev
	}

	allConn, allCtx := dial("")
	filteredConn, filteredCtx := dial("channels=" + alpha.Slug)

	var mergeRes model.MergeChannelsResult
	postJSONMergeTest(t, h, "/api/v1/channels/merge", map[string]any{
		"source_channel_ids": []string{alpha.ID, beta.ID},
		"name":               "Combined",
	}, map[string]string{"X-Wzyrm-Client": "merge-tab"}, http.StatusOK, &mergeRes)

	// Immediately post into the new target channel to verify live filter expansion drops zero events.
	var postItem model.Item
	postJSONMergeTest(t, h, "/api/v1/channels/"+mergeRes.TargetChannel.ID+"/items", map[string]any{
		"body": "first post after merge",
	}, nil, http.StatusCreated, &postItem)

	// Verify unfiltered client receives channel.merged (with ClientID) + post-merge item, and NEVER channel.deleted.
	var sawMergedAll, sawPostAll bool
	for !sawPostAll {
		ev := readEv(allCtx, allConn)
		if ev.Type == "channel.deleted" {
			t.Fatalf("unexpected channel.deleted event during merge: %+v", ev)
		}
		if ev.Type == "channel.merged" {
			sawMergedAll = true
			if ev.ClientID != "merge-tab" || ev.ChannelID != "" {
				t.Fatalf("unexpected channel.merged header: %+v", ev)
			}
		}
		if ev.Type == "item.created" && ev.ItemID == postItem.ID {
			sawPostAll = true
		}
	}
	if !sawMergedAll {
		t.Fatal("unfiltered WS missed channel.merged")
	}

	// Verify live ?channels=alpha subscriber dynamically expanded to receive postItem in #combined.
	var sawMergedFiltered, sawPostFiltered bool
	for !sawPostFiltered {
		ev := readEv(filteredCtx, filteredConn)
		if ev.Type == "channel.deleted" {
			t.Fatalf("filtered WS got channel.deleted: %+v", ev)
		}
		if ev.Type == "channel.merged" {
			sawMergedFiltered = true
		}
		if ev.Type == "item.created" && ev.ItemID == postItem.ID {
			sawPostFiltered = true
		}
	}
	if !sawMergedFiltered {
		t.Fatal("filtered WS missed channel.merged")
	}

	// Verify REPLAY with since_seq=0 for a client reconnecting with the old channel ID also expands filterIDs
	// and replays postItem in #combined without skipping it!
	replayConn, replayCtx := dial("since_seq=0&channels=" + alpha.ID)
	var sawReplayMerged, sawReplayPost bool
	for !sawReplayPost {
		ev := readEv(replayCtx, replayConn)
		if ev.Type == "channel.merged" {
			sawReplayMerged = true
		}
		if ev.Type == "item.created" && ev.ItemID == postItem.ID {
			sawReplayPost = true
		}
	}
	if !sawReplayMerged {
		t.Fatal("replay WS missed channel.merged")
	}
}

func TestMergeChannelsMidFlightUploadAndScopedTokens(t *testing.T) {
	s, d := newTestServer(t)
	h := s.Handler()
	ctx := t.Context()

	alpha := createChannelForMergeTest(t, h, "Alpha")
	beta := createChannelForMergeTest(t, h, "Beta")
	seedItem := uploadFileItem(t, h, alpha.Slug, "seed.txt", []byte("seed"), "seed")

	// Token 1 has access to BOTH alpha and beta -> survives merge into Combined.
	bothTok := createTokenForTest(t, h, "both", []string{
		"channels:read:alpha", "channels:read:beta",
		"items:read:alpha", "items:read:beta",
		"items:write:alpha", "items:write:beta",
		"search:read",
	})
	// Token 2 has access to ONLY alpha -> stripped on merge, mid-flight uploads rejected, WS revoked!
	alphaOnlyTok := createTokenForTest(t, h, "alpha-only", []string{
		"channels:read",
		"channels:read:alpha",
		"items:read:alpha",
		"items:write:alpha",
		"search:read",
	})

	// Open a live WS stream using alphaOnlyTok BEFORE the merge.
	ts := httptest.NewServer(h)
	t.Cleanup(ts.Close)
	wsCtx, wsCancel := context.WithTimeout(ctx, 10*time.Second)
	defer wsCancel()
	revokedConn, _, err := websocket.Dial(wsCtx, "ws"+strings.TrimPrefix(ts.URL, "http")+"/api/v1/events?token="+alphaOnlyTok, nil)
	if err != nil {
		t.Fatalf("dial alphaOnly WS: %v", err)
	}
	defer revokedConn.CloseNow()
	wsClosed := make(chan error, 1)
	go func() {
		var ev model.Event
		for {
			if err := wsjson.Read(wsCtx, revokedConn, &ev); err != nil {
				wsClosed <- err
				return
			}
		}
	}()

	// Start TWO mid-flight multipart uploads BEFORE the merge:
	// (a) bothTok posting a new file to alpha -> must succeed 201 into #alpha (kept name) after merge.
	// (b) alphaOnlyTok attaching a file to seedItem in alpha -> must fail 403 after merge strips scope!
	startUpload := func(path, tok, filename string) (*io.PipeWriter, *multipart.Writer, io.Writer, <-chan *httptest.ResponseRecorder) {
		reader, writer := io.Pipe()
		form := multipart.NewWriter(writer)
		hdrs := map[string]string{
			"Content-Type":  form.FormDataContentType(),
			"Authorization": "Bearer " + tok,
		}
		done := make(chan *httptest.ResponseRecorder, 1)
		go func() {
			defer reader.Close()
			done <- doReq(h, http.MethodPost, path, reader, hdrs)
		}()
		part, err := form.CreateFormFile("file", filename)
		if err != nil {
			t.Fatal(err)
		}
		return writer, form, part, done
	}

	wBoth, fBoth, pBoth, doneBoth := startUpload("/api/v1/channels/"+alpha.Slug+"/items", bothTok, "both-midflight.txt")
	wOnly, fOnly, pOnly, doneOnly := startUpload("/api/v1/items/"+seedItem.ID+"/attachments", alphaOnlyTok, "denied-midflight.txt")

	// Merge alpha + beta -> Alpha (keeping slug "alpha" — toughest test for stale token scopes!).
	var mergeRes model.MergeChannelsResult
	postJSONMergeTest(t, h, "/api/v1/channels/merge", map[string]any{
		"source_channel_ids": []string{alpha.ID, beta.ID},
		"name":               "Alpha",
	}, nil, http.StatusOK, &mergeRes)

	// Finish both in-flight uploads after merge has committed.
	for _, u := range []struct {
		w *io.PipeWriter
		f *multipart.Writer
		p io.Writer
		s string
	}{
		{wBoth, fBoth, pBoth, "both-payload"},
		{wOnly, fOnly, pOnly, "denied-payload"},
	} {
		if _, err := io.WriteString(u.p, u.s); err != nil {
			t.Fatal(err)
		}
		if err := u.f.Close(); err != nil {
			t.Fatal(err)
		}
		_ = u.w.Close()
	}

	recBoth := <-doneBoth
	if recBoth.Code != http.StatusCreated {
		t.Fatalf("bothTok mid-flight upload returned %d, want 201: %s", recBoth.Code, recBoth.Body.String())
	}
	var created model.Item
	if err := json.Unmarshal(recBoth.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.ChannelID != mergeRes.TargetChannel.ID || created.ChannelSlug != "alpha" {
		t.Fatalf("mid-flight item landed in wrong channel: %+v", created)
	}
	att := created.Attachments[0]
	link := s.store.ViewSymlinkPath("alpha", att.BlobHash, "", att.Filename, created.CreatedAt)
	if got, err := os.ReadFile(link); err != nil || string(got) != "both-payload" {
		t.Fatalf("mid-flight view symlink missing: %q, %v", got, err)
	}

	recOnly := <-doneOnly
	if recOnly.Code != http.StatusForbidden {
		t.Fatalf("downgraded alphaOnlyTok mid-flight attachment upload returned %d, want 403: %s", recOnly.Code, recOnly.Body.String())
	}

	// Open WS stream for downgraded token MUST have been disconnected.
	select {
	case err := <-wsClosed:
		if err == nil {
			t.Fatal("expected downgraded token WS to close with error")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("downgraded token WS stream was NOT revoked after merge")
	}

	// Semantic search with a downgraded token holding only another channel cannot bypass readableChannels via old slug.
	other := createChannelForMergeTest(t, h, "Other")
	_, _, _ = d.CreateItem(ctx, db.CreateItemInput{ChannelID: mergeRes.TargetChannel.ID, Body: "secret beta phrase"})
	otherTok := createTokenForTest(t, h, "other-only", []string{"channels:read:" + other.Slug, "items:read:" + other.Slug, "search:read"})
	semRec := doReq(h, http.MethodGet, "/api/v1/semantic-grid?q=in:"+beta.Slug, nil, map[string]string{"Authorization": "Bearer " + otherTok})
	if semRec.Code != http.StatusOK || strings.Contains(semRec.Body.String(), "secret beta phrase") {
		t.Fatalf("semantic search leaked merged channel item via old slug: %d %s", semRec.Code, semRec.Body.String())
	}
}

func TestMergeChannelsConcurrentWritesUploadsAndOverlappingMerges(t *testing.T) {
	s, d := newTestServer(t)
	h := s.Handler()
	ctx := t.Context()

	alpha := createChannelForMergeTest(t, h, "Alpha")
	beta := createChannelForMergeTest(t, h, "Beta")
	seedA := uploadFileItem(t, h, alpha.Slug, "seed-a.txt", []byte("seed-a"), "seed a")
	seedB := uploadFileItem(t, h, beta.Slug, "seed-b.txt", []byte("seed-b"), "seed b")
	thA, _, err := d.CreateThread(ctx, alpha.ID, nil, "Alpha Thread", "", "me")
	if err != nil {
		t.Fatal(err)
	}

	// Launch concurrent writers targeting BOTH old IDs and old slugs across text posts,
	// multipart uploads, chunked uploads, thread replies, and copies while merge executes.
	start := make(chan struct{})
	var wg sync.WaitGroup
	var errCount atomic.Int32
	var createdIDs sync.Map

	recordErr := func(msg string, args ...any) {
		errCount.Add(1)
		t.Errorf(msg, args...)
	}

	// 1. Text posts to old IDs and slugs.
	for i := range 12 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			target := alpha.ID
			if i%2 == 1 {
				target = beta.Slug
			}
			body, _ := json.Marshal(map[string]any{"body": fmt.Sprintf("concurrent text %d", i)})
			rec := doReq(h, http.MethodPost, "/api/v1/channels/"+target+"/items", bytes.NewReader(body), map[string]string{"Content-Type": "application/json"})
			if rec.Code != http.StatusCreated {
				recordErr("text post %d to %s -> %d: %s", i, target, rec.Code, rec.Body.String())
				return
			}
			var it model.Item
			if json.Unmarshal(rec.Body.Bytes(), &it) == nil {
				createdIDs.Store(it.ID, true)
			}
		}(i)
	}

	// 2. Multipart uploads to old slugs.
	for i := range 8 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			target := alpha.Slug
			if i%2 == 1 {
				target = beta.ID
			}
			var buf bytes.Buffer
			mw := multipart.NewWriter(&buf)
			_ = mw.WriteField("body", fmt.Sprintf("upload %d", i))
			fw, _ := mw.CreateFormFile("file", fmt.Sprintf("race-%d.txt", i))
			_, _ = fmt.Fprintf(fw, "payload-%d", i)
			_ = mw.Close()
			rec := doReq(h, http.MethodPost, "/api/v1/channels/"+target+"/items", &buf, map[string]string{"Content-Type": mw.FormDataContentType()})
			if rec.Code != http.StatusCreated {
				recordErr("multipart %d to %s -> %d: %s", i, target, rec.Code, rec.Body.String())
				return
			}
			var it model.Item
			if json.Unmarshal(rec.Body.Bytes(), &it) == nil {
				createdIDs.Store(it.ID, true)
			}
		}(i)
	}

	// 3. Chunked upload -> complete -> attach into old channel ID.
	for i := range 4 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			payload := []byte(fmt.Sprintf("chunked-bytes-%d", i))
			initBody, _ := json.Marshal(map[string]any{"filename": fmt.Sprintf("chunk-%d.bin", i), "total_size": len(payload)})
			initRec := doReq(h, http.MethodPost, "/api/v1/uploads", bytes.NewReader(initBody), map[string]string{"Content-Type": "application/json"})
			if initRec.Code != http.StatusCreated {
				recordErr("chunk init %d -> %d", i, initRec.Code)
				return
			}
			var sess model.UploadSession
			_ = json.Unmarshal(initRec.Body.Bytes(), &sess)
			chunkRec := doReq(h, http.MethodPatch, "/api/v1/uploads/"+sess.ID, bytes.NewReader(payload), map[string]string{"X-Upload-Offset": "0"})
			if chunkRec.Code != http.StatusOK {
				recordErr("chunk upload %d -> %d", i, chunkRec.Code)
				return
			}
			compRec := doReq(h, http.MethodPost, "/api/v1/uploads/"+sess.ID+"/complete", nil, nil)
			if compRec.Code != http.StatusOK {
				recordErr("chunk complete %d -> %d", i, compRec.Code)
				return
			}
			attachBody, _ := json.Marshal(map[string]any{"body": fmt.Sprintf("chunked %d", i), "upload_ids": []string{sess.ID}})
			rec := doReq(h, http.MethodPost, "/api/v1/channels/"+alpha.ID+"/items", bytes.NewReader(attachBody), map[string]string{"Content-Type": "application/json"})
			if rec.Code != http.StatusCreated {
				recordErr("chunk attach %d -> %d: %s", i, rec.Code, rec.Body.String())
				return
			}
			var it model.Item
			if json.Unmarshal(rec.Body.Bytes(), &it) == nil {
				createdIDs.Store(it.ID, true)
			}
		}(i)
	}

	// 4. Thread replies into thA + copies of seedA into beta.
	for i := range 4 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			replyBody, _ := json.Marshal(map[string]any{"body": fmt.Sprintf("reply %d", i), "thread_id": thA.ID})
			rec := doReq(h, http.MethodPost, "/api/v1/channels/"+alpha.ID+"/items", bytes.NewReader(replyBody), map[string]string{"Content-Type": "application/json"})
			if rec.Code != http.StatusCreated {
				recordErr("thread reply %d -> %d: %s", i, rec.Code, rec.Body.String())
				return
			}
			var it model.Item
			if json.Unmarshal(rec.Body.Bytes(), &it) == nil {
				createdIDs.Store(it.ID, true)
			}
		}(i)
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			copyBody, _ := json.Marshal(map[string]any{"entries": []map[string]any{{"item_id": seedB.ID}}})
			rec := doReq(h, http.MethodPost, "/api/v1/channels/"+beta.ID+"/items/copy", bytes.NewReader(copyBody), map[string]string{"Content-Type": "application/json"})
			if rec.Code != http.StatusCreated {
				recordErr("copy %d -> %d: %s", i, rec.Code, rec.Body.String())
				return
			}
			var copied []model.Item
			if json.Unmarshal(rec.Body.Bytes(), &copied) == nil {
				for _, it := range copied {
					createdIDs.Store(it.ID, true)
				}
			}
		}(i)
	}

	// 5. Execute the merge concurrently with all writers above.
	var mergeRes model.MergeChannelsResult
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		time.Sleep(2 * time.Millisecond)
		postJSONMergeTest(t, h, "/api/v1/channels/merge", map[string]any{
			"source_channel_ids": []string{alpha.ID, beta.ID},
			"name":               "Unified",
		}, nil, http.StatusOK, &mergeRes)
	}()

	close(start)
	wg.Wait()

	if errCount.Load() != 0 {
		t.Fatalf("concurrent writes had %d failures", errCount.Load())
	}

	// Verify 100% of seed + concurrent items live in Unified with readable view symlinks.
	allIDs := []string{seedA.ID, seedB.ID}
	createdIDs.Range(func(k, _ any) bool {
		allIDs = append(allIDs, k.(string))
		return true
	})
	if len(allIDs) != 2+12+8+4+4+4 {
		t.Fatalf("expected %d total items, got %d", 2+12+8+4+4+4, len(allIDs))
	}
	for _, id := range allIDs {
		it, err := d.GetItem(ctx, id)
		if err != nil {
			t.Fatalf("GetItem(%s): %v", id, err)
		}
		if it.ChannelID != mergeRes.TargetChannel.ID || it.ChannelSlug != "unified" {
			t.Fatalf("item %s stuck in channel %s (%s), want %s", id, it.ChannelID, it.ChannelSlug, mergeRes.TargetChannel.ID)
		}
		for _, att := range it.Attachments {
			link := s.store.ViewSymlinkPath("unified", att.BlobHash, att.LinkedPath, att.Filename, it.CreatedAt)
			if _, err := os.ReadFile(link); err != nil {
				t.Fatalf("missing/unreadable view symlink %s for item %s: %v", link, id, err)
			}
		}
	}
	for _, oldSlug := range []string{alpha.Slug, beta.Slug} {
		if _, err := os.Lstat(filepath.Join(s.store.ViewsDir, oldSlug)); !os.IsNotExist(err) {
			t.Fatalf("stale views/%s directory survived concurrent merge: %v", oldSlug, err)
		}
	}

	// Overlapping concurrent merges (X+Y -> Z1 vs Y+W -> Z2): exactly ONE succeeds.
	x := createChannelForMergeTest(t, h, "OverlapX")
	y := createChannelForMergeTest(t, h, "OverlapY")
	w := createChannelForMergeTest(t, h, "OverlapW")
	overlapStart := make(chan struct{})
	codes := make(chan int, 2)
	for _, req := range []map[string]any{
		{"source_channel_ids": []string{x.ID, y.ID}, "name": "OverlapOne"},
		{"source_channel_ids": []string{y.ID, w.ID}, "name": "OverlapTwo"},
	} {
		req := req
		go func() {
			<-overlapStart
			raw, _ := json.Marshal(req)
			rec := doReq(h, http.MethodPost, "/api/v1/channels/merge", bytes.NewReader(raw), map[string]string{"Content-Type": "application/json"})
			codes <- rec.Code
		}()
	}
	close(overlapStart)
	c1, c2 := <-codes, <-codes
	if !((c1 == http.StatusOK && (c2 == http.StatusNotFound || c2 == http.StatusConflict)) ||
		(c2 == http.StatusOK && (c1 == http.StatusNotFound || c1 == http.StatusConflict))) {
		t.Fatalf("overlapping merges returned (%d, %d), want one 200 and one 404/409", c1, c2)
	}
}

func TestMergeChannelsViewsRollbackOnOccupiedDirAndCancel(t *testing.T) {
	s, d := newTestServer(t)
	h := s.Handler()
	ctx := t.Context()

	alpha := createChannelForMergeTest(t, h, "Alpha")
	beta := createChannelForMergeTest(t, h, "Beta")
	aItem := uploadFileItem(t, h, alpha.Slug, "a.txt", []byte("alpha-keep"), "a")
	bItem := uploadFileItem(t, h, beta.Slug, "b.txt", []byte("beta-keep"), "b")
	aPath := s.store.ViewSymlinkPath(alpha.Slug, aItem.Attachments[0].BlobHash, "", "a.txt", aItem.CreatedAt)
	bPath := s.store.ViewSymlinkPath(beta.Slug, bItem.Attachments[0].BlobHash, "", "b.txt", bItem.CreatedAt)

	seqBefore, err := d.LatestSeq(ctx)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Occupied target dir in views/ with real user file -> preview flags name_valid=false AND commit returns 409, nothing touched.
	occupiedDir := filepath.Join(s.store.ViewsDir, "occupied")
	if err := os.MkdirAll(occupiedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	userFile := filepath.Join(occupiedDir, "user.txt")
	if err := os.WriteFile(userFile, []byte("precious"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		path   string
		dryRun bool
	}{
		{"/api/v1/channels/merge/preview", false},
		{"/api/v1/channels/merge", true},
	} {
		var prev model.MergeChannelsPreview
		postJSONMergeTest(t, h, tc.path, map[string]any{
			"source_channel_ids": []string{alpha.ID, beta.ID},
			"name":               "Occupied",
			"dry_run":            tc.dryRun,
		}, nil, http.StatusOK, &prev)
		if prev.NameValid || !strings.Contains(prev.NameError, "views") {
			t.Fatalf("%s (dry_run=%v) missed occupied views dir: %+v", tc.path, tc.dryRun, prev)
		}
	}
	postJSONMergeTest(t, h, "/api/v1/channels/merge", map[string]any{
		"source_channel_ids": []string{alpha.ID, beta.ID},
		"name":               "Occupied",
	}, nil, http.StatusConflict, nil)
	if got, err := os.ReadFile(userFile); err != nil || string(got) != "precious" {
		t.Fatalf("user file damaged: %q, %v", got, err)
	}
	if got, err := os.ReadFile(aPath); err != nil || string(got) != "alpha-keep" {
		t.Fatalf("alpha view damaged: %q, %v", got, err)
	}
	if got, err := os.ReadFile(bPath); err != nil || string(got) != "beta-keep" {
		t.Fatalf("beta view damaged: %q, %v", got, err)
	}

	// 2. Context cancellation inside MergeViews forces SQLite commit failure -> full rollback of DB + views/.
	interrupted, cancel := context.WithCancel(ctx)
	defer cancel()
	_, _, _, err = s.executeMergeChannels(interrupted, db.MergeChannelsInput{
		SourceChannelIDs: []string{alpha.ID, beta.ID},
		Name:             "Interrupted",
		MergeViews: func(sourceSlugs []string, targetSlug string, files db.MergeViewFiles) (func() error, func() error, error) {
			undo, cleanup, merr := s.mergeChannelViews(sourceSlugs, targetSlug, files)
			cancel()
			return undo, cleanup, merr
		},
	}, "me")
	if err == nil {
		t.Fatal("cancelled merge unexpectedly committed")
	}
	if _, err := os.Lstat(filepath.Join(s.store.ViewsDir, "interrupted")); !os.IsNotExist(err) {
		t.Fatalf("uncommitted views/interrupted survived rollback: %v", err)
	}
	if got, err := os.ReadFile(aPath); err != nil || string(got) != "alpha-keep" {
		t.Fatalf("alpha view lost after rollback: %q, %v", got, err)
	}
	if got, err := os.ReadFile(bPath); err != nil || string(got) != "beta-keep" {
		t.Fatalf("beta view lost after rollback: %q, %v", got, err)
	}
	if seqAfter, err := d.LatestSeq(ctx); err != nil || seqAfter != seqBefore {
		t.Fatalf("rolled-back merge advanced event log: before=%d after=%d err=%v", seqBefore, seqAfter, err)
	}
}

func TestMergeChannelsShelfExportTrashUndoAndWatcher(t *testing.T) {
	s, d := newTestServer(t)
	h := s.Handler()
	ctx := t.Context()

	alpha := createChannelForMergeTest(t, h, "Alpha")
	beta := createChannelForMergeTest(t, h, "Beta")
	shelfCh := createChannelForMergeTest(t, h, "ShelfHome")

	aItem := uploadFileItem(t, h, alpha.Slug, "ref-a.txt", []byte("ref-alpha"), "alpha ref")
	bItem := uploadFileItem(t, h, beta.Slug, "ref-b.txt", []byte("ref-beta"), "beta ref")
	trashed := uploadFileItem(t, h, beta.Slug, "deleted.txt", []byte("restore-me"), "soft deleted")

	// Create a Shelf collection referencing both items across alpha & beta.
	var collection model.Item
	postJSONMergeTest(t, h, "/api/v1/items", map[string]any{
		"channel_slug": shelfCh.Slug,
		"ref_item_ids": []string{aItem.ID, bItem.ID},
		"metadata": map[string]any{
			"kind": "shelf_collection",
			"shelf_entries": []map[string]string{
				{"item_id": aItem.ID, "attachment_id": aItem.Attachments[0].ID},
				{"item_id": bItem.ID, "attachment_id": bItem.Attachments[0].ID},
			},
		},
	}, nil, http.StatusCreated, &collection)

	// Soft-delete trashed item before merge.
	if rec := doReq(h, http.MethodDelete, "/api/v1/items/"+trashed.ID, nil, nil); rec.Code != http.StatusOK {
		t.Fatalf("soft-delete returned %d: %s", rec.Code, rec.Body.String())
	}

	// Merge alpha + beta -> Combined.
	var mergeRes model.MergeChannelsResult
	postJSONMergeTest(t, h, "/api/v1/channels/merge", map[string]any{
		"source_channel_ids": []string{alpha.ID, beta.ID},
		"name":               "Combined",
	}, nil, http.StatusOK, &mergeRes)

	// 1. Shelf collection resolves both items in Combined, and ZIP bundle export works cleanly.
	colRec := doReq(h, http.MethodGet, "/api/v1/items/"+collection.ID, nil, nil)
	if colRec.Code != http.StatusOK {
		t.Fatalf("GET shelf collection -> %d", colRec.Code)
	}
	var refreshed model.Item
	if err := json.Unmarshal(colRec.Body.Bytes(), &refreshed); err != nil {
		t.Fatal(err)
	}
	if len(refreshed.Refs) != 2 || refreshed.Refs[0].Target == nil || refreshed.Refs[1].Target == nil ||
		refreshed.Refs[0].Target.ChannelID != mergeRes.TargetChannel.ID || refreshed.Refs[1].Target.ChannelID != mergeRes.TargetChannel.ID {
		t.Fatalf("shelf refs broken after merge: %+v", refreshed.Refs)
	}
	bundleRec := postJSONMergeTest(t, h, "/api/v1/export/bundle", map[string]any{
		"title": "Merged Shelf",
		"targets": []map[string]string{
			{"item_id": aItem.ID, "attachment_id": aItem.Attachments[0].ID},
			{"item_id": bItem.ID, "attachment_id": bItem.Attachments[0].ID},
		},
	}, nil, http.StatusOK, nil)
	zr, err := zip.NewReader(bytes.NewReader(bundleRec.Body.Bytes()), int64(bundleRec.Body.Len()))
	if err != nil {
		t.Fatalf("export bundle zip invalid: %v", err)
	}
	var foundA, foundB bool
	for _, zf := range zr.File {
		if strings.HasSuffix(zf.Name, "ref-a.txt") {
			foundA = true
		}
		if strings.HasSuffix(zf.Name, "ref-b.txt") {
			foundB = true
		}
	}
	if !foundA || !foundB {
		t.Fatalf("export bundle missing merged files: foundA=%v foundB=%v (entries=%d)", foundA, foundB, len(zr.File))
	}

	// 2. Restore soft-deleted item via Trash Undo -> lands in #combined with view symlink recreated.
	restoreRec := doReq(h, http.MethodPost, "/api/v1/items/"+trashed.ID+"/restore", nil, nil)
	if restoreRec.Code != http.StatusOK {
		t.Fatalf("restore returned %d: %s", restoreRec.Code, restoreRec.Body.String())
	}
	var restored model.Item
	if err := json.Unmarshal(restoreRec.Body.Bytes(), &restored); err != nil {
		t.Fatal(err)
	}
	if restored.ChannelID != mergeRes.TargetChannel.ID || restored.ChannelSlug != "combined" {
		t.Fatalf("restored item landed in %s (%s), want combined", restored.ChannelID, restored.ChannelSlug)
	}
	restoredLink := s.store.ViewSymlinkPath("combined", restored.Attachments[0].BlobHash, "", "deleted.txt", restored.CreatedAt)
	if got, err := os.ReadFile(restoredLink); err != nil || string(got) != "restore-me" {
		t.Fatalf("restored attachment view missing in combined: %q, %v", got, err)
	}

	// 3. Folder watcher targeting the old merged slug "alpha" lands in #combined (NOT Scratchpad "_").
	watchDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(watchDir, "watched.txt"), []byte("watch-payload"), 0o644); err != nil {
		t.Fatal(err)
	}
	w := watch.NewWatcher([]config.WatchConfig{{
		Path:            watchDir,
		Channel:         alpha.Slug,
		Mode:            "cow",
		IntervalSeconds: 1,
	}}, d, s.store, s.bus, s.media)
	// Trigger immediate scan (file mtime may be fresh; backdate slightly past 500ms minFileAge).
	past := time.Now().Add(-5 * time.Second)
	_ = os.Chtimes(filepath.Join(watchDir, "watched.txt"), past, past)
	w.ScanOnce(ctx)

	items, err := d.ListItems(ctx, db.ListItemsFilter{ChannelID: mergeRes.TargetChannel.ID})
	if err != nil {
		t.Fatal(err)
	}
	foundWatched := false
	for _, it := range items {
		for _, att := range it.Attachments {
			if att.Filename == "watched.txt" {
				foundWatched = true
			}
		}
	}
	if !foundWatched {
		t.Fatalf("watcher file targeting merged slug %q did not land in #combined", alpha.Slug)
	}
}

func TestMergeChannelsScopedReaderCannotEscalateAndCaptureIDUnrelatedConflicts(t *testing.T) {
	s, d := newTestServer(t)
	h := s.Handler()
	ctx := t.Context()

	tokA := createChannelForMergeTest(t, h, "TokA")
	tokB := createChannelForMergeTest(t, h, "TokB")
	ext := createChannelForMergeTest(t, h, "External")

	// Seed files, links, audio, and usage across tokA, tokB, and External.
	itemA := uploadFileItem(t, h, tokA.Slug, "a.wav", []byte("RIFF-a"), "https://example.test/tok-a")
	itemB := uploadFileItem(t, h, tokB.Slug, "b.wav", []byte("RIFF-b"), "https://example.test/tok-b")
	_ = uploadFileItem(t, h, ext.Slug, "ext.wav", []byte("RIFF-ext"), "https://example.test/ext")
	_ = d.RecordUsage(ctx, itemB.ID, model.AssetUsage{AttachmentID: itemB.Attachments[0].ID, Action: "copy", SourceDevice: "mac"})

	// Capture-ID post in tokA before merge.
	var capItem model.Item
	postJSONMergeTest(t, h, "/api/v1/channels/"+tokA.ID+"/items", map[string]any{
		"capture_id": "cap-unique-1",
		"body":       "capture payload",
	}, nil, http.StatusCreated, &capItem)

	// Classic clipper-style scoped reader token: bare channels:read + narrow items:read:toka + items:write:toka.
	scopedTok := createTokenForTest(t, h, "scoped-reader", []string{
		"channels:read",
		"items:read:" + tokA.Slug,
		"items:write:" + tokA.Slug,
		"search:read",
	})
	hdr := map[string]string{"Authorization": "Bearer " + scopedTok}

	// Sanity check: BEFORE merge, scopedTok can read tokA via /files and /usage, but NOT tokB.
	if rec := doReq(h, http.MethodGet, "/api/v1/files", nil, hdr); rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "b.wav") {
		t.Fatalf("pre-merge /files unexpected: %d %s", rec.Code, rec.Body.String())
	}

	// Merge tokA + tokB -> TokMerged.
	var mergeRes model.MergeChannelsResult
	postJSONMergeTest(t, h, "/api/v1/channels/merge", map[string]any{
		"source_channel_ids": []string{tokA.ID, tokB.ID},
		"name":               "TokMerged",
	}, nil, http.StatusOK, &mergeRes)

	// Downgraded token MUST get 403 across every endpoint (never escalated to global channels:read wildcard!).
	for _, endpoint := range []string{
		"/api/v1/semantic-grid?q=tok",
		"/api/v1/semantic-grid?channel=" + mergeRes.TargetChannel.Slug,
		"/api/v1/files",
		"/api/v1/audio",
		"/api/v1/links/lookup?url=https://example.test/tok-b",
		"/api/v1/usage",
		"/api/v1/channels/" + mergeRes.TargetChannel.Slug + "/items",
		"/api/v1/channels/" + ext.Slug + "/items",
	} {
		rec := doReq(h, http.MethodGet, endpoint, nil, hdr)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("downgraded scoped reader GET %s returned %d, want 403: %s", endpoint, rec.Code, rec.Body.String())
		}
	}

	// Capture-ID idempotency across HTTP:
	// - retry to old tokA ID -> 200 OK (same item)
	// - retry to new TokMerged ID -> 200 OK (same item)
	// - reuse same capture_id + body in UNRELATED External channel -> 409 Conflict!
	var retryOld, retryNew model.Item
	postJSONMergeTest(t, h, "/api/v1/channels/"+tokA.ID+"/items", map[string]any{
		"capture_id": "cap-unique-1",
		"body":       "capture payload",
	}, nil, http.StatusOK, &retryOld)
	postJSONMergeTest(t, h, "/api/v1/channels/"+mergeRes.TargetChannel.ID+"/items", map[string]any{
		"capture_id": "cap-unique-1",
		"body":       "capture payload",
	}, nil, http.StatusOK, &retryNew)
	if retryOld.ID != capItem.ID || retryNew.ID != capItem.ID || itemA.ID == "" {
		t.Fatalf("capture retry returned wrong item: old=%s new=%s want=%s", retryOld.ID, retryNew.ID, capItem.ID)
	}
	postJSONMergeTest(t, h, "/api/v1/channels/"+ext.ID+"/items", map[string]any{
		"capture_id": "cap-unique-1",
		"body":       "capture payload",
	}, nil, http.StatusConflict, nil)
}

func TestMergeChannelsRedTeamRegressions(t *testing.T) {
	t.Run("EXP-02b semantic grid never follows redirects on token scope slugs", func(t *testing.T) {
		s, d := newTestServer(t)
		h := s.Handler()
		ctx := t.Context()

		secA := createChannelForMergeTest(t, h, "sec-a")
		secB := createChannelForMergeTest(t, h, "sec-b")
		_, _, _ = d.CreateItem(ctx, db.CreateItemInput{ChannelID: secA.ID, Body: "PUBLIC_ALPHA_DATA"})
		_, _, _ = d.CreateItem(ctx, db.CreateItemInput{ChannelID: secB.ID, Body: "TOP_SECRET_BETA_DATA_999"})

		postJSONMergeTest(t, h, "/api/v1/channels/merge", map[string]any{
			"source_channel_ids": []string{secA.ID, secB.ID},
			"name":               "sec-merged",
		}, nil, http.StatusOK, nil)

		// Even if a token holding old scope slugs exists after merge (automation/restored token),
		// GET /api/v1/semantic-grid (both browse AND ?q=... search!) must NEVER follow
		// channel_redirects on authorization scope slugs (EXP-02b + EXP-16a).
		staleTok := createTokenForTest(t, h, "stale-sec-a", []string{"items:read:sec-a", "channels:read:sec-a", "search:read"})
		for _, endpoint := range []string{
			"/api/v1/semantic-grid",
			"/api/v1/semantic-grid?q=TOP_SECRET_BETA_DATA_999",
			"/api/v1/semantic-grid?q=in:sec-a+TOP_SECRET_BETA_DATA_999",
		} {
			rec := doReq(h, http.MethodGet, endpoint, nil, map[string]string{"Authorization": "Bearer " + staleTok})
			if rec.Code != http.StatusOK {
				t.Fatalf("GET %s returned %d: %s", endpoint, rec.Code, rec.Body.String())
			}
			if strings.Contains(rec.Body.String(), "TOP_SECRET_BETA_DATA_999") || strings.Contains(rec.Body.String(), "PUBLIC_ALPHA_DATA") {
				t.Fatalf("GET %s leaked merged channel items via stale scope slug: %s", endpoint, rec.Body.String())
			}
		}
	})

	t.Run("EXP-03 authorized dual-source scoped token never falsely 403s during concurrent merge", func(t *testing.T) {
		s, _ := newTestServer(t)
		h := s.Handler()

		for round := range 6 {
			chA := createChannelForMergeTest(t, h, fmt.Sprintf("race-a-%d", round))
			chB := createChannelForMergeTest(t, h, fmt.Sprintf("race-b-%d", round))
			tok := createTokenForTest(t, h, fmt.Sprintf("dual-%d", round), []string{
				"channels:read",
				"items:write:" + chA.Slug,
				"items:write:" + chB.Slug,
			})
			hdrs := map[string]string{
				"Content-Type":  "application/json",
				"Authorization": "Bearer " + tok,
			}

			start := make(chan struct{})
			var wg sync.WaitGroup
			var forbiddenCount atomic.Int32
			for i := range 20 {
				wg.Add(1)
				go func(i int) {
					defer wg.Done()
					<-start
					target := chA.Slug
					if i%2 == 1 {
						target = chB.Slug
					}
					body := fmt.Sprintf(`{"body":"round-%d-msg-%d"}`, round, i)
					rec := doReq(h, http.MethodPost, "/api/v1/channels/"+target+"/items", strings.NewReader(body), hdrs)
					if rec.Code != http.StatusCreated {
						forbiddenCount.Add(1)
						t.Errorf("round %d write %d to %s returned %d: %s", round, i, target, rec.Code, rec.Body.String())
					}
				}(i)
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				postJSONMergeTest(t, h, "/api/v1/channels/merge", map[string]any{
					"source_channel_ids": []string{chA.ID, chB.ID},
					"name":               fmt.Sprintf("race-c-%d", round),
				}, nil, http.StatusOK, nil)
			}()

			close(start)
			wg.Wait()
			if forbiddenCount.Load() != 0 {
				t.Fatalf("round %d had %d false rejections on authorized dual-source token", round, forbiddenCount.Load())
			}
		}
	})

	t.Run("EXP-11b WS reconnect replay across chained merges delivers pre-merge and intermediate events", func(t *testing.T) {
		s, d := newTestServer(t)
		h := s.Handler()
		ctx := t.Context()

		chA := createChannelForMergeTest(t, h, "ws-a")
		chB := createChannelForMergeTest(t, h, "ws-b")
		chD := createChannelForMergeTest(t, h, "ws-d")

		seqBefore, err := d.LatestSeq(ctx)
		if err != nil {
			t.Fatal(err)
		}

		var itPreA, itC, itE model.Item
		postJSONMergeTest(t, h, "/api/v1/channels/"+chA.ID+"/items", map[string]any{"body": "pre-merge A"}, nil, http.StatusCreated, &itPreA)

		var merge1 model.MergeChannelsResult
		postJSONMergeTest(t, h, "/api/v1/channels/merge", map[string]any{
			"source_channel_ids": []string{chA.ID, chB.ID},
			"name":               "ws-c",
		}, nil, http.StatusOK, &merge1)

		postJSONMergeTest(t, h, "/api/v1/channels/"+merge1.TargetChannel.ID+"/items", map[string]any{"body": "intermediate C"}, nil, http.StatusCreated, &itC)

		var merge2 model.MergeChannelsResult
		postJSONMergeTest(t, h, "/api/v1/channels/merge", map[string]any{
			"source_channel_ids": []string{merge1.TargetChannel.ID, chD.ID},
			"name":               "ws-e",
		}, nil, http.StatusOK, &merge2)

		postJSONMergeTest(t, h, "/api/v1/channels/"+merge2.TargetChannel.ID+"/items", map[string]any{"body": "final E"}, nil, http.StatusCreated, &itE)

		ts := httptest.NewServer(h)
		t.Cleanup(ts.Close)
		wsCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		conn, _, err := websocket.Dial(wsCtx, fmt.Sprintf("ws%s/api/v1/events?channels=%s&since_seq=%d", strings.TrimPrefix(ts.URL, "http"), chA.ID, seqBefore), nil)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.CloseNow()

		var sawPreA, sawC, sawE bool
		var mergeCount int
		var lastSeq int64
		for !sawE {
			var ev model.Event
			if err := wsjson.Read(wsCtx, conn, &ev); err != nil {
				t.Fatalf("ws replay read: %v", err)
			}
			if ev.Seq <= lastSeq {
				t.Fatalf("out-of-order replay seq: %d <= %d (%+v)", ev.Seq, lastSeq, ev)
			}
			lastSeq = ev.Seq
			switch {
			case ev.Type == "channel.merged":
				mergeCount++
			case ev.Type == "item.created" && ev.ItemID == itPreA.ID:
				sawPreA = true
			case ev.Type == "item.created" && ev.ItemID == itC.ID:
				sawC = true
			case ev.Type == "item.created" && ev.ItemID == itE.ID:
				sawE = true
			}
		}
		if !sawPreA || !sawC || !sawE || mergeCount != 2 {
			t.Fatalf("incomplete chained-merge replay: preA=%v C=%v E=%v merges=%d", sawPreA, sawC, sawE, mergeCount)
		}
	})

	t.Run("offline pin hydration runs asynchronously without blocking HTTP merge", func(t *testing.T) {
		s, d := newTestServer(t)
		h := s.Handler()
		ctx := t.Context()

		pinA := createChannelForMergeTest(t, h, "pin-a")
		pinB := createChannelForMergeTest(t, h, "pin-b")
		_ = uploadFileItem(t, h, pinA.Slug, "a.bin", []byte("offline-bytes"), "pinned")
		if _, err := d.AddOfflinePin(ctx, "channel", pinA.ID); err != nil {
			t.Fatal(err)
		}

		// Hold offlinePinMu across the merge HTTP request; if hydration ran synchronously
		// under offlinePinMu this call would deadlock/hang.
		s.offlinePinMu.Lock()
		done := make(chan int, 1)
		go func() {
			raw, _ := json.Marshal(map[string]any{
				"source_channel_ids": []string{pinA.ID, pinB.ID},
				"name":               "pin-merged",
			})
			rec := doReq(h, http.MethodPost, "/api/v1/channels/merge", bytes.NewReader(raw), map[string]string{"Content-Type": "application/json"})
			done <- rec.Code
		}()

		select {
		case code := <-done:
			s.offlinePinMu.Unlock()
			if code != http.StatusOK {
				t.Fatalf("merge with offline pin returned %d, want 200", code)
			}
		case <-time.After(3 * time.Second):
			s.offlinePinMu.Unlock()
			t.Fatal("HTTP merge blocked synchronously on offlinePinMu hydration")
		}
	})
}
