package db

import (
	"context"
	"testing"
)

func TestTabDumpTypeFilterAndSearch(t *testing.T) {
	ctx := context.Background()
	d := openTestDB(t)

	ch, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatalf("get general: %v", err)
	}

	noteItem, _, err := d.CreateItem(ctx, CreateItemInput{
		ChannelID: ch.ID,
		Body:      "just a plain note",
	})
	if err != nil {
		t.Fatal(err)
	}
	linkItem, _, err := d.CreateItem(ctx, CreateItemInput{
		ChannelID: ch.ID,
		Body:      "https://example.com/blog/shader-tips",
	})
	if err != nil {
		t.Fatal(err)
	}
	dumpRes, err := d.CreateTabDump(ctx, CreateTabDumpInput{
		ChannelID: ch.ID,
		Title:     "12/13/2026 Tab Dump",
		Browser:   "Chrome",
		Tabs: []TabDumpTabInput{
			{URL: "https://example.com/a", Title: "Alpha"},
			{URL: "https://mail.google.com/mail/u/0/#inbox", Title: "Gmail"},
		},
	})
	if err != nil {
		t.Fatalf("create tab dump: %v", err)
	}

	// ListItems with type=tab_dump and aliases returns only the Tab Dump parent item.
	for _, alias := range []string{"tab_dump", "tabdump", "dumps"} {
		got, err := d.ListItems(ctx, ListItemsFilter{ChannelID: ch.ID, TopLevel: true, Type: alias})
		if err != nil {
			t.Fatalf("ListItems(type=%q): %v", alias, err)
		}
		if len(got) != 1 || got[0].ID != dumpRes.Item.ID {
			t.Fatalf("ListItems(type=%q) returned %d items (want only %s)", alias, len(got), dumpRes.Item.ID)
		}
	}

	// Global ListItems with type=tab_dump also works.
	globalDumps, err := d.ListItems(ctx, ListItemsFilter{Type: "tab_dump"})
	if err != nil {
		t.Fatalf("global ListItems(type=tab_dump): %v", err)
	}
	if len(globalDumps) != 1 || globalDumps[0].ID != dumpRes.Item.ID {
		t.Fatalf("global ListItems(type=tab_dump) got %+v", globalDumps)
	}

	// type=text and type=link continue working cleanly.
	links, err := d.ListItems(ctx, ListItemsFilter{ChannelID: ch.ID, TopLevel: true, Type: "link"})
	if err != nil || len(links) != 1 || links[0].ID != linkItem.ID {
		t.Fatalf("ListItems(type=link) got %d err=%v (want %s)", len(links), err, linkItem.ID)
	}
	texts, err := d.ListItems(ctx, ListItemsFilter{ChannelID: ch.ID, TopLevel: true, Type: "text"})
	if err != nil || len(texts) < 1 {
		t.Fatalf("ListItems(type=text) got %d err=%v", len(texts), err)
	}
	foundNote := false
	for _, it := range texts {
		if it.ID == noteItem.ID {
			foundNote = true
		}
	}
	if !foundNote {
		t.Fatalf("expected noteItem in ListItems(type=text)")
	}

	// Search type:tab_dump and type:dumps.
	for _, rawQ := range []string{"type:tab_dump", "type:dumps", "type:tabdump"} {
		res, err := d.Search(ctx, ParseSearchQuery(rawQ))
		if err != nil {
			t.Fatalf("Search(%q): %v", rawQ, err)
		}
		if len(res) != 1 || res[0].ID != dumpRes.Item.ID {
			t.Fatalf("Search(%q) got %d items, want [%s]", rawQ, len(res), dumpRes.Item.ID)
		}
	}

	// LinkEmbed.ArticleText is hydrated on GetItem and indexed into FTS5.
	if len(linkItem.Links) != 1 {
		t.Fatalf("expected 1 link embed on linkItem")
	}
	uniquePhrase := "volumetric raymarched cloud shader prompt"
	if _, err := d.UpdateLinkEmbedWithArticle(ctx, linkItem.Links[0].ID, linkItem.Links[0].URL, "example.com", "Shader Tips", "short preview", "", "", uniquePhrase, uniquePhrase, "ready"); err != nil {
		t.Fatalf("UpdateLinkEmbedWithArticle: %v", err)
	}
	reloaded, err := d.GetItem(ctx, linkItem.ID)
	if err != nil {
		t.Fatalf("GetItem: %v", err)
	}
	if reloaded.Links[0].ArticleText != uniquePhrase {
		t.Fatalf("expected ArticleText hydrated as %q, got %q", uniquePhrase, reloaded.Links[0].ArticleText)
	}
	hits, err := d.Search(ctx, ParseSearchQuery("raymarched"))
	if err != nil || len(hits) != 1 || hits[0].ID != linkItem.ID {
		t.Fatalf("expected FTS5 hit for article_text term, got %d err=%v", len(hits), err)
	}
}

func TestTabDumpDedupePreservesPageIdentity(t *testing.T) {
	d := openTestDB(t)
	channel, err := d.GetChannel(t.Context(), "general")
	if err != nil {
		t.Fatal(err)
	}
	tabs := []TabDumpTabInput{
		{URL: "https://example.org/watch/?lang=en&v=one&utm_source=mail#top"},
		{URL: "http://www.example.org/watch?v=one&lang=en&gclid=track"},
		{URL: "https://example.org/watch?lang=en&v=two"},
		{URL: "https://example.org/?s=art"},
		{URL: "https://example.org/?s=print"},
		{URL: "https://example.org/#/project/1"},
		{URL: "https://example.org/#/project/2"},
		{URL: "https://mail.google.com/mail/u/0/#inbox"},
		{URL: "https://mail.google.com/mail/u/0/#sent"},
		{URL: "https://user:password@example.org/"},
	}
	result, err := d.CreateTabDump(t.Context(), CreateTabDumpInput{ChannelID: channel.ID, Tabs: tabs})
	if err != nil {
		t.Fatal(err)
	}
	if result.TabCount != 8 {
		t.Fatalf("retained %d tabs, want 8", result.TabCount)
	}
}
