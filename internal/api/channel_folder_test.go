package api

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/model"
)

const generalFolder = "/api/v1/channels/general/local-folder"
const generalPosts = "/api/v1/channels/general/items"

func folderRequest(t *testing.T, h http.Handler, method, path string, body any, want int, result any) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	rec := doReq(h, method, path, bytes.NewReader(raw), map[string]string{"Content-Type": "application/json"})
	if rec.Code != want {
		t.Fatalf("%s %s: want %d, got %d %s", method, path, want, rec.Code, rec.Body)
	}
	if result != nil {
		if err := json.Unmarshal(rec.Body.Bytes(), result); err != nil {
			t.Fatalf("decode %s: %v", rec.Body, err)
		}
	}
	return rec
}

func bindFolder(t *testing.T, h http.Handler, channel, dir string) string {
	t.Helper()
	path := "/api/v1/channels/" + channel + "/local-folder"
	var bound struct {
		Path   string `json:"local_folder"`
		Online bool   `json:"online"`
	}
	folderRequest(t, h, "PUT", path, map[string]string{"path": dir}, 200, &bound)
	real, err := filepath.EvalSymlinks(dir)
	if err != nil || !bound.Online || bound.Path != real {
		t.Fatalf("binding %+v, want %q (%v)", bound, real, err)
	}
	return real
}

func folderEntries(t *testing.T, dir string, names ...string) {
	t.Helper()
	files, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range files {
		got = append(got, f.Name())
	}
	slices.Sort(names)
	if !slices.Equal(got, names) {
		t.Fatalf("entries in %s: got %q want %q", dir, got, names)
	}
}

func checkFolderFile(t *testing.T, path, content string) {
	t.Helper()
	if b, err := os.ReadFile(path); err != nil || string(b) != content {
		t.Fatalf("read %q = %q, %v, want %q", path, b, err, content)
	}
}

func assertLinked(t *testing.T, h http.Handler, att model.Attachment, dir, name, data string) {
	t.Helper()
	if att.StorageMode != "linked" || att.StorageBackend != "local" || att.Filename != name || att.LinkedPath != filepath.Join(dir, name) || att.SizeBytes != int64(len(data)) || att.BlobHash != fmt.Sprintf("%x", sha256.Sum256([]byte(data))) {
		t.Fatalf("unexpected linked attachment %+v", att)
	}
	checkFolderFile(t, att.LinkedPath, data)
	if len(data) > 1 {
		rec := doReq(h, "GET", att.ContentURL, nil, map[string]string{"Range": "bytes=1-"})
		if rec.Code != 206 || rec.Body.String() != data[1:] {
			t.Fatalf("linked range: %d %s", rec.Code, rec.Body)
		}
	}
}

func folderMultipart(t *testing.T, h http.Handler, path, name, data, capture string, fields map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	var b bytes.Buffer
	form := multipart.NewWriter(&b)
	if capture != "" {
		_ = form.WriteField("capture_id", capture)
	}
	for k, v := range fields {
		_ = form.WriteField(k, v)
	}
	part, err := form.CreateFormFile("file", name)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = part.Write([]byte(data))
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	return doReq(h, "POST", path, &b, map[string]string{"Content-Type": form.FormDataContentType()})
}

func completeFolderUpload(t *testing.T, h http.Handler, name, data string) string {
	t.Helper()
	var session model.UploadSession
	folderRequest(t, h, "POST", "/api/v1/uploads", map[string]any{"filename": name, "total_size": len(data)}, 201, &session)
	url := "/api/v1/uploads/" + session.ID
	offset := 0
	for _, chunk := range []string{data[:len(data)/2], data[len(data)/2:]} {
		rec := doReq(h, "PATCH", url, strings.NewReader(chunk), map[string]string{"X-Upload-Offset": fmt.Sprint(offset)})
		if rec.Code != 200 {
			t.Fatal(rec.Code, rec.Body)
		}
		offset += len(chunk)
	}
	for range 2 {
		folderRequest(t, h, "POST", url+"/complete", nil, 200, &session)
		if session.Status != "complete" || session.SHA256 != fmt.Sprintf("%x", sha256.Sum256([]byte(data))) {
			t.Fatal(session)
		}
	}
	return session.ID
}

