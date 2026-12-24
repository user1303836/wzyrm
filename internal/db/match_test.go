package db

import (
	"testing"

	"github.com/user1303836/wzyrm/internal/model"
)

func TestExactFilenameBeatsSiblingOCRMention(t *testing.T) {
	ctx := t.Context()
	d := openTestDB(t)
	post := recallPost(t, d, CreateItemInput{
		Body: "Design review assets",
		Attachments: []CreateAttachmentInput{
			{Kind: "image", Filename: "notes-scan.png", ExtractedText: "Please check atlas.png before release."},
			{Kind: "image", Filename: "atlas.png", ExtractedText: "Final layout grid"},
		},
	})
	attB := post.Attachments[1]
	for _, query := range []string{"atlas.png", `"atlas.png"`, "ATLAS.PNG"} {
		hits, err := d.Search(ctx, ParseSearchQuery(query))
		if err != nil || len(hits) != 1 || hits[0].MatchContext == nil {
			t.Fatalf("%s: unexpected search result %+v err=%v", query, hits, err)
		}
		m := hits[0].MatchContext
		if m.Source != "filename" || m.AttachmentID != attB.ID || m.Label != "Filename" {
			t.Fatalf("%s: expected exact filename match on B (%s), got %+v", query, attB.ID, m)
		}
	}
}

func TestLocalAudioTranscriptNeverBindsSiblingYouTubeLink(t *testing.T) {
	ctx := t.Context()
	d := openTestDB(t)
	post := recallPost(t, d, CreateItemInput{
		Body: "Reference tutorial https://www.youtube.com/watch?v=refVideo123",
		Attachments: []CreateAttachmentInput{
			{
				Kind:          "audio",
				Filename:      "voice-memo.m4a",
				ExtractedText: "Remember the threshold adjustment on the bridge.",
				TranscriptCues: []model.TranscriptCue{
					{StartMs: 0, Text: "Remember the"},
					{StartMs: 121789, Text: "threshold adjustment on the bridge."},
				},
			},
		},
	})
	memo := post.Attachments[0]
	hits, err := d.Search(ctx, ParseSearchQuery(`"threshold adjustment"`))
	if err != nil || len(hits) != 1 || hits[0].MatchContext == nil {
		t.Fatalf("unexpected search hits: %+v err=%v", hits, err)
	}
	m := hits[0].MatchContext
	if m.Source != "transcript" || m.AttachmentID != memo.ID {
		t.Fatalf("expected local audio transcript match on %s, got %+v", memo.ID, m)
	}
	if m.LinkID != "" {
		t.Fatalf("local audio memo must never bind unrelated sibling YouTube link, got LinkID=%q (%+v)", m.LinkID, m)
	}
	if m.TimestampMs == nil || *m.TimestampMs != 121789 {
		t.Fatalf("expected local cue timestamp 121789, got %+v", m)
	}
	if m.Label != "Transcript · 2:01" {
		t.Fatalf("expected local transcript label, got %q", m.Label)
	}
}

