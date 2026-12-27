package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/user1303836/wzyrm/internal/config"
	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/discovery"
	"github.com/user1303836/wzyrm/internal/events"
	"github.com/user1303836/wzyrm/internal/media"
	"github.com/user1303836/wzyrm/internal/model"
	"github.com/user1303836/wzyrm/internal/plugins"
	"github.com/user1303836/wzyrm/internal/storage"
	"github.com/user1303836/wzyrm/internal/unfurl"
)

func newTestServer(t testing.TB) (*Server, *db.DB) {
	t.Helper()
	return newTestServerAt(t, t.TempDir())
}

func newTestServerAt(t testing.TB, tmp string) (*Server, *db.DB) {
	t.Helper()
	return newTestServerWithSymlink(t, tmp, nil)
}

func newTestServerWithSymlink(t testing.TB, tmp string, symlink func(string, string) error) (*Server, *db.DB) {
	t.Helper()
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

	storeMgr, err := storage.NewManagerWithViewSymlink(cfg, symlink)
	if err != nil {
		t.Fatalf("storage.NewManager: %v", err)
	}
	bus := events.NewBus()
	mediaProc := media.NewProcessor(cfg, database, storeMgr, bus)
	unfurlW := unfurl.NewWorker(false, database, storeMgr, bus)
	pluginMgr := plugins.NewManager(cfg.PluginsDir(), bus)

	srv := NewServer(cfg, database, storeMgr, bus, mediaProc, unfurlW, pluginMgr, nil)
	srv.SetTailscaleProbe(func(context.Context) model.TailscaleStatus { return model.TailscaleStatus{} })
	srv.tailscaleDiscoverFn = func(context.Context, string) []discovery.DiscoveredHub { return nil }
	return srv, database
}