func TestChannelFolderBindingPermissionsAndPersistence(t *testing.T) {
	data := t.TempDir()
	s, d := newTestServerAt(t, data)
	h := s.Handler()
	ch, err := d.GetChannel(t.Context(), "general")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	body := map[string]string{"path": dir}
	tok := createTokenForTest(t, h, "limited", []string{"channels:read", "channels:write", "storage:local", "items:write"})
	headers := map[string]string{"Authorization": "Bearer " + tok, "Content-Type": "application/json"}
	raw, _ := json.Marshal(body)
	for _, tc := range []struct{ method, suffix string }{{"GET", ""}, {"PUT", ""}, {"DELETE", ""}, {"POST", "/import"}} {
		rec := doReq(h, tc.method, generalFolder+tc.suffix, bytes.NewReader(raw), headers)
		if rec.Code != 403 || strings.Contains(rec.Body.String(), dir) {
			t.Fatalf("limited token %s: %d %s", tc.method, rec.Code, rec.Body)
		}
	}
	folderRequest(t, h, "PUT", "/api/v1/channels/_/local-folder", body, 400, nil)
	folderRequest(t, h, "POST", generalFolder+"/import", nil, 409, nil)
	folderRequest(t, h, "PUT", "/api/v1/channels/absent/local-folder", body, 404, nil)
	link := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	real := bindFolder(t, h, "general", link)
	folderEntries(t, real)
	if rec := doReq(h, "GET", "/api/v1/channels/"+ch.ID, nil, headers); rec.Code != 200 || strings.Contains(rec.Body.String(), real) {
		t.Fatal(rec.Code, rec.Body)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	s, d = newTestServerAt(t, data)
	h = s.Handler()
	var detail model.Channel
	folderRequest(t, h, "GET", "/api/v1/channels/"+ch.ID, nil, 200, &detail)
	if detail.LocalFolder != real {
		t.Fatalf("reopen: %+v", detail)
	}
	one := uploadFileItem(t, h, "general", "first.txt", []byte("one"), "caption")
	other := bindFolder(t, h, ch.ID, t.TempDir())
	two := uploadFileItem(t, h, "general", "second.txt", []byte("two"), "")
	folderRequest(t, h, "DELETE", generalFolder, nil, 200, nil)
	folderEntries(t, real, "first.txt")
	folderEntries(t, other, "second.txt")
	assertLinked(t, h, one.Attachments[0], real, "first.txt", "one")
	assertLinked(t, h, two.Attachments[0], other, "second.txt", "two")
	three := uploadFileItem(t, h, "general", "third.txt", []byte("three"), "")
	if three.Attachments[0].StorageMode != "managed" {
		t.Fatal(three.Attachments)
	}
	if _, folder, err := d.ChannelFolder(t.Context(), ch.ID); err != nil || folder.Path != "" {
		t.Fatal(folder, err)
	}
	folderEntries(t, other, "second.txt")
}

func TestChannelFolderRejectsUnsafePaths(t *testing.T) {
	s, _ := newTestServer(t)
	h := s.Handler()
	bound := bindFolder(t, h, "general", t.TempDir())
	parent := t.TempDir()
	file := filepath.Join(parent, "file")
	if err := os.WriteFile(file, []byte("not a folder"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(parent, "link")
	if err := os.Symlink(s.cfg.DataDir, link); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"", ".", "../bad", parent + "/../" + filepath.Base(parent), parent + "\x00", "/", "/etc", "/System", `C:\Windows`, file, filepath.Join(parent, "absent"), s.cfg.DataDir, filepath.Dir(s.cfg.DataDir), s.cfg.ViewsDir(), s.cfg.DerivedDir(), s.store.CurrentBlobDir(), link, filepath.Join(link, "tmp")} {
		rec := folderRequest(t, h, "PUT", generalFolder, map[string]string{"path": path}, 400, nil)
		if strings.Contains(rec.Body.String(), parent) || strings.Contains(rec.Body.String(), s.cfg.DataDir) {
			t.Fatalf("leaked path %s", rec.Body)
		}
	}
	var current model.Channel
	folderRequest(t, h, "GET", generalFolder, nil, 200, &current)
	if current.LocalFolder != bound {
		t.Fatal("invalid update changed mapping")
	}
}

func TestChannelFolderWritePermissionLost(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("requires Unix write permissions for a non-root user")
	}
	s, _ := newTestServer(t)
	h := s.Handler()
	dir := bindFolder(t, h, "general", t.TempDir())
	if err := os.Chmod(dir, 0500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0700)
	folderRequest(t, h, "PUT", "/api/v1/channels/notes/local-folder", map[string]string{"path": dir}, 400, nil)
	r := folderMultipart(t, h, generalPosts, "blocked.txt", "no write", "blocked", nil)
	if r.Code != 503 || !strings.Contains(r.Body.String(), "permissions") || strings.Contains(r.Body.String(), dir) {
		t.Fatal(r.Code, r.Body)
	}
	folderEntries(t, dir)
	folderEntries(t, s.store.CurrentBlobDir())
}

func TestChannelFolderScopedUploadFollowsDestinationGrants(t *testing.T) {
	s, d := newTestServer(t)
	h := s.Handler()
	dir := bindFolder(t, h, "general", t.TempDir())
	if _, _, err := d.CreateRoutingRule(t.Context(), db.CreateRoutingRuleInput{
		Name: "file away", MatchExt: "txt", ActionChannelSlug: "general",
	}, "owner"); err != nil {
		t.Fatal(err)
	}
	id := completeFolderUpload(t, h, "phone.txt", "mobile upload")
	body, _ := json.Marshal(map[string]any{"upload_ids": []string{id}})
	post := func(channel string) *httptest.ResponseRecorder {
		t.Helper()
		token := createTokenForTest(t, h, "phone-"+channel, []string{"items:write:" + channel})
		return doReq(h, "POST", "/api/v1/channels/"+channel+"/items", bytes.NewReader(body),
			map[string]string{"Authorization": "Bearer " + token, "Content-Type": "application/json"})
	}
	if r := post("audio"); r.Code != 403 {
		t.Fatal("routing exceeded the token grant", r.Code, r.Body)
	}
	folderEntries(t, dir)
	if r := post("general"); r.Code != 201 {
		t.Fatal(r.Code, r.Body)
	}
	checkFolderFile(t, filepath.Join(dir, "phone.txt"), "mobile upload")
	folderEntries(t, s.store.TempDir)
	folderEntries(t, s.store.CurrentBlobDir())
}

func TestChannelFolderMultipartAndChunkedCollisions(t *testing.T) {
	s, _ := newTestServer(t)
	h := s.Handler()
	dir := bindFolder(t, h, "general", t.TempDir())
	if err := os.WriteFile(filepath.Join(dir, "note.txt"), []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	folderRequest(t, h, "POST", generalPosts, map[string]string{"body": "note https://example.com"}, 201, nil)
	folderEntries(t, dir, "note.txt")
	a := uploadFileItem(t, h, "general", "note.txt", []byte("multipart"), "caption")
	assertLinked(t, h, a.Attachments[0], dir, "note (2).txt", "multipart")
	id := completeFolderUpload(t, h, "note.txt", "chunked")
	folderEntries(t, dir, "note.txt", "note (2).txt")
	folderEntries(t, s.store.CurrentBlobDir())
	var b model.Item
	folderRequest(t, h, "POST", generalPosts, map[string]any{"upload_ids": []string{id}}, 201, &b)
	assertLinked(t, h, b.Attachments[0], dir, "note (3).txt", "chunked")
	folderEntries(t, s.store.CurrentBlobDir())
	folderEntries(t, s.store.TempDir)
	folderEntries(t, dir, "note.txt", "note (2).txt", "note (3).txt")
	checkFolderFile(t, filepath.Join(dir, "note.txt"), "original")
	att := a.Attachments[0]
	before := s.store.ViewSymlinkPath("general", att.BlobHash, att.LinkedPath, att.Filename, a.CreatedAt)
	checkFolderFile(t, before, "multipart")
	var updated model.Item
	folderRequest(t, h, "PATCH", "/api/v1/attachments/"+att.ID, map[string]string{"filename": "renamed.txt"}, 200, &updated)
	if updated.Attachments[0].LinkedPath != att.LinkedPath || updated.Attachments[0].Filename != "renamed.txt" {
		t.Fatal(updated.Attachments)
	}
	if _, err := os.Lstat(before); !os.IsNotExist(err) {
		t.Fatal("old mirror remained", err)
	}
	checkFolderFile(t, s.store.ViewSymlinkPath("general", att.BlobHash, att.LinkedPath, "renamed.txt", a.CreatedAt), "multipart")
	checkFolderFile(t, att.LinkedPath, "multipart")
	rec := folderRequest(t, h, "GET", "/api/v1/search?q=renamed.txt", nil, 200, nil)
	if !strings.Contains(rec.Body.String(), att.ID) {
		t.Fatal(rec.Body)
	}
}

func TestChannelFolderUploadDoesNotRetargetMissingOriginal(t *testing.T) {
	s, _ := newTestServer(t)
	h := s.Handler()
	dir := bindFolder(t, h, "general", t.TempDir())
	first := uploadFileItem(t, h, "general", "take.txt", []byte("original"), "")
	original := first.Attachments[0]
	if err := os.Rename(original.LinkedPath, original.LinkedPath+".bak"); err != nil {
		t.Fatal(err)
	}
	folderRequest(t, h, "DELETE", generalFolder, nil, 200, nil)
	bindFolder(t, h, "audio", dir)
	next := uploadFileItem(t, h, "audio", "take.txt", []byte("second"), "")
	if rec := doReq(h, "GET", original.ContentURL, nil, nil); rec.Code != 503 {
		t.Fatalf("missing original now serves %d %q", rec.Code, rec.Body)
	}
	assertLinked(t, h, next.Attachments[0], dir, "take (2).txt", "second")
	if err := os.Rename(original.LinkedPath+".bak", original.LinkedPath); err != nil {
		t.Fatal(err)
	}
	assertLinked(t, h, original, dir, "take.txt", "original")
	assertLinked(t, h, next.Attachments[0], dir, "take (2).txt", "second")
}

func TestChannelFolderUploadRespectsMissingOriginalAliases(t *testing.T) {
	s, _ := newTestServer(t)
	h := s.Handler()
	dir := bindFolder(t, h, "general", t.TempDir())
	first := uploadFileItem(t, h, "general", "Café.txt", []byte("first"), "")
	original := first.Attachments[0]
	alias, want := "café.txt", "café.txt"
	if _, err := os.Stat(filepath.Join(dir, "cafe\u0301.txt")); err == nil {
		alias, want = "cafe\u0301.txt", "cafe\u0301 (2).txt"
	} else if _, err := os.Stat(filepath.Join(dir, alias)); err == nil {
		want = "café (2).txt"
	}
	if err := os.Rename(original.LinkedPath, original.LinkedPath+".bak"); err != nil {
		t.Fatal(err)
	}
	next := uploadFileItem(t, h, "general", alias, []byte("second"), "")
	if rec := doReq(h, "GET", original.ContentURL, nil, nil); rec.Code != 503 {
		t.Fatalf("missing original now serves %d %q", rec.Code, rec.Body)
	}
	assertLinked(t, h, next.Attachments[0], dir, want, "second")
}

func TestChannelFolderCaptureRetries(t *testing.T) {
	for _, kind := range []string{"multipart", "chunked"} {
		t.Run(kind, func(t *testing.T) {
			s, _ := newTestServer(t)
			h := s.Handler()
			dir := bindFolder(t, h, "general", t.TempDir())
			if err := os.WriteFile(filepath.Join(dir, "note.txt"), []byte("existing"), 0600); err != nil {
				t.Fatal(err)
			}
			var uploadID string
			if kind == "chunked" {
				uploadID = completeFolderUpload(t, h, "note.txt", "saved")
			}
			request := func(data string, fresh bool, code int) string {
				t.Helper()
				var rec *httptest.ResponseRecorder
				if kind == "multipart" {
					rec = folderMultipart(t, h, generalPosts, "note.txt", data, "capture", nil)
				} else {
					id := uploadID
					if fresh {
						id = completeFolderUpload(t, h, "note.txt", data)
					}
					rec = folderRequest(t, h, "POST", generalPosts, map[string]any{"capture_id": "capture", "upload_ids": []string{id}}, code, nil)
				}
				if rec.Code != code {
					t.Fatalf("want %d, got %d %s", code, rec.Code, rec.Body)
				}
				if code == 410 && !strings.Contains(rec.Body.String(), "capture_deleted") {
					t.Fatal(rec.Body)
				}
				if code >= 400 {
					return ""
				}
				var item model.Item
				if err := json.Unmarshal(rec.Body.Bytes(), &item); err != nil {
					t.Fatal(err)
				}
				return item.ID
			}
			id := request("saved", false, 201)
			if id == "" || request("saved", true, 200) != id {
				t.Fatal("receipt did not return original")
			}
			if err := os.Rename(dir, dir+"-offline"); err != nil {
				t.Fatal(err)
			}
			defer os.Rename(dir+"-offline", dir)
			if request("saved", false, 200) != id {
				t.Fatal("offline retry failed")
			}
			if err := os.Rename(dir+"-offline", dir); err != nil {
				t.Fatal(err)
			}
			folderRequest(t, h, "DELETE", "/api/v1/items/"+id, nil, 200, nil)
			request("saved", false, 410)
			folderRequest(t, h, "POST", "/api/v1/trash/empty", nil, 200, nil)
			request("saved", false, 410)
			request("saved", true, 410)
			folderEntries(t, dir, "note.txt", "note (2).txt")
			folderEntries(t, s.store.CurrentBlobDir())
			folderEntries(t, s.store.TempDir)
			request("changed", true, 409)
			folderEntries(t, dir, "note.txt", "note (2).txt")
			checkFolderFile(t, filepath.Join(dir, "note (2).txt"), "saved")
		})
	}
}

func TestChannelFolderConcurrentCaptures(t *testing.T) {
	s, _ := newTestServer(t)
	h := s.Handler()
	dir := bindFolder(t, h, "general", t.TempDir())
	var wg sync.WaitGroup
	results := make(chan int, 8)
	for range cap(results) {
		wg.Go(func() {
			results <- folderMultipart(t, h, generalPosts, "same.txt", "same", "race", nil).Code
		})
	}
	wg.Wait()
	close(results)
	created := 0
	for status := range results {
		switch status {
		case 201:
			created++
		case 200:
		default:
			t.Errorf("concurrent retry %d", status)
		}
	}
	if created != 1 {
		t.Fatal("created", created)
	}
	folderEntries(t, dir, "same.txt")
	folderEntries(t, s.store.CurrentBlobDir())
}

func TestChannelFolderOfflineAndRejectedWrites(t *testing.T) {
	s, d := newTestServer(t)
	h := s.Handler()
	parent := t.TempDir()
	real := filepath.Join(parent, "folder")
	if err := os.Mkdir(real, 0700); err != nil {
		t.Fatal(err)
	}
	dir := bindFolder(t, h, "general", real)
	stash := filepath.Join(parent, "stash")
	if err := os.Rename(dir, stash); err != nil {
		t.Fatal(err)
	}
	id := completeFolderUpload(t, h, "retry.txt", "try again")
	checkOffline := func() {
		t.Helper()
		for _, r := range []*httptest.ResponseRecorder{
			folderMultipart(t, h, generalPosts, "private.txt", "secret", "offline", nil),
			folderRequest(t, h, "POST", generalPosts, map[string]any{"upload_ids": []string{id}}, 503, nil),
			folderRequest(t, h, "POST", generalFolder+"/import", nil, 503, nil),
		} {
			if r.Code != 503 || !strings.Contains(r.Body.String(), "Reconnect") || strings.Contains(r.Body.String(), dir) {
				t.Fatal(r.Code, r.Body)
			}
		}
	}
	checkOffline()
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("recreated missing directory", err)
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	checkOffline()
	folderEntries(t, dir)
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	target := t.TempDir()
	if err := os.Symlink(target, dir); err != nil {
		t.Fatal(err)
	}
	checkOffline()
	folderEntries(t, target)
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	folderEntries(t, s.store.CurrentBlobDir())
	if page, err := d.ListItemsPage(t.Context(), db.ListItemsFilter{}); err != nil || page.TotalCount != 0 {
		t.Fatal(page, err)
	}
	folderRequest(t, h, "POST", generalPosts, map[string]string{"body": "even offline"}, 201, nil)
	if err := os.Rename(stash, dir); err != nil {
		t.Fatal(err)
	}
	if r := folderMultipart(t, h, generalPosts, "invalid.txt", "no file", "", map[string]string{"thread_id": "no-such-thread"}); r.Code < 400 {
		t.Fatal(r.Code)
	}
	folderEntries(t, dir)
	folderRequest(t, h, "POST", generalPosts, map[string]any{"upload_ids": []string{id}}, 201, nil)
	folderEntries(t, dir, "retry.txt")
	folderEntries(t, s.store.TempDir)
	folderEntries(t, s.store.CurrentBlobDir())
}

func TestChannelFolderImportInPlace(t *testing.T) {
	s, d := newTestServer(t)
	h := s.Handler()
	dir := bindFolder(t, h, "general", t.TempDir())
	if _, _, err := d.CreateRoutingRule(t.Context(), db.CreateRoutingRuleInput{Name: "file away", MatchExt: "wav", ActionChannelSlug: "audio"}, "owner"); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{"kick.wav": "same", "snare.wav": "same", ".hidden": "secret", ".wzyrm-tmp-open": "unfinished"}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "nested"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "nested", "file.txt"), []byte("nested"), 0600); err != nil {
		t.Fatal(err)
	}
	private := filepath.Join(t.TempDir(), "private")
	if err := os.WriteFile(private, []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(private, filepath.Join(dir, "escape")); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(filepath.Join(dir, "kick.wav"))
	if err != nil {
		t.Fatal(err)
	}
	check := func(imported, skipped int) {
		t.Helper()
		var result folderImportResult
		folderRequest(t, h, "POST", generalFolder+"/import", nil, 200, &result)
		if result.Imported != imported || result.Skipped != skipped || result.Errors != 0 || result.More {
			t.Fatal("import", result)
		}
	}
	check(2, 4)
	check(0, 6)
	after, err := os.Stat(filepath.Join(dir, "kick.wav"))
	if err != nil || !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) {
		t.Fatal("changed original", err)
	}
	var items []model.Item
	folderRequest(t, h, "GET", generalPosts, nil, 200, &items)
	if len(items) != 2 {
		t.Fatal(items)
	}
	for _, item := range items {
		if len(item.Attachments) != 1 || item.Body != "" {
			t.Fatal(item)
		}
		a := item.Attachments[0]
		assertLinked(t, h, a, dir, a.Filename, "same")
		checkFolderFile(t, s.store.ViewSymlinkPath("general", a.BlobHash, a.LinkedPath, a.Filename, item.CreatedAt), "same")
	}
	folderRequest(t, h, "DELETE", "/api/v1/items/"+items[0].ID, nil, 200, nil)
	check(0, 6)
	folderRequest(t, h, "DELETE", "/api/v1/trash/item/"+items[0].ID, nil, 200, nil)
	checkFolderFile(t, items[0].Attachments[0].LinkedPath, "same")
	check(1, 5)
	folderEntries(t, s.store.CurrentBlobDir())
}

