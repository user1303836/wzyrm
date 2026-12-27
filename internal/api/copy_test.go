package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/model"
)

func hasSharedThumbnail(t *testing.T, source string, copy model.Attachment) bool {
	t.Helper()
	original, err := os.Stat(source)
	if err != nil {
		t.Fatal(err)
	}
	if copy.ThumbURL == "" {
		// Previews are regenerated when the derived directory cannot use hardlinks.
		probe := source + ".probe"
		if err := os.Link(source, probe); err != nil {
			if !errors.Is(err, os.ErrPermission) && !errors.Is(err, errors.ErrUnsupported) {
				t.Fatal(err)
			}
			t.Logf("preview hardlinks unavailable: %v", err)
			return false
		}
		_ = os.Remove(probe)
		t.Fatal("copy lost its thumbnail despite hardlink support")
	}
	shared, err := os.Stat(filepath.Join(filepath.Dir(source), copy.ID+".jpg"))
	if err != nil || !os.SameFile(original, shared) {
		t.Fatal("thumbnail is not shared", err)
	}
	return true
}

func TestCopyThreadReferencesAndUndo(t *testing.T) {
	s, d := newTestServer(t)
	h := s.Handler()
	ctx := t.Context()
	post := selectionFixture(t, h, "Design picks", "first.jpg", "second.jpg")
	file := post.Attachments[1]
	original, ok := s.store.OriginalLocalPath(file.BlobHash)
	if !ok {
		t.Fatal("missing blob")
	}
	before, err := os.Stat(original)
	if err != nil {
		t.Fatal(err)
	}
	thumb := filepath.Join(s.store.DerivedDir, file.ID+".jpg")
	if err := os.WriteFile(thumb, []byte("preview"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := d.UpdateAttachmentMediaDetails(ctx, file.ID, db.MediaMetaUpdate{ThumbPath: thumb}); err != nil {
		t.Fatal(err)
	}
	ch, err := d.GetChannel(ctx, "notes")
	if err != nil {
		t.Fatal(err)
	}
	th, _, err := d.CreateThread(ctx, ch.ID, nil, "Website-redesign", "", "me")
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/v1/channels/" + ch.ID + "/items/copy"
	payload, _ := json.Marshal(map[string]any{"thread_id": th.ID, "entries": []db.CopyEntry{
		{ItemID: post.ID, AttachmentID: file.ID}, {ItemID: post.ID},
	}})
	for _, scopes := range [][]string{
		{"items:write:notes", "channels:read"}, {"items:write:notes", "attachments:read"}, {"channels:read", "attachments:read", "items:write:general"},
	} {
		token := createTokenForTest(t, h, "denied", scopes)
		if rec := doReq(h, "POST", path, bytes.NewReader(payload), map[string]string{"Authorization": "Bearer " + token}); rec.Code != 403 {
			t.Fatal(scopes, rec.Code, rec.Body.String())
		}
	}
	token := createTokenForTest(t, h, "collector", []string{"channels:read", "attachments:read", "items:write:notes"})
	headers := map[string]string{"Authorization": "Bearer " + token, "X-Wzyrm-Client": "test"}
	sub := s.bus.Subscribe(nil, 8)
	defer s.bus.Unsubscribe(sub)
	rec := doReq(h, "POST", path, bytes.NewReader(payload), headers)
	var copies []model.Item
	if rec.Code != http.StatusCreated || json.Unmarshal(rec.Body.Bytes(), &copies) != nil || len(copies) != 2 {
		t.Fatal(rec.Code, rec.Body.String())
	}
	for _, item := range copies {
		select {
		case ev := <-sub.C:
			if ev.ItemID != item.ID || ev.ClientID != "test" || ev.Type != "item.created" {
				t.Fatal(ev)
			}
		default:
			t.Fatal("missing live event")
		}
	}
	single := copies[0].Attachments
	if len(single) != 1 || single[0].Filename != file.Filename || single[0].BlobHash != file.BlobHash || len(copies[1].Attachments) != 2 {
		t.Fatal("incorrect files", copies)
	}
	after, err := os.Stat(original)
	if err != nil || !os.SameFile(before, after) {
		t.Fatal("rewrote blob", err)
	}
	var blobs int
	err = filepath.WalkDir(s.store.CurrentBlobDir(), func(path string, entry os.DirEntry, err error) error {
		if err == nil && entry.Type().IsRegular() {
			blobs++
		}
		return err
	})
	if err != nil || blobs != 2 {
		t.Fatalf("expected only two original blobs, got %d: %v", blobs, err)
	}
	check := func(path string, want int) {
		t.Helper()
		res := doReq(h, "GET", path, nil, nil)
		var items []model.Item
		if res.Code != 200 || json.Unmarshal(res.Body.Bytes(), &items) != nil || len(items) != want {
			t.Fatal(path, res.Code, res.Body.String())
		}
	}
	check("/api/v1/channels/general/items", 1)
	check("/api/v1/items?channel=notes", 0)
	check("/api/v1/items?channel=notes&thread_id="+th.ID, 2)
	check("/api/v1/items?channel=general&thread_id="+th.ID, 0)
	check("/api/v1/channels/notes/items?thread_id="+th.ID, 2)
	for _, route := range []string{"/api/v1/items?channel=notes&", "/api/v1/channels/notes/items?"} {
		path := route + "thread_id=" + th.ID
		if res := doReq(h, "GET", path, nil, headers); strings.Contains(res.Body.String(), "local_path") {
			t.Fatal("paths must be opt-in", res.Body.String())
		}
		var items []model.Item
		res := doReq(h, "GET", path+"&include_paths=true", nil, headers)
		if res.Code != 200 || json.Unmarshal(res.Body.Bytes(), &items) != nil || len(items) != 2 {
			t.Fatal(res.Code, res.Body.String())
		}
		for _, item := range items {
			for _, att := range item.Attachments {
				data, err := os.ReadFile(att.LocalPath)
				if err != nil || string(data) != att.Filename {
					t.Fatal("incorrect path", att, err)
				}
			}
		}
	}
	if res := doReq(h, "GET", single[0].ContentURL, nil, map[string]string{"Range": "bytes=0-2"}); res.Code != 206 || res.Body.String() != "sec" {
		t.Fatal(res.Code, res.Body.String())
	}
	if hasSharedThumbnail(t, thumb, single[0]) {
		if res := doReq(h, "GET", single[0].ThumbURL, nil, nil); res.Code != 200 || res.Body.String() != "preview" {
			t.Fatal(res.Code, res.Body.String())
		}
	}
	undo, _ := json.Marshal(map[string]any{"action": "delete", "item_ids": []string{copies[0].ID, copies[1].ID}})
	if res := doReq(h, "POST", "/api/v1/items/batch", bytes.NewReader(undo), headers); res.Code != 200 {
		t.Fatal(res.Code, res.Body.String())
	}
	check("/api/v1/channels/notes/items?thread_id="+th.ID, 0)
	for _, copy := range copies {
		if res := doReq(h, "DELETE", "/api/v1/trash/item/"+copy.ID, nil, nil); res.Code != 200 {
			t.Fatal(res.Code, res.Body.String())
		}
	}
	check("/api/v1/channels/general/items", 1)
	if res := doReq(h, "GET", file.ContentURL, nil, nil); res.Body.String() != file.Filename {
		t.Fatal(res.Code, res.Body.String())
	}
	if text, err := os.ReadFile(thumb); err != nil || string(text) != "preview" {
		t.Fatal("purged original preview", err)
	}
}

func TestCopyRejectsForgedAndMissingFiles(t *testing.T) {
	s, _ := newTestServer(t)
	h := s.Handler()
	post := selectionFixture(t, h, "Original", "one.png")
	for _, body := range []string{
		`{"entries":[]}`,
		`{"entries":[{"item_id":"` + post.ID + `","blob_hash":"fabricated"}]}`,
		`{"entries":[{"item_id":"` + post.ID + `","attachment_id":"missing"}]}`,
		`{"thread_id":"missing","entries":[{"item_id":"` + post.ID + `"}]}`,
	} {
		if res := doReq(h, "POST", "/api/v1/channels/general/items/copy", strings.NewReader(body), nil); res.Code != 400 {
			t.Fatal(res.Code, res.Body.String())
		}
	}
}

func TestCopySurvivesSourcePurgeAndFailedBatch(t *testing.T) {
	s, d := newTestServer(t)
	h, ctx := s.Handler(), t.Context()
	post := selectionFixture(t, h, "Reference", "board.jpg")
	file := post.Attachments[0]
	thumb := filepath.Join(s.store.DerivedDir, file.ID+".jpg")
	if err := os.WriteFile(thumb, []byte("poster"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := d.UpdateAttachmentMediaDetails(ctx, file.ID, db.MediaMetaUpdate{ThumbPath: thumb}); err != nil {
		t.Fatal(err)
	}
	thread, _, err := d.CreateThread(ctx, post.ChannelID, nil, "Website-redesign", "", "me")
	if err != nil {
		t.Fatal(err)
	}
	copyFiles := func(entries ...db.CopyEntry) *httptest.ResponseRecorder {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"thread_id": thread.ID, "entries": entries})
		return doReq(h, "POST", "/api/v1/channels/general/items/copy", bytes.NewReader(body), nil)
	}
	first := db.CopyEntry{ItemID: post.ID, AttachmentID: file.ID}
	before, err := os.ReadDir(s.store.DerivedDir)
	if err != nil {
		t.Fatal(err)
	}
	failed := copyFiles(first, db.CopyEntry{ItemID: post.ID, AttachmentID: "gone"})
	after, err := os.ReadDir(s.store.DerivedDir)
	if err != nil || failed.Code != 400 || len(before) != len(after) {
		t.Fatal("failed copy left a derivative behind", failed.Code, before, after, err)
	}
	resp := copyFiles(first)
	var copies []model.Item
	if resp.Code != 201 || json.Unmarshal(resp.Body.Bytes(), &copies) != nil || len(copies) != 1 || len(copies[0].Attachments) != 1 {
		t.Fatal(resp.Code, copies)
	}
	copy := copies[0].Attachments[0]
	expected := map[string]string{copy.ContentURL: file.Filename}
	if hasSharedThumbnail(t, thumb, copy) {
		expected[copy.ThumbURL] = "poster"
	}
	for _, path := range []string{"/api/v1/items/" + post.ID, "/api/v1/trash/item/" + post.ID} {
		if res := doReq(h, "DELETE", path, nil, nil); res.Code != 200 {
			t.Fatal(res.Code, res.Body.String())
		}
	}
	for path, want := range expected {
		if res := doReq(h, "GET", path, nil, nil); res.Code != 200 || res.Body.String() != want {
			t.Fatal(path, res.Code, res.Body.String())
		}
	}
	path, kind := s.attachmentPath(ctx, &copy, &copies[0])
	if s.store.ViewsEnabled() && kind != "view" {
		t.Fatalf("source deletion removed a shared view: %q (%s)", path, kind)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != file.Filename {
		t.Fatal("copied file no longer readable after source purge", path, err)
	}
}
