package main

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/user1303836/wzyrm/internal/api"
	"github.com/user1303836/wzyrm/internal/config"
	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/events"
	"github.com/user1303836/wzyrm/internal/media"
	"github.com/user1303836/wzyrm/internal/model"
	"github.com/user1303836/wzyrm/internal/plugins"
	"github.com/user1303836/wzyrm/internal/storage"
	"github.com/user1303836/wzyrm/internal/themes"
	"github.com/user1303836/wzyrm/internal/unfurl"
)

func newCLITestHub(t *testing.T) (*httptest.Server, *db.DB) {
	t.Helper()
	cfg := config.Default()
	cfg.SetDataDir(t.TempDir())
	cfg.Media.EnableProcessing = false
	cfg.Media.EnableUnfurl = false
	cfg.Normalize()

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
	mediaProc := media.NewProcessor(cfg, database, storeMgr, bus)
	unfurlW := unfurl.NewWorker(false, database, storeMgr, bus)
	plugMgr := plugins.NewManager(cfg.PluginsDir(), bus)
	srv := api.NewServer(cfg, database, storeMgr, bus, mediaProc, unfurlW, plugMgr, nil)

	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return ts, database
}

func TestCLIThemeOfflineValidate(t *testing.T) {
	tmp := t.TempDir()
	validFile := filepath.Join(tmp, "archive-slate.css")
	validCSS := "/* @wzyrm-theme\n * name: Archive Slate\n * appearance: light\n * swatches: #f6f2e7, #275343\n */\n:root { --accent: #275343; }\n"
	if err := os.WriteFile(validFile, []byte(validCSS), 0o644); err != nil {
		t.Fatal(err)
	}

	invalidFile := filepath.Join(tmp, "bad-remote.css")
	invalidCSS := `@IMPORT "https://evil.example/a.css"; :root { background: u\72l(https://evil.example/bg.png); }`
	if err := os.WriteFile(invalidFile, []byte(invalidCSS), 0o644); err != nil {
		t.Fatal(err)
	}

	// Unreachable client proves local validate is 100% offline.
	offlineClient := NewClient("http://127.0.0.1:1", "", "test")

	var out bytes.Buffer
	if err := runThemeCommand(t.Context(), offlineClient, []string{"validate", validFile, "--json"}, false, &out, strings.NewReader("")); err != nil {
		t.Fatalf("offline validate valid file: %v\n%s", err, out.String())
	}
	var vr themes.ValidationResult
	if err := json.Unmarshal(out.Bytes(), &vr); err != nil || !vr.Valid || vr.Slug != "archive-slate" {
		t.Fatalf("unexpected valid JSON output: %s (%v)", out.String(), err)
	}

	out.Reset()
	err := runThemeCommand(t.Context(), offlineClient, []string{"validate", invalidFile, "--json"}, false, &out, strings.NewReader(""))
	if err == nil {
		t.Fatalf("expected error for invalid CSS file")
	}
	var vrBad themes.ValidationResult
	if uerr := json.Unmarshal(out.Bytes(), &vrBad); uerr != nil || vrBad.Valid || len(vrBad.Errors) < 2 {
		t.Fatalf("expected structured JSON diagnostics even on failure: %s (%v)", out.String(), uerr)
	}
}