func doReq(h http.Handler, method, target string, body io.Reader, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, body)
	req.RemoteAddr = "127.0.0.1:55555"
	if !req.URL.IsAbs() {
		req.Host = "127.0.0.1:7433"
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestSearchNewestBeforeLimit(t *testing.T) {
	srv, database := newTestServer(t)
	h := srv.Handler()
	ch, err := database.GetChannel(t.Context(), "general")
	if err != nil {
		t.Fatal(err)
	}
	bodies := []string{"wave wave wave", "wave field", "wave at the far end of the bay", "unrelated"}
	for _, body := range bodies {
		if _, _, err := database.CreateItem(t.Context(), db.CreateItemInput{ChannelID: ch.ID, Body: body}); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ query, want string }{
		{"q=wave", bodies[0]},
		{"q=wave&sort=newest", bodies[2]},
		{"q=wave+in:general&sort=newest&offset=2", bodies[0]},
	} {
		rec := doReq(h, http.MethodGet, "/api/v1/search?limit=1&"+tc.query, nil, nil)
		var page struct{ Results []model.Item }
		if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
			t.Fatal(err)
		}
		if len(page.Results) != 1 || page.Results[0].Body != tc.want {
			t.Errorf("%s: got %s, want %q", tc.query, rec.Body.String(), tc.want)
		}
	}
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

func TestAPIPinMetadataPrefsAndStatus(t *testing.T) {
	srv, _ := newTestServer(t)
	srv.SetTailscaleProbe(func(ctx context.Context) model.TailscaleStatus {
		return model.TailscaleStatus{
			Mode:        "serve",
			Installed:   true,
			Connected:   true,
			DNSName:     "mac-mini.tail6fb64f.ts.net",
			TailnetName: "user@example.com",
			ServeActive: true,
			ServeURL:    "https://mac-mini.tail6fb64f.ts.net",
		}
	})
	h := srv.Handler()

	// 1. Initial GET /api/v1/prefs returns empty JSON object {}
	prefsRec := doReq(h, http.MethodGet, "/api/v1/prefs", nil, nil)
	if prefsRec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/prefs %d: %s", prefsRec.Code, prefsRec.Body.String())
	}
	var prefs map[string]any
	if err := json.Unmarshal(prefsRec.Body.Bytes(), &prefs); err != nil || prefs == nil || len(prefs) != 0 {
		t.Fatalf("expected empty JSON object, got %q (err=%v)", prefsRec.Body.String(), err)
	}

	// Subscribe to bus to confirm prefs.updated event fires on PUT /api/v1/prefs
	sub := srv.bus.Subscribe(nil, 16)
	defer srv.bus.Unsubscribe(sub)

	// 2. PUT /api/v1/prefs sets theme, hotkeys, onboarding_complete, and auto_download_x_media
	putRec := doReq(h, http.MethodPut, "/api/v1/prefs",
		bytes.NewBufferString(`{"theme":"light","onboarding_complete":true,"hotkeys":{"quick_find":"Mod+K"},"auto_download_x_media":false}`),
		map[string]string{"Content-Type": "application/json"})
	if putRec.Code != http.StatusOK {
		t.Fatalf("PUT /api/v1/prefs %d: %s", putRec.Code, putRec.Body.String())
	}
	var merged map[string]any
	_ = json.Unmarshal(putRec.Body.Bytes(), &merged)
	if merged["theme"] != "light" || merged["onboarding_complete"] != true || merged["auto_download_x_media"] != false {
		t.Fatalf("unexpected merged prefs: %#v", merged)
	}

	select {
	case ev := <-sub.C:
		if ev.Type != "prefs.updated" {
			t.Fatalf("expected prefs.updated event, got %+v", ev)
		}
	default:
		t.Fatalf("expected prefs.updated event published on bus")
	}

	// Partial PUT merges without clobbering hotkeys
	putRec2 := doReq(h, http.MethodPut, "/api/v1/prefs",
		bytes.NewBufferString(`{"theme":"dark"}`),
		map[string]string{"Content-Type": "application/json"})
	if putRec2.Code != http.StatusOK {
		t.Fatalf("PUT /api/v1/prefs 2 %d: %s", putRec2.Code, putRec2.Body.String())
	}
	var merged2 map[string]any
	_ = json.Unmarshal(putRec2.Body.Bytes(), &merged2)
	if merged2["theme"] != "dark" || merged2["hotkeys"] == nil {
		t.Fatalf("expected merged prefs preserving hotkeys, got %#v", merged2)
	}

	// Read-only token cannot PUT /api/v1/prefs
	roTokRec := doReq(h, http.MethodPost, "/api/v1/tokens",
		bytes.NewBufferString(`{"name":"reader","scopes":["channels:read"]}`),
		map[string]string{"Content-Type": "application/json"})
	var roTok struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(roTokRec.Body.Bytes(), &roTok)
	deniedPrefs := doReq(h, http.MethodPut, "/api/v1/prefs",
		bytes.NewBufferString(`{"theme":"light"}`),
		map[string]string{"Content-Type": "application/json", "Authorization": "Bearer " + roTok.Token})
	if deniedPrefs.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for read-only token on PUT /api/v1/prefs, got %d", deniedPrefs.Code)
	}

	// 3. Pin metadata persistence + channel pinned_count + lens=pinned ordering
	p1 := doReq(h, http.MethodPost, "/api/v1/channels/general/items",
		bytes.NewBufferString(`{"body":"older item"}`),
		map[string]string{"Content-Type": "application/json"})
	var it1 model.Item
	_ = json.Unmarshal(p1.Body.Bytes(), &it1)

	p2 := doReq(h, http.MethodPost, "/api/v1/channels/general/items",
		bytes.NewBufferString(`{"body":"newer item"}`),
		map[string]string{"Content-Type": "application/json"})
	var it2 model.Item
	_ = json.Unmarshal(p2.Body.Bytes(), &it2)

	// Pin it2 first, then it1 second (so it1 has newer pinned_at)
	pin2Rec := doReq(h, http.MethodPatch, "/api/v1/items/"+it2.ID,
		bytes.NewBufferString(`{"pinned":true}`),
		map[string]string{"Content-Type": "application/json", "Tailscale-User-Login": "alice@ts.net"})
	if pin2Rec.Code != http.StatusOK {
		t.Fatalf("pin it2 %d: %s", pin2Rec.Code, pin2Rec.Body.String())
	}
	var it2Pinned model.Item
	_ = json.Unmarshal(pin2Rec.Body.Bytes(), &it2Pinned)
	if !it2Pinned.Pinned || it2Pinned.PinnedAt == nil || it2Pinned.PinnedBy != "alice@ts.net" {
		t.Fatalf("expected pinned_at & pinned_by='alice@ts.net', got %+v", it2Pinned)
	}

	time.Sleep(5 * time.Millisecond)
	pin1Rec := doReq(h, http.MethodPatch, "/api/v1/items/"+it1.ID,
		bytes.NewBufferString(`{"pinned":true}`),
		map[string]string{"Content-Type": "application/json", "Tailscale-User-Login": "bob@ts.net"})
	if pin1Rec.Code != http.StatusOK {
		t.Fatalf("pin it1 %d: %s", pin1Rec.Code, pin1Rec.Body.String())
	}

	// Channel pinned_count == 2
	chRec := doReq(h, http.MethodGet, "/api/v1/channels/general", nil, nil)
	var ch model.Channel
	_ = json.Unmarshal(chRec.Body.Bytes(), &ch)
	if ch.PinnedCount != 2 {
		t.Fatalf("expected general pinned_count=2, got %d", ch.PinnedCount)
	}

	// lens=pinned returns [it1, it2] (newest pinned_at first)
	pinnedListRec := doReq(h, http.MethodGet, "/api/v1/channels/general/items?lens=pinned", nil, nil)
	var pinnedItems []model.Item
	_ = json.Unmarshal(pinnedListRec.Body.Bytes(), &pinnedItems)
	if len(pinnedItems) != 2 || pinnedItems[0].ID != it1.ID || pinnedItems[1].ID != it2.ID {
		t.Fatalf("expected pinned order [it1, it2], got %+v", pinnedItems)
	}

	// Unpin it1 -> pinned_at cleared, pinned_count == 1
	unpin1 := doReq(h, http.MethodPatch, "/api/v1/items/"+it1.ID,
		bytes.NewBufferString(`{"pinned":false}`),
		map[string]string{"Content-Type": "application/json"})
	var it1Unpinned model.Item
	_ = json.Unmarshal(unpin1.Body.Bytes(), &it1Unpinned)
	if it1Unpinned.Pinned || it1Unpinned.PinnedAt != nil || it1Unpinned.PinnedBy != "" {
		t.Fatalf("expected cleared pin metadata, got %+v", it1Unpinned)
	}

	// Upload a small file so storage stats report total_blobs == 1
	var mp bytes.Buffer
	mw := multipart.NewWriter(&mp)
	fw, _ := mw.CreateFormFile("files", "note.txt")
	_, _ = fw.Write([]byte("hello blob stats"))
	mw.Close()
	upRec := doReq(h, http.MethodPost, "/api/v1/channels/general/items", &mp, map[string]string{
		"Content-Type": mw.FormDataContentType(),
	})
	if upRec.Code != http.StatusCreated {
		t.Fatalf("multipart post %d: %s", upRec.Code, upRec.Body.String())
	}

	// 4. Verify GET /api/v1/status shape & live counts
	stRec := doReq(h, http.MethodGet, "/api/v1/status", nil, nil)
	if stRec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/status %d: %s", stRec.Code, stRec.Body.String())
	}
	var st model.SystemStatus
	if err := json.Unmarshal(stRec.Body.Bytes(), &st); err != nil {
		t.Fatalf("decode status: %v", err)
	}
	if !st.Tailscale.Connected || !st.Tailscale.ServeActive || st.Tailscale.ServeURL != "https://mac-mini.tail6fb64f.ts.net" {
		t.Fatalf("unexpected tailscale status: %+v", st.Tailscale)
	}
	if st.Storage.Backend != "local" || st.Storage.TotalBlobs != 1 || st.Storage.TotalBytes != int64(len("hello blob stats")) {
		t.Fatalf("unexpected storage status: %+v", st.Storage)
	}
	if st.Hub.Version != Version || st.Hub.ItemCount != 3 || st.Hub.PinnedCount != 1 || st.Hub.ChannelCount < 5 {
		t.Fatalf("unexpected hub status: %+v", st.Hub)
	}
	if st.Hub.HostName == "" || st.Hub.HostName != hubDisplayName() {
		t.Fatalf("hub host does not match pairing name: %q", st.Hub.HostName)
	}
	if st.Hub.AutoDownloadXMedia != false {
		t.Fatalf("expected hub.auto_download_x_media=false from user_prefs override, got true")
	}

	// 5. Verify GET /api/v1/bootstrap includes prefs, status, and server_info fields
	bootRec := doReq(h, http.MethodGet, "/api/v1/bootstrap", nil, nil)
	if bootRec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/bootstrap %d: %s", bootRec.Code, bootRec.Body.String())
	}
	var boot model.WorkspaceBootstrap
	if err := json.Unmarshal(bootRec.Body.Bytes(), &boot); err != nil {
		t.Fatalf("decode bootstrap: %v", err)
	}
	if boot.Prefs["theme"] != "dark" {
		t.Fatalf("expected bootstrap.prefs.theme='dark', got %#v", boot.Prefs)
	}
	if boot.Status == nil || boot.Status.Hub.PinnedCount != 1 || !boot.Status.Tailscale.ServeActive {
		t.Fatalf("unexpected bootstrap.status: %+v", boot.Status)
	}
	if boot.ServerInfo.AutoDownloadXMedia != false {
		t.Fatalf("expected bootstrap.server_info.auto_download_x_media=false")
	}
}
