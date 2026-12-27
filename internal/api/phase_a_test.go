package api

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/user1303836/wzyrm/internal/config"
	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/events"
	"github.com/user1303836/wzyrm/internal/media"
	"github.com/user1303836/wzyrm/internal/model"
	"github.com/user1303836/wzyrm/internal/plugins"
	"github.com/user1303836/wzyrm/internal/storage"
	"github.com/user1303836/wzyrm/internal/unfurl"
)

func TestLibraryIDAcrossHealthStatusBootstrapAndVerifiedTailscaleURL(t *testing.T) {
	srv, _ := newTestServer(t)
	h := srv.Handler()

	// 1. Verify library_id matches across /health, /status, and /bootstrap.
	healthRec := doReq(h, http.MethodGet, "/api/v1/health", nil, nil)
	if healthRec.Code != http.StatusOK {
		t.Fatalf("GET /health = %d %s", healthRec.Code, healthRec.Body.String())
	}
	var health struct {
		OK        bool   `json:"ok"`
		LibraryID string `json:"library_id"`
	}
	_ = json.Unmarshal(healthRec.Body.Bytes(), &health)
	if !health.OK || health.LibraryID == "" {
		t.Fatalf("unexpected /health: %+v", health)
	}

	// 2. Inject a probe returning a fabricated ServeURL while ServeActive=false -> must be stripped!
	srv.SetTailscaleProbe(func(ctx context.Context) model.TailscaleStatus {
		return model.TailscaleStatus{
			Mode:        "serve",
			Installed:   true,
			Connected:   true,
			DNSName:     "mac-mini.tail123.ts.net",
			TailnetName: "studio.ts.net",
			ServeActive: false,
			ServeURL:    "https://mac-mini.tail123.ts.net",
		}
	})
	statusRec := doReq(h, http.MethodGet, "/api/v1/status?refresh=1", nil, nil)
	if statusRec.Code != http.StatusOK {
		t.Fatalf("GET /status = %d", statusRec.Code)
	}
	var st model.SystemStatus
	_ = json.Unmarshal(statusRec.Body.Bytes(), &st)
	if st.Hub.LibraryID != health.LibraryID {
		t.Fatalf("status hub.library_id = %q, want %q", st.Hub.LibraryID, health.LibraryID)
	}
	if st.Tailscale.ServeActive || st.Tailscale.ServeVerified || st.Tailscale.ServeURL != "" {
		t.Fatalf("expected unverified ServeURL stripped, got %+v", st.Tailscale)
	}
	if !st.Storage.Available || st.Storage.FreeBytes <= 0 {
		t.Fatalf("expected available local storage with free_bytes > 0, got %+v", st.Storage)
	}

	// 3. Verified active Serve -> serve_active=true, serve_verified=true, serve_url populated.
	srv.SetTailscaleProbe(func(ctx context.Context) model.TailscaleStatus {
		return model.TailscaleStatus{
			Mode:        "serve",
			Installed:   true,
			Connected:   true,
			DNSName:     "mac-mini.tail123.ts.net",
			ServeActive: true,
			ServeURL:    "https://mac-mini.tail123.ts.net",
		}
	})
	bootRec := doReq(h, http.MethodGet, "/api/v1/bootstrap", nil, nil)
	if bootRec.Code != http.StatusOK {
		t.Fatalf("GET /bootstrap = %d", bootRec.Code)
	}
	var boot model.WorkspaceBootstrap
	_ = json.Unmarshal(bootRec.Body.Bytes(), &boot)
	if boot.ServerInfo.LibraryID != health.LibraryID {
		t.Fatalf("bootstrap server_info.library_id = %q, want %q", boot.ServerInfo.LibraryID, health.LibraryID)
	}
	if boot.Status == nil || !boot.Status.Tailscale.ServeActive || !boot.Status.Tailscale.ServeVerified || boot.Status.Tailscale.ServeURL != "https://mac-mini.tail123.ts.net" {
		t.Fatalf("unexpected verified tailscale status in bootstrap: %+v", boot.Status)
	}
}

