package api

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/model"
)

func TestCaptureRetryAfterPermanentPurgeAPI(t *testing.T) {
	s, d := newTestServer(t)
	h := s.Handler()
	ctx := t.Context()

	postCapture := func(captureID, body string) (int, []byte) {
		t.Helper()
		payload, _ := json.Marshal(map[string]any{
			"capture_id": captureID,
			"body":       body,
		})
		res := doReq(h, http.MethodPost, "/api/v1/channels/general/items", bytes.NewReader(payload), nil)
		return res.Code, res.Body.Bytes()
	}

	syncCursor := func() int64 {
		t.Helper()
		res := doReq(h, http.MethodGet, "/api/v1/sync?since_seq=0&limit=500", nil, nil)
		if res.Code != http.StatusOK {
			t.Fatalf("sync failed: %d %s", res.Code, res.Body.String())
		}
		var out struct {
			LatestSeq int64 `json:"latest_seq"`
		}
		if err := json.Unmarshal(res.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out.LatestSeq
	}

	assertGone := func(code int, raw []byte) {
		t.Helper()
		if code != http.StatusGone {
			t.Fatalf("expected 410 Gone, got %d: %s", code, string(raw))
		}
		var errBody map[string]string
		if err := json.Unmarshal(raw, &errBody); err != nil || errBody["code"] != "capture_deleted" || errBody["error"] == "" {
			t.Fatalf("expected structured capture_deleted payload, got %s", string(raw))
		}
	}

	// 1. Initial capture commits item A (201).
	code, raw := postCapture("retry-qa", "one save")
	var itemA model.Item
	if code != http.StatusCreated || json.Unmarshal(raw, &itemA) != nil || itemA.ID == "" {
		t.Fatalf("initial capture: %d %s", code, string(raw))
	}

	// 2. Immediate repeat returns 200 with item A without advancing sync cursor.
	cursorAfterCreate := syncCursor()
	code, raw = postCapture("retry-qa", "one save")
	var repeatA model.Item
	if code != http.StatusOK || json.Unmarshal(raw, &repeatA) != nil || repeatA.ID != itemA.ID || repeatA.Seq != itemA.Seq {
		t.Fatalf("idempotent repeat: %d %s", code, string(raw))
	}
	if got := syncCursor(); got != cursorAfterCreate {
		t.Fatalf("idempotent repeat advanced sync cursor from %d to %d", cursorAfterCreate, got)
	}

	// 3. Soft delete A to trash.
	delRes := doReq(h, http.MethodDelete, "/api/v1/items/"+itemA.ID, nil, nil)
	var delOut struct {
		DeletedAt string `json:"deleted_at"`
	}
	if delRes.Code != http.StatusOK || json.Unmarshal(delRes.Body.Bytes(), &delOut) != nil || delOut.DeletedAt == "" {
		t.Fatalf("soft delete failed: %d %s", delRes.Code, delRes.Body.String())
	}

	// Retry while soft-deleted -> 410 capture_deleted, no new item, no sync advance.
	cursorAfterSoftDel := syncCursor()
	code, raw = postCapture("retry-qa", "one save")
	assertGone(code, raw)
	if got := syncCursor(); got != cursorAfterSoftDel {
		t.Fatalf("soft-deleted retry advanced sync cursor from %d to %d", cursorAfterSoftDel, got)
	}

	// Single-item permanent purge with version guard.
	purgeRes := doReq(h, http.MethodDelete, "/api/v1/trash/item/"+itemA.ID+"?version="+delOut.DeletedAt, nil, nil)
	if purgeRes.Code != http.StatusOK {
		t.Fatalf("single-item purge failed: %d %s", purgeRes.Code, purgeRes.Body.String())
	}
	if getRes := doReq(h, http.MethodGet, "/api/v1/items/"+itemA.ID, nil, nil); getRes.Code != http.StatusNotFound {
		t.Fatalf("GET purged item = %d, want 404", getRes.Code)
	}

	// Subscribe to live event bus to ensure no item.created event is published on retry.
	sub := s.bus.Subscribe(nil, 8)
	defer s.bus.Unsubscribe(sub)
	cursorAfterPurge := syncCursor()

	// 4. Retry original POST after single-item purge -> 410 Gone (capture_deleted), no new post, no event.
	code, raw = postCapture("retry-qa", "one save")
	assertGone(code, raw)
	if len(sub.C) != 0 {
		t.Fatalf("post-purge retry emitted unexpected event: %+v", <-sub.C)
	}
	if got := syncCursor(); got != cursorAfterPurge {
		t.Fatalf("post-purge retry advanced sync cursor from %d to %d", cursorAfterPurge, got)
	}
	if page, err := d.ListItemsPage(ctx, db.ListItemsFilter{}); err != nil || page.TotalCount != 0 {
		t.Fatalf("expected 0 live items after purge+retry, got %+v (err=%v)", page, err)
	}

	// Different body reusing purged capture_id -> 409 Conflict.
	code, raw = postCapture("retry-qa", "different body")
	if code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict for different body on purged capture_id, got %d: %s", code, string(raw))
	}

	// 5. Empty Trash flow -> retry returns 410 Gone (capture_deleted), no new post, no event.
	code, raw = postCapture("retry-empty-trash", "empty trash save")
	var itemB model.Item
	if code != http.StatusCreated || json.Unmarshal(raw, &itemB) != nil {
		t.Fatalf("create B: %d %s", code, string(raw))
	}
	if res := doReq(h, http.MethodDelete, "/api/v1/items/"+itemB.ID, nil, nil); res.Code != http.StatusOK {
		t.Fatalf("soft delete B: %d %s", res.Code, res.Body.String())
	}
	trashRes := doReq(h, http.MethodGet, "/api/v1/trash", nil, nil)
	var trashList struct {
		Version string `json:"version"`
	}
	if trashRes.Code != http.StatusOK || json.Unmarshal(trashRes.Body.Bytes(), &trashList) != nil || trashList.Version == "" {
		t.Fatalf("list trash: %d %s", trashRes.Code, trashRes.Body.String())
	}
	if res := doReq(h, http.MethodPost, "/api/v1/trash/empty?version="+trashList.Version, nil, nil); res.Code != http.StatusOK {
		t.Fatalf("empty trash: %d %s", res.Code, res.Body.String())
	}
	// Drain events from B's lifecycle before retrying.
	for len(sub.C) > 0 {
		<-sub.C
	}
	cursorAfterEmpty := syncCursor()
	code, raw = postCapture("retry-empty-trash", "empty trash save")
	assertGone(code, raw)
	if len(sub.C) != 0 {
		t.Fatalf("empty-trash retry emitted unexpected event: %+v", <-sub.C)
	}
	if got := syncCursor(); got != cursorAfterEmpty {
		t.Fatalf("empty-trash retry advanced sync cursor from %d to %d", cursorAfterEmpty, got)
	}

	// 6. Fresh capture_id control still creates normally (201).
	code, raw = postCapture("fresh-qa", "one save")
	var fresh model.Item
	if code != http.StatusCreated || json.Unmarshal(raw, &fresh) != nil || fresh.ID == "" {
		t.Fatalf("fresh capture_id control failed: %d %s", code, string(raw))
	}
}

