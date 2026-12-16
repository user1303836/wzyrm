package main

import (
	"crypto/sha256"
	"fmt"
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

func TestCLIPastedHubAndAttachmentQueries(t *testing.T) {
	for _, base := range []string{"https://fixture.test/root", "https://fixture.test/root/?t=1#channel/music"} {
		client := NewClient(base, "", "test")
		client.HTTP.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
			q := req.URL.Query()
			if req.URL.Path != "/root/content" || q.Get("version") != "2" || q.Get("download") != "1" || q.Has("t") {
				t.Errorf("incorrect request %s", req.URL)
			}
			return cliResponse(200, "bytes")
		})
		_, err := client.DownloadAttachment(t.Context(), model.Attachment{Filename: "take.wav", ContentURL: "/content?version=2"}, t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestPostRequiresVerifiedUpload(t *testing.T) {
	for _, mode := range []string{"short ack", "wrong hash", "missing ack", "wrong id", "open", "replaced source", "lost patch response", "ok"} {
		t.Run(mode, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "mix.wav")
			if err := os.WriteFile(path, []byte("audio"), 0600); err != nil {
				t.Fatal(err)
			}
			const progress = `{"id":"up","status":"open","received_bytes":5}`
			client := NewClient("https://fixture.test", "", "test")
			posts, patches := 0, 0
			client.HTTP.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
				switch req.URL.Path {
				case "/api/v1/uploads":
					return cliResponse(201, `{"id":"up","status":"open"}`)
				case "/api/v1/uploads/up":
					if req.Method == http.MethodGet {
						return cliResponse(200, progress)
					}
					patches++
					if mode == "short ack" {
						return cliResponse(200, `{"id":"up","status":"open","received_bytes":2}`)
					}
					if mode == "lost patch response" {
						return nil, io.ErrUnexpectedEOF
					}
					if mode == "replaced source" {
						if err := os.Rename(path, path+".prior"); err != nil {
							t.Fatal(err)
						}
						if err := os.WriteFile(path, []byte("newer"), 0600); err != nil {
							t.Fatal(err)
						}
					}
					return cliResponse(200, progress)
				case "/api/v1/uploads/up/complete":
					id, status, content := "up", "complete", "audio"
					switch mode {
					case "wrong hash":
						content = "other"
					case "missing ack":
						return cliResponse(200, "{}")
					case "wrong id":
						id = "another"
					case "open":
						status = "open"
					}
					return cliResponse(200, fmt.Sprintf(`{"id":%q,"status":%q,"received_bytes":5,"sha256":"%x"}`,
						id, status, sha256.Sum256([]byte(content))))
				case "/api/v1/channels/general/items":
					posts++
					return cliResponse(201, `{"id":"saved"}`)
				default:
					t.Fatalf("unexpected route %s", req.URL)
					return nil, io.ErrUnexpectedEOF
				}
			})
			err := cmdPost(t.Context(), client, []string{"general", "--file", path}, false)
			if mode == "ok" || mode == "lost patch response" {
				if err != nil || posts != 1 || patches != 1 {
					t.Fatalf("posts=%d patches=%d error=%v", posts, patches, err)
				}
			} else if err == nil || posts != 0 {
				t.Fatalf("post accepted an unverified upload, posts=%d error=%v", posts, err)
			}
		})
	}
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