func TestChannelFolderImportConcurrentAndBounded(t *testing.T) {
	s, d := newTestServer(t)
	h := s.Handler()
	dir := bindFolder(t, h, "general", t.TempDir())
	for n := range 201 {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%03d.txt", n)), []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var first folderImportResult
	folderRequest(t, h, "POST", generalFolder+"/import", nil, 200, &first)
	if first.Imported != 200 || !first.More {
		t.Fatal(first)
	}
	var wg sync.WaitGroup
	results := make(chan folderImportResult, 2)
	for range cap(results) {
		wg.Go(func() {
			r := doReq(h, "POST", generalFolder+"/import", nil, nil)
			var result folderImportResult
			if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &result) != nil {
				t.Errorf("import: %d %s", r.Code, r.Body)
				return
			}
			results <- result
		})
	}
	wg.Wait()
	close(results)
	count := 0
	for r := range results {
		if r.More || r.Errors != 0 {
			t.Fatal(r)
		}
		count += r.Imported
	}
	ch, err := d.GetChannel(t.Context(), "general")
	if count != 1 || err != nil || ch.ItemCount != 201 {
		t.Fatal(count, ch, err)
	}
	folderEntries(t, s.store.CurrentBlobDir())
}

func TestChannelFolderAdditionalEntrypoints(t *testing.T) {
	s, d := newTestServer(t)
	h := s.Handler()
	dir := bindFolder(t, h, "general", t.TempDir())
	var post model.Item
	folderRequest(t, h, "POST", generalPosts, map[string]any{"body": "parent"}, 201, &post)
	add := "/api/v1/items/" + post.ID + "/attachments"
	r := folderMultipart(t, h, add, "clip.txt", "part", "", nil)
	var a model.Attachment
	if r.Code != 201 || json.Unmarshal(r.Body.Bytes(), &a) != nil {
		t.Fatal(r.Code, r.Body)
	}
	assertLinked(t, h, a, dir, "clip.txt", "part")
	id := completeFolderUpload(t, h, "clip.txt", "chunk")
	folderRequest(t, h, "POST", add, map[string]string{"upload_id": id}, 201, &a)
	assertLinked(t, h, a, dir, "clip (2).txt", "chunk")
	if r := folderMultipart(t, h, "/share-target", "shared.txt", "mobile", "", map[string]string{"channel": "general"}); r.Code != 303 {
		t.Fatal(r.Code, r.Body)
	}
	checkFolderFile(t, filepath.Join(dir, "shared.txt"), "mobile")
	path := filepath.Join(t.TempDir(), "bounce.wav")
	if err := os.WriteFile(path, []byte("local"), 0600); err != nil {
		t.Fatal(err)
	}
	folderRequest(t, h, "POST", generalPosts, map[string]any{"local_paths": []string{path}}, 201, &post)
	assertLinked(t, h, post.Attachments[0], dir, "bounce.wav", "local")
	checkFolderFile(t, path, "local")
	if _, _, err := d.CreateRoutingRule(t.Context(), db.CreateRoutingRuleInput{Name: "route recordings", MatchExt: "wav", ActionChannelSlug: "general"}, "owner"); err != nil {
		t.Fatal(err)
	}
	routed := uploadFileItem(t, h, "audio", "loop.wav", []byte("audio"), "")
	if routed.ChannelSlug != "general" {
		t.Fatal("not routed")
	}
	assertLinked(t, h, routed.Attachments[0], dir, "loop.wav", "audio")
	folderEntries(t, s.store.CurrentBlobDir())
	var managed model.Item
	newid := completeFolderUpload(t, h, "managed.txt", "ordinary")
	folderRequest(t, h, "POST", "/api/v1/channels/audio/items", map[string]any{"upload_ids": []string{newid}}, 201, &managed)
	if managed.Attachments[0].StorageMode != "managed" || managed.Attachments[0].LinkedPath != "" {
		t.Fatal(managed.Attachments)
	}
	checkFolderFile(t, filepath.Join(dir, "loop.wav"), "audio")
	folderEntries(t, s.store.TempDir)
}

