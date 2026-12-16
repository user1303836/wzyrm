package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/user1303836/wzyrm/internal/config"
	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/media"
	"github.com/user1303836/wzyrm/internal/model"
	"github.com/user1303836/wzyrm/internal/storage"
)

func clipSource(t *testing.T, s *Server, linked bool) model.Attachment {
	t.Helper()
	return clipSourceFrom(t, s, linked, "testsrc2=size=128x96:rate=20:duration=2", 2)
}

func clipSourceFrom(t *testing.T, s *Server, linked bool, video string, seconds int) model.Attachment {
	t.Helper()
	if !s.media.HasFFmpeg() {
		t.Skip("requires ffmpeg and ffprobe")
	}
	path := filepath.Join(t.TempDir(), "camera.take.mp4")
	out, err := exec.CommandContext(t.Context(), s.media.FFmpegPath(), "-nostdin", "-v", "error",
		"-f", "lavfi", "-i", video, "-f", "lavfi", "-i", fmt.Sprintf("sine=frequency=440:duration=%d", seconds),
		"-c:v", "libx264", "-c:a", "aac", path).CombinedOutput()
	if err != nil {
		t.Fatalf("create source: %v: %s", err, out)
	}
	field := "local_paths"
	if linked {
		field = "linked_paths"
	}
	data, _ := json.Marshal(map[string][]string{field: {path}})
	resp := doReq(s.Handler(), http.MethodPost, "/api/v1/channels/general/items", bytes.NewReader(data), nil)
	var item model.Item
	if resp.Code != 201 || json.Unmarshal(resp.Body.Bytes(), &item) != nil || len(item.Attachments) != 1 {
		t.Fatal(resp.Code, resp.Body.String())
	}
	return item.Attachments[0]
}

