package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/model"
)

func newTestServerWithViews(t *testing.T) (*Server, *db.DB) {
	t.Helper()
	s, d := newTestServer(t)
	if !s.store.ViewsEnabled() {
		t.Skip("requires filesystem symlinks")
	}
	return s, d
}

func expectedManagedPath(t *testing.T, s *Server, slug string, a model.Attachment, at time.Time) string {
	t.Helper()
	if s.store.ViewsEnabled() {
		return s.store.ViewSymlinkPath(slug, a.BlobHash, a.LinkedPath, a.Filename, at)
	}
	path, ok := s.store.OriginalLocalPath(a.BlobHash)
	if !ok {
		t.Fatalf("missing original for %s", a.ID)
	}
	return path
}

func checkSkippedMirror(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		// The channel directory may already exist when creating its first link fails.
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			t.Fatalf("unexpected mirror entry: %s", entry.Name())
		}
		if files, err := os.ReadDir(filepath.Join(dir, entry.Name())); err != nil || len(files) != 0 {
			t.Fatalf("unexpected mirrored files: %v %v", files, err)
		}
	}
}

func TestLibraryWithoutViewSymlinks(t *testing.T) {
	for _, failAt := range []string{"startup", "upload"} {
		t.Run(failAt, func(t *testing.T) {
			failures := 0
			s, d := newTestServerWithSymlink(t, t.TempDir(), func(target, path string) error {
				if failAt == "upload" && strings.HasPrefix(filepath.Base(path), ".symlink-probe-") {
					return os.WriteFile(path, nil, 0600)
				}
				failures++
				return &os.LinkError{Op: "symlink", Old: target, New: path, Err: syscall.Errno(1314)}
			})
			h, ctx := s.Handler(), t.Context()
			checkBytes := func(a model.Attachment, want string) {
				t.Helper()
				rec := doReq(h, "GET", a.ContentURL, nil, nil)
				if rec.Code != 200 || rec.Body.String() != want {
					t.Fatalf("read %s: %d %q, want %q", a.ID, rec.Code, rec.Body, want)
				}
			}
			post := uploadFileItem(t, h, "general", "old.wav", []byte("first"), "draft")
			file := post.Attachments[0]
			checkBytes(file, "first")
			status := doReq(h, "GET", "/api/v1/status", nil, nil)
			var state model.SystemStatus
			if status.Code != 200 || json.Unmarshal(status.Body.Bytes(), &state) != nil || state.Storage.ViewsMirror {
				t.Fatalf("unexpected mirror status: %d %s", status.Code, status.Body)
			}
			updated := renameFile(t, h, file.ID, "take.wav", "", 200)
			if a := updated.Attachments[0]; a.Filename != "take.wav" || a.BlobHash != file.BlobHash {
				t.Fatalf("rename response: %+v", a)
			}
			if a, err := d.GetAttachment(ctx, file.ID); err != nil || a.Filename != "take.wav" || a.BlobHash != file.BlobHash {
				t.Fatalf("stored rename: %+v %v", a, err)
			}
			checkBytes(file, "first")
			rec := doReq(h, "GET", "/api/v1/attachments/"+file.ID+"/location", nil, nil)
			var location struct{ Kind, Filename string }
			if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &location) != nil || location.Kind != "blob" || location.Filename != "take.wav" {
				t.Fatalf("expected original blob location: %d %s", rec.Code, rec.Body)
			}

			thread, _, err := d.CreateThread(ctx, post.ChannelID, &post.ID, "Feedback", "", "me")
			if err != nil {
				t.Fatal(err)
			}
			reply := uploadFileItem(t, h, "general", "reply.txt", []byte("feedback"), "")
			rec = doJSONReq(h, "PATCH", "/api/v1/items/"+reply.ID, map[string]string{"thread_id": thread.ID}, nil)
			if rec.Code != 200 {
				t.Fatal(rec.Code, rec.Body)
			}
			checkReply := func(channelID string) {
				t.Helper()
				it, err := d.GetItem(ctx, reply.ID)
				if err != nil || it.ChannelID != channelID || it.ThreadID == nil || *it.ThreadID != thread.ID || len(it.Attachments) != 1 {
					t.Fatalf("lost reply: %+v %v", it, err)
				}
				checkBytes(it.Attachments[0], "feedback")
			}
			itemPath := "/api/v1/items/" + post.ID
			rec = doReq(h, "PATCH", itemPath, strings.NewReader(`{"channel_slug":"notes"}`), nil)
			if rec.Code != 200 {
				t.Fatal(rec.Code, rec.Body)
			}
			moved := patchChannel(t, h, "notes", `{"name":"sessions"}`, 200)
			if it, err := d.GetItem(ctx, post.ID); err != nil || it.ChannelSlug != "sessions" {
				t.Fatalf("move and channel rename: %+v %v", it, err)
			}
			checkReply(moved.ID)
			if rec := doReq(h, "DELETE", itemPath, nil, nil); rec.Code != 200 {
				t.Fatal(rec.Code, rec.Body)
			}
			if _, err := d.GetAttachment(ctx, file.ID); !errors.Is(err, db.ErrNotFound) {
				t.Fatalf("deleted file still visible: %v", err)
			}
			postJSONMergeTest(t, h, itemPath+"/restore", nil, nil, 200, nil)
			checkBytes(file, "first")
			attachmentPath := "/api/v1/attachments/" + file.ID
			if rec := doReq(h, "DELETE", attachmentPath, nil, nil); rec.Code != 200 {
				t.Fatal(rec.Code, rec.Body)
			}
			postJSONMergeTest(t, h, attachmentPath+"/restore", nil, nil, 200, nil)
			checkBytes(file, "first")

			merge := func(a, b model.Channel, name string, contents map[string]string) model.Channel {
				t.Helper()
				var result model.MergeChannelsResult
				postJSONMergeTest(t, h, "/api/v1/channels/merge", map[string]any{
					"source_channel_ids": []string{a.ID, b.ID}, "name": name,
				}, nil, 200, &result)
				var items []model.Item
				rec := doReq(h, "GET", "/api/v1/channels/"+result.TargetChannel.ID+"/items", nil, nil)
				if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &items) != nil || len(items) != len(contents) {
					t.Fatalf("merged posts: %d %s", rec.Code, rec.Body)
				}
				for _, it := range items {
					want, ok := contents[it.ID]
					if !ok || len(it.Attachments) != 1 || it.Attachments[0].Filename != "take.wav" {
						t.Fatalf("unexpected post in merge: %+v", it)
					}
					checkBytes(it.Attachments[0], want)
					delete(contents, it.ID)
				}
				checkReply(result.TargetChannel.ID)
				return result.TargetChannel
			}
			empty := createChannelForMergeTest(t, h, "Empty")
			first := merge(moved, empty, "Joined", map[string]string{post.ID: "first"})
			other := createChannelForMergeTest(t, h, "Other")
			second := uploadFileItem(t, h, other.Slug, "take.wav", []byte("second"), "another take")
			duplicate := uploadFileItem(t, h, other.Slug, "take.wav", []byte("first"), "same bytes")
			merge(first, other, other.Name, map[string]string{post.ID: "first", second.ID: "second", duplicate.ID: "first"})
			s.rebuildAllViewSymlinks(ctx)
			s.replaceAllViewSymlinks(ctx)
			if rec := doReq(h, "DELETE", itemPath, nil, nil); rec.Code != 200 {
				t.Fatal(rec.Code, rec.Body)
			}
			if rec := doReq(h, "DELETE", "/api/v1/trash/item/"+post.ID, nil, nil); rec.Code != 200 {
				t.Fatal(rec.Code, rec.Body)
			}
			checkBytes(duplicate.Attachments[0], "first")
			if failures != 1 {
				t.Fatalf("expected one denied symlink attempt, got %d", failures)
			}
			checkSkippedMirror(t, s.store.ViewsDir)
		})
	}
}

