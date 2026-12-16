package db

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/user1303836/wzyrm/internal/model"
)

func TestURLSearchMatchesPageAndKeepsVideoID(t *testing.T) {
	d := openTestDB(t)
	ctx := t.Context()
	post := recallPost(t, d, CreateItemInput{
		Body: "Envelope tips for the intro\nhttps://example.com/synth-guide",
		ArchivedLink: &model.LinkEmbed{
			URL: "https://short.example/video", CanonicalURL: "http://www.youtube.com/watch/?v=AbC&utm_medium=social&t=40",
		},
	})
	recallPost(t, d, CreateItemInput{Body: "https://youtube.com/watch?v=abc https://example.com/synth-guide-2"})
	for query, label := range map[string]string{
		"url:https://youtube.com/watch?utm_source=hn&v=AbC&fbclid=123":       "Same page",
		"url:https://short.example/video":                                    "Exact URL match",
		"url:http://WWW.example.com/synth-guide/?ref=story&gclid=1&s=2#part": "Same page",
	} {
		items, total, err := d.SearchPage(ctx, ParseSearchQuery(query))
		if err != nil || total != 1 || len(items) != 1 || items[0].ID != post.ID {
			t.Fatalf("%s got %+v, count %d, %v", query, items, total, err)
		}
		m := items[0].MatchContext
		if m == nil || m.Label != label || !strings.Contains(m.Snippet, "Envelope tips") {
			t.Errorf("%s missing page context: %+v", query, m)
		}
	}
}

func TestURLSearchKeepsTheRightNoteAndRelatedLinks(t *testing.T) {
	d := openTestDB(t)
	ctx := t.Context()
	raw := "https://example.com/wiki/Filter_(signal)"
	post := recallPost(t, d, CreateItemInput{
		Body:         raw + "\nSee also " + raw + "-design\n" + strings.Repeat("é", 512),
		ArchivedLink: &model.LinkEmbed{URL: "https://elsewhere.example/intro"},
	})
	items, err := d.Search(ctx, ParseSearchQuery("url:"+raw+"?utm_source=hn"))
	if err != nil || len(items) != 1 || items[0].ID != post.ID {
		t.Fatalf("body URL missing: %+v, %v", items, err)
	}
	m := items[0].MatchContext
	if m == nil || m.LinkID != "" || m.URL != raw || !strings.HasPrefix(m.Snippet, "See also "+raw+"-design") || len([]rune(m.Snippet)) > 113 {
		t.Fatalf("wrong URL context: %+v", m)
	}
}

func TestUsageRetainsEachAssetByLastUse(t *testing.T) {
	d := openTestDB(t)
	ctx := t.Context()
	post := recallPost(t, d, CreateItemInput{Body: "Session notes", Attachments: []CreateAttachmentInput{
		{Kind: "image", Filename: "cover.png"}, {Kind: "audio", Filename: "take.wav"},
	}})
	first, second := post.Attachments[0].ID, post.Attachments[1].ID
	now := time.Now().UTC()
	record := func(file, action string, age int) {
		t.Helper()
		err := d.RecordUsage(ctx, post.ID, model.AssetUsage{AttachmentID: file, Action: action,
			SourceDevice: "Studio", UsedAt: now.AddDate(0, 0, -age)})
		if err != nil {
			t.Fatal(err)
		}
	}
	record(first, "download", 12)
	record(second, "drag", 3)
	record(second, "copy", 9)
	record("", "copy", 5)
	items, err := d.ListUsage(ctx, ParseSearchQuery(""))
	if err != nil || len(items) != 3 {
		t.Fatalf("got %+v, %v", items, err)
	}
	for i, want := range []string{second, "", first} {
		got := items[i]
		if got.ID != post.ID || len(got.Attachments) != 2 || got.LastUsed == nil || got.LastUsed.AttachmentID != want ||
			got.LastUsed.SourceDevice != "Studio" || got.LastUsed.Action != []string{"drag", "copy", "download"}[i] ||
			(want != "" && (len(got.MatchedAttachmentIDs) != 1 || got.MatchedAttachmentIDs[0] != want)) {
			t.Errorf("usage %d: %+v", i, got)
		}
	}
}

