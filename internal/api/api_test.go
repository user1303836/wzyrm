package api

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/user1303836/wzyrm/internal/config"
	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/events"
	"github.com/user1303836/wzyrm/internal/media"
	"github.com/user1303836/wzyrm/internal/model"
	"github.com/user1303836/wzyrm/internal/plugins"
	"github.com/user1303836/wzyrm/internal/storage"
	"github.com/user1303836/wzyrm/internal/unfurl"
)

func newTestServer(t *testing.T) (*Server, *db.DB) {
	t.Helper()
	tmp := t.TempDir()
	cfg := config.Default()
	cfg.DataDir = tmp
	cfg.Media.EnableProcessing = false
	cfg.Media.EnableUnfurl = false
	cfg.Normalize()

	database, err := db.Open(cfg.DBPath())
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	storeMgr, err := storage.NewManager(cfg)
	if err != nil {
		t.Fatalf("storage.NewManager: %v", err)
	}
	bus := events.NewBus()
	mediaProc := media.NewProcessor(cfg, database, storeMgr, bus)
	unfurlW := unfurl.NewWorker(false, database, storeMgr, bus)
	pluginMgr := plugins.NewManager(cfg.PluginsDir(), bus)

	srv := NewServer(cfg, database, storeMgr, bus, mediaProc, unfurlW, pluginMgr, nil)
	return srv, database
}

