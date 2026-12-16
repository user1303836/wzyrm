package backup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/oauth2"

	"github.com/user1303836/wzyrm/internal/db"
)

const testAccess = "opaque-test-access-010234"
const testRefresh = "opaque-test-refresh-010234"

type mockCloud struct {
	t                                                *testing.T
	id                                               string
	mu                                               sync.Mutex
	server                                           *httptest.Server
	download                                         *httptest.Server
	active                                           *Manager
	challenge                                        string
	account                                          string
	folder                                           bool
	files                                            map[string][]byte
	rev                                              map[string]int
	gets, puts                                       map[string]int
	quota, expired, loseAck, failDelete, refuseToken bool
	delayPoint, loseDeleteAck                        bool
	hiddenPoint                                      string
	refreshes                                        int
	stalled, release                                 chan struct{}
	stallRead                                        bool
	minimalAppRoot                                   bool
}

func newMockCloud(t *testing.T, id string) *mockCloud {
	t.Helper()
	c := &mockCloud{t: t, id: id, account: "studio-account", files: map[string][]byte{}, rev: map[string]int{}, gets: map[string]int{}, puts: map[string]int{}}
	c.server = httptest.NewServer(c)
	t.Cleanup(c.server.Close)
	if id == oneDrive {
		c.download = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "" {
				t.Error("Graph bearer token was forwarded to a download URL")
			}
			c.mu.Lock()
			defer c.mu.Unlock()
			data, ok := c.files[strings.TrimPrefix(r.URL.Path, "/")]
			if !ok {
				w.WriteHeader(404)
				return
			}
			_, _ = w.Write(data)
		}))
		t.Cleanup(c.download.Close)
	}
	return c
}

func (c *mockCloud) install(m *Manager) {
	p := m.oauth.providers[c.id]
	p.Configured = true
	p.config.ClientID = "public-client"
	p.config.ClientSecret = ""
	p.config.RedirectURL = c.server.URL + "/callback"
	p.config.Endpoint.AuthURL = c.server.URL + "/authorize"
	p.config.Endpoint.TokenURL = c.server.URL + "/token"
	p.api = c.server.URL + "/api"
	p.content = c.server.URL + "/content"
	if c.download != nil {
		m.oauth.client.Transport = c.download.Client().Transport
	}
	c.mu.Lock()
	c.active = m
	c.mu.Unlock()
}

func (c *mockCloud) signIn(m *Manager) string {
	c.t.Helper()
	c.install(m)
	flow, err := m.StartSignIn(c.id)
	check(c.t, err)
	u, err := url.Parse(flow.URL)
	check(c.t, err)
	if err := m.FinishSignIn(c.t.Context(), c.id, randomID(), "wrong"); err == nil {
		c.t.Fatal("accepted unknown state")
	}
	resp, err := c.server.Client().Get(flow.URL)
	check(c.t, err)
	resp.Body.Close()
	if resp.StatusCode != 200 {
		c.t.Fatal("mock sign-in failed", resp.StatusCode)
	}
	status, err := m.SignInStatus(flow.ConnectionID)
	check(c.t, err)
	if !status.Connected || status.Account == "" {
		c.t.Fatal("missing sign-in status")
	}
	raw, _ := json.Marshal(status)
	assertOpaque(c.t, raw, testAccess, testRefresh)
	if err := m.FinishSignIn(c.t.Context(), c.id, u.Query().Get("state"), "replay"); err == nil {
		c.t.Fatal("replayed authorization")
	}
	return flow.ConnectionID
}

