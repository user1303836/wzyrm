package api

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http"
	"testing"
	"time"

	_ "modernc.org/sqlite"

	"github.com/user1303836/wzyrm/internal/model"
)

func makeTestPNG(t testing.TB, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	palette := []color.RGBA{
		{R: 230, G: 40, B: 60, A: 255},
		{R: 40, G: 190, B: 90, A: 255},
		{R: 50, G: 100, B: 235, A: 255},
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, palette[(x*len(palette)/w)%len(palette)])
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func uploadFileItem(t testing.TB, h http.Handler, channel, filename string, data []byte, body string) model.Item {
	t.Helper()
	var mp bytes.Buffer
	mw := multipart.NewWriter(&mp)
	if body != "" {
		_ = mw.WriteField("body", body)
	}
	fw, err := mw.CreateFormFile("files", filename)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	rec := doReq(h, http.MethodPost, "/api/v1/channels/"+channel+"/items", &mp, map[string]string{
		"Content-Type": mw.FormDataContentType(),
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload %s: %d %s", filename, rec.Code, rec.Body.String())
	}
	var item model.Item
	if err := json.Unmarshal(rec.Body.Bytes(), &item); err != nil {
		t.Fatal(err)
	}
	return item
}

func TestAttachmentMetadataLazyBackfillAndAuth(t *testing.T) {
	srv, database := newTestServer(t)
	h := srv.Handler()

	readTok := createTokenForTest(t, h, "read", []string{"channels:read"})
	writeOnlyTok := createTokenForTest(t, h, "write-only", []string{"items:write:general"})

	// 1. Generic .xrns file -> lazy backfill friendly_type="Renoise Song" & cached in DB
	xrnsItem := uploadFileItem(t, h, "general", "Breakbeat_172.xrns", []byte("PK\x03\x04renoise"), "song project")
	xrnsAtt := xrnsItem.Attachments[0]

	rec := doReq(h, http.MethodGet, "/api/v1/attachments/"+xrnsAtt.ID+"/metadata", nil, map[string]string{
		"Authorization": "Bearer " + readTok,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("GET metadata .xrns: %d %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Attachment model.Attachment `json:"attachment"`
		Metadata   map[string]any   `json:"metadata"`
		Location   map[string]any   `json:"location"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Metadata["friendly_type"] != "Renoise Song" || resp.Metadata["extension"] != "xrns" {
		t.Fatalf("unexpected xrns metadata: %+v", resp.Metadata)
	}
	if resp.Location["exists_on_hub"] != true || resp.Location["attachment_id"] != xrnsAtt.ID {
		t.Fatalf("unexpected location in metadata response: %+v", resp.Location)
	}

	// Verify persisted into SQLite for subsequent fetches
	persisted, err := database.GetAttachment(context.Background(), xrnsAtt.ID)
	if err != nil {
		t.Fatal(err)
	}
	if persisted.Metadata["friendly_type"] != "Renoise Song" {
		t.Fatalf("metadata was not persisted to DB: %+v", persisted.Metadata)
	}

	// 2. PNG image -> format="PNG", dominant_colors, dimensions backfilled
	pngBytes := makeTestPNG(t, 90, 60)
	imgItem := uploadFileItem(t, h, "general", "cover.png", pngBytes, "cover art")
	imgAtt := imgItem.Attachments[0]

	imgRec := doReq(h, http.MethodGet, "/api/v1/attachments/"+imgAtt.ID+"/metadata", nil, nil)
	if imgRec.Code != http.StatusOK {
		t.Fatalf("GET metadata .png: %d %s", imgRec.Code, imgRec.Body.String())
	}
	var imgResp struct {
		Attachment model.Attachment `json:"attachment"`
		Metadata   map[string]any   `json:"metadata"`
	}
	if err := json.Unmarshal(imgRec.Body.Bytes(), &imgResp); err != nil {
		t.Fatal(err)
	}
	if imgResp.Metadata["format"] != "PNG" || imgResp.Metadata["friendly_type"] != "PNG Image" {
		t.Fatalf("unexpected image metadata: %+v", imgResp.Metadata)
	}
	colors, _ := imgResp.Metadata["dominant_colors"].([]any)
	if len(colors) < 3 {
		t.Fatalf("expected >=3 dominant_colors, got %+v", imgResp.Metadata["dominant_colors"])
	}
	if imgResp.Attachment.Width == nil || *imgResp.Attachment.Width != 90 || imgResp.Attachment.Height == nil || *imgResp.Attachment.Height != 60 {
		t.Fatalf("expected backfilled dims 90x60, got %v x %v", imgResp.Attachment.Width, imgResp.Attachment.Height)
	}

	// 3. Unauthorized scope -> 403; unknown / soft-deleted -> 404
	if fRec := doReq(h, http.MethodGet, "/api/v1/attachments/"+xrnsAtt.ID+"/metadata", nil, map[string]string{
		"Authorization": "Bearer " + writeOnlyTok,
	}); fRec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for write-only token, got %d", fRec.Code)
	}
	if nfRec := doReq(h, http.MethodGet, "/api/v1/attachments/does-not-exist/metadata", nil, nil); nfRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown attachment, got %d", nfRec.Code)
	}
	if delRec := doReq(h, http.MethodDelete, "/api/v1/items/"+xrnsItem.ID, nil, nil); delRec.Code != http.StatusOK {
		t.Fatalf("delete item failed: %d", delRec.Code)
	}
	if goneRec := doReq(h, http.MethodGet, "/api/v1/attachments/"+xrnsAtt.ID+"/metadata", nil, nil); goneRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for soft-deleted attachment, got %d", goneRec.Code)
	}
}

func TestListItemsExtAndDateQueryParamsAndULIDBeforeCompat(t *testing.T) {
	srv, _ := newTestServer(t)
	h := srv.Handler()

	it1 := uploadFileItem(t, h, "general", "song.xrns", []byte("xrns-1"), "first")
	it2 := uploadFileItem(t, h, "general", "loop.wav", []byte("wav-2"), "second")
	it3 := uploadFileItem(t, h, "general", "mix.als", []byte("als-3"), "third")

	// Backdate items directly in SQLite to test date filtering cleanly.
	dbSQL, err := sql.Open("sqlite", srv.cfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	defer dbSQL.Close()
	if _, err := dbSQL.Exec(`UPDATE items SET created_at = ? WHERE id = ?`, time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC).Format(time.RFC3339Nano), it1.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := dbSQL.Exec(`UPDATE items SET created_at = ? WHERE id = ?`, time.Date(2026, 6, 15, 15, 0, 0, 0, time.UTC).Format(time.RFC3339Nano), it2.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := dbSQL.Exec(`UPDATE items SET created_at = ? WHERE id = ?`, time.Date(2026, 7, 20, 18, 0, 0, 0, time.UTC).Format(time.RFC3339Nano), it3.ID); err != nil {
		t.Fatal(err)
	}

	list := func(path string) []model.Item {
		t.Helper()
		rec := doReq(h, http.MethodGet, path, nil, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s: %d %s", path, rec.Code, rec.Body.String())
		}
		var out []model.Item
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	if got := list("/api/v1/items?ext=xrns"); len(got) != 1 || got[0].ID != it1.ID {
		t.Fatalf("?ext=xrns got %d items, want only %s", len(got), it1.ID)
	}
	if got := list("/api/v1/channels/general/items?ext=xrns,wav"); len(got) != 2 {
		t.Fatalf("?ext=xrns,wav got %d items, want 2", len(got))
	}
	if got := list("/api/v1/items?date=2026-06-15"); len(got) != 1 || got[0].ID != it2.ID {
		t.Fatalf("?date=2026-06-15 got %d items, want only %s", len(got), it2.ID)
	}
	if got := list("/api/v1/channels/general/items?after=2026-06-01&before=2026-07-01"); len(got) != 1 || got[0].ID != it2.ID {
		t.Fatalf("?after=&before= got %d items, want only %s", len(got), it2.ID)
	}
	// Backwards-compatible ULID pagination via ?before=<item_id>
	if got := list("/api/v1/items?before=" + it3.ID); len(got) != 2 || got[0].ID != it2.ID || got[1].ID != it1.ID {
		t.Fatalf("ULID ?before=%s returned unexpected items: %+v", it3.ID, got)
	}
}

func TestExtIconCacheEndpoints(t *testing.T) {
	srv, _ := newTestServer(t)
	h := srv.Handler()

	readOnlyTok := createTokenForTest(t, h, "ro", []string{"channels:read"})
	pngData := makeTestPNG(t, 32, 32)

	// 1. Uncached GET -> 404
	if rec := doReq(h, http.MethodGet, "/api/v1/ext-icons/xrns", nil, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("uncached GET = %d, want 404", rec.Code)
	}

	// 2. Invalid extension names -> 400
	for _, bad := range []string{"bad!ext", "a_b", ".xrns", "waytoolongextension123"} {
		if rec := doReq(h, http.MethodPut, "/api/v1/ext-icons/"+bad, bytes.NewReader(pngData), map[string]string{
			"Content-Type": "image/png",
		}); rec.Code != http.StatusBadRequest {
			t.Fatalf("PUT invalid ext %q = %d, want 400", bad, rec.Code)
		}
		if rec := doReq(h, http.MethodGet, "/api/v1/ext-icons/"+bad, nil, nil); rec.Code != http.StatusBadRequest {
			t.Fatalf("GET invalid ext %q = %d, want 400", bad, rec.Code)
		}
	}

	// 3. Non-PNG body -> 400; wrong Content-Type -> 400; >64KB -> 413; read-only token -> 403
	if rec := doReq(h, http.MethodPut, "/api/v1/ext-icons/xrns", bytes.NewReader([]byte("not-a-png")), map[string]string{
		"Content-Type": "image/png",
	}); rec.Code != http.StatusBadRequest {
		t.Fatalf("PUT non-PNG = %d, want 400", rec.Code)
	}
	if rec := doReq(h, http.MethodPut, "/api/v1/ext-icons/xrns", bytes.NewReader(pngData), map[string]string{
		"Content-Type": "text/html",
	}); rec.Code != http.StatusBadRequest {
		t.Fatalf("PUT wrong content-type = %d, want 400", rec.Code)
	}
	oversize := append([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}, make([]byte, maxExtIconBytes)...)
	if rec := doReq(h, http.MethodPut, "/api/v1/ext-icons/xrns", bytes.NewReader(oversize), map[string]string{
		"Content-Type": "image/png",
	}); rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("PUT >64KB = %d, want 413", rec.Code)
	}
	if rec := doReq(h, http.MethodPut, "/api/v1/ext-icons/xrns", bytes.NewReader(pngData), map[string]string{
		"Content-Type":  "image/png",
		"Authorization": "Bearer " + readOnlyTok,
	}); rec.Code != http.StatusForbidden {
		t.Fatalf("PUT read-only token = %d, want 403", rec.Code)
	}

	// 4. Valid PUT (uppercase normalized) -> 204, then GET -> 200 with cache/security headers & exact bytes
	if rec := doReq(h, http.MethodPut, "/api/v1/ext-icons/XRNS", bytes.NewReader(pngData), map[string]string{
		"Content-Type": "image/png",
	}); rec.Code != http.StatusNoContent {
		t.Fatalf("PUT valid PNG = %d %s, want 204", rec.Code, rec.Body.String())
	}

	getRec := doReq(h, http.MethodGet, "/api/v1/ext-icons/xrns", nil, map[string]string{
		"Authorization": "Bearer " + readOnlyTok,
	})
	if getRec.Code != http.StatusOK {
		t.Fatalf("GET cached icon = %d %s, want 200", getRec.Code, getRec.Body.String())
	}
	if ct := getRec.Header().Get("Content-Type"); ct != "image/png" {
		t.Fatalf("Content-Type = %q, want image/png", ct)
	}
	if nosniff := getRec.Header().Get("X-Content-Type-Options"); nosniff != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q, want nosniff", nosniff)
	}
	if cc := getRec.Header().Get("Cache-Control"); cc != "public, max-age=604800" {
		t.Fatalf("Cache-Control = %q, want public, max-age=604800", cc)
	}
	if !bytes.Equal(getRec.Body.Bytes(), pngData) {
		t.Fatalf("cached PNG bytes mismatch: got %d bytes, want %d bytes", getRec.Body.Len(), len(pngData))
	}
}

func TestExtIconLegacyWritesCannotReplaceRegisteredIcons(t *testing.T) {
	srv, _ := newTestServer(t)
	h := srv.Handler()
	const url = "/api/v1/ext-icons/als"
	legacy := makeTestPNG(t, 32, 32)
	registered := makeTestPNG(t, 64, 64)
	put := func(data []byte, source string, status int) {
		t.Helper()
		rec := doReq(h, http.MethodPut, url, bytes.NewReader(data), map[string]string{
			"Content-Type": "image/png", "X-Wzyrm-Icon-Source": source,
		})
		if rec.Code != status {
			t.Fatalf("PUT source %q got %d, want %d", source, rec.Code, status)
		}
	}
	put(legacy, "", http.StatusNoContent)
	put(registered, "registered", http.StatusNoContent)
	put(legacy, "", http.StatusNoContent)
	put(legacy[:16], "registered", http.StatusBadRequest)
	put(makeTestPNG(t, 513, 1), "registered", http.StatusBadRequest)
	got := doReq(h, http.MethodGet, url, nil, nil)
	if got.Code != http.StatusOK || !bytes.Equal(got.Body.Bytes(), registered) {
		t.Fatal("registered icon was lost after a legacy or invalid upload")
	}
}
