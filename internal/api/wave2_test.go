package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/user1303836/wzyrm/internal/autotag"
	"github.com/user1303836/wzyrm/internal/config"
	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/events"
	"github.com/user1303836/wzyrm/internal/media"
	"github.com/user1303836/wzyrm/internal/model"
	"github.com/user1303836/wzyrm/internal/plugins"
	"github.com/user1303836/wzyrm/internal/storage"
	"github.com/user1303836/wzyrm/internal/tools"
	"github.com/user1303836/wzyrm/internal/unfurl"
	"github.com/user1303836/wzyrm/internal/xdl"
)

func TestSavedViewStateRoundTrip(t *testing.T) {
	srv, _ := newTestServer(t)
	h := srv.Handler()
	sub := srv.bus.Subscribe(nil, 8)
	defer srv.bus.Unsubscribe(sub)
	request := func(method, path, body string, code int, dst any) {
		t.Helper()
		rec := doReq(h, method, "/api/v1/"+path, strings.NewReader(body), map[string]string{"Content-Type": "application/json"})
		if rec.Code != code {
			t.Fatalf("%s %s: %d %s", method, path, rec.Code, rec.Body)
		}
		if dst != nil {
			if err := json.Unmarshal(rec.Body.Bytes(), dst); err != nil {
				t.Fatal(err)
			}
		}
	}

	var created model.SavedView
	request("POST", "views", `{"name":"Studies","query":"in:#general","view_state":{
		"view_mode":"grid","type_filter":"image","date_filter":{"mode":"range","from":"2026-02-01","to":"2026-02-07","preset":"7d"},
		"sort":"oldest","grid_density":"compact","contact_layout":"justified","contact_spacing":"tight",
		"tile_size":240,"group_by_date":false,"stack_duplicates":true,"files_sort":{"key":"name","dir":"asc"}}}`, 201, &created)
	want := &model.SavedViewState{
		ViewMode: "grid", TypeFilter: "image", Sort: "oldest", GridDensity: "compact",
		ContactLayout: "justified", ContactSpacing: "tight", TileSize: new(240),
		GroupByDate: new(false), StackDuplicates: new(true), FilesSort: &model.ViewFileSort{Key: "name", Dir: "asc"},
		DateFilter: &model.ViewDateFilter{Mode: "range", From: "2026-02-01", To: "2026-02-07", Preset: "7d"},
	}
	check := func(view model.SavedView) {
		t.Helper()
		if view.ID == "" || view.ID != created.ID || !reflect.DeepEqual(view.ViewState, want) {
			t.Fatalf("view %s: state %+v, want %+v", view.ID, view.ViewState, want)
		}
	}
	check(created)
	select {
	case ev := <-sub.C:
		views, ok := ev.Payload.([]model.SavedView)
		if ev.Type != "views.updated" || !ok || len(views) != 1 {
			t.Fatalf("unexpected event %+v", ev)
		}
		check(views[0])
	default:
		t.Fatal("missing views.updated")
	}

	path := "views/" + created.ID
	var renamed model.SavedView
	request("PATCH", path, `{"name":"Renamed","query":"tag:study"}`, 200, &renamed)
	check(renamed)
	old, err := json.Marshal(created)
	if err != nil {
		t.Fatal(err)
	}
	request("DELETE", path+"/if-current", string(old), 409, nil)
	request("DELETE", path+"/if-current", "{}", 400, nil)
	var boot model.WorkspaceBootstrap
	request("GET", "bootstrap", "", 200, &boot)
	if len(boot.Views) != 1 || boot.Views[0].Name != "Renamed" || boot.Views[0].Query != "tag:study" {
		t.Fatalf("unexpected bootstrap views: %+v", boot.Views)
	}
	check(boot.Views[0])

	var list model.SavedView
	request("PATCH", path, `{"view_state":{"view_mode":"list","sort":"newest","contact_layout":"square",
		"contact_spacing":"comfortable","tile_size":110,"group_by_date":true,"stack_duplicates":false,
		"files_filter":{"filename":"rocket","extension":"txt"},"files_sort":{"key":"size","dir":"desc"}}}`, 200, &list)
	want = &model.SavedViewState{
		ViewMode: "list", Sort: "newest", ContactLayout: "square", ContactSpacing: "comfortable", TileSize: new(110),
		FilesFilter: &model.ViewFileFilter{Filename: "rocket", Extension: new("txt")},
		GroupByDate: new(true), StackDuplicates: new(false), FilesSort: &model.ViewFileSort{Key: "size", Dir: "desc"},
	}
	check(list)
	stale, _ := json.Marshal(renamed)
	request("DELETE", path+"/if-current", string(stale), 409, nil)
	var noExt model.SavedView
	request("PATCH", path, `{"view_state":{"view_mode":"list","files_filter":{"extension":""}}}`, 200, &noExt)
	want = &model.SavedViewState{ViewMode: "list", FilesFilter: &model.ViewFileFilter{Extension: new("")}}
	check(noExt)

	var updated model.SavedView
	request("PATCH", path, `{"view_state":{"view_mode":"stream","sort":"relevance","date_filter":{"mode":"before","to":"2026-03-01"}}}`, 200, &updated)
	want = &model.SavedViewState{ViewMode: "stream", Sort: "relevance", DateFilter: &model.ViewDateFilter{Mode: "before", To: "2026-03-01"}}
	check(updated)
	for _, invalid := range []string{
		`{"view_mode":"free"}`, `{"type_filter":"other"}`, `{"sort":"random"}`, `{"grid_density":"giant"}`,
		`{"contact_layout":"masonry"}`, `{"contact_spacing":"roomy"}`, `{"group_by_date":1}`, `{"stack_duplicates":"true"}`,
		`{"tile_size":0}`, `{"tile_size":109}`, `{"tile_size":341}`, `{"tile_size":240.5}`,
		`{"files_sort":{}}`, `{"files_sort":{"key":"date","dir":"asc"}}`, `{"files_sort":{"key":"kind","dir":"up"}}`,
		`{"date_filter":{"mode":"exact","from":"2026-02-29"}}`,
		`{"date_filter":{"mode":"range","from":"2026-04-02","to":"2026-04-01"}}`,
	} {
		request("POST", "views", `{"name":"Invalid","query":"test","view_state":`+invalid+`}`, 400, nil)
		request("PATCH", path, `{"name":"Invalid","view_state":`+invalid+`}`, 400, nil)
	}
	var views []model.SavedView
	request("GET", "views", "", 200, &views)
	if len(views) != 1 || views[0].Name != "Renamed" {
		t.Fatalf("invalid update changed views: %+v", views)
	}
	check(views[0])
	request("PATCH", "views/missing", `{"view_state":{"sort":"newest"}}`, 404, nil)
	var reset model.SavedView
	request("PATCH", path, `{"view_state":{}}`, 200, &reset)
	want = &model.SavedViewState{}
	check(reset)
}

func TestSavedViewStateLegacyDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	conn, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = conn.Exec(`
		CREATE TABLE saved_views (id TEXT PRIMARY KEY, name TEXT NOT NULL, icon TEXT NOT NULL DEFAULT '',
			query TEXT NOT NULL, position INTEGER NOT NULL DEFAULT 0, created_at TEXT NOT NULL);
		INSERT INTO saved_views VALUES ('old', 'Older', 'audio', 'type:audio', 7, '2025-03-01T00:00:00Z');
	`)
	conn.Close()
	if err != nil {
		t.Fatal(err)
	}
	state := &model.SavedViewState{ViewMode: "grid", Sort: "newest", GridDensity: "large"}
	for pass := 0; pass < 2; pass++ {
		d, err := db.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		views, err := d.ListSavedViews(t.Context())
		if err != nil || len(views) != 1 || views[0].ID != "old" || views[0].Position != 7 || views[0].Query != "type:audio" || views[0].Icon != "audio" {
			t.Fatalf("pass %d: views %+v, %v", pass, views, err)
		}
		if pass == 0 {
			if views[0].ViewState != nil {
				t.Fatal("legacy views must retain the old defaults")
			}
			if _, _, err := d.UpdateSavedView(t.Context(), "old", db.UpdateSavedViewInput{ViewState: state}, "test"); err != nil {
				t.Fatal(err)
			}
		} else if !reflect.DeepEqual(views[0].ViewState, state) {
			t.Fatalf("state lost after reopening: %+v", views[0])
		} else if _, err := d.DeleteSavedView(t.Context(), "old", "test"); err != nil {
			t.Fatal(err)
		}
		if err := d.Close(); err != nil {
			t.Fatal(err)
		}
	}
	conn, err = sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	var count int
	if err := conn.QueryRow("SELECT COUNT(*) FROM saved_view_states").Scan(&count); err != nil || count != 0 {
		t.Fatalf("deleted view left state behind: %d, %v", count, err)
	}
}

func TestRoutingRulesRequireAnEffectiveConditionAndAction(t *testing.T) {
	srv, _ := newTestServer(t)
	h := srv.Handler()
	request := func(method, path, body string, want int) []byte {
		t.Helper()
		rec := doReq(h, method, "/api/v1/rules"+path, strings.NewReader(body), map[string]string{"Content-Type": "application/json"})
		if rec.Code != want {
			t.Errorf("%s %s: got %d, want %d: %s", method, body, rec.Code, want, rec.Body.String())
		}
		return rec.Body.Bytes()
	}
	request("POST", "", `{"name":"No condition","action_channel_slug":"audio"}`, 400)
	request("POST", "", `{"name":"No action","match_kind":"audio","action_add_tags":[]}`, 400)
	var rule model.RoutingRule
	if err := json.Unmarshal(request("POST", "", `{"name":"Loops","match_ext":"wav","action_add_tags":["sample"]}`, 201), &rule); err != nil {
		t.Fatal(err)
	}
	request("PATCH", "/"+rule.ID, `{"match_ext":" "}`, 400)
	request("PATCH", "/"+rule.ID, `{"action_add_tags":[]}`, 400)
	var rules []model.RoutingRule
	if err := json.Unmarshal(request("GET", "", "", 200), &rules); err != nil || len(rules) != 1 ||
		rules[0].MatchExt != "wav" || !slices.Equal(rules[0].ActionAddTags, []string{"sample"}) {
		t.Fatalf("invalid change persisted: %+v %v", rules, err)
	}
}

