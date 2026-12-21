package db

import (
	"context"
	"errors"
	"testing"
)

func TestRenameAttachmentRollsBackSearchAndMirror(t *testing.T) {
	d := openTestDB(t)
	post := recallPost(t, d, CreateItemInput{Attachments: []CreateAttachmentInput{
		{Kind: "file", Filename: "oldname.txt", BlobHash: "shared"},
		{Kind: "file", Filename: "oldname.txt", BlobHash: "shared"},
	}})
	id := post.Attachments[0].ID
	for _, failCommit := range []bool{false, true} {
		ctx, cancel := context.WithCancel(t.Context())
		undone := false
		item, ev, err := d.RenameAttachment(ctx, id, "newname.txt", "me", func(old ViewAttachmentInfo, name string, peers []ViewAttachmentInfo) (func() error, error) {
			if old.ID != id || old.Filename != "oldname.txt" || name != "newname.txt" || len(peers) != 1 || peers[0].ID == id {
				t.Fatalf("wrong views: %+v %q %+v", old, name, peers)
			}
			if !failCommit {
				return nil, errors.New("mirror unavailable")
			}
			cancel()
			return func() error { undone = true; return nil }, nil
		})
		cancel()
		if err == nil || ev != nil || item != nil || undone != failCommit {
			t.Fatalf("rename was not rolled back: %v, %v, %v, undo=%t", item, ev, err, undone)
		}
		if got, err := d.GetItem(t.Context(), post.ID); err != nil || got.Seq != post.Seq || got.Attachments[0].Filename != "oldname.txt" {
			t.Fatalf("post changed: %+v %v", got, err)
		}
		if events, err := d.ListEventsSince(t.Context(), post.Seq, post.ChannelID, 10); err != nil || len(events) > 0 {
			t.Fatalf("unexpected update: %+v %v", events, err)
		}
		if hits, err := d.Search(t.Context(), ParseSearchQuery("newname")); err != nil || len(hits) > 0 {
			t.Fatalf("uncommitted name indexed: %+v %v", hits, err)
		}
	}
}

func TestRenameAttachmentKeepsFilenameMetadataCurrent(t *testing.T) {
	d := openTestDB(t)
	ctx := t.Context()
	original := map[string]any{"extension": "txt", "friendly_type": "Plain Text", "other": "kept"}
	post := recallPost(t, d, CreateItemInput{Attachments: []CreateAttachmentInput{
		{Kind: "file", Filename: "notes.txt", MimeType: "text/plain", BlobHash: "sample", Metadata: original},
	}})
	id := post.Attachments[0].ID
	for _, tc := range []struct{ name, ext, label string }{
		{"script.py", "py", "Python Script"}, {"Makefile", "", "Text Document"}, {".env", "", "Text Document"},
	} {
		check := func(meta map[string]any) {
			t.Helper()
			if ext, _ := meta["extension"].(string); ext != tc.ext || meta["friendly_type"] != tc.label || meta["other"] != "kept" {
				t.Fatalf("%s: stale metadata %+v", tc.name, meta)
			}
		}
		renamed, _, err := d.RenameAttachment(ctx, id, tc.name, "me", nil)
		if err != nil {
			t.Fatal(err)
		}
		check(renamed.Attachments[0].Metadata)
		// A background probe may finish after the rename.
		if _, err := d.UpdateAttachmentMediaDetails(ctx, id, MediaMetaUpdate{Metadata: original}); err != nil {
			t.Fatal(err)
		}
		file, err := d.GetAttachment(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		check(file.Metadata)
		if err := d.SaveAttachmentMetadata(ctx, id, MediaMetaUpdate{Metadata: original}); err != nil {
			t.Fatal(err)
		}
		file, err = d.GetAttachment(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		check(file.Metadata)
	}
}
