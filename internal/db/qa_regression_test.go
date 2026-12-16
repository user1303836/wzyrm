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

func TestSyncCursorCoversOnlyReturnedChanges(t *testing.T) {
	d := openTestDB(t)
	ctx := t.Context()
	ch, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}
	create := func(body string) string {
		t.Helper()
		it, _, err := d.CreateItem(ctx, CreateItemInput{ChannelID: ch.ID, Body: body})
		if err != nil {
			t.Fatal(err)
		}
		return it.ID
	}
	a, b, c := create("a"), create("b"), create("c")
	for _, id := range []string{a, c} {
		if _, err := d.SoftDeleteItem(ctx, id, "test"); err != nil {
			t.Fatal(err)
		}
	}
	last := create("last")
	end, err := d.AppendEvent(ctx, "prefs.updated", "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	var cursor int64
	for _, id := range []string{b, a, c, last} {
		items, deleted, next, err := d.ListItemsSince(ctx, cursor, 1)
		if err != nil || next <= cursor || len(items)+len(deleted) != 1 {
			t.Fatalf("page after %d returned %d items, %v deletions and cursor %d: %v", cursor, len(items), deleted, next, err)
		}
		if id == a || id == c {
			if len(deleted) != 1 || deleted[0] != id {
				t.Fatalf("missing deletion %s at %d", id, next)
			}
		} else if len(items) != 1 || items[0].ID != id {
			t.Fatalf("missing item %s at %d", id, next)
		}
		cursor = next
	}
	if cursor != end.Seq {
		t.Fatalf("final cursor %d, want %d", cursor, end.Seq)
	}
}

func TestSyncRetainsPurgedDeletionsWithoutHidingRestores(t *testing.T) {
	d := openTestDB(t)
	ctx := t.Context()
	ch, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}
	item, _, err := d.CreateItem(ctx, CreateItemInput{ChannelID: ch.ID, Body: "discarded"})
	if err != nil {
		t.Fatal(err)
	}
	first, err := d.SoftDeleteItem(ctx, item.ID, "test")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.Restore(ctx, "item", item.ID, "test"); err != nil {
		t.Fatal(err)
	}
	live, deleted, _, err := d.ListItemsSince(ctx, item.Seq, 1)
	if err != nil || len(deleted) != 0 || len(live) != 1 || live[0].ID != item.ID {
		t.Fatal("restored post was removed by an earlier deletion", live, deleted, err)
	}
	last, err := d.SoftDeleteItem(ctx, item.ID, "test")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.PurgeTrash(ctx, "item", item.ID); err != nil {
		t.Fatal(err)
	}
	for _, after := range []int64{item.Seq, first.Seq} {
		live, deleted, cursor, err := d.ListItemsSince(ctx, after, 1)
		if err != nil || len(live) != 0 || len(deleted) != 1 || deleted[0] != item.ID || cursor != last.Seq {
			t.Fatalf("purge missed or repeated the deletion after %d: %v %d %v", after, deleted, cursor, err)
		}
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

func TestMovingConversationKeepsRepliesReachable(t *testing.T) {
	ctx := t.Context()
	d := openTestDB(t)
	from, err := d.GetChannel(ctx, "_")
	if err != nil {
		t.Fatal(err)
	}
	to, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}
	root, _, err := d.CreateItem(ctx, CreateItemInput{ChannelID: from.ID, Body: "keep this discussion"})
	if err != nil {
		t.Fatal(err)
	}
	parent := root
	var replies, threads []string
	for _, body := range []string{"child", "grandchild"} {
		th, _, err := d.CreateThread(ctx, from.ID, &parent.ID, body, "", "me")
		if err != nil {
			t.Fatal(err)
		}
		parent, _, err = d.CreateItem(ctx, CreateItemInput{ChannelID: from.ID, ThreadID: &th.ID, Body: body})
		if err != nil || parent.ExpiresAt == nil {
			t.Fatal(parent, err)
		}
		threads = append(threads, th.ID)
		replies = append(replies, parent.ID)
	}
	if _, _, err := d.UpdateItem(ctx, root.ID, UpdateItemInput{ThreadID: &threads[1]}, "me"); !errors.Is(err, ErrInvalidInput) {
		t.Fatal("moved a parent inside its own discussion", err)
	}
	_, events, err := d.UpdateItem(ctx, root.ID, UpdateItemInput{ChannelID: &to.ID, ClearThread: true}, "me")
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 3 || events[0].ItemID != root.ID || events[1].ItemID != replies[0] || events[2].ItemID != replies[1] {
		t.Fatal("missing move events", events)
	}
	for i, id := range replies {
		th, err := d.GetThread(ctx, threads[i])
		if err != nil || th.ChannelID != to.ID {
			t.Fatalf("thread left behind: %+v %v", th, err)
		}
		rows, err := d.ListItems(ctx, ListItemsFilter{ChannelID: to.ID, ThreadID: &th.ID})
		if err != nil || len(rows) != 1 || rows[0].ID != id || rows[0].ExpiresAt != nil {
			t.Fatalf("reply missing or still expiring: %+v %v", rows, err)
		}
	}
	if _, err := d.DeleteChannel(ctx, from.ID, "me"); err != nil {
		t.Fatal(err)
	}
	for _, id := range replies {
		if _, err := d.GetItem(ctx, id); err != nil {
			t.Fatal("old channel deletion lost a reply", err)
		}
	}
}

