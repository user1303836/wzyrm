package db

import (
	"strings"
	"testing"

	"github.com/user1303836/wzyrm/internal/model"
)

func TestParseArticleOmissionsGrammarDedupAndLookalikeEscape(t *testing.T) {
	// 1. Clean complete article must return nil (0 omissions).
	clean := model.LinkEmbed{
		ID:              "lk-clean",
		URL:             "https://example.org/clean",
		ArticleMarkdown: "# Clean\n\n![Fig](https://example.org/fig.png)\n\n> \\[\\!OMITTED:canvas id=om-1] escaped\n\n> \\[!OMITTED:canvas id=om-2] source lookalike\n\n```md\n> [!OMITTED:embed id=om-9] inside fence\n```",
		Media: []model.LinkMedia{{
			URL: "https://example.org/fig.png", BlobHash: "aaa", BlobURL: "/api/v1/blobs/aaa",
		}},
		MediaHydrated: true,
		Status:        "ready",
	}
	if got := ParseArticleOmissions(clean); len(got) != 0 {
		t.Fatalf("expected 0 omissions on clean article, got %+v", got)
	}

	// 2. Real markers + uncached remote image + missing reserved figure blob + no double count.
	mixed := model.LinkEmbed{
		ID:           "lk-mixed",
		URL:          "https://example.org/post",
		CanonicalURL: "https://example.org/post",
		ArticleMarkdown: strings.Join([]string{
			"Intro.",
			"> [!OMITTED:canvas id=om-1] Latency plot",
			"> [!OMITTED:embed id=om-2] Observable sim ([Open original](https://observablehq.com/embed/123))",
			"> [!OMITTED:image_failed id=om-3] Already reported ([Open original](https://cdn.example.org/reported.png))",
			"![Reported](https://cdn.example.org/reported.png)",
			"![Missing Remote](https://cdn.example.org/missing.png)",
			"![Cached](https://cdn.example.org/ok.png)",
			"![Lost Inline](https://example.org/post#wzyrm-figure-" + strings.Repeat("a", 64) + ")",
			"Inline code `![Skip](https://cdn.example.org/code.png)`.",
		}, "\n\n"),
		Media: []model.LinkMedia{{
			URL: "https://cdn.example.org/ok.png", BlobHash: "bbb", BlobURL: "/api/v1/blobs/bbb",
		}},
		MediaHydrated: true,
		Status:        "ready",
	}
	got := ParseArticleOmissions(mixed)
	if len(got) != 5 {
		t.Fatalf("expected 5 omissions (canvas, embed, reported image_failed, missing remote image_failed, lost inline svg_failed), got %d: %+v", len(got), got)
	}
	if got[0].ID != "om-1" || got[0].Kind != "canvas" || got[0].Label != "Latency plot" {
		t.Errorf("unexpected omission[0]: %+v", got[0])
	}
	if got[1].ID != "om-2" || got[1].Kind != "embed" || got[1].SourceURL != "https://observablehq.com/embed/123" || got[1].Label != "Observable sim" {
		t.Errorf("unexpected omission[1]: %+v", got[1])
	}
	if got[2].ID != "om-3" || got[2].Kind != "image_failed" || got[2].SourceURL != "https://cdn.example.org/reported.png" {
		t.Errorf("unexpected omission[2]: %+v", got[2])
	}
	if got[3].Kind != "image_failed" || got[3].SourceURL != "https://cdn.example.org/missing.png" || got[3].Label != "Missing Remote" {
		t.Errorf("unexpected omission[3]: %+v", got[3])
	}
	if got[4].Kind != "svg_failed" || got[4].SourceURL != "https://example.org/post" || got[4].Label != "Lost Inline" {
		t.Errorf("unexpected omission[4]: %+v", got[4])
	}

	// 3. Pending hydration (MediaHydrated=false) must NOT flag uncached remote images as failed.
	pending := model.LinkEmbed{
		ID:              "lk-pend",
		URL:             "https://example.org/pend",
		ArticleMarkdown: "![Pending](https://cdn.example.org/pending.png)",
		MediaHydrated:   false,
		Status:          "ready",
	}
	if got := ParseArticleOmissions(pending); len(got) != 0 {
		t.Fatalf("pending unhydrated remote image should not be reported as failed: %+v", got)
	}
}

