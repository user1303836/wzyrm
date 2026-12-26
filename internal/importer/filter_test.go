package importer

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func boolPtr(v bool) *bool { return &v }

func TestFilterSpecInclusiveDateRange(t *testing.T) {
	t0 := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	msg := NormalizedMessage{ID: "1", Timestamp: t0}

	cases := []struct {
		name string
		f    FilterSpec
		want bool
	}{
		{"exact_after_inclusive", FilterSpec{AfterTS: "2026-03-01T12:00:00Z"}, true},
		{"exact_before_inclusive", FilterSpec{BeforeTS: "2026-03-01T12:00:00Z"}, true},
		{"after_excludes_earlier", FilterSpec{AfterTS: "2026-03-01T12:00:00.001Z"}, false},
		{"before_excludes_later", FilterSpec{BeforeTS: "2026-03-01T11:59:59.999Z"}, false},
		{"date_only_inclusive", FilterSpec{AfterTS: "2026-03-01", BeforeTS: "2026-03-01"}, true},
		{"date_only_out_of_range", FilterSpec{AfterTS: "2026-03-02"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.f.Matches(msg); got != tc.want {
				t.Fatalf("Matches() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestFilterSpecHasAnyAndAll(t *testing.T) {
	msgImgLink := NormalizedMessage{
		ID:      "1",
		Content: "check https://shadertoy.com/view/abc",
		Links:   []string{"https://shadertoy.com/view/abc"},
		Domains: []string{"shadertoy.com"},
		Attachments: []NormalizedAttachment{
			{ID: "a1", Filename: "caustics.png", ContentType: "image/png"},
		},
	}
	msgAudioSticker := NormalizedMessage{
		ID: "2",
		Attachments: []NormalizedAttachment{
			{ID: "a2", Filename: "loop.wav"},
		},
		Stickers: []NormalizedSticker{{ID: "s1", Name: "wave"}},
	}
	msgVideoEmbed := NormalizedMessage{
		ID: "3",
		Embeds: []NormalizedEmbed{
			{Type: "video", URL: "https://vimeo.com/123", VideoURL: "https://vimeo.com/123.mp4"},
		},
	}

	if !(FilterSpec{Has: []string{"link", "video"}, HasMatch: HasMatchAny}).Matches(msgImgLink) {
		t.Fatal("expected has:any [link,video] to match msgImgLink")
	}
	if (FilterSpec{Has: []string{"link", "video"}, HasMatch: HasMatchAll}).Matches(msgImgLink) {
		t.Fatal("expected has:all [link,video] NOT to match msgImgLink")
	}
	if !(FilterSpec{Has: []string{"link", "image", "file"}, HasMatch: HasMatchAll}).Matches(msgImgLink) {
		t.Fatal("expected has:all [link,image,file] to match msgImgLink")
	}
	if !(FilterSpec{Has: []string{"audio", "sticker"}, HasMatch: HasMatchAll}).Matches(msgAudioSticker) {
		t.Fatal("expected has:all [audio,sticker] to match msgAudioSticker")
	}
	if !(FilterSpec{Has: []string{"sound"}}).Matches(msgAudioSticker) {
		t.Fatal("expected sound alias for audio to match msgAudioSticker")
	}
	if !(FilterSpec{Has: []string{"video", "embed", "link"}, HasMatch: HasMatchAll}).Matches(msgVideoEmbed) {
		t.Fatal("expected has:all [video,embed,link] to match msgVideoEmbed")
	}
	if (FilterSpec{Has: []string{"file"}}).Matches(msgVideoEmbed) {
		t.Fatal("expected has:file NOT to match embed-only message")
	}
}

func TestFilterSpecPeoplePinnedKeywordDomains(t *testing.T) {
	msg := NormalizedMessage{
		ID:         "100",
		Author:     AuthorInfo{ID: "u1", Username: "alice", Bot: false},
		Content:    "Reference shader breakdown for Water Caustics on https://gist.github.com/alice/1",
		Pinned:     true,
		MentionIDs: []string{"u2", "u3"},
		Links:      []string{"https://gist.github.com/alice/1"},
		Domains:    []string{"gist.github.com"},
	}
	botMsg := NormalizedMessage{
		ID:     "101",
		Author: AuthorInfo{ID: "b1", Username: "MEE6", Bot: true},
	}

	if !(FilterSpec{Pinned: boolPtr(true)}).Matches(msg) {
		t.Fatal("pinned=true should match pinned message")
	}
	if (FilterSpec{Pinned: boolPtr(false)}).Matches(msg) {
		t.Fatal("pinned=false should not match pinned message")
	}
	if !(FilterSpec{AuthorIDs: []string{"u9", "u1"}}).Matches(msg) {
		t.Fatal("author_ids should match")
	}
	if !(FilterSpec{MentionIDs: []string{"u3"}}).Matches(msg) {
		t.Fatal("mention_ids should match")
	}
	if (FilterSpec{ExcludeBots: true}).Matches(botMsg) {
		t.Fatal("exclude_bots should filter bot message")
	}
	if !(FilterSpec{ExcludeBots: true}).Matches(msg) {
		t.Fatal("exclude_bots should allow human message")
	}
	if !(FilterSpec{Keyword: `"water caustics" SHADER`}).Matches(msg) {
		t.Fatal("quoted phrase + keyword should match case-insensitively")
	}
	if (FilterSpec{Keyword: `"caustics water"`}).Matches(msg) {
		t.Fatal("wrong phrase order must not match")
	}
	if !(FilterSpec{Domains: []string{"github.com"}}).Matches(msg) {
		t.Fatal("domain github.com should match subdomain gist.github.com")
	}
	if (FilterSpec{Domains: []string{"hub.com"}}).Matches(msg) {
		t.Fatal("partial suffix hub.com must NOT match gist.github.com")
	}
}

func TestSelectionSpecExcludeAndIncludeModes(t *testing.T) {
	m1 := NormalizedMessage{
		ID:      "1",
		Author:  AuthorInfo{ID: "u1"},
		Domains: []string{"media.tenor.com"},
	}
	m2 := NormalizedMessage{
		ID:      "2",
		Author:  AuthorInfo{ID: "u2"},
		Domains: []string{"shadertoy.com"},
	}
	m3 := NormalizedMessage{
		ID:      "3",
		Author:  AuthorInfo{ID: "u3"},
		Domains: []string{"example.com"},
	}

	excl := SelectionSpec{
		Mode:              SelectionModeExclude,
		IDs:               []string{"3"},
		ExcludedAuthorIDs: []string{"u2"},
		ExcludedDomains:   []string{"tenor.com"},
	}
	if excl.Matches(m1) {
		t.Fatal("m1 should be excluded by domain tenor.com")
	}
	if excl.Matches(m2) {
		t.Fatal("m2 should be excluded by author u2")
	}
	if excl.Matches(m3) {
		t.Fatal("m3 should be excluded by ID")
	}
	m4 := NormalizedMessage{ID: "4", Author: AuthorInfo{ID: "u4"}, Domains: []string{"wzyrm.com"}}
	if !excl.Matches(m4) {
		t.Fatal("m4 should be included in exclude mode")
	}

	incl := SelectionSpec{
		Mode:              SelectionModeInclude,
		IDs:               []string{"1", "2", "4"},
		ExcludedAuthorIDs: []string{"u2"},
		ExcludedDomains:   []string{"tenor.com"},
	}
	if incl.Matches(m1) {
		t.Fatal("m1 should be excluded by domain rule even in include mode")
	}
	if incl.Matches(m2) {
		t.Fatal("m2 should be excluded by author rule even in include mode")
	}
	if incl.Matches(m3) {
		t.Fatal("m3 is not in include IDs")
	}
	if !incl.Matches(m4) {
		t.Fatal("m4 should be matched in include mode")
	}
}

func TestFilterSpecInvertedDateRangeRejected(t *testing.T) {
	_, err := CompileFilter(FilterSpec{
		AfterTS:  "2026-04-01T00:00:00Z",
		BeforeTS: "2026-03-01T00:00:00Z",
	})
	if err == nil {
		t.Fatal("expected CompileFilter to reject inverted date range after_ts > before_ts")
	}
}

func TestCredentialsRedaction(t *testing.T) {
	creds := Credentials{
		Mode:         ModeAPIBot,
		Token:        "SUPER-SECRET-BOT-TOKEN",
		RefreshToken: "SUPER-SECRET-REFRESH-TOKEN",
		ArchivePath:  "/tmp/export.json",
	}
	b, err := json.Marshal(creds)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "SUPER-SECRET") {
		t.Fatalf("json.Marshal leaked secret token: %s", b)
	}
	for _, s := range []string{fmt.Sprintf("%v", creds), fmt.Sprintf("%+v", creds), fmt.Sprintf("%#v", creds)} {
		if strings.Contains(s, "SUPER-SECRET") {
			t.Fatalf("fmt leaked secret token: %s", s)
		}
	}
}

func TestFilterSearchableEmbedFieldsFooterAndPoll(t *testing.T) {
	msg := NormalizedMessage{
		ID: "e1",
		Embeds: []NormalizedEmbed{{
			Title:  "ENG-402",
			Footer: "Linear · Project Atlas",
			Fields: []EmbedField{{Name: "Assignee", Value: "Bob Smith", Inline: true}},
		}},
		Poll: &NormalizedPoll{
			Question: "Where should we go for team lunch?",
			Answers:  []NormalizedPollAnswer{{ID: 1, Text: "Ramen", Votes: 7}},
		},
	}
	for _, kw := range []string{"bob smith", "project atlas", "team lunch", "ramen"} {
		if !(FilterSpec{Keyword: kw}).Matches(msg) {
			t.Fatalf("expected keyword %q to match embed fields/footer/poll", kw)
		}
	}
}

func TestCompileSelectionPerformanceAndParity(t *testing.T) {
	ids := make([]string, 20000)
	for i := range ids {
		ids[i] = fmt.Sprintf("13456789012345%05d", i)
	}
	sel := SelectionSpec{
		Mode:              SelectionModeExclude,
		IDs:               ids,
		ExcludedAuthorIDs: []string{"bot1"},
		ExcludedDomains:   []string{"tenor.com"},
	}
	cs := CompileSelection(sel)
	if cs.Matches(NormalizedMessage{ID: ids[19999]}) {
		t.Fatal("expected excluded ID to not match")
	}
	if cs.Matches(NormalizedMessage{ID: "999", Author: AuthorInfo{ID: "bot1"}}) {
		t.Fatal("expected excluded author to not match")
	}
	if cs.Matches(NormalizedMessage{ID: "999", Domains: []string{"media.tenor.com"}}) {
		t.Fatal("expected excluded domain to not match")
	}
	if !cs.Matches(NormalizedMessage{ID: "999", Author: AuthorInfo{ID: "u1"}, Domains: []string{"wzyrm.com"}}) {
		t.Fatal("expected normal message to match")
	}
}
