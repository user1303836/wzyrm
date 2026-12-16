package main

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/user1303836/wzyrm/internal/model"
)

func cliResponse(status int, body string) (*http.Response, error) {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func TestCLIUniqueExportNamesFitAfterSuffix(t *testing.T) {
	used := make(map[string]bool)
	for _, name := range []string{
		strings.Repeat("a", 251) + ".wav", strings.Repeat("界", 125) + ".flac",
		strings.Repeat("a", 200) + "." + strings.Repeat("b", 300),
	} {
		var previous string
		for range 3 {
			got := uniqueExportFilename(name, "01MABCDE", used)
			if !utf8.ValidString(got) || len(got) > 255 || got == previous {
				t.Errorf("unsafe name length %d, duplicate=%v", len(got), got == previous)
			}
			if ext := filepath.Ext(name); len(ext) < 10 && filepath.Ext(got) != ext {
				t.Errorf("lost extension %s", ext)
			}
			previous = got
		}
	}
	if got := uniqueExportFilename(`C:\Projects\mix.wav`, "a", used); got != "mix.wav" {
		t.Errorf("expected a filename, got %q", got)
	}
	client := NewClient("https://fixture.test", "", "test")
	client.HTTP.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		return cliResponse(200, "copy")
	})
	dir := t.TempDir()
	att := model.Attachment{ID: "01MABCDE", Filename: strings.Repeat("b", 251) + ".wav", ContentURL: "/original"}
	for range 3 {
		if _, err := client.DownloadAttachment(t.Context(), att, dir); err != nil {
			t.Fatal(err)
		}
	}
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
