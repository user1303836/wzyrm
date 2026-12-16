package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/user1303836/wzyrm/internal/config"
	"github.com/user1303836/wzyrm/internal/tailscale"
)

func TestDoctorRejectsDanglingStoragePaths(t *testing.T) {
	root := t.TempDir()
	link := filepath.Join(root, "media")
	target := filepath.Join(root, "offline")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	cfg := config.Default()
	cfg.SetDataDir(link)
	if check := checkDataDir(cfg); check.Status != "fail" {
		t.Errorf("data directory through dangling symlink: %+v", check)
	}
	if check := checkStorage(cfg); check.Status != "fail" {
		t.Errorf("storage through dangling parent: %+v", check)
	}
	if err := os.Mkdir(target, 0700); err != nil {
		t.Fatal(err)
	}
	if check := checkStorage(cfg); check.Status != "ok" {
		t.Errorf("writable target: %+v", check)
	}
}

func TestSetupJSONReportsRequestedActionFailure(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture")
	}
	root := t.TempDir()
	stub := filepath.Join(root, "tailscale")
	if err := os.WriteFile(stub, []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", root)
	if path, ok := tailscale.FindCLI(); !ok || path != stub {
		t.Fatal("test CLI unavailable")
	}
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	listen := strings.TrimPrefix(srv.URL, "http://")
	err := cmdSetup(t.Context(), NewClient(srv.URL, "", "test"), []string{
		"--data-dir", root, "--listen", listen, "--enable-serve", "--yes", "--json",
	}, false)
	if err == nil || !strings.Contains(err.Error(), "enable tailscale serve") {
		t.Fatalf("JSON setup reported success for a failed action: %v", err)
	}
}

func TestSetupCreatesDefaultConfigAndPreservesExisting(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	cfgPath := filepath.Join(tmpDir, "config.toml")
	client := NewClient("http://127.0.0.1:1", "", "test")

	// First run creates config.toml cleanly
	if err := cmdSetup(ctx, client, []string{"--data-dir", tmpDir, "--listen", "127.0.0.1:7499", "--yes", "--json"}, false); err != nil {
		t.Fatalf("cmdSetup 1: %v", err)
	}
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("expected config.toml to be created: %v", err)
	}
	if !strings.Contains(string(raw), `listen = "127.0.0.1:7499"`) || !strings.Contains(string(raw), `auto_download_x_media = true`) {
		t.Fatalf("unexpected generated config.toml:\n%s", string(raw))
	}

	// Custom comment in existing config.toml must be preserved on re-run
	custom := string(raw) + "\n# user-custom-marker\n"
	if err := os.WriteFile(cfgPath, []byte(custom), 0o644); err != nil {
		t.Fatalf("write custom config: %v", err)
	}
	if err := cmdSetup(ctx, client, []string{"--data-dir", tmpDir, "--yes", "--json"}, false); err != nil {
		t.Fatalf("cmdSetup 2: %v", err)
	}
	raw2, _ := os.ReadFile(cfgPath)
	if !strings.Contains(string(raw2), "# user-custom-marker") {
		t.Fatalf("expected existing config.toml to be preserved")
	}
}

func TestRunDoctorProducesExpectedChecks(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	client := NewClient("http://127.0.0.1:1", "", "test")

	rep := runDoctor(ctx, client, "", tmpDir)
	if !rep.OK {
		t.Fatalf("expected doctor OK (no hard failures) on writable temp dir, got %+v", rep)
	}

	seen := map[string]bool{}
	for _, chk := range rep.Checks {
		seen[chk.Name] = true
	}
	for _, want := range []string{"data_dir", "storage", "hub", "ffmpeg", "ytdlp", "tailscale", "tailscale_serve"} {
		if !seen[want] {
			t.Errorf("expected doctor check %q in report, got checks=%+v", want, rep.Checks)
		}
	}
}
