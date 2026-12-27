package api

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"mime/multipart"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/user1303836/wzyrm/internal/model"
	"github.com/user1303836/wzyrm/internal/storage"
)

func createTestShare(t *testing.T, h http.Handler, payload map[string]any) model.Share {
	t.Helper()
	data, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	rec := doReq(h, "POST", "/api/v1/shares", bytes.NewReader(data), nil)
	var sh model.Share
	if rec.Code != 201 || json.Unmarshal(rec.Body.Bytes(), &sh) != nil || sh.Token == "" {
		t.Fatalf("create share: %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "snapshot_json") || strings.Contains(rec.Body.String(), "blob_hash") {
		t.Fatal("private snapshot escaped in the share response")
	}
	return sh
}

func TestShareSnapshotAndLive(t *testing.T) {
	s, _ := newTestServer(t)
	h := s.Handler()
	item := selectionFixture(t, h, "Public v1", "A.txt")
	a := item.Attachments[0]
	expiry := time.Now().UTC().Add(time.Hour).Truncate(time.Millisecond)
	req := map[string]any{"item_ids": []string{item.ID}, "preview": []model.Item{item}, "expires_at": expiry}
	frozen := createTestShare(t, h, req)
	req["live"] = true
	live := createTestShare(t, h, req)
	if frozen.Live || !live.Live || !frozen.ExpiresAt.Equal(expiry) {
		t.Fatalf("unexpected modes or expiry: %+v, %+v", frozen, live)
	}

	if r := doReq(h, "PATCH", "/api/v1/items/"+item.ID, strings.NewReader(`{"body":"Public v1 + SECRET PRIVATE THOUGHT"}`), nil); r.Code != 200 {
		t.Fatal(r.Code, r.Body.String())
	}
	var data bytes.Buffer
	form := multipart.NewWriter(&data)
	file, _ := form.CreateFormFile("file", "B-private.txt")
	_, _ = file.Write([]byte("PRIVATE BYTES"))
	form.Close()
	rec := doReq(h, "POST", "/api/v1/items/"+item.ID+"/attachments", &data, map[string]string{"Content-Type": form.FormDataContentType()})
	var b model.Attachment
	if rec.Code != 201 || json.Unmarshal(rec.Body.Bytes(), &b) != nil {
		t.Fatal(rec.Code, rec.Body.String())
	}

	for _, sh := range []model.Share{frozen, live} {
		rec = doReq(h, "GET", sh.URL, nil, nil)
		page := rec.Body.String()
		if rec.Code != 200 || !strings.Contains(page, "Public v1") || !strings.Contains(page, a.Filename) {
			t.Fatal(rec.Code, page)
		}
		for _, secret := range []string{"SECRET PRIVATE THOUGHT", b.Filename, b.ID} {
			if strings.Contains(page, secret) != sh.Live {
				t.Errorf("live=%t unexpected exposure of %q", sh.Live, secret)
			}
		}
		download := sh.URL + "/a/"
		if got := doReq(h, "GET", download+a.ID, nil, map[string]string{"Range": "bytes=0-1"}); got.Code != 206 || got.Body.String() != "A." {
			t.Errorf("approved range: %d %q", got.Code, got.Body.String())
		}
		rec = doReq(h, "GET", download+b.ID+"?download=1", nil, nil)
		if sh.Live && (rec.Code != 200 || rec.Body.String() != "PRIVATE BYTES") || !sh.Live && rec.Code != 404 {
			t.Fatalf("live=%t later file: %d %q", sh.Live, rec.Code, rec.Body.String())
		}
	}

	req["live"] = false
	stale, _ := json.Marshal(req)
	if r := doReq(h, "POST", "/api/v1/shares", bytes.NewReader(stale), nil); r.Code != 409 {
		t.Fatalf("accepted a stale preview: %d %s", r.Code, r.Body.String())
	}
	rec = doReq(h, "GET", "/api/v1/shares", nil, nil)
	var list []model.Share
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &list) != nil || len(list) != 2 || !list[0].Live || list[1].Live || strings.Contains(rec.Body.String(), "Public v1") {
		t.Fatalf("unexpected share list: %s", rec.Body.String())
	}

	if r := doReq(h, "DELETE", "/api/v1/shares/"+frozen.ID, nil, nil); r.Code != 200 {
		t.Fatal(r.Code)
	}
	for _, path := range []string{frozen.URL, frozen.URL + "/a/" + a.ID} {
		if r := doReq(h, "GET", path, nil, nil); r.Code != 410 {
			t.Errorf("revoked %s returned %d", path, r.Code)
		}
	}
}