func TestSaveVideoClip(t *testing.T) {
	s, d := newTestServer(t)
	h := s.Handler()
	source := clipSourceFrom(t, s, false,
		"color=red:s=128x96:r=20:d=17[a];color=blue:s=128x96:r=20:d=31[b];color=lime:s=128x96:r=20:d=4[c];[a][b][c]concat=n=3", 52)
	channel, err := d.GetChannel(t.Context(), "notes")
	if err != nil {
		t.Fatal(err)
	}
	url := "/api/v1/attachments/" + source.ID + "/clips"
	body := fmt.Sprintf(`{"channel_id":%q,"start_ms":17000,"end_ms":48000,"tags":["edit"],"device":"Studio"}`, channel.ID)
	resp := doReq(h, "POST", url, strings.NewReader(body), nil)
	var item model.Item
	if resp.Code != 201 || json.Unmarshal(resp.Body.Bytes(), &item) != nil || len(item.Attachments) != 1 {
		t.Fatal(resp.Code, resp.Body.String())
	}
	if item.ChannelID != channel.ID || item.SourceDevice != "Studio" || len(item.Tags) != 1 || item.Tags[0].Name != "edit" ||
		len(item.Refs) != 1 || item.Refs[0].Relation != "derived" || item.Refs[0].TargetItemID != source.ItemID {
		t.Fatalf("unexpected post: %+v", item)
	}
	meta := item.Metadata
	if meta["derived_kind"] != "video_clip" || meta["source_attachment_id"] != source.ID ||
		meta["source_item_id"] != source.ItemID || meta["source_filename"] != source.Filename ||
		meta["start_ms"] != float64(17000) || meta["end_ms"] != float64(48000) {
		t.Fatalf("unexpected provenance: %+v", meta)
	}
	clip := item.Attachments[0]
	if clip.Kind != "video" || clip.MimeType != "video/mp4" || clip.StorageMode != "managed" || clip.StorageBackend != "local" ||
		clip.Filename != "camera.take_clip_17000-48000.mp4" || clip.ID == source.ID || clip.BlobHash == source.BlobHash ||
		clip.Width == nil || *clip.Width != 128 || clip.Height == nil || *clip.Height != 96 ||
		clip.DurationMs == nil || *clip.DurationMs < 30950 || *clip.DurationMs > 31050 ||
		clip.Metadata["video_codec"] == nil || clip.Metadata["audio_codec"] == nil ||
		clip.SpriteFrames == nil || *clip.SpriteFrames != media.SpriteFrameCount {
		t.Fatalf("unexpected clip: %+v", clip)
	}
	path, ok := s.store.Store.LocalPath(clip.BlobHash)
	if !ok {
		t.Fatal("missing saved MP4")
	}
	// Check every frame at the reported 00:17–00:48 cut, including both boundaries.
	rgb, err := exec.CommandContext(t.Context(), s.media.FFmpegPath(), "-nostdin", "-v", "error", "-i", path,
		"-vf", "scale=1:1", "-pix_fmt", "rgb24", "-f", "rawvideo", "-").Output()
	if err != nil || len(rgb) != 31*20*3 {
		t.Fatal("expected 31 seconds of video at 20 fps", len(rgb)/3, err)
	}
	for i := 0; i < len(rgb); i += 3 {
		if rgb[i] > 20 || rgb[i+1] > 20 || rgb[i+2] < 220 {
			t.Fatalf("frame %d outside the blue selection: %v", i/3, rgb[i:i+3])
		}
	}
	for _, preview := range []string{clip.ThumbURL, clip.SpriteURL} {
		if preview == "" {
			t.Fatal("missing preview URL")
		}
		img := doReq(h, "GET", preview, nil, nil)
		if img.Code != 200 || img.Header().Get("Content-Type") != "image/jpeg" || img.Body.Len() == 0 {
			t.Fatalf("missing preview %s: %d", preview, img.Code)
		}
	}
	content := doReq(h, "GET", clip.ContentURL, nil, nil)
	if content.Code != 200 || !bytes.Contains(content.Body.Bytes(), []byte("ftyp")) || int64(content.Body.Len()) != clip.SizeBytes ||
		fmt.Sprintf("%x", sha256.Sum256(content.Body.Bytes())) != clip.BlobHash {
		t.Fatal("clip does not match stored MP4", content.Code, content.Body.Len())
	}
	mirror := s.store.ViewSymlinkPath(item.ChannelSlug, clip.BlobHash, "", clip.Filename, item.CreatedAt)
	if b, err := os.ReadFile(mirror); os.PathSeparator != '\\' && (err != nil || !bytes.Equal(b, content.Body.Bytes())) {
		t.Fatal("missing clip in views", err)
	}
	files, err := d.ListFiles(t.Context(), db.FileQuery{Kind: "video", Filename: clip.Filename})
	if err != nil || files.TotalCount != 1 || len(files.Rows) != 1 || files.Rows[0].AttachmentID != clip.ID {
		t.Fatal("clip missing from Files", files.Rows, err)
	}
	hits, err := d.Search(t.Context(), model.SearchQuery{Text: "clip", Types: []string{"video"}})
	if err != nil || len(hits) != 1 || hits[0].ID != item.ID {
		t.Fatal("clip missing from search", hits, err)
	}
	share := createTestShare(t, h, map[string]any{"attachment_id": clip.ID})
	download := share.URL + "/a/"
	if res := doReq(h, "GET", download+clip.ID, nil, nil); res.Code != 200 || !bytes.Equal(res.Body.Bytes(), content.Body.Bytes()) {
		t.Fatal("share did not serve the cut", res.Code)
	}
	if res := doReq(h, "GET", download+source.ID, nil, nil); res.Code != 404 {
		t.Fatal("clip share exposed the original", res.Code)
	}
	if entries, err := os.ReadDir(s.store.TempDir); err != nil || len(entries) != 0 {
		t.Fatal("staging files left behind", entries, err)
	}
}

