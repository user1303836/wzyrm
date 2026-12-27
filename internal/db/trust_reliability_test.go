package db

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/user1303836/wzyrm/internal/model"
)

func TestArchivePages(t *testing.T) {
	d := openTestDB(t)
	ctx := t.Context()
	ch, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for i := range 201 {
		in := CreateItemInput{ChannelID: ch.ID, Body: fmt.Sprintf("entry %03d", i)}
		if i == 0 {
			in.Attachments = []CreateAttachmentInput{{Kind: "audio", Filename: "oldest.wav"}}
		}
		if i%2 == 0 {
			in.Tags = []string{"even"}
		}
		item, _, err := d.CreateItem(ctx, in)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, item.ID)
	}
	for _, channel := range []string{"", ch.ID} {
		check := func(f ListItemsFilter, total, first, last, stride int, older, newer bool) {
			t.Helper()
			f.ChannelID = channel
			f.Limit = 5
			p, err := d.ListItemsPage(ctx, f)
			if err != nil || p.TotalCount != total || p.ArchiveCount != 201 || p.HasOlder != older || p.HasNewer != newer || len(p.Items) != (first-last)/stride+1 {
				t.Fatalf("filter %+v, page %+v, err %v", f, p, err)
			}
			for i, it := range p.Items {
				if it.ID != ids[first-i*stride] {
					t.Fatalf("unexpected item %s, want %d", it.Body, first-i*stride)
				}
			}
		}
		check(ListItemsFilter{Type: "audio"}, 1, 0, 0, 1, false, false)
		check(ListItemsFilter{Type: "note"}, 200, 200, 196, 1, true, false)
		check(ListItemsFilter{}, 201, 200, 196, 1, true, false)
		check(ListItemsFilter{BeforeID: ids[196]}, 201, 195, 191, 1, true, true)
		check(ListItemsFilter{AfterID: ids[193]}, 201, 198, 194, 1, true, true)
		check(ListItemsFilter{BeforeID: ids[3]}, 201, 2, 0, 1, false, true)
		check(ListItemsFilter{AfterID: ids[199]}, 201, 200, 200, 1, true, false)
		check(ListItemsFilter{AroundID: ids[86]}, 201, 88, 84, 1, true, true)
		check(ListItemsFilter{AroundID: ids[0]}, 201, 4, 0, 1, false, true)
		check(ListItemsFilter{AroundID: ids[200]}, 201, 200, 196, 1, true, false)
		check(ListItemsFilter{AroundID: ids[74], Tag: "even"}, 101, 78, 70, 2, true, true)
		check(ListItemsFilter{AfterID: ids[74], Tag: "even"}, 101, 84, 76, 2, true, true)
		if _, err := d.ListItemsPage(ctx, ListItemsFilter{ChannelID: channel, Type: "audio", AroundID: ids[180]}); !errors.Is(err, ErrNotFound) {
			t.Fatal(err)
		}
		if _, err := d.ListItemsPage(ctx, ListItemsFilter{ChannelID: channel, BeforeID: ids[10], AfterID: ids[1]}); !errors.Is(err, ErrInvalidInput) {
			t.Fatal(err)
		}
	}
	q := ParseSearchQuery("entry #even")
	q.Limit, q.Offset, q.NewestFirst = 5, 100, true
	if page, n, err := d.SearchPage(ctx, q); err != nil || n != 101 || len(page) != 1 || page[0].ID != ids[0] {
		t.Fatalf("saved search last page: %v, total %d, %v", page, n, err)
	}
	q.OldestFirst, q.NewestFirst = true, false
	if page, n, err := d.SearchPage(ctx, q); err != nil || n != 101 || len(page) != 1 || page[0].ID != ids[200] {
		t.Fatalf("oldest-first saved search: %v, total %d, %v", page, n, err)
	}
	pin := true
	basePinnedAt := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for step, i := range []int{10, 2, 150, 36} {
		if _, _, err := d.UpdateItem(ctx, ids[i], UpdateItemInput{Pinned: &pin}, "me"); err != nil {
			t.Fatal(err)
		}
		// Assign explicit distinct pinned_at timestamps so coarse OS clocks
		// (e.g. Windows) do not collapse consecutive writes into equal timestamps.
		stamp := formatSortableTime(basePinnedAt.Add(time.Duration(step) * time.Second))
		if _, err := d.sql.ExecContext(ctx, `UPDATE items SET pinned_at = ? WHERE id = ?`, stamp, ids[i]); err != nil {
			t.Fatal(err)
		}
	}
	p, err := d.ListItemsPage(ctx, ListItemsFilter{Lens: "pinned", BeforeID: ids[150], Limit: 2})
	if err != nil || len(p.Items) != 2 || p.Items[0].ID != ids[2] || p.Items[1].ID != ids[10] || p.HasOlder || !p.HasNewer {
		t.Fatal(p, err)
	}
}

