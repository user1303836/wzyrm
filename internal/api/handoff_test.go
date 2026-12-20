package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/model"
)

func TestHandoffChecksCachedFiguresBeforeReplacingLibrary(t *testing.T) {
	ctx := t.Context()
	source, srcDB := newTestServer(t)
	item := selectionFixture(t, source.Handler(), "https://example.org/article")
	data := makeTestPNGBytes(t, 24, 24)
	hash, n, err := source.store.Store.Put(ctx, bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := srcDB.SaveLinkEmbedMedia(ctx, item.Links[0].ID, []model.LinkMedia{{
		URL: "https://example.org/figure.png", BlobHash: hash, SizeBytes: n,
	}}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "snapshot.db")
	if err := srcDB.VacuumInto(ctx, path); err != nil {
		t.Fatal(err)
	}
	for _, state := range []string{"missing", "corrupt"} {
		t.Run(state, func(t *testing.T) {
			dest, dstDB := newTestServer(t)
			before := selectionFixture(t, dest.Handler(), "keep this post")
			if state == "corrupt" {
				if _, _, err := dest.store.Store.Put(ctx, bytes.NewReader(data)); err != nil {
					t.Fatal(err)
				}
				p, _ := dest.store.OriginalLocalPath(hash)
				if err := os.WriteFile(p, make([]byte, n), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := dest.importHandoff(ctx, path); err == nil {
				t.Error("accepted snapshot with unavailable figure")
			}
			if _, err := dstDB.GetItem(ctx, before.ID); err != nil {
				t.Fatalf("replaced the destination: %v", err)
			}
		})
	}
}

func TestHandoffChecksOriginalsBeforeReplacingLibrary(t *testing.T) {
	ctx := t.Context()
	source, srcDB := newTestServer(t)
	item := selectionFixture(t, source.Handler(), "incoming", "recording.wav")
	file := item.Attachments[0]
	path := filepath.Join(t.TempDir(), "snapshot.db")
	if err := srcDB.VacuumInto(ctx, path); err != nil {
		t.Fatal(err)
	}
	sum, _, err := hashFileAndSize(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, state := range []string{"missing", "pin only", "same size corruption"} {
		t.Run(state, func(t *testing.T) {
			dest, dstDB := newTestServer(t)
			before := selectionFixture(t, dest.Handler(), "keep this post")
			switch state {
			case "pin only":
				if _, _, err := dest.store.OfflineCache.Put(ctx, strings.NewReader(file.Filename)); err != nil {
					t.Fatal(err)
				}
				body, _ := json.Marshal(map[string]any{"hashes": []string{file.BlobHash}})
				check := doReq(dest.Handler(), "POST", "/api/v1/handoff/check-blobs", bytes.NewReader(body), nil)
				var inventory checkBlobsResponse
				if json.Unmarshal(check.Body.Bytes(), &inventory) != nil || inventory.MissingCount != 1 {
					t.Errorf("pin suppressed transfer of original: %s", check.Body)
				}
			case "same size corruption":
				hash, _, err := dest.store.Store.Put(ctx, strings.NewReader(file.Filename))
				if err != nil {
					t.Fatal(err)
				}
				p, _ := dest.store.Store.LocalPath(hash)
				if err := os.WriteFile(p, bytes.Repeat([]byte{'x'}, len(file.Filename)), 0600); err != nil {
					t.Fatal(err)
				}
			}
			f, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			rec := doReq(dest.Handler(), "POST", "/api/v1/handoff/commit", f, map[string]string{"X-Wzyrm-Snapshot-SHA256": sum})
			if _, err := dstDB.GetItem(ctx, before.ID); err != nil || rec.Code < 400 {
				t.Fatalf("incomplete handoff replaced the destination: status %d, original post %v", rec.Code, err)
			}
		})
	}
}

func TestHandoffRetiresOnlyAnAcknowledgedUnchangedSource(t *testing.T) {
	for _, reason := range []string{"wrong library", "negative acknowledgment", "save during commit", "file during inventory", "figure during inventory"} {
		t.Run(reason, func(t *testing.T) {
			s, d := newTestServer(t)
			ctx := t.Context()
			lib, err := d.LibraryID(ctx)
			if err != nil {
				t.Fatal(err)
			}
			ch, err := d.GetChannel(ctx, "general")
			if err != nil {
				t.Fatal(err)
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/v1/handoff/check-blobs":
					if reason == "figure during inventory" {
						hash, n, err := s.store.Store.Put(ctx, strings.NewReader("new figure"))
						if err != nil {
							t.Error(err)
							return
						}
						post, _, err := d.CreateItem(ctx, db.CreateItemInput{ChannelID: ch.ID, Body: "https://example.org/article"})
						if err != nil {
							t.Error(err)
							return
						}
						if _, _, err := d.SaveLinkEmbedMedia(ctx, post.Links[0].ID, []model.LinkMedia{{
							URL: "https://example.org/figure.png", BlobHash: hash, SizeBytes: n,
						}}); err != nil {
							t.Error(err)
						}
					}
					if reason == "file during inventory" {
						hash, size, err := s.store.Store.Put(ctx, strings.NewReader("new file"))
						if err != nil {
							t.Error(err)
						}
						_, _, err = d.CreateItem(ctx, db.CreateItemInput{ChannelID: ch.ID, Attachments: []db.CreateAttachmentInput{{
							Filename: "new.txt", Kind: "file", BlobHash: hash, SizeBytes: size, StorageMode: "managed",
						}}})
						if err != nil {
							t.Error(err)
						}
					}
					_ = json.NewEncoder(w).Encode(checkBlobsResponse{TargetLibraryID: "other"})
				case "/api/v1/handoff/commit":
					if reason == "file during inventory" || reason == "figure during inventory" {
						t.Error("sent a snapshot referencing a file never transferred")
					}
					id := lib
					if reason == "wrong library" {
						id = "other"
					}
					if reason == "save during commit" {
						if _, _, err := d.CreateItem(ctx, db.CreateItemInput{ChannelID: ch.ID, Body: "late save"}); err != nil {
							t.Error(err)
						}
					}
					_ = json.NewEncoder(w).Encode(map[string]any{"ok": reason != "negative acknowledgment", "library_id": id})
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			s.runLibraryHandoff(server.URL, "", true)
			if s.handoffState.Phase != "failed" || d.RelocatedTo(ctx) != "" {
				t.Fatalf("retired despite %s: %+v", reason, s.handoffState)
			}
		})
	}
}

func TestHandoffRejectsInconsistentInventory(t *testing.T) {
	s, _ := newTestServer(t)
	hash := strings.Repeat("a", 64)
	for name, reply := range map[string]checkBlobsResponse{
		"short":       {MissingHashes: []string{"bad"}, MissingCount: 1},
		"unknown":     {MissingHashes: []string{strings.Repeat("b", 64)}, MissingCount: 1},
		"duplicate":   {ExistingHashes: []string{hash}, ExistingCount: 1, MissingHashes: []string{hash}, MissingCount: 1},
		"omitted":     {},
		"wrong count": {ExistingHashes: []string{hash}, ExistingCount: 2},
	} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_ = json.NewEncoder(w).Encode(reply)
			}))
			defer server.Close()
			if _, err := s.callTargetCheckBlobs(t.Context(), server.URL, "", "source", []string{hash}); err == nil {
				t.Error("accepted inconsistent destination inventory")
			}
		})
	}
}