func TestThreadMembershipFollowsChannel(t *testing.T) {
	ctx := t.Context()
	d := openTestDB(t)
	from, err := d.GetChannel(ctx, "notes")
	if err != nil {
		t.Fatal(err)
	}
	to, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}
	th, _, err := d.CreateThread(ctx, from.ID, nil, "Inbox", "", "me")
	if err != nil {
		t.Fatal(err)
	}
	item, _, err := d.CreateItem(ctx, CreateItemInput{ChannelID: from.ID, ThreadID: &th.ID, Body: "single move"})
	if err != nil {
		t.Fatal(err)
	}
	moved, _, err := d.UpdateItem(ctx, item.ID, UpdateItemInput{ChannelID: &to.ID}, "me")
	if err != nil || moved.ThreadID != nil {
		t.Fatalf("invisible cross-channel post: %+v %v", moved, err)
	}
	if _, _, err := d.CreateItem(ctx, CreateItemInput{ChannelID: to.ID, ThreadID: &th.ID, Body: "wrong channel"}); err == nil {
		t.Error("created a post in another channel's thread")
	}
	if _, _, err := d.UpdateItem(ctx, item.ID, UpdateItemInput{ThreadID: &th.ID}, "me"); err == nil {
		t.Error("moved a post into another channel's thread")
	}
	if _, _, err := d.CreateThread(ctx, from.ID, &item.ID, "Reply", "", "me"); err == nil {
		t.Error("created a thread on a parent in another channel")
	}
}

func TestBodyEditRefreshesInlineTagsAndLinks(t *testing.T) {
	ctx := t.Context()
	d := openTestDB(t)
	ch, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}
	item, _, err := d.CreateItem(ctx, CreateItemInput{ChannelID: ch.ID, Body: "Before #past #manual #dismissed https://gone.invalid/story https://stay.invalid/reading", Tags: []string{"manual"}})
	if err != nil || len(item.Links) != 2 {
		t.Fatal(item, err)
	}
	if _, _, err := d.ModifyItemTags(ctx, item.ID, nil, []string{"dismissed"}, "manual", "me"); err != nil {
		t.Fatal(err)
	}
	var retained string
	for _, link := range item.Links {
		word := "removedarticle"
		if link.Domain == "stay.invalid" {
			retained = link.ID
			word = "retainedarticle"
		}
		if _, err := d.UpdateLinkEmbedWithArticle(ctx, link.ID, "", "", "Title", "", "", "", word, word, "ready"); err != nil {
			t.Fatal(err)
		}
	}
	body := "After #future #dismissed https://stay.invalid/reading https://new.invalid/story"
	updated, _, err := d.UpdateItem(ctx, item.ID, UpdateItemInput{Body: &body}, "me")
	if err != nil {
		t.Fatal(err)
	}
	if len(updated.Links) != 2 {
		t.Fatalf("wrong links: %+v", updated.Links)
	}
	for _, link := range updated.Links {
		switch link.Domain {
		case "stay.invalid":
			if link.ID != retained || link.ArticleMarkdown != "retainedarticle" {
				t.Error("lost Reader content", link)
			}
		case "new.invalid":
			if link.Status != "pending" {
				t.Error("new URL not scheduled", link)
			}
		default:
			t.Error("stale link", link)
		}
	}
	for query, want := range map[string]int{"tag:past": 0, "tag:future": 1, "tag:manual": 1, "tag:dismissed": 0, "domain:gone.invalid": 0, "domain:new.invalid": 1, "removedarticle": 0, "retainedarticle": 1} {
		if hits, err := d.Search(ctx, ParseSearchQuery(query)); err != nil || len(hits) != want {
			t.Errorf("%s: got %d, want %d, %v", query, len(hits), want, err)
		}
	}
	quote, _, err := d.CreateItem(ctx, CreateItemInput{ChannelID: ch.ID, Body: "A quote", RefRelation: "derived", Metadata: map[string]any{"derived_kind": "article_quote"}})
	if err != nil {
		t.Fatal(err)
	}
	updated, _, err = d.UpdateItem(ctx, quote.ID, UpdateItemInput{Body: &body}, "me")
	if err != nil || len(updated.Links) != 0 {
		t.Fatal("editing a quote created a URL preview", updated, err)
	}
}
