package api

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/user1303836/wzyrm/internal/backup"
	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/model"
)

// Opt in after embedding ui/dist, with Playwright on Node's module path.
func TestGuidedBackupBrowser(t *testing.T) {
	if os.Getenv("WZYRM_TEST_BACKUP_BROWSER") != "1" {
		t.Skip("requires the built UI and Playwright")
	}
	providers := map[string][]string{
		"GDRIVE":   {"oauth2.googleapis.com", "www.googleapis.com"},
		"DROPBOX":  {"api.dropboxapi.com", "content.dropboxapi.com"},
		"ONEDRIVE": {"login.microsoftonline.com", "graph.microsoft.com"},
	}
	for name := range providers {
		t.Setenv("WZYRM_"+name+"_CLIENT_ID", "")
		t.Setenv("WZYRM_"+name+"_CLIENT_SECRET", "")
	}
	hub := func(seed bool, legacy string) string {
		server := httptest.NewUnstartedServer(nil)
		t.Setenv("WZYRM_BACKUP_OAUTH_BASE_URL", "http://"+server.Listener.Addr().String())
		s, database := newTestServer(t)
		const origin = "https://studio.example.ts.net"
		s.SetTailscaleProbe(func(context.Context) model.TailscaleStatus {
			return model.TailscaleStatus{Connected: true, ServeActive: true, ServeURL: origin, DNSName: "studio.example.ts.net"}
		})
		s.pairingTransport = serveHealth(t, s.Handler(), origin)
		if seed {
			ch, err := database.GetChannel(t.Context(), "general")
			if err != nil {
				t.Fatal(err)
			}
			for n := 1; n <= 98; n++ {
				if _, _, err := database.CreateItem(t.Context(), db.CreateItemInput{ChannelID: ch.ID, Body: fmt.Sprintf("Studio note %d", n)}); err != nil {
					t.Fatal(err)
				}
			}
			uploadFileItem(t, s.Handler(), "general", "studio-take.bin", []byte("test-original-audio"), "Recovery session")
		}
		if legacy != "" {
			browserLegacyFixture(t, s, legacy)
		}
		server.Config.Handler = s.Handler()
		server.Start()
		t.Cleanup(server.Close)
		return server.URL
	}
	cmd := exec.CommandContext(t.Context(), "node", "--test", "tests/browser/backups.test.mjs")
	cmd.Dir = filepath.Join("..", "..", "ui")
	root := t.TempDir()
	cmd.Env = append(os.Environ(), "WZYRM_TEST_SOURCE="+hub(true, ""), "WZYRM_TEST_TARGET="+hub(false, ""), "WZYRM_TEST_ROOT="+root,
		"WZYRM_TEST_LEGACY="+hub(true, filepath.Join(root, "Older copy")))
	mock := browserTransport{local: http.DefaultTransport, hosts: make(map[string]string)}
	for name, hosts := range providers {
		t.Setenv("WZYRM_"+name+"_CLIENT_ID", "desktop-test")
		cmd.Env = append(cmd.Env, "WZYRM_TEST_"+name+"_SOURCE="+hub(true, ""), "WZYRM_TEST_"+name+"_TARGET="+hub(false, ""))
		provider := httptest.NewServer(&browserDrive{files: make(map[string][]byte)})
		t.Cleanup(provider.Close)
		for _, host := range hosts {
			mock.hosts[host] = provider.Listener.Addr().String()
		}
	}
	previous := http.DefaultTransport
	http.DefaultTransport = mock
	defer func() { http.DefaultTransport = previous }()
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("browser test failed: %v\n%s", err, out)
	} else {
		t.Logf("\n%s", out)
	}
}

