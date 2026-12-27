package api

import (
	"bytes"
	"encoding/json"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/model"
)

func renameFile(t *testing.T, h http.Handler, id, name, token string, want int) model.Item {
	t.Helper()
	headers := map[string]string{"Content-Type": "application/json"}
	if token != "" {
		headers["Authorization"] = "Bearer " + token
	}
	data, _ := json.Marshal(map[string]string{"filename": name})
	rec := doReq(h, "PATCH", "/api/v1/attachments/"+id, bytes.NewReader(data), headers)
	if rec.Code != want {
		t.Fatalf("rename %q to %q: got %d, want %d: %s", id, name, rec.Code, want, rec.Body)
	}
	var item model.Item
	if want == 200 && json.Unmarshal(rec.Body.Bytes(), &item) != nil {
		t.Fatalf("invalid response: %s", rec.Body)
	}
	return item
}

func TestRenameAttachment(t *testing.T) {
	s, d := newTestServer(t)
	h, ctx := s.Handler(), t.Context()
	post := selectionFixture(t, h, "mix https://example.test/notes", "oldbounce.txt", "sibling.txt")
	a := post.Attachments[0]
	if a.Filename != "oldbounce.txt" {
		a = post.Attachments[1]
	}
	if _, _, err := d.ModifyItemTags(ctx, post.ID, []string{"project"}, nil, "manual", "test"); err != nil {
		t.Fatal(err)
	}
	before, _, err := d.ModifyAttachmentTags(ctx, a.ID, []string{"pick"}, nil, "manual", "test")
	if err != nil {
		t.Fatal(err)
	}
	path := func(name string) string {
		return s.store.ViewSymlinkPath(post.ChannelSlug, a.BlobHash, "", name, post.CreatedAt)
	}
	target, err := os.Readlink(path(a.Filename))
	if err != nil && s.store.ViewsEnabled() {
		t.Fatal(err)
	}
	search := func(text string, want int) {
		t.Helper()
		if got, err := d.Search(ctx, db.ParseSearchQuery(text)); err != nil || len(got) != want {
			t.Fatalf("search %q: %d results, want %d: %v", text, len(got), want, err)
		}
	}
	search("oldbounce", 1)
	token := createTokenForTest(t, h, "writer", []string{"items:write:general"})
	read := eventReader(t, s, "channels=general")
	const name = "finalbounce café.md"
	updated := renameFile(t, h, a.ID, "  "+name+" ", token, 200)
	if updated.ID != post.ID || updated.Seq <= before.Seq || !updated.UpdatedAt.After(before.UpdatedAt) ||
		len(updated.Attachments) != 2 || len(updated.Tags) != 1 || len(updated.Links) != 1 || updated.Body != post.Body {
		t.Fatalf("incomplete updated item: %+v", updated)
	}
	for _, file := range updated.Attachments {
		if file.ID == a.ID {
			if file.Filename != name || file.BlobHash != a.BlobHash || file.MimeType != a.MimeType ||
				file.ContentURL != a.ContentURL || len(file.Tags) != 1 || file.Tags[0].Name != "pick" {
				t.Fatalf("renamed file: %+v", file)
			}
		} else if file.Filename != "sibling.txt" {
			t.Fatalf("sibling changed: %+v", file)
		}
	}
	ev := read()
	payload, _ := json.Marshal(ev.Payload)
	if ev.Type != "item.updated" || ev.Replayed || ev.ItemID != post.ID || ev.Seq != updated.Seq || !bytes.Contains(payload, []byte(name)) {
		t.Fatalf("wrong live event: %+v", ev)
	}
	search("oldbounce", 0)
	search("finalbounce", 1)
	search("ext:md", 1)
	search("sibling", 1)
	if _, err := os.Lstat(path(a.Filename)); !os.IsNotExist(err) {
		t.Fatalf("stale link: %v", err)
	}
	if link, err := os.Readlink(path(name)); s.store.ViewsEnabled() && (err != nil || link != target) {
		t.Fatalf("new link: %q, want %q: %v", link, target, err)
	}
	rec := doReq(h, "GET", a.ContentURL+"?download=1", nil, nil)
	disposition, params, err := mime.ParseMediaType(rec.Header().Get("Content-Disposition"))
	if err != nil || rec.Code != 200 || disposition != "attachment" || params["filename"] != name || rec.Body.String() != a.Filename ||
		strings.Contains(rec.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("download: %d %+v %s: %v", rec.Code, rec.Header(), rec.Body, err)
	}
	rec = doReq(h, "GET", a.ContentURL, nil, map[string]string{"Range": "bytes=1-3"})
	if rec.Code != 206 || rec.Body.String() != a.Filename[1:4] {
		t.Fatalf("range after rename: %d %s", rec.Code, rec.Body)
	}
	noop := renameFile(t, h, a.ID, " "+name+" ", token, 200)
	if noop.Seq != updated.Seq || !noop.UpdatedAt.Equal(updated.UpdatedAt) || noop.ID != updated.ID {
		t.Fatalf("no-op changed item: %+v", noop)
	}
	s.bus.Publish(&model.Event{Type: "boundary"})
	if ev := read(); ev.Type != "boundary" {
		t.Fatalf("unexpected event after no-op: %+v", ev)
	}
	replay, err := d.ListEventsSince(ctx, before.Seq, post.ChannelID, 10)
	if err != nil || len(replay) != 1 || replay[0].Seq != updated.Seq {
		t.Fatalf("rename replay: %+v %v", replay, err)
	}
}

