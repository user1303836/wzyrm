package autotag

import (
	"context"
	"strings"
	"testing"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/events"
	"github.com/user1303836/wzyrm/internal/model"
)

type stubTagger struct {
	name     string
	priority int
	out      []Suggestion
}

func (s stubTagger) Name() string  { return s.name }
func (s stubTagger) Priority() int { return s.priority }
func (s stubTagger) Suggest(ctx context.Context, in Input) ([]Suggestion, error) {
	return s.out, nil
}

func TestPipelinePriorityCapAndAntiTagSoup(t *testing.T) {
	p := NewPipeline(
		NewLocalTagger(),
		stubTagger{
			name:     "ollama-vlm",
			priority: 100,
			out: []Suggestion{
				{Tag: "png", Score: 0.99, Reason: "blocked"},
				{Tag: "audio", Score: 0.98, Reason: "blocked"},
				{Tag: "modular", Score: 0.95, Reason: "llm"},
				{Tag: "ambient", Score: 0.91, Reason: "llm"},
				{Tag: "extra-third", Score: 0.80, Reason: "llm"},
			},
		},
	)
	if p.ActiveProvider() != "ollama-vlm" {
		t.Fatalf("expected active provider ollama-vlm, got %q", p.ActiveProvider())
	}

	got := p.Suggest(context.Background(), Input{
		Item: &model.Item{
			Body:  "https://github.com/synth/repo",
			Links: []model.LinkEmbed{{Domain: "github.com"}},
		},
		MaxTags: 2,
	})
	if len(got) != 2 || got[0].Tag != "modular" || got[1].Tag != "ambient" {
		t.Fatalf("expected top 2 non-blocked tags from higher-priority tagger, got %+v", got)
	}
}

func TestPipelineDoesNotPromoteFileTagsToPost(t *testing.T) {
	p := NewPipeline(stubTagger{out: []Suggestion{{Tag: "select", Score: .95}, {Tag: "studio", Score: .9}}})
	got := p.Suggest(t.Context(), Input{
		Item: &model.Item{Attachments: []model.Attachment{
			{Tags: []model.Tag{{Name: "Select"}}}, {Filename: "other.jpg"},
		}},
		MaxTags: 1,
	})
	if len(got) != 1 || got[0].Tag != "studio" {
		t.Fatal(got)
	}
}

func TestLocalTaggerVocabularyStemAndWordBoundary(t *testing.T) {
	p := NewPipeline(NewLocalTagger())

	// "art" must NOT falsely match "starting" or "article"; "synthesizer" should stem-match "synthesizers"
	got := p.Suggest(context.Background(), Input{
		Item: &model.Item{
			Body: "Starting a long article about analog synthesizers and filter curves",
		},
		UserVocabulary: []string{"art", "synthesizer", "tacos"},
		MaxTags:        3,
		VocabularyOnly: true,
	})
	if len(got) != 1 || got[0].Tag != "synthesizer" {
		t.Fatalf("expected only [synthesizer], got %+v", got)
	}
}

func TestLocalTaggerIgnoresMarkdownCode(t *testing.T) {
	got := NewPipeline(NewLocalTagger()).Suggest(t.Context(), Input{
		Item:           &model.Item{Body: "Mixing notes `#piano`\n~~~py\n#synth\nprint('guitar')\n~~~"},
		UserVocabulary: []string{"mixing", "piano", "synth", "guitar"},
		MaxTags:        4, VocabularyOnly: true,
	})
	if len(got) != 1 || got[0].Tag != "mixing" {
		t.Fatalf("expected only prose tags, got %+v", got)
	}
}

func TestLocalTaggerTFIDFCentroidClustering(t *testing.T) {
	p := NewPipeline(NewLocalTagger())

	corpus := []CorpusDoc{
		{Text: "Zero-delay feedback ladder filter topology resonance cutoff frequency warping", Tags: []string{"dsp"}},
		{Text: "Biquad state variable filter resonance digital signal processing oversampling", Tags: []string{"dsp"}},
		{Text: "Sourdough hydration fermentation starter baking crust oven spring", Tags: []string{"baking"}},
		{Text: "Single lonely item about quantum teleportation entanglement", Tags: []string{"quantum"}},
	}

	// Matches #dsp (>=2 corpus docs) without containing literal word "dsp"
	got := p.Suggest(context.Background(), Input{
		Item: &model.Item{
			Body: "Notes on zero-delay feedback filter resonance and cutoff modulation",
		},
		TaggedCorpus:   corpus,
		MaxTags:        2,
		VocabularyOnly: true,
	})
	if len(got) != 1 || got[0].Tag != "dsp" {
		t.Fatalf("expected TF-IDF centroid match [dsp], got %+v", got)
	}

	// Tag with only 1 corpus doc ("quantum") must NOT misfire
	single := p.Suggest(context.Background(), Input{
		Item: &model.Item{
			Body: "Quantum teleportation entanglement paper notes",
		},
		TaggedCorpus:   corpus,
		MaxTags:        2,
		VocabularyOnly: true,
	})
	if len(single) != 0 {
		t.Fatalf("expected zero suggestions for 1-doc tag cluster, got %+v", single)
	}
}