func TestWave2ViewsRulesThemesAndStatus(t *testing.T) {
	srv, _ := newTestServer(t)
	srv.SetTailscaleProbe(func(ctx context.Context) model.TailscaleStatus {
		return model.TailscaleStatus{Mode: "serve"}
	})
	h := srv.Handler()

	sub := srv.bus.Subscribe(nil, 32)
	defer srv.bus.Unsubscribe(sub)

	// 1. Saved Views CRUD + views.updated event
	vCreate := doReq(h, http.MethodPost, "/api/v1/views",
		bytes.NewBufferString(`{"name":"Pinned Audio","icon":"audio","query":"type:audio pinned:true"}`),
		map[string]string{"Content-Type": "application/json"})
	if vCreate.Code != http.StatusCreated {
		t.Fatalf("POST /api/v1/views %d: %s", vCreate.Code, vCreate.Body.String())
	}
	var view model.SavedView
	_ = json.Unmarshal(vCreate.Body.Bytes(), &view)
	if view.ID == "" || view.Query != "type:audio pinned:true" {
		t.Fatalf("unexpected view: %+v", view)
	}

	vPatch := doReq(h, http.MethodPatch, "/api/v1/views/"+view.ID,
		bytes.NewBufferString(`{"name":"Top Audio"}`),
		map[string]string{"Content-Type": "application/json"})
	if vPatch.Code != http.StatusOK {
		t.Fatalf("PATCH /api/v1/views %d: %s", vPatch.Code, vPatch.Body.String())
	}

	// 2. Routing Rules CRUD + deterministic CreateItem re-routing & auto-tagging
	r1 := doReq(h, http.MethodPost, "/api/v1/rules",
		bytes.NewBufferString(`{"name":"Audio to #audio","priority":1,"match_channel":"_","match_kind":"audio","action_channel_slug":"audio","action_add_tags":["auto-audio"]}`),
		map[string]string{"Content-Type": "application/json"})
	if r1.Code != http.StatusCreated {
		t.Fatalf("POST /api/v1/rules 1 %d: %s", r1.Code, r1.Body.String())
	}
	r2 := doReq(h, http.MethodPost, "/api/v1/rules",
		bytes.NewBufferString(`{"name":"GitHub tag","priority":2,"match_domain":"github.com","action_add_tags":["dev"]}`),
		map[string]string{"Content-Type": "application/json"})
	if r2.Code != http.StatusCreated {
		t.Fatalf("POST /api/v1/rules 2 %d: %s", r2.Code, r2.Body.String())
	}

	// Drop an audio file into #_ -> should route automatically to #audio with #auto-audio and NO 14d scratchpad TTL
	var mp bytes.Buffer
	mw := multipart.NewWriter(&mp)
	fw, _ := mw.CreateFormFile("files", "kick_loop.wav")
	_, _ = fw.Write([]byte("fake-wav-data"))
	mw.Close()
	routedRec := doReq(h, http.MethodPost, "/api/v1/channels/_/items", &mp, map[string]string{
		"Content-Type": mw.FormDataContentType(),
	})
	if routedRec.Code != http.StatusCreated {
		t.Fatalf("routed item create %d: %s", routedRec.Code, routedRec.Body.String())
	}
	var routedItem model.Item
	_ = json.Unmarshal(routedRec.Body.Bytes(), &routedItem)
	if routedItem.ChannelSlug != "audio" {
		t.Fatalf("expected rule to route audio from #_ to #audio, got #%s", routedItem.ChannelSlug)
	}
	if routedItem.ExpiresAt != nil {
		t.Fatalf("expected routed #audio item to have no scratchpad TTL, got %v", routedItem.ExpiresAt)
	}
	hasAutoTag := false
	for _, tg := range routedItem.Tags {
		if tg.Name == "auto-audio" {
			hasAutoTag = true
		}
	}
	if !hasAutoTag {
		t.Fatalf("expected auto-audio tag from routing rule, got %+v", routedItem.Tags)
	}

	// Post a GitHub link -> gets #dev tag automatically
	ghRec := doReq(h, http.MethodPost, "/api/v1/channels/general/items",
		bytes.NewBufferString(`{"body":"check https://github.com/golang/go"}`),
		map[string]string{"Content-Type": "application/json"})
	var ghItem model.Item
	_ = json.Unmarshal(ghRec.Body.Bytes(), &ghItem)
	hasDev := false
	for _, tg := range ghItem.Tags {
		if tg.Name == "dev" {
			hasDev = true
		}
	}
	if !hasDev {
		t.Fatalf("expected dev tag from github.com rule, got %+v", ghItem.Tags)
	}

	// 3. Custom Themes API (JSON save, CSS fetch, traversal block, bootstrap exposure, delete)
	tSave := doReq(h, http.MethodPost, "/api/v1/themes",
		bytes.NewBufferString(`{"id":"studio-glass","css":"/* @wzyrm-theme\nname: Studio Glass\nappearance: light\nswatches: #ffffff, #2b4bf2\n*/\n:root { --accent: #2b4bf2; }"}`),
		map[string]string{"Content-Type": "application/json"})
	if tSave.Code != http.StatusCreated {
		t.Fatalf("POST /api/v1/themes %d: %s", tSave.Code, tSave.Body.String())
	}
	var savedTheme model.CustomTheme
	if err := json.Unmarshal(tSave.Body.Bytes(), &savedTheme); err != nil || savedTheme.Revision == "" {
		t.Fatalf("expected revision in saved theme: %s (%v)", tSave.Body.String(), err)
	}
	tCSS := doReq(h, http.MethodGet, "/api/v1/themes/studio-glass.css", nil, nil)
	if tCSS.Code != http.StatusOK || !strings.Contains(tCSS.Header().Get("Content-Type"), "text/css") || !strings.Contains(tCSS.Body.String(), "--accent") {
		t.Fatalf("GET /api/v1/themes/studio-glass.css failed: %d ct=%s body=%q", tCSS.Code, tCSS.Header().Get("Content-Type"), tCSS.Body.String())
	}
	if tCSS.Header().Get("ETag") != `"`+savedTheme.Revision+`"` {
		t.Fatalf("expected ETag %q, got %q", `"`+savedTheme.Revision+`"`, tCSS.Header().Get("ETag"))
	}
	tBad := doReq(h, http.MethodPost, "/api/v1/themes",
		bytes.NewBufferString(`{"id":"../evil","css":":root{}"}`),
		map[string]string{"Content-Type": "application/json"})
	if tBad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid theme slug, got %d", tBad.Code)
	}

	bootRec := doReq(h, http.MethodGet, "/api/v1/bootstrap", nil, nil)
	var boot model.WorkspaceBootstrap
	if err := json.Unmarshal(bootRec.Body.Bytes(), &boot); err != nil {
		t.Fatalf("decode bootstrap: %v", err)
	}
	if len(boot.Views) != 1 || len(boot.Rules) != 2 || len(boot.CustomThemes) != 1 {
		t.Fatalf("expected bootstrap views=1 rules=2 custom_themes=1, got %d/%d/%d", len(boot.Views), len(boot.Rules), len(boot.CustomThemes))
	}
	if boot.Status == nil || len(boot.Status.Hub.SupportedPlatforms) != len(xdl.SupportedPlatforms) || boot.Status.Hub.MaxDownloadMB != 500 {
		t.Fatalf("expected all supported platforms and 500 MB max in status, got %+v", boot.Status)
	}
	if !boot.Status.Hub.AutoDownloadDirectFiles || !boot.ServerInfo.AutoDownloadDirectFiles {
		t.Fatal("direct files should default to enabled")
	}
	if !boot.Status.Hub.MediaPlatforms["arena"] || !slices.ContainsFunc(boot.Status.Hub.SupportedPlatforms, func(p model.PlatformInfo) bool {
		return p.ID == "arena" && p.Label == "Are.na" && p.Enabled && !p.NeedsYtdlp
	}) {
		t.Fatal("Are.na should be available without yt-dlp by default")
	}

	// Delete view & theme cleanly
	if delV := doReq(h, http.MethodDelete, "/api/v1/views/"+view.ID, nil, nil); delV.Code != http.StatusOK {
		t.Fatalf("DELETE view %d", delV.Code)
	}
	if delT := doReq(h, http.MethodDelete, "/api/v1/themes/studio-glass", nil, nil); delT.Code != http.StatusOK {
		t.Fatalf("DELETE theme %d", delT.Code)
	}
}

