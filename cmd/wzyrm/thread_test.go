package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestThreadLookupForCLIAndMCP(t *testing.T) {
	client := NewClient("https://fixture.test", "", "test")
	var requests, withPaths int
	client.HTTP.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/api/v1/channels/visual/threads":
			return cliResponse(200, `[{"id":"abc","title":"Website-redesign"},{"id":"reply","title":"Website-redesign","parent_item_id":"p"},{"id":"x","title":"dup"},{"id":"y","title":"DUP"}]`)
		case "/api/v1/channels/visual/items":
			if req.URL.Query().Get("thread_id") != "abc" {
				t.Errorf("unscoped list %s", req.URL)
			}
			requests++
			if req.URL.Query().Get("include_paths") == "true" {
				withPaths++
				return cliResponse(200, `[{"id":"ref","thread_id":"abc","attachments":[{"filename":"landing.png","local_path":"/studio/landing.png","content_url":"/api/v1/attachments/f/content"}]}]`)
			}
			return cliResponse(200, `[{"id":"ref","thread_id":"abc","attachments":[{"filename":"landing.png","content_url":"/api/v1/attachments/f/content"}]}]`)
		}
		t.Fatalf("unexpected request %s", req.URL)
		return nil, nil
	})
	for _, key := range []string{"abc", "website-redesign"} {
		if err := cmdLS(t.Context(), client, []string{"#visual", "--thread", key, "--json"}, false); err != nil {
			t.Fatal(err)
		}
	}
	if err := cmdLS(t.Context(), client, []string{"visual", "--thread", "abc", "--paths"}, false); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"missing", "dup"} {
		if err := cmdLS(t.Context(), client, []string{"visual", "--thread", key}, true); err == nil {
			t.Fatal("accepted", key)
		}
	}
	got, err := invokeMCPTool(t.Context(), client, "get_channel_items", map[string]any{"channel": "#visual", "thread": "website-redesign", "include_paths": true})
	data, _ := json.Marshal(got)
	if err != nil || !strings.Contains(string(data), "landing.png") || !strings.Contains(string(data), "/api/v1/attachments/f/content") || !strings.Contains(string(data), "/studio/landing.png") || requests != 4 || withPaths != 2 {
		t.Fatal(err, string(data), requests)
	}
}
