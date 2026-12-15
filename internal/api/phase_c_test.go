package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/user1303836/wzyrm/internal/backup"
	"github.com/user1303836/wzyrm/internal/model"
	"github.com/user1303836/wzyrm/internal/storage"
)

func TestOfflinePinOnlySucceedsWithAVerifiedCopy(t *testing.T) {
	srv, database := newTestServer(t)
	h := srv.Handler()
	item := selectionFixture(t, h, "recording", "take.wav")
	att := item.Attachments[0]
	body, _ := json.Marshal(map[string]string{"target_kind": "attachment", "target_id": att.ID})
	pin := func() int {
		return doReq(h, "POST", "/api/v1/offline-pins", bytes.NewReader(body), nil).Code
	}
	original, _ := srv.store.Store.LocalPath(att.BlobHash)
	if err := os.Rename(original, original+".offline"); err != nil {
		t.Fatal(err)
	}
	if code := pin(); code < 400 {
		t.Error("reported offline availability for a missing recording")
	}
	if pins, err := database.ListOfflinePins(t.Context()); err != nil || len(pins) != 0 {
		t.Errorf("failed download left active pin: %v, %v", pins, err)
	}
	if err := os.Rename(original+".offline", original); err != nil {
		t.Fatal(err)
	}
	if code := pin(); code != 200 {
		t.Fatalf("pin returned %d", code)
	}
	cached, _ := srv.store.OfflineCache.LocalPath(att.BlobHash)
	if err := os.WriteFile(cached, []byte("bad copy"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code := pin(); code != 200 {
		t.Fatalf("repair returned %d", code)
	}
	if got, err := os.ReadFile(cached); err != nil || string(got) != "take.wav" {
		t.Fatalf("pin retained corrupt content: %q, %v", got, err)
	}
}

func TestPhaseCVolumesMigrationCleanupOfflinePinsAndBackupRestore(t *testing.T) {
	srv, database := newTestServer(t)
	h := srv.Handler()

	sub := srv.bus.Subscribe(nil, 64)
	defer srv.bus.Unsubscribe(sub)

	readOnlyTok := createTokenForTest(t, h, "ro", []string{"channels:read"})
	if rec := doReq(h, http.MethodGet, "/api/v1/storage/volumes", nil, map[string]string{
		"Authorization": "Bearer " + readOnlyTok,
	}); rec.Code != http.StatusForbidden {
		t.Fatalf("read-only GET /storage/volumes = %d, want 403", rec.Code)
	}

	// 1. Seed 2 attachments on local storage.
	it1 := uploadFileItem(t, h, "general", "track_a.xrns", []byte("PK\x03\x04song-alpha-payload"), "track alpha")
	it2 := uploadFileItem(t, h, "general", "track_b.xrns", []byte("PK\x03\x04song-beta-payload"), "track beta")
	att1 := it1.Attachments[0]
	att2 := it2.Attachments[0]
	origBlobDir := srv.store.CurrentBlobDir()

	// 2. Discover volumes -> local default volume marked current with free_bytes > 0.
	volRec := doReq(h, http.MethodGet, "/api/v1/storage/volumes", nil, nil)
	if volRec.Code != http.StatusOK {
		t.Fatalf("GET /storage/volumes = %d %s", volRec.Code, volRec.Body.String())
	}
	var volResp struct {
		Volumes []storage.VolumeInfo `json:"volumes"`
	}
	_ = json.Unmarshal(volRec.Body.Bytes(), &volResp)
	if len(volResp.Volumes) == 0 || !volResp.Volumes[0].Current || volResp.Volumes[0].FreeBytes <= 0 {
		t.Fatalf("unexpected volumes: %+v", volResp.Volumes)
	}

	// 3. Inspect simulated NAS destination.
	nasDir := filepath.Join(t.TempDir(), "SimulatedNAS")
	if err := os.MkdirAll(nasDir, 0o755); err != nil {
		t.Fatal(err)
	}
	inspBody, _ := json.Marshal(map[string]string{"path": nasDir, "mode": "storage"})
	inspRec := doReq(h, http.MethodPost, "/api/v1/storage/inspect", bytes.NewReader(inspBody), map[string]string{"Content-Type": "application/json"})
	if inspRec.Code != http.StatusOK {
		t.Fatalf("POST /storage/inspect = %d %s", inspRec.Code, inspRec.Body.String())
	}
	var insp storage.InspectResult
	_ = json.Unmarshal(inspRec.Body.Bytes(), &insp)
	if !insp.OK || !insp.Writable || insp.TotalFiles != 2 || insp.FilesToCopy != 2 || insp.FreeBytes <= 0 {
		t.Fatalf("unexpected inspect result: %+v", insp)
	}

	// 4. Start 7-step verified storage migration to SimulatedNAS.
	startBody, _ := json.Marshal(map[string]string{"target_path": nasDir, "volume_label": "Home NAS"})
	startRec := doReq(h, http.MethodPost, "/api/v1/storage/migration/start", bytes.NewReader(startBody), map[string]string{"Content-Type": "application/json"})
	if startRec.Code != http.StatusAccepted {
		t.Fatalf("POST /storage/migration/start = %d %s", startRec.Code, startRec.Body.String())
	}

	// Poll until completed.
	var mig storage.MigrationState
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		mRec := doReq(h, http.MethodGet, "/api/v1/storage/migration", nil, nil)
		_ = json.Unmarshal(mRec.Body.Bytes(), &mig)
		if mig.Phase == "completed" || mig.Phase == "failed" || mig.Phase == "cancelled" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if mig.Phase != "completed" || !mig.CanCleanup || mig.ReclaimableFiles != 2 || mig.TargetVolumeID == "" {
		t.Fatalf("migration did not complete cleanly: %+v", mig)
	}

	// Verify config.toml saved in test DataDir, volume marker + recovery snapshot created, and old originals NOT auto-deleted!
	if _, err := os.Stat(srv.cfg.ConfigFilePath()); err != nil {
		t.Fatalf("expected config.toml saved at %s: %v", srv.cfg.ConfigFilePath(), err)
	}
	if marker, err := storage.ReadVolumeMarker(filepath.Join(nasDir, "blobs")); err != nil || marker != mig.TargetVolumeID {
		t.Fatalf("destination marker = %q want %q (err=%v)", marker, mig.TargetVolumeID, err)
	}
	snapEntries, _ := os.ReadDir(filepath.Join(nasDir, "snapshots"))
	if len(snapEntries) == 0 {
		t.Fatal("expected initial recovery snapshot written in <nas>/snapshots/")
	}
	oldBlobPath := filepath.Join(origBlobDir, att1.BlobHash[:2], att1.BlobHash[2:4], att1.BlobHash)
	if _, err := os.Stat(oldBlobPath); err != nil {
		t.Fatalf("old local blob must not be auto-deleted before explicit cleanup: %v", err)
	}

	// 5. Explicit cleanup deletes verified old local copies while NAS serves 200 OK!
	cleanRec := doReq(h, http.MethodPost, "/api/v1/storage/migration/cleanup", nil, nil)
	if cleanRec.Code != http.StatusOK {
		t.Fatalf("POST /storage/migration/cleanup = %d %s", cleanRec.Code, cleanRec.Body.String())
	}
	var cleanRes storage.CleanupResult
	_ = json.Unmarshal(cleanRec.Body.Bytes(), &cleanRes)
	if !cleanRes.OK || cleanRes.DeletedFiles != 2 || cleanRes.FreedBytes <= 0 {
		t.Fatalf("unexpected cleanup result: %+v", cleanRes)
	}
	if _, err := os.Stat(oldBlobPath); !os.IsNotExist(err) {
		t.Fatalf("expected old blob removed after cleanup, err=%v", err)
	}
	if rec := doReq(h, http.MethodGet, "/api/v1/attachments/"+att1.ID+"/content", nil, nil); rec.Code != http.StatusOK || rec.Body.String() != "PK\x03\x04song-alpha-payload" {
		t.Fatalf("post-migration content att1 = %d %q", rec.Code, rec.Body.String())
	}

	// 6. Keep Available Offline: pin att1, leave att2 unpinned, then unmount NAS!
	pinBody, _ := json.Marshal(map[string]string{"target_kind": "attachment", "target_id": att1.ID})
	pinRec := doReq(h, http.MethodPost, "/api/v1/offline-pins", bytes.NewReader(pinBody), map[string]string{"Content-Type": "application/json"})
	if pinRec.Code != http.StatusOK {
		t.Fatalf("POST /offline-pins = %d %s", pinRec.Code, pinRec.Body.String())
	}
	var pinResp struct {
		OK          bool  `json:"ok"`
		CachedBlobs int64 `json:"cached_blobs"`
		CachedBytes int64 `json:"cached_bytes"`
	}
	_ = json.Unmarshal(pinRec.Body.Bytes(), &pinResp)
	if !pinResp.OK || pinResp.CachedBlobs != 1 || pinResp.CachedBytes <= 0 {
		t.Fatalf("unexpected offline pin response: %+v", pinResp)
	}

	// Unmount simulated NAS by renaming it away!
	hiddenNAS := nasDir + "-unmounted"
	if err := os.Rename(nasDir, hiddenNAS); err != nil {
		t.Fatal(err)
	}

	// Pinned att1 MUST STILL SERVE 200 OK from offline_cache!
	if rec := doReq(h, http.MethodGet, "/api/v1/attachments/"+att1.ID+"/content", nil, nil); rec.Code != http.StatusOK || rec.Body.String() != "PK\x03\x04song-alpha-payload" {
		t.Fatalf("pinned att1 while NAS unmounted = %d %q, want 200", rec.Code, rec.Body.String())
	}
	// Unpinned att2 MUST return 503 storage_offline!
	if rec := doReq(h, http.MethodGet, "/api/v1/attachments/"+att2.ID+"/content", nil, nil); rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "storage_offline") {
		t.Fatalf("unpinned att2 while NAS unmounted = %d %s, want 503 storage_offline", rec.Code, rec.Body.String())
	}

	// Remount NAS, remove offline pin, verify offline_cache pruned to 0 blobs.
	if err := os.Rename(hiddenNAS, nasDir); err != nil {
		t.Fatal(err)
	}
	unpinRec := doReq(h, http.MethodDelete, "/api/v1/offline-pins/attachment/"+att1.ID, nil, nil)
	if unpinRec.Code != http.StatusOK {
		t.Fatalf("DELETE /offline-pins = %d %s", unpinRec.Code, unpinRec.Body.String())
	}
	listPinsRec := doReq(h, http.MethodGet, "/api/v1/offline-pins", nil, nil)
	var lpResp struct {
		Pins        []model.OfflinePin `json:"pins"`
		CachedBlobs int64              `json:"cached_blobs"`
	}
	_ = json.Unmarshal(listPinsRec.Body.Bytes(), &lpResp)
	if len(lpResp.Pins) != 0 || lpResp.CachedBlobs != 0 {
		t.Fatalf("expected offline cache pruned after unpin, got %+v", lpResp)
	}

	// 7. Backup & Restore over HTTP API into a second fresh hub!
	backupDir := t.TempDir()
	keyRec := doReq(h, http.MethodPost, "/api/v1/backups/key", nil, nil)
	var key struct {
		Key string `json:"recovery_key"`
	}
	if json.Unmarshal(keyRec.Body.Bytes(), &key) != nil || key.Key == "" || keyRec.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("could not generate a private recovery key")
	}
	bCfgBody, _ := json.Marshal(backup.Setup{RecoveryKey: key.Key, KeySaved: true, BackupConfig: backup.BackupConfig{
		Provider:      "folder",
		Destination:   backupDir,
		Label:         "Backup Drive",
		Enabled:       true,
		IntervalHours: 24,
	}})
	if rec := doReq(h, http.MethodPut, "/api/v1/backups/config", bytes.NewReader(bCfgBody), map[string]string{"Content-Type": "application/json"}); rec.Code != http.StatusOK {
		t.Fatalf("PUT /backups/config = %d %s", rec.Code, rec.Body.String())
	}
	runRec := doReq(h, http.MethodPost, "/api/v1/backups/run", nil, nil)
	if runRec.Code != http.StatusOK || !strings.Contains(runRec.Body.String(), `"ok":true`) {
		t.Fatalf("POST /backups/run = %d %s", runRec.Code, runRec.Body.String())
	}

	origLibID, _ := database.LibraryID(context.Background())

	// Fresh isolated hub inspects and restores from backupDir!
	freshSrv, _ := newTestServer(t)
	freshH := freshSrv.Handler()
	freshSub := freshSrv.bus.Subscribe(nil, 16)
	defer freshSrv.bus.Unsubscribe(freshSub)

	bInspBody, _ := json.Marshal(map[string]string{"path": backupDir, "recovery_key": key.Key})
	bInspRec := doReq(freshH, http.MethodPost, "/api/v1/backups/inspect", bytes.NewReader(bInspBody), map[string]string{"Content-Type": "application/json"})
	var bInsp backup.InspectResult
	_ = json.Unmarshal(bInspRec.Body.Bytes(), &bInsp)
	if !bInsp.Found || bInsp.LibraryID != origLibID || bInsp.BlobCount != 2 || len(bInsp.Snapshots) != 1 {
		t.Fatalf("POST /backups/inspect = %+v", bInsp)
	}

	restBody, _ := json.Marshal(map[string]any{"path": backupDir, "recovery_key": key.Key, "library_id": origLibID, "snapshot": bInsp.Snapshots[0].Filename})
	restRec := doReq(freshH, http.MethodPost, "/api/v1/backups/restore", bytes.NewReader(restBody), map[string]string{"Content-Type": "application/json"})
	if restRec.Code != http.StatusOK {
		t.Fatalf("POST /backups/restore = %d %s", restRec.Code, restRec.Body.String())
	}
	var restRes backup.RestoreResult
	_ = json.Unmarshal(restRec.Body.Bytes(), &restRes)
	if !restRes.OK || restRes.LibraryID != origLibID || restRes.RestoredBlobs != 2 {
		t.Fatalf("unexpected restore result: %+v", restRes)
	}

	// Verify fresh hub now reports original library_id on /health and serves both restored attachments!
	hRec := doReq(freshH, http.MethodGet, "/api/v1/health", nil, nil)
	if !strings.Contains(hRec.Body.String(), origLibID) {
		t.Fatalf("fresh hub /health missing restored library_id %q: %s", origLibID, hRec.Body.String())
	}
	if rec := doReq(freshH, http.MethodGet, "/api/v1/attachments/"+att2.ID+"/content", nil, nil); rec.Code != http.StatusOK || rec.Body.String() != "PK\x03\x04song-beta-payload" {
		t.Fatalf("restored att2 content = %d %q", rec.Code, rec.Body.String())
	}

	// Verify WS events on both hubs.
	sawMigration, sawRestored := false, false
	waitEnd := time.After(200 * time.Millisecond)
drainOrig:
	for {
		select {
		case ev := <-sub.C:
			if ev.Type == "storage.migration" {
				sawMigration = true
			}
		case <-waitEnd:
			break drainOrig
		}
	}
	waitFresh := time.After(200 * time.Millisecond)
drainFresh:
	for {
		select {
		case ev := <-freshSub.C:
			if ev.Type == "library.restored" {
				sawRestored = true
			}
		case <-waitFresh:
			break drainFresh
		}
	}
	if !sawMigration || !sawRestored {
		t.Fatalf("missing WS events: sawMigration=%v sawRestored=%v", sawMigration, sawRestored)
	}
}
