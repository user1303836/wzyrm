package main

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/user1303836/wzyrm/internal/model"
)

func cliResponse(status int, body string) (*http.Response, error) {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func TestExportIndexRespectsPermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix file modes")
	}
	path := filepath.Join(t.TempDir(), "notes.md")
	if err := os.WriteFile(path, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0640); err != nil {
		t.Fatal(err)
	}
	if err := writeExportIndex(path, "new"); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(path); err != nil || st.Mode().Perm() != 0640 {
		t.Errorf("export mode changed: %v (%v)", st, err)
	}
	if err := os.Chmod(path, 0400); err != nil {
		t.Fatal(err)
	}
	if err := writeExportIndex(path, "overwrite"); err == nil {
		t.Errorf("replaced read-only export")
	}
}

func TestExportDoesNotOverwriteThroughLinks(t *testing.T) {
	client := NewClient("https://fixture.test", "", "test")
	client.HTTP.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/api/v1/channels":
			return cliResponse(200, `[{"slug":"general","name":"General"}]`)
		case "/api/v1/channels/general/items":
			return cliResponse(200, `[{"id":"item","body":"new","attachments":[{"filename":"take.wav","content_url":"/take"}]}]`)
		default:
			return cliResponse(200, "new")
		}
	})
	for _, mode := range []string{"channel", "attachments", "markdown", "hardlink"} {
		t.Run(mode, func(t *testing.T) {
			out, other := t.TempDir(), t.TempDir()
			channel := filepath.Join(out, "general")
			if mode != "channel" {
				if err := os.Mkdir(channel, 0700); err != nil {
					t.Fatal(err)
				}
			}
			name := "general.md"
			if mode == "attachments" {
				name = "take.wav"
			}
			original := filepath.Join(other, name)
			if err := os.WriteFile(original, []byte("unrelated"), 0600); err != nil {
				t.Fatal(err)
			}
			var err error
			switch mode {
			case "channel":
				err = os.Symlink(other, channel)
			case "attachments":
				err = os.Symlink(other, filepath.Join(channel, "attachments"))
			case "markdown":
				err = os.Symlink(original, filepath.Join(channel, name))
			case "hardlink":
				err = os.Link(original, filepath.Join(channel, name))
			}
			if err != nil {
				t.Skipf("links unavailable: %v", err)
			}
			err = cmdExport(t.Context(), client, []string{out})
			if got, readErr := os.ReadFile(original); readErr != nil || string(got) != "unrelated" {
				t.Errorf("overwrote another file: %q, error=%v", got, readErr)
			}
			if mode == "hardlink" {
				got, readErr := os.ReadFile(filepath.Join(channel, name))
				if err != nil || readErr != nil || !strings.Contains(string(got), "new") {
					t.Fatalf("export failed: %v, %v", err, readErr)
				}
			} else if err == nil {
				t.Error("followed a symlink")
			}
		})
	}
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

func TestExportKeepsCanonicallyEquivalentFilenamesDistinct(t *testing.T) {
	client := NewClient("https://fixture.test", "", "test")
	client.HTTP.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/api/v1/channels":
			return cliResponse(200, `[{"slug":"audio","name":"Audio"}]`)
		case "/api/v1/channels/audio/items":
			return cliResponse(200, `[{"id":"item","attachments":[
				{"id":"a","filename":"Café.wav","content_url":"/one"},
				{"id":"b","filename":"Cafe\u0301.wav","content_url":"/two"}
			]}]`)
		case "/one", "/two":
			return cliResponse(200, req.URL.Path)
		}
		t.Fatalf("unexpected export request %s", req.URL)
		return nil, nil
	})
	dir := t.TempDir()
	if err := cmdExport(t.Context(), client, []string{dir}); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"Café.wav": "/one", "Cafe\u0301_b.wav": "/two"} {
		data, err := os.ReadFile(filepath.Join(dir, "audio", "attachments", name))
		if err != nil || string(data) != want {
			t.Errorf("exported %q: got %q, want %q (%v)", name, data, want, err)
		}
	}
}

func TestItemTablePreservesUTF8AtPreviewBoundary(t *testing.T) {
	prefix := strings.Repeat("a", 80)
	if got := itemTablePreview(prefix + "日本語"); got != prefix+"..." {
		t.Fatalf("invalid item listing %q", got)
	}
}

type countingReader struct {
	r io.Reader
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

func TestClientSendJSONFailsClosedOnOversizedBodies(t *testing.T) {
	client := NewClient("https://fixture.test", "", "test")
	client.MaxJSONResponseBytes = 1024

	// 1. Oversized 200 OK JSON fails closed at max+1 before json.Unmarshal.
	bigOK := `{"data":"` + strings.Repeat("a", 100*1024) + `"}`
	cr := &countingReader{r: strings.NewReader(bigOK)}
	client.HTTP.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(cr)}, nil
	})
	var decoded map[string]any
	err := client.doJSON(t.Context(), http.MethodGet, "/api/v1/search", nil, &decoded)
	if !errors.Is(err, ErrResponseTooLarge) {
		t.Fatalf("expected ErrResponseTooLarge on oversized 200 body, got %v", err)
	}
	if decoded != nil {
		t.Fatalf("json.Unmarshal should not have populated output on oversized response")
	}
	if cr.n > client.MaxJSONResponseBytes+1 {
		t.Fatalf("read %d bytes, expected at most %d", cr.n, client.MaxJSONResponseBytes+1)
	}

	// 2. Oversized 500 error body fails closed without reading or interpolating unbounded body.
	bigErr := strings.Repeat("E", 100*1024)
	crErr := &countingReader{r: strings.NewReader(bigErr)}
	client.HTTP.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 500, Body: io.NopCloser(crErr)}, nil
	})
	err = client.doJSON(t.Context(), http.MethodGet, "/api/v1/search", nil, &decoded)
	if !errors.Is(err, ErrResponseTooLarge) {
		t.Fatalf("expected ErrResponseTooLarge on oversized 500 body, got %v", err)
	}
	if crErr.n > client.MaxJSONResponseBytes+1 {
		t.Fatalf("read %d error bytes, expected at most %d", crErr.n, client.MaxJSONResponseBytes+1)
	}

	// 3. Under-cap error body is truncated cleanly on UTF-8 boundary when formatted.
	client.MaxJSONResponseBytes = 4096
	utfErr := strings.Repeat("🔥", 300) // 1200 bytes > maxErrorSnippetBytes
	client.HTTP.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		return cliResponse(502, utfErr)
	})
	err = client.doJSON(t.Context(), http.MethodGet, "/api/v1/search", nil, &decoded)
	if err == nil || !utf8.ValidString(err.Error()) || len(err.Error()) > maxErrorSnippetBytes+32 {
		t.Fatalf("expected valid bounded UTF-8 error snippet, got len=%d err=%v", len(err.Error()), err)
	}

	// 4. Exact-limit 200 OK body succeeds.
	exact := `{"ok":true}`
	client.MaxJSONResponseBytes = int64(len(exact))
	client.HTTP.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		return cliResponse(200, exact)
	})
	var okResp struct{ OK bool }
	if err := client.doJSON(t.Context(), http.MethodGet, "/api/v1/health", nil, &okResp); err != nil || !okResp.OK {
		t.Fatalf("exact-limit body failed: err=%v resp=%+v", err, okResp)
	}
}