func TestSaveVideoClipOfflineStorage(t *testing.T) {
	s, _ := newTestServer(t)
	managed := clipSource(t, s, false)
	linked := clipSource(t, s, true)
	drive := filepath.Join(t.TempDir(), "offline", "blobs")
	if err := s.store.SwapDestination(drive, "missing-drive", "NAS"); err != nil {
		t.Fatal(err)
	}
	save := func(id string) *httptest.ResponseRecorder {
		return doReq(s.Handler(), "POST", "/api/v1/attachments/"+id+"/clips",
			strings.NewReader(`{"channel_id":"notes","start_ms":100,"end_ms":1000}`), nil)
	}
	if res := save(managed.ID); res.Code != 503 || !strings.Contains(res.Body.String(), "storage") {
		t.Fatal("missing drive should make the original unavailable", res.Code, res.Body.String())
	}
	res := save(linked.ID)
	var item model.Item
	if res.Code != 201 || json.Unmarshal(res.Body.Bytes(), &item) != nil || len(item.Attachments) != 1 {
		t.Fatal(res.Code, res.Body.String())
	}
	clip := item.Attachments[0]
	if _, ok := s.store.Spool.LocalPath(clip.BlobHash); !ok || clip.ThumbURL == "" || clip.SpriteURL == "" {
		t.Fatal("expected spooled MP4 and previews", clip)
	}
	if _, err := os.Stat(drive); !os.IsNotExist(err) {
		t.Fatal("unexpected write to offline mount", err)
	}
}

func TestSaveVideoClipRemoteStorage(t *testing.T) {
	root := t.TempDir()
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := filepath.Join(root, filepath.Base(r.URL.Path))
		if r.Method != "PUT" {
			http.ServeFile(w, r, path)
			return
		}
		f, err := os.Create(path)
		if err != nil {
			t.Error(err)
			w.WriteHeader(500)
			return
		}
		defer f.Close()
		if _, err := io.Copy(f, r.Body); err != nil {
			t.Error(err)
			w.WriteHeader(500)
		}
	}))
	defer remote.Close()
	s, d := newTestServer(t)
	s.cfg.Storage.Backend = "s3"
	s.cfg.Storage.S3 = config.S3Config{
		Endpoint: remote.URL, Bucket: "test", ForcePathStyle: true, AccessKeyID: "test", SecretAccessKey: "test",
	}
	store, err := storage.NewManager(s.cfg)
	if err != nil {
		t.Fatal(err)
	}
	s.store = store
	s.media = media.NewProcessor(s.cfg, d, store, s.bus)
	source := clipSource(t, s, false)
	if err := store.Local.Delete(t.Context(), source.BlobHash); err != nil {
		t.Fatal(err)
	}
	h := s.Handler()
	res := doReq(h, "POST", "/api/v1/attachments/"+source.ID+"/clips",
		strings.NewReader(`{"channel_id":"general","start_ms":100,"end_ms":1000}`), nil)
	var item model.Item
	if res.Code != 201 || json.Unmarshal(res.Body.Bytes(), &item) != nil || len(item.Attachments) != 1 {
		t.Fatal(res.Code, res.Body.String())
	}
	clip := item.Attachments[0]
	if err := store.Local.Delete(t.Context(), clip.BlobHash); err != nil {
		t.Fatal(err)
	}
	content := doReq(h, "GET", clip.ContentURL, nil, nil)
	if clip.StorageBackend != "s3" || content.Code != 200 || fmt.Sprintf("%x", sha256.Sum256(content.Body.Bytes())) != clip.BlobHash {
		t.Fatal("saved clip did not round-trip through S3", clip, content.Code)
	}
}

func TestSaveVideoClipClampsToLinkedSource(t *testing.T) {
	s, _ := newTestServer(t)
	h := s.Handler()
	source := clipSource(t, s, true)
	url := "/api/v1/attachments/" + source.ID + "/clips"
	save := func(start int) *strings.Reader {
		return strings.NewReader(fmt.Sprintf(`{"channel_id":"general","start_ms":%d,"end_ms":6000}`, start))
	}
	if rec := doReq(h, "POST", url, save(2000), nil); rec.Code != 400 {
		t.Fatal("empty range after clamping", rec.Code, rec.Body.String())
	}
	resp := doReq(h, "POST", url, save(1000), nil)
	var item model.Item
	if resp.Code != 201 || json.Unmarshal(resp.Body.Bytes(), &item) != nil || len(item.Attachments) != 1 {
		t.Fatal(resp.Code, resp.Body.String())
	}
	clip := item.Attachments[0]
	if clip.Filename != "camera.take_clip_1000-2000.mp4" || item.Metadata["end_ms"] != float64(2000) ||
		clip.DurationMs == nil || *clip.DurationMs < 950 || *clip.DurationMs > 1050 || clip.LinkedPath != "" {
		t.Fatal("expected clamped range", item.Metadata, clip)
	}
	if err := os.Remove(source.LinkedPath); err != nil {
		t.Fatal(err)
	}
	if rec := doReq(h, "POST", url, save(1000), nil); rec.Code != 503 || !strings.Contains(rec.Body.String(), "offline") {
		t.Fatal("linked source should be offline", rec.Code, rec.Body.String())
	}
	rec := doReq(h, "GET", clip.ContentURL, nil, map[string]string{"Range": "bytes=4-7"})
	if rec.Code != http.StatusPartialContent || rec.Body.String() != "ftyp" {
		t.Fatal("clip no longer playable independently", rec.Code, rec.Body.String())
	}
}

