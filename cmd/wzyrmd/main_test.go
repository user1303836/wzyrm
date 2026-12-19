package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/user1303836/wzyrm/internal/config"
	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/version"
	"github.com/user1303836/wzyrm/internal/xdl"
)

func init() {
	runningUnderGoTest = true
}

func TestDesktopStartup(t *testing.T) {
	if os.Getenv("WZYRM_TEST_STARTUP") == "1" {
		os.Args = append([]string{os.Args[0]}, flag.Args()...)
		flag.CommandLine = flag.NewFlagSet(os.Args[0], flag.ExitOnError)
		main()
		os.Exit(0)
	}

	root := t.TempDir()
	data := filepath.Join(root, "test library")
	command := func(args ...string) *exec.Cmd {
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		t.Cleanup(cancel)
		cmd := exec.CommandContext(ctx, os.Args[0], append([]string{"-test.run=^TestDesktopStartup$", "--"}, args...)...)
		cmd.Env = []string{"HOME=" + root, "WZYRM_DATA_DIR=" + data, "WZYRM_LAN_DISCOVERY=false", "WZYRM_TS_MODE=none",
			"WZYRM_TEST_STARTUP=1", "WZYRM_LISTEN=127.0.0.1:0"}
		return cmd
	}
	assertUnopened := func() {
		t.Helper()
		if _, err := os.Stat(data); !os.IsNotExist(err) {
			t.Fatalf("startup unexpectedly touched the library: %v", err)
		}
	}

	probe := command("--desktop-probe")
	probe.Env = append(probe.Env, "WZYRM_SERVER_ROLE=nas")
	out, err := probe.Output()
	var info map[string]string
	if err != nil || json.Unmarshal(out, &info) != nil || info["version"] != version.Normalized() ||
		info["server_role"] != "nas" || info["db_path"] != filepath.Join(data, "wzyrm.db") {
		t.Fatalf("unexpected startup probe: %s (%v)", out, err)
	}
	assertUnopened()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	if out, err := command("--listen", listener.Addr().String()).CombinedOutput(); err == nil || !strings.Contains(string(out), "listen "+listener.Addr().String()) {
		t.Fatalf("expected a busy port: %s (%v)", out, err)
	}
	assertUnopened()

	child := command()
	child.Env = append(child.Env, "WZYRM_DESKTOP_PIPE=1")
	writer, err := child.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	logs, err := child.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(logs)
	var healthURL string
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatalf("hub did not start: %v (%v)", err, child.Wait())
		}
		if idx := strings.Index(line, "listening on "); idx >= 0 {
			rest := strings.TrimSpace(line[idx+len("listening on "):])
			base := strings.Fields(rest)[0]
			healthURL = strings.TrimRight(base, "/") + "/api/v1/health"
			break
		}
	}
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get(healthURL)
	if err != nil {
		t.Fatalf("GET %s failed immediately after startup: %v", healthURL, err)
	}
	var health struct {
		OK         bool   `json:"ok"`
		Version    string `json:"version"`
		ServerRole string `json:"server_role"`
	}
	if decErr := json.NewDecoder(resp.Body).Decode(&health); decErr != nil {
		resp.Body.Close()
		t.Fatalf("decode health response: %v", decErr)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !health.OK || health.ServerRole != "desktop" {
		t.Fatalf("unexpected health response: status=%d body=%+v", resp.StatusCode, health)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	remaining, readErr := io.ReadAll(reader)
	if err := child.Wait(); err != nil || readErr != nil || !strings.Contains(string(remaining), "wzyrmd shutting down") {
		t.Fatalf("hub did not drain on desktop exit: %s (%v, %v)", remaining, err, readErr)
	}
}

func TestAutoInstallToolsGating(t *testing.T) {
	if !runningUnderGoTest {
		t.Fatal("expected runningUnderGoTest=true in go test")
	}
	if autoInstallToolsAllowedWith("", true) {
		t.Fatal("auto-install must default to disabled under go test")
	}
	if !autoInstallToolsAllowedWith("", false) {
		t.Fatal("auto-install must default to enabled in production builds")
	}
	for _, off := range []string{"false", "FALSE", "0", "no", "off"} {
		if autoInstallToolsAllowedWith(off, false) {
			t.Fatalf("expected WZYRM_AUTO_INSTALL_TOOLS=%q to disable auto-install", off)
		}
	}
	if !autoInstallToolsAllowedWith("true", true) {
		t.Fatal("explicit WZYRM_AUTO_INSTALL_TOOLS=true should enable")
	}

	ctx := t.Context()
	cfg := config.Default()
	cfg.SetDataDir(t.TempDir())
	database, err := db.Open(cfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	// Under go test with empty env, shouldAutoInstallMediaTools is false (hermetic).
	t.Setenv("WZYRM_AUTO_INSTALL_TOOLS", "")
	if shouldAutoInstallMediaTools(ctx, cfg, database) {
		t.Fatal("expected shouldAutoInstallMediaTools=false under go test")
	}

	// Explicitly allow auto-install to verify cfg + user_prefs gating.
	t.Setenv("WZYRM_AUTO_INSTALL_TOOLS", "true")
	if !shouldAutoInstallMediaTools(ctx, cfg, database) {
		t.Fatal("expected shouldAutoInstallMediaTools=true when enabled in config and prefs")
	}

	// Disabled in config (e.g. WZYRM_AUTO_DOWNLOAD_MEDIA=false)
	cfg.Media.AutoDownloadMedia = false
	if shouldAutoInstallMediaTools(ctx, cfg, database) {
		t.Fatal("expected shouldAutoInstallMediaTools=false when AutoDownloadMedia=false in config")
	}
	cfg.Media.AutoDownloadMedia = true

	// Disabled in user_prefs
	if _, _, err := database.UpdateUserPrefs(ctx, map[string]any{
		xdl.PrefKeyAutoDownloadMedia: false,
	}, "owner"); err != nil {
		t.Fatal(err)
	}
	if shouldAutoInstallMediaTools(ctx, cfg, database) {
		t.Fatal("expected shouldAutoInstallMediaTools=false when disabled in user_prefs")
	}

	// Disabled via WZYRM_AUTO_INSTALL_TOOLS=false
	t.Setenv("WZYRM_AUTO_INSTALL_TOOLS", "false")
	if shouldAutoInstallMediaTools(ctx, cfg, database) {
		t.Fatal("expected shouldAutoInstallMediaTools=false when WZYRM_AUTO_INSTALL_TOOLS=false")
	}
}