func TestRenameAttachmentRejectsInvalidAndUnwritableFiles(t *testing.T) {
	s, d := newTestServer(t)
	h := s.Handler()
	post := selectionFixture(t, h, "note", "keep.txt", "second.txt")
	a := post.Attachments[0]
	for _, scope := range []string{"channels:read", "attachments:read", "items:write:notes"} {
		token := createTokenForTest(t, h, scope, []string{scope})
		renameFile(t, h, a.ID, "forbidden.txt", token, 403)
		renameFile(t, h, a.ID, a.Filename, token, 403)
	}
	for _, invalid := range []string{"", "  ", ".", " .. ", "...", "../file", "folder/file", "dir\\file", "zero\x00", "line\n", "\tfoo", "\x7f", "a\u0085b", strings.Repeat("é", 121)} {
		renameFile(t, h, a.ID, invalid, "", 400)
	}
	for _, body := range []string{"{", "{}", `{"filename":null}`, `{"filename":1}`, `{"filename":"ok"}{}`, "{\"filename\":\"a\xff\"}", strings.Repeat(" ", 4097)} {
		if rec := doReq(h, "PATCH", "/api/v1/attachments/"+a.ID, strings.NewReader(body), nil); rec.Code != 400 {
			t.Errorf("invalid %q: %d", body, rec.Code)
		}
	}
	if item, err := d.GetItem(t.Context(), post.ID); err != nil || item.Seq != post.Seq || item.Attachments[0].Filename != a.Filename {
		t.Fatalf("rejection changed item: %+v %v", item, err)
	}
	renameFile(t, h, "missing", "example", "", 404)
	renameFile(t, h, a.ID, strings.Repeat("é", 120), "", 200)
	renameFile(t, h, a.ID, ".env", "", 200)
	if _, _, err := d.DeleteAttachment(t.Context(), a.ID, "me"); err != nil {
		t.Fatal(err)
	}
	renameFile(t, h, a.ID, "trashed", "", 404)
	if _, err := d.SoftDeleteItem(t.Context(), post.ID, "me"); err != nil {
		t.Fatal(err)
	}
	renameFile(t, h, post.Attachments[1].ID, "trashed-parent", "", 404)
}

func TestRenameAttachmentLinkedSource(t *testing.T) {
	s, _ := newTestServer(t)
	h := s.Handler()
	original := filepath.Join(t.TempDir(), "original.wav")
	if err := os.WriteFile(original, []byte("recording"), 0600); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(map[string]any{"linked_paths": []string{original}})
	rec := doReq(h, "POST", "/api/v1/channels/general/items", bytes.NewReader(data), nil)
	var item model.Item
	if rec.Code != 201 || json.Unmarshal(rec.Body.Bytes(), &item) != nil {
		t.Fatal(rec.Code, rec.Body)
	}
	a := item.Attachments[0]
	path := func(name string) string {
		return s.store.ViewSymlinkPath("general", a.BlobHash, original, name, item.CreatedAt)
	}
	target, err := os.Readlink(path(a.Filename))
	if err != nil && s.store.ViewsEnabled() {
		t.Fatal(err)
	}
	updated := renameFile(t, h, a.ID, "arrangement.wav", "", 200)
	if file := updated.Attachments[0]; file.LinkedPath != original || file.Filename != "arrangement.wav" || file.StorageMode != "linked" {
		t.Fatal(file)
	}
	if data, err := os.ReadFile(original); err != nil || string(data) != "recording" {
		t.Fatal("original was touched", err)
	}
	if _, err := os.Lstat(filepath.Join(filepath.Dir(original), "arrangement.wav")); !os.IsNotExist(err) {
		t.Fatal("wrote into source directory", err)
	}
	if err := os.Rename(original, original+".offline"); err != nil {
		t.Fatal(err)
	}
	renameFile(t, h, a.ID, "final.wav", "", 200)
	if link, err := os.Readlink(path("final.wav")); s.store.ViewsEnabled() && (err != nil || link != target) {
		t.Fatalf("offline link: %q, want %q: %v", link, target, err)
	}
	for _, old := range []string{a.Filename, "arrangement.wav"} {
		if _, err := os.Lstat(path(old)); !os.IsNotExist(err) {
			t.Fatalf("stale link for %s: %v", old, err)
		}
	}
}