func TestArchivePagesPinnedEqualTimestampTieBreak(t *testing.T) {
	d := openTestDB(t)
	ctx := t.Context()
	ch, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for i := range 5 {
		item, _, err := d.CreateItem(ctx, CreateItemInput{
			ChannelID: ch.ID,
			Body:      fmt.Sprintf("pinned tiebreak %d", i),
		})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, item.ID)
	}
	if !slices.IsSorted(ids) {
		t.Fatalf("expected monotonic item IDs, got %v", ids)
	}

	// Pin in non-ID order, then give items 1..4 the exact same pinned_at and item 0
	// a strictly newer pinned_at. Pinned archive order is pinned_at DESC, id DESC:
	// [ids[0], ids[4], ids[3], ids[2], ids[1]].
	pin := true
	for _, idx := range []int{2, 4, 1, 3, 0} {
		if _, _, err := d.UpdateItem(ctx, ids[idx], UpdateItemInput{Pinned: &pin}, "me"); err != nil {
			t.Fatal(err)
		}
	}
	tiedStamp := formatSortableTime(time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC))
	newerStamp := formatSortableTime(time.Date(2026, 1, 2, 12, 0, 1, 0, time.UTC))
	for _, idx := range []int{1, 2, 3, 4} {
		if _, err := d.sql.ExecContext(ctx, `UPDATE items SET pinned_at = ? WHERE id = ?`, tiedStamp, ids[idx]); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.sql.ExecContext(ctx, `UPDATE items SET pinned_at = ? WHERE id = ?`, newerStamp, ids[0]); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name         string
		filter       ListItemsFilter
		want         []string
		older, newer bool
	}{
		{
			name:   "first_page",
			filter: ListItemsFilter{Lens: "pinned", Limit: 2},
			want:   []string{ids[0], ids[4]},
			older:  true,
			newer:  false,
		},
		{
			name:   "before_tied_id",
			filter: ListItemsFilter{Lens: "pinned", BeforeID: ids[4], Limit: 2},
			want:   []string{ids[3], ids[2]},
			older:  true,
			newer:  true,
		},
		{
			name:   "before_tied_tail",
			filter: ListItemsFilter{Lens: "pinned", BeforeID: ids[2], Limit: 2},
			want:   []string{ids[1]},
			older:  false,
			newer:  true,
		},
		{
			name:   "after_tied_id",
			filter: ListItemsFilter{Lens: "pinned", AfterID: ids[2], Limit: 2},
			want:   []string{ids[4], ids[3]},
			older:  true,
			newer:  true,
		},
		{
			name:   "around_tied_id",
			filter: ListItemsFilter{Lens: "pinned", AroundID: ids[3], Limit: 3},
			want:   []string{ids[4], ids[3], ids[2]},
			older:  true,
			newer:  true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := d.ListItemsPage(ctx, tc.filter)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, it := range p.Items {
				got = append(got, it.ID)
			}
			if !slices.Equal(got, tc.want) || p.TotalCount != 5 || p.HasOlder != tc.older || p.HasNewer != tc.newer {
				t.Fatalf("%+v returned %v (older=%t newer=%t total=%d), want %v (older=%t newer=%t total=5)",
					tc.filter, got, p.HasOlder, p.HasNewer, p.TotalCount, tc.want, tc.older, tc.newer)
			}
		})
	}
}

