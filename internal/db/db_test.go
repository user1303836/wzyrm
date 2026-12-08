package db

import (
	"context"
	"testing"
	"time"
)

func TestDBLifecycleAndSearch(t *testing.T) {
	ctx := context.Background()
	d, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer d.Close()

	// 1. Verify default seeded channels
	channels, err := d.ListChannels(ctx)
	if err != nil {
		t.Fatalf("ListChannels: %v", err)
	}
	if len(channels) < 5 {
		t.Fatalf("expected seeded channels, got %d", len(channels))
	}

	scratch, err := d.GetChannel(ctx, "_")
	if err != nil {
		t.Fatalf("GetChannel(_): %v", err)
	}
	if scratch.Kind != "scratchpad" || scratch.DefaultTTLSec == nil {
		t.Fatalf("expected scratchpad with TTL, got %+v", scratch)
	}

	devInspo, err := d.GetChannel(ctx, "dev-inspo")
	if err != nil {
		t.Fatalf("GetChannel(dev-inspo): %v", err)
	}

	// 2. Create standalone thread + reply thread
	cronThread, _, err := d.CreateThread(ctx, devInspo.ID, nil, "Cron: DSP", "🎛️", "user@ts")
	if err != nil {
		t.Fatalf("CreateThread standalone: %v", err)
	}

	// 3. Create items with inline tags, URLs, and attachments
	item1, ev1, err := d.CreateItem(ctx, CreateItemInput{
		ChannelID:    devInspo.ID,
		ActorID:      "user@ts",
		SourceDevice: "s25",
		Body:         "Check out https://stripe.press/book/nomad-letters #tacos #investing color #ff00aa",
		Attachments: []CreateAttachmentInput{
			{
				Kind:      "image",
				BlobHash:  "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
				Filename:  "taco_stand.png",
				MimeType:  "image/png",
				SizeBytes: 12345,
			},
		},
	})
	if err != nil {
		t.Fatalf("CreateItem 1: %v", err)
	}
	if ev1.Seq <= 0 {
		t.Fatalf("expected positive event seq, got %d", ev1.Seq)
	}
	// Verify hex color #ff00aa was NOT parsed as a tag, while #tacos and #investing were
	tagNames := map[string]bool{}
	for _, tg := range item1.Tags {
		tagNames[tg.Name] = true
	}
	if !tagNames["tacos"] || !tagNames["investing"] || tagNames["ff00aa"] {
		t.Fatalf("unexpected parsed tags: %+v", item1.Tags)
	}
	if len(item1.Links) != 1 || item1.Links[0].Domain != "stripe.press" {
		t.Fatalf("expected 1 link embed for stripe.press, got %+v", item1.Links)
	}

	// Create reply thread off item1
	replyThread, _, err := d.CreateThread(ctx, devInspo.ID, &item1.ID, "Discussion", "", "user@ts")
	if err != nil {
		t.Fatalf("CreateThread reply: %v", err)
	}
	if _, _, err := d.CreateItem(ctx, CreateItemInput{
		ChannelID:  devInspo.ID,
		ThreadID:   &replyThread.ID,
		AuthorKind: "agent",
		AuthorName: "hermes",
		Body:       "Indexed this book for later.",
	}); err != nil {
		t.Fatalf("CreateItem reply: %v", err)
	}

	// Verify item1 hydrates ReplyCount == 1
	hydrated1, err := d.GetItem(ctx, item1.ID)
	if err != nil {
		t.Fatalf("GetItem: %v", err)
	}
	if hydrated1.ReplyCount != 1 || hydrated1.ReplyThreadID == nil || *hydrated1.ReplyThreadID != replyThread.ID {
		t.Fatalf("expected reply thread hydration, got count=%d id=%v", hydrated1.ReplyCount, hydrated1.ReplyThreadID)
	}

	// 4. Cross-channel item reference ("agent collection card")
	refItem, _, err := d.CreateItem(ctx, CreateItemInput{
		ChannelID:  devInspo.ID,
		ThreadID:   &cronThread.ID,
		AuthorKind: "agent",
		AuthorName: "hermes",
		Body:       "Collected everything about tacos:",
		RefItemIDs: []string{item1.ID},
	})
	if err != nil {
		t.Fatalf("CreateItem with refs: %v", err)
	}
	if len(refItem.Refs) != 1 || refItem.Refs[0].Target == nil || refItem.Refs[0].Target.ID != item1.ID {
		t.Fatalf("expected hydrated item ref target, got %+v", refItem.Refs)
	}

	// 5. Structured FTS5 search
	sq := ParseSearchQuery(`tacos type:image in:#dev-inspo domain:stripe.press from:s25`)
	results, err := d.Search(ctx, sq)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(results) != 1 || results[0].ID != item1.ID {
		t.Fatalf("expected item1 from structured search, got %d results", len(results))
	}

	// 6. TTL expiration respects pinned items
	past := time.Now().UTC().Add(-1 * time.Hour)
	expUnpinned, _, err := d.CreateItem(ctx, CreateItemInput{
		ChannelID: scratch.ID,
		Body:      "ephemeral drop",
		ExpiresAt: &past,
	})
	if err != nil {
		t.Fatalf("CreateItem expired unpinned: %v", err)
	}
	expPinned, _, err := d.CreateItem(ctx, CreateItemInput{
		ChannelID: scratch.ID,
		Body:      "pinned keeper",
		Pinned:    true,
		ExpiresAt: &past,
	})
	if err != nil {
		t.Fatalf("CreateItem expired pinned: %v", err)
	}

	swept, err := d.SweepExpired(ctx)
	if err != nil {
		t.Fatalf("SweepExpired: %v", err)
	}
	if len(swept) != 1 || swept[0].ItemID != expUnpinned.ID {
		t.Fatalf("expected only unpinned item swept, got %+v", swept)
	}
	if _, err := d.GetItem(ctx, expPinned.ID); err != nil {
		t.Fatalf("pinned item should still exist: %v", err)
	}

	// 7. Scoped API tokens
	rawTok, tok, err := d.CreateAPIToken(ctx, "hermes", []string{"channels:read", "items:write:hermes"}, "agent:hermes")
	if err != nil {
		t.Fatalf("CreateAPIToken: %v", err)
	}
	authed, err := d.AuthenticateToken(ctx, rawTok)
	if err != nil || authed.ID != tok.ID {
		t.Fatalf("AuthenticateToken failed: %v", err)
	}
	if !TokenHasScope(authed.Scopes, "items:write:hermes") || TokenHasScope(authed.Scopes, "items:write:other") {
		t.Fatalf("unexpected scope matching for %+v", authed.Scopes)
	}
}
