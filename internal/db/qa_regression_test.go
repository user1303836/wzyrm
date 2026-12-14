package db

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func openTestDB(t *testing.T) *DB {
	t.Helper()
	d, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return d
}

func TestSearchPunctuationAndNulBytesDoNotError(t *testing.T) {
	ctx := context.Background()
	d := openTestDB(t)

	ch, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatalf("get general: %v", err)
	}
	if _, _, err := d.CreateItem(ctx, CreateItemInput{
		ChannelID: ch.ID,
		Body:      "alpha beta gamma",
	}); err != nil {
		t.Fatalf("create item: %v", err)
	}

	queries := []string{
		`***`,
		`""`,
		`"""`,
		`---`,
		`+++`,
		`()`,
		`^^^`,
		`*** type:note`,
		`"" in:#general`,
		"\x00",
		"a\x00b",
		`"foo` + "\x00" + `bar"`,
	}
	for _, raw := range queries {
		q := ParseSearchQuery(raw)
		if _, err := d.Search(ctx, q); err != nil {
			t.Errorf("Search(%q) returned unexpected error: %v", raw, err)
		}
	}
}

func TestChannelSlugValidation(t *testing.T) {
	ctx := context.Background()
	d := openTestDB(t)

	badSlugs := []string{"../bad/slug", "..", "foo/bar", "a\\b", "-leading", "bad slug!", "a..b"}
	for _, slug := range badSlugs {
		_, _, err := d.CreateChannel(ctx, CreateChannelInput{Name: "Bad", Slug: slug}, "tester")
		if !errors.Is(err, ErrInvalidInput) {
			t.Errorf("CreateChannel(slug=%q) err = %v, want ErrInvalidInput", slug, err)
		}
	}

	ch, _, err := d.CreateChannel(ctx, CreateChannelInput{Name: "Good", Slug: "good_slug-2"}, "tester")
	if err != nil {
		t.Fatalf("CreateChannel valid slug: %v", err)
	}
	if ch.Slug != "good_slug-2" {
		t.Fatalf("unexpected slug %q", ch.Slug)
	}
}

func TestGetAttachmentExcludesSoftDeletedItem(t *testing.T) {
	ctx := context.Background()
	d := openTestDB(t)

	ch, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatalf("get general: %v", err)
	}
	item, _, err := d.CreateItem(ctx, CreateItemInput{
		ChannelID: ch.ID,
		Body:      "with file",
		Attachments: []CreateAttachmentInput{
			{Kind: "file", Filename: "doc.txt", MimeType: "text/plain", SizeBytes: 4},
		},
	})
	if err != nil {
		t.Fatalf("create item: %v", err)
	}
	attID := item.Attachments[0].ID

	if _, err := d.GetAttachment(ctx, attID); err != nil {
		t.Fatalf("expected active attachment, got %v", err)
	}
	if _, err := d.SoftDeleteItem(ctx, item.ID, "tester"); err != nil {
		t.Fatalf("soft delete: %v", err)
	}
	if _, err := d.GetAttachment(ctx, attID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound after parent soft-delete, got %v", err)
	}
}

func TestEventLogReplayPopulatesPayloads(t *testing.T) {
	ctx := context.Background()
	d := openTestDB(t)

	ch, _, err := d.CreateChannel(ctx, CreateChannelInput{Name: "Replay", Slug: "replay"}, "tester")
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}
	newName := "Replay Renamed"
	if _, _, err := d.UpdateChannel(ctx, ch.ID, UpdateChannelInput{Name: &newName}, "tester"); err != nil {
		t.Fatalf("update channel: %v", err)
	}

	item, _, err := d.CreateItem(ctx, CreateItemInput{
		ChannelID: ch.ID,
		Body:      "initial body",
		ActorID:   "tester",
	})
	if err != nil {
		t.Fatalf("create item: %v", err)
	}

	newBody := "updated body"
	if _, _, err := d.UpdateItem(ctx, item.ID, UpdateItemInput{Body: &newBody}, "tester"); err != nil {
		t.Fatalf("update item: %v", err)
	}
	if _, _, err := d.ModifyItemTags(ctx, item.ID, []string{"synth"}, nil, "manual", "tester"); err != nil {
		t.Fatalf("tag item: %v", err)
	}

	evs, err := d.ListEventsSince(ctx, 0, "", 100)
	if err != nil {
		t.Fatalf("list events: %v", err)
	}
	seen := map[string]bool{}
	for _, ev := range evs {
		switch ev.Type {
		case "channel.updated", "item.created", "item.updated", "item.tagged":
			seen[ev.Type] = true
			if ev.Payload == nil {
				t.Errorf("event %s (seq=%d) had nil payload in event log", ev.Type, ev.Seq)
			}
		}
	}
	for _, typ := range []string{"channel.updated", "item.created", "item.updated", "item.tagged"} {
		if !seen[typ] {
			t.Errorf("expected event %s in replay log", typ)
		}
	}
}