func (c *mockCloud) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	q, path := r.URL.Query(), r.URL.Path
	w.Header().Set("Content-Type", "application/json")
	reply := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	if path == "/callback" {
		c.mu.Lock()
		m := c.active
		c.mu.Unlock()
		if err := m.FinishSignIn(r.Context(), c.id, q.Get("state"), q.Get("code")); err != nil {
			w.WriteHeader(400)
		}
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if path == "/authorize" {
		if q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" || q.Get("state") == "" ||
			q.Get("response_type") != "code" || q.Get("client_id") != "public-client" || q.Get("redirect_uri") != c.server.URL+"/callback" {
			c.t.Error("incomplete PKCE request")
		}
		scope := q.Get("scope")
		switch c.id {
		case google:
			if scope != "https://www.googleapis.com/auth/drive.file" || q.Get("access_type") != "offline" {
				c.t.Error("wrong Drive scope or access type")
			}
		case dropbox:
			if q.Get("token_access_type") != "offline" || !strings.Contains(scope, "files.content.read") || !strings.Contains(scope, "files.content.write") {
				c.t.Error("wrong Dropbox permissions")
			}
		case oneDrive:
			if scope != "offline_access Files.ReadWrite.AppFolder" {
				c.t.Error("wrong Graph scope")
			}
		}
		c.challenge = q.Get("code_challenge")
		http.Redirect(w, r, q.Get("redirect_uri")+"?code=browser-code&state="+q.Get("state"), http.StatusFound)
		return
	}
	if path == "/token" {
		if r.Method != "POST" || r.FormValue("client_id") != "public-client" {
			c.t.Error("wrong token endpoint request")
		}
		switch r.FormValue("grant_type") {
		case "authorization_code":
			if r.FormValue("code") != "browser-code" || r.FormValue("redirect_uri") != c.server.URL+"/callback" || oauth2.S256ChallengeFromVerifier(r.FormValue("code_verifier")) != c.challenge {
				c.t.Error("wrong code verifier")
			}
		case "refresh_token":
			if c.refuseToken || r.FormValue("refresh_token") != testRefresh {
				http.Error(w, testRefresh, 400)
				return
			}
			c.refreshes++
			c.expired = false
		default:
			c.t.Error("unexpected token grant")
		}
		reply(map[string]any{"access_token": testAccess, "refresh_token": testRefresh, "expires_in": 3600, "token_type": "Bearer"})
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+testAccess || c.expired {
		http.Error(w, testAccess, 401)
		return
	}
	if path == "/api/about" && c.id == google {
		reply(map[string]any{"user": map[string]string{"permissionId": c.account, "emailAddress": "someone@example.test"}, "storageQuota": map[string]string{"limit": "3000000000", "usage": "1"}})
		return
	}
	if path == "/api/users/get_current_account" && c.id == dropbox {
		reply(map[string]any{"account_id": c.account, "email": "someone@example.test"})
		return
	}
	if path == "/api/users/get_space_usage" && c.id == dropbox {
		reply(map[string]any{"used": 1, "allocation": map[string]int{"allocated": 3000000000}})
		return
	}
	if path == "/api/me/drive/special/approot" && c.id == oneDrive {
		if c.minimalAppRoot {
			id := "app-root"
			if c.account != "studio-account" {
				id = "different-root"
			}
			reply(map[string]any{"id": id, "specialFolder": map[string]string{"name": "approot"}})
			return
		}
		reply(map[string]any{"id": "app-root", "parentReference": map[string]string{"driveId": c.account}, "createdBy": map[string]any{"user": map[string]string{"displayName": "Studio"}}})
		return
	}
	var op, name string
	var data []byte
	switch c.id {
	case google:
		switch {
		case path == "/api/files" && r.Method == "GET":
			if strings.Contains(q.Get("q"), "appProperties") {
				files := []map[string]string{}
				if c.folder {
					files = append(files, map[string]string{"id": "root-id"})
				}
				reply(map[string]any{"files": files})
				return
			}
			if !strings.Contains(q.Get("q"), "'root-id' in parents") || !strings.Contains(q.Get("q"), "trashed = false") || q.Get("spaces") != "drive" {
				c.t.Error("wrong Google Drive folder")
			}
			op = "list"
		case path == "/api/files" && r.Method == "POST":
			var meta struct {
				AppProperties map[string]string
				MimeType      string
			}
			if json.NewDecoder(r.Body).Decode(&meta) != nil || meta.AppProperties["wzyrm"] != "backups-v1" || meta.MimeType != "application/vnd.google-apps.folder" {
				c.t.Error("wrong folder metadata")
			}
			c.folder = true
			reply(map[string]string{"id": "root-id"})
			return
		case path == "/content/files" && r.Method == "POST":
			kind, params, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
			if kind != "multipart/related" || q.Get("uploadType") != "multipart" {
				c.t.Error("wrong Google upload type")
			}
			reader := multipart.NewReader(r.Body, params["boundary"])
			meta, err := reader.NextPart()
			var f struct {
				Name    string
				Parents []string
			}
			if err != nil || json.NewDecoder(meta).Decode(&f) != nil || len(f.Parents) != 1 || f.Parents[0] != "root-id" {
				c.t.Error("unexpected upload metadata")
				w.WriteHeader(400)
				return
			}
			part, err := reader.NextPart()
			if err != nil {
				c.t.Error("missing content part")
				w.WriteHeader(400)
				return
			}
			data, _ = io.ReadAll(part)
			name, op = f.Name, "put"
		case strings.HasPrefix(path, "/content/files/") && r.Method == "PATCH":
			name, op = strings.TrimPrefix(path, "/content/files/id-"), "put"
			data, _ = io.ReadAll(r.Body)
		case strings.HasPrefix(path, "/api/files/"):
			name = strings.TrimPrefix(path, "/api/files/id-")
			if r.Method == "DELETE" {
				op = "delete"
			} else if q.Get("alt") == "media" {
				op = "get"
			}
		}
	case dropbox:
		var arg struct{ Path, Cursor, Mode string }
		switch path {
		case "/api/files/list_folder", "/api/files/list_folder/continue":
			if json.NewDecoder(r.Body).Decode(&arg) != nil || arg.Path != "" {
				c.t.Error("expected App Folder root")
			}
			if strings.HasSuffix(path, "continue") {
				q.Set("pageToken", arg.Cursor)
			}
			op = "list"
		case "/content/files/upload", "/content/files/download":
			if json.Unmarshal([]byte(r.Header.Get("Dropbox-API-Arg")), &arg) != nil {
				c.t.Error("invalid Dropbox-API-Arg")
			}
			name = strings.TrimPrefix(arg.Path, "/")
			op = "get"
			if path == "/content/files/upload" {
				if arg.Mode != "overwrite" || r.Header.Get("Content-Type") != "application/octet-stream" {
					c.t.Error("wrong Dropbox upload mode")
				}
				op = "put"
				data, _ = io.ReadAll(r.Body)
			}
		case "/api/files/delete_v2":
			_ = json.NewDecoder(r.Body).Decode(&arg)
			name, op = strings.TrimPrefix(arg.Path, "/"), "delete"
		}
	case oneDrive:
		const base = "/api/me/drive/items/"
		switch {
		case path == base+"app-root/children":
			op = "list"
		case strings.HasPrefix(path, base+"app-root:/") && r.Method == "PUT":
			name, op = strings.TrimSuffix(strings.TrimPrefix(path, base+"app-root:/"), ":/content"), "put"
			data, _ = io.ReadAll(r.Body)
		case strings.HasPrefix(path, base+"id-"):
			name, op = strings.TrimSuffix(strings.TrimPrefix(path, base+"id-"), "/content"), "get"
			if r.Method == "DELETE" {
				op = "delete"
			}
		}
	}
	metadata := func(name string) map[string]any {
		rev := strconv.Itoa(c.rev[name])
		o := map[string]any{"name": name, "id": "id-" + name, "size": len(c.files[name])}
		switch c.id {
		case google:
			o["size"], o["version"], o["md5Checksum"] = fmt.Sprint(len(c.files[name])), rev, "etag-"+rev
		case dropbox:
			o[".tag"], o["rev"] = "file", rev
		case oneDrive:
			o["eTag"] = rev
		}
		return o
	}
	if op == "list" {
		files := []map[string]any{}
		first := q.Get("pageToken") == ""
		if !first {
			for name := range c.files {
				if c.hiddenPoint == name {
					c.hiddenPoint = ""
					continue
				}
				files = append(files, metadata(name))
			}
		}
		switch c.id {
		case google:
			page := map[string]any{"files": files}
			if first {
				page["nextPageToken"] = "next"
			}
			reply(page)
		case dropbox:
			reply(map[string]any{"entries": files, "has_more": first, "cursor": "next"})
		case oneDrive:
			page := map[string]any{"value": files}
			if first {
				page["@odata.nextLink"] = c.server.URL + path + "?pageToken=next"
			}
			reply(page)
		}
		return
	}
	if !objectName.MatchString(name) {
		c.t.Errorf("unexpected %s request to mock provider", r.Method)
		w.WriteHeader(400)
		return
	}
	if c.stalled != nil && (op == "put" || c.stallRead && op == "get" && name[len(name)-65] == 'b') {
		close(c.stalled)
		c.stalled = nil
		<-c.release
	}
	switch op {
	case "put":
		if c.quota {
			http.Error(w, "insufficient_space "+testAccess, 507)
			return
		}
		if len(data) > blockSize+overhead || len(data) < overhead {
			c.t.Error("invalid ciphertext size")
		}
		c.files[name] = data
		c.rev[name]++
		c.puts[name]++
		if c.delayPoint && name[len(name)-65] == 'p' {
			c.delayPoint, c.hiddenPoint = false, name
		}
		if c.loseAck && name[len(name)-65] == 'p' {
			c.loseAck = false
			http.Error(w, testRefresh, 503)
			return
		}
		reply(metadata(name))
	case "get":
		c.gets[name]++
		if c.download != nil {
			http.Redirect(w, r, c.download.URL+"/"+name, http.StatusFound)
			return
		}
		if data, ok := c.files[name]; ok {
			_, _ = w.Write(data)
		} else {
			w.WriteHeader(404)
		}
	case "delete":
		if c.failDelete {
			http.Error(w, testRefresh, 503)
			return
		}
		delete(c.files, name)
		if c.loseDeleteAck {
			c.loseDeleteAck = false
			w.WriteHeader(503)
			return
		}
		w.WriteHeader(204)
	default:
		c.t.Error("invalid operation")
		w.WriteHeader(400)
	}
}
func (c *mockCloud) configure(m *Manager) Setup {
	c.t.Helper()
	session := c.signIn(m)
	req := Setup{BackupConfig: BackupConfig{Provider: c.id, IncludeLinkedOriginals: true, Enabled: true}, ConnectionID: session, RecoveryKey: m.IssueKey(), KeySaved: true}
	review, err := m.Review(c.t.Context(), req)
	check(c.t, err)
	if review.Account == "" || c.id != oneDrive && review.AvailableBytes == nil {
		c.t.Fatal("account review missing")
	}
	st, err := m.Configure(c.t.Context(), req)
	check(c.t, err)
	if st.LastSuccessAt != nil || st.Label != review.Account {
		c.t.Fatal("account or initial status mismatch")
	}
	return req
}

func (c *mockCloud) change(fn func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	fn()
}

func (c *mockCloud) audit(key, lib string) (int, int, int) {
	c.t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	var uploads, reads, points int
	for name, data := range c.files {
		assertOpaque(c.t, data, key, lib, testAccess, testRefresh)
		switch name[len(name)-65] {
		case 'b':
			uploads += c.puts[name]
			reads += c.gets[name]
		case 'p':
			points++
		}
	}
	return uploads, reads, points
}

func TestProviderDisasterRecovery(t *testing.T) {
	for _, id := range []string{google, dropbox, oneDrive} {
		t.Run(id, func(t *testing.T) {
			ctx := t.Context()
			cloud := newMockCloud(t, id)
			src := backupHub(t)
			lib := syntheticLibrary(t, src)
			req := cloud.configure(src)
			st, first, err := src.Run(ctx)
			check(t, err)
			if st.VerificationLevel != "cloud_verified" || st.ProtectedBlobs != 2 || st.Coverage.LinkedIncluded != 1 {
				t.Fatal("missing cloud proof", st)
			}
			uploads, reads, points := cloud.audit(req.RecoveryKey, lib.lib)
			if uploads != 4 || reads != uploads || points != 1 {
				t.Fatal("lost block or readback", uploads, reads, points)
			}
			updated := "Keep both takes, move to the next channel"
			_, _, err = src.db.UpdateItem(ctx, lib.reply, db.UpdateItemInput{Body: &updated}, "test")
			check(t, err)
			cloud.change(func() { cloud.expired = true })
			restarted := NewManager(src.cfg, src.db, src.store)
			cloud.install(restarted)
			st, second, err := restarted.Run(ctx)
			check(t, err)
			if after, gets, n := cloud.audit(req.RecoveryKey, lib.lib); after != uploads || gets != reads || n != 2 || cloud.refreshes != 1 {
				t.Fatal("unchanged media was read or uploaded, refresh failed, or wrong point count", after, gets, n)
			}
			if st.LastSuccessAt == nil || second.LatestSnapshot == first.LatestSnapshot {
				t.Fatal("second backup missing")
			}
			st, err = restarted.Verify(ctx)
			check(t, err)
			if _, gets, _ := cloud.audit(req.RecoveryKey, lib.lib); gets != reads+uploads {
				t.Fatal("deep check did not read each shared original exactly once")
			}
			raw, _ := json.Marshal(st)
			assertOpaque(t, raw, req.RecoveryKey, testAccess, testRefresh)
			dbPath := filepath.Join(t.TempDir(), "inspect.db")
			check(t, src.db.VacuumInto(ctx, dbPath))
			dbBytes, err := os.ReadFile(dbPath)
			check(t, err)
			for _, secret := range []string{req.RecoveryKey, testAccess, testRefresh} {
				if bytes.Contains(dbBytes, []byte(secret)) {
					t.Fatal("secret in database")
				}
			}
			check(t, restarted.Disconnect(ctx))
			if restarted.ShouldRunScheduled(ctx) || restarted.Status(ctx).Destination != "" {
				t.Fatal("still configured")
			}
			if _, err := restarted.readSecret(st.KeyID); err == nil {
				t.Fatal("secret remained after disconnect")
			}
			if _, _, count := cloud.audit(req.RecoveryKey, lib.lib); count != 2 {
				t.Fatal("disconnect removed cloud backups")
			}
			lib.takeOffline(t, src)
			dst := backupHub(t)
			conn := cloud.signIn(dst)
			source := Source{Provider: id, ConnectionID: conn, RecoveryKey: NewRecoveryKey()}
			if got := dst.InspectSource(ctx, source); got.Found || got.Error == "" {
				t.Fatal("wrong key was accepted")
			}
			source.RecoveryKey = req.RecoveryKey
			view := dst.InspectSource(ctx, source)
			if !view.Found || len(view.Snapshots) != 2 || view.Snapshots[0].Filename != second.LatestSnapshot || view.LibraryID != lib.lib {
				t.Fatal("could not rediscover remote files", view)
			}
			res, err := dst.Recover(ctx, RestoreRequest{Source: source, LibraryID: view.LibraryID, Snapshot: view.Snapshots[0].Filename, Target: &view.Target})
			check(t, err)
			if res.VerificationLevel != "restore_tested" || !res.OK {
				t.Fatal("recovery did not complete")
			}
			lib.checkRestored(t, dst)
			reply, err := dst.db.GetItem(ctx, lib.reply)
			check(t, err)
			if reply.Body != updated {
				t.Fatal("wrong snapshot recovered")
			}
		})
	}
}

func TestOneDriveWithMinimalAppFolderMetadata(t *testing.T) {
	ctx := t.Context()
	cloud := newMockCloud(t, oneDrive)
	cloud.change(func() { cloud.minimalAppRoot = true })
	src, _, _ := backupFixture(t)
	setup := cloud.configure(src)
	first, point, err := src.Run(ctx)
	check(t, err)
	cloud.change(func() { cloud.account = "another-drive" })
	failed, _, err := src.Run(ctx)
	if !errors.Is(err, errAccount) || !failed.LastSuccessAt.Equal(*first.LastSuccessAt) {
		t.Fatal("silently switched app folders")
	}
	cloud.change(func() { cloud.account = "studio-account" })
	dst := backupHub(t)
	source := Source{Provider: oneDrive, ConnectionID: cloud.signIn(dst), RecoveryKey: setup.RecoveryKey}
	_, err = dst.Recover(ctx, RestoreRequest{Source: source, LibraryID: point.LibraryID, Snapshot: point.LatestSnapshot})
	check(t, err)
}

func TestProviderResilienceAndRetention(t *testing.T) {
	ctx := t.Context()
	var logs bytes.Buffer
	defer log.SetOutput(log.Writer())
	log.SetOutput(&logs)
	cloud := newMockCloud(t, dropbox)
	m, _, hash := backupFixture(t)
	req := cloud.configure(m)
	st, first, err := m.Run(ctx)
	check(t, err)
	if first.BlobCount != 1 {
		t.Fatal("expected one original")
	}
	assertFailure := func(want error) {
		t.Helper()
		failed, _, err := m.Run(ctx)
		if !errors.Is(err, want) || failed.LastStatus != "failed" || failed.LastError == "" || !failed.LastSuccessAt.Equal(*st.LastSuccessAt) || failed.RetryAt == nil || m.ShouldRunScheduled(ctx) {
			t.Fatal("previous success lost or failed operation hidden", failed, err)
		}
		raw, _ := json.Marshal(failed)
		assertOpaque(t, raw, req.RecoveryKey, testRefresh, testAccess)
	}
	cloud.change(func() { cloud.quota = true })
	assertFailure(errQuota)
	failed := m.Status(ctx)
	afterCheck, err := m.Verify(ctx)
	check(t, err)
	if afterCheck.LastError == "" || afterCheck.LastStatus != "failed" || !afterCheck.LastAttemptAt.Equal(*failed.LastAttemptAt) ||
		!afterCheck.RetryAt.Equal(*failed.RetryAt) || !afterCheck.LastSuccessAt.Equal(*st.LastSuccessAt) {
		t.Fatal("a successful check of an older point cleared the failed upload")
	}
	cloud.change(func() { cloud.quota = false; cloud.expired = true; cloud.refuseToken = true })
	assertFailure(errAuth)
	cloud.change(func() { cloud.expired = false; cloud.refuseToken = false; cloud.account = "wrong-account" })
	assertFailure(errAccount)
	if _, err := m.Configure(ctx, Setup{ConnectionID: cloud.signIn(m), BackupConfig: req.BackupConfig}); !errors.Is(err, errAccount) {
		t.Fatal("switched accounts silently")
	}
	cloud.change(func() { cloud.account = "studio-account" })
	_, err = m.Configure(ctx, Setup{ConnectionID: cloud.signIn(m), BackupConfig: req.BackupConfig})
	check(t, err)
	cloud.change(func() { cloud.loseAck = true })
	assertFailure(errProvider)
	st, _, err = m.Run(ctx)
	check(t, err)
	if _, _, n := cloud.audit(req.RecoveryKey, first.LibraryID); n != 2 || st.SnapshotsCount != 2 {
		t.Fatal("duplicate point after ambiguous commit", n)
	}
	var missing string
	cloud.change(func() {
		for name := range cloud.files {
			if name[len(name)-65] == 'b' {
				missing = name
				delete(cloud.files, name)
				break
			}
		}
	})
	verified, err := m.Verify(ctx)
	if !errors.Is(err, errMissing) || !verified.LastSuccessAt.Equal(*st.LastSuccessAt) || verified.LastDeepVerifyError == "" ||
		verified.NextDeepVerifyAt == nil || verified.NextDeepVerifyAt.Sub(*verified.LastDeepVerifyAttemptAt) > 10*time.Minute {
		t.Fatal("verification trusted a local copy", err)
	}
	if _, ok := m.store.OriginalLocalPath(hash); !ok {
		t.Fatal("removal propagated to primary storage")
	}
	st, _, err = m.Run(ctx)
	check(t, err)
	_, err = m.Verify(ctx)
	check(t, err)
	if st.SnapshotsCount != 3 || missing == "" {
		t.Fatal("did not repair missing block")
	}
	cloud.change(func() { cloud.files[missing][overhead] ^= 1; cloud.rev[missing]++ })
	if _, err := m.Verify(ctx); !errors.Is(err, errIntegrity) {
		t.Fatal("undetected remote corruption")
	}
	_, lastWithFile, err := m.Run(ctx)
	check(t, err)
	_, err = m.Verify(ctx)
	check(t, err)
	items, err := m.db.ListItems(ctx, db.ListItemsFilter{})
	check(t, err)
	if len(items) != 1 {
		t.Fatal("missing synthetic file")
	}
	_, err = m.db.SoftDeleteItem(ctx, items[0].ID, "test")
	check(t, err)
	_, err = m.db.PurgeTrash(ctx, "item", items[0].ID)
	check(t, err)
	check(t, m.store.Store.Delete(ctx, hash))
	for range 3 {
		_, _, err = m.Run(ctx)
		check(t, err)
	}
	cloud.change(func() { cloud.failDelete = true })
	st, _, err = m.Run(ctx)
	check(t, err)
	if st.Warning == "" || st.SnapshotsCount != KeepSnapshots+1 {
		t.Fatal("interrupted cleanup hidden", st)
	}
	cloud.change(func() { cloud.failDelete = false })
	st, _, err = m.Run(ctx)
	check(t, err)
	if st.Warning != "" || st.SnapshotsCount != KeepSnapshots {
		t.Fatal("failed cleanup not retried")
	}
	dst := backupHub(t)
	source := Source{Provider: cloud.id, ConnectionID: cloud.signIn(dst), RecoveryKey: req.RecoveryKey}
	_, err = dst.Recover(ctx, RestoreRequest{Source: source, LibraryID: first.LibraryID, Snapshot: lastWithFile.LatestSnapshot})
	check(t, err)
	if _, ok := dst.store.OriginalLocalPath(hash); !ok {
		t.Fatal("orphan sweep removed a retained file")
	}
	for range 2 {
		_, _, err = m.Run(ctx)
		check(t, err)
	}
	if puts, _, n := cloud.audit(req.RecoveryKey, first.LibraryID); puts != 0 || n != KeepSnapshots {
		t.Fatal("orphan was not reclaimed", puts, n)
	}
	st, err = m.SetConfig(ctx, BackupConfig{Enabled: false, IntervalHours: 12})
	check(t, err)
	if st.Enabled || m.ShouldRunScheduled(ctx) || m.ShouldVerify(ctx) || st.LastSuccessAt == nil {
		t.Fatal("pause discarded status")
	}
	assertOpaque(t, logs.Bytes(), req.RecoveryKey, testAccess, testRefresh, "browser-code")
}

func TestUnlistedCommitAndInterruptedRetention(t *testing.T) {
	ctx := t.Context()
	cloud := newMockCloud(t, dropbox)
	m, _, _ := backupFixture(t)
	req := cloud.configure(m)
	st, first, err := m.Run(ctx)
	check(t, err)
	cloud.change(func() { cloud.delayPoint = true })
	failed, _, err := m.Run(ctx)
	if !errors.Is(err, errMissing) || !st.LastSuccessAt.Equal(*failed.LastSuccessAt) || failed.LastStatus != "failed" {
		t.Fatal("success reported before a freshly written recovery point was discoverable")
	}
	m = NewManager(m.cfg, m.db, m.store)
	cloud.install(m)
	st, _, err = m.Run(ctx)
	check(t, err)
	if _, _, n := cloud.audit(req.RecoveryKey, first.LibraryID); n != 2 || st.SnapshotsCount != 2 {
		t.Fatal("retry did not reuse the confirmed recovery point", n)
	}
	for range KeepSnapshots - 2 {
		_, _, err = m.Run(ctx)
		check(t, err)
	}
	cloud.change(func() { cloud.loseDeleteAck = true })
	st, _, err = m.Run(ctx)
	check(t, err)
	if st.Warning == "" {
		t.Fatal("cleanup interruption missing from status")
	}
	m = NewManager(m.cfg, m.db, m.store)
	cloud.install(m)
	st, _, err = m.Run(ctx)
	check(t, err)
	if st.Warning != "" || st.SnapshotsCount != KeepSnapshots {
		t.Fatal("interrupted retirement blocked cleanup after restart", st.Warning, st.SnapshotsCount)
	}
	_, err = m.Verify(ctx)
	check(t, err)
}

func TestInterruptedProviderDoesNotBlockLocalWrites(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cloud := newMockCloud(t, google)
	m, _, hash := backupFixture(t)
	cloud.configure(m)
	first, _, err := m.Run(ctx)
	check(t, err)
	stalled, release := make(chan struct{}), make(chan struct{})
	cloud.change(func() { cloud.stalled = stalled; cloud.release = release })
	defer close(release)
	done := make(chan error, 1)
	go func() { _, _, err := m.Run(ctx); done <- err }()
	select {
	case <-stalled:
	case <-ctx.Done():
		t.Fatal("upload did not start")
	}
	if !m.Status(ctx).Running {
		t.Fatal("no live progress")
	}
	ch, err := m.db.GetChannel(ctx, "general")
	check(t, err)
	_, _, err = m.db.CreateItem(ctx, db.CreateItemInput{ChannelID: ch.ID, Body: "capturedlocally"})
	check(t, err)
	if hits, err := m.db.Search(ctx, db.ParseSearchQuery("capturedlocally")); err != nil || len(hits) != 1 {
		t.Fatal("capture unavailable during provider stall", err)
	}
	pair, sess, err := m.db.CreatePairingSession(ctx, time.Minute)
	check(t, err)
	_, err = m.db.RequestPairing(ctx, pair, "phone", "web", "test")
	check(t, err)
	_, _, err = m.db.ApprovePairingSession(ctx, sess.ID)
	check(t, err)
	_, _, device, err := m.db.ClaimPairingSession(ctx, sess.ID, pair)
	check(t, err)
	_, err = m.db.AuthenticateDeviceSession(ctx, device)
	check(t, err)
	original, _, err := m.store.OpenAttachment(ctx, "managed", hash, "")
	check(t, err)
	data, err := io.ReadAll(original)
	original.Close()
	check(t, err)
	if string(data) != "original recording" {
		t.Fatal("original unavailable during stalled upload")
	}
	m.Cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("cancelled upload returned success")
		}
	case <-ctx.Done():
		t.Fatal("cancellation timed out")
	}
	st := m.Status(ctx)
	if st.Running || st.LastError == "" || !st.LastSuccessAt.Equal(*first.LastSuccessAt) {
		t.Fatal("interruption lost previous success")
	}
}

