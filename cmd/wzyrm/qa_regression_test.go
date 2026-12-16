package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/user1303836/wzyrm/internal/model"
)

func TestGetPreservesSameNamedAttachmentsAndExistingFiles(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "take.wav"), []byte("existing"), 0o600); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/items/song" {
			_ = json.NewEncoder(w).Encode(model.Item{ID: "song", Attachments: []model.Attachment{
				{ID: "left", Filename: "take.wav", ContentURL: "/left"},
				{ID: "right", Filename: "take.wav", ContentURL: "/right"},
			}})
			return
		}
		_, _ = w.Write([]byte(r.URL.Path))
	}))
	defer srv.Close()
	if err := cmdGet(t.Context(), NewClient(srv.URL, "", "test"), []string{"song", "--download", dir}, true); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"take.wav": "existing", "take_left.wav": "/left", "take_right.wav": "/right"} {
		if got, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(got) != want {
			t.Errorf("%s: got %q (%v), want %q", name, got, err, want)
		}
	}
}

func TestExportDoesNotPublishIncompleteAttachments(t *testing.T) {
	for _, mode := range []string{"interrupted", "truncated", "missing"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			attachments := filepath.Join(dir, "general", "attachments")
			if err := os.MkdirAll(attachments, 0o700); err != nil {
				t.Fatal(err)
			}
			file := filepath.Join(attachments, "take.wav")
			if err := os.WriteFile(file, []byte("previous"), 0o600); err != nil {
				t.Fatal(err)
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/v1/channels":
					_ = json.NewEncoder(w).Encode([]model.Channel{{Slug: "general"}})
				case "/api/v1/channels/general/items":
					_ = json.NewEncoder(w).Encode([]model.Item{{Attachments: []model.Attachment{{
						Filename: "take.wav", ContentURL: "/take", SizeBytes: 8, StorageMode: "managed",
					}}}})
				default:
					if mode == "missing" {
						http.NotFound(w, r)
						return
					}
					if mode == "interrupted" {
						w.Header().Set("Content-Length", "8")
					}
					_, _ = w.Write([]byte("part"))
				}
			}))
			defer srv.Close()
			err := cmdExport(t.Context(), NewClient(srv.URL, "", "test"), []string{dir})
			if err == nil || !strings.Contains(err.Error(), "take.wav") {
				t.Errorf("unreported failed export: %v", err)
			}
			if got, _ := os.ReadFile(file); string(got) != "previous" {
				t.Errorf("lost good copy, got %q", got)
			}
			if files, _ := os.ReadDir(attachments); len(files) != 1 {
				t.Errorf("left incomplete download in %v", files)
			}
		})
	}
}