func TestUsageBreaksTimestampTiesBeforePaging(t *testing.T) {
	d := openTestDB(t)
	ctx := t.Context()
	post := recallPost(t, d, CreateItemInput{Body: "Session"})
	stamp := formatSortableTime(time.Now())
	if _, err := d.sql.Exec(`INSERT INTO asset_usage (id, item_id, action, source_device, used_at) VALUES
		('b', ?1, 'drag', 'Studio', ?2), ('a', ?1, 'copy', 'Phone', ?2)`, post.ID, stamp); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ filter, action, device string }{
		{"used:true", "drag", "Studio"},
		{"used:copy", "copy", "Phone"},
	} {
		got, total, err := d.SearchPage(ctx, ParseSearchQuery(tc.filter))
		if err != nil || total != 1 || len(got) != 1 || got[0].LastUsed == nil ||
			got[0].LastUsed.Action != tc.action || got[0].LastUsed.SourceDevice != tc.device {
			t.Fatalf("%s: %+v, total %d, %v", tc.filter, got, total, err)
		}
	}
}

func TestUsageFiltersApplyToTheSameFileAndEvent(t *testing.T) {
	d := openTestDB(t)
	ctx := t.Context()
	post := recallPost(t, d, CreateItemInput{
		Body: "A synth idea #audio", Attachments: []CreateAttachmentInput{
			{Kind: "image", Filename: "cover.png"}, {Kind: "audio", Filename: "take.wav"},
		},
	})
	first, second := post.Attachments[0].ID, post.Attachments[1].ID
	for _, event := range []model.AssetUsage{
		{Action: "copy", AttachmentID: first, UsedAt: time.Now().Add(-12 * 24 * time.Hour)},
		{Action: "drag", AttachmentID: second, UsedAt: time.Now().Add(-72 * time.Hour)},
		{Action: "download", AttachmentID: second},
	} {
		if err := d.RecordUsage(ctx, post.ID, event); err != nil {
			t.Fatal(err)
		}
	}
	recallPost(t, d, CreateItemInput{Body: "A second synth #audio"})
	for _, tc := range []struct {
		query, file, action string
	}{
		{"used:true", second, "download"},
		{"used:7d type:audio", second, "download"},
		{"used:drag #audio", second, "drag"},
		{"action:drag used:7d synth ext:wav in:#general", second, "drag"},
		{"used:30d type:image", first, "copy"},
		{"used:7d type:image", "", ""},
		{"used:drag cover", "", ""},
		{"used:30d synth cover", first, "copy"},
		{"used:7d action:copy", "", ""},
		{"used:drag ext:png", "", ""},
		{"used:7d in:#notes", "", ""},
	} {
		got, n, err := d.SearchPage(ctx, ParseSearchQuery(tc.query))
		if err != nil || n != len(got) || (tc.file == "" && n != 0) || (tc.file != "" && (n != 1 ||
			got[0].LastUsed == nil || got[0].LastUsed.Action != tc.action || got[0].LastUsed.AttachmentID != tc.file ||
			len(got[0].MatchedAttachmentIDs) == 0 || got[0].MatchedAttachmentIDs[0] != tc.file)) {
			t.Errorf("%q got %d, %+v, %v", tc.query, n, got, err)
		}
	}
	if q := ParseSearchQuery(`used:maybe action:light "used:drag"`); q.Usage != nil || q.Text != `used:maybe action:light "used:drag"` {
		t.Errorf("lost literal search terms: %+v", q)
	}
}

func TestUsageWordsAndPaginationFollowTheMatchingFile(t *testing.T) {
	d := openTestDB(t)
	ctx := t.Context()
	post := recallPost(t, d, CreateItemInput{Body: "Session notes", Attachments: []CreateAttachmentInput{
		{Kind: "image", Filename: "cover.png"}, {Kind: "audio", Filename: "take.wav"},
	}})
	file := post.Attachments[1].ID
	other := recallPost(t, d, CreateItemInput{Body: "Session take"})
	for n, target := range [][2]string{{post.ID, file}, {other.ID, ""}, {post.ID, post.Attachments[0].ID}, {post.ID, ""}} {
		if err := d.RecordUsage(ctx, target[0], model.AssetUsage{
			Action: "copy", AttachmentID: target[1], UsedAt: time.Now().Add(time.Duration(n-5) * time.Hour),
		}); err != nil {
			t.Fatal(err)
		}
	}
	q := ParseSearchQuery("used:true Session take")
	q.Limit = 1
	for i, want := range []string{other.ID, post.ID} {
		q.Offset = i
		got, total, err := d.SearchPage(ctx, q)
		if err != nil || total != 2 || len(got) != 1 || got[0].ID != want || got[0].LastUsed == nil ||
			(i == 1 && got[0].LastUsed.AttachmentID != file) {
			t.Fatalf("offset %d: total %d, got %+v, %v", i, total, got, err)
		}
	}
	q.Limit, q.Offset = 50, 0
	uses, err := d.ListUsage(ctx, q)
	if err != nil || len(uses) != 2 || uses[0].ID != other.ID || uses[1].LastUsed == nil || uses[1].LastUsed.AttachmentID != file {
		t.Fatalf("wrong usage targets: %+v, %v", uses, err)
	}
}

