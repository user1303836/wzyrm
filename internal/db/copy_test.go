package db

import (
	"errors"
	"fmt"
	"path/filepath"
	"testing"
)

func TestCopyEntriesToThread(t *testing.T) {
	d, ctx := openTestDB(t), t.Context()
	width, height := 4500, 3000
	post := recallPost(t, d, CreateItemInput{Body: "Moodboard https://studio.example/test", Pinned: true, Tags: []string{"layout"},
		Metadata: map[string]any{"notes": "original"},
		Attachments: []CreateAttachmentInput{
			{Kind: "image", MimeType: "image/jpeg", Filename: "hero.jpg", BlobHash: "abc", Width: &width, Height: &height, SizeBytes: 25 << 20, ExtractedText: "summer"},
			{Kind: "audio", Filename: "live.wav", StorageMode: "linked", LinkedPath: "/external/live.wav", Waveform: []float32{0.5, 1}},
		}})
	file := post.Attachments[0]
	if _, _, err := d.ModifyAttachmentTags(ctx, file.ID, []string{"cover"}, nil, "manual", "me"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.UpdateAttachmentMediaDetails(ctx, file.ID, MediaMetaUpdate{Metadata: map[string]any{"camera": "Studio"}}); err != nil {
		t.Fatal(err)
	}
	regions := map[string]any{post.Attachments[1].ID: map[string]any{"intro": map[string]any{"name": "Start"}}}
	if _, _, err := d.UpdateItem(ctx, post.ID, UpdateItemInput{MetadataPatch: map[string]any{"audio_regions": regions}}, "me"); err != nil {
		t.Fatal(err)
	}
	th, _, err := d.CreateThread(ctx, post.ChannelID, nil, "Website-redesign", "", "me")
	if err != nil {
		t.Fatal(err)
	}
	in := CopyItemsInput{ChannelID: post.ChannelID, ThreadID: &th.ID, ActorID: "me", Entries: []CopyEntry{
		{post.ID, file.ID}, {post.ID, post.Attachments[1].ID}, {ItemID: post.ID},
	}}
	items, events, err := d.CopyItems(ctx, in)
	if err != nil || len(items) != 3 || len(events) != 3 {
		t.Fatal(err, items, events)
	}
	for i, item := range items {
		if item.ID == post.ID || item.ThreadID == nil || *item.ThreadID != th.ID || item.Pinned || item.ExpiresAt != nil ||
			item.Body != post.Body || item.Metadata["notes"] != "original" || len(item.Tags) != 1 || item.Tags[0].Name != "layout" ||
			len(item.Links) != 1 || item.Links[0].ID == post.Links[0].ID || item.Links[0].URL != post.Links[0].URL ||
			len(item.Refs) != 1 || item.Refs[0].TargetItemID != post.ID || item.Refs[0].Relation != "copy" || item.Refs[0].Target != nil {
			t.Fatalf("lost post content or duplicated siblings: %+v", item)
		}
		if events[i].Seq != item.Seq || events[i].ItemID != item.ID || events[i].Type != "item.created" ||
			events[i].Seq != events[0].Seq+int64(i) || *events[i].ThreadID != th.ID {
			t.Fatal(events)
		}
	}
	if len(items[0].Attachments) != 1 || len(items[1].Attachments) != 1 || len(items[2].Attachments) != 2 {
		t.Fatal(items)
	}
	a, b := items[0].Attachments[0], items[1].Attachments[0]
	if a.ID == file.ID || a.ContentURL == file.ContentURL || a.BlobHash != "abc" || a.SizeBytes != 25<<20 || a.Filename != "hero.jpg" ||
		a.MimeType != "image/jpeg" || *a.Width != width || *a.Height != height || a.PreviewURL == "" || a.ExtractedText != "summer" ||
		len(a.Tags) != 1 || a.Tags[0].Name != "cover" || a.Metadata["camera"] != "Studio" || b.StorageMode != "linked" ||
		b.LinkedPath != "/external/live.wav" || len(b.Waveform) != 2 || len(b.Tags) != 0 {
		t.Fatal(a, b)
	}
	if items[1].Metadata["audio_regions"].(map[string]any)[b.ID] == nil || len(items[0].Metadata["audio_regions"].(map[string]any)) != 0 {
		t.Fatal("audio region was lost or leaked to another file")
	}
	var indexed int
	err = d.sql.QueryRowContext(ctx, `SELECT count(*) FROM file_index f JOIN items i ON i.id=f.item_id
		WHERE i.thread_id=? AND f.channel_id=? AND f.filename IN ('hero.jpg', 'live.wav')`, th.ID, post.ChannelID).Scan(&indexed)
	if err != nil || indexed != 4 {
		t.Fatalf("file index contains %d of 4 copied files: %v", indexed, err)
	}
	hits, err := d.Search(ctx, ParseSearchQuery("summer tag:cover"))
	if err != nil || len(hits) != 3 {
		t.Fatal("search", hits, err)
	}
	for _, item := range items {
		if _, err := d.SoftDeleteItem(ctx, item.ID, "me"); err != nil {
			t.Fatal(err)
		}
	}
	original, err := d.GetItem(ctx, post.ID)
	if err != nil || !original.Pinned || original.ThreadID != nil || len(original.Attachments) != 2 {
		t.Fatal(original, err)
	}
	if th, err := d.GetThread(ctx, th.ID); err != nil || th.ItemCount != 0 {
		t.Fatal(th, err)
	}
}

func TestCopyValidationAndRollback(t *testing.T) {
	d, ctx := openTestDB(t), t.Context()
	first := recallPost(t, d, CreateItemInput{Body: "alpha"})
	second := recallPost(t, d, CreateItemInput{Body: "beta", Attachments: []CreateAttachmentInput{{Kind: "file", Filename: "beta.bin"}}})
	deleted := recallPost(t, d, CreateItemInput{Body: "deleted"})
	if _, err := d.SoftDeleteItem(ctx, deleted.ID, "me"); err != nil {
		t.Fatal(err)
	}
	scratch, err := d.GetChannel(ctx, "_")
	if err != nil {
		t.Fatal(err)
	}
	thread, _, err := d.CreateThread(ctx, scratch.ID, nil, "Scratch", "", "me")
	if err != nil {
		t.Fatal(err)
	}
	a := CopyEntry{ItemID: first.ID}
	before, _ := d.LatestSeq(ctx)
	for _, tc := range []struct {
		in   CopyItemsInput
		want error
	}{
		{CopyItemsInput{}, ErrInvalidInput},
		{CopyItemsInput{Entries: make([]CopyEntry, 501)}, ErrInvalidInput},
		{CopyItemsInput{ChannelID: first.ChannelID, Entries: []CopyEntry{a, a}}, ErrInvalidInput},
		{CopyItemsInput{ChannelID: first.ChannelID, Entries: []CopyEntry{a}, ThreadID: &thread.ID}, ErrInvalidInput},
		{CopyItemsInput{ChannelID: first.ChannelID, Entries: []CopyEntry{a}, Scopes: []string{"items:write:audio"}}, ErrForbidden},
		{CopyItemsInput{ChannelID: first.ChannelID, Entries: []CopyEntry{a, {ItemID: deleted.ID}}}, ErrNotFound},
		{CopyItemsInput{ChannelID: first.ChannelID, Entries: []CopyEntry{a, {first.ID, second.Attachments[0].ID}}}, ErrInvalidInput},
	} {
		if _, _, err := d.CopyItems(ctx, tc.in); !errors.Is(err, tc.want) {
			t.Errorf("got %v want %v", err, tc.want)
		}
	}
	if after, _ := d.LatestSeq(ctx); after != before {
		t.Error("failed copy committed events", after, before)
	}
	items, err := d.ListItems(ctx, ListItemsFilter{ChannelID: first.ChannelID})
	if err != nil || len(items) != 2 {
		t.Fatal(items, err)
	}
	copies, _, err := d.CopyItems(ctx, CopyItemsInput{ChannelID: scratch.ID, Entries: []CopyEntry{a}})
	if err != nil || copies[0].ExpiresAt == nil || copies[0].ThreadID != nil {
		t.Fatal(copies, err)
	}
}

func BenchmarkCopyThread18(b *testing.B) {
	ctx := b.Context()
	d, err := Open(filepath.Join(b.TempDir(), "references.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer d.Close()
	ch, err := d.GetChannel(ctx, "general")
	if err != nil {
		b.Fatal(err)
	}
	thread, _, err := d.CreateThread(ctx, ch.ID, nil, "Website-redesign", "", "me")
	if err != nil {
		b.Fatal(err)
	}
	in := CopyItemsInput{ChannelID: ch.ID, ThreadID: &thread.ID, ActorID: "me"}
	for i := 0; i < 18; i++ {
		item, _, err := d.CreateItem(ctx, CreateItemInput{ChannelID: ch.ID, Attachments: []CreateAttachmentInput{{
			Kind: "image", Filename: fmt.Sprintf("frame-%d.jpg", i), MimeType: "image/jpeg", BlobHash: fmt.Sprintf("%064x", i), SizeBytes: 25 << 20,
		}}})
		if err != nil {
			b.Fatal(err)
		}
		in.Entries = append(in.Entries, CopyEntry{item.ID, item.Attachments[0].ID})
	}
	for b.Loop() {
		if _, _, err := d.CopyItems(ctx, in); err != nil {
			b.Fatal(err)
		}
	}
}

func TestCopyKeepsOrderAndEmbeddedReferences(t *testing.T) {
	d, ctx := openTestDB(t), t.Context()
	quoted := recallPost(t, d, CreateItemInput{Body: "Old brief"})
	in := CreateItemInput{Body: "Iteration", RefItemIDs: []string{quoted.ID}}
	for i := 0; i < 36; i++ {
		in.Attachments = append(in.Attachments, CreateAttachmentInput{
			Kind: "image", Filename: fmt.Sprintf("frame-%02d.jpg", i), BlobHash: fmt.Sprintf("%064x", i),
		})
	}
	source := recallPost(t, d, in)
	batch := CopyItemsInput{ChannelID: source.ChannelID, ActorID: "me"}
	for i := len(source.Attachments) - 1; i >= 0; i-- {
		batch.Entries = append(batch.Entries, CopyEntry{ItemID: source.ID, AttachmentID: source.Attachments[i].ID})
	}
	items, events, err := d.CopyItems(ctx, batch)
	if err != nil || len(items) != len(in.Attachments) || len(events) != len(items) {
		t.Fatal(err, len(items), len(events))
	}
	for i, item := range items {
		original := source.Attachments[len(items)-1-i]
		if len(item.Attachments) != 1 || item.Attachments[0].Filename != original.Filename || item.Attachments[0].BlobHash != original.BlobHash {
			t.Fatalf("wrong file at %d: %+v", i, item.Attachments)
		}
		if len(item.Refs) != 2 || item.Refs[0].Relation != "copy" || item.Refs[0].TargetItemID != source.ID ||
			item.Refs[1].Relation != "embed" || item.Refs[1].Target == nil || item.Refs[1].Target.Body != quoted.Body {
			t.Fatalf("lost context: %+v", item.Refs)
		}
		if events[i].Seq != events[0].Seq+int64(i) || events[i].ItemID != item.ID {
			t.Fatal("wrong event order", i)
		}
	}
}