func TestPhoneMediaUploadAndInlineShare(t *testing.T) {
	s, _ := newTestServer(t)
	h := s.Handler()
	item := selectionFixture(t, h, "", "IMG_1.HEIC", "IMG_2.HEIF", "IMG_3.MOV")
	for i, want := range []string{"image/heic", "image/heif", "video/quicktime"} {
		att := item.Attachments[i]
		kind, _, _ := strings.Cut(want, "/")
		if att.MimeType != want || att.Kind != kind {
			t.Fatalf("%s: got %s (%s), want %s", att.Filename, att.MimeType, att.Kind, want)
		}
	}
	share := createTestShare(t, h, map[string]any{"item_ids": []string{item.ID}})
	page := doReq(h, "GET", share.URL, nil, nil)
	if page.Code != 200 || !strings.Contains(page.Body.String(), "<video controls playsinline") {
		t.Fatalf("missing inline video: %d %s", page.Code, page.Body)
	}
	video := item.Attachments[2]
	for _, path := range []string{video.ContentURL, share.URL + "/a/" + video.ID} {
		got := doReq(h, "GET", path, nil, map[string]string{"Range": "bytes=0-1"})
		if got.Code != 206 || got.Header().Get("Accept-Ranges") != "bytes" || got.Header().Get("Content-Range") != "bytes 0-1/9" ||
			got.Header().Get("Content-Type") != "video/quicktime" || got.Body.String() != "IM" {
			t.Errorf("video range: %d %v %q", got.Code, got.Header(), got.Body)
		}
	}
}

func TestShareShowsEscapedMarkdownSource(t *testing.T) {
	s, _ := newTestServer(t)
	h := s.Handler()
	body := "**Note** ||answer|| [link](javascript:alert(1))\n```html\n<script>alert(1)</script>\n```"
	post := selectionFixture(t, h, body, "sample.txt")
	share := createTestShare(t, h, map[string]any{"item_ids": []string{post.ID}})
	rec := doReq(h, "GET", share.URL, nil, nil)
	page := rec.Body.String()
	if rec.Code != 200 || !strings.Contains(page, "**Note** ||answer|| [link](javascript:alert(1))") ||
		!strings.Contains(page, "&lt;script&gt;alert(1)&lt;/script&gt;") || strings.Contains(page, "<script>alert(1)") {
		t.Errorf("expected escaped note source, got %d: %s", rec.Code, page)
	}
}

func TestShareSnapshotLinkMetadataAndDeletion(t *testing.T) {
	s, d := newTestServer(t)
	h := s.Handler()
	post := selectionFixture(t, h, "https://example.org/", "original.txt")
	link := post.Links[0]
	if _, err := d.UpdateLinkEmbedWithArticle(t.Context(), link.ID, "", "example.org", "Original title", "Original description", "", "", "private archive", "private article", "ready"); err != nil {
		t.Fatal(err)
	}
	sh := createTestShare(t, h, map[string]any{"item_ids": []string{post.ID}})
	if _, err := d.UpdateLinkEmbed(t.Context(), link.ID, "", "changed.example", "New title", "New description", "", "", "ready"); err != nil {
		t.Fatal(err)
	}
	body := doReq(h, "GET", sh.URL, nil, nil).Body.String()
	if !strings.Contains(body, "Original title") || !strings.Contains(body, "Original description") ||
		strings.Contains(body, "New ") || strings.Contains(body, "changed.example") || strings.Contains(body, "private") {
		t.Fatal(body)
	}
	if rec := doReq(h, "DELETE", "/api/v1/items/"+post.ID, nil, nil); rec.Code != 204 && rec.Code != 200 {
		t.Fatal(rec.Code)
	}
	for _, path := range []string{sh.URL, sh.URL + "/a/" + post.Attachments[0].ID} {
		if rec := doReq(h, "GET", path, nil, nil); rec.Code != 404 || strings.Contains(rec.Body.String(), "Original title") {
			t.Fatal(rec.Code, rec.Body.String())
		}
	}
}

