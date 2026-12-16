package main

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func cliResponse(status int, body string) (*http.Response, error) {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func TestExportRejectsUnconfirmedListing(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
	}{
		{"no response body", 200, ""},
		{"null response", 200, "null"},
		{"partial page", 206, "[]"},
		{"no content", 204, ""},
		{"repeated cursor", 200, "[" + strings.Repeat(`{"id":"same"},`, 199) + `{"id":"same"}]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := NewClient("https://fixture.test", "", "test")
			client.HTTP.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
				if req.URL.Path == "/api/v1/channels" {
					return cliResponse(200, `[{"slug":"general","name":"General"}]`)
				}
				return cliResponse(tc.status, tc.body)
			})
			dir := t.TempDir()
			if err := os.Mkdir(filepath.Join(dir, "general"), 0700); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, "general", "general.md")
			if err := os.WriteFile(path, []byte("previous export"), 0600); err != nil {
				t.Fatal(err)
			}
			err := cmdExport(t.Context(), client, []string{dir})
			got, readErr := os.ReadFile(path)
			if err == nil || readErr != nil || string(got) != "previous export" {
				t.Errorf("export error %v, previous Markdown now %d bytes (%v)", err, len(got), readErr)
			}
		})
	}
}