func TestWave2ExpiringSharesAndIsolation(t *testing.T) {
	srv, database := newTestServer(t)
	h := srv.Handler()

	// Create two items with attachments: itemA will be shared, itemB will NOT be shared.
	makeItemWithFile := func(body, filename, content string) model.Item {
		var mp bytes.Buffer
		mw := multipart.NewWriter(&mp)
		_ = mw.WriteField("body", body)
		fw, _ := mw.CreateFormFile("files", filename)
		_, _ = fw.Write([]byte(content))
		mw.Close()
		rec := doReq(h, http.MethodPost, "/api/v1/channels/general/items", &mp, map[string]string{
			"Content-Type": mw.FormDataContentType(),
		})
		if rec.Code != http.StatusCreated {
			t.Fatalf("create %s failed %d: %s", filename, rec.Code, rec.Body.String())
		}
		var it model.Item
		_ = json.Unmarshal(rec.Body.Bytes(), &it)
		return it
	}

	itemA := makeItemWithFile("Shared synth stem notes", "shared_stem.txt", "SHARED-CONTENT-AAA")
	itemB := makeItemWithFile("Private secret note", "private_secret.txt", "PRIVATE-CONTENT-BBB")

	// Mint 24h share for itemA only
	shBody, _ := json.Marshal(map[string]any{
		"item_ids": []string{itemA.ID},
		"title":    "Synth Demo Pack",
		"ttl_sec":  3600,
	})
	shRec := doReq(h, http.MethodPost, "/api/v1/shares", bytes.NewReader(shBody), map[string]string{
		"Content-Type": "application/json",
	})
	if shRec.Code != http.StatusCreated {
		t.Fatalf("POST /api/v1/shares %d: %s", shRec.Code, shRec.Body.String())
	}
	var sh model.Share
	_ = json.Unmarshal(shRec.Body.Bytes(), &sh)
	if sh.Token == "" || sh.URL != "/s/"+sh.Token {
		t.Fatalf("unexpected share: %+v", sh)
	}

	// Simulate an unauthenticated public internet/Funnel visitor (non-loopback IP, no token)
	doPublic := func(target string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		req.RemoteAddr = "203.0.113.55:44444"
		req.Host = "127.0.0.1:7433"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// Private API must remain strictly blocked (401)
	if apiRec := doPublic("/api/v1/channels"); apiRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated /api/v1/channels, got %d", apiRec.Code)
	}

	// Public share page renders ONLY itemA
	pageRec := doPublic("/s/" + sh.Token)
	if pageRec.Code != http.StatusOK {
		t.Fatalf("GET /s/{token} %d: %s", pageRec.Code, pageRec.Body.String())
	}
	htmlBody := pageRec.Body.String()
	if !strings.Contains(htmlBody, "Synth Demo Pack") || !strings.Contains(htmlBody, "Shared synth stem notes") {
		t.Fatalf("expected shared item on public share page")
	}
	if strings.Contains(htmlBody, "Private secret note") {
		t.Fatalf("unshared item leaked onto public share page")
	}
	if !strings.Contains(htmlBody, `rel="icon" type="image/svg+xml" href="/icon.svg"`) || !strings.Contains(htmlBody, `<img src="/icon.svg"`) {
		t.Error("missing public share favicon or header logo")
	}
	if icon := doPublic("/icon.svg"); icon.Code != http.StatusOK || !strings.HasPrefix(icon.Header().Get("Content-Type"), "image/svg+xml") {
		t.Errorf("public share logo: got %d %q", icon.Code, icon.Header().Get("Content-Type"))
	}

	// Shared attachment streams cleanly
	attARec := doPublic("/s/" + sh.Token + "/a/" + itemA.Attachments[0].ID)
	if attARec.Code != http.StatusOK || attARec.Body.String() != "SHARED-CONTENT-AAA" {
		t.Fatalf("expected shared attachment bytes, got %d %q", attARec.Code, attARec.Body.String())
	}

	// Unshared attachment MUST be strictly blocked (404)
	attBRec := doPublic("/s/" + sh.Token + "/a/" + itemB.Attachments[0].ID)
	if attBRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unshared attachment via share token, got %d", attBRec.Code)
	}

	// Unknown token -> 404
	if miss := doPublic("/s/nonexistent-token"); miss.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown share token, got %d", miss.Code)
	} else if !strings.Contains(miss.Body.String(), `href="/icon.svg"`) {
		t.Error("missing share error favicon")
	}

	// Revoke share -> 410 Gone for both page and attachment
	if rev := doReq(h, http.MethodDelete, "/api/v1/shares/"+sh.ID, nil, nil); rev.Code != http.StatusOK {
		t.Fatalf("DELETE share %d", rev.Code)
	}
	if gonePage := doPublic("/s/" + sh.Token); gonePage.Code != http.StatusGone {
		t.Fatalf("expected 410 Gone after revoke, got %d", gonePage.Code)
	}
	if goneAtt := doPublic("/s/" + sh.Token + "/a/" + itemA.Attachments[0].ID); goneAtt.Code != http.StatusGone {
		t.Fatalf("expected 410 Gone on revoked share attachment, got %d", goneAtt.Code)
	}

	// Expired share -> 410 Gone
	expShare, err := database.CreateShare(context.Background(), []string{itemA.ID}, "Expired", "owner", 15*time.Millisecond)
	if err != nil {
		t.Fatalf("CreateShare expired: %v", err)
	}
	time.Sleep(30 * time.Millisecond)
	if expRec := doPublic("/s/" + expShare.Token); expRec.Code != http.StatusGone {
		t.Fatalf("expected 410 Gone for expired share, got %d", expRec.Code)
	}
}