func TestArchiveCursorsUseCaptureTimeThenID(t *testing.T) {
	d := openTestDB(t)
	ctx := t.Context()
	ch, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}
	// Imported and native saves can spell the same UTC instant differently.
	for n, stamp := range []string{
		"2025-01-01T00:00:00Z", "2023-01-01T00:00:00Z", "2024-01-01T00:00:00.000000001Z",
		"2023-01-01T00:00:00.000000000Z", "2022-01-01T00:00:00Z", "2024-01-01T00:00:00Z",
	} {
		_, err = d.sql.ExecContext(ctx, `INSERT INTO items(id,seq,channel_id,body,created_at,updated_at)
			VALUES(?,?,?,'history',?,?)`, fmt.Sprint(n), n+1, ch.ID, stamp, stamp)
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		filter       ListItemsFilter
		want         []string
		older, newer bool
	}{
		{ListItemsFilter{}, []string{"0", "2"}, true, false},
		{ListItemsFilter{BeforeID: "2"}, []string{"5", "3"}, true, true},
		{ListItemsFilter{BeforeID: "3"}, []string{"1", "4"}, false, true},
		{ListItemsFilter{AfterID: "1"}, []string{"5", "3"}, true, true},
		{ListItemsFilter{AfterID: "5"}, []string{"0", "2"}, true, false},
		{ListItemsFilter{AroundID: "3"}, []string{"5", "3"}, true, true},
		{ListItemsFilter{BeforeID: "4"}, []string{}, false, true},
		{ListItemsFilter{AfterID: "0"}, []string{}, true, false},
	} {
		f := tc.filter
		f.ChannelID, f.TopLevel, f.Limit = ch.ID, true, 2
		page, err := d.ListItemsPage(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, item := range page.Items {
			ids = append(ids, item.ID)
		}
		if !slices.Equal(ids, tc.want) || page.TotalCount != 6 || page.HasOlder != tc.older || page.HasNewer != tc.newer {
			t.Errorf("%+v returned %v, want %v, older=%t newer=%t total=%d", tc.filter, ids, tc.want, page.HasOlder, page.HasNewer, page.TotalCount)
		}
	}
	for _, oldest := range []bool{false, true} {
		query := ParseSearchQuery("in:#general")
		query.OldestFirst, query.NewestFirst = oldest, !oldest
		query.Offset, query.Limit = 2, 2
		want := []string{"5", "3"}
		if oldest {
			slices.Reverse(want)
		}
		rows, total, err := d.SearchPage(ctx, query)
		if err != nil || total != 6 || len(rows) != 2 || rows[0].ID != want[0] || rows[1].ID != want[1] {
			t.Errorf("saved search oldest=%t: %v %d %v", oldest, rows, total, err)
		}
	}
	if _, err = d.sql.ExecContext(ctx, `UPDATE items SET deleted_at=created_at WHERE id='2'`); err != nil {
		t.Fatal(err)
	}
	page, err := d.ListItemsPage(ctx, ListItemsFilter{BeforeID: "2", Limit: 1})
	if err != nil || len(page.Items) != 1 || page.Items[0].ID != "5" || !page.HasNewer || !page.HasOlder {
		t.Fatalf("lost the cursor when the boundary row was deleted: %v %v", page, err)
	}
	if _, err := d.ListItemsPage(ctx, ListItemsFilter{AfterID: "missing"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("an unknown cursor should not look like the end of history: %v", err)
	}
}

func TestTrustKeepMoveUndoAndRoute(t *testing.T) {
	d := openTestDB(t)
	ctx := t.Context()
	scratch, err := d.GetChannel(ctx, "_")
	if err != nil {
		t.Fatal(err)
	}
	general, err := d.GetChannel(ctx, "general")
	if err != nil || general.DefaultTTLSec != nil {
		t.Fatal(general, err)
	}
	th, _, err := d.CreateThread(ctx, scratch.ID, nil, "Drafts", "", "me")
	if err != nil {
		t.Fatal(err)
	}
	post, _, err := d.CreateItem(ctx, CreateItemInput{ChannelID: scratch.ID, ThreadID: &th.ID, Body: "A scratch note"})
	if err != nil || post.ExpiresAt == nil {
		t.Fatal(post, err)
	}
	move := UpdateItemInput{ChannelID: &general.ID, Scopes: []string{"items:write:_"}}
	if _, _, err := d.UpdateItem(ctx, post.ID, move, "me"); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	move.Scopes = []string{"items:write:general", "items:write:_"}
	moved, _, err := d.UpdateItem(ctx, post.ID, move, "me")
	if err != nil || moved.ExpiresAt != nil || moved.ThreadID != nil {
		t.Fatal(moved, err)
	}
	back, _, err := d.UpdateItem(ctx, post.ID, UpdateItemInput{ChannelID: &scratch.ID, ThreadID: &th.ID, ExpiresAt: post.ExpiresAt}, "me")
	if err != nil || back.ThreadID == nil || *back.ThreadID != th.ID || !post.ExpiresAt.Equal(*back.ExpiresAt) {
		t.Fatal(back, err)
	}
	kept, _, err := d.UpdateItem(ctx, post.ID, UpdateItemInput{ClearExpiry: true}, "me")
	if err != nil || kept.ExpiresAt != nil || kept.Pinned || kept.ChannelID != scratch.ID {
		t.Fatal(kept, err)
	}

	_, _, err = d.CreateRoutingRule(ctx, CreateRoutingRuleInput{Name: "Sketches", MatchContains: "sketch", ActionChannelSlug: "_", ActionAddTags: []string{"drawing", "inline", "manual"}}, "me")
	if err != nil {
		t.Fatal(err)
	}
	in := CreateItemInput{ChannelID: general.ID, Body: "sketch #inline", Tags: []string{"manual"}, Scopes: []string{"items:write:general"}}
	if _, _, err := d.CreateItem(ctx, in); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	in.Scopes = move.Scopes
	routed, _, err := d.CreateItem(ctx, in)
	if err != nil || routed.RoutingApplied == nil || routed.ExpiresAt == nil || routed.RoutingApplied.OriginalChannelSlug != "general" || !slices.Equal(routed.RoutingApplied.AddedTags, []string{"drawing"}) {
		t.Fatal(routed, err)
	}
	reverted, _, err := d.UpdateItem(ctx, routed.ID, UpdateItemInput{ChannelID: &general.ID, RemoveRuleTags: []string{"drawing", "inline", "manual"}}, "me")
	if err != nil || reverted.ExpiresAt != nil || len(reverted.Tags) != 2 || hasTag(reverted.Tags, "drawing") {
		t.Fatal(reverted, err)
	}
}

func TestTrustMigrationTrashAndIndex(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "existing.db")
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	post := recallPost(t, d, CreateItemInput{Body: "rememberthis", Attachments: []CreateAttachmentInput{
		{Kind: "image", Filename: "first.jpg"}, {Kind: "image", Filename: "second.jpg"}, {Kind: "audio", Filename: "nyxloop.wav", ExtractedText: "distantmelody"},
	}})
	att := post.Attachments[2]
	if _, err := d.sql.Exec("DROP INDEX idx_attachments_trash; DROP INDEX idx_attachments_live_kind; ALTER TABLE attachments DROP COLUMN deleted_at; ALTER TABLE shares DROP COLUMN include_body;"); err != nil {
		t.Fatal(err)
	}
	d.Close()
	d, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if _, _, err = d.ModifyAttachmentTags(ctx, att.ID, []string{"night"}, nil, "manual", "me"); err != nil {
		t.Fatal(err)
	}
	checkSearch := func(want int, queries ...string) {
		t.Helper()
		for _, q := range queries {
			if hits, err := d.Search(ctx, ParseSearchQuery(q)); err != nil || len(hits) != want {
				t.Fatalf("%s returned %d, want %d, err %v", q, len(hits), want, err)
			}
		}
	}
	queries := []string{"nyxloop", "distantmelody", "tag:night", "type:audio", "ext:wav"}
	checkSearch(1, queries...)
	if _, _, err = d.DeleteAttachment(ctx, att.ID, "me", "items:write:notes"); !errors.Is(err, ErrForbidden) {
		t.Fatal(err)
	}
	if _, _, err = d.DeleteAttachment(ctx, att.ID, "me", "items:write:general"); err != nil {
		t.Fatal(err)
	}
	checkSearch(0, queries...)
	checkSearch(1, "rememberthis", "first")
	if tags, err := d.ListTags(ctx); err != nil || len(tags) != 0 {
		t.Fatal(tags, err)
	}
	if _, err := d.GetAttachment(ctx, att.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if _, _, err := d.ModifyAttachmentTags(ctx, att.ID, []string{"late"}, nil, "manual", "me"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if _, err = d.SoftDeleteItem(ctx, post.ID, "me"); err != nil {
		t.Fatal(err)
	}
	checkSearch(0, "rememberthis")
	trash, total, err := d.ListTrash(ctx, nil, false)
	if err != nil || total != 2 || trash[0].Kind != "item" || trash[1].ID != att.ID || !trash[1].ParentDeleted {
		t.Fatal(trash, err)
	}
	if _, _, err = d.Restore(ctx, "attachment", att.ID, "me"); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	restored, ev, err := d.Restore(ctx, "item", post.ID, "me")
	if err != nil || ev.Type != "item.created" || len(restored.Attachments) != 2 {
		t.Fatal(restored, ev, err)
	}
	checkSearch(1, "rememberthis")
	checkSearch(0, queries...)
	restored, ev, err = d.Restore(ctx, "attachment", att.ID, "me")
	if err != nil || ev.Type != "item.updated" || len(restored.Attachments) != 3 || !hasTag(restored.Attachments[2].Tags, "night") {
		t.Fatal(restored, ev, err)
	}
	checkSearch(1, queries...)
	if _, err = d.PurgeTrash(ctx, "item", post.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}

	past := time.Now().Add(-time.Hour)
	expired := recallPost(t, d, CreateItemInput{Body: "yesterday", ExpiresAt: &past})
	if _, err = d.SweepExpired(ctx); err != nil {
		t.Fatal(err)
	}
	rescued, _, err := d.Restore(ctx, "item", expired.ID, "me")
	if err != nil || rescued.ExpiresAt != nil {
		t.Fatal(rescued, err)
	}
}

func TestPurgePreservesReplies(t *testing.T) {
	d := openTestDB(t)
	ctx := t.Context()
	parent := recallPost(t, d, CreateItemInput{Body: "root"})
	th, _, err := d.CreateThread(ctx, parent.ChannelID, &parent.ID, "Discussion", "", "me")
	if err != nil {
		t.Fatal(err)
	}
	reply := recallPost(t, d, CreateItemInput{Body: "stillhere", ThreadID: &th.ID})
	if _, err = d.SoftDeleteItem(ctx, parent.ID, "me"); err != nil {
		t.Fatal(err)
	}
	if _, err = d.PurgeTrash(ctx, "item", parent.ID); err != nil {
		t.Fatal(err)
	}
	hits, err := d.Search(ctx, model.SearchQuery{Text: "stillhere"})
	if err != nil || len(hits) != 1 || hits[0].ID != reply.ID {
		t.Fatal(hits, err)
	}
}