func TestLinkedOriginalChangedDuringUpload(t *testing.T) {
	t.Run("in place", func(t *testing.T) { testLinkedEdit(t, false) })
	t.Run("atomic save", func(t *testing.T) { testLinkedEdit(t, true) })
}

func testLinkedEdit(t *testing.T, replace bool) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	m := backupHub(t)
	lib := syntheticLibrary(t, m)
	cloud := newMockCloud(t, dropbox)
	cloud.configure(m)
	stalled, release := make(chan struct{}), make(chan struct{})
	cloud.change(func() { cloud.stalled = stalled; cloud.release = release })
	resume := sync.OnceFunc(func() { close(release) })
	defer resume()
	done := make(chan error, 1)
	go func() {
		_, _, err := m.Run(ctx)
		done <- err
	}()
	select {
	case <-stalled:
	case <-ctx.Done():
		t.Fatal("linked upload did not start")
	}
	path := filepath.Join(lib.drive, "portable.wav")
	dst := path
	if replace {
		dst += ".tmp"
	}
	check(t, os.WriteFile(dst, bytes.Repeat([]byte{'a'}, len(driveMedia)), 0600))
	before := time.Now().Add(-time.Hour)
	check(t, os.Chtimes(dst, before, before))
	if replace {
		check(t, os.Rename(dst, path))
	}
	resume()
	if err := <-done; !errors.Is(err, errLinked) {
		t.Fatal("published a linked recording that changed during a transfer", err)
	}
	st := m.Status(ctx)
	if st.Coverage.LinkedUnavailable != 1 || st.Coverage.LinkedIncluded != 0 || st.LastSuccessAt != nil {
		t.Fatal("reported incomplete recording as protected")
	}
}