func TestParseArticleOmissionsNestedQuotesTableCellsAndCaseInsensitivity(t *testing.T) {
	link := model.LinkEmbed{
		ID:           "lk-nested",
		URL:          "https://example.org/nested",
		CanonicalURL: "https://example.org/nested",
		ArticleMarkdown: strings.Join([]string{
			"> > [!OMITTED:canvas id=om-1] Nested chart",
			"> > > [!omitted:VIDEO id=om-2] Deep clip ([Open original](https://example.org/v.mp4))",
			"| Name | Visual |",
			"| --- | --- |",
			"| Row1 | [!OMITTED:canvas id=om-3 chartOne] |",
			"| Row2 | [!omitted:embed id=om-4 Widget] ([Open original](https://example.org/w)) |",
			"| Escaped | \\[!OMITTED:canvas id=om-11 nope] |",
			"| Code | `[!OMITTED:canvas id=om-12 inCode]` |",
			"> \\[!omitted:canvas id=om-9] escaped lower",
			"> > \\[!OMITTED:audio id=om-10] escaped nested",
		}, "\n"),
		MediaHydrated: true,
		Status:        "ready",
	}

	got := ParseArticleOmissions(link)
	if len(got) != 4 {
		t.Fatalf("expected 4 omissions (2 nested quotes + 2 table cells, 0 escaped/code), got %d: %+v", len(got), got)
	}
	if got[0].ID != "om-1" || got[0].Kind != "canvas" || got[0].Label != "Nested chart" {
		t.Errorf("omission[0] mismatch: %+v", got[0])
	}
	if got[1].ID != "om-2" || got[1].Kind != "video" || got[1].Label != "Deep clip" || got[1].SourceURL != "https://example.org/v.mp4" {
		t.Errorf("omission[1] mismatch: %+v", got[1])
	}
	if got[2].ID != "om-3" || got[2].Kind != "canvas" || got[2].Label != "chartOne" {
		t.Errorf("omission[2] mismatch: %+v", got[2])
	}
	if got[3].ID != "om-4" || got[3].Kind != "embed" || got[3].Label != "Widget" || got[3].SourceURL != "https://example.org/w" {
		t.Errorf("omission[3] mismatch: %+v", got[3])
	}
}

func TestRefreshLinkEmbedAtomicReplaceFTS5AndGuards(t *testing.T) {
	ctx := t.Context()
	d := openTestDB(t)
	ch, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}

	item, _, err := d.CreateItem(ctx, CreateItemInput{
		ChannelID: ch.ID,
		Body:      "https://example.org/essay",
	})
	if err != nil {
		t.Fatal(err)
	}
	linkID := item.Links[0].ID

	// Seed pre-hydrated legacy article with old text and stale media row.
	if _, err := d.SetArchivedLink(ctx, model.LinkEmbed{
		ID:              linkID,
		CanonicalURL:    "https://example.org/essay",
		Domain:          "example.org",
		Title:           "Original Preserved Title",
		Description:     "Original Preserved Desc",
		ImageBlobHash:   "origcoverhash",
		FaviconHash:     "origfavhash",
		ArticleMarkdown: "Legacy prose with uniqueOldTokenAlpha.",
		ArticleText:     "Legacy prose with uniqueOldTokenAlpha.",
		MediaHydrated:   true,
		Media: []model.LinkMedia{{
			URL: "https://example.org/stale.png", BlobHash: "stalehash", MimeType: "image/png", Width: 100, Height: 80,
		}},
	}); err != nil {
		t.Fatal(err)
	}

	// 1. Wrong ExpectedURL must return ErrConflict and leave old archive untouched.
	if _, _, err := d.RefreshLinkEmbed(ctx, RefreshLinkInput{
		LinkID:       linkID,
		ExpectedItem: item.ID,
		ExpectedURL:  "https://example.org/different",
		Link:         model.LinkEmbed{ArticleMarkdown: "Bad", ArticleText: "Bad"},
	}); err != ErrConflict {
		t.Fatalf("expected ErrConflict on mismatched URL, got %v", err)
	}

	// 2. Valid refresh replaces markdown, plain text, media rows, FTS5, and preserves nonempty metadata.
	svgKey := "https://example.org/essay#wzyrm-figure-" + strings.Repeat("c", 64)
	updated, ev, err := d.RefreshLinkEmbed(ctx, RefreshLinkInput{
		LinkID:       linkID,
		ExpectedItem: item.ID,
		ExpectedURL:  "https://example.org/essay",
		ActorID:      "user:refresh",
		Link: model.LinkEmbed{
			CanonicalURL:    "https://example.org/essay",
			Domain:          "example.org",
			Title:           "", // omitted -> must preserve Original Preserved Title
			Description:     "", // omitted -> must preserve Original Preserved Desc
			ArticleMarkdown: "Fresh prose with uniqueNewTokenBeta.\n\n![Graph](" + svgKey + ")",
			ArticleText:     "Fresh prose with uniqueNewTokenBeta.",
			Media: []model.LinkMedia{{
				URL: svgKey, BlobHash: "freshsvghash", MimeType: "image/svg+xml", Width: 640, Height: 240, Transparent: false,
			}},
		},
	})
	if err != nil || ev == nil || updated == nil {
		t.Fatalf("RefreshLinkEmbed failed: updated=%+v ev=%+v err=%v", updated, ev, err)
	}
	if updated.ID != linkID || updated.ItemID != item.ID {
		t.Fatalf("link/item ID changed: %+v", updated)
	}
	if updated.Title != "Original Preserved Title" || updated.Description != "Original Preserved Desc" ||
		updated.ImageBlobHash != "origcoverhash" || updated.FaviconHash != "origfavhash" {
		t.Fatalf("non-empty metadata not preserved: %+v", updated)
	}
	if !updated.MediaHydrated || len(updated.Media) != 1 || updated.Media[0].URL != svgKey || updated.Media[0].Transparent {
		t.Fatalf("media not cleanly replaced: %+v", updated.Media)
	}
	if len(updated.Omissions) != 0 {
		t.Fatalf("expected 0 omissions after refresh, got %+v", updated.Omissions)
	}

	// Verify FTS5 search matches new token and no longer matches removed old token.
	if res, err := d.Search(ctx, ParseSearchQuery("uniqueNewTokenBeta")); err != nil || len(res) != 1 || res[0].ID != item.ID {
		t.Fatalf("FTS5 search failed for refreshed token: len=%d err=%v", len(res), err)
	}
	if res, err := d.Search(ctx, ParseSearchQuery("uniqueOldTokenAlpha")); err != nil || len(res) != 0 {
		t.Fatalf("FTS5 still matched stale old token: len=%d err=%v", len(res), err)
	}

	// 3. Stale late HydrateArticleMedia must be discarded after refresh.
	staleHydrated, staleEv, err := d.HydrateArticleMedia(ctx, linkID, "Legacy prose with uniqueOldTokenAlpha.", []model.LinkMedia{{
		URL: "https://example.org/late.png", BlobHash: "latehash",
	}})
	if err != nil || staleEv != nil || len(staleHydrated.Media) != 1 || staleHydrated.Media[0].URL != svgKey {
		t.Fatalf("stale hydration mutated refreshed link: %+v ev=%+v err=%v", staleHydrated, staleEv, err)
	}

	// 4. Refreshing a soft-deleted item returns ErrNotFound.
	if _, err := d.SoftDeleteItem(ctx, item.ID, "test"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.RefreshLinkEmbed(ctx, RefreshLinkInput{
		LinkID:       linkID,
		ExpectedItem: item.ID,
		ExpectedURL:  "https://example.org/essay",
		Link:         model.LinkEmbed{ArticleMarkdown: "After delete", ArticleText: "After delete"},
	}); err != ErrNotFound {
		t.Fatalf("expected ErrNotFound for deleted item, got %v", err)
	}
}