func TestViewFailureDuringMutation(t *testing.T) {
	for _, operation := range []string{"rename file", "rename channel", "merge"} {
		for _, tc := range []struct {
			cause error
			want  int
		}{{syscall.Errno(1314), 200}, {os.ErrPermission, 200}, {syscall.ENOSPC, 500}} {
			t.Run(operation+"/"+tc.cause.Error(), func(t *testing.T) {
				var failedPath string
				s, d := newTestServerWithSymlink(t, t.TempDir(), func(target, path string) error {
					if strings.HasPrefix(filepath.Base(path), ".symlink-probe-") {
						return os.WriteFile(path, nil, 0600)
					}
					failedPath = path
					return &os.LinkError{Op: "symlink", Old: target, New: path, Err: tc.cause}
				})
				h := s.Handler()
				// The channel predates the mirror, so each mutation needs a new link.
				s.store.EnableViewsMirror = false
				item := uploadFileItem(t, h, "notes", "original.txt", []byte("keep"), "")
				s.store.EnableViewsMirror = true
				a := item.Attachments[0]
				method, route, body := "PATCH", "/api/v1/attachments/"+a.ID, `{"filename":"new.txt"}`
				wantSlug, wantName := "notes", "new.txt"
				switch operation {
				case "rename channel":
					route, body = "/api/v1/channels/notes", `{"name":"renamed"}`
					wantSlug, wantName = "renamed", a.Filename
				case "merge":
					method, route, body = "POST", "/api/v1/channels/merge", `{"source_channel_ids":["notes","audio"],"name":"merged"}`
					wantSlug, wantName = "merged", a.Filename
				}
				rec := doReq(h, method, route, strings.NewReader(body), nil)
				if rec.Code != tc.want || failedPath == "" {
					t.Fatalf("got %d %s, symlink path=%q", rec.Code, rec.Body, failedPath)
				}
				current, err := d.GetItem(t.Context(), item.ID)
				if err != nil {
					t.Fatal(err)
				}
				if tc.want == http.StatusInternalServerError {
					var result struct{ Error string }
					if json.Unmarshal(rec.Body.Bytes(), &result) != nil || !strings.Contains(result.Error, "free space") ||
						strings.Contains(result.Error, s.store.DataDir) || strings.Contains(result.Error, ".merge-stage-") {
						t.Fatalf("unsafe or unhelpful error: %s", rec.Body)
					}
					if !s.store.ViewsEnabled() || current.ChannelSlug != "notes" || current.Attachments[0].Filename != a.Filename || current.Seq != item.Seq {
						t.Fatalf("failed mutation did not roll back: %+v", current)
					}
				} else if s.store.ViewsEnabled() || current.ChannelSlug != wantSlug || current.Attachments[0].Filename != wantName {
					t.Fatalf("mutation did not commit with unavailable mirror: %+v", current)
				}
				if rec := doReq(h, "GET", a.ContentURL, nil, nil); rec.Code != 200 || rec.Body.String() != "keep" {
					t.Fatalf("lost original bytes: %d %s", rec.Code, rec.Body)
				}
				checkSkippedMirror(t, s.store.ViewsDir)
			})
		}
	}
}

func TestStorageErrorsKeepPathsInServerLog(t *testing.T) {
	s, _ := newTestServer(t)
	h := s.Handler()
	missing := filepath.Join(s.store.DataDir, "missing-private-directory")
	s.store.TempDir = missing
	for _, tc := range []struct {
		path string
		body any
		want int
	}{
		{"/api/v1/uploads", map[string]string{"filename": "track.wav"}, 500},
		{"/api/v1/channels/notes/items", map[string][]string{"local_paths": {missing}}, 400},
		{"/api/v1/channels/notes/items", map[string][]string{"linked_paths": {missing}}, 400},
	} {
		var logs bytes.Buffer
		previous := log.Writer()
		log.SetOutput(&logs)
		rec := doJSONReq(h, "POST", tc.path, tc.body, nil)
		log.SetOutput(previous)
		if rec.Code != tc.want || strings.Contains(rec.Body.String(), filepath.Base(missing)) || !strings.Contains(logs.String(), missing) {
			t.Fatalf("storage error: status=%d response=%s log=%s", rec.Code, rec.Body, &logs)
		}
	}
}