func TestRenameAttachmentSharedMirrorAndCollision(t *testing.T) {
	s, _ := newTestServerWithViews(t)
	h := s.Handler()
	first := selectionFixture(t, h, "", "same.txt")
	second := selectionFixture(t, h, "", "same.txt")
	a := first.Attachments[0]
	path := func(name string) string {
		return s.store.ViewSymlinkPath("general", a.BlobHash, "", name, first.CreatedAt)
	}
	assertData := func(name, want string) {
		t.Helper()
		if got, err := os.ReadFile(path(name)); err != nil || string(got) != want {
			t.Fatalf("%s = %q, want %q: %v", name, got, want, err)
		}
	}
	renameFile(t, h, a.ID, "copy.txt", "", 200)
	assertData("same.txt", "same.txt")
	assertData("copy.txt", "same.txt")
	renameFile(t, h, second.Attachments[0].ID, "copy.txt", "", 200)
	assertData("copy.txt", "same.txt")
	if _, err := os.Lstat(path("same.txt")); !os.IsNotExist(err) {
		t.Fatal("unshared old link remains", err)
	}
	if err := os.WriteFile(path("taken.txt"), []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	renameFile(t, h, a.ID, "taken.txt", "", 200)
	assertData("taken.txt", "private")
	assertData("copy.txt", "same.txt")
	location := doReq(h, "GET", "/api/v1/attachments/"+a.ID+"/location", nil, nil)
	var loc struct {
		Path string `json:"local_path"`
		Kind string `json:"kind"`
	}
	if json.Unmarshal(location.Body.Bytes(), &loc) != nil || loc.Kind != "view" || loc.Path == path("taken.txt") {
		t.Fatalf("wrong collision path: %s", location.Body)
	}
	if data, err := os.ReadFile(loc.Path); err != nil || string(data) != "same.txt" {
		t.Fatalf("incorrect target: %q %v", data, err)
	}
	renameFile(t, h, a.ID, "ready.txt", "", 200)
	assertData("ready.txt", "same.txt")
	if _, err := os.Lstat(loc.Path); !os.IsNotExist(err) {
		t.Fatal("stale collision link", err)
	}
	renameFile(t, h, a.ID, "taken.txt", "", 200)
	if rec := doReq(h, "DELETE", "/api/v1/attachments/"+a.ID, nil, nil); rec.Code != 200 {
		t.Fatal(rec.Code, rec.Body)
	}
	assertData("taken.txt", "private")
	if _, err := os.Lstat(loc.Path); !os.IsNotExist(err) {
		t.Fatal("orphan collision link after delete", err)
	}
}

func TestConcurrentAttachmentRenamesAgreeWithMirror(t *testing.T) {
	s, d := newTestServer(t)
	h := s.Handler()
	post := selectionFixture(t, h, "", "original.txt")
	a := post.Attachments[0]
	var group sync.WaitGroup
	for _, name := range []string{"alpha.txt", "bravo.txt", "charlie.txt", "delta.txt"} {
		group.Go(func() {
			body, _ := json.Marshal(map[string]string{"filename": name})
			rec := doReq(h, "PATCH", "/api/v1/attachments/"+a.ID, bytes.NewReader(body), nil)
			var item model.Item
			if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &item) != nil ||
				len(item.Attachments) != 1 || item.Attachments[0].Filename != name {
				t.Errorf("rename %s: %d %s", name, rec.Code, rec.Body)
			}
		})
	}
	group.Wait()
	current, err := d.GetItem(t.Context(), post.ID)
	if err != nil {
		t.Fatal(err)
	}
	want := expectedManagedPath(t, s, post.ChannelSlug, current.Attachments[0], post.CreatedAt)
	files, err := os.ReadDir(filepath.Dir(want))
	if err != nil || len(files) != 1 || files[0].Name() != filepath.Base(want) {
		t.Fatalf("expected just %s, got %v, %v", want, files, err)
	}
	if data, err := os.ReadFile(want); err != nil || string(data) != a.Filename {
		t.Fatalf("wrong original: %q %v", data, err)
	}
}