func TestRefreshLinkEmbedUpgradesArchiveVersionAndVisualBundle(t *testing.T) {
	ctx := t.Context()
	d := openTestDB(t)
	ch, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}
	item, _, err := d.CreateItem(ctx, CreateItemInput{ChannelID: ch.ID, Body: "https://example.org/holistic"})
	if err != nil {
		t.Fatal(err)
	}
	linkID := item.Links[0].ID
	if _, err := d.SetArchivedLink(ctx, model.LinkEmbed{
		ID:              linkID,
		CanonicalURL:    "https://example.org/holistic",
		Domain:          "example.org",
		Title:           "Holistic",
		ArticleMarkdown: "Legacy text",
		ArticleText:     "Legacy text",
		MediaHydrated:   true,
	}); err != nil {
		t.Fatal(err)
	}

	styleHash := strings.Repeat("d", 64)
	bundleHash := strings.Repeat("e", 64)
	capSlot := "https://example.org/holistic#wzyrm-capsule-cap-1"
	updated, ev, err := d.RefreshLinkEmbed(ctx, RefreshLinkInput{
		LinkID:       linkID,
		ExpectedItem: item.ID,
		ExpectedURL:  "https://example.org/holistic",
		ActorID:      "user:refresh",
		Link: model.LinkEmbed{
			CanonicalURL:    "https://example.org/holistic",
			Domain:          "example.org",
			ArticleMarkdown: "Upgraded prose.\n\n![Diagram](" + capSlot + ")",
			ArticleText:     "Upgraded prose.",
			ArchiveVersion:  2,
			CaptureMode:     "browser",
			Media: []model.LinkMedia{
				{URL: "https://example.org/holistic#wzyrm-style-" + styleHash, BlobHash: styleHash, MimeType: "text/css"},
				{URL: "https://example.org/holistic#wzyrm-capsules-" + bundleHash, BlobHash: bundleHash, MimeType: "application/vnd.wzyrm.capsules+json"},
			},
		},
	})
	if err != nil || ev == nil {
		t.Fatalf("RefreshLinkEmbed failed: err=%v", err)
	}
	if updated.ArchiveVersion != 2 || updated.CaptureMode != "browser" ||
		updated.VisualStyleURL != "/api/v1/blobs/"+styleHash ||
		updated.VisualBundleURL != "/api/v1/blobs/"+bundleHash ||
		len(updated.Media) != 0 || len(updated.Omissions) != 0 {
		t.Fatalf("unexpected upgraded link: %+v", updated)
	}
}
