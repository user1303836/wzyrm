package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/user1303836/wzyrm/internal/api"
	"github.com/user1303836/wzyrm/internal/config"
	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/events"
	"github.com/user1303836/wzyrm/internal/media"
	"github.com/user1303836/wzyrm/internal/plugins"
	"github.com/user1303836/wzyrm/internal/storage"
	"github.com/user1303836/wzyrm/internal/unfurl"
)

func TestCLIImportRejectsArgvTokens(t *testing.T) {
	c := NewClient("http://127.0.0.1:1", "", "test")
	for _, flagArg := range []string{"--bot-token=secret", "--user-token", "--discord-token=abc", "--token=xyz", "-token=xyz", "--refresh-bot-token=xyz", "-refresh-bot-token=xyz"} {
		err := cmdImport(t.Context(), c, []string{"discord", flagArg}, false)
		if err == nil || !strings.Contains(err.Error(), "disabled for security") {
			t.Fatalf("expected argv token rejection for %q, got %v", flagArg, err)
		}
	}
}

func TestCLIImportArchiveEndToEnd(t *testing.T) {
	tmp := t.TempDir()
	cfg := config.Default()
	cfg.DataDir = tmp
	cfg.Media.EnableProcessing = false
	cfg.Media.EnableUnfurl = false
	cfg.Normalize()

	database, err := db.Open(cfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })

	storeMgr, err := storage.NewManager(cfg)
	if err != nil {
		t.Fatal(err)
	}
	bus := events.NewBus()
	srv := api.NewServer(cfg, database, storeMgr, bus, media.NewProcessor(cfg, database, storeMgr, bus), unfurl.NewWorker(false, database, storeMgr, bus), plugins.NewManager(cfg.PluginsDir(), bus), nil)
	srv.Importer().SetDiskSpaceGuard(0, nil)
	t.Cleanup(func() { srv.Importer().Shutdown(t.Context()) })

	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)

	dceFile := filepath.Join(tmp, "chat.json")
	dceJSON := `{
		"guild": {"id": "7001", "name": "CLI Guild"},
		"channel": {"id": "7002", "type": "GuildTextChat", "name": "cli-notes"},
		"messages": [{
			"id": "1320000000000000001",
			"type": "Default",
			"timestamp": "2025-11-01T12:00:00Z",
			"content": "Imported via CLI",
			"author": {"id": "u1", "name": "alice"}
		}]
	}`
	if err := os.WriteFile(dceFile, []byte(dceJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	c := NewClient(ts.URL, "", "cli-test")
	if err := cmdImport(t.Context(), c, []string{"discord", "--file", dceFile, "--into", "general", "--json"}, true); err != nil {
		t.Fatalf("cmdImport discord failed: %v", err)
	}

	// Verify list, status, and rollback via CLI subcommands.
	if err := cmdImport(t.Context(), c, []string{"ls", "--json"}, true); err != nil {
		t.Fatalf("cmdImport ls failed: %v", err)
	}
	var res struct {
		Batches []struct {
			ID     string `json:"id"`
			Status string `json:"status"`
		} `json:"batches"`
	}
	if err := c.doJSON(t.Context(), http.MethodGet, "/api/v1/imports/batches", nil, &res); err != nil {
		t.Fatal(err)
	}
	if len(res.Batches) != 1 || res.Batches[0].Status != "completed" {
		t.Fatalf("unexpected CLI batches: %+v", res.Batches)
	}
	batchID := res.Batches[0].ID
	if err := cmdImport(t.Context(), c, []string{"status", batchID, "--json"}, true); err != nil {
		t.Fatalf("cmdImport status failed: %v", err)
	}
	if err := cmdImport(t.Context(), c, []string{"rollback", batchID, "--json"}, true); err != nil {
		t.Fatalf("cmdImport rollback failed: %v", err)
	}
}

func TestCLIImportDryRunAndFailedExitError(t *testing.T) {
	tmp := t.TempDir()
	cfg := config.Default()
	cfg.DataDir = tmp
	cfg.Media.EnableProcessing = false
	cfg.Media.EnableUnfurl = false
	cfg.Normalize()

	database, err := db.Open(cfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })

	storeMgr, err := storage.NewManager(cfg)
	if err != nil {
		t.Fatal(err)
	}
	bus := events.NewBus()
	srv := api.NewServer(cfg, database, storeMgr, bus, media.NewProcessor(cfg, database, storeMgr, bus), unfurl.NewWorker(false, database, storeMgr, bus), plugins.NewManager(cfg.PluginsDir(), bus), nil)
	srv.Importer().SetDiskSpaceGuard(0, nil)
	t.Cleanup(func() { srv.Importer().Shutdown(t.Context()) })

	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)

	dceFile := filepath.Join(tmp, "dryrun.json")
	dceJSON := `{
		"guild": {"id": "7101", "name": "DryRun Guild"},
		"channel": {"id": "7102", "type": "GuildTextChat", "name": "dry-notes"},
		"messages": [{
			"id": "1321000000000000001",
			"type": "Default",
			"timestamp": "2025-11-02T12:00:00Z",
			"content": "Should not commit in dry-run",
			"author": {"id": "u1", "name": "alice"}
		}]
	}`
	if err := os.WriteFile(dceFile, []byte(dceJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	c := NewClient(ts.URL, "", "cli-test")
	if err := cmdImport(t.Context(), c, []string{"discord", "--file", dceFile, "--into", "general", "--dry-run", "--json"}, true); err != nil {
		t.Fatalf("cmdImport --dry-run failed: %v", err)
	}

	// Verify 0 items were committed and the temporary draft batch was cleaned up.
	genCh, _ := database.GetChannel(t.Context(), "general")
	items, err := database.ListItems(t.Context(), db.ListItemsFilter{ChannelID: genCh.ID, Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 0 {
		t.Fatalf("expected 0 committed items after --dry-run, got %d", len(items))
	}
	var listRes struct {
		Batches []struct {
			ID string `json:"id"`
		} `json:"batches"`
	}
	if err := c.doJSON(t.Context(), http.MethodGet, "/api/v1/imports/batches", nil, &listRes); err != nil {
		t.Fatal(err)
	}
	if len(listRes.Batches) != 0 {
		t.Fatalf("expected dry-run draft batch cleaned up, got %+v", listRes.Batches)
	}

	// Verify CLI returns non-nil error when batch finishes in status == "failed".
	failTS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/imports/archives":
			_, _ = w.Write([]byte(`{"archive_id":"imparc_fail","format":"dce_json"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/imports/batches":
			_, _ = w.Write([]byte(`{"id":"imp_fail","status":"draft"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/imports/batches/imp_fail/start":
			_, _ = w.Write([]byte(`{"id":"imp_fail","status":"running"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/imports/batches/imp_fail":
			_, _ = w.Write([]byte(`{"id":"imp_fail","status":"failed","error":"simulated upstream failure"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(failTS.Close)

	failClient := NewClient(failTS.URL, "", "cli-test")
	err = cmdImport(t.Context(), failClient, []string{"discord", "--local-path", dceFile, "--json"}, true)
	if err == nil || !strings.Contains(err.Error(), "simulated upstream failure") {
		t.Fatalf("expected non-nil error for failed import batch, got %v", err)
	}
}

func TestCLIImportWave5ValidationFIFOAndErrorFormatting(t *testing.T) {
	tmp := t.TempDir()
	dceFile := filepath.Join(tmp, "sample.json")
	if err := os.WriteFile(dceFile, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}

	c := NewClient("http://127.0.0.1:1", "", "cli-test")

	// Reject --file + --local-path together.
	if err := cmdImport(t.Context(), c, []string{"discord", "--file", dceFile, "--local-path", dceFile}, false); err == nil || !strings.Contains(err.Error(), "only one of --file or --local-path") {
		t.Fatalf("expected conflict error for --file + --local-path, got %v", err)
	}

	// Reject FIFO without opening/hanging.
	fifoPath := filepath.Join(tmp, "trap.fifo")
	if err := syscall.Mkfifo(fifoPath, 0o600); err != nil {
		t.Fatalf("mkfifo: %v", err)
	}
	if err := cmdImport(t.Context(), c, []string{"discord", "--file", fifoPath}, false); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("expected regular-file error for FIFO, got %v", err)
	}

	// Reject conflicting bot+user and dual-stdin flags on resume.
	if err := cmdImport(t.Context(), c, []string{"resume", "b1", "--bot-token-env", "A", "--user-token-env", "B"}, false); err == nil || !strings.Contains(err.Error(), "at most one") {
		t.Fatalf("expected bot+user conflict error, got %v", err)
	}
	if err := cmdImport(t.Context(), c, []string{"resume", "b1", "--bot-token-stdin", "--refresh-bot-token-stdin"}, false); err == nil || !strings.Contains(err.Error(), "only one *-stdin") {
		t.Fatalf("expected dual-stdin error, got %v", err)
	}

	// Non-zero exit on --wait paused/cancelled and rich 422 message formatting.
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/imports/sessions":
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = w.Write([]byte(`{"error":"message_content_intent_disabled","message":"Enable Message Content Intent","developer_portal_url":"https://discord.com/developers/applications/123/bot"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/imports/batches/b-paused/resume":
			_, _ = w.Write([]byte(`{"id":"b-paused","status":"running"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/imports/batches/b-paused":
			_, _ = w.Write([]byte(`{"id":"b-paused","status":"paused","error":"auth expired"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(ts.Close)
	cli := NewClient(ts.URL, "", "cli-test")

	t.Setenv("TEST_W5_BOT", "tok")
	err := cmdImport(t.Context(), cli, []string{"discord", "--bot-token-env", "TEST_W5_BOT"}, false)
	if err == nil || !strings.Contains(err.Error(), "Enable Message Content Intent") || !strings.Contains(err.Error(), "developers/applications/123/bot") {
		t.Fatalf("expected 422 message + portal URL in error, got %v", err)
	}

	err = cmdImport(t.Context(), cli, []string{"resume", "b-paused", "--json"}, true)
	if err == nil || !strings.Contains(err.Error(), "paused") {
		t.Fatalf("expected non-nil error when resumed batch stops paused, got %v", err)
	}
}