func TestShareSnapshotFileIdentityAndPurge(t *testing.T) {
	s, _ := newTestServer(t)
	h := s.Handler()
	post := selectionFixture(t, h, "File note", "original.txt", "private.txt")
	file, sibling := post.Attachments[0], post.Attachments[1]
	other := selectionFixture(t, h, "Other post", file.Filename)
	note := selectionFixture(t, h, "Keep this note")
	sh := createTestShare(t, h, map[string]any{
		"item_ids": []string{note.ID}, "attachment_id": file.ID, "include_body": true,
	})
	download := sh.URL + "/a/"
	if other.Attachments[0].BlobHash != file.BlobHash || doReq(h, "GET", download+other.Attachments[0].ID, nil, nil).Code != 404 {
		t.Fatal("sharing a file also authorized a duplicate")
	}
	conn, err := sql.Open("sqlite", s.cfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.Exec("UPDATE attachments SET filename='changed.html', mime_type='text/html' WHERE id=?", file.ID); err != nil {
		t.Fatal(err)
	}
	page := doReq(h, "GET", sh.URL, nil, nil)
	if page.Code != 200 || !strings.Contains(page.Body.String(), file.Filename) || strings.Contains(page.Body.String(), "changed.html") {
		t.Fatal(page.Code, page.Body.String())
	}
	r := doReq(h, "GET", download+file.ID+"?download=1", nil, nil)
	if r.Code != 200 || r.Header().Get("Content-Type") != file.MimeType || !strings.Contains(r.Header().Get("Content-Disposition"), file.Filename) {
		t.Fatal(r.Code, r.Header())
	}
	stale, _ := json.Marshal(map[string]any{"item_ids": []string{post.ID}, "preview": []model.Item{post}})
	if r := doReq(h, "POST", "/api/v1/shares", bytes.NewReader(stale), nil); r.Code != 409 {
		t.Fatalf("file metadata changed after preview, got %d", r.Code)
	}
	checkUnavailable := func() {
		t.Helper()
		page := doReq(h, "GET", sh.URL, nil, nil)
		if page.Code != 200 || !strings.Contains(page.Body.String(), note.Body) || strings.Contains(page.Body.String(), post.Body) ||
			strings.Contains(page.Body.String(), file.ID) || doReq(h, "GET", download+file.ID, nil, nil).Code != 404 {
			t.Fatal(page.Code, page.Body.String())
		}
	}
	if _, err := conn.Exec("UPDATE attachments SET blob_hash=? WHERE id=?", sibling.BlobHash, file.ID); err != nil {
		t.Fatal(err)
	}
	checkUnavailable()
	if _, err := conn.Exec("UPDATE attachments SET blob_hash=? WHERE id=?", file.BlobHash, file.ID); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"attachments/", "trash/attachment/"} {
		if r := doReq(h, "DELETE", "/api/v1/"+path+file.ID, nil, nil); r.Code != 200 {
			t.Fatal(r.Code, r.Body.String())
		}
		checkUnavailable()
	}
	if _, err := s.store.Store.Stat(t.Context(), file.BlobHash); err != nil {
		t.Fatal("duplicate's bytes should still exist", err)
	}
}