func TestSaveVideoClipRetry(t *testing.T) {
	s, _ := newTestServer(t)
	h := s.Handler()
	source := clipSource(t, s, true)
	route := "/api/v1/attachments/" + source.ID + "/clips"
	body := `{"channel_id":"notes","start_ms":0,"end_ms":950,"capture_id":"retry-one","tags":["take"]}`
	headers := map[string]string{"X-Device-Name": "Tablet", "X-Wzyrm-Client": "client"}
	sub := s.bus.Subscribe(nil, 8)
	defer s.bus.Unsubscribe(sub)
	responses := make(chan *httptest.ResponseRecorder, 2)
	for range 2 {
		go func() { responses <- doReq(h, "POST", route, strings.NewReader(body), headers) }()
	}
	resp, replay := <-responses, <-responses
	if replay.Code == 201 {
		resp, replay = replay, resp
	}
	var first, duplicate, second model.Item
	if resp.Code != 201 || json.Unmarshal(resp.Body.Bytes(), &first) != nil || first.SourceDevice != "Tablet" {
		t.Fatal(resp.Code, resp.Body.String())
	}
	if replay.Code != 200 || json.Unmarshal(replay.Body.Bytes(), &duplicate) != nil || duplicate.ID != first.ID ||
		len(duplicate.Attachments) != 1 || duplicate.Attachments[0].ThumbURL == "" {
		t.Fatal("concurrent retry did not return the completed post", replay.Code, replay.Body.String())
	}
	if err := os.Remove(source.LinkedPath); err != nil {
		t.Fatal(err)
	}
	resp = doReq(h, "POST", route, strings.NewReader(body), headers)
	if resp.Code != 200 || json.Unmarshal(resp.Body.Bytes(), &second) != nil || second.ID != first.ID || second.Seq != first.Seq {
		t.Fatal("retry rendered the clip again", resp.Code, resp.Body.String())
	}
	for _, changed := range []string{strings.Replace(body, "950", "990", 1), strings.Replace(body, "take", "alt", 1)} {
		if rec := doReq(h, "POST", route, strings.NewReader(changed), headers); rec.Code != 409 {
			t.Fatal("mismatched capture", rec.Code, rec.Body.String())
		}
	}
	for _, want := range []string{"item.created", "attachment.ready"} {
		select {
		case ev := <-sub.C:
			if ev.Type != want || ev.ItemID != first.ID || want == "item.created" && ev.ClientID != "client" {
				t.Fatalf("unexpected event: %+v", ev)
			}
		default:
			t.Fatalf("missing %s event", want)
		}
	}
	if len(sub.C) != 0 {
		t.Fatal("unexpected replay events")
	}
}