func TestChannelFolderSharedHashDoesNotRetainManagedBlob(t *testing.T) {
	s, d := newTestServer(t)
	h := s.Handler()
	dir := bindFolder(t, h, "general", t.TempDir())
	data := "identical bytes"
	managed := uploadFileItem(t, h, "audio", "original.txt", []byte(data), "")
	hash := managed.Attachments[0].BlobHash
	id := completeFolderUpload(t, h, "linked.txt", data)
	body := map[string]any{"upload_ids": []string{id}, "capture_id": "linked-copy"}
	var linked model.Item
	folderRequest(t, h, "POST", generalPosts, body, 201, &linked)
	pending := completeFolderUpload(t, h, "pending.txt", data)
	folderRequest(t, h, "DELETE", "/api/v1/items/"+managed.ID, nil, 200, nil)
	if visible, err := d.BlobVisible(t.Context(), hash); err != nil || visible {
		t.Fatalf("linked file authorized a managed blob: %v %v", visible, err)
	}
	folderRequest(t, h, "POST", "/api/v1/trash/empty", nil, 200, nil)
	if _, err := s.store.Store.Stat(t.Context(), hash); err == nil {
		t.Fatal("linked file or staged upload retained a managed blob")
	}
	assertLinked(t, h, linked.Attachments[0], dir, "linked.txt", data)
	folderRequest(t, h, "POST", generalPosts, body, 200, nil)
	folderRequest(t, h, "POST", generalPosts, map[string]any{"upload_ids": []string{pending}}, 201, nil)
	folderEntries(t, dir, "linked.txt", "pending.txt")
	folderEntries(t, s.store.TempDir)
}