func TestCancelOrCaptureDuringCloudRestore(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cloud := newMockCloud(t, dropbox)
	src, _, hash := backupFixture(t)
	cfg := cloud.configure(src)
	_, point, err := src.Run(ctx)
	check(t, err)
	dst := backupHub(t)
	ch, err := dst.db.GetChannel(ctx, "general")
	check(t, err)
	item, _, err := dst.db.CreateItem(ctx, db.CreateItemInput{ChannelID: ch.ID, Body: "survives cancellation"})
	check(t, err)
	source := Source{Provider: dropbox, ConnectionID: cloud.signIn(dst), RecoveryKey: cfg.RecoveryKey}
	for _, interrupt := range []bool{true, false} {
		before := dst.InspectSource(ctx, source)
		if !before.Found || !before.Target.Populated {
			t.Fatal("missing restore preview")
		}
		stalled, release := make(chan struct{}), make(chan struct{})
		resume := sync.OnceFunc(func() { close(release) })
		defer resume()
		cloud.change(func() { cloud.stalled = stalled; cloud.release = release; cloud.stallRead = true })
		done := make(chan error, 1)
		go func() {
			_, err := dst.Recover(ctx, RestoreRequest{Source: source, LibraryID: point.LibraryID, Snapshot: point.LatestSnapshot,
				Target: &before.Target, ConfirmReplace: true})
			done <- err
		}()
		select {
		case <-stalled:
		case <-ctx.Done():
			t.Fatal("restore never reached original download")
		}
		if st := dst.Status(ctx); !st.Running || st.Progress.Phase != "verifying" {
			t.Fatal("no recovery progress during download")
		}
		want := errInterrupted
		if interrupt {
			dst.Cancel()
		} else {
			want = db.ErrLibraryChanged
			_, _, err := dst.db.CreateItem(ctx, db.CreateItemInput{ChannelID: ch.ID, Body: "arrived during verification"})
			check(t, err)
		}
		resume()
		if err := <-done; !errors.Is(err, want) {
			t.Fatal("unexpected restore result", err)
		}
		if interrupt {
			if _, ok := dst.store.OriginalLocalPath(hash); ok {
				t.Fatal("cancelled recovery committed an original")
			}
		}
		if _, err := dst.db.GetItem(ctx, item.ID); err != nil {
			t.Fatal("library was replaced")
		}
		if entries, err := os.ReadDir(dst.cfg.TempDir()); err != nil || len(entries) != 0 {
			t.Fatal("staging files left behind")
		}
	}
	matches, err := dst.db.Search(ctx, db.ParseSearchQuery("arrived"))
	check(t, err)
	if len(matches) != 1 {
		t.Fatal("a concurrent capture was lost")
	}
}

