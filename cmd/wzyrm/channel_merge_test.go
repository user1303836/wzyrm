package main

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestChannelMergeCLI(t *testing.T) {
	client := NewClient("https://fixture.test", "", "test")
	var paths []string
	var payloads []map[string]any

	client.HTTP.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		paths = append(paths, req.Method+" "+req.URL.Path)
		raw, _ := io.ReadAll(req.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		payloads = append(payloads, body)

		switch req.URL.Path {
		case "/api/v1/channels/merge/preview":
			return cliResponse(200, `{"target_name":"Combined","target_slug":"combined","name_valid":true,"sources":[{"id":"c1","name":"Alpha","slug":"alpha","top_level_items":2},{"id":"c2","name":"Beta","slug":"beta","top_level_items":3}],"counts":{"top_level_items":5,"total_live_items":5,"pinned_items":1,"deleted_items":0,"threads":1,"attachments":2}}`)
		case "/api/v1/channels/merge":
			return cliResponse(200, `{"target_channel":{"id":"c3","name":"Combined","slug":"combined","item_count":5},"source_ids":["c1","c2"],"source_slugs":["alpha","beta"],"removed_channel_ids":["c1","c2"],"removed_channel_slugs":["alpha","beta"],"merged_channels":[{"id":"c1","name":"Alpha","slug":"alpha"},{"id":"c2","name":"Beta","slug":"beta"}],"counts":{"top_level_items":5,"total_live_items":5,"pinned_items":1,"deleted_items":0,"threads":1,"attachments":2}}`)
		}
		t.Fatalf("unexpected CLI request %s %s", req.Method, req.URL.Path)
		return nil, nil
	})

	if err := cmdChannel(t.Context(), client, []string{"merge", "#alpha", "beta", "--into", "Combined", "--dry-run"}, false); err != nil {
		t.Fatalf("dry-run merge failed: %v", err)
	}
	if err := cmdChannel(t.Context(), client, []string{"merge", "#alpha", "beta", "--into", "Combined", "--slug", "combined", "--icon", "layers", "--json"}, true); err != nil {
		t.Fatalf("merge --json failed: %v", err)
	}
	if err := cmdChannel(t.Context(), client, []string{"merge", "#alpha", "--into", "Combined"}, false); err == nil {
		t.Fatal("expected error with <2 source channels")
	}
	if err := cmdChannel(t.Context(), client, []string{"merge", "#alpha", "#beta"}, false); err == nil {
		t.Fatal("expected error when --into is omitted")
	}

	if len(paths) != 2 || paths[0] != "POST /api/v1/channels/merge/preview" || paths[1] != "POST /api/v1/channels/merge" {
		t.Fatalf("unexpected CLI HTTP calls: %v", paths)
	}
	srcs, _ := payloads[0]["source_channel_ids"].([]any)
	if len(srcs) != 2 || srcs[0] != "alpha" || srcs[1] != "beta" || payloads[0]["name"] != "Combined" {
		t.Fatalf("unexpected preview payload: %+v", payloads[0])
	}
	if payloads[1]["slug"] != "combined" || payloads[1]["icon"] != "layers" {
		t.Fatalf("unexpected execute payload: %+v", payloads[1])
	}
}

func TestChannelExportFollowsMergeRedirectCLI(t *testing.T) {
	client := NewClient("https://fixture.test", "", "test")
	client.HTTP.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/api/v1/channels":
			return cliResponse(200, `[{"id":"c-merged","slug":"cli-merged","name":"CLI Merged"}]`)
		case "/api/v1/channels/cli-a":
			return cliResponse(200, `{"id":"c-merged","slug":"cli-merged","name":"CLI Merged"}`)
		case "/api/v1/channels/cli-merged/items":
			return cliResponse(200, `[{"id":"it1","channel_id":"c-merged","channel_slug":"cli-merged","body":"merged export body","created_at":"2026-06-15T12:00:00Z"}]`)
		case "/api/v1/channels/missing":
			return cliResponse(404, `{"error":"not found"}`)
		}
		t.Fatalf("unexpected export request %s %s", req.Method, req.URL.Path)
		return nil, nil
	})

	outDir := t.TempDir()
	if err := cmdExport(t.Context(), client, []string{outDir, "--channel", "cli-a"}); err != nil {
		t.Fatalf("cmdExport redirected slug failed: %v", err)
	}
	md, err := os.ReadFile(filepath.Join(outDir, "cli-merged", "cli-merged.md"))
	if err != nil || !strings.Contains(string(md), "merged export body") {
		t.Fatalf("exported markdown missing merged item: %q, %v", string(md), err)
	}

	if err := cmdExport(t.Context(), client, []string{t.TempDir(), "--channel", "missing"}); err == nil {
		t.Fatal("expected error exporting nonexistent channel")
	}
}
