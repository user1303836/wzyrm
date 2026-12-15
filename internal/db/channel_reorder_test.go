package db

import (
	"reflect"
	"testing"
)

func TestReorderChannels(t *testing.T) {
	ctx := t.Context()
	d := openTestDB(t)
	group, err := d.CreateCategory(ctx, "Studio", 0)
	if err != nil {
		t.Fatal(err)
	}
	before, err := d.ListChannels(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ids := make(map[string]string)
	for _, ch := range before {
		ids[ch.Slug] = ch.ID
	}
	move := func(slug string, category *string, before string) {
		t.Helper()
		if _, err := d.ReorderChannels(ctx, ChannelMove{ChannelID: ids[slug], CategoryID: category, BeforeID: ids[before]}, "test"); err != nil {
			t.Fatal(err)
		}
	}
	check := func(top, studio []string) {
		t.Helper()
		channels, err := d.ListChannels(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(channels[0], before[0]) || channels[0].Slug != "_" {
			t.Fatal("Scratchpad moved")
		}
		var gotTop, gotStudio []string
		for i, ch := range channels[1:] {
			if ch.Position <= channels[i].Position {
				t.Fatalf("ambiguous position for %s", ch.Slug)
			}
			if ch.CategoryID == nil {
				gotTop = append(gotTop, ch.Slug)
			} else if *ch.CategoryID == group.ID {
				gotStudio = append(gotStudio, ch.Slug)
			}
		}
		if !reflect.DeepEqual(gotTop, top) || !reflect.DeepEqual(gotStudio, studio) {
			t.Fatalf("top %v, Studio %v, want %v and %v", gotTop, gotStudio, top, studio)
		}
	}
	move("notes", nil, "general")
	check([]string{"notes", "general", "audio", "dev-inspo", "inspo", "misc"}, nil)
	move("notes", &group.ID, "")
	move("audio", &group.ID, "notes")
	check([]string{"general", "dev-inspo", "inspo", "misc"}, []string{"audio", "notes"})
	move("audio", &group.ID, "")
	check([]string{"general", "dev-inspo", "inspo", "misc"}, []string{"notes", "audio"})
	move("audio", nil, "inspo")
	check([]string{"general", "dev-inspo", "audio", "inspo", "misc"}, []string{"notes"})
}

func TestReorderChannelsRollsBackWithEvent(t *testing.T) {
	ctx := t.Context()
	d := openTestDB(t)
	group, err := d.CreateCategory(ctx, "Studio", 0)
	if err != nil {
		t.Fatal(err)
	}
	before, err := d.ListChannels(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.sql.ExecContext(ctx, `CREATE TRIGGER fail_event BEFORE INSERT ON events
		BEGIN SELECT RAISE(ABORT, 'disk write failed'); END`); err != nil {
		t.Fatal(err)
	}
	if ev, err := d.ReorderChannels(ctx, ChannelMove{ChannelID: before[1].ID, CategoryID: &group.ID}, "test"); err == nil || ev != nil {
		t.Fatalf("expected failed transaction, got %v, %v", ev, err)
	}
	after, err := d.ListChannels(ctx)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("partial channel update: %+v, %v", after, err)
	}
	if seq, err := d.LatestSeq(ctx); err != nil || seq != 0 {
		t.Fatalf("event sequence advanced: %d, %v", seq, err)
	}
}

func TestConcurrentChannelMovesPreserveBothEdits(t *testing.T) {
	ctx := t.Context()
	d := openTestDB(t)
	before, err := d.ListChannels(ctx)
	if err != nil {
		t.Fatal(err)
	}
	group, err := d.CreateCategory(ctx, "Studio", 0)
	if err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	results := make(chan error, 2)
	for _, ch := range before[1:3] {
		go func() {
			<-start
			_, err := d.ReorderChannels(ctx, ChannelMove{ChannelID: ch.ID, CategoryID: &group.ID}, "test")
			results <- err
		}()
	}
	close(start)
	for range 2 {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
	after, err := d.ListChannels(ctx)
	if err != nil {
		t.Fatal(err)
	}
	events, err := d.ListEventsSince(ctx, 0, "", 10)
	if err != nil || len(events) != 2 || len(after) != len(before) {
		t.Fatalf("expected two committed edits, got %v, %v, %v", after, events, err)
	}
	for i, ch := range after[len(after)-2:] {
		if ch.CategoryID == nil || *ch.CategoryID != group.ID || ch.ID != events[i].ChannelID || ch.Position != len(after)-2+i {
			t.Errorf("channel %v disagrees with committed event %v", ch, events[i])
		}
	}
}
