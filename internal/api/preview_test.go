package api

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/user1303836/wzyrm/internal/db"
)

func TestDisplayPreview(t *testing.T) {
	srv, database := newTestServer(t)
	h := srv.Handler()
	raw := makeTestPNG(t, 4096, 4096)
	file := uploadFileItem(t, h, "general", "proof.png", raw, "").Attachments[0]
	path := "/api/v1/attachments/" + file.ID + "/preview"
	blocked := createTokenForTest(t, h, "no files", []string{"items:write:general"})
	if rec := doReq(h, "GET", path, nil, map[string]string{"Authorization": "Bearer " + blocked}); rec.Code != http.StatusForbidden {
		t.Fatalf("missing read scope: %d", rec.Code)
	}

	rec := doReq(h, "GET", path+"?cors=1", nil, map[string]string{"Origin": "tauri://localhost", "Accept-Encoding": "gzip"})
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatalf("preview: %d %v", rec.Code, rec.Header())
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(rec.Body.Bytes()))
	if err != nil || cfg.Width != 2400 || cfg.Height != 2400 {
		t.Fatalf("display dimensions: %v, %v", cfg, err)
	}
	etag := rec.Header().Get("ETag")
	if etag == "" || etag == fmt.Sprintf("%q", file.BlobHash) || rec.Header().Get("Content-Encoding") != "" ||
		rec.Header().Get("Content-Length") != strconv.Itoa(rec.Body.Len()) || !strings.Contains(rec.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("preview cache: %v", rec.Header())
	}
	if got := doReq(h, "GET", path, nil, map[string]string{"If-None-Match": etag}); got.Code != 304 || got.Body.Len() != 0 {
		t.Fatalf("conditional response: %d", got.Code)
	}
	if got := doReq(h, "HEAD", path, nil, nil); got.Body.Len() != 0 || got.Header().Get("Content-Length") != strconv.Itoa(rec.Body.Len()) {
		t.Fatalf("HEAD: %d %v", got.Code, got.Header())
	}
	if got := doReq(h, "GET", path, nil, map[string]string{"Range": "bytes=1-12"}); got.Code != 206 || !bytes.Equal(got.Body.Bytes(), rec.Body.Bytes()[1:13]) {
		t.Fatalf("range: %d", got.Code)
	}
	srv.media.ProcessAttachment(t.Context(), file.ID)
	updated, err := database.GetAttachment(t.Context(), file.ID)
	if err != nil || updated.ThumbURL == "" || updated.Width == nil || *updated.Width != 4096 {
		t.Fatalf("processing original: %v, %v", updated, err)
	}
	item := doReq(h, "GET", "/api/v1/items/"+file.ItemID, nil, nil)
	if !strings.Contains(item.Body.String(), `"preview_url":"`+path+`"`) {
		t.Fatalf("large image without preview URL: %s", item.Body)
	}
	if err := os.Remove(updated.ThumbPath); err != nil {
		t.Fatal(err)
	}
	for _, endpoint := range []string{updated.ThumbURL, path, file.ContentURL} {
		for _, origin := range []string{"tauri://localhost", "http://tauri.localhost", "https://tauri.localhost", "https://untrusted.example"} {
			got := doReq(h, "HEAD", endpoint, nil, map[string]string{"Origin": origin})
			allowed := origin
			if origin == "https://untrusted.example" {
				allowed = ""
			}
			if got.Code != 200 || got.Header().Get("ETag") == "" || got.Header().Get("Content-Length") == "" ||
				got.Header().Get("Access-Control-Allow-Origin") != allowed || !strings.Contains(got.Header().Get("Vary"), "Origin") {
				t.Fatalf("CORS for %s, %s: %d %v", origin, endpoint, got.Code, got.Header())
			}
		}
	}
	for _, endpoint := range []string{file.ContentURL, file.ContentURL + "?download=1", path + "?download=1"} {
		got := doReq(h, "GET", endpoint, nil, nil)
		if got.Code != 200 || sha256.Sum256(got.Body.Bytes()) != sha256.Sum256(raw) || got.Header().Get("Content-Type") != "image/png" {
			t.Fatalf("original changed on %s", endpoint)
		}
	}

	cached, err := srv.media.DisplayPreview(t.Context(), updated)
	if err != nil || cached == "" {
		t.Fatalf("expected a cached rendition: %q %v", cached, err)
	}
	alias := uploadFileItem(t, h, "general", "alias.png", raw, "")
	for _, id := range []string{file.ItemID, alias.ID} {
		for _, prefix := range []string{"/api/v1/items/", "/api/v1/trash/item/"} {
			if got := doReq(h, "DELETE", prefix+id, nil, nil); got.Code != http.StatusOK {
				t.Fatalf("purge: %d %s", got.Code, got.Body)
			}
		}
		_, err := os.Stat(cached)
		if id == file.ItemID && err != nil || id == alias.ID && !os.IsNotExist(err) {
			t.Fatalf("cache lifetime after purging %s: %v", id, err)
		}
	}
}