func TestCaptureMultipartRetryAfterPurgeDoesNotRewriteBlob(t *testing.T) {
	s, _ := newTestServer(t)
	h := s.Handler()
	ctx := t.Context()

	postMultipart := func(captureID, body, filename, content string) (int, []byte) {
		t.Helper()
		var buf bytes.Buffer
		w := multipart.NewWriter(&buf)
		_ = w.WriteField("capture_id", captureID)
		_ = w.WriteField("body", body)
		part, err := w.CreateFormFile("files", filename)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = part.Write([]byte(content))
		_ = w.Close()
		res := doReq(h, http.MethodPost, "/api/v1/channels/general/items", &buf, map[string]string{
			"Content-Type": w.FormDataContentType(),
		})
		return res.Code, res.Body.Bytes()
	}

	code, raw := postMultipart("mp-purge-cap", "attached note", "secret.txt", "purged-file-bytes-unique-9")
	var item model.Item
	if code != http.StatusCreated || json.Unmarshal(raw, &item) != nil || len(item.Attachments) != 1 {
		t.Fatalf("multipart create failed: %d %s", code, string(raw))
	}
	blobHash := item.Attachments[0].BlobHash
	if _, err := s.store.Store.Stat(ctx, blobHash); err != nil {
		t.Fatalf("expected blob present after create: %v", err)
	}

	if res := doReq(h, http.MethodDelete, "/api/v1/items/"+item.ID, nil, nil); res.Code != http.StatusOK {
		t.Fatalf("soft delete: %d", res.Code)
	}
	if res := doReq(h, http.MethodDelete, "/api/v1/trash/item/"+item.ID, nil, nil); res.Code != http.StatusOK {
		t.Fatalf("purge: %d", res.Code)
	}
	if _, err := s.store.Store.Stat(ctx, blobHash); err == nil {
		t.Fatalf("expected purged blob to be deleted from store")
	}

	// Retry exact multipart request -> 410 capture_deleted AND blob must NOT be recreated on disk.
	code, raw = postMultipart("mp-purge-cap", "attached note", "secret.txt", "purged-file-bytes-unique-9")
	if code != http.StatusGone || !strings.Contains(string(raw), `"capture_deleted"`) {
		t.Fatalf("expected 410 capture_deleted on multipart retry, got %d %s", code, string(raw))
	}
	if _, err := s.store.Store.Stat(ctx, blobHash); err == nil {
		t.Fatalf("multipart retry of purged capture resurrected blob %s on disk", blobHash)
	}
}

