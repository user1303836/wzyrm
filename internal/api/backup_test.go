package api

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/user1303836/wzyrm/internal/backup"
	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/media"
)

func TestBackupCredentialsStayPrivate(t *testing.T) {
	const base = "/api/v1/backups/"
	const appSecret = "private-sign-in-client"
	t.Setenv("WZYRM_BACKUP_OAUTH_BASE_URL", "https://example.test")
	t.Setenv("WZYRM_GDRIVE_CLIENT_ID", "test-client")
	t.Setenv("WZYRM_GDRIVE_CLIENT_SECRET", appSecret)
	t.Setenv("WZYRM_DROPBOX_CLIENT_ID", "")
	s, _ := newTestServer(t)
	h := s.Handler()
	readOnly := createTokenForTest(t, h, "reader", []string{"channels:read", "attachments:read"})
	for _, endpoint := range []string{"GET status", "GET providers", "POST key", "PUT config", "POST review", "POST run", "POST verify", "POST inspect", "POST restore", "POST disconnect", "POST cancel", "POST oauth/start", "POST oauth/status", "POST oauth/cancel"} {
		method, path, _ := strings.Cut(endpoint, " ")
		rec := doReq(h, method, base+path, nil, map[string]string{"Authorization": "Bearer " + readOnly})
		if rec.Code != http.StatusForbidden {
			t.Errorf("reader access to %s returned %d", endpoint, rec.Code)
		}
	}
	sub := s.bus.Subscribe(nil, 32)
	defer s.bus.Unsubscribe(sub)
	var logs bytes.Buffer
	defer log.SetOutput(log.Writer())
	log.SetOutput(&logs)

	key := s.backups.IssueKey()
	secrets := []string{appSecret, key, "denied-code", "recovery_key", "access_token", "refresh_token", "key_id", "backup-secrets"}
	audit := func(data []byte) {
		t.Helper()
		for _, secret := range secrets {
			if secret != "" && bytes.Contains(data, []byte(secret)) {
				t.Fatal("private backup data in a response, event or log")
			}
		}
	}
	request := func(method, path string, payload any, status int) []byte {
		t.Helper()
		data, _ := json.Marshal(payload)
		rec := doReq(h, method, base+path, bytes.NewReader(data), map[string]string{"Content-Type": "application/json"})
		if rec.Code != status || rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("unexpected response for backup %s (%d)", method, rec.Code)
		}
		audit(rec.Body.Bytes())
		return rec.Body.Bytes()
	}

	var providers []backup.Provider
	if err := json.Unmarshal(request("GET", "providers", nil, 200), &providers); err != nil || len(providers) != 3 || !providers[0].Configured || providers[0].LocalOnly || providers[1].Configured {
		t.Fatal("incorrect direct provider readiness")
	}
	request("POST", "oauth/start", map[string]string{"provider": "dropbox"}, 400)
	var flow backup.SignIn
	if err := json.Unmarshal(request("POST", "oauth/start", map[string]string{"provider": "gdrive"}, 200), &flow); err != nil {
		t.Fatal(err)
	}
	auth, err := url.Parse(flow.URL)
	if err != nil || auth.Query().Get("redirect_uri") != "https://example.test"+base+"oauth/gdrive/callback" || auth.Query().Get("code_challenge_method") != "S256" {
		t.Fatal("missing encrypted remote callback or PKCE")
	}
	handle := map[string]string{"connection_id": flow.ConnectionID}
	request("POST", "oauth/cancel", handle, 200)
	request("POST", "oauth/status", handle, 400)
	secrets = append(secrets, flow.ConnectionID, auth.Query().Get("state"))
	request("GET", "oauth/gdrive/callback?code=denied-code&state="+auth.Query().Get("state"), nil, 400)
	cfg := backup.Setup{BackupConfig: backup.BackupConfig{Provider: "folder", Destination: t.TempDir(), Enabled: true}, RecoveryKey: key}
	request("PUT", "config", cfg, 400)
	cfg.KeySaved = true
	cfg.IncludeLinkedOriginals = true
	request("PUT", "config", cfg, 200)
	var settings backup.BackupStatus
	if err := json.Unmarshal(request("PUT", "config", map[string]int{"interval_hours": 6}, 200), &settings); err != nil || !settings.Enabled || !settings.IncludeLinkedOriginals || settings.IntervalHours != 6 {
		t.Fatal("schedule edit reset linked coverage or paused the backup")
	}
	request("POST", "run", nil, 200)
	request("POST", "inspect", backup.Source{Active: true}, 200)
	if err := os.Rename(cfg.Destination, cfg.Destination+"-offline"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Rename(cfg.Destination+"-offline", cfg.Destination) })
	request("POST", "run", nil, 200)
	var st backup.BackupStatus
	if err := json.Unmarshal(request("GET", "status", nil, 200), &st); err != nil || st.LastError == "" || st.LastSuccessAt == nil || st.RetryAt == nil {
		t.Fatal("missing status after failed run")
	}
	request("POST", "disconnect", nil, 200)
	events := 0
	for len(sub.C) > 0 {
		ev := <-sub.C
		raw, err := json.Marshal(ev)
		if err != nil {
			t.Fatal(err)
		}
		audit(raw)
		if ev.Type == "backup.updated" {
			events++
		}
	}
	if events < 4 {
		t.Fatal("missing backup status events")
	}
	audit(logs.Bytes())
}