func TestMoveFromScratchpadToPermanentChannelSurvivesSweep(t *testing.T) {
	ctx := t.Context()
	d := openTestDB(t)
	scratch, err := d.GetChannel(ctx, "_")
	if err != nil {
		t.Fatal(err)
	}
	general, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}
	item, _, err := d.CreateItem(ctx, CreateItemInput{ChannelID: scratch.ID, Body: "keep this"})
	if err != nil || item.ExpiresAt == nil {
		t.Fatal(item, err)
	}
	same, _, err := d.UpdateItem(ctx, item.ID, UpdateItemInput{ChannelID: &scratch.ID}, "me")
	if err != nil || same.ExpiresAt == nil || !same.ExpiresAt.Equal(*item.ExpiresAt) {
		t.Fatal("editing in place changed expiry", same, err)
	}
	moved, _, err := d.UpdateItem(ctx, item.ID, UpdateItemInput{ChannelID: &general.ID}, "me")
	if err != nil || moved.ExpiresAt != nil {
		t.Fatal("permanent save still expires", moved, err)
	}
	past := time.Now().Add(-time.Hour)
	due, _, err := d.CreateItem(ctx, CreateItemInput{ChannelID: scratch.ID, Body: "last minute move", ExpiresAt: &past})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.UpdateItem(ctx, due.ID, UpdateItemInput{ChannelID: &general.ID}, "me"); err != nil {
		t.Fatal(err)
	}
	if events, err := d.SweepExpired(ctx); err != nil || len(events) != 0 {
		t.Fatal("swept a permanent save", events, err)
	}
	if got, err := d.GetItem(ctx, due.ID); err != nil || got.ChannelID != general.ID {
		t.Fatal(got, err)
	}
}

func TestDeletionRemovesOnlyAffectedOfflinePins(t *testing.T) {
	ctx := t.Context()
	d := openTestDB(t)
	ch, _, err := d.CreateChannel(ctx, CreateChannelInput{Name: "Drops", Slug: "drops"}, "me")
	if err != nil {
		t.Fatal(err)
	}
	thread, _, err := d.CreateThread(ctx, ch.ID, nil, "Mix", "", "me")
	if err != nil {
		t.Fatal(err)
	}
	pin := func(kind, id string) {
		t.Helper()
		if _, err := d.AddOfflinePin(ctx, kind, id); err != nil {
			t.Fatal(err)
		}
	}
	save := func(channel string, threadID *string) string {
		t.Helper()
		item, _, err := d.CreateItem(ctx, CreateItemInput{ChannelID: channel, ThreadID: threadID,
			Attachments: []CreateAttachmentInput{{Kind: "file", Filename: "take.txt"}}})
		if err != nil {
			t.Fatal(err)
		}
		pin("item", item.ID)
		pin("attachment", item.Attachments[0].ID)
		return item.ID
	}
	general, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}
	keep := save(general.ID, nil)
	pin("channel", ch.ID)
	single := save(ch.ID, nil)
	save(ch.ID, nil)
	save(ch.ID, &thread.ID)
	check := func(want int) {
		t.Helper()
		pins, err := d.ListOfflinePins(ctx)
		if err != nil || len(pins) != want {
			t.Fatalf("got %d pins, want %d: %v", len(pins), want, err)
		}
		for _, pin := range pins {
			switch pin.TargetKind {
			case "item":
				_, err = d.GetItem(ctx, pin.TargetID)
			case "attachment":
				_, err = d.GetAttachment(ctx, pin.TargetID)
			case "channel":
				_, err = d.GetChannel(ctx, pin.TargetID)
			}
			if err != nil {
				t.Fatalf("orphaned pin %+v: %v", pin, err)
			}
		}
	}
	check(9)
	if _, err := d.SoftDeleteItem(ctx, single, "me"); err != nil {
		t.Fatal(err)
	}
	check(7)
	if _, err := d.DeleteThread(ctx, thread.ID, "me"); err != nil {
		t.Fatal(err)
	}
	check(5)
	if _, err := d.DeleteChannel(ctx, ch.ID, "me"); err != nil {
		t.Fatal(err)
	}
	check(2)
	if _, err := d.SoftDeleteItem(ctx, keep, "me"); err != nil {
		t.Fatal(err)
	}
	check(0)
}