func doReq(h http.Handler, method, target string, body io.Reader, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, body)
	req.RemoteAddr = "127.0.0.1:55555"
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestAPIChunkedUploadRangeStreamingSearchAndScopes(t *testing.T) {
	srv, _ := newTestServer(t)
	h := srv.Handler()

	// 1. Bootstrap with Tailscale-User-Login header
	rec := doReq(h, http.MethodGet, "/api/v1/bootstrap", nil, map[string]string{
		"Tailscale-User-Login": "kaoru@ts.net",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("bootstrap status %d: %s", rec.Code, rec.Body.String())
	}
	var boot struct {
		Channels   []model.Channel  `json:"channels"`
		ServerInfo model.ServerInfo `json:"server_info"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &boot); err != nil {
		t.Fatalf("decode bootstrap: %v", err)
	}
	if boot.ServerInfo.ActorID != "kaoru@ts.net" {
		t.Fatalf("expected actor kaoru@ts.net, got %q", boot.ServerInfo.ActorID)
	}

	// 2. Resumable chunked upload (2 chunks -> complete -> attach to item in #audio)
	payload := []byte("0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ")
	createUp := doReq(h, http.MethodPost, "/api/v1/uploads", bytes.NewBufferString(`{"filename":"synth_lead.wav","mime_type":"audio/wav","total_size":62}`), map[string]string{
		"Content-Type": "application/json",
	})
	if createUp.Code != http.StatusCreated {
		t.Fatalf("create upload %d: %s", createUp.Code, createUp.Body.String())
	}
	var sess model.UploadSession
	_ = json.Unmarshal(createUp.Body.Bytes(), &sess)

	c1 := doReq(h, http.MethodPatch, "/api/v1/uploads/"+sess.ID, bytes.NewReader(payload[:20]), map[string]string{
		"X-Upload-Offset": "0",
	})
	if c1.Code != http.StatusOK {
		t.Fatalf("chunk 1 %d: %s", c1.Code, c1.Body.String())
	}
	c2 := doReq(h, http.MethodPatch, "/api/v1/uploads/"+sess.ID, bytes.NewReader(payload[20:]), map[string]string{
		"X-Upload-Offset": "20",
	})
	if c2.Code != http.StatusOK {
		t.Fatalf("chunk 2 %d: %s", c2.Code, c2.Body.String())
	}
	comp := doReq(h, http.MethodPost, "/api/v1/uploads/"+sess.ID+"/complete", nil, nil)
	if comp.Code != http.StatusOK {
		t.Fatalf("complete upload %d: %s", comp.Code, comp.Body.String())
	}

	// Create item attaching the completed upload
	itemBody, _ := json.Marshal(map[string]any{
		"body":          "acid synth bounce #dsp #tacos",
		"source_device": "mac-mini",
		"upload_ids":    []string{sess.ID},
	})
	postRec := doReq(h, http.MethodPost, "/api/v1/channels/audio/items", bytes.NewReader(itemBody), map[string]string{
		"Content-Type": "application/json",
	})
	if postRec.Code != http.StatusCreated {
		t.Fatalf("create item %d: %s", postRec.Code, postRec.Body.String())
	}
	var created model.Item
	_ = json.Unmarshal(postRec.Body.Bytes(), &created)
	if len(created.Attachments) != 1 || created.Attachments[0].Kind != "audio" {
		t.Fatalf("expected 1 audio attachment, got %+v", created.Attachments)
	}

	// 3. Verify HTTP Range streaming (206 Partial Content)
	rangeRec := doReq(h, http.MethodGet, created.Attachments[0].ContentURL, nil, map[string]string{
		"Range": "bytes=10-19",
	})
	if rangeRec.Code != http.StatusPartialContent {
		t.Fatalf("expected 206 Partial Content, got %d", rangeRec.Code)
	}
	if rangeRec.Body.String() != "abcdefghij" {
		t.Fatalf("expected range body 'abcdefghij', got %q", rangeRec.Body.String())
	}

	// 4. Verify structured search finds it
	searchRec := doReq(h, http.MethodGet, "/api/v1/search?q=synth+type:audio+in:audio+%23tacos", nil, nil)
	if searchRec.Code != http.StatusOK {
		t.Fatalf("search %d: %s", searchRec.Code, searchRec.Body.String())
	}
	var sr struct {
		Results []model.Item `json:"results"`
	}
	_ = json.Unmarshal(searchRec.Body.Bytes(), &sr)
	if len(sr.Results) != 1 || sr.Results[0].ID != created.ID {
		t.Fatalf("expected 1 search result matching created item, got %d", len(sr.Results))
	}

	// 5. Verify scoped API token enforcement (Hermes can write to #notes but NOT #audio)
	tokRec := doReq(h, http.MethodPost, "/api/v1/tokens", bytes.NewBufferString(`{"name":"hermes","scopes":["channels:read","search:read","items:write:notes"]}`), map[string]string{
		"Content-Type": "application/json",
	})
	if tokRec.Code != http.StatusCreated {
		t.Fatalf("create token %d: %s", tokRec.Code, tokRec.Body.String())
	}
	var tokResp struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(tokRec.Body.Bytes(), &tokResp)

	// Allowed: write to #notes with ref to #audio item
	refBody, _ := json.Marshal(map[string]any{
		"body":         "Found your taco synth clip",
		"author_kind":  "agent",
		"author_name":  "hermes",
		"ref_item_ids": []string{created.ID},
	})
	okWrite := doReq(h, http.MethodPost, "/api/v1/channels/notes/items", bytes.NewReader(refBody), map[string]string{
		"Content-Type":  "application/json",
		"Authorization": "Bearer " + tokResp.Token,
	})
	if okWrite.Code != http.StatusCreated {
		t.Fatalf("expected hermes write to #notes 201, got %d: %s", okWrite.Code, okWrite.Body.String())
	}

	// Forbidden: write to #audio
	deniedWrite := doReq(h, http.MethodPost, "/api/v1/channels/audio/items", bytes.NewBufferString(`{"body":"nope"}`), map[string]string{
		"Content-Type":  "application/json",
		"Authorization": "Bearer " + tokResp.Token,
	})
	if deniedWrite.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for out-of-scope channel, got %d", deniedWrite.Code)
	}

	// 6. Verify Android PWA Web Share Target (/share-target)
	var mp bytes.Buffer
	mw := multipart.NewWriter(&mp)
	_ = mw.WriteField("title", "Cool Synth")
	_ = mw.WriteField("url", "https://example.com/synth")
	fw, _ := mw.CreateFormFile("files", "clip.png")
	_, _ = fw.Write([]byte("fake-png-bytes"))
	mw.Close()

	shareRec := doReq(h, http.MethodPost, "/share-target", &mp, map[string]string{
		"Content-Type": mw.FormDataContentType(),
	})
	if shareRec.Code != http.StatusSeeOther {
		t.Fatalf("expected 303 redirect from /share-target, got %d", shareRec.Code)
	}
}