func TestShareTargetDefaultsToGeneralAndHonorsExplicitScratchpad(t *testing.T) {
	srv, database := newTestServer(t)
	h := srv.Handler()

	postShare := func(channel, text string) *http.Response {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		if channel != "" {
			_ = mw.WriteField("channel", channel)
		}
		_ = mw.WriteField("text", text)
		_ = mw.Close()
		rec := doReq(h, http.MethodPost, "/share-target", &buf, map[string]string{
			"Content-Type": mw.FormDataContentType(),
		})
		return rec.Result()
	}

	// No channel -> defaults to #general
	resp1 := postShare("", "permanent share default")
	if resp1.StatusCode != http.StatusSeeOther || resp1.Header.Get("Location") != "/#channel/general" {
		t.Fatalf("default share-target: status=%d location=%q", resp1.StatusCode, resp1.Header.Get("Location"))
	}

	// Explicit "_" -> honors #_
	resp2 := postShare("_", "explicit scratchpad share")
	if resp2.StatusCode != http.StatusSeeOther || resp2.Header.Get("Location") != "/#channel/_" {
		t.Fatalf("explicit _ share-target: status=%d location=%q", resp2.StatusCode, resp2.Header.Get("Location"))
	}

	genRec := doReq(h, http.MethodGet, "/api/v1/channels/general/items", nil, nil)
	var genItems []model.Item
	_ = json.Unmarshal(genRec.Body.Bytes(), &genItems)
	if len(genItems) != 1 || genItems[0].Body != "permanent share default" {
		t.Fatalf("expected default share in #general, got %+v", genItems)
	}

	scratchRec := doReq(h, http.MethodGet, "/api/v1/channels/_/items", nil, nil)
	var scratchItems []model.Item
	_ = json.Unmarshal(scratchRec.Body.Bytes(), &scratchItems)
	if len(scratchItems) != 1 || scratchItems[0].Body != "explicit scratchpad share" {
		t.Fatalf("expected explicit _ share in #_, got %+v", scratchItems)
	}

	renamed := patchChannel(t, h, genItems[0].ChannelID, `{"name":"kpop"}`, http.StatusOK)
	resp := postShare("", "after rename")
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/#channel/kpop" {
		t.Fatalf("share after rename: status=%d location=%q", resp.StatusCode, resp.Header.Get("Location"))
	}
	if got := postShare("general", "stale explicit destination").StatusCode; got != http.StatusNotFound {
		t.Fatalf("explicit missing share destination: got %d, want 404", got)
	}
	patchChannel(t, h, renamed.ID, `{"default_ttl_sec":60}`, http.StatusOK)
	if got := postShare("", "skip expiring channels").Header.Get("Location"); got != "/#channel/audio" {
		t.Fatalf("implicit share after expiry was enabled: got %q, want audio", got)
	}
	channels, err := database.ListChannels(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, ch := range channels {
		if ch.DefaultTTLSec == nil {
			patchChannel(t, h, ch.ID, `{"default_ttl_sec":60}`, http.StatusOK)
		}
	}
	if got := postShare("", "no permanent destination").StatusCode; got != http.StatusConflict {
		t.Fatalf("implicit share with no permanent destination: got %d, want 409", got)
	}
}