func TestRetryChecksLinkedBytesAfterLostAcknowledgement(t *testing.T) {
	ctx := t.Context()
	cloud := newMockCloud(t, dropbox)
	m := backupHub(t)
	ch, err := m.db.GetChannel(ctx, "general")
	check(t, err)
	path := filepath.Join(t.TempDir(), "take.wav")
	check(t, os.WriteFile(path, []byte("take A"), 0600))
	item, _, err := m.db.CreateItem(ctx, db.CreateItemInput{ChannelID: ch.ID, Attachments: []db.CreateAttachmentInput{
		{Kind: "audio", StorageMode: "linked", LinkedPath: path, SizeBytes: 6, Filename: "take.wav"},
	}})
	check(t, err)
	cfg := cloud.configure(m)
	for _, edit := range []bool{false, true} {
		cloud.change(func() { cloud.loseAck = true })
		if _, _, err := m.Run(ctx); !errors.Is(err, errProvider) {
			t.Fatal("expected an ambiguous publication", err)
		}
		if edit {
			check(t, os.WriteFile(path, []byte("take B"), 0600))
		}
		st, latest, err := m.Run(ctx)
		check(t, err)
		if !edit {
			if st.SnapshotsCount != 1 {
				t.Fatal("retry duplicated an unchanged linked recording")
			}
			continue
		}
		dst := backupHub(t)
		source := Source{Provider: cloud.id, ConnectionID: cloud.signIn(dst), RecoveryKey: cfg.RecoveryKey}
		_, err = dst.Recover(ctx, RestoreRequest{Source: source, LibraryID: latest.LibraryID, Snapshot: latest.LatestSnapshot})
		check(t, err)
		got, err := dst.db.GetItem(ctx, item.ID)
		check(t, err)
		if len(got.Attachments) != 1 || got.Attachments[0].BlobHash != digest([]byte("take B")) {
			t.Fatal("successful retry restored the previous take")
		}
	}
}

