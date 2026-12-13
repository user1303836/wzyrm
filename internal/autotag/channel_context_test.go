package autotag

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/events"
)

type spyChannelTagger struct {
	gotSlug string
	gotName string
	out     []Suggestion
}

func (s *spyChannelTagger) Name() string  { return "spy" }
func (s *spyChannelTagger) Priority() int { return 100 }
func (s *spyChannelTagger) Suggest(_ context.Context, in Input) ([]Suggestion, error) {
	s.gotSlug = in.ChannelSlug
	s.gotName = in.ChannelName
	return s.out, nil
}

func TestAutoTagChannelContextAndSkipsRedundantChannelSlugTag(t *testing.T) {
	ctx := context.Background()
	database, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer database.Close()

	ch, _, err := database.CreateChannel(ctx, db.CreateChannelInput{
		Name: "Dev Craft",
		Slug: "dev-craft",
	}, "tester")
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}

	item, _, err := database.CreateItem(ctx, db.CreateItemInput{
		ChannelID: ch.ID,
		Body:      "https://github.com/sveltejs/svelte cool dev-craft pattern",
	})
	if err != nil {
		t.Fatalf("create item: %v", err)
	}

	spy := &spyChannelTagger{
		out: []Suggestion{
			{Tag: "dev-craft", Score: 0.99, Reason: "redundant"},
			{Tag: "svelte", Score: 0.85, Reason: "topic"},
		},
	}
	worker := NewWorker(database, events.NewBus(), NewPipeline(spy, NewLocalTagger()))
	worker.ProcessItem(ctx, item.ID)

	if spy.gotSlug != "dev-craft" || spy.gotName != "Dev Craft" {
		t.Fatalf("expected ChannelSlug='dev-craft' and ChannelName='Dev Craft', got slug=%q name=%q", spy.gotSlug, spy.gotName)
	}

	updated, err := database.GetItem(ctx, item.ID)
	if err != nil {
		t.Fatalf("get item: %v", err)
	}
	var gotTags []string
	for _, tg := range updated.Tags {
		gotTags = append(gotTags, tg.Name)
		if tg.Name == "dev-craft" {
			t.Fatalf("must never auto-attach tag identical to item's own ChannelSlug (got %+v)", updated.Tags)
		}
	}
	foundSvelte := false
	for _, name := range gotTags {
		if name == "svelte" {
			foundSvelte = true
		}
	}
	if !foundSvelte {
		t.Fatalf("expected non-redundant tag 'svelte' to attach, got %v", gotTags)
	}

	// Curated github.com -> #dev must also be suppressed when channel slug itself is "dev".
	devCh, _, err := database.CreateChannel(ctx, db.CreateChannelInput{Name: "Dev", Slug: "dev"}, "tester")
	if err != nil {
		t.Fatalf("create dev channel: %v", err)
	}
	devItem, _, err := database.CreateItem(ctx, db.CreateItemInput{
		ChannelID: devCh.ID,
		Body:      "https://github.com/golang/go",
	})
	if err != nil {
		t.Fatalf("create dev item: %v", err)
	}
	localWorker := NewWorker(database, events.NewBus(), NewPipeline(NewLocalTagger()))
	localWorker.ProcessItem(ctx, devItem.ID)
	reloadedDev, _ := database.GetItem(ctx, devItem.ID)
	for _, tg := range reloadedDev.Tags {
		if tg.Name == "dev" {
			t.Fatalf("curated tag #dev must not attach inside #dev channel")
		}
	}
}