func TestCLIFlagOrderingPostAndExport(t *testing.T) {
	var gotBody string
	var gotTags []string
	var gotPinned bool
	var gotUploadIDs []string
	var uploadCount atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/uploads":
			id := fmt.Sprintf("up-%d", uploadCount.Add(1))
			_ = json.NewEncoder(w).Encode(model.UploadSession{ID: id, Status: "open"})
		case r.Method == http.MethodPatch && strings.HasPrefix(r.URL.Path, "/api/v1/uploads/"):
			_ = json.NewEncoder(w).Encode(model.UploadSession{ID: "up-1", Status: "open", ReceivedBytes: 5})
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/complete"):
			_ = json.NewEncoder(w).Encode(model.UploadSession{ID: "up-1", Status: "complete", ReceivedBytes: 5, SHA256: fmt.Sprintf("%x", sha256.Sum256([]byte("hello")))})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/channels/general/items":
			var req struct {
				Body      string   `json:"body"`
				Tags      []string `json:"tags"`
				Pinned    bool     `json:"pinned"`
				UploadIDs []string `json:"upload_ids"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			gotBody = req.Body
			gotTags = req.Tags
			gotPinned = req.Pinned
			gotUploadIDs = req.UploadIDs
			_ = json.NewEncoder(w).Encode(model.Item{ID: "item-1", ChannelSlug: "general", Body: req.Body})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := NewClient(srv.URL, "", "test")
	tmpFile := filepath.Join(t.TempDir(), "a.txt")
	_ = os.WriteFile(tmpFile, []byte("hello"), 0o644)

	// Trailing flags after positional channel + body must be parsed as flags, not swallowed into body.
	if err := cmdPost(context.Background(), client, []string{
		"#general", "hello world", "--tag", "mytag", "--pin", "--file", tmpFile, "--json",
	}, false); err != nil {
		t.Fatalf("cmdPost interleaved flags: %v", err)
	}
	if gotBody != "hello world" {
		t.Fatalf("got body %q, want %q", gotBody, "hello world")
	}
	if len(gotTags) != 1 || gotTags[0] != "mytag" || !gotPinned || len(gotUploadIDs) != 1 {
		t.Fatalf("unexpected post fields: tags=%v pinned=%v uploads=%v", gotTags, gotPinned, gotUploadIDs)
	}

	// #12d: Uploading a directory must fail BEFORE opening an upload session.
	beforeCount := uploadCount.Load()
	if _, err := client.UploadFileChunked(context.Background(), t.TempDir()); err == nil {
		t.Fatalf("expected error uploading directory")
	}
	if uploadCount.Load() != beforeCount {
		t.Fatalf("UploadFileChunked opened upload session for a directory")
	}
}

func TestCLIExportPaginationDedupFlagOrderAndMissingChannel(t *testing.T) {
	// Create 205 synthetic items in #general, two of which share filename dup.txt with distinct content.
	allItems := make([]model.Item, 205)
	for i := 0; i < 205; i++ {
		id := fmt.Sprintf("it-%04d", 205-i) // descending order like hub API
		it := model.Item{
			ID:          id,
			ChannelSlug: "general",
			Body:        fmt.Sprintf("item %d", i),
			AuthorKind:  "user",
			CreatedAt:   time.Date(2026, 12, 13, 12, 0, i, 0, time.UTC),
		}
		if i == 0 {
			it.Attachments = []model.Attachment{{ID: "att-11111111", Filename: "dup.txt", ContentURL: "/att/1"}}
		}
		if i == 1 {
			it.Attachments = []model.Attachment{{ID: "att-22222222", Filename: "dup.txt", ContentURL: "/att/2"}}
		}
		allItems[i] = it
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/channels":
			_ = json.NewEncoder(w).Encode([]model.Channel{{ID: "ch1", Slug: "general", Name: "General"}})
		case "/api/v1/channels/general/items":
			before := r.URL.Query().Get("before")
			start := 0
			if before != "" {
				for idx, it := range allItems {
					if it.ID == before {
						start = idx + 1
						break
					}
				}
			}
			end := start + 200
			if end > len(allItems) {
				end = len(allItems)
			}
			if start >= len(allItems) {
				_ = json.NewEncoder(w).Encode([]model.Item{})
				return
			}
			_ = json.NewEncoder(w).Encode(allItems[start:end])
		case "/att/1":
			_, _ = w.Write([]byte("content-one"))
		case "/att/2":
			_, _ = w.Write([]byte("content-two"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := NewClient(srv.URL, "", "test")
	outDir := filepath.Join(t.TempDir(), "exported")

	// Flags BEFORE positional output dir must work cleanly!
	if err := cmdExport(context.Background(), client, []string{"--channel", "general", outDir}); err != nil {
		t.Fatalf("cmdExport: %v", err)
	}

	// Verify all 205 items exported (pagination worked past 200).
	mdBytes, err := os.ReadFile(filepath.Join(outDir, "general", "general.md"))
	if err != nil {
		t.Fatalf("read exported md: %v", err)
	}
	md := string(mdBytes)
	if !strings.Contains(md, "item 0") || !strings.Contains(md, "item 204") {
		t.Fatalf("expected both item 0 and item 204 in paginated export")
	}

	// Verify both dup.txt attachments exist distinctly with non-overwritten contents.
	attEntries, err := os.ReadDir(filepath.Join(outDir, "general", "attachments"))
	if err != nil {
		t.Fatalf("read attachments dir: %v", err)
	}
	if len(attEntries) != 2 {
		t.Fatalf("expected 2 deduplicated attachment files, got %d (%v)", len(attEntries), attEntries)
	}
	var contents []string
	for _, e := range attEntries {
		b, _ := os.ReadFile(filepath.Join(outDir, "general", "attachments", e.Name()))
		contents = append(contents, string(b))
		if !strings.Contains(md, "![[attachments/"+e.Name()+"]]") {
			t.Fatalf("markdown missing link to deduplicated attachment %q", e.Name())
		}
	}
	joined := strings.Join(contents, ",")
	if !strings.Contains(joined, "content-one") || !strings.Contains(joined, "content-two") {
		t.Fatalf("duplicate filenames overwrote content: %v", contents)
	}

	// Nonexistent --channel must return error.
	if err := cmdExport(context.Background(), client, []string{outDir, "--channel", "no-such-chan"}); err == nil {
		t.Fatalf("expected error for nonexistent --channel")
	}
}

func TestDoctorConfigListenFallback(t *testing.T) {
	healthSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/health" {
			_, _ = w.Write([]byte(`{"ok":true,"version":"0.1.0"}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer healthSrv.Close()

	listenAddr := strings.TrimPrefix(healthSrv.URL, "http://")
	tmpDir := t.TempDir()
	cfgPath := filepath.Join(tmpDir, "config.toml")
	cfgTOML := fmt.Sprintf("data_dir = %q\n\n[server]\nlisten = %q\n\n[tailscale]\nmode = \"none\"\n", tmpDir, listenAddr)
	if err := os.WriteFile(cfgPath, []byte(cfgTOML), 0o644); err != nil {
		t.Fatal(err)
	}

	// Client created with empty URL (no WZYRM_URL / --url) should probe cfg.Server.Listen.
	client := NewClient("", "", "test")
	rep := runDoctor(context.Background(), client, cfgPath, "")
	for _, chk := range rep.Checks {
		if chk.Name == "hub" {
			if chk.Status != "ok" {
				t.Fatalf("expected hub check ok using config server.listen %s, got %+v", listenAddr, chk)
			}
			return
		}
	}
	t.Fatalf("hub check missing from doctor report")
}

func TestMCPJSONRPCComplianceAndEmptyIDGuards(t *testing.T) {
	var hitBareItems atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/items/" {
			hitBareItems.Store(true)
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	client := NewClient(srv.URL, "", "test")
	input := strings.Join([]string{
		`{not valid json`,
		`{"jsonrpc":"2.0","method":"initialized"}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":1,"method":"ping"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"get_item","arguments":{"id":""}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"tag_item","arguments":{"item_id":""}}}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	if err := runMCPServerRW(context.Background(), client, strings.NewReader(input), &out); err != nil {
		t.Fatalf("runMCPServerRW: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 4 {
		t.Fatalf("expected exactly 4 responses (parse error + ping + get_item + tag_item; zero for notifications), got %d:\n%s", len(lines), out.String())
	}

	// 1. Parse error -> -32700
	var r1 map[string]any
	_ = json.Unmarshal([]byte(lines[0]), &r1)
	errObj, _ := r1["error"].(map[string]any)
	if errObj == nil || errObj["code"] != float64(-32700) {
		t.Fatalf("expected -32700 parse error, got %s", lines[0])
	}

	// 2. ping -> result {}
	var r2 map[string]any
	_ = json.Unmarshal([]byte(lines[1]), &r2)
	if r2["id"] != float64(1) || r2["error"] != nil {
		t.Fatalf("unexpected ping response: %s", lines[1])
	}

	// 3 & 4. Empty id/item_id -> tool isError without hitting /api/v1/items/
	for _, rawLine := range lines[2:] {
		var resp map[string]any
		_ = json.Unmarshal([]byte(rawLine), &resp)
		res, _ := resp["result"].(map[string]any)
		if res == nil || res["isError"] != true {
			t.Fatalf("expected tool isError=true for empty ID, got %s", rawLine)
		}
	}
	if hitBareItems.Load() {
		t.Fatalf("empty ID tool calls must not hit /api/v1/items/")
	}
}