func TestSaveVideoClipReplyWithScopedToken(t *testing.T) {
	s, d := newTestServer(t)
	h := s.Handler()
	source := clipSource(t, s, false)
	parent := selectionFixture(t, h, "Pick a cut")
	token, _, err := d.CreateAPIToken(t.Context(), "clip editor", []string{"attachments:read", "items:write:general"}, "editor")
	if err != nil {
		t.Fatal(err)
	}
	headers := map[string]string{"Authorization": "Bearer " + token}
	url := "/api/v1/attachments/" + source.ID + "/clips"
	post := func(field, id, capture string, status int) model.Item {
		t.Helper()
		body := fmt.Sprintf(`{"channel_id":"general","start_ms":0,"end_ms":500,%q:%q,"capture_id":%q}`, field, id, capture)
		rec := doReq(h, "POST", url, strings.NewReader(body), headers)
		var item model.Item
		if rec.Code != status || json.Unmarshal(rec.Body.Bytes(), &item) != nil {
			t.Fatal(rec.Code, rec.Body.String())
		}
		return item
	}
	first := post("parent_id", parent.ID, "reply", 201)
	if first.ThreadID == nil || len(first.Refs) != 1 || first.Refs[0].Target != nil {
		t.Fatalf("missing thread or exposed the source post without channel read permission: %+v", first)
	}
	if retry := post("parent_id", parent.ID, "reply", 200); retry.ID != first.ID || retry.Refs[0].Target != nil {
		t.Fatal("unexpected reply replay", retry)
	}
	post("parent_id", source.ItemID, "reply", 409)
	for _, next := range []model.Item{post("parent_id", parent.ID, "another", 201), post("thread_id", *first.ThreadID, "third", 201)} {
		if next.ThreadID == nil || *next.ThreadID != *first.ThreadID || next.ID == first.ID ||
			next.Attachments[0].ID == first.Attachments[0].ID || next.Attachments[0].BlobHash != first.Attachments[0].BlobHash {
			t.Fatal("expected distinct replies sharing the same stored bytes", first, next)
		}
	}
	if updated, err := d.GetItem(t.Context(), parent.ID); err != nil || updated.ReplyCount != 3 {
		t.Fatal("unexpected replies", updated, err)
	}
}

func TestSaveVideoClipValidation(t *testing.T) {
	s, d := newTestServer(t)
	h := s.Handler()
	video := selectionFixture(t, h, "", "fake.mp4").Attachments[0]
	audio := selectionFixture(t, h, "", "sample.wav").Attachments[0]
	valid := `{"channel_id":"notes","start_ms":0,"end_ms":500}`
	post := func(id, body string, status int, headers map[string]string) string {
		t.Helper()
		rec := doReq(h, "POST", "/api/v1/attachments/"+id+"/clips", strings.NewReader(body), headers)
		if rec.Code != status {
			t.Fatalf("%s: expected %d, got %d %s", body, status, rec.Code, rec.Body.String())
		}
		return rec.Body.String()
	}
	for _, fields := range []string{
		`"start_ms":0`, `"end_ms":1`, `"start_ms":null,"end_ms":1`, `"start_ms":-1,"end_ms":1`,
		`"start_ms":1,"end_ms":1`, `"start_ms":2,"end_ms":1`, `"start_ms":0.4,"end_ms":1`,
		`"start_ms":0,"end_ms":9223372036854775808`, `"start_ms":"0","end_ms":1`,
		`"start_ms":0,"end_ms":1,"parent_id":"x","thread_id":"y"`,
		`"start_ms":0,"end_ms":1,"capture_id":"` + strings.Repeat("x", 129) + `"`,
		`"start_ms":0,"end_ms":1,"source_filename":"spoofed"`,
	} {
		post(video.ID, `{"channel_id":"notes",`+fields+"}", 400, nil)
	}
	post(video.ID, valid+"{}", 400, nil)
	post(video.ID, `{"start_ms":0,"end_ms":1}`, 400, nil)
	post(video.ID, strings.Replace(valid, "notes", "missing", 1), 404, nil)
	post("missing", valid, 404, nil)
	post(audio.ID, valid, 400, nil)
	post(video.ID, `{"channel_id":"notes","parent_id":"`+audio.ItemID+`","start_ms":0,"end_ms":10}`, 400, nil)
	post(video.ID, valid, 401, map[string]string{"Authorization": "Bearer invalid"})
	for _, scopes := range [][]string{{"items:write"}, {"attachments:read"}, {"attachments:read", "items:write:general"}} {
		token, _, err := d.CreateAPIToken(t.Context(), "restricted", scopes, "test")
		if err != nil {
			t.Fatal(err)
		}
		post(video.ID, valid, 403, map[string]string{"Authorization": "Bearer " + token})
	}
	ffmpeg := s.cfg.Media.FFmpegPath
	s.cfg.Media.FFmpegPath = filepath.Join(t.TempDir(), "no-ffmpeg")
	s.media.ReloadFFmpeg(s.cfg)
	msg := post(video.ID, valid, 503, nil)
	if !strings.Contains(msg, "media_tools_missing") || !strings.Contains(msg, "Enable audio and video tools") {
		t.Fatal(msg)
	}
	s.cfg.Media.FFmpegPath = ffmpeg
	s.media.ReloadFFmpeg(s.cfg)
	if s.media.HasFFmpeg() {
		post(video.ID, valid, 422, nil)
		if err := s.store.Store.Delete(t.Context(), video.BlobHash); err != nil {
			t.Fatal(err)
		}
		post(video.ID, valid, 404, nil)
	}
	if items, err := d.ListItemsPage(t.Context(), db.ListItemsFilter{}); err != nil || items.TotalCount != 2 {
		t.Fatal("unexpected partial save", items.TotalCount, err)
	}
	if entries, err := os.ReadDir(s.store.TempDir); err != nil || len(entries) != 0 {
		t.Fatal("staging files left behind", entries, err)
	}
}

