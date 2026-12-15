package api

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/media"
	"github.com/user1303836/wzyrm/internal/model"
)

func selectionFixture(t *testing.T, h http.Handler, body string, files ...string) model.Item {
	t.Helper()
	var data bytes.Buffer
	form := multipart.NewWriter(&data)
	_ = form.WriteField("body", body)
	for _, name := range files {
		f, err := form.CreateFormFile("files", name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.Write([]byte(name))
	}
	form.Close()
	rec := doReq(h, "POST", "/api/v1/channels/general/items", &data, map[string]string{"Content-Type": form.FormDataContentType()})
	var item model.Item
	if rec.Code != 201 || json.Unmarshal(rec.Body.Bytes(), &item) != nil || len(item.Attachments) != len(files) {
		t.Fatal(rec.Code, rec.Body.String())
	}
	return item
}

func TestAudioRegionMetadataMerge(t *testing.T) {
	s, _ := newTestServer(t)
	h := s.Handler()
	item := selectionFixture(t, h, "recording", "one.wav", "two.wav")
	patch := func(body string, status int) map[string]any {
		t.Helper()
		res := doReq(h, "PATCH", "/api/v1/items/"+item.ID, strings.NewReader(body), nil)
		var updated model.Item
		if res.Code != status || status == 200 && json.Unmarshal(res.Body.Bytes(), &updated) != nil {
			t.Fatal(res.Code, res.Body.String())
		}
		return updated.Metadata
	}
	patch(`{"metadata":{"source":"piano"}}`, 200)
	a, b := item.Attachments[0].ID, item.Attachments[1].ID
	for _, id := range []string{a, b} {
		patch(`{"metadata_patch":{"audio_regions":{"`+id+`":{"r1":{"name":"Fill","start_ms":15,"end_ms":800}}}}}`, 200)
	}
	m := patch(`{"metadata_patch":{"audio_regions":{"`+a+`":{"r1":null}}}}`, 200)
	regions := m["audio_regions"].(map[string]any)
	if m["source"] != "piano" || len(regions[a].(map[string]any)) != 0 || len(regions[b].(map[string]any)) != 1 {
		t.Fatalf("merge lost sibling data: %+v", m)
	}
	patch(`{"metadata":{},"metadata_patch":{}}`, 400)
}

func TestShareExactSelection(t *testing.T) {
	s, d := newTestServer(t)
	h := s.Handler()
	item := selectionFixture(t, h, "private https://hidden.test/", "first.png", "second.txt", "private.pdf")
	a, b, c := item.Attachments[0], item.Attachments[1], item.Attachments[2]
	note := selectionFixture(t, h, "shared note")
	mint := func(include bool) model.Share {
		payload, _ := json.Marshal(map[string]any{"item_ids": []string{item.ID, note.ID}, "attachment_ids": []string{a.ID, a.ID, b.ID}, "include_post": include})
		rec := doReq(h, "POST", "/api/v1/shares", bytes.NewReader(payload), nil)
		var sh model.Share
		if rec.Code != 201 || json.Unmarshal(rec.Body.Bytes(), &sh) != nil || len(sh.AttachmentIDs) != 2 {
			t.Fatal(rec.Code, rec.Body.String())
		}
		return sh
	}
	exact, whole := mint(false), mint(true)
	if links, err := d.ListShares(t.Context()); err != nil || len(links) != 2 || len(links[0].AttachmentIDs) != 2 {
		t.Fatal(links, err)
	}
	for _, sh := range []model.Share{exact, whole} {
		page := doReq(h, "GET", sh.URL, nil, nil).Body.String()
		for _, want := range []string{a.Filename, b.Filename, note.Body} {
			if !strings.Contains(page, want) {
				t.Fatalf("missing %q in share", want)
			}
		}
		for _, private := range []string{"private", "hidden.test", c.ID, c.Filename} {
			if strings.Contains(page, private) != sh.IncludePost {
				t.Fatalf("wrong exposure for %q in %s", private, page)
			}
		}
		for _, att := range item.Attachments {
			rec := doReq(h, "GET", sh.URL+"/a/"+att.ID, nil, nil)
			if att.ID == c.ID && !sh.IncludePost {
				if rec.Code != 404 {
					t.Fatal("sibling bytes accessible", rec.Code)
				}
			} else if rec.Code != 200 || rec.Body.String() != att.Filename {
				t.Fatal(rec.Code, rec.Body.String())
			}
		}
	}
	doReq(h, "DELETE", "/api/v1/attachments/"+a.ID, nil, nil)
	if page := doReq(h, "GET", exact.URL, nil, nil).Body.String(); strings.Contains(page, a.Filename) || strings.Contains(page, c.ID) || strings.Contains(page, "hidden.test") {
		t.Fatal("selection widened after deletion")
	}
	if rec := doReq(h, "POST", "/api/v1/shares", strings.NewReader(`{"attachment_ids":["missing"]}`), nil); rec.Code != 404 {
		t.Fatal(rec.Code)
	}
}

func TestDeleteSingleAttachment(t *testing.T) {
	s, d := newTestServer(t)
	h := s.Handler()
	ctx := t.Context()
	item := selectionFixture(t, h, "lastingnote", "dropname.png", "keepname.txt")
	a, b := item.Attachments[0], item.Attachments[1]
	if a.Filename != "dropname.png" {
		a, b = b, a
	}
	path := "/api/v1/attachments/" + a.ID
	mirror := s.store.ViewSymlinkPath(item.ChannelSlug, a.BlobHash, "", a.Filename, item.CreatedAt)
	_, linkErr := os.Lstat(mirror)
	if _, err := d.AddOfflinePin(ctx, "attachment", a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.UpdateAttachmentExtractedText(ctx, a.ID, "droprecognized", "me"); err != nil {
		t.Fatal(err)
	}
	search := func(term string, want int) {
		t.Helper()
		if rows, err := d.Search(ctx, model.SearchQuery{Text: term}); err != nil || len(rows) != want {
			t.Fatalf("%q returned %d, want %d, %v", term, len(rows), want, err)
		}
	}
	search("droprecognized", 1)
	search("dropname", 1)
	raw, _, err := d.CreateAPIToken(ctx, "other", []string{"items:write:notes"}, "test")
	if err != nil {
		t.Fatal(err)
	}
	if rec := doReq(h, "DELETE", path, nil, map[string]string{"Authorization": "Bearer " + raw}); rec.Code != 403 {
		t.Fatal(rec.Code)
	}
	sub := s.bus.Subscribe(nil, 4)
	defer s.bus.Unsubscribe(sub)
	if rec := doReq(h, "DELETE", path, nil, nil); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"item_deleted":false`) {
		t.Fatal(rec.Code, rec.Body.String())
	}
	select {
	case ev := <-sub.C:
		if ev.Type != "item.updated" || ev.ItemID != item.ID {
			t.Fatal(ev)
		}
	default:
		t.Fatal("missing update")
	}
	if rec := doReq(h, "DELETE", path, nil, nil); rec.Code != 404 {
		t.Fatal(rec.Code)
	}
	if pins, err := d.ListOfflinePins(ctx); err != nil || len(pins) != 0 {
		t.Fatal(pins, err)
	}
	if _, err := s.store.Store.Stat(ctx, a.BlobHash); err != nil {
		t.Fatal("removed file must stay recoverable", err)
	}
	if _, err := os.Lstat(mirror); linkErr == nil && !os.IsNotExist(err) {
		t.Fatal("orphan view", err)
	}
	got, err := d.GetItem(ctx, item.ID)
	if err != nil || got.Body != item.Body || len(got.Attachments) != 1 || got.Attachments[0].ID != b.ID {
		t.Fatal(got, err)
	}
	search("droprecognized", 0)
	search("dropname", 0)
	search("lastingnote", 1)
	search("keepname", 1)
	twin := selectionFixture(t, h, "", b.Filename)
	doReq(h, "DELETE", "/api/v1/attachments/"+b.ID, nil, nil)
	if _, err := s.store.Store.Stat(ctx, b.BlobHash); err != nil {
		t.Fatal("removed shared blob", err)
	}
	if _, err := d.GetItem(ctx, item.ID); err != nil {
		t.Fatal("removed note", err)
	}
	mirror = s.store.ViewSymlinkPath(item.ChannelSlug, b.BlobHash, "", b.Filename, twin.CreatedAt)
	if _, err := os.Stat(mirror); linkErr == nil && err != nil {
		t.Fatal("removed shared mirror", err)
	}
	rec := doReq(h, "DELETE", "/api/v1/attachments/"+twin.Attachments[0].ID, nil, nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"item_deleted":true`) {
		t.Fatal(rec.Code, rec.Body.String())
	}
	if _, err := d.GetItem(ctx, twin.ID); err == nil {
		t.Fatal("empty post survived")
	}
}

func TestVideoSlice(t *testing.T) {
	s, _ := newTestServer(t)
	h := s.Handler()
	item := selectionFixture(t, h, "", "fake.mp4")
	url := "/api/v1/attachments/" + item.Attachments[0].ID + "/video-slice?"
	for _, query := range []string{"", "start_ms=-1&end_ms=500", "start_ms=2&end_ms=2", "start_ms=900&end_ms=1", "start_ms=../1&end_ms=2", "start_ms=1&end_ms=99999999999999999999"} {
		if rec := doReq(h, "GET", url+query, nil, nil); rec.Code != 400 {
			t.Fatalf("%s returned %d", query, rec.Code)
		}
	}
	proc := s.media
	s.cfg.Media.FFmpegPath = filepath.Join(t.TempDir(), "no-ffmpeg")
	s.media = media.NewProcessor(s.cfg, s.db, s.store, s.bus)
	if rec := doReq(h, "GET", url+"start_ms=400&end_ms=1250", nil, nil); rec.Code != 503 {
		t.Fatal(rec.Code)
	}
	s.media = proc
	if !proc.HasFFmpeg() {
		t.Skip("ffmpeg unavailable")
	}
	path := filepath.Join(t.TempDir(), "demo.mp4")
	if out, err := exec.CommandContext(t.Context(), proc.FFmpegPath(), "-y", "-f", "lavfi", "-i", "testsrc=duration=2:size=128x96:rate=20", "-pix_fmt", "yuv420p", path).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	payload, _ := json.Marshal(map[string]any{"linked_paths": []string{path}})
	post := doReq(h, "POST", "/api/v1/channels/general/items", bytes.NewReader(payload), nil)
	if post.Code != 201 || json.Unmarshal(post.Body.Bytes(), &item) != nil {
		t.Fatal(post.Body.String())
	}
	url = "/api/v1/attachments/" + item.Attachments[0].ID
	if rec := doReq(h, "GET", url+"/video-slice?start_ms=999&end_ms=3000", nil, nil); rec.Code != 400 {
		t.Fatal(rec.Code, rec.Body.String())
	}
	rec := doReq(h, "GET", url+"/video-slice?start_ms=400&end_ms=1250", nil, nil)
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "video/mp4" || !strings.Contains(rec.Header().Get("Content-Disposition"), "demo_clip_400-1250.mp4") || !bytes.Contains(rec.Body.Bytes(), []byte("ftyp")) {
		t.Fatal(rec.Code, rec.Header(), rec.Body.Len())
	}
	if rec := doReq(h, "DELETE", url, nil, nil); rec.Code != 200 {
		t.Fatal(rec.Code)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal("deleted linked original", err)
	}
}

func TestAttachmentDeletePreservesPendingUpload(t *testing.T) {
	s, d := newTestServer(t)
	h := s.Handler()
	ctx := t.Context()
	item := selectionFixture(t, h, "keep", "same.png")
	att := item.Attachments[0]
	sess, err := d.CreateUploadSession(ctx, "another.png", "image/png", att.SizeBytes, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := d.CompleteUploadSession(ctx, sess.ID, att.BlobHash, att.SizeBytes); err != nil {
		t.Fatal(err)
	}
	remove := func(id string) {
		t.Helper()
		if res := doReq(h, "DELETE", "/api/v1/attachments/"+id, nil, nil); res.Code != 200 {
			t.Fatal(res.Code, res.Body.String())
		}
	}
	remove(att.ID)
	if _, err := s.store.Store.Stat(ctx, att.BlobHash); err != nil {
		t.Fatal("pending upload lost its bytes", err)
	}
	body, _ := json.Marshal(map[string]any{"upload_ids": []string{sess.ID}})
	res := doReq(h, "POST", "/api/v1/channels/general/items", bytes.NewReader(body), nil)
	var next model.Item
	if res.Code != 201 || json.Unmarshal(res.Body.Bytes(), &next) != nil || len(next.Attachments) != 1 {
		t.Fatal(res.Code, res.Body.String())
	}
	remove(next.Attachments[0].ID)
	if res := doReq(h, "POST", "/api/v1/trash/empty", nil, nil); res.Code != 200 {
		t.Fatal(res.Code, res.Body.String())
	}
	if _, err := s.store.Store.Stat(ctx, att.BlobHash); err == nil {
		t.Fatal("completed, attached upload kept an orphan alive")
	}
	if _, err := d.GetUploadSession(ctx, sess.ID); err == nil {
		t.Fatal("a stale session could recreate the removed file")
	}
}

func TestDerivedSearchAndTextExport(t *testing.T) {
	s, d := newTestServer(t)
	h := s.Handler()
	item := selectionFixture(t, h, "private collaboration notes", "drumtake.wav", "private.wav")
	var source model.Attachment
	for _, a := range item.Attachments {
		if a.Filename == "drumtake.wav" {
			source = a
		}
	}
	create := func(body, relation string, meta map[string]any) model.Item {
		t.Helper()
		payload, _ := json.Marshal(map[string]any{"body": body, "ref_item_ids": []string{item.ID}, "ref_relation": relation, "metadata": meta})
		res := doReq(h, "POST", "/api/v1/channels/general/items", bytes.NewReader(payload), nil)
		var post model.Item
		if res.Code != 201 || json.Unmarshal(res.Body.Bytes(), &post) != nil || len(post.Refs) != 1 || post.Refs[0].Relation != relation || len(post.Attachments) != 0 {
			t.Fatal(res.Code, res.Body.String())
		}
		return post
	}
	loop := create("", "derived", map[string]any{"derived_kind": "audio_loop", "source_item_id": item.ID, "source_attachment_id": source.ID, "source_filename": source.Filename, "start_ms": 200, "end_ms": 2400})
	if hits, err := d.Search(t.Context(), model.SearchQuery{Text: "drumtake"}); err != nil || len(hits) != 2 {
		t.Fatal("loop should be findable by source filename", len(hits), err)
	}
	collection := create("", "embed", map[string]any{"kind": "shelf_collection", "shelf_entries": []any{map[string]string{"item_id": item.ID, "attachment_id": source.ID}}})
	for _, post := range []model.Item{collection, loop} {
		res := doReq(h, "GET", "/api/v1/items/"+post.ID+"/text", nil, nil)
		if res.Code != 200 || strings.Contains(res.Body.String(), "private") || post.ID == collection.ID && strings.TrimSpace(res.Body.String()) != source.Filename {
			t.Fatal(res.Code, res.Body.String())
		}
	}
	quote := create("> passage\n\n— Example\nhttps://example.org", "derived", map[string]any{"derived_kind": "article_quote", "quote": "passage", "source_item_id": item.ID, "source_url": "https://example.org"})
	if len(quote.Links) > 0 {
		t.Fatal("a quote should not trigger new link downloads")
	}
}

func TestMirrorFollowsMovesAndDeletes(t *testing.T) {
	s, _ := newTestServer(t)
	h := s.Handler()
	post := selectionFixture(t, h, "move", "one.txt", "shared.txt")
	twin := selectionFixture(t, h, "stay", "shared.txt")
	path := func(slug string, item model.Item, filename string) string {
		for _, a := range item.Attachments {
			if a.Filename == filename {
				return s.store.ViewSymlinkPath(slug, a.BlobHash, a.LinkedPath, filename, item.CreatedAt)
			}
		}
		t.Fatal("missing attachment", filename)
		return ""
	}
	if _, err := os.Readlink(path("general", post, "one.txt")); err != nil {
		if os.PathSeparator == '\\' {
			t.Skip("symlinks unavailable")
		}
		t.Fatal(err)
	}
	check := func(slug, filename string, present bool) {
		t.Helper()
		p := path(slug, post, filename)
		if present {
			if b, err := os.ReadFile(p); err != nil || string(b) != filename {
				t.Errorf("missing %s: %v", p, err)
			}
		} else if _, err := os.Lstat(p); !os.IsNotExist(err) {
			t.Errorf("orphan mirror: %s", p)
		}
	}
	call := func(method, route, data string) {
		t.Helper()
		res := doReq(h, method, "/api/v1/"+route, strings.NewReader(data), nil)
		if res.Code != http.StatusOK {
			t.Fatal(res.Code, res.Body.String())
		}
	}
	call("PATCH", "items/"+post.ID, `{"channel_slug":"notes"}`)
	check("general", "one.txt", false)
	check("general", "shared.txt", true)
	check("notes", "one.txt", true)
	check("notes", "shared.txt", true)
	call("DELETE", "items/"+twin.ID, "")
	check("general", "shared.txt", false)
	call("POST", "items/batch", `{"action":"move","item_ids":["`+post.ID+`"],"channel_slug":"general"}`)
	check("notes", "one.txt", false)
	check("general", "one.txt", true)
	call("POST", "items/batch", `{"action":"delete","item_ids":["`+post.ID+`"]}`)
	check("general", "one.txt", false)
	check("general", "shared.txt", false)
}

func TestMirrorCleanedOnContainerDelete(t *testing.T) {
	for _, kind := range []string{"channel", "thread"} {
		t.Run(kind, func(t *testing.T) {
			s, d := newTestServer(t)
			h := s.Handler()
			post := selectionFixture(t, h, "delete", "gone.txt")
			a := post.Attachments[0]
			link := s.store.ViewSymlinkPath("general", a.BlobHash, "", a.Filename, post.CreatedAt)
			if _, err := os.Readlink(link); err != nil {
				if os.PathSeparator == '\\' {
					t.Skip("symlinks unavailable")
				}
				t.Fatal(err)
			}
			route := "/api/v1/channels/general"
			if kind == "thread" {
				th, _, err := d.CreateThread(t.Context(), post.ChannelID, nil, "Delete me", "", "me")
				if err != nil {
					t.Fatal(err)
				}
				rec := doReq(h, "PATCH", "/api/v1/items/"+post.ID, strings.NewReader(`{"thread_id":"`+th.ID+`"}`), nil)
				if rec.Code != 200 {
					t.Fatal(rec.Code, rec.Body.String())
				}
				route = "/api/v1/threads/" + th.ID
			}
			rec := doReq(h, "DELETE", route, nil, nil)
			if rec.Code != 200 {
				t.Fatal(rec.Code, rec.Body.String())
			}
			if _, err := os.Lstat(link); !os.IsNotExist(err) {
				t.Error("orphaned link", link)
			}
		})
	}
}

func TestEditedLinkedFileDoesNotReuseAttachmentCreationTime(t *testing.T) {
	s, d := newTestServer(t)
	h := s.Handler()
	ch, err := d.GetChannel(t.Context(), "general")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "take.txt")
	if err := os.WriteFile(path, []byte("first"), 0600); err != nil {
		t.Fatal(err)
	}
	item, _, err := d.CreateItem(t.Context(), db.CreateItemInput{ChannelID: ch.ID, Attachments: []db.CreateAttachmentInput{{
		Kind: "file", Filename: "take.txt", StorageMode: "linked", LinkedPath: path, SizeBytes: 5,
	}}})
	if err != nil {
		t.Fatal(err)
	}
	att := item.Attachments[0]
	url := "/api/v1/attachments/" + att.ID + "/content"
	if got := doReq(h, "GET", url, nil, nil); got.Body.String() != "first" {
		t.Fatal(got.Body.String())
	}
	if err := os.WriteFile(path, []byte("later"), 0600); err != nil {
		t.Fatal(err)
	}
	previous := att.CreatedAt.UTC().Format(http.TimeFormat)
	got := doReq(h, "GET", url, nil, map[string]string{"If-Modified-Since": previous})
	if got.Code != 200 || got.Body.String() != "later" {
		t.Errorf("edit lost to stale cache validator: %d %q", got.Code, got.Body.String())
	}
	got = doReq(h, "GET", url, nil, map[string]string{"Range": "bytes=1-2"})
	if got.Code != 206 || got.Body.String() != "at" {
		t.Errorf("partial read: %d %q", got.Code, got.Body.String())
	}
}

func TestMirrorRemovedWhenLinkedItemExpires(t *testing.T) {
	s, d := newTestServer(t)
	ctx := t.Context()
	ch, err := d.GetChannel(ctx, "_")
	if err != nil {
		t.Fatal(err)
	}
	original := filepath.Join(t.TempDir(), "original.txt")
	if err := os.WriteFile(original, []byte("source"), 0600); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-time.Hour)
	item, _, err := d.CreateItem(ctx, db.CreateItemInput{ChannelID: ch.ID, ExpiresAt: &past, Attachments: []db.CreateAttachmentInput{{
		Kind: "file", Filename: "original.txt", StorageMode: "linked", LinkedPath: original,
	}}})
	if err != nil {
		t.Fatal(err)
	}
	s.rebuildAllViewSymlinks(ctx)
	link := s.store.ViewSymlinkPath("_", "", original, "original.txt", item.CreatedAt)
	if _, err := os.Readlink(link); err != nil {
		if os.PathSeparator == '\\' {
			t.Skip("symlinks unavailable")
		}
		t.Fatal(err)
	}
	if err := s.SweepExpired(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(link); !os.IsNotExist(err) {
		t.Fatal("expired link survived", err)
	}
	if content, err := os.ReadFile(original); err != nil || string(content) != "source" {
		t.Fatal("linked original changed", err)
	}
}