func TestWave2AudioSliceVideoSpriteAndMetadata(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	tmp := t.TempDir()
	cfg := config.Default()
	cfg.SetDataDir(tmp)
	cfg.Media.EnableProcessing = true
	cfg.Media.EnableUnfurl = false

	database, err := db.Open(cfg.DBPath())
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer database.Close()

	storeMgr, err := storage.NewManager(cfg)
	if err != nil {
		t.Fatalf("storage.NewManager: %v", err)
	}
	bus := events.NewBus()
	mediaProc := media.NewProcessor(cfg, database, storeMgr, bus)
	if !mediaProc.HasFFmpeg() {
		t.Skip("ffmpeg not installed; skipping real audio slice & video sprite test")
	}
	mediaProc.Start(ctx)

	unfurlW := unfurl.NewWorker(false, database, storeMgr, bus)
	pluginMgr := plugins.NewManager(cfg.PluginsDir(), bus)
	srv := NewServer(cfg, database, storeMgr, bus, mediaProc, unfurlW, pluginMgr, nil)
	h := srv.Handler()

	// 1. Generate real 2s 48kHz stereo 24-bit WAV -> verify rich audio metadata + slice export
	wavPath := filepath.Join(tmp, "acid_loop.wav")
	if err := exec.Command("ffmpeg", "-y", "-f", "lavfi", "-i", "sine=frequency=440:duration=2",
		"-ar", "48000", "-ac", "2", "-c:a", "pcm_s24le", wavPath).Run(); err != nil {
		t.Fatalf("generate test wav: %v", err)
	}
	body, _ := json.Marshal(map[string]any{"body": "stereo 24-bit bounce", "local_paths": []string{wavPath}})
	postAudio := doReq(h, http.MethodPost, "/api/v1/channels/audio/items", bytes.NewReader(body), map[string]string{
		"Content-Type": "application/json",
	})
	var audioItem model.Item
	_ = json.Unmarshal(postAudio.Body.Bytes(), &audioItem)

	deadline := time.Now().Add(8 * time.Second)
	var readyAudio model.Item
	for time.Now().Before(deadline) {
		r := doReq(h, http.MethodGet, "/api/v1/items/"+audioItem.ID, nil, nil)
		_ = json.Unmarshal(r.Body.Bytes(), &readyAudio)
		if len(readyAudio.Attachments) == 1 && readyAudio.Attachments[0].BitDepth != nil && readyAudio.Attachments[0].AudioChannels != nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if len(readyAudio.Attachments) != 1 || readyAudio.Attachments[0].BitDepth == nil || *readyAudio.Attachments[0].BitDepth != 24 ||
		readyAudio.Attachments[0].AudioChannels == nil || *readyAudio.Attachments[0].AudioChannels != 2 {
		t.Fatalf("expected 24-bit stereo audio metadata, got %+v", readyAudio.Attachments)
	}

	attID := readyAudio.Attachments[0].ID
	badSlice := doReq(h, http.MethodGet, "/api/v1/attachments/"+attID+"/slice?start_ms=1000&end_ms=500", nil, nil)
	if badSlice.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid slice range, got %d", badSlice.Code)
	}

	sliceRec := doReq(h, http.MethodGet, "/api/v1/attachments/"+attID+"/slice?start_ms=500&end_ms=1500", nil, nil)
	if sliceRec.Code != http.StatusOK {
		t.Fatalf("GET slice %d: %s", sliceRec.Code, sliceRec.Body.String())
	}
	if !strings.Contains(sliceRec.Header().Get("Content-Disposition"), "acid_loop_slice.wav") {
		t.Fatalf("unexpected Content-Disposition: %q", sliceRec.Header().Get("Content-Disposition"))
	}
	if sliceRec.Body.Len() < 1000 || !bytes.HasPrefix(sliceRec.Body.Bytes(), []byte("RIFF")) {
		t.Fatalf("expected valid sliced RIFF WAV output, got %d bytes", sliceRec.Body.Len())
	}

	short := doReq(h, http.MethodGet, "/api/v1/attachments/"+attID+"/slice?start_ms=375&end_ms=392", nil, nil)
	pcm := short.Body.Bytes()
	i := bytes.Index(pcm, []byte("data"))
	if short.Code != http.StatusOK || i < 0 || i+8 > len(pcm) || binary.LittleEndian.Uint32(pcm[i+4:]) != 17*48*2*3 {
		t.Fatalf("expected exactly 17 ms of stereo 24-bit PCM, got %d bytes including header", len(pcm))
	}

	t.Run("audio-only WebM is indexed with its music tags", func(t *testing.T) {
		path := filepath.Join(tmp, "memo.webm")
		if err := exec.Command("ffmpeg", "-y", "-i", wavPath, "-c:a", "libopus", "-metadata", "TBPM=115", "-metadata", "TKEY=Fm", path).Run(); err != nil {
			t.Skipf("WebM encoder unavailable: %v", err)
		}
		data, _ := json.Marshal(map[string]any{"local_paths": []string{path}})
		r := doReq(h, http.MethodPost, "/api/v1/channels/audio/items", bytes.NewReader(data), map[string]string{"Content-Type": "application/json"})
		var post model.Item
		if err := json.Unmarshal(r.Body.Bytes(), &post); err != nil || len(post.Attachments) != 1 {
			t.Fatalf("post WebM: %s", r.Body)
		}
		for deadline := time.Now().Add(8 * time.Second); time.Now().Before(deadline); {
			att, err := database.GetAttachment(ctx, post.Attachments[0].ID)
			if err != nil {
				t.Fatal(err)
			}
			if att.Kind == "audio" && att.MimeType == "audio/webm" && len(att.Waveform) > 0 {
				if att.Metadata["bpm"] != float64(115) || att.Metadata["key"] != "Fm" {
					t.Fatalf("missing WebM audio tags: %+v", att.Metadata)
				}
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatal("WebM was not processed as audio")
	})

	// 2. Generate real 2s MP4 video -> verify hover-scrub sprite sheet + /sprite endpoint
	mp4Path := filepath.Join(tmp, "clip.mp4")
	if err := exec.Command("ffmpeg", "-y", "-f", "lavfi", "-i", "testsrc=duration=2:size=320x180:rate=10",
		"-pix_fmt", "yuv420p", mp4Path).Run(); err != nil {
		t.Fatalf("generate test mp4: %v", err)
	}
	vbody, _ := json.Marshal(map[string]any{"body": "motion test", "local_paths": []string{mp4Path}})
	postVid := doReq(h, http.MethodPost, "/api/v1/channels/inspo/items", bytes.NewReader(vbody), map[string]string{
		"Content-Type": "application/json",
	})
	var vidItem model.Item
	_ = json.Unmarshal(postVid.Body.Bytes(), &vidItem)

	deadline = time.Now().Add(10 * time.Second)
	var readyVid model.Item
	for time.Now().Before(deadline) {
		r := doReq(h, http.MethodGet, "/api/v1/items/"+vidItem.ID, nil, nil)
		_ = json.Unmarshal(r.Body.Bytes(), &readyVid)
		if len(readyVid.Attachments) == 1 && readyVid.Attachments[0].SpriteURL != "" {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if len(readyVid.Attachments) != 1 || readyVid.Attachments[0].SpriteURL == "" ||
		readyVid.Attachments[0].SpriteFrames == nil || *readyVid.Attachments[0].SpriteFrames != 10 {
		t.Fatalf("expected 10-frame video sprite sheet, got %+v", readyVid.Attachments)
	}
	spRec := doReq(h, http.MethodGet, readyVid.Attachments[0].SpriteURL, nil, nil)
	if spRec.Code != http.StatusOK || spRec.Header().Get("Content-Type") != "image/jpeg" || spRec.Body.Len() < 500 {
		t.Fatalf("expected 200 image/jpeg sprite, got %d ct=%s bytes=%d", spRec.Code, spRec.Header().Get("Content-Type"), spRec.Body.Len())
	}
	tag := spRec.Header().Get("ETag")
	if tag == "" {
		t.Fatal("missing sprite ETag")
	}
	again := doReq(h, http.MethodGet, readyVid.Attachments[0].SpriteURL, nil, map[string]string{"If-None-Match": tag})
	if again.Code != http.StatusNotModified || again.Body.Len() != 0 {
		t.Fatalf("cached sprite returned %d and %d bytes", again.Code, again.Body.Len())
	}
}

type apiRoundTripFunc func(*http.Request) (*http.Response, error)

func (f apiRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

var (
	apiTestExecMu    sync.Mutex
	apiTestExecCache = map[string][]byte{}
)

// buildTestExecutable compiles a tiny native pure-Go executable that prints
// output to stdout and exits 0. Payloads are cached per output string for the
// lifetime of the test process so subtests and -count=N runs reuse the binary.
func buildTestExecutable(t testing.TB, output string) []byte {
	t.Helper()

	apiTestExecMu.Lock()
	if cached, ok := apiTestExecCache[output]; ok {
		apiTestExecMu.Unlock()
		return append([]byte(nil), cached...)
	}
	apiTestExecMu.Unlock()

	buildDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(buildDir, "go.mod"), []byte("module teststub\n\ngo 1.21\n"), 0o600); err != nil {
		t.Fatalf("write stub go.mod: %v", err)
	}
	src := fmt.Sprintf("package main\n\nimport \"os\"\n\nfunc main() {\n\t_, _ = os.Stdout.WriteString(%q)\n}\n", output)
	if err := os.WriteFile(filepath.Join(buildDir, "main.go"), []byte(src), 0o600); err != nil {
		t.Fatalf("write stub main.go: %v", err)
	}

	outName := "stub"
	if runtime.GOOS == "windows" {
		outName += ".exe"
	}
	outPath := filepath.Join(buildDir, outName)

	goBin := "go"
	if goroot := os.Getenv("GOROOT"); goroot != "" {
		cand := filepath.Join(goroot, "bin", "go")
		if runtime.GOOS == "windows" {
			cand += ".exe"
		}
		if info, err := os.Stat(cand); err == nil && !info.IsDir() {
			goBin = cand
		}
	}

	cmd := exec.Command(goBin, "build", "-trimpath", "-ldflags=-s -w", "-o", outPath, ".")
	cmd.Dir = buildDir
	cmd.Env = append(os.Environ(),
		"GOOS="+runtime.GOOS,
		"GOARCH="+runtime.GOARCH,
		"CGO_ENABLED=0",
		"GO111MODULE=on",
		"GOTOOLCHAIN=local",
		"GOWORK=off",
		"GOFLAGS=",
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build test executable: %v\n%s", err, out)
	}

	raw, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("read test executable: %v", err)
	}
	if len(raw) == 0 {
		t.Fatal("compiled test executable is empty")
	}

	apiTestExecMu.Lock()
	apiTestExecCache[output] = append([]byte(nil), raw...)
	apiTestExecMu.Unlock()

	return raw
}

func TestWave2ManagedYtdlpInstallAndRetryMedia(t *testing.T) {
	t.Run("default", func(t *testing.T) { testManagedYtdlpInstall(t, "") })
	t.Run("missing override", func(t *testing.T) { testManagedYtdlpInstall(t, filepath.Join(t.TempDir(), "missing")) })
}

func testManagedYtdlpInstall(t *testing.T, configured string) {
	srv, _ := newTestServer(t)
	srv.cfg.Media.YtdlpPath = configured
	srv.SetTailscaleProbe(func(ctx context.Context) model.TailscaleStatus {
		return model.TailscaleStatus{Mode: "serve"}
	})

	// Mock official GitHub Release download serving a tiny native executable printing a version
	fixtureBin := buildTestExecutable(t, "2026.05.12\n")
	sum := sha256.Sum256(fixtureBin)
	sumHex := hex.EncodeToString(sum[:])
	asset := tools.AssetName(runtime.GOOS, runtime.GOARCH)

	tm := tools.NewManager(srv.cfg.DataDir, configured)
	tm.SetReleaseBaseURL("https://mock.releases/yt-dlp")
	tm.SetHTTPClient(&http.Client{
		Transport: apiRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			if strings.HasSuffix(req.URL.Path, "/SHA2-256SUMS") {
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader(sumHex + "  " + asset + "\n")),
					Header:     make(http.Header),
				}, nil
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(bytes.NewReader(fixtureBin)),
				Header:     make(http.Header),
			}, nil
		}),
	})
	xdlW := xdl.NewWorker(srv.cfg, srv.db, srv.store, srv.bus, srv.media)
	xdlW.SetToolsManager(tm)
	srv.SetToolsManager(tm)
	srv.SetXDownloader(xdlW)
	h := srv.Handler()

	// Create an item to test retry_item_id and POST /api/v1/items/{id}/retry-media
	postRec := doReq(h, http.MethodPost, "/api/v1/channels/audio/items",
		bytes.NewBufferString(`{"body":"https://soundcloud.com/ilian-tape/itps104-seba"}`),
		map[string]string{"Content-Type": "application/json"})
	if postRec.Code != http.StatusCreated {
		t.Fatalf("create item %d: %s", postRec.Code, postRec.Body.String())
	}
	var item model.Item
	_ = json.Unmarshal(postRec.Body.Bytes(), &item)

	sub := srv.bus.Subscribe(nil, 16)
	defer srv.bus.Unsubscribe(sub)

	// Install yt-dlp via API with retry_item_id
	instRec := doReq(h, http.MethodPost, "/api/v1/tools/ytdlp/install",
		bytes.NewBufferString(`{"retry_item_id":"`+item.ID+`"}`),
		map[string]string{"Content-Type": "application/json"})
	if instRec.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/tools/ytdlp/install %d: %s", instRec.Code, instRec.Body.String())
	}
	var instResp struct {
		OK        bool   `json:"ok"`
		Installed bool   `json:"installed"`
		Managed   bool   `json:"managed"`
		Version   string `json:"version"`
		Path      string `json:"path"`
	}
	if err := json.Unmarshal(instRec.Body.Bytes(), &instResp); err != nil {
		t.Fatalf("decode install resp: %v", err)
	}
	if !instResp.OK || !instResp.Installed || !instResp.Managed || instResp.Version != "2026.05.12" || instResp.Path == "" {
		t.Fatalf("unexpected install response: %+v", instResp)
	}

	// Confirm status.updated event emitted
	select {
	case ev := <-sub.C:
		if ev.Type != "status.updated" {
			t.Fatalf("expected status.updated event, got %+v", ev)
		}
	default:
		t.Fatalf("expected status.updated WS event after install")
	}

	// Confirm /api/v1/status reflects ytdlp_managed, ytdlp_version, ytdlp_path, ytdlp_enabled
	if !xdlW.HasYtdlp() {
		t.Error("downloader cannot see the freshly installed binary")
	}
	stRec := doReq(h, http.MethodGet, "/api/v1/status", nil, nil)
	var st model.SystemStatus
	_ = json.Unmarshal(stRec.Body.Bytes(), &st)
	if !st.Hub.YtdlpEnabled || !st.Hub.YtdlpManaged || st.Hub.YtdlpVersion != "2026.05.12" || st.Hub.YtdlpPath != instResp.Path || st.Hub.YtdlpInstalling {
		t.Fatalf("unexpected hub status after yt-dlp install: %+v", st.Hub)
	}

	// Confirm POST /api/v1/items/{id}/retry-media succeeds
	retryRec := doReq(h, http.MethodPost, "/api/v1/items/"+item.ID+"/retry-media", nil, nil)
	if retryRec.Code != http.StatusOK {
		t.Fatalf("POST retry-media %d: %s", retryRec.Code, retryRec.Body.String())
	}
}

