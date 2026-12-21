package db

import (
	"fmt"
	"testing"
)

func TestAttachmentForServing(t *testing.T) {
	ctx := t.Context()
	d := openTestDB(t)
	duration, frames := int64(1234), 10
	item := recallPost(t, d, CreateItemInput{Attachments: []CreateAttachmentInput{
		{Kind: "video", Filename: "take.mp4", MimeType: "video/mp4", BlobHash: "clip", ThumbPath: "cover.jpg",
			SpritePath: "sprite.jpg", DurationMs: &duration, SpriteFrames: &frames, ExtractedText: "captions"},
		{Kind: "image", StorageMode: "linked", LinkedPath: "/external/image.jpg", Filename: "image.jpg"},
	}})
	first, second := item.Attachments[0], item.Attachments[1]
	video, err := d.AttachmentForServing(ctx, first.ID)
	if err != nil || video.ContentURL != first.ContentURL || video.Filename != first.Filename ||
		video.MimeType != first.MimeType || video.BlobHash != first.BlobHash || video.ThumbPath != first.ThumbPath ||
		video.SpritePath != first.SpritePath || video.DurationMs == nil || *video.DurationMs != duration ||
		video.SpriteFrames == nil || *video.SpriteFrames != frames || !video.CreatedAt.Equal(first.CreatedAt) {
		t.Fatalf("video serving fields: %+v, %v", video, err)
	}
	linked, err := d.AttachmentForServing(ctx, second.ID)
	if err != nil || linked.StorageMode != "linked" || linked.LinkedPath != second.LinkedPath || linked.DurationMs != nil {
		t.Fatalf("linked image: %+v, %v", linked, err)
	}
	if _, _, err := d.DeleteAttachment(ctx, first.ID, "test"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.DeleteAttachmentAt(ctx, second.ID, "test", item.Seq); err != ErrConflict {
		t.Fatalf("stale file removal must not delete the last attachment: %v", err)
	}
	if _, err := d.AttachmentForServing(ctx, second.ID); err != nil {
		t.Fatalf("remaining file: %v", err)
	}
	if _, err := d.AttachmentForServing(ctx, first.ID); err != ErrNotFound {
		t.Fatalf("deleted file: %v", err)
	}
	if _, err := d.SoftDeleteItem(ctx, item.ID, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.AttachmentForServing(ctx, second.ID); err != ErrNotFound {
		t.Fatalf("deleted parent: %v", err)
	}
}

func TestMediaPreviewBatchSkipsTrashAndPagesPastInvalidMetadata(t *testing.T) {
	ctx := t.Context()
	d := openTestDB(t)
	files := make([]CreateAttachmentInput, 67)
	for i := range files {
		files[i] = CreateAttachmentInput{Kind: "audio", Filename: fmt.Sprintf("%d.wav", i), BlobHash: "sample"}
	}
	files[0].Kind = "image"
	files[1].Kind = "video"
	post := recallPost(t, d, CreateItemInput{Attachments: files})
	trash := recallPost(t, d, CreateItemInput{Attachments: files[1:3]})
	if _, err := d.SoftDeleteItem(ctx, trash.ID, "test"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.DeleteAttachment(ctx, post.Attachments[2].ID, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.sql.ExecContext(ctx, "UPDATE attachments SET metadata_json = '{', waveform_json = 'bad' WHERE id = ?", post.Attachments[4].ID); err != nil {
		t.Fatal(err)
	}
	before := ""
	seen := make(map[string]bool)
	for _, want := range []int{64, 1, 0} {
		batch, err := d.MediaPreviewBatch(ctx, before)
		if err != nil || len(batch) != want {
			t.Fatalf("got %d rows, want %d: %v", len(batch), want, err)
		}
		for _, a := range batch {
			if seen[a.ID] || (before != "" && a.ID >= before) {
				t.Fatalf("invalid preview cursor %s after %s", a.ID, before)
			}
			seen[a.ID] = true
			before = a.ID
		}
	}
	for i, a := range post.Attachments {
		if seen[a.ID] != (i != 0 && i != 2) {
			t.Fatalf("unexpected membership for attachment %d", i)
		}
	}
}