func TestChannelFolderLinkedMediaAndOfflineOriginal(t *testing.T) {
	s, d := newTestServer(t)
	h := s.Handler()
	dir := bindFolder(t, h, "general", t.TempDir())
	png := makeTestPNG(t, 120, 80)
	item := uploadFileItem(t, h, "general", "scene.png", png, "")
	id := item.Attachments[0].ID
	s.media.ProcessAttachment(t.Context(), id)
	a, err := d.GetAttachment(t.Context(), id)
	if err != nil || a.ThumbURL == "" || a.Width == nil || *a.Width != 120 || filepath.Dir(a.ThumbPath) != s.store.DerivedDir {
		t.Fatal(a, err)
	}
	if r := doReq(h, "GET", a.ThumbURL, nil, nil); r.Code != 200 || r.Body.Len() == 0 {
		t.Fatalf("thumbnail: %d", r.Code)
	}
	if path, kind := s.attachmentPath(t.Context(), a, &item); path != a.LinkedPath || kind != "linked" {
		t.Fatal(path, kind)
	}
	original := filepath.Join(t.TempDir(), "scene.png")
	if err := os.Rename(a.LinkedPath, original); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(original, a.LinkedPath); err != nil {
		t.Fatal(err)
	}
	if r := doReq(h, "GET", a.ContentURL, nil, nil); r.Code != 503 || strings.Contains(r.Body.String(), dir) {
		t.Fatal("followed replacement symlink", r.Code, r.Body)
	}
	if path, _ := s.attachmentPath(t.Context(), a, &item); path != "" {
		t.Fatal("exposed a replacement through the mirror", path)
	}
	var offline []model.Item
	folderRequest(t, h, "GET", generalPosts, nil, 200, &offline)
	if !offline[0].Attachments[0].SourceOffline {
		t.Fatal("the feed still offers an unavailable file")
	}
	folderRequest(t, h, "DELETE", "/api/v1/items/"+item.ID, nil, 200, nil)
	folderRequest(t, h, "POST", "/api/v1/trash/empty", nil, 200, nil)
	if _, err := os.Stat(a.ThumbPath); !os.IsNotExist(err) {
		t.Fatal("retained derived thumbnail", err)
	}
	checkFolderFile(t, original, string(png))
	if s.media.HasFFmpeg() {
		wav := buildTestWAV(testWAVSpec{channels: 1, sampleRate: 8000, frameCount: 8000})
		wav[45] = 0x7f // A single impulse. Silence produces no waveform.
		if err := os.WriteFile(filepath.Join(dir, "beat.wav"), wav, 0600); err != nil {
			t.Fatal(err)
		}
		folderRequest(t, h, "POST", generalFolder+"/import", nil, 200, nil)
		var items []model.Item
		folderRequest(t, h, "GET", generalPosts, nil, 200, &items)
		if len(items) != 1 || len(items[0].Attachments) != 1 {
			t.Fatal(items)
		}
		id = items[0].Attachments[0].ID
		s.media.ProcessAttachment(t.Context(), id)
		audio, err := d.GetAttachment(t.Context(), id)
		if err != nil || len(audio.Waveform) == 0 || audio.StorageMode != "linked" {
			t.Fatal("linked waveform missing", err)
		}
	}
	folderEntries(t, s.store.CurrentBlobDir())
}

