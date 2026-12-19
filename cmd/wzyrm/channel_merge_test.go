package main

import (
	"encoding/json"
	"io"
	"net/http"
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