func TestUsageAndPagesSurviveMigrationAndSnapshotRestore(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "hub.db")
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if d != nil {
			d.Close()
		}
	}()
	post := recallPost(t, d, CreateItemInput{Body: "Old https://example.com/legacy?utm_source=email"})
	if _, err := d.sql.Exec("DROP TABLE asset_usage; DROP TABLE item_urls; UPDATE meta SET value='5' WHERE key='schema_version'"); err != nil {
		t.Fatal(err)
	}
	legacy := filepath.Join(t.TempDir(), "legacy.db")
	if err := d.VacuumInto(ctx, legacy); err != nil {
		t.Fatal(err)
	}
	d.Close()
	d, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	check := func(query string, want int) {
		t.Helper()
		hits, err := d.Search(ctx, ParseSearchQuery(query))
		if err != nil || len(hits) != want || want > 0 && hits[0].ID != post.ID {
			t.Fatalf("%s: %+v %v", query, hits, err)
		}
	}
	check("url:https://example.com/legacy", 1)
	if err := d.RecordUsage(ctx, post.ID, model.AssetUsage{Action: "copy"}); err != nil {
		t.Fatal(err)
	}
	next := "Updated https://example.com/new"
	if _, _, err := d.UpdateItem(ctx, post.ID, UpdateItemInput{Body: &next}, "test"); err != nil {
		t.Fatal(err)
	}
	check("url:https://example.com/legacy", 0)
	check("used:true url:https://www.example.com/new", 1)
	snap := filepath.Join(t.TempDir(), "after.db")
	if err := d.VacuumInto(ctx, snap); err != nil {
		t.Fatal(err)
	}
	if _, err := d.SoftDeleteItem(ctx, post.ID, "test"); err != nil {
		t.Fatal(err)
	}
	check("used:true", 0)
	if err := d.RecordUsage(ctx, post.ID, model.AssetUsage{Action: "drag"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("recorded on deleted post: %v", err)
	}
	if _, err := d.RestoreFromSnapshot(ctx, legacy, ""); err != nil {
		t.Fatal(err)
	}
	check("url:https://example.com/legacy", 1)
	check("used:true", 0)
	if _, err := d.RestoreFromSnapshot(ctx, snap, ""); err != nil {
		t.Fatal(err)
	}
	check("url:https://example.com/legacy", 0)
	check("action:copy url:http://example.com/new/", 1)
}

func TestUsageRetentionOrderingAndRetries(t *testing.T) {
	d := openTestDB(t)
	ctx := t.Context()
	post := recallPost(t, d, CreateItemInput{Body: "Session notes"})
	now := time.Now().UTC().Truncate(time.Second)
	record := func(action string, at time.Time) {
		t.Helper()
		if err := d.RecordUsage(ctx, post.ID, model.AssetUsage{Action: action, UsedAt: at}); err != nil {
			t.Fatal(err)
		}
	}
	check := func(query string, n int) {
		t.Helper()
		uses, err := d.ListUsage(ctx, ParseSearchQuery(query))
		if err != nil || len(uses) != n {
			t.Fatalf("%s expected %d, got %v %v", query, n, uses, err)
		}
	}
	record("share", now.AddDate(0, 0, -91))
	check("action:share", 0)
	record("open_with", now.AddDate(0, 0, -88))
	for i := 1; i < UsageLimit; i++ {
		record("drag", now.Add(-time.Duration(i)*time.Second))
	}
	record("drag", now.Add(-time.Second))
	check("action:open_with", 1)
	record("copy", now)
	check("action:open_with", 0)
	record("download", now.Add(time.Millisecond))
	uses, err := d.ListUsage(ctx, ParseSearchQuery(""))
	if err != nil || len(uses) != 1 || uses[0].LastUsed == nil || uses[0].LastUsed.Action != "download" {
		t.Fatal(uses, err)
	}
}