func TestExternalStorageOfflineSpoolAndReconnectEndpoint(t *testing.T) {
	base := t.TempDir()
	dataDir := filepath.Join(base, "data")
	nasDir := filepath.Join(base, "Volumes", "HomeNAS", "blobs")

	cfg := config.Default()
	cfg.SetDataDir(dataDir)
	cfg.Storage.BlobDir = nasDir
	cfg.Storage.VolumeID = "home-nas-01"
	cfg.Storage.VolumeLabel = "Home NAS"
	cfg.Media.EnableProcessing = false
	cfg.Media.EnableUnfurl = false

	database, err := db.Open(cfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })

	storeMgr, err := storage.NewManager(cfg)
	if err != nil {
		t.Fatal(err)
	}
	bus := events.NewBus()
	sub := bus.Subscribe(nil, 32)
	defer bus.Unsubscribe(sub)

	mediaProc := media.NewProcessor(cfg, database, storeMgr, bus)
	unfurlW := unfurl.NewWorker(false, database, storeMgr, bus)
	plugMgr := plugins.NewManager(cfg.PluginsDir(), bus)
	srv := NewServer(cfg, database, storeMgr, bus, mediaProc, unfurlW, plugMgr, nil)
	h := srv.Handler()

	// 1. Status starts offline with zero phantom dir created.
	if _, err := os.Stat(nasDir); !os.IsNotExist(err) {
		t.Fatalf("phantom NAS dir should not exist: %v", err)
	}
	stRec := doReq(h, http.MethodGet, "/api/v1/status", nil, nil)
	var st model.SystemStatus
	_ = json.Unmarshal(stRec.Body.Bytes(), &st)
	if st.Storage.Available || st.Storage.VolumeLabel != "Home NAS" || st.Storage.VolumeID != "home-nas-01" {
		t.Fatalf("expected offline NAS status, got %+v", st.Storage)
	}

	// 2. Upload file while NAS offline -> succeeds via local spool and stays readable!
	item := uploadFileItem(t, h, "general", "sketch.xrns", []byte("PK\x03\x04spooled-song"), "offline capture")
	att := item.Attachments[0]

	view := storeMgr.ViewSymlinkPath(item.ChannelSlug, att.BlobHash, "", att.Filename, item.CreatedAt)
	if data, err := os.ReadFile(view); storeMgr.ViewsEnabled() && (err != nil || string(data) != "PK\x03\x04spooled-song") {
		t.Fatal("offline mirror", data, err)
	}
	// An attachment added to yesterday's post has a different mirror date.
	conn, err := sql.Open("sqlite", cfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.Exec("UPDATE items SET created_at=? WHERE id=?", item.CreatedAt.Add(-24*time.Hour).Format(time.RFC3339Nano), item.ID); err != nil {
		t.Fatal(err)
	}
	contentRec := doReq(h, http.MethodGet, "/api/v1/attachments/"+att.ID+"/content", nil, nil)
	if contentRec.Code != http.StatusOK || contentRec.Body.String() != "PK\x03\x04spooled-song" {
		t.Fatalf("spooled attachment content = %d %q", contentRec.Code, contentRec.Body.String())
	}

	// Status reports 1 spooled blob and total_blobs=1 from SQLite without touching SMB.
	stRec = doReq(h, http.MethodGet, "/api/v1/status", nil, nil)
	_ = json.Unmarshal(stRec.Body.Bytes(), &st)
	if st.Storage.Available || st.Storage.SpooledCount != 1 || st.Storage.TotalBlobs != 1 {
		t.Fatalf("expected spooled_count=1 total_blobs=1 while offline, got %+v", st.Storage)
	}

	// 3. Reconnect while still unmounted -> returns available=false, spooled_count=1.
	reconnOff := doReq(h, http.MethodPost, "/api/v1/storage/reconnect", nil, nil)
	if reconnOff.Code != http.StatusOK {
		t.Fatalf("POST /storage/reconnect offline = %d %s", reconnOff.Code, reconnOff.Body.String())
	}
	var recBody struct {
		Available    bool                `json:"available"`
		FlushedCount int64               `json:"flushed_count"`
		SpooledCount int64               `json:"spooled_count"`
		Storage      model.StorageStatus `json:"storage"`
	}
	_ = json.Unmarshal(reconnOff.Body.Bytes(), &recBody)
	if recBody.Available || recBody.FlushedCount != 0 || recBody.SpooledCount != 1 {
		t.Fatalf("unexpected offline reconnect response: %+v", recBody)
	}

	// 4. Mount NAS with matching .wzyrm-volume-id -> POST /api/v1/storage/reconnect flushes spool & emits storage.updated!
	if err := os.MkdirAll(nasDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := storage.WriteVolumeMarker(nasDir, "home-nas-01"); err != nil {
		t.Fatal(err)
	}
	reconnOn := doReq(h, http.MethodPost, "/api/v1/storage/reconnect", nil, nil)
	if reconnOn.Code != http.StatusOK {
		t.Fatalf("POST /storage/reconnect online = %d %s", reconnOn.Code, reconnOn.Body.String())
	}
	_ = json.Unmarshal(reconnOn.Body.Bytes(), &recBody)
	if !recBody.Available || recBody.FlushedCount != 1 || recBody.SpooledCount != 0 || !recBody.Storage.Available || recBody.Storage.FreeBytes <= 0 {
		t.Fatalf("unexpected online reconnect response: %+v", recBody)
	}

	if data, err := os.ReadFile(view); storeMgr.ViewsEnabled() && (err != nil || string(data) != "PK\x03\x04spooled-song") {
		t.Fatal("flushing the spool broke the mirror", data, err)
	}

	// Verify storage.updated event was published on WS bus.
	sawStorageEvent := false
	deadline := time.After(200 * time.Millisecond)
drain:
	for {
		select {
		case ev := <-sub.C:
			if ev.Type == "storage.updated" {
				sawStorageEvent = true
			}
		case <-deadline:
			break drain
		}
	}
	if !sawStorageEvent {
		t.Fatal("expected storage.updated event after reconnect")
	}

	// 5. Unmount NAS again -> reading the now-flushed (no longer in spool) blob returns 503 storage_offline!
	_ = os.RemoveAll(nasDir)
	offContent := doReq(h, http.MethodGet, "/api/v1/attachments/"+att.ID+"/content", nil, nil)
	if offContent.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 storage_offline when NAS unmounted, got %d %s", offContent.Code, offContent.Body.String())
	}
}