func TestNewlyIndexedAttachmentTextPreservesArticleReaderMatch(t *testing.T) {
	ctx := t.Context()
	d := openTestDB(t)
	post := recallPost(t, d, CreateItemInput{
		Body: "Compliance packet https://policy.example/spec",
		ArchivedLink: &model.LinkEmbed{
			URL:         "https://policy.example/spec",
			Domain:      "policy.example",
			Title:       "Retention overview",
			Description: "Summary of retention rules",
			ArticleText: "Section 4 defines retention limits for archived builds.",
		},
		Attachments: []CreateAttachmentInput{
			{Kind: "document", Filename: "correction-14d.pdf"},
			{Kind: "document", Filename: "manual-90d.pdf"},
		},
	})
	linkID := post.Links[0].ID

	checkArticle := func(stage string) {
		t.Helper()
		hits, err := d.Search(ctx, ParseSearchQuery("retention"))
		if err != nil || len(hits) != 1 || hits[0].MatchContext == nil {
			t.Fatalf("%s: missing hit %+v err=%v", stage, hits, err)
		}
		m := hits[0].MatchContext
		if m.Source != "article" || m.LinkID != linkID || m.AttachmentID != "" {
			t.Fatalf("%s: expected article match on %s, got %+v", stage, linkID, m)
		}
	}

	checkArticle("before attachment indexing")

	if _, err := d.UpdateAttachmentExtractedText(ctx, post.Attachments[0].ID, "Addendum: 14-day retention override.", "tester"); err != nil {
		t.Fatal(err)
	}
	checkArticle("after first PDF indexed")

	if _, err := d.UpdateAttachmentExtractedText(ctx, post.Attachments[1].ID, "Legacy manual: 90-day retention baseline.", "tester"); err != nil {
		t.Fatal(err)
	}
	checkArticle("after second PDF indexed")

	// Queries unique to the PDF or explicitly filtered to documents still attribute to the PDF.
	pdfHits, err := d.Search(ctx, ParseSearchQuery("override"))
	if err != nil || len(pdfHits) != 1 || pdfHits[0].MatchContext == nil ||
		pdfHits[0].MatchContext.AttachmentID != post.Attachments[0].ID {
		t.Fatalf("PDF-specific query failed: %+v err=%v", pdfHits, err)
	}
	if _, _, err := d.ModifyAttachmentTags(ctx, post.Attachments[0].ID, []string{"correction"}, nil, "manual", "tester"); err != nil {
		t.Fatal(err)
	}
	filteredHits, err := d.Search(ctx, ParseSearchQuery("#correction retention"))
	if err != nil || len(filteredHits) != 1 || filteredHits[0].MatchContext == nil ||
		filteredHits[0].MatchContext.AttachmentID != post.Attachments[0].ID {
		t.Fatalf("file-tag filtered query should still target PDF: %+v err=%v", filteredHits, err)
	}
}

func TestCrossSiblingAggregateHitsNeverFakeChildAttribution(t *testing.T) {
	ctx := t.Context()
	d := openTestDB(t)
	recallPost(t, d, CreateItemInput{
		Body: "Pedalboard captures",
		Attachments: []CreateAttachmentInput{
			{Kind: "image", Filename: "shot-a.png", ExtractedText: "delay gate"},
			{Kind: "image", Filename: "shot-b.png", ExtractedText: "delay gate"},
		},
	})
	recallPost(t, d, CreateItemInput{
		Body: "Split notes",
		Attachments: []CreateAttachmentInput{
			{Kind: "image", Filename: "first.png", ExtractedText: "cobalt"},
			{Kind: "image", Filename: "second.png", ExtractedText: "saffron"},
		},
	})

	// Cross-sibling quoted phrase matched by FTS concatenation must stay post-level.
	phraseHits, err := d.Search(ctx, ParseSearchQuery(`"gate delay"`))
	if err != nil || len(phraseHits) != 1 || phraseHits[0].MatchContext == nil {
		t.Fatalf("expected FTS cross-sibling hit, got %+v err=%v", phraseHits, err)
	}
	pm := phraseHits[0].MatchContext
	if pm.AttachmentID != "" || pm.LinkID != "" || pm.Label != "Matched across post" {
		t.Fatalf("cross-sibling phrase must not attribute to a single child: %+v", pm)
	}

	// Cross-sibling multi-term query where neither child has both words must stay post-level.
	splitHits, err := d.Search(ctx, ParseSearchQuery("cobalt saffron"))
	if err != nil || len(splitHits) != 1 || splitHits[0].MatchContext == nil {
		t.Fatalf("expected FTS split-term hit, got %+v err=%v", splitHits, err)
	}
	sm := splitHits[0].MatchContext
	if sm.AttachmentID != "" || sm.LinkID != "" || sm.Label != "Matched across post" {
		t.Fatalf("split-term aggregate hit must not attribute to a single child: %+v", sm)
	}
}