func TestSaveVideoClipLastSilentFrame(t *testing.T) {
	s, d := newTestServer(t)
	if !s.media.HasFFmpeg() {
		t.Skip("requires ffmpeg and ffprobe")
	}
	path := filepath.Join(t.TempDir(), "silent.mp4")
	if out, err := exec.CommandContext(t.Context(), s.media.FFmpegPath(), "-nostdin", "-v", "error",
		"-f", "lavfi", "-i", "testsrc=size=127x95:rate=25:duration=0.2", "-c:v", "libx264", "-pix_fmt", "yuv444p", path).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	h := s.Handler()
	payload, _ := json.Marshal(map[string][]string{"local_paths": {path}})
	rec := doReq(h, "POST", "/api/v1/channels/general/items", bytes.NewReader(payload), nil)
	var source, clip model.Item
	if rec.Code != 201 || json.Unmarshal(rec.Body.Bytes(), &source) != nil || len(source.Attachments) != 1 {
		t.Fatal(rec.Code, rec.Body)
	}
	route := "/api/v1/attachments/" + source.Attachments[0].ID + "/clips"
	rec = doReq(h, "POST", route, strings.NewReader(`{"channel_id":"notes","start_ms":160,"end_ms":900,"tags":["lastframe"]}`), nil)
	if rec.Code != 201 || json.Unmarshal(rec.Body.Bytes(), &clip) != nil || len(clip.Attachments) != 1 {
		t.Fatal(rec.Code, rec.Body)
	}
	file := clip.Attachments[0]
	if file.Filename != "silent_clip_160-200.mp4" || file.ThumbURL == "" || file.AudioChannels != nil || file.DurationMs == nil || *file.DurationMs != 40 {
		t.Fatal("last frame lost or mislabeled", file)
	}
	if hits, err := d.Search(t.Context(), db.ParseSearchQuery("tag:lastframe in:#notes")); err != nil || len(hits) != 1 || hits[0].ID != clip.ID {
		t.Fatal("saved clip missing from search", hits, err)
	}
	if files, err := os.ReadDir(s.store.TempDir); err != nil || len(files) != 0 {
		t.Fatal("staged clip remained after save", files, err)
	}
}

func TestSaveVideoClipRenderFailure(t *testing.T) {
	s, d := newTestServer(t)
	source := clipSource(t, s, false)
	// A valid probe followed by an encoder that fails after the output file was created.
	s.cfg.Media.FFmpegPath = s.media.FFmpegPaths().FFprobe
	s.media.ReloadFFmpeg(s.cfg)
	body := fmt.Sprintf(`{"channel_id":"general","parent_id":%q,"start_ms":0,"end_ms":400}`, source.ItemID)
	res := doReq(s.Handler(), "POST", "/api/v1/attachments/"+source.ID+"/clips", strings.NewReader(body), nil)
	if res.Code != 422 || !strings.Contains(res.Body.String(), "trim this video") {
		t.Fatal(res.Code, res.Body.String())
	}
	if entries, err := os.ReadDir(s.store.TempDir); err != nil || len(entries) != 0 {
		t.Fatal("leaked an incomplete clip", entries, err)
	}
	if item, err := d.GetItem(t.Context(), source.ItemID); err != nil || item.ReplyThreadID != nil {
		t.Fatal("failed clip created a reply thread", item, err)
	}
}