func TestChannelFolderVideoClip(t *testing.T) {
	s, _ := newTestServer(t)
	h := s.Handler()
	source := clipSource(t, s, true)
	dir := bindFolder(t, h, "notes", t.TempDir())
	url := "/api/v1/attachments/" + source.ID + "/clips"
	body := map[string]any{"channel_id": "notes", "start_ms": 50, "end_ms": 1500, "capture_id": "cut"}
	var clip model.Item
	folderRequest(t, h, "POST", url, body, 201, &clip)
	a := clip.Attachments[0]
	if a.StorageMode != "linked" || a.LinkedPath != filepath.Join(dir, a.Filename) || a.ThumbURL == "" {
		t.Fatal(a)
	}
	folderRequest(t, h, "POST", url, body, 200, nil)
	folderRequest(t, h, "DELETE", "/api/v1/items/"+clip.ID, nil, 200, nil)
	folderRequest(t, h, "POST", "/api/v1/trash/empty", nil, 200, nil)
	folderRequest(t, h, "POST", url, body, 410, nil)
	folderEntries(t, dir, a.Filename)
	folderEntries(t, s.store.CurrentBlobDir())
}

func TestChannelFolderRollbackAndRetryAfterReopen(t *testing.T) {
	data := t.TempDir()
	s, d := newTestServerAt(t, data)
	h := s.Handler()
	dir := bindFolder(t, h, "general", t.TempDir())
	id := completeFolderUpload(t, h, "note.txt", "pending")
	conn, err := sql.Open("sqlite", s.cfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.Exec(`CREATE TRIGGER reject_file BEFORE INSERT ON attachments
		BEGIN SELECT RAISE(ABORT,'reject insertion'); END`); err != nil {
		t.Fatal(err)
	}
	body := map[string]any{"upload_ids": []string{id}, "capture_id": "retry"}
	folderRequest(t, h, "POST", generalPosts, body, 500, nil)
	folderEntries(t, dir)
	folderEntries(t, s.store.CurrentBlobDir())
	if _, err := conn.Exec("DROP TRIGGER reject_file"); err != nil {
		t.Fatal(err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	s, _ = newTestServerAt(t, data)
	h = s.Handler()
	var linked model.Item
	folderRequest(t, h, "POST", generalPosts, body, 201, &linked)
	assertLinked(t, h, linked.Attachments[0], dir, "note.txt", "pending")
	folderRequest(t, h, "POST", generalPosts, body, 200, nil)
	folderEntries(t, dir, "note.txt")
	folderEntries(t, s.store.TempDir)
	folderEntries(t, s.store.CurrentBlobDir())
}

func TestChannelFolderMergeDeleteAndMirrorIsolation(t *testing.T) {
	s, _ := newTestServer(t)
	h := s.Handler()
	a := createChannelForMergeTest(t, h, "Studio")
	b := createChannelForMergeTest(t, h, "Rehearsal")
	first := bindFolder(t, h, a.ID, t.TempDir())
	second := bindFolder(t, h, b.ID, t.TempDir())
	one := uploadFileItem(t, h, a.ID, "same.wav", []byte("same"), "one")
	two := uploadFileItem(t, h, b.ID, "same.wav", []byte("same"), "two")
	var merged model.MergeChannelsResult
	folderRequest(t, h, "POST", "/api/v1/channels/merge", map[string]any{"source_channel_ids": []string{a.ID, b.ID}, "name": "Sessions"}, 200, &merged)
	target := merged.TargetChannel
	if target.ID == "" {
		t.Fatal(merged)
	}
	views := filepath.Join(s.store.ViewsDir, target.Slug)
	entries, err := os.ReadDir(views)
	if err != nil || len(entries) != 2 {
		t.Fatal(entries, err)
	}
	for _, post := range []model.Item{one, two} {
		att := post.Attachments[0]
		link := s.store.ViewSymlinkPath(target.Slug, att.BlobHash, att.LinkedPath, att.Filename, post.CreatedAt)
		got, err := filepath.EvalSymlinks(link)
		if err != nil || got != att.LinkedPath {
			t.Fatalf("mirror %q = %q (%v), want %q", link, got, err, att.LinkedPath)
		}
		checkFolderFile(t, att.LinkedPath, "same")
	}
	folderRequest(t, h, "POST", "/api/v1/channels/"+a.ID+"/local-folder/import", nil, 404, nil)
	folderRequest(t, h, "DELETE", "/api/v1/channels/"+target.ID, nil, 200, nil)
	checkFolderFile(t, filepath.Join(first, "same.wav"), "same")
	checkFolderFile(t, filepath.Join(second, "same.wav"), "same")
	c := createChannelForMergeTest(t, h, "Delete me")
	bindFolder(t, h, c.ID, first)
	post := uploadFileItem(t, h, c.ID, "keep.wav", []byte("keep"), "")
	folderRequest(t, h, "DELETE", "/api/v1/channels/"+c.ID, nil, 200, nil)
	checkFolderFile(t, post.Attachments[0].LinkedPath, "keep")
	folderEntries(t, s.store.CurrentBlobDir())
}
