package db

import (
	"slices"
	"testing"
)

func TestMarkdownExtraction(t *testing.T) {
	body := "# Heading #title\n> **#quoted**\n- [x] #task\n" +
		"` #inline https://inline.test ` `` #double `inner` ``\n" +
		"~~~sh\n#shell https://shell.test\n~~~\n" +
		"> ```py\n> #nested https://nested.test\n> ```\n" +
		"[link](https://example.test/foo_(bar)) #after #fff\n" +
		"````\n#code https://code.test\n```\n#unclosed"
	if tags := ParseInlineTags(body); !slices.Equal(tags, []string{"title", "quoted", "task", "after"}) {
		t.Errorf("tags = %q", tags)
	}
	if urls := ExtractURLs(body); !slices.Equal(urls, []string{"https://example.test/foo_(bar)"}) {
		t.Errorf("links = %q", urls)
	}
}

func TestMarkdownEditKeepsCodeSearchable(t *testing.T) {
	ctx := t.Context()
	d := openTestDB(t)
	ch, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}
	item, _, err := d.CreateItem(ctx, CreateItemInput{ChannelID: ch.ID, Body: "**https://example.test/read** #past"})
	if err != nil || len(item.Links) != 1 || item.Links[0].URL != "https://example.test/read" {
		t.Fatalf("unexpected preview: %+v %v", item, err)
	}
	body := ">>> # Heading #today\n```py\n#past https://example.test/read\nprint('longneedle')\n```"
	updated, _, err := d.UpdateItem(ctx, item.ID, UpdateItemInput{Body: &body}, "me")
	if err != nil || len(updated.Links) != 0 || updated.Body != body {
		t.Fatalf("unexpected edit: %+v %v", updated, err)
	}
	for query, want := range map[string]int{"tag:today": 1, "tag:past": 0, "longneedle": 1, "domain:example.test": 0} {
		if hits, err := d.Search(ctx, ParseSearchQuery(query)); err != nil || len(hits) != want {
			t.Errorf("%s: got %d, want %d, %v", query, len(hits), want, err)
		}
	}
}

func TestMarkdownProseBoundaries(t *testing.T) {
	for _, tc := range []struct {
		body string
		want []string
	}{
		{"_#piano_ __#synth__ and #drum_loop #trailing_", []string{"piano", "synth", "drum_loop", "trailing_"}},
		{"```#inside``` #after\n#next", []string{"after", "next"}},
		{"> ```py\n> #inside\n#after", []string{"after"}},
		{">>> > ~~~go\n> #inside\n> ~~~\n#after", []string{"after"}},
		{"~~~go\n>>> ~~~\n#inside\n~~~\n#after", []string{"after"}},
		{"```py\r\n#inside\r\n```\r\n#after", []string{"after"}},
		{"text #after `#inside` and ```#alsoInside```", []string{"after"}},
		{
			"```md\n# Heading\n\n```\n#bare1 https://bare.test\n```\n\n#between\n\n```json\n{\"k\":\"#json\"}\n```\n\n#stillInside\n```\n\n#after",
			[]string{"after"},
		},
		{
			"```md\n# One\n```\n\n#middle\n\n```\n#second\n```",
			[]string{"middle"},
		},
		{
			"```md\nUse:\n```json\n{}\n```\n#after",
			[]string{"after"},
		},
		{
			"> ```md\n> # Quoted\n>\n> ```\n> #inner\n> ```\n>\n> #stillQuoted\n> ```\n#after",
			[]string{"after"},
		},
	} {
		if got := ParseInlineTags(tc.body); !slices.Equal(got, tc.want) {
			t.Errorf("%q: got %q, want %q", tc.body, got, tc.want)
		}
	}
}

func TestNestedMarkdownFenceURLs(t *testing.T) {
	body := "```md\n# Skill\n\n```\nhttps://inner-bare.example/a\n```\n\nSee https://middle-inside.example/b\n\n```json\n{\"url\": \"https://inner-json.example/c\"}\n```\n\nEnd.\n```\n\nhttps://outside.example/ok"
	if urls := ExtractURLs(body); !slices.Equal(urls, []string{"https://outside.example/ok"}) {
		t.Fatalf("ExtractURLs = %q, want only outside URL", urls)
	}
	if tags := ParseInlineTags(body); len(tags) != 0 {
		t.Fatalf("ParseInlineTags = %q, want none", tags)
	}
}