type shareOpenHook struct {
	storage.BlobStore
	afterOpen func()
}

func (s shareOpenHook) Open(ctx context.Context, hash string) (storage.ReadSeekCloser, int64, error) {
	file, n, err := s.BlobStore.Open(ctx, hash)
	s.afterOpen()
	return file, n, err
}

func TestShareRevokedWhileFetchingManagedOriginal(t *testing.T) {
	for _, live := range []bool{false, true} {
		s, d := newTestServer(t)
		h := s.Handler()
		item := selectionFixture(t, h, "recording", "mix.wav")
		file := item.Attachments[0]
		share := createTestShare(t, h, map[string]any{"attachment_id": file.ID, "live": live})
		s.store.Store = shareOpenHook{BlobStore: s.store.Store, afterOpen: func() {
			if err := d.RevokeShare(t.Context(), share.ID); err != nil {
				t.Error(err)
			}
		}}
		rec := doReq(h, "GET", share.URL+"/a/"+file.ID, nil, nil)
		if rec.Code != http.StatusGone || rec.Body.String() == file.Filename {
			t.Errorf("live=%t, revoked while opening original: %d %q", live, rec.Code, rec.Body)
		}
	}
}

func TestShareSnapshotLinkedFile(t *testing.T) {
	s, _ := newTestServer(t)
	h := s.Handler()
	path := filepath.Join(t.TempDir(), "studio.txt")
	if err := os.WriteFile(path, []byte("public"), 0600); err != nil {
		t.Fatal(err)
	}
	payload, _ := json.Marshal(map[string]any{"linked_paths": []string{path}})
	rec := doReq(h, "POST", "/api/v1/channels/general/items", bytes.NewReader(payload), map[string]string{"Content-Type": "application/json"})
	var item model.Item
	if rec.Code != 201 || json.Unmarshal(rec.Body.Bytes(), &item) != nil || len(item.Attachments) != 1 {
		t.Fatal(rec.Code, rec.Body.String())
	}
	sh := createTestShare(t, h, map[string]any{"attachment_id": item.Attachments[0].ID})
	live := createTestShare(t, h, map[string]any{"attachment_id": item.Attachments[0].ID, "live": true})
	liveURL := live.URL + "/a/" + item.Attachments[0].ID
	url := sh.URL + "/a/" + item.Attachments[0].ID
	if r := doReq(h, "GET", url, nil, map[string]string{"Range": "bytes=1-3"}); r.Code != 206 || r.Body.String() != "ubl" {
		t.Fatal(r.Code, r.Body.String())
	}
	if err := os.WriteFile(path, []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	previous := item.Attachments[0].CreatedAt.UTC().Format(http.TimeFormat)
	if r := doReq(h, "GET", liveURL, nil, map[string]string{"If-Modified-Since": previous}); r.Code != 200 || r.Body.String() != "secret" {
		t.Errorf("live share returned stale linked data: %d %q", r.Code, r.Body)
	}
	if r := doReq(h, "GET", url, nil, nil); r.Code != 404 || strings.Contains(r.Body.String(), "secret") {
		t.Fatal(r.Code, r.Body.String())
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	payload, _ = json.Marshal(map[string]any{"item_ids": []string{item.ID}})
	if r := doReq(h, "POST", "/api/v1/shares", bytes.NewReader(payload), nil); r.Code != 422 || strings.Contains(r.Body.String(), path) {
		t.Fatal(r.Code, r.Body.String())
	}
}

func TestShareLegacyAndInvalidSnapshot(t *testing.T) {
	s, _ := newTestServer(t)
	h := s.Handler()
	post := selectionFixture(t, h, "Before migration", "legacy.txt", "sibling.txt")
	sh := createTestShare(t, h, map[string]any{"attachment_id": post.Attachments[0].ID})
	conn, err := sql.Open("sqlite", s.cfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	setSnapshot := func(value string) {
		t.Helper()
		if _, err := conn.Exec("UPDATE shares SET snapshot_json=? WHERE id=?", value, sh.ID); err != nil {
			t.Fatal(err)
		}
	}
	setSnapshot("")
	page := doReq(h, "GET", sh.URL, nil, nil)
	if page.Code != 200 || !strings.Contains(page.Body.String(), post.Attachments[0].Filename) || strings.Contains(page.Body.String(), post.Body) {
		t.Fatal(page.Code, page.Body.String())
	}
	url := sh.URL + "/a/"
	if doReq(h, "GET", url+post.Attachments[0].ID, nil, nil).Code != 200 || doReq(h, "GET", url+post.Attachments[1].ID, nil, nil).Code != 404 {
		t.Fatal("legacy grants changed")
	}
	setSnapshot("{")
	if doReq(h, "GET", sh.URL, nil, nil).Code != 404 || doReq(h, "GET", url+post.Attachments[0].ID, nil, nil).Code != 404 {
		t.Fatal("malformed snapshot fell back to live content")
	}
}

func TestShareOrigins(t *testing.T) {
	s, _ := newTestServer(t)
	s.SetTailscaleProbe(func(context.Context) model.TailscaleStatus {
		return model.TailscaleStatus{Connected: true, ServeActive: true, ServeURL: "https://studio.ts.net", FunnelActive: true, ShareURL: new("https://studio.ts.net:8443")}
	})
	s.lan.bound.Store(&net.TCPAddr{IP: net.ParseIP("192.168.1.22"), Port: 7433})
	s.cfg.Server.ShareBaseURL = "https://share.example.org/s/"
	h := s.Handler()
	r := doReq(h, "GET", "/api/v1/status", nil, nil)
	var st model.SystemStatus
	if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &st) != nil || st.Hub.ShareBaseURL != "https://share.example.org" || !st.Hub.ShareSnapshots ||
		st.Hub.LANURL != "http://192.168.1.22:7433" || !st.Tailscale.FunnelActive || st.Tailscale.ShareURL == nil || *st.Tailscale.ShareURL != "https://studio.ts.net:8443" {
		t.Fatal(r.Code, r.Body.String())
	}
	r = doReq(h, "GET", "/api/v1/status?view=sharing", nil, nil)
	var access model.SystemStatus
	if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &access) != nil || access.Hub.HubNetworkStatus != st.Hub.HubNetworkStatus ||
		!access.Tailscale.FunnelActive || strings.Contains(r.Body.String(), "storage") || strings.Contains(r.Body.String(), "data_dir") {
		t.Fatal(r.Code, r.Body.String())
	}
	item := selectionFixture(t, h, "shared")
	sh := createTestShare(t, h, map[string]any{"item_ids": []string{item.ID}})
	if sh.URL != "https://share.example.org/s/"+sh.Token {
		t.Fatal(sh.URL)
	}
	if rec := doReq(h, "GET", sh.URL, nil, nil); rec.Code != 200 || !strings.Contains(rec.Body.String(), "shared") {
		t.Fatalf("public share on share_base_url returned %d", rec.Code)
	}
	if rec := doReq(h, "GET", "https://share.example.org/api/v1/items", nil, nil); rec.Code != 401 {
		t.Fatalf("private API on share_base_url returned %d, want 401", rec.Code)
	}
	for _, invalid := range []string{"https://user:password@example.org", "http://127.0.0.1:7433", "http://localhost", "file:///tmp", "https://example.com/?key=secret"} {
		s.cfg.Server.ShareBaseURL = invalid
		if s.shareBaseURL() != "" {
			t.Errorf("accepted %q", invalid)
		}
	}
	s.cfg.Server.ShareBaseURL = ""
	s.cfg.Server.BaseURL = "https://hub.example.org/"
	if s.shareBaseURL() != "https://hub.example.org" {
		t.Fatal("configured hub origin ignored")
	}
}
