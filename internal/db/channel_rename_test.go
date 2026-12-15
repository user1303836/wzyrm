package db

import (
	"slices"
	"testing"
)

func TestRenameChannelUpdatesOnlyChannelReferences(t *testing.T) {
	ctx := t.Context()
	d := openTestDB(t)
	for _, input := range []CreateRoutingRuleInput{
		{Name: "to notes", MatchChannel: "general", ActionChannelSlug: "#notes"},
		{Name: "from notes", MatchChannel: "other, #NOTES, notes-extra", MatchContains: "notes", ActionChannelSlug: "audio", Priority: 1},
	} {
		if _, _, err := d.CreateRoutingRule(ctx, input, "me"); err != nil {
			t.Fatal(err)
		}
	}
	query := `in:#notes,notes-extra  CHANNEL:"other, #NOTES" tag:notes #notes "in:#notes" notes`
	if _, _, err := d.CreateSavedView(ctx, CreateSavedViewInput{Name: "notes", Query: query}, "me"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.UpdateUserPrefs(ctx, map[string]any{"last_channel": "notes", "label": "notes"}, "me"); err != nil {
		t.Fatal(err)
	}
	token, _, err := d.CreateAPIToken(ctx, "agent", []string{"items:write:notes", "items:write:notes-extra", "channels:read", "items:read:notes", "channels:read:notes"}, "me")
	if err != nil {
		t.Fatal(err)
	}

	name := "random-files"
	ch, _, err := d.UpdateChannel(ctx, "notes", UpdateChannelInput{Name: &name}, "me")
	if err != nil {
		t.Fatal(err)
	}
	rules, err := d.ListRoutingRules(ctx)
	if err != nil || len(rules) != 2 || rules[0].ActionChannelSlug != name || rules[0].Name != "to notes" ||
		rules[1].MatchChannel != "other, #random-files, notes-extra" || rules[1].MatchContains != "notes" {
		t.Errorf("routing rules = %+v, %v", rules, err)
	}
	wantQuery := `in:#random-files,notes-extra  CHANNEL:"other, #random-files" tag:notes #notes "in:#notes" notes`
	if views, err := d.ListSavedViews(ctx); err != nil || len(views) != 1 || views[0].Name != "notes" || views[0].Query != wantQuery {
		t.Errorf("saved views = %+v, %v", views, err)
	}
	if prefs, err := d.GetUserPrefs(ctx); err != nil || prefs["last_channel"] != name || prefs["label"] != "notes" {
		t.Errorf("prefs = %v, %v", prefs, err)
	}
	wantScopes := []string{"items:write:random-files", "items:write:notes-extra", "channels:read", "items:read:random-files", "channels:read:random-files"}
	if tok, err := d.AuthenticateToken(ctx, token); err != nil || !slices.Equal(tok.Scopes, wantScopes) {
		t.Errorf("scopes = %+v, %v", tok, err)
	}

	general, _, err := d.ResolveChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}
	post, _, err := d.CreateItem(ctx, CreateItemInput{ChannelID: general, Body: "routed"})
	if err != nil || post.ChannelID != ch.ID || post.ChannelSlug != name {
		t.Fatalf("route into renamed channel: %+v, %v", post, err)
	}
	other, _, err := d.CreateItem(ctx, CreateItemInput{ChannelID: ch.ID, Body: "notes"})
	if err != nil || other.ChannelSlug != "audio" {
		t.Fatalf("route out of renamed channel: %+v, %v", other, err)
	}
	if hits, err := d.Search(ctx, ParseSearchQuery("in:#random-files")); err != nil || len(hits) != 1 || hits[0].ID != post.ID {
		t.Fatalf("new search scope: %+v, %v", hits, err)
	}
	if hits, err := d.Search(ctx, ParseSearchQuery("in:#notes")); err != nil || len(hits) != 0 {
		t.Fatalf("old search scope: %+v, %v", hits, err)
	}
}