func browserLegacyFixture(t *testing.T, s *Server, dir string) {
	t.Helper()
	ctx := t.Context()
	cfg, _ := json.Marshal(map[string]any{"destination": dir, "enabled": true, "interval_hours": 12})
	if err := s.db.SetMeta(ctx, backup.ConfigMetaKey, string(cfg)); err != nil {
		t.Fatal(err)
	}
	const name = "wzyrm-20251201-123456.db"
	root := filepath.Join(dir, "wzyrm-backup")
	path := filepath.Join(root, "snapshots", name)
	if err := s.db.VacuumInto(ctx, path); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lib, err := s.db.LibraryID(ctx)
	if err != nil {
		t.Fatal(err)
	}
	manifest, _ := json.Marshal(map[string]string{"library_id": lib, "version": "0.3.2", "latest_snapshot": name, "db_sha256": fmt.Sprintf("%x", sha256.Sum256(data))})
	if err := os.WriteFile(filepath.Join(root, "manifest.json"), manifest, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.CopyFS(filepath.Join(root, "blobs"), os.DirFS(s.store.CurrentBlobDir())); err != nil {
		t.Fatal(err)
	}
}

type browserTransport struct {
	hosts map[string]string
	local http.RoundTripper
}

func (b browserTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if target, ok := b.hosts[r.URL.Host]; ok {
		clone := r.Clone(r.Context())
		clone.URL.Scheme, clone.URL.Host = "http", target
		clone.Host = target
		return b.local.RoundTrip(clone)
	}
	return nil, fmt.Errorf("unexpected external host in browser test")
}

type browserDrive struct {
	mu     sync.Mutex
	files  map[string][]byte
	folder bool
}

func (d *browserDrive) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	defer d.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	path := r.URL.Path
	if strings.HasSuffix(path, "/token") && r.FormValue("code") == "browser-test" && r.FormValue("code_verifier") != "" {
		io.WriteString(w, `{"access_token":"browser-access","refresh_token":"browser-refresh","token_type":"Bearer","expires_in":3600}`)
		return
	}
	if r.Header.Get("Authorization") != "Bearer browser-access" {
		w.WriteHeader(401)
		return
	}
	reply := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	meta := func(key string) map[string]any {
		file := map[string]any{"name": key, "id": key, "size": len(d.files[key])}
		switch {
		case strings.HasPrefix(path, "/2/"):
			file[".tag"], file["rev"] = "file", "rev"
		case strings.HasPrefix(path, "/v1.0/"):
			file["eTag"] = "v1"
		default:
			file["size"], file["version"] = fmt.Sprint(len(d.files[key])), "1"
		}
		return file
	}
	list := func() []map[string]any {
		entries := []map[string]any{}
		for key := range d.files {
			entries = append(entries, meta(key))
		}
		return entries
	}
	put := func(name string, data io.Reader) {
		d.files[name], _ = io.ReadAll(io.LimitReader(data, 5<<20))
		reply(meta(name))
	}
	const graph = "/v1.0/me/drive/items/"
	switch {
	case path == "/2/users/get_current_account":
		io.WriteString(w, `{"account_id":"demo","email":"studio@example.test"}`)
	case path == "/2/users/get_space_usage":
		io.WriteString(w, `{"used":1,"allocation":{"allocated":3000000000}}`)
	case path == "/2/files/list_folder":
		reply(map[string]any{"entries": list(), "has_more": false})
	case path == "/2/files/upload" || path == "/2/files/download":
		var arg struct{ Path string }
		_ = json.Unmarshal([]byte(r.Header.Get("Dropbox-API-Arg")), &arg)
		name := strings.TrimPrefix(arg.Path, "/")
		if path == "/2/files/upload" {
			put(name, r.Body)
		} else {
			_, _ = w.Write(d.files[name])
		}
	case path == "/drive/v3/about":
		io.WriteString(w, `{"user":{"permissionId":"demo","emailAddress":"studio@example.test"}}`)
	case path == "/drive/v3/files" && r.Method == "POST":
		d.folder = true
		io.WriteString(w, `{"id":"folder"}`)
	case path == "/drive/v3/files" && strings.Contains(r.URL.Query().Get("q"), "appProperties"):
		if d.folder {
			io.WriteString(w, `{"files":[{"id":"folder"}]}`)
		} else {
			io.WriteString(w, `{"files":[]}`)
		}
	case path == "/drive/v3/files":
		reply(map[string]any{"files": list()})
	case strings.HasPrefix(path, "/drive/v3/files/"):
		_, _ = w.Write(d.files[strings.TrimPrefix(path, "/drive/v3/files/")])
	case path == "/upload/drive/v3/files":
		_, params, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		parts := multipart.NewReader(r.Body, params["boundary"])
		header, err := parts.NextPart()
		var arg struct{ Name string }
		if err != nil || json.NewDecoder(header).Decode(&arg) != nil {
			w.WriteHeader(400)
			return
		}
		payload, err := parts.NextPart()
		if err != nil {
			w.WriteHeader(400)
			return
		}
		put(arg.Name, payload)
	case path == "/v1.0/me/drive/special/approot":
		io.WriteString(w, `{"id":"root","parentReference":{"driveId":"demo"},"createdBy":{"user":{"displayName":"studio@example.test"}}}`)
	case path == graph+"root/children":
		reply(map[string]any{"value": list()})
	case strings.HasPrefix(path, graph+"root:/"):
		put(strings.TrimSuffix(strings.TrimPrefix(path, graph+"root:/"), ":/content"), r.Body)
	case strings.HasPrefix(path, graph):
		_, _ = w.Write(d.files[strings.TrimSuffix(strings.TrimPrefix(path, graph), "/content")])
	default:
		w.WriteHeader(404)
	}
}