func TestLocalTaggerCuratedRulesAndVocabularyOnlyMode(t *testing.T) {
	p := NewPipeline(NewLocalTagger())
	shortMs := int64(4200)

	cases := []struct {
		name    string
		in      Input
		wantTag string
	}{
		{
			name: "screenshot",
			in: Input{
				Item: &model.Item{
					Attachments: []model.Attachment{{Kind: "image", Filename: "Screenshot 2026-12-13 at 14.00.png"}},
				},
			},
			wantTag: "screenshot",
		},
		{
			name: "dev domain",
			in: Input{
				Item: &model.Item{
					Links: []model.LinkEmbed{{Domain: "github.com"}},
				},
			},
			wantTag: "dev",
		},
		{
			name: "design domain",
			in: Input{
				Item: &model.Item{
					Links: []model.LinkEmbed{{Domain: "figma.com"}},
				},
			},
			wantTag: "design",
		},
		{
			name: "music domain",
			in: Input{
				Item: &model.Item{
					Links: []model.LinkEmbed{{Domain: "soundcloud.com"}},
				},
			},
			wantTag: "music",
		},
		{
			name: "paper domain",
			in: Input{
				Item: &model.Item{
					Links: []model.LinkEmbed{{Domain: "arxiv.org"}},
				},
			},
			wantTag: "paper",
		},
		{
			name: "long reading article",
			in: Input{
				Item:         &model.Item{Body: "https://blog.example.com/essay"},
				ArticleTexts: []string{strings.Repeat("substantial essay prose ", 80)},
			},
			wantTag: "reading",
		},
		{
			name: "audio loop",
			in: Input{
				Item: &model.Item{
					Attachments: []model.Attachment{{Kind: "audio", Filename: "acid_128bpm.wav"}},
				},
			},
			wantTag: "loop",
		},
		{
			name: "short audio sample",
			in: Input{
				Item: &model.Item{
					Attachments: []model.Attachment{{Kind: "audio", Filename: "kick_hit.wav", DurationMs: &shortMs}},
				},
			},
			wantTag: "sample",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.in.MaxTags = 2
			got := p.Suggest(context.Background(), tc.in)
			found := false
			for _, s := range got {
				if s.Tag == tc.wantTag {
					found = true
				}
			}
			if !found {
				t.Fatalf("expected tag %q in %+v", tc.wantTag, got)
			}

			// VocabularyOnly must suppress all curated structural rules
			tc.in.VocabularyOnly = true
			gotVocabOnly := p.Suggest(context.Background(), tc.in)
			if len(gotVocabOnly) != 0 {
				t.Fatalf("expected 0 tags in vocabulary_only mode, got %+v", gotVocabOnly)
			}
		})
	}
}

func TestWorkerRespectsDismissalAcrossReEnrichment(t *testing.T) {
	ctx := context.Background()
	database, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer database.Close()

	bus := events.NewBus()
	w := NewWorker(database, bus, NewPipeline(NewLocalTagger()))

	ch, _ := database.GetChannel(ctx, "dev-inspo")
	item, _, err := database.CreateItem(ctx, db.CreateItemInput{
		ChannelID: ch.ID,
		Body:      "Check https://github.com/golang/go",
	})
	if err != nil {
		t.Fatalf("CreateItem: %v", err)
	}

	// First pass adds auto tag "dev"
	w.ProcessItem(ctx, item.ID)
	after1, _ := database.GetItem(ctx, item.ID)
	if len(after1.Tags) != 1 || after1.Tags[0].Name != "dev" || after1.Tags[0].Source != "auto" {
		t.Fatalf("expected auto tag [dev], got %+v", after1.Tags)
	}

	// User dismisses "dev" via ModifyItemTags -> stored in metadata.dismissed_auto_tags
	if _, _, err := database.ModifyItemTags(ctx, item.ID, nil, []string{"dev"}, "manual", "owner"); err != nil {
		t.Fatalf("dismiss dev: %v", err)
	}

	// Simulate subsequent enrichment (link.ready / article archived) -> must NOT re-add "dev"
	if len(after1.Links) == 1 {
		_, _ = database.UpdateLinkEmbedWithArticle(ctx, after1.Links[0].ID, after1.Links[0].URL, "github.com",
			"Go Repo", "Go programming language", "", "", "# Go", strings.Repeat("go language compiler notes ", 80), "ready")
	}
	w.ProcessItem(ctx, item.ID)

	after2, _ := database.GetItem(ctx, item.ID)
	for _, tg := range after2.Tags {
		if tg.Name == "dev" {
			t.Fatalf("dismissed auto tag 'dev' was re-added after enrichment: %+v", after2.Tags)
		}
	}
	// Still allowed to add non-dismissed "reading" tag from newly arrived article text
	foundReading := false
	for _, tg := range after2.Tags {
		if tg.Name == "reading" && tg.Source == "auto" {
			foundReading = true
		}
	}
	if !foundReading {
		t.Fatalf("expected non-dismissed 'reading' auto tag after article enrichment, got %+v", after2.Tags)
	}
}