func TestRetryIncludesWorkSinceLostAcknowledgement(t *testing.T) {
	ctx := t.Context()
	cloud := newMockCloud(t, dropbox)
	m, _, _ := backupFixture(t)
	cfg := cloud.configure(m)
	cloud.change(func() { cloud.loseAck = true })
	if _, _, err := m.Run(ctx); !errors.Is(err, errProvider) {
		t.Fatal("expected an ambiguous publication")
	}
	ch, err := m.db.GetChannel(ctx, "general")
	check(t, err)
	_, _, err = m.db.CreateItem(ctx, db.CreateItemInput{ChannelID: ch.ID, Body: "morningdictation"})
	check(t, err)
	st, latest, err := m.Run(ctx)
	check(t, err)
	if st.ProtectedItems != 2 || st.SnapshotsCount != 2 {
		t.Fatal("confirmed a prior upload without protecting the new note")
	}
	dst := backupHub(t)
	source := Source{Provider: cloud.id, ConnectionID: cloud.signIn(dst), RecoveryKey: cfg.RecoveryKey}
	_, err = dst.Recover(ctx, RestoreRequest{Source: source, LibraryID: latest.LibraryID, Snapshot: latest.LatestSnapshot})
	check(t, err)
	hits, err := dst.db.Search(ctx, db.ParseSearchQuery("morningdictation"))
	check(t, err)
	if len(hits) != 1 {
		t.Fatal("the retry missed a capture")
	}
}