func TestWave2AutoTagAPIStatusAndDismissal(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	srv, _ := newTestServer(t)
	srv.SetTailscaleProbe(func(ctx context.Context) model.TailscaleStatus {
		return model.TailscaleStatus{Mode: "serve"}
	})
	autoW := autotag.NewWorker(srv.db, srv.bus, autotag.NewPipeline(autotag.NewLocalTagger()))
	autoW.Start(ctx)
	srv.SetAutoTagger(autoW)
	h := srv.Handler()

	// Default status fields
	stRec := doReq(h, http.MethodGet, "/api/v1/status", nil, nil)
	var st model.SystemStatus
	_ = json.Unmarshal(stRec.Body.Bytes(), &st)
	if !st.Hub.AutoTagEnabled || st.Hub.AutoTagMax != 2 || st.Hub.AutoTagVocabularyOnly || st.Hub.AutoTagProvider != "local" {
		t.Fatalf("unexpected default auto_tag status: %+v", st.Hub)
	}

	// Posting a Figma link triggers async auto-tag "design" with source="auto"
	postRec := doReq(h, http.MethodPost, "/api/v1/channels/inspo/items",
		bytes.NewBufferString(`{"body":"layout reference https://www.figma.com/file/abc123/ui-kit"}`),
		map[string]string{"Content-Type": "application/json"})
	var item model.Item
	_ = json.Unmarshal(postRec.Body.Bytes(), &item)

	deadline := time.Now().Add(3 * time.Second)
	var tagged model.Item
	for time.Now().Before(deadline) {
		r := doReq(h, http.MethodGet, "/api/v1/items/"+item.ID, nil, nil)
		_ = json.Unmarshal(r.Body.Bytes(), &tagged)
		if len(tagged.Tags) > 0 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if len(tagged.Tags) != 1 || tagged.Tags[0].Name != "design" || tagged.Tags[0].Source != "auto" {
		t.Fatalf("expected auto tag [design], got %+v", tagged.Tags)
	}

	// Dismissing via REST persists dismissal so subsequent ProcessItem never re-adds it
	remRec := doReq(h, http.MethodPost, "/api/v1/items/"+item.ID+"/tags",
		bytes.NewBufferString(`{"remove":["design"]}`),
		map[string]string{"Content-Type": "application/json"})
	if remRec.Code != http.StatusOK {
		t.Fatalf("remove tag %d: %s", remRec.Code, remRec.Body.String())
	}
	autoW.ProcessItem(ctx, item.ID)
	afterRec := doReq(h, http.MethodGet, "/api/v1/items/"+item.ID, nil, nil)
	var after model.Item
	_ = json.Unmarshal(afterRec.Body.Bytes(), &after)
	if len(after.Tags) != 0 {
		t.Fatalf("expected dismissed tag to stay absent, got %+v", after.Tags)
	}

	// Updating user_prefs reflects live in /api/v1/status
	_ = doReq(h, http.MethodPut, "/api/v1/prefs",
		bytes.NewBufferString(`{"auto_tag_enabled":false,"auto_tag_max":3,"auto_tag_vocabulary_only":true}`),
		map[string]string{"Content-Type": "application/json"})
	stRec2 := doReq(h, http.MethodGet, "/api/v1/status", nil, nil)
	var st2 model.SystemStatus
	_ = json.Unmarshal(stRec2.Body.Bytes(), &st2)
	if st2.Hub.AutoTagEnabled || st2.Hub.AutoTagMax != 3 || !st2.Hub.AutoTagVocabularyOnly {
		t.Fatalf("expected live prefs reflected in status, got %+v", st2.Hub)
	}
}