func TestCLIThemeEndToEndLifecycleAndAuth(t *testing.T) {
	ts, database := newCLITestHub(t)

	// Mint a dedicated themes:write + channels:read token to verify scoped CLI auth.
	tokPlain, _, err := database.CreateAPIToken(t.Context(), "theme-agent", []string{"channels:read", "themes:write"}, "agent:themes")
	if err != nil {
		t.Fatal(err)
	}
	client := NewClient(ts.URL, tokPlain, "cli-test")

	tmp := t.TempDir()
	cssV1 := "/* @wzyrm-theme\n * name: Warm Paper\n * appearance: light\n * swatches: #f6f2e7, #275343\n */\n:root { --accent: #275343; }\n"
	cssV2 := "/* @wzyrm-theme\n * name: Warm Paper\n * appearance: dark\n * swatches: #14171c, #4e8df5\n */\n:root { --accent: #4e8df5; }\n"
	fileV1 := filepath.Join(tmp, "warm-paper.css")
	fileV2 := filepath.Join(tmp, "warm-paper-v2.css")
	_ = os.WriteFile(fileV1, []byte(cssV1), 0o644)
	_ = os.WriteFile(fileV2, []byte(cssV2), 0o644)

	// 1. Remote validate
	var out bytes.Buffer
	if err := runThemeCommand(t.Context(), client, []string{"validate", "--remote", fileV1}, true, &out, strings.NewReader("")); err != nil {
		t.Fatalf("theme validate --remote: %v", err)
	}

	// 2. Install v1 (default replace=false succeeds on first install)
	out.Reset()
	if err := runThemeCommand(t.Context(), client, []string{"install", fileV1}, true, &out, strings.NewReader("")); err != nil {
		t.Fatalf("theme install v1: %v", err)
	}
	var installed model.CustomTheme
	if err := json.Unmarshal(out.Bytes(), &installed); err != nil || installed.ID != "warm-paper" || installed.Revision == "" {
		t.Fatalf("unexpected install output: %s (%v)", out.String(), err)
	}

	// 3. Re-install without --replace fails with 409 conflict mentioning existing revision
	out.Reset()
	err = runThemeCommand(t.Context(), client, []string{"install", "--id", "warm-paper", fileV2}, false, &out, strings.NewReader(""))
	if err == nil || !strings.Contains(err.Error(), "409") || !strings.Contains(err.Error(), installed.Revision) {
		t.Fatalf("expected 409 conflict with existing revision, got %v", err)
	}

	// 4. Optimistic replacement with --if-revision succeeds
	out.Reset()
	if err := runThemeCommand(t.Context(), client, []string{"install", "--id", "warm-paper", "--if-revision", installed.Revision, fileV2}, true, &out, strings.NewReader("")); err != nil {
		t.Fatalf("theme install --if-revision: %v", err)
	}
	var updated model.CustomTheme
	if err := json.Unmarshal(out.Bytes(), &updated); err != nil || updated.Revision == installed.Revision || updated.Appearance != "dark" {
		t.Fatalf("unexpected updated theme: %s (%v)", out.String(), err)
	}

	// 5. Apply custom theme
	out.Reset()
	if err := runThemeCommand(t.Context(), client, []string{"apply", "custom:warm-paper"}, true, &out, strings.NewReader("")); err != nil {
		t.Fatalf("theme apply: %v", err)
	}

	// 6. List themes shows active selection & revision
	out.Reset()
	if err := runThemeCommand(t.Context(), client, []string{"ls"}, true, &out, strings.NewReader("")); err != nil {
		t.Fatalf("theme ls: %v", err)
	}
	var lsRes struct {
		Active string              `json:"active"`
		Themes []model.CustomTheme `json:"themes"`
	}
	if err := json.Unmarshal(out.Bytes(), &lsRes); err != nil || lsRes.Active != "custom:warm-paper" || len(lsRes.Themes) != 1 || lsRes.Themes[0].Revision != updated.Revision {
		t.Fatalf("unexpected theme ls output: %s (%v)", out.String(), err)
	}

	// 7. Get CSS (raw stdout)
	out.Reset()
	if err := runThemeCommand(t.Context(), client, []string{"get", "warm-paper"}, false, &out, strings.NewReader("")); err != nil {
		t.Fatalf("theme get: %v", err)
	}
	if out.String() != cssV2 {
		t.Fatalf("theme get body mismatch: got %q, want %q", out.String(), cssV2)
	}

	// 8. Remove active theme deletes it AND resets active preference to light
	out.Reset()
	if err := runThemeCommand(t.Context(), client, []string{"rm", "warm-paper"}, true, &out, strings.NewReader("")); err != nil {
		t.Fatalf("theme rm: %v", err)
	}
	var rmRes map[string]any
	if err := json.Unmarshal(out.Bytes(), &rmRes); err != nil || rmRes["ok"] != true || rmRes["reset_to"] != "light" {
		t.Fatalf("unexpected theme rm output: %s (%v)", out.String(), err)
	}

	// 9. Apply dark built-in then reset -> light
	out.Reset()
	if err := runThemeCommand(t.Context(), client, []string{"apply", "dark"}, false, &out, strings.NewReader("")); err != nil {
		t.Fatalf("theme apply dark: %v", err)
	}
	out.Reset()
	if err := runThemeCommand(t.Context(), client, []string{"reset"}, true, &out, strings.NewReader("")); err != nil {
		t.Fatalf("theme reset: %v", err)
	}
	var resetRes map[string]any
	if err := json.Unmarshal(out.Bytes(), &resetRes); err != nil || resetRes["theme"] != "light" {
		t.Fatalf("unexpected theme reset output: %s (%v)", out.String(), err)
	}

	// Verify unauthorized channels:write token is rejected by theme install.
	badTok, _, err := database.CreateAPIToken(t.Context(), "chan-only", []string{"channels:read", "channels:write"}, "agent:chan")
	if err != nil {
		t.Fatal(err)
	}
	badClient := NewClient(ts.URL, badTok, "cli-test")
	out.Reset()
	if err := runThemeCommand(t.Context(), badClient, []string{"install", fileV1}, false, &out, strings.NewReader("")); err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("expected 403 for channels:write token installing theme, got %v", err)
	}
}
