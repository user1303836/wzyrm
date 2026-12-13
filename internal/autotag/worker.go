package autotag

import (
	"context"
	"strings"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/events"
	"github.com/user1303836/wzyrm/internal/model"
)

const (
	PrefKeyEnabled        = "auto_tag_enabled"
	PrefKeyMax            = "auto_tag_max"
	PrefKeyVocabularyOnly = "auto_tag_vocabulary_only"
)

type Settings struct {
	Enabled        bool
	MaxTags        int
	VocabularyOnly bool
	Provider       string
}

func EffectiveSettings(ctx context.Context, database *db.DB, pipeline *Pipeline) Settings {
	st := Settings{
		Enabled:        true,
		MaxTags:        2,
		VocabularyOnly: false,
		Provider:       pipeline.ActiveProvider(),
	}
	if database == nil {
		return st
	}
	prefs, err := database.GetUserPrefs(ctx)
	if err != nil {
		return st
	}
	if v, ok := prefs[PrefKeyEnabled].(bool); ok {
		st.Enabled = v
	}
	if v, ok := prefs[PrefKeyVocabularyOnly].(bool); ok {
		st.VocabularyOnly = v
	}
	switch v := prefs[PrefKeyMax].(type) {
	case float64:
		st.MaxTags = clampMaxTags(int(v))
	case int:
		st.MaxTags = clampMaxTags(v)
	}
	return st
}

type Worker struct {
	db       *db.DB
	bus      *events.Bus
	pipeline *Pipeline
	queue    chan string
}

func NewWorker(database *db.DB, bus *events.Bus, pipeline *Pipeline) *Worker {
	if pipeline == nil {
		pipeline = NewPipeline(NewLocalTagger())
	}
	return &Worker{
		db:       database,
		bus:      bus,
		pipeline: pipeline,
		queue:    make(chan string, 512),
	}
}

func (w *Worker) Pipeline() *Pipeline {
	if w == nil {
		return nil
	}
	return w.pipeline
}

func (w *Worker) Settings(ctx context.Context) Settings {
	if w == nil {
		return EffectiveSettings(ctx, nil, nil)
	}
	return EffectiveSettings(ctx, w.db, w.pipeline)
}

func (w *Worker) Enqueue(itemID string) {
	if w == nil || itemID == "" {
		return
	}
	select {
	case w.queue <- itemID:
	default:
	}
}

func (w *Worker) Start(ctx context.Context) {
	if w == nil {
		return
	}
	if w.bus != nil {
		sub := w.bus.Subscribe(nil, 256)
		go func() {
			defer w.bus.Unsubscribe(sub)
			for {
				select {
				case <-ctx.Done():
					return
				case ev, open := <-sub.C:
					if !open {
						return
					}
					switch ev.Type {
					case "item.created", "link.ready", "attachment.indexed", "attachment.ready":
						if ev.ItemID != "" {
							w.Enqueue(ev.ItemID)
						}
					}
				}
			}
		}()
	}

	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case itemID := <-w.queue:
				w.ProcessItem(ctx, itemID)
			}
		}
	}()
}

func (w *Worker) ProcessItem(ctx context.Context, itemID string) {
	if w == nil || w.db == nil || itemID == "" {
		return
	}
	st := w.Settings(ctx)
	if !st.Enabled {
		return
	}

	item, err := w.db.GetItem(ctx, itemID)
	if err != nil {
		return
	}
	if kind, _ := item.Metadata["kind"].(string); kind == "tab_dump" {
		return
	}

	existingAuto := 0
	for _, tg := range item.Tags {
		if tg.Source == "auto" {
			existingAuto++
		}
	}
	remaining := st.MaxTags - existingAuto
	if remaining <= 0 {
		return
	}

	channelSlug := item.ChannelSlug
	channelName := ""
	if ch, err := w.db.GetChannel(ctx, item.ChannelID); err == nil && ch != nil {
		if ch.Slug != "" {
			channelSlug = ch.Slug
		}
		channelName = ch.Name
	}

	vocab, _ := w.db.ListUserVocabulary(ctx)
	dbDocs, _ := w.db.ListTaggedCorpus(ctx, item.ID, 1500)
	corpus := make([]CorpusDoc, 0, len(dbDocs))
	for _, d := range dbDocs {
		corpus = append(corpus, CorpusDoc{Text: d.Text, Tags: d.Tags})
	}
	articles, _ := w.db.GetItemArticleTexts(ctx, item.ID)

	suggestions := w.pipeline.Suggest(ctx, Input{
		Item:           item,
		ChannelSlug:    channelSlug,
		ChannelName:    channelName,
		ArticleTexts:   articles,
		UserVocabulary: vocab,
		TaggedCorpus:   corpus,
		MaxTags:        remaining,
		VocabularyOnly: st.VocabularyOnly,
		Dismissed:      dismissedSet(item),
	})
	if len(suggestions) == 0 {
		return
	}

	tagsToAdd := make([]string, 0, len(suggestions))
	for _, s := range suggestions {
		tagsToAdd = append(tagsToAdd, s.Tag)
	}

	_, ev, err := w.db.ModifyItemTags(ctx, item.ID, tagsToAdd, nil, "auto", "system:autotag")
	if err == nil && ev != nil && w.bus != nil {
		w.bus.Publish(ev)
	}
}

func dismissedSet(item *model.Item) map[string]bool {
	out := make(map[string]bool)
	if item == nil || item.Metadata == nil {
		return out
	}
	raw, ok := item.Metadata["dismissed_auto_tags"]
	if !ok || raw == nil {
		return out
	}
	switch v := raw.(type) {
	case []any:
		for _, el := range v {
			if s, ok := el.(string); ok {
				if norm := strings.ToLower(strings.TrimSpace(s)); norm != "" {
					out[norm] = true
				}
			}
		}
	case []string:
		for _, s := range v {
			if norm := strings.ToLower(strings.TrimSpace(s)); norm != "" {
				out[norm] = true
			}
		}
	}
	return out
}