func TestScheduledBackupEventsRequireOwner(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	s, d := newTestServer(t)
	h := s.Handler()
	ts := httptest.NewServer(h)
	defer ts.Close()
	token, _, err := d.CreateAPIToken(ctx, "watch", []string{"channels:read"}, "test")
	if err != nil {
		t.Fatal(err)
	}
	first := selectionFixture(t, h, "before backup")
	connect := func(header http.Header) *websocket.Conn {
		t.Helper()
		conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http")+"/api/v1/events?since_seq=0", &websocket.DialOptions{HTTPHeader: header})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { conn.CloseNow() })
		if _, data, err := conn.Read(ctx); err != nil || !bytes.Contains(data, []byte(first.ID)) {
			t.Fatal("missing initial event", err)
		}
		return conn
	}
	owner := connect(nil)
	reader := connect(http.Header{"Authorization": {"Bearer " + token}})
	_, err = s.backups.Configure(ctx, backup.Setup{BackupConfig: backup.BackupConfig{Provider: "folder", Destination: t.TempDir(), Enabled: true}, RecoveryKey: s.backups.IssueKey(), KeySaved: true})
	if err != nil {
		t.Fatal(err)
	}
	s.backups.RunScheduled(ctx, func(st backup.BackupStatus) { s.backupEvent("system:backup", st) })
	after := selectionFixture(t, h, "after backup")
	var updates []backup.BackupStatus
	for _, conn := range []*websocket.Conn{owner, reader} {
		for {
			_, raw, err := conn.Read(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if bytes.Contains(raw, []byte(after.ID)) {
				break
			}
			if bytes.Contains(raw, []byte("backup.updated")) {
				var ev struct{ Payload backup.BackupStatus }
				if conn == reader || json.Unmarshal(raw, &ev) != nil || ev.Payload.KeyID != "" {
					t.Fatal("private backup event reached a reader or included secret identity")
				}
				updates = append(updates, ev.Payload)
			}
		}
	}
	if len(updates) != 2 || !updates[0].Running || updates[1].Running || updates[1].LastSuccessAt == nil {
		t.Fatal("scheduled run failed to notify owner of start and completion")
	}
}

func TestBackupDoesNotGateLibraryOrPairing(t *testing.T) {
	s, database := newTestServer(t)
	h, ctx := s.Handler(), t.Context()
	for _, state := range []string{"local", "unavailable", "disconnected"} {
		switch state {
		case "unavailable":
			dir := t.TempDir()
			_, err := s.backups.Configure(ctx, backup.Setup{BackupConfig: backup.BackupConfig{Provider: "folder", Destination: dir, Enabled: true}, KeySaved: true, RecoveryKey: s.backups.IssueKey()})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.RemoveAll(dir); err != nil {
				t.Fatal(err)
			}
			if _, _, err := s.backups.Run(ctx); err == nil {
				t.Fatal("offline drive returned success")
			}
		case "disconnected":
			if err := s.backups.Disconnect(ctx); err != nil {
				t.Fatal(err)
			}
		}
		phrase := "capturedwhile" + state
		it := uploadFileItem(t, h, "general", "portable.bin", []byte("example recording"), phrase)
		token, session, err := database.CreatePairingSession(ctx, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := database.RequestPairing(ctx, token, "Phone", "android", "Test"); err != nil {
			t.Fatal(err)
		}
		_, _, device, err := database.ApprovePairingSession(ctx, session.ID)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := database.ClaimPairingSession(ctx, session.ID, token); err != nil {
			t.Fatal(err)
		}
		headers := map[string]string{"Authorization": "Bearer " + device}
		result := doReqRemote(h, "GET", "/api/v1/search?q="+phrase, "100.64.1.4:2334", nil, headers)
		if result.Code != 200 || !strings.Contains(result.Body.String(), it.ID) {
			t.Fatalf("paired search failed while %s", state)
		}
		headers["Range"] = "bytes=8-16"
		result = doReqRemote(h, "GET", "/api/v1/attachments/"+it.Attachments[0].ID+"/content", "100.64.1.4:2334", nil, headers)
		if result.Code != 206 || result.Body.String() != "recording" {
			t.Fatalf("paired file read failed while %s", state)
		}
	}
}

func TestBackupRecoveryRebuildsPreviewsAndKeepsAccessLocal(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	source, live := newTestServer(t)
	var pixels bytes.Buffer
	if err := png.Encode(&pixels, image.NewRGBA(image.Rect(0, 0, 10, 10))); err != nil {
		t.Fatal(err)
	}
	post := uploadFileItem(t, source.Handler(), "general", "still.png", pixels.Bytes(), "Scene")
	id := post.Attachments[0].ID
	if _, err := live.UpdateAttachmentMediaDetails(ctx, id, db.MediaMetaUpdate{ThumbPath: "old-machine.jpg"}); err != nil {
		t.Fatal(err)
	}
	sourceToken, _, err := live.CreateAPIToken(ctx, "old", []string{"*"}, "test")
	if err != nil {
		t.Fatal(err)
	}
	share, err := live.CreateShare(ctx, []string{post.ID}, "Still", "test", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	dir, key := t.TempDir(), source.backups.IssueKey()
	if _, err := source.backups.Configure(ctx, backup.Setup{BackupConfig: backup.BackupConfig{Provider: "folder", Destination: dir, Enabled: true}, RecoveryKey: key, KeySaved: true}); err != nil {
		t.Fatal(err)
	}
	_, mf, err := source.backups.Run(ctx)
	if err != nil {
		t.Fatal(err)
	}
	target, restored := newTestServer(t)
	targetToken, _, err := restored.CreateAPIToken(ctx, "current", []string{"*"}, "test")
	if err != nil {
		t.Fatal(err)
	}
	target.cfg.Media.EnableProcessing = true
	target.media = media.NewProcessor(target.cfg, restored, target.store, target.bus)
	target.media.Start(ctx)
	sub := target.bus.Subscribe(nil, 32)
	defer target.bus.Unsubscribe(sub)
	data, _ := json.Marshal(backup.RestoreRequest{Source: backup.Source{Path: dir, RecoveryKey: key}, LibraryID: mf.LibraryID, Snapshot: mf.LatestSnapshot})
	if rec := doReq(target.Handler(), "POST", "/api/v1/backups/restore", bytes.NewReader(data), nil); rec.Code != 200 {
		t.Fatal("restore failed", rec.Code)
	}
	if _, err := restored.AuthenticateToken(ctx, sourceToken); err == nil {
		t.Fatal("restored a source credential")
	}
	if _, err := restored.AuthenticateToken(ctx, targetToken); err != nil {
		t.Fatal("lost target access")
	}
	if _, err := restored.GetShareByToken(ctx, share.Token); err == nil {
		t.Fatal("imported a share link")
	}
	for {
		select {
		case <-ctx.Done():
			t.Fatal("missing regenerated preview")
		case <-sub.C:
			att, err := restored.GetAttachment(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			if att.ThumbPath == "" {
				continue
			}
			if filepath.Dir(att.ThumbPath) != target.store.DerivedDir {
				t.Fatal("activated another hub’s preview path")
			}
			thumb, err := os.Stat(att.ThumbPath)
			if err != nil || thumb.Size() == 0 {
				t.Fatal("missing preview data")
			}
			return
		}
	}
}