func TestCaptureChunkedReplayDoesNotRetainManagedBlob(t *testing.T) {
	for _, when := range []string{"live", "trashed", "purged"} {
		t.Run(when, func(t *testing.T) {
			s, _ := newTestServer(t)
			h := s.Handler()
			save := func(status int) model.Item {
				t.Helper()
				id := completeFolderUpload(t, h, "voice.txt", "private data")
				body := map[string]any{"capture_id": "retry", "upload_ids": []string{id}}
				var item model.Item
				folderRequest(t, h, "POST", generalPosts, body, status, &item)
				return item
			}
			original := save(201)
			hash := original.Attachments[0].BlobHash
			if when == "live" && save(200).ID != original.ID {
				t.Fatal("retry did not return the original post")
			}
			folderRequest(t, h, "DELETE", "/api/v1/items/"+original.ID, nil, 200, nil)
			if when == "trashed" {
				save(410)
			}
			if _, err := s.store.Store.Stat(t.Context(), hash); err != nil {
				t.Fatal("lost original while still restorable", err)
			}
			folderRequest(t, h, "POST", "/api/v1/trash/empty", nil, 200, nil)
			if when == "purged" {
				save(410)
			}
			if _, err := s.store.Store.Stat(t.Context(), hash); err == nil {
				t.Fatal("retry left the permanently purged bytes on disk")
			}
		})
	}
}

func TestCaptureRetryWithConsumedUploadIDs(t *testing.T) {
	for _, remove := range []string{"post", "attachment"} {
		t.Run(remove, func(t *testing.T) {
			s, d := newTestServer(t)
			h := s.Handler()
			upload := func() string { return completeFolderUpload(t, h, "memo.txt", "private bytes") }
			post := func(t *testing.T, id string, status int) model.Item {
				t.Helper()
				var item model.Item
				body := map[string]any{"capture_id": "memo", "body": "caption", "upload_ids": []string{id}}
				rec := folderRequest(t, h, "POST", generalPosts, body, status, &item)
				if status == 410 && !strings.Contains(rec.Body.String(), "capture_deleted") {
					t.Fatalf("expected capture_deleted, got %s", rec.Body)
				}
				return item
			}
			first := upload()
			item := post(t, first, 201)
			att := item.Attachments[0]
			path, want := "/api/v1/items/"+item.ID, 410
			if remove == "attachment" {
				path, want = "/api/v1/attachments/"+att.ID, 200
			}
			folderRequest(t, h, "DELETE", path, nil, 200, nil)
			folderRequest(t, h, "POST", "/api/v1/trash/empty", nil, 200, nil)
			retry := upload()
			post(t, retry, want)
			for name, id := range map[string]string{"retry": retry, "first": first} {
				t.Run(name, func(t *testing.T) {
					if _, err := d.GetUploadSession(t.Context(), id); err == nil {
						t.Fatal("purged upload session is still usable")
					}
					got := post(t, id, want)
					if want == 200 && (got.ID != item.ID || len(got.Attachments) != 0) {
						t.Fatal("replay changed the surviving post")
					}
				})
			}
			if _, err := s.store.Store.Stat(t.Context(), att.BlobHash); err == nil {
				t.Fatal("purged bytes survived")
			}
			changed := map[string]any{"capture_id": "memo", "body": "different", "upload_ids": []string{retry}}
			folderRequest(t, h, "POST", generalPosts, changed, 409, nil)
			changed["capture_id"] = "new"
			folderRequest(t, h, "POST", generalPosts, changed, 400, nil)
		})
	}
}