func TestPreviewPassThrough(t *testing.T) {
	srv, _ := newTestServer(t)
	h := srv.Handler()
	var loop bytes.Buffer
	palette := color.Palette{color.White, color.Black}
	a := image.NewPaletted(image.Rect(0, 0, 1, 1), palette)
	b := image.NewPaletted(a.Rect, palette)
	b.Pix[0] = 1
	if err := gif.EncodeAll(&loop, &gif.GIF{Image: []*image.Paletted{a, b}, Delay: []int{5, 5}}); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string][]byte{
		"icon.png":  makeTestPNG(t, 80, 60),
		"shape.svg": []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`),
		"loop.gif":  loop.Bytes(),
	} {
		file := uploadFileItem(t, h, "general", name, body, "").Attachments[0]
		got := doReq(h, "GET", "/api/v1/attachments/"+file.ID+"/preview", nil, nil)
		if file.PreviewURL != "" || got.Code != 200 || !bytes.Equal(body, got.Body.Bytes()) || got.Header().Get("Content-Type") != file.MimeType ||
			got.Header().Get("Content-Location") != file.ContentURL || got.Header().Get("Access-Control-Expose-Headers") != "Content-Location" ||
			got.Header().Get("Content-Security-Policy") != "sandbox" {
			t.Fatalf("pass-through for %s: %d %v", name, got.Code, got.Header())
		}
	}
	if entries, err := os.ReadDir(srv.store.DerivedDir); err != nil || len(entries) != 0 {
		t.Fatalf("unexpected artifacts: %v, %v", entries, err)
	}
}

func TestLinkedDisplayPreview(t *testing.T) {
	srv, database := newTestServer(t)
	h := srv.Handler()
	channel, err := database.GetChannel(t.Context(), "general")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "art.png")
	if err := os.WriteFile(path, makeTestPNG(t, 3000, 2000), 0600); err != nil {
		t.Fatal(err)
	}
	width, height := 3000, 2000
	item, _, err := database.CreateItem(t.Context(), db.CreateItemInput{ChannelID: channel.ID, Attachments: []db.CreateAttachmentInput{{
		Kind: "image", Filename: "art.png", MimeType: "image/png", StorageMode: "linked", LinkedPath: path, Width: &width, Height: &height,
	}}})
	if err != nil {
		t.Fatal(err)
	}
	file := item.Attachments[0]
	got := doReq(h, "GET", file.PreviewURL, nil, nil)
	if got.Code != 200 || got.Header().Get("Content-Type") != "image/jpeg" || got.Header().Get("Cache-Control") != "private, no-store" ||
		got.Header().Get("ETag") != "" {
		t.Fatalf("linked preview: %d %v", got.Code, got.Header())
	}
	if matches, err := filepath.Glob(filepath.Join(srv.store.TempDir, ".preview-*")); err != nil || len(matches) != 0 {
		t.Fatalf("leaked linked preview: %v %v", matches, err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	for _, url := range []string{file.PreviewURL, file.ContentURL, file.ThumbURL} {
		if got := doReq(h, "GET", url, nil, nil); got.Code != 503 || !strings.Contains(got.Body.String(), "source_offline") {
			t.Fatalf("offline %s: %d %s", url, got.Code, got.Body)
		}
	}
}

func TestAIFFPlaybackPreview(t *testing.T) {
	srv, _ := newTestServer(t)
	h := srv.Handler()
	// Two mono PCM samples at 44100 Hz.
	raw := []byte("FORM\x00\x00\x002AIFFCOMM\x00\x00\x00\x12\x00\x01\x00\x00\x00\x02\x00\x10" +
		"\x40\x0e\xac\x44\x00\x00\x00\x00\x00\x00SSND\x00\x00\x00\x0c\x00\x00\x00\x00\x00\x00\x00\x00\x12\x34\x56\x78")
	file := uploadFileItem(t, h, "general", "Bell.aiff", raw, "").Attachments[0]
	if file.PreviewURL == "" || file.ThumbURL != "" || file.MimeType != "audio/aiff" {
		t.Fatalf("AIFF metadata: %+v", file)
	}
	wav := doReq(h, "GET", file.PreviewURL, nil, nil)
	body := wav.Body.Bytes()
	if wav.Code != 200 || wav.Header().Get("Content-Type") != "audio/wav" || len(body) != 48 ||
		string(body[8:12]) != "WAVE" || string(body[44:]) != "\x34\x12\x78\x56" {
		t.Fatalf("PCM preview: %d %x", wav.Code, body)
	}
	if got := doReq(h, "GET", file.PreviewURL, nil, map[string]string{"Range": "bytes=45-46"}); got.Code != 206 ||
		got.Header().Get("Content-Range") != "bytes 45-46/48" || string(got.Body.Bytes()) != "\x12\x78" {
		t.Fatalf("unaligned range: %d %x", got.Code, got.Body.Bytes())
	}
	for _, url := range []string{file.ContentURL, file.PreviewURL + "?download=1"} {
		got := doReq(h, "GET", url, nil, nil)
		if got.Code != 200 || got.Header().Get("Content-Type") != "audio/aiff" || !bytes.Equal(raw, got.Body.Bytes()) ||
			got.Header().Get("ETag") == wav.Header().Get("ETag") || !strings.Contains(got.Header().Get("Content-Disposition"), "Bell.aiff") {
			t.Errorf("original: %s %d %v", url, got.Code, got.Header())
		}
	}
	for _, live := range []bool{false, true} {
		share := createTestShare(t, h, map[string]any{"attachment_ids": []string{file.ID}, "live": live})
		base := share.URL + "/a/" + file.ID
		preview := base + "?preview=1"
		page := doReq(h, "GET", share.URL, nil, nil)
		if !strings.Contains(page.Body.String(), `src="`+preview+`"`) || strings.Contains(page.Body.String(), file.PreviewURL) {
			t.Errorf("live=%v: missing share-local audio source", live)
		}
		got := doReq(h, "GET", preview, nil, map[string]string{"Range": "bytes=45-46"})
		if got.Code != 206 || got.Header().Get("Content-Type") != "audio/wav" || got.Header().Get("Cache-Control") != "no-store" ||
			got.Header().Get("Content-Range") != "bytes 45-46/48" || !bytes.Equal(got.Body.Bytes(), body[45:47]) {
			t.Errorf("live=%v: preview %d %v %x", live, got.Code, got.Header(), got.Body.Bytes())
		}
		for _, path := range []string{base, base + "?download=1", preview + "&download=1"} {
			if got := doReq(h, "GET", path, nil, nil); got.Code != 200 || !bytes.Equal(raw, got.Body.Bytes()) {
				t.Errorf("live=%v: changed AIFF original", live)
			}
		}
		doReq(h, "DELETE", "/api/v1/shares/"+share.ID, nil, nil)
		if got := doReq(h, "GET", preview, nil, nil); got.Code != 410 {
			t.Errorf("revoked audio preview: %d", got.Code)
		}
	}
}
