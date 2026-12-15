package db

import (
	"fmt"
	"testing"
)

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