func TestCaptureChunkedReplayPreservesOtherUploads(t *testing.T) {
	s, _ := newTestServer(t)
	h := s.Handler()
	save := func(id, capture string, code int) model.Item {
		t.Helper()
		var item model.Item
		body := map[string]any{"capture_id": capture, "upload_ids": []string{id}}
		folderRequest(t, h, "POST", generalPosts, body, code, &item)
		return item
	}
	original := save(completeFolderUpload(t, h, "one.txt", "same bytes"), "retry", 201)
	folderRequest(t, h, "DELETE", "/api/v1/items/"+original.ID, nil, 200, nil)
	folderRequest(t, h, "POST", "/api/v1/trash/empty", nil, 200, nil)
	pending := completeFolderUpload(t, h, "other.txt", "same bytes")
	save(pending, "retry", 409)
	save(completeFolderUpload(t, h, "one.txt", "same bytes"), "retry", 410)
	next := save(pending, "new capture", 201)
	if rec := doReq(h, "GET", next.Attachments[0].ContentURL, nil, nil); rec.Code != 200 || rec.Body.String() != "same bytes" {
		t.Fatalf("lost the unrelated upload: %d %s", rec.Code, rec.Body)
	}
}

func TestCaptureRetryAfterPurgeSurvivesServerRestart(t *testing.T) {
	dir := t.TempDir()

	s1, d1 := newTestServerAt(t, dir)
	h1 := s1.Handler()
	res := doReq(h1, http.MethodPost, "/api/v1/channels/general/items",
		strings.NewReader(`{"capture_id":"restart-qa","body":"persist receipt"}`), nil)
	var item model.Item
	if res.Code != http.StatusCreated || json.Unmarshal(res.Body.Bytes(), &item) != nil {
		t.Fatalf("create: %d %s", res.Code, res.Body.String())
	}
	if r := doReq(h1, http.MethodDelete, "/api/v1/items/"+item.ID, nil, nil); r.Code != http.StatusOK {
		t.Fatalf("soft delete: %d", r.Code)
	}
	if r := doReq(h1, http.MethodDelete, "/api/v1/trash/item/"+item.ID, nil, nil); r.Code != http.StatusOK {
		t.Fatalf("purge: %d", r.Code)
	}
	if err := d1.Close(); err != nil {
		t.Fatal(err)
	}

	// Reopen DB and start fresh server instance against the same data directory.
	s2, d2 := newTestServerAt(t, dir)
	h2 := s2.Handler()

	retry := doReq(h2, http.MethodPost, "/api/v1/channels/general/items",
		strings.NewReader(`{"capture_id":"restart-qa","body":"persist receipt"}`), nil)
	if retry.Code != http.StatusGone || !strings.Contains(retry.Body.String(), `"capture_deleted"`) {
		t.Fatalf("expected 410 capture_deleted after restart, got %d %s", retry.Code, retry.Body.String())
	}
	if page, err := d2.ListItemsPage(t.Context(), db.ListItemsFilter{}); err != nil || page.TotalCount != 0 {
		t.Fatalf("expected 0 items after restart+retry, got %+v (err=%v)", page, err)
	}
}

func TestSaveVideoClipRetryAfterPurgeReturnsGone(t *testing.T) {
	s, _ := newTestServer(t)
	h := s.Handler()
	source := clipSource(t, s, false)
	route := "/api/v1/attachments/" + source.ID + "/clips"
	body := `{"channel_id":"notes","start_ms":0,"end_ms":950,"capture_id":"clip-purged-1"}`

	res := doReq(h, http.MethodPost, route, strings.NewReader(body), nil)
	var clip model.Item
	if res.Code != http.StatusCreated || json.Unmarshal(res.Body.Bytes(), &clip) != nil {
		t.Fatalf("create clip: %d %s", res.Code, res.Body.String())
	}
	if r := doReq(h, http.MethodDelete, "/api/v1/items/"+clip.ID, nil, nil); r.Code != http.StatusOK {
		t.Fatalf("soft delete clip: %d", r.Code)
	}
	if r := doReq(h, http.MethodDelete, "/api/v1/trash/item/"+clip.ID, nil, nil); r.Code != http.StatusOK {
		t.Fatalf("purge clip: %d", r.Code)
	}

	retry := doReq(h, http.MethodPost, route, strings.NewReader(body), nil)
	if retry.Code != http.StatusGone || !strings.Contains(retry.Body.String(), `"capture_deleted"`) {
		t.Fatalf("expected 410 capture_deleted on purged clip retry, got %d %s", retry.Code, retry.Body.String())
	}
}
