package db

import (
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/user1303836/wzyrm/internal/model"
)

func assertForeignKeysClean(t *testing.T, d *DB) {
	t.Helper()
	rows, err := d.sql.QueryContext(t.Context(), `PRAGMA foreign_key_check`)
	if err != nil {
		t.Fatalf("PRAGMA foreign_key_check: %v", err)
	}
	defer rows.Close()
	if rows.Next() {
		var tbl, parent string
		var rowid sql.NullInt64
		var fk int
		_ = rows.Scan(&tbl, &rowid, &parent, &fk)
		t.Fatalf("foreign key violation: table=%s rowid=%v parent=%s fk=%d", tbl, rowid, parent, fk)
	}
}

func TestMergeChannelsNewNameInterleavedOrderAndSync(t *testing.T) {
	ctx := t.Context()
	d := openTestDB(t)

	chA, _, err := d.CreateChannel(ctx, CreateChannelInput{Name: "alpha", Icon: "🅰"}, "me")
	if err != nil {
		t.Fatal(err)
	}
	chB, _, err := d.CreateChannel(ctx, CreateChannelInput{Name: "beta", Icon: "🅱"}, "me")
	if err != nil {
		t.Fatal(err)
	}
	chC, _, err := d.CreateChannel(ctx, CreateChannelInput{Name: "gamma"}, "me")
	if err != nil {
		t.Fatal(err)
	}

	// Interleave posts across A, B, C (including tight/same-millisecond writes).
	channels := []*model.Channel{chA, chB, chC, chA, chB, chC, chB, chA}
	createdIDs := make([]string, 0, len(channels))
	createdAtByID := make(map[string]time.Time, len(channels))
	for i, ch := range channels {
		it, _, err := d.CreateItem(ctx, CreateItemInput{
			ChannelID: ch.ID,
			Body:      "msg-" + ch.Slug + "-" + string(rune('0'+i)),
			Pinned:    i == 1 || i == 5,
		})
		if err != nil {
			t.Fatal(err)
		}
		createdIDs = append(createdIDs, it.ID)
		createdAtByID[it.ID] = it.CreatedAt
	}

	seqBefore, err := d.LatestSeq(ctx)
	if err != nil {
		t.Fatal(err)
	}

	res, evs, downgraded, err := d.MergeChannels(ctx, MergeChannelsInput{
		SourceChannelIDs: []string{chA.ID, chB.ID, chC.ID},
		Name:             "Combined Stream",
	}, "me")
	if err != nil {
		t.Fatalf("MergeChannels: %v", err)
	}
	if len(downgraded) != 0 {
		t.Fatalf("unexpected downgraded tokens: %v", downgraded)
	}
	if res.ReusedTargetID {
		t.Fatalf("expected brand-new target ID, got reused")
	}
	if res.TargetChannel.Slug != "combined-stream" || res.TargetChannel.Name != "Combined Stream" {
		t.Fatalf("unexpected target channel: %+v", res.TargetChannel)
	}
	if res.TargetChannel.Icon != "🅰" {
		t.Fatalf("expected icon inherited from first source, got %q", res.TargetChannel.Icon)
	}
	if res.TargetChannel.ItemCount != len(createdIDs) || res.TargetChannel.PinnedCount != 2 {
		t.Fatalf("unexpected target counts: items=%d pinned=%d", res.TargetChannel.ItemCount, res.TargetChannel.PinnedCount)
	}
	if len(res.RemovedChannelIDs) != 3 {
		t.Fatalf("expected 3 removed IDs, got %v", res.RemovedChannelIDs)
	}
	if len(evs) == 0 || evs[0].Type != "channel.merged" || evs[0].ChannelID != "" {
		t.Fatalf("unexpected merge event: %+v", evs)
	}
	assertForeignKeysClean(t, d)

	// Verify exact reverse-chronological ULID ordering and pagination cursors.
	page1, err := d.ListItemsPage(ctx, ListItemsFilter{ChannelID: res.TargetChannel.ID, TopLevel: true, Limit: 3})
	if err != nil {
		t.Fatal(err)
	}
	if page1.TotalCount != len(createdIDs) || !page1.HasOlder || page1.HasNewer || len(page1.Items) != 3 {
		t.Fatalf("page1 metadata wrong: %+v", page1)
	}
	var allMerged []model.Item
	allMerged = append(allMerged, page1.Items...)
	cursor := page1.Items[len(page1.Items)-1].ID
	for {
		next, err := d.ListItemsPage(ctx, ListItemsFilter{ChannelID: res.TargetChannel.ID, TopLevel: true, BeforeID: cursor, Limit: 3})
		if err != nil {
			t.Fatal(err)
		}
		allMerged = append(allMerged, next.Items...)
		if !next.HasOlder || len(next.Items) == 0 {
			break
		}
		cursor = next.Items[len(next.Items)-1].ID
	}
	if len(allMerged) != len(createdIDs) {
		t.Fatalf("expected %d paginated items, got %d", len(createdIDs), len(allMerged))
	}
	// ListItemsPage returns newest-first (i.id DESC).
	expectedDesc := slices.Clone(createdIDs)
	slices.Reverse(expectedDesc)
	for i, it := range allMerged {
		if it.ID != expectedDesc[i] {
			t.Fatalf("order mismatch at %d: got %s, want %s", i, it.ID, expectedDesc[i])
		}
		if !it.CreatedAt.Equal(createdAtByID[it.ID]) {
			t.Fatalf("created_at mutated for %s", it.ID)
		}
		if it.ChannelID != res.TargetChannel.ID || it.ChannelSlug != "combined-stream" {
			t.Fatalf("item channel mismatch: %+v", it)
		}
	}

	// Verify around-time ordering preserves exact chronological tie-breaking.
	around, err := d.ListItemsAround(ctx, createdIDs[4], 3600, 20)
	if err != nil {
		t.Fatal(err)
	}
	if around.Anchor.ID != createdIDs[4] || len(around.Items) != len(createdIDs) {
		t.Fatalf("around mismatch: anchor=%s count=%d", around.Anchor.ID, len(around.Items))
	}
	for i, it := range around.Items {
		if it.ID != createdIDs[i] {
			t.Fatalf("around chronological mismatch at %d: got %s want %s", i, it.ID, createdIDs[i])
		}
	}

	// Verify /api/v1/sync incremental feed returns all moved live items with new channel_id.
	synced, deletedIDs, latestSeq, err := d.ListItemsSince(ctx, seqBefore, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(deletedIDs) != 0 || len(synced) != len(createdIDs) || latestSeq != res.Seq {
		t.Fatalf("ListItemsSince: items=%d deleted=%d latest=%d want seq=%d", len(synced), len(deletedIDs), latestSeq, res.Seq)
	}
	for _, it := range synced {
		if it.ChannelID != res.TargetChannel.ID {
			t.Fatalf("synced item %s has channel %s, want %s", it.ID, it.ChannelID, res.TargetChannel.ID)
		}
	}
}

func TestMergeChannelsKeepSourceNameReusesID(t *testing.T) {
	ctx := t.Context()
	d := openTestDB(t)

	misc, err := d.GetChannel(ctx, "misc")
	if err != nil {
		t.Fatal(err)
	}
	notes, err := d.GetChannel(ctx, "notes")
	if err != nil {
		t.Fatal(err)
	}
	it1, _, err := d.CreateItem(ctx, CreateItemInput{ChannelID: misc.ID, Body: "in misc"})
	if err != nil {
		t.Fatal(err)
	}
	it2, _, err := d.CreateItem(ctx, CreateItemInput{ChannelID: notes.ID, Body: "in notes"})
	if err != nil {
		t.Fatal(err)
	}

	res, _, _, err := d.MergeChannels(ctx, MergeChannelsInput{
		SourceChannelIDs: []string{notes.ID, misc.ID},
		Name:             "Misc",
	}, "me")
	if err != nil {
		t.Fatal(err)
	}
	if !res.ReusedTargetID || res.TargetChannel.ID != misc.ID {
		t.Fatalf("expected kept misc ID %s, got %+v (reused=%v)", misc.ID, res.TargetChannel, res.ReusedTargetID)
	}
	if res.TargetChannel.Name != "Misc" || res.TargetChannel.Slug != "misc" {
		t.Fatalf("display name not updated on kept source: %+v", res.TargetChannel)
	}
	if !slices.Equal(res.RemovedChannelIDs, []string{notes.ID}) {
		t.Fatalf("removed = %v, want [%s]", res.RemovedChannelIDs, notes.ID)
	}
	for _, id := range []string{it1.ID, it2.ID} {
		it, err := d.GetItem(ctx, id)
		if err != nil || it.ChannelID != misc.ID || it.ChannelSlug != "misc" {
			t.Fatalf("item %s = %+v, %v", id, it, err)
		}
	}
	assertForeignKeysClean(t, d)
}

func TestMergeChannelsThreadsAndSoftDeletedTrashRestore(t *testing.T) {
	ctx := t.Context()
	d := openTestDB(t)

	chA, _, _ := d.CreateChannel(ctx, CreateChannelInput{Name: "alpha"}, "me")
	chB, _, _ := d.CreateChannel(ctx, CreateChannelInput{Name: "beta"}, "me")

	// Colliding standalone thread titles across A and B, plus an archived thread.
	stA, _, err := d.CreateThread(ctx, chA.ID, nil, "Shared Topic", "", "me")
	if err != nil {
		t.Fatal(err)
	}
	stB, _, err := d.CreateThread(ctx, chB.ID, nil, "Shared Topic", "", "me")
	if err != nil {
		t.Fatal(err)
	}
	stArchived, _, err := d.CreateThread(ctx, chA.ID, nil, "Old Archive", "", "me")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.sql.ExecContext(ctx, `UPDATE threads SET archived = 1 WHERE id = ?`, stArchived.ID); err != nil {
		t.Fatal(err)
	}
	stItemA, _, _ := d.CreateItem(ctx, CreateItemInput{ChannelID: chA.ID, ThreadID: &stA.ID, Body: "standalone reply A"})
	stItemB, _, _ := d.CreateItem(ctx, CreateItemInput{ChannelID: chB.ID, ThreadID: &stB.ID, Body: "standalone reply B"})

	// Pinned reply-thread root with both live and soft-deleted replies.
	rootA, _, _ := d.CreateItem(ctx, CreateItemInput{ChannelID: chA.ID, Body: "pinned root A", Pinned: true})
	rtA, _, err := d.CreateThread(ctx, chA.ID, &rootA.ID, "Discussion", "", "me")
	if err != nil {
		t.Fatal(err)
	}
	liveReply, _, _ := d.CreateItem(ctx, CreateItemInput{ChannelID: chA.ID, ThreadID: &rtA.ID, Body: "live reply"})
	deletedReply, _, _ := d.CreateItem(ctx, CreateItemInput{ChannelID: chA.ID, ThreadID: &rtA.ID, Body: "deleted reply"})
	if _, err := d.SoftDeleteItem(ctx, deletedReply.ID, "me"); err != nil {
		t.Fatal(err)
	}

	// Soft-deleted top-level item with attachment in chB.
	deletedTop, _, _ := d.CreateItem(ctx, CreateItemInput{
		ChannelID: chB.ID,
		Body:      "deleted top item",
		Attachments: []CreateAttachmentInput{{
			Kind: "file", Filename: "gone.txt", BlobHash: strings.Repeat("a", 64), SizeBytes: 4,
		}},
	})
	if _, err := d.SoftDeleteItem(ctx, deletedTop.ID, "me"); err != nil {
		t.Fatal(err)
	}

	// Soft-deleted thread root with a live reply.
	deletedRoot, _, _ := d.CreateItem(ctx, CreateItemInput{ChannelID: chB.ID, Body: "soon deleted root"})
	rtB, _, _ := d.CreateThread(ctx, chB.ID, &deletedRoot.ID, "Root Deleted", "", "me")
	orphanLiveReply, _, _ := d.CreateItem(ctx, CreateItemInput{ChannelID: chB.ID, ThreadID: &rtB.ID, Body: "surviving reply"})
	if _, err := d.SoftDeleteItem(ctx, deletedRoot.ID, "me"); err != nil {
		t.Fatal(err)
	}

	// Arena metadata `arena_channel_slug` must NOT be rewritten.
	arenaItem, _, _ := d.CreateItem(ctx, CreateItemInput{
		ChannelID: chA.ID,
		ActorID:   "system:arena",
		Body:      "arena block",
		Metadata: map[string]any{
			"arena_parent_id":    rootA.ID,
			"arena_channel_slug": "alpha",
			"arena_block_type":   "Text",
			"arena_block_id":     42,
		},
	})

	// Tab dump in chB.
	td, err := d.CreateTabDump(ctx, CreateTabDumpInput{
		ChannelID: chB.ID,
		Title:     "Morning Tabs",
		ActorID:   "me",
		Tabs:      []TabDumpTabInput{{URL: "https://example.com/a", Title: "A"}},
	})
	if err != nil {
		t.Fatal(err)
	}

	res, _, _, err := d.MergeChannels(ctx, MergeChannelsInput{
		SourceChannelIDs: []string{chA.ID, chB.ID},
		Name:             "merged",
	}, "me")
	if err != nil {
		t.Fatal(err)
	}
	targetID := res.TargetChannel.ID
	assertForeignKeysClean(t, d)

	if res.Counts.DeletedItems != 3 {
		t.Fatalf("expected 3 deleted items in counts, got %d", res.Counts.DeletedItems)
	}
	if res.Counts.ArchivedThreads != 1 {
		t.Fatalf("expected 1 archived thread in counts, got %d", res.Counts.ArchivedThreads)
	}
	if len(res.TargetChannel.Threads) != 2 {
		t.Fatalf("expected 2 non-archived standalone threads on target, got %+v", res.TargetChannel.Threads)
	}

	// Verify archived thread survived.
	allThreads, err := d.ListThreads(ctx, targetID, true)
	if err != nil {
		t.Fatal(err)
	}
	foundArchived := false
	for _, th := range allThreads {
		if th.ID == stArchived.ID && th.Archived && th.ChannelID == targetID {
			foundArchived = true
		}
	}
	if !foundArchived {
		t.Fatalf("archived thread lost during merge: %+v", allThreads)
	}

	// Verify live thread items and post-merge reply work.
	for _, id := range []string{stItemA.ID, stItemB.ID, liveReply.ID, orphanLiveReply.ID, td.Item.ID} {
		it, err := d.GetItem(ctx, id)
		if err != nil || it.ChannelID != targetID {
			t.Fatalf("live item %s = %+v, %v", id, it, err)
		}
	}
	afterReply, _, err := d.CreateItem(ctx, CreateItemInput{ChannelID: targetID, ThreadID: &rtA.ID, Body: "reply after merge"})
	if err != nil || afterReply.ChannelID != targetID || *afterReply.ThreadID != rtA.ID {
		t.Fatalf("post-merge thread reply failed: %+v, %v", afterReply, err)
	}

	// Verify Arena external slug metadata untouched.
	freshArena, err := d.GetItem(ctx, arenaItem.ID)
	if err != nil || freshArena.Metadata["arena_channel_slug"] != "alpha" {
		t.Fatalf("arena_channel_slug corrupted: %+v, %v", freshArena, err)
	}

	// Verify Recently Deleted entries point at merged target and restore cleanly (including thread_id!).
	trash, totalTrash, err := d.ListTrash(ctx, nil, false)
	if err != nil || totalTrash != 3 {
		t.Fatalf("trash = %d %+v, %v", totalTrash, trash, err)
	}
	for _, tr := range trash {
		if tr.ChannelID != targetID || tr.ChannelSlug != "merged" {
			t.Fatalf("trash entry still points to old channel: %+v", tr)
		}
	}
	restoredTop, _, err := d.Restore(ctx, "item", deletedTop.ID, "me")
	if err != nil || restoredTop.ChannelID != targetID || restoredTop.ChannelSlug != "merged" {
		t.Fatalf("restored top item = %+v, %v", restoredTop, err)
	}
	restoredReply, _, err := d.Restore(ctx, "item", deletedReply.ID, "me")
	if err != nil || restoredReply.ChannelID != targetID || restoredReply.ThreadID == nil || *restoredReply.ThreadID != rtA.ID {
		t.Fatalf("restored reply lost thread or channel: %+v, %v", restoredReply, err)
	}
	restoredRoot, _, err := d.Restore(ctx, "item", deletedRoot.ID, "me")
	if err != nil || restoredRoot.ChannelID != targetID || restoredRoot.ReplyThreadID == nil || *restoredRoot.ReplyThreadID != rtB.ID {
		t.Fatalf("restored root lost reply thread: %+v, %v", restoredRoot, err)
	}
}

func TestMergeChannelsReferencesIndicesPinsSharesAndTokens(t *testing.T) {
	ctx := t.Context()
	d := openTestDB(t)

	chA, _, _ := d.CreateChannel(ctx, CreateChannelInput{Name: "alpha"}, "me")
	chB, _, _ := d.CreateChannel(ctx, CreateChannelInput{Name: "beta"}, "me")
	chExt, _, _ := d.CreateChannel(ctx, CreateChannelInput{Name: "external"}, "me")

	// Items with attachments, tags, attachment tags, refs (in/out/internal), shares, offline pins.
	itemA, _, err := d.CreateItem(ctx, CreateItemInput{
		ChannelID: chA.ID,
		Body:      "alpha beat #synth",
		Tags:      []string{"drums"},
		Attachments: []CreateAttachmentInput{{
			Kind: "audio", Filename: "kick_128bpm_Cm.wav", BlobHash: strings.Repeat("1", 64), SizeBytes: 1200,
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	itemExt, _, err := d.CreateItem(ctx, CreateItemInput{
		ChannelID:  chExt.ID,
		Body:       "external pointing to alpha",
		RefItemIDs: []string{itemA.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	itemB, _, err := d.CreateItem(ctx, CreateItemInput{
		ChannelID:  chB.ID,
		Body:       "beta referencing alpha and ext",
		RefItemIDs: []string{itemA.ID, itemExt.ID},
		Attachments: []CreateAttachmentInput{{
			Kind: "audio", Filename: "bass_128bpm_Am.wav", BlobHash: strings.Repeat("2", 64), SizeBytes: 2400,
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.ModifyAttachmentTags(ctx, itemA.Attachments[0].ID, []string{"punchy"}, nil, "manual", "me"); err != nil {
		t.Fatal(err)
	}

	// Channel offline pin on chB, item pin on itemA.
	if _, err := d.AddOfflinePin(ctx, "channel", chB.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.AddOfflinePin(ctx, "item", itemA.ID); err != nil {
		t.Fatal(err)
	}

	// Live and snapshot shares referencing itemA and itemB.
	liveShare, err := d.CreateSelectionShare(ctx, ShareSelection{ItemIDs: []string{itemA.ID, itemB.ID}, Live: true}, "live", "me", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	snapShare, err := d.CreateSelectionShare(ctx, ShareSelection{ItemIDs: []string{itemA.ID}, Live: false}, "snap", "me", time.Hour)
	if err != nil {
		t.Fatal(err)
	}

	// Saved views with CSV + separate qualifiers + quoted literal + tags.
	if _, _, err := d.CreateSavedView(ctx, CreateSavedViewInput{
		Name:  "combined view",
		Query: `in:#alpha,#beta  CHANNEL:"external, #ALPHA, #BETA" tag:alpha #beta "in:#alpha" beat`,
	}, "me"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.CreateSavedView(ctx, CreateSavedViewInput{
		Name:  "separate tokens",
		Query: `in:#alpha in:#beta beat`,
	}, "me"); err != nil {
		t.Fatal(err)
	}

	// Routing rules (including alpha -> beta self-loop after merge!).
	if _, _, err := d.CreateRoutingRule(ctx, CreateRoutingRuleInput{
		Name:              "a to b",
		MatchChannel:      "alpha, #beta, external",
		MatchContains:     "loop",
		ActionChannelSlug: "#beta",
		ActionAddTags:     []string{"auto-loop"},
	}, "me"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.UpdateUserPrefs(ctx, map[string]any{"last_channel": "beta"}, "me"); err != nil {
		t.Fatal(err)
	}

	// Scoped API tokens:
	// 1. Both alpha & beta -> upgraded to target (deduped)
	// 2. Only alpha -> revoked (zero privilege escalation!)
	// 3. Read both, write only alpha, plus unrelated external -> keep read:target + write:external, revoke write:alpha
	// 4. Wildcard -> untouched
	tokBoth, _, _ := d.CreateAPIToken(ctx, "both", []string{"items:write:alpha", "items:write:beta", "items:read:alpha", "items:read:beta"}, "me")
	tokOnlyA, tokOnlyAMeta, _ := d.CreateAPIToken(ctx, "only-a", []string{"items:write:alpha", "channels:read:alpha"}, "me")
	tokMixed, tokMixedMeta, _ := d.CreateAPIToken(ctx, "mixed", []string{"items:read:alpha", "items:read:beta", "items:write:alpha", "items:write:external"}, "me")
	tokWild, _, _ := d.CreateAPIToken(ctx, "wild", []string{"*"}, "me")

	res, evs, downgraded, err := d.MergeChannels(ctx, MergeChannelsInput{
		SourceChannelIDs: []string{chA.ID, chB.ID},
		Name:             "studio",
	}, "me")
	if err != nil {
		t.Fatal(err)
	}
	targetID := res.TargetChannel.ID
	assertForeignKeysClean(t, d)

	if res.Counts.IncomingRefs != 1 || res.Counts.OutgoingRefs != 1 || res.Counts.InternalRefs != 1 {
		t.Fatalf("ref counts = %+v, want in=1 out=1 internal=1", res.Counts)
	}
	if res.Counts.SavedViewsUpdated != 2 || res.Counts.RoutingRulesUpdated != 1 || res.Counts.OfflinePinsMigrated != 1 {
		t.Fatalf("updated ref counts = %+v", res.Counts)
	}
	// Expect channel.merged + views.updated + rules.updated + prefs.updated
	if len(evs) != 4 {
		t.Fatalf("expected 4 events (merged+views+rules+prefs), got %d", len(evs))
	}

	// Verify item_refs hydration in all directions.
	gotExt, err := d.GetItem(ctx, itemExt.ID)
	if err != nil || len(gotExt.Refs) != 1 || gotExt.Refs[0].Target == nil || gotExt.Refs[0].Target.ChannelSlug != "studio" {
		t.Fatalf("incoming ref broken: %+v, %v", gotExt, err)
	}
	gotB, err := d.GetItem(ctx, itemB.ID)
	if err != nil || len(gotB.Refs) != 2 || gotB.Refs[0].Target.ChannelSlug != "studio" || gotB.Refs[1].Target.ChannelSlug != "external" {
		t.Fatalf("outgoing/internal refs broken: %+v, %v", gotB, err)
	}

	// Verify tags & attachment tags preserved.
	gotA, err := d.GetItem(ctx, itemA.ID)
	if err != nil || len(gotA.Attachments[0].Tags) != 1 || gotA.Attachments[0].Tags[0].Name != "punchy" {
		t.Fatalf("attachment tags broken: %+v, %v", gotA, err)
	}

	// Verify file_index & audio facets updated to target channel.
	audioPage, err := d.ListFiles(ctx, FileQuery{Audio: true, Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	if audioPage.Channels["studio"] != 2 || audioPage.Channels["alpha"] != 0 || audioPage.Channels["beta"] != 0 {
		t.Fatalf("audio facets not updated: %+v", audioPage.Channels)
	}
	byOldAudio, err := d.ListFiles(ctx, FileQuery{Audio: true, Channel: chA.ID, Limit: 20})
	if err != nil || byOldAudio.TotalCount != 2 {
		t.Fatalf("ListFiles redirect by old channel ID failed: %+v, %v", byOldAudio, err)
	}

	// Verify FTS search works on both new slug and redirected old slug.
	hitsNew, err := d.Search(ctx, ParseSearchQuery("in:#studio beat"))
	if err != nil || len(hitsNew) != 1 || hitsNew[0].ID != itemA.ID {
		t.Fatalf("search in:#studio failed: %+v, %v", hitsNew, err)
	}
	hitsOld, err := d.Search(ctx, ParseSearchQuery("in:#alpha beat"))
	if err != nil || len(hitsOld) != 1 || hitsOld[0].ID != itemA.ID {
		t.Fatalf("search in:#alpha redirect failed: %+v, %v", hitsOld, err)
	}

	// Verify saved_views rewritten & deduplicated.
	views, err := d.ListSavedViews(ctx)
	if err != nil || len(views) != 2 {
		t.Fatal(views, err)
	}
	wantQ1 := `in:#studio  CHANNEL:"external, #studio" tag:alpha #beta "in:#alpha" beat`
	if views[0].Query != wantQ1 {
		t.Errorf("view[0].Query = %q, want %q", views[0].Query, wantQ1)
	}
	if views[1].Query != `in:#studio beat` {
		t.Errorf("view[1].Query = %q, want %q", views[1].Query, `in:#studio beat`)
	}

	// Verify routing_rules rewritten, deduplicated, and self-loop still adds tags without error.
	rules, err := d.ListRoutingRules(ctx)
	if err != nil || len(rules) != 1 {
		t.Fatal(rules, err)
	}
	if rules[0].MatchChannel != "studio, external" || rules[0].ActionChannelSlug != "studio" {
		t.Errorf("rule = %+v", rules[0])
	}
	routedItem, _, err := d.CreateItem(ctx, CreateItemInput{ChannelID: targetID, Body: "fresh loop"})
	if err != nil || routedItem.ChannelID != targetID {
		t.Fatalf("self-loop rule broke CreateItem: %+v, %v", routedItem, err)
	}
	if !slices.ContainsFunc(routedItem.Tags, func(tg model.Tag) bool { return tg.Name == "auto-loop" }) {
		t.Fatalf("expected auto-loop tag from merged rule, got %+v", routedItem.Tags)
	}

	// Verify prefs last_channel updated.
	prefs, err := d.GetUserPrefs(ctx)
	if err != nil || prefs["last_channel"] != "studio" {
		t.Fatalf("prefs = %+v, %v", prefs, err)
	}

	// Verify offline_pins migrated to target channel.
	pins, err := d.ListOfflinePins(ctx)
	if err != nil {
		t.Fatal(err)
	}
	hasTargetPin, hasItemPin := false, false
	for _, p := range pins {
		if p.TargetKind == "channel" && (p.TargetID == chA.ID || p.TargetID == chB.ID) {
			t.Fatalf("stale channel offline pin survived: %+v", p)
		}
		if p.TargetKind == "channel" && p.TargetID == targetID {
			hasTargetPin = true
		}
		if p.TargetKind == "item" && p.TargetID == itemA.ID {
			hasItemPin = true
		}
	}
	if !hasTargetPin || !hasItemPin {
		t.Fatalf("offline pins missing: %+v", pins)
	}

	// Verify live and snapshot shares still serve items intact.
	liveItems, err := d.SharedItems(ctx, liveShare)
	if err != nil || len(liveItems) != 2 {
		t.Fatalf("live share broken: %+v, %v", liveItems, err)
	}
	snapItems, err := d.SharedItems(ctx, snapShare)
	if err != nil || len(snapItems) != 1 {
		t.Fatalf("snapshot share broken: %+v, %v", snapItems, err)
	}

	// Verify token scope policy (zero privilege escalation).
	tBoth, err := d.AuthenticateToken(ctx, tokBoth)
	if err != nil || !slices.Equal(tBoth.Scopes, []string{"items:write:studio", "items:read:studio"}) {
		t.Fatalf("tokBoth scopes = %+v, %v", tBoth, err)
	}
	tOnlyA, err := d.AuthenticateToken(ctx, tokOnlyA)
	if err != nil || len(tOnlyA.Scopes) != 0 {
		t.Fatalf("tokOnlyA should have 0 scopes (no privilege escalation), got %+v, %v", tOnlyA, err)
	}
	tMixed, err := d.AuthenticateToken(ctx, tokMixed)
	if err != nil || !slices.Equal(tMixed.Scopes, []string{"items:read:studio", "items:write:external"}) {
		t.Fatalf("tokMixed scopes = %+v, %v", tMixed, err)
	}
	tWild, err := d.AuthenticateToken(ctx, tokWild)
	if err != nil || !slices.Equal(tWild.Scopes, []string{"*"}) {
		t.Fatalf("tokWild scopes = %+v, %v", tWild, err)
	}
	if !slices.Contains(downgraded, tokOnlyAMeta.ID) || !slices.Contains(downgraded, tokMixedMeta.ID) {
		t.Fatalf("expected downgraded tokens to include only-a and mixed, got %v", downgraded)
	}
}

func TestMergeChannelsRedirectsChainedReclaimAndAdminSafety(t *testing.T) {
	ctx := t.Context()
	d := openTestDB(t)

	chA, _, _ := d.CreateChannel(ctx, CreateChannelInput{Name: "alpha"}, "me")
	chB, _, _ := d.CreateChannel(ctx, CreateChannelInput{Name: "beta"}, "me")
	chD, _, _ := d.CreateChannel(ctx, CreateChannelInput{Name: "delta"}, "me")

	// Merge 1: A + B -> C
	m1, _, _, err := d.MergeChannels(ctx, MergeChannelsInput{
		SourceChannelIDs: []string{chA.ID, chB.ID},
		Name:             "charlie",
	}, "me")
	if err != nil {
		t.Fatal(err)
	}
	chC := m1.TargetChannel

	// Merge 2 (chained): C + D -> E
	m2, _, _, err := d.MergeChannels(ctx, MergeChannelsInput{
		SourceChannelIDs: []string{chC.ID, chD.ID},
		Name:             "echo",
	}, "me")
	if err != nil {
		t.Fatal(err)
	}
	chE := m2.TargetChannel

	// All historical IDs & slugs resolve to E!
	for _, ref := range []string{chA.ID, chB.ID, chC.ID, chD.ID, "alpha", "beta", "charlie", "delta"} {
		id, slug, err := d.ResolveChannel(ctx, ref)
		if err != nil || id != chE.ID || slug != "echo" {
			t.Fatalf("ResolveChannel(%q) = (%q, %q, %v), want (%s, echo)", ref, id, slug, err, chE.ID)
		}
	}

	// Admin operations MUST NOT follow redirects!
	if _, err := d.DeleteChannel(ctx, chA.ID, "me"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("DeleteChannel on old ID followed redirect: %v", err)
	}
	if _, err := d.DeleteChannel(ctx, "alpha", "me"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("DeleteChannel on old slug followed redirect: %v", err)
	}
	renameTo := "hijacked"
	if _, _, err := d.UpdateChannel(ctx, chA.ID, UpdateChannelInput{Name: &renameTo}, "me"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("UpdateChannel on old ID followed redirect: %v", err)
	}
	if _, err := d.ReorderChannels(ctx, ChannelMove{ChannelID: chA.ID}, "me"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ReorderChannels on old ID followed redirect: %v", err)
	}
	// Verify E is completely untouched.
	stillE, err := d.GetChannel(ctx, chE.ID)
	if err != nil || stillE.Slug != "echo" {
		t.Fatalf("target channel E corrupted: %+v, %v", stillE, err)
	}

	// Stale-device write to old chA.ID lands cleanly in E!
	latePost, _, err := d.CreateItem(ctx, CreateItemInput{ChannelID: chA.ID, Body: "from stale phone"})
	if err != nil || latePost.ChannelID != chE.ID || latePost.ChannelSlug != "echo" {
		t.Fatalf("stale write failed: %+v, %v", latePost, err)
	}

	// Reclaim slug "alpha" by creating a brand-new channel!
	newA, _, err := d.CreateChannel(ctx, CreateChannelInput{Name: "alpha"}, "me")
	if err != nil {
		t.Fatal(err)
	}
	// Slug "alpha" now resolves to newA, while old UUID chA.ID STILL resolves to E!
	if id, _, err := d.ResolveChannel(ctx, "alpha"); err != nil || id != newA.ID {
		t.Fatalf("reclaimed slug alpha -> %q, want %s (%v)", id, newA.ID, err)
	}
	if id, _, err := d.ResolveChannel(ctx, chA.ID); err != nil || id != chE.ID {
		t.Fatalf("old UUID chA.ID -> %q, want %s (%v)", id, chE.ID, err)
	}

	// Deleting the reclaimed #alpha must NOT zombie-resurrect slug:alpha -> E!
	if _, err := d.DeleteChannel(ctx, newA.ID, "me"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.ResolveChannel(ctx, "alpha"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted reclaimed slug zombie-resurrected: %v", err)
	}
	if id, _, err := d.ResolveChannel(ctx, chA.ID); err != nil || id != chE.ID {
		t.Fatalf("old UUID chA.ID should still resolve to E: %q, %v", id, err)
	}

	// Deleting E itself cascades and removes tombstones pointing to E.
	if _, err := d.DeleteChannel(ctx, chE.ID, "me"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.ResolveChannel(ctx, chA.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("redirect survived target deletion: %v", err)
	}
	assertForeignKeysClean(t, d)

	// Cycle guard check (hand-crafted cycle in channel_redirects must terminate cleanly with ErrNotFound).
	if _, err := d.sql.ExecContext(ctx, `PRAGMA foreign_keys = OFF`); err != nil {
		t.Fatal(err)
	}
	_, _ = d.sql.ExecContext(ctx, `INSERT INTO channel_redirects (source_kind, source_key, target_channel_id, created_at) VALUES ('id', 'cyc1', 'cyc2', '2026-01-01T00:00:00Z'), ('id', 'cyc2', 'cyc1', '2026-01-01T00:00:00Z')`)
	_, _ = d.sql.ExecContext(ctx, `PRAGMA foreign_keys = ON`)
	if _, _, err := d.ResolveChannel(ctx, "cyc1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cycle did not terminate cleanly: %v", err)
	}
}

func TestMergeChannelsValidationTTLProtectedAndUnicode(t *testing.T) {
	ctx := t.Context()
	d := openTestDB(t)

	scratch, _ := d.GetChannel(ctx, "_")
	chA, _, _ := d.CreateChannel(ctx, CreateChannelInput{Name: "alpha"}, "me")
	chB, _, _ := d.CreateChannel(ctx, CreateChannelInput{Name: "beta"}, "me")
	chOther, _, _ := d.CreateChannel(ctx, CreateChannelInput{Name: "other"}, "me")

	// Reject < 2, duplicates (both raw and ID+slug alias), missing, scratchpad, invalid names, unselected existing.
	badInputs := []struct {
		name string
		in   MergeChannelsInput
		want error
	}{
		{"single source", MergeChannelsInput{SourceChannelIDs: []string{chA.ID}, Name: "x"}, ErrInvalidInput},
		{"duplicate IDs", MergeChannelsInput{SourceChannelIDs: []string{chA.ID, chA.ID}, Name: "x"}, ErrInvalidInput},
		{"duplicate ID and slug", MergeChannelsInput{SourceChannelIDs: []string{chA.ID, "alpha", chB.ID}, Name: "x"}, ErrInvalidInput},
		{"missing source", MergeChannelsInput{SourceChannelIDs: []string{chA.ID, "nonexistent"}, Name: "x"}, ErrNotFound},
		{"scratchpad source", MergeChannelsInput{SourceChannelIDs: []string{scratch.ID, chA.ID}, Name: "x"}, ErrInvalidInput},
		{"empty name", MergeChannelsInput{SourceChannelIDs: []string{chA.ID, chB.ID}, Name: "   "}, ErrInvalidInput},
		{"hash only", MergeChannelsInput{SourceChannelIDs: []string{chA.ID, chB.ID}, Name: "###"}, ErrInvalidInput},
		{"punctuation only", MergeChannelsInput{SourceChannelIDs: []string{chA.ID, chB.ID}, Name: "!!!"}, ErrInvalidInput},
		{"reserved underscore", MergeChannelsInput{SourceChannelIDs: []string{chA.ID, chB.ID}, Name: "_"}, ErrInvalidInput},
		{"control char", MergeChannelsInput{SourceChannelIDs: []string{chA.ID, chB.ID}, Name: "bad\nname"}, ErrInvalidInput},
		{"unselected existing", MergeChannelsInput{SourceChannelIDs: []string{chA.ID, chB.ID}, Name: chOther.Slug}, ErrConflict},
	}
	for _, tc := range badInputs {
		_, _, _, err := d.MergeChannels(ctx, tc.in, "me")
		if !errors.Is(err, tc.want) {
			t.Errorf("%s: got %v, want %v", tc.name, err, tc.want)
		}
	}

	// Preview with empty name still returns counts without erroring.
	prev, err := d.PreviewMergeChannels(ctx, MergeChannelsInput{SourceChannelIDs: []string{chA.ID, chB.ID}, Name: ""})
	if err != nil || len(prev.Sources) != 2 || prev.NameValid || prev.NameError != "" {
		t.Fatalf("empty-name preview = %+v, %v", prev, err)
	}
	// Preview with unselected existing name flags conflict cleanly.
	prevConflict, err := d.PreviewMergeChannels(ctx, MergeChannelsInput{SourceChannelIDs: []string{chA.ID, chB.ID}, Name: "other"})
	if err != nil || prevConflict.NameValid || prevConflict.ConflictChannelSlug != "other" || prevConflict.NameError == "" {
		t.Fatalf("conflict preview = %+v, %v", prevConflict, err)
	}

	// Unicode/CJK/diacritic slug normalization.
	if name, slug, err := MergeChannelIdentity("  #Café Notes ", ""); err != nil || name != "Café Notes" || slug != "cafe-notes" {
		t.Fatalf("diacritic identity = (%q, %q, %v)", name, slug, err)
	}
	if name, slug, err := MergeChannelIdentity("日本語", ""); err != nil || name != "日本語" || !strings.HasPrefix(slug, "ch-") {
		t.Fatalf("CJK identity = (%q, %q, %v)", name, slug, err)
	}
	if name, slug, err := MergeChannelIdentity("🔥", ""); err != nil || name != "🔥" || !strings.HasPrefix(slug, "ch-") {
		t.Fatalf("emoji identity = (%q, %q, %v)", name, slug, err)
	}

	// Ephemeral TTL + permanent channel -> target permanent, clears expiry ONLY on ephemeral source items.
	ttl1h := int64(3600)
	ttl2h := int64(7200)
	chEph1, _, _ := d.CreateChannel(ctx, CreateChannelInput{Name: "eph1", DefaultTTLSec: &ttl1h}, "me")
	chEph2, _, _ := d.CreateChannel(ctx, CreateChannelInput{Name: "eph2", DefaultTTLSec: &ttl2h}, "me")
	itEph, _, _ := d.CreateItem(ctx, CreateItemInput{ChannelID: chEph1.ID, Body: "ephemeral item"})
	explicitExp := time.Now().UTC().Add(48 * time.Hour)
	itPermExp, _, _ := d.CreateItem(ctx, CreateItemInput{ChannelID: chA.ID, Body: "permanent with explicit ttl", ExpiresAt: &explicitExp})

	mMix, _, _, err := d.MergeChannels(ctx, MergeChannelsInput{
		SourceChannelIDs: []string{chEph1.ID, chA.ID},
		Name:             "eph1", // Even when keeping the ephemeral source's name, target becomes permanent!
	}, "me")
	if err != nil {
		t.Fatal(err)
	}
	if mMix.TargetChannel.DefaultTTLSec != nil {
		t.Fatalf("mixed merge should be permanent, got TTL=%v", *mMix.TargetChannel.DefaultTTLSec)
	}
	freshEph, _ := d.GetItem(ctx, itEph.ID)
	if freshEph.ExpiresAt != nil {
		t.Fatalf("inherited ephemeral expires_at was not cleared: %v", freshEph.ExpiresAt)
	}
	freshPermExp, _ := d.GetItem(ctx, itPermExp.ID)
	if freshPermExp.ExpiresAt == nil {
		t.Fatalf("explicit expires_at on permanent channel item was unexpectedly cleared")
	}

	// Two ephemeral channels -> target keeps longest TTL (7200s).
	chEph3, _, _ := d.CreateChannel(ctx, CreateChannelInput{Name: "eph3", DefaultTTLSec: &ttl1h}, "me")
	mEph, _, _, err := d.MergeChannels(ctx, MergeChannelsInput{
		SourceChannelIDs: []string{chEph2.ID, chEph3.ID},
		Name:             "eph-combined",
	}, "me")
	if err != nil || mEph.TargetChannel.DefaultTTLSec == nil || *mEph.TargetChannel.DefaultTTLSec != 7200 {
		t.Fatalf("all-ephemeral merge TTL = %+v, %v", mEph, err)
	}
}

func TestMergeChannelsCaptureReceiptIdempotency(t *testing.T) {
	ctx := t.Context()
	d := openTestDB(t)

	chA, _, _ := d.CreateChannel(ctx, CreateChannelInput{Name: "alpha"}, "me")
	chB, _, _ := d.CreateChannel(ctx, CreateChannelInput{Name: "beta"}, "me")

	first, _, err := d.CreateItem(ctx, CreateItemInput{
		ChannelID: chA.ID,
		ActorID:   "device:phone",
		CaptureID: "cap-merge-1",
		Body:      "important thought",
	})
	if err != nil {
		t.Fatal(err)
	}

	merged, _, _, err := d.MergeChannels(ctx, MergeChannelsInput{
		SourceChannelIDs: []string{chA.ID, chB.ID},
		Name:             "combined",
	}, "me")
	if err != nil {
		t.Fatal(err)
	}

	// Retry with OLD channel ID -> idempotent return of original item (moved to combined).
	retryOld, evOld, err := d.CreateItem(ctx, CreateItemInput{
		ChannelID: chA.ID,
		ActorID:   "device:phone",
		CaptureID: "cap-merge-1",
		Body:      "important thought",
	})
	if err != nil || evOld != nil || retryOld.ID != first.ID || retryOld.ChannelID != merged.TargetChannel.ID {
		t.Fatalf("retry with old channel ID failed: item=%+v ev=%v err=%v", retryOld, evOld, err)
	}

	// Retry with REWRITTEN target channel ID -> also idempotent!
	retryNew, evNew, err := d.CreateItem(ctx, CreateItemInput{
		ChannelID: merged.TargetChannel.ID,
		ActorID:   "device:phone",
		CaptureID: "cap-merge-1",
		Body:      "important thought",
	})
	if err != nil || evNew != nil || retryNew.ID != first.ID {
		t.Fatalf("retry with target channel ID failed: item=%+v ev=%v err=%v", retryNew, evNew, err)
	}

	// Retry with DIFFERENT body -> still returns ErrConflict!
	if _, _, err := d.CreateItem(ctx, CreateItemInput{
		ChannelID: merged.TargetChannel.ID,
		ActorID:   "device:phone",
		CaptureID: "cap-merge-1",
		Body:      "completely different body",
	}); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected ErrConflict on mismatched retry body, got %v", err)
	}

	// Reusing the same capture_id + body in an UNRELATED channel MUST return ErrConflict,
	// never silently swallow the write as a 200 match against the merged channel.
	chExt, _, _ := d.CreateChannel(ctx, CreateChannelInput{Name: "external"}, "me")
	if _, _, err := d.CreateItem(ctx, CreateItemInput{
		ChannelID: chExt.ID,
		ActorID:   "device:phone",
		CaptureID: "cap-merge-1",
		Body:      "important thought",
	}); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected ErrConflict when reusing capture_id in unrelated channel, got %v", err)
	}
}

func TestMergeChannelsTokenNoPrivilegeEscalation(t *testing.T) {
	cases := []struct {
		name           string
		scopes         []string
		want           []string
		wantDowngraded bool
	}{
		{
			name:           "bare channels:read stripped when last narrow items:read is stripped",
			scopes:         []string{"channels:read", "items:read:tok-a", "items:write:tok-a"},
			want:           []string{},
			wantDowngraded: true,
		},
		{
			name:           "bare channels:read:* stripped when last narrow items:read is stripped",
			scopes:         []string{"channels:read:*", "items:read:tok-a"},
			want:           []string{},
			wantDowngraded: true,
		},
		{
			name:           "bare channels:read stripped even if channels:read:other remains (protects usageChannels)",
			scopes:         []string{"channels:read", "items:read:tok-a", "channels:read:other"},
			want:           []string{"channels:read:other"},
			wantDowngraded: true,
		},
		{
			name:           "bare channels:read kept when another narrow items:read remains",
			scopes:         []string{"channels:read", "items:read:tok-a", "items:read:other"},
			want:           []string{"channels:read", "items:read:other"},
			wantDowngraded: true,
		},
		{
			name:           "bare channels:read stripped when last narrow channels:read is stripped",
			scopes:         []string{"channels:read", "channels:read:tok-a"},
			want:           []string{},
			wantDowngraded: true,
		},
		{
			name:           "narrow channels:read on both sources rewrites cleanly to target",
			scopes:         []string{"channels:read", "channels:read:tok-a", "channels:read:tok-b"},
			want:           []string{"channels:read", "channels:read:tok-merged"},
			wantDowngraded: false,
		},
		{
			name:           "pure global channels:read without narrow grants stays untouched",
			scopes:         []string{"channels:read"},
			want:           []string{"channels:read"},
			wantDowngraded: false,
		},
		{
			name:           "case-insensitive slug matching grants target when all sources match",
			scopes:         []string{"items:write:Tok-A", "items:write:TOK-B"},
			want:           []string{"items:write:tok-merged"},
			wantDowngraded: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, _, downgraded := rewriteTokenScopesForMerge(tc.scopes, []string{"tok-a", "tok-b"}, "tok-merged")
			if !slices.Equal(got, tc.want) || downgraded != tc.wantDowngraded {
				t.Fatalf("rewriteTokenScopesForMerge(%v) = (%v, downgraded=%v), want (%v, downgraded=%v)",
					tc.scopes, got, downgraded, tc.want, tc.wantDowngraded)
			}
		})
	}
}

func TestMergeChannelsBackupRestorePreservesRedirects(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	d, err := Open(filepath.Join(dir, "live.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	chA, _, _ := d.CreateChannel(ctx, CreateChannelInput{Name: "alpha"}, "me")
	chB, _, _ := d.CreateChannel(ctx, CreateChannelInput{Name: "beta"}, "me")
	m, _, _, err := d.MergeChannels(ctx, MergeChannelsInput{
		SourceChannelIDs: []string{chA.ID, chB.ID},
		Name:             "merged",
	}, "me")
	if err != nil {
		t.Fatal(err)
	}

	snapPath := filepath.Join(dir, "snap.db")
	if err := d.VacuumInto(ctx, snapPath); err != nil {
		t.Fatal(err)
	}

	d2, err := Open(filepath.Join(dir, "restored.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d2.Close()

	if _, err := d2.RestoreFromSnapshot(ctx, snapPath, filepath.Join(dir, "safety.db")); err != nil {
		t.Fatalf("RestoreFromSnapshot: %v", err)
	}
	id, slug, err := d2.ResolveChannel(ctx, chA.ID)
	if err != nil || id != m.TargetChannel.ID || slug != "merged" {
		t.Fatalf("restored DB lost channel redirect: (%q, %q, %v)", id, slug, err)
	}
	assertForeignKeysClean(t, d2)
}

func TestMergeChannelsAccentedAndCJKKeepNameAndTwinConflict(t *testing.T) {
	ctx := t.Context()
	d := openTestDB(t)

	cafe, _, err := d.CreateChannel(ctx, CreateChannelInput{Name: "Café"}, "me")
	if err != nil {
		t.Fatal(err)
	}
	jp, _, err := d.CreateChannel(ctx, CreateChannelInput{Name: "日本語"}, "me")
	if err != nil {
		t.Fatal(err)
	}
	other1, _, _ := d.CreateChannel(ctx, CreateChannelInput{Name: "other-one"}, "me")
	other2, _, _ := d.CreateChannel(ctx, CreateChannelInput{Name: "other-two"}, "me")

	// Merging unrelated sources into an UNSELECTED accented/CJK channel's display name MUST conflict (no twin channels).
	for _, targetName := range []string{"Café", "café", "日本語"} {
		prev, err := d.PreviewMergeChannels(ctx, MergeChannelsInput{
			SourceChannelIDs: []string{other1.ID, other2.ID},
			Name:             targetName,
		})
		if err != nil {
			t.Fatalf("PreviewMergeChannels(%q): %v", targetName, err)
		}
		if prev.NameValid || prev.ConflictChannelID == "" {
			t.Fatalf("PreviewMergeChannels(%q) allowed twin channel: %+v", targetName, prev)
		}
		if _, _, _, err := d.MergeChannels(ctx, MergeChannelsInput{
			SourceChannelIDs: []string{other1.ID, other2.ID},
			Name:             targetName,
		}, "me"); !errors.Is(err, ErrConflict) {
			t.Fatalf("MergeChannels(%q) = %v, want ErrConflict", targetName, err)
		}
	}

	// Keeping selected #Café's name MUST reuse its ID and original slug ("caf").
	prevCafe, err := d.PreviewMergeChannels(ctx, MergeChannelsInput{
		SourceChannelIDs: []string{cafe.ID, other1.ID},
		Name:             "Café",
	})
	if err != nil || !prevCafe.NameValid || prevCafe.ReusingChannelID == nil || *prevCafe.ReusingChannelID != cafe.ID || prevCafe.TargetSlug != cafe.Slug {
		t.Fatalf("PreviewMergeChannels keep Café = %+v, %v", prevCafe, err)
	}
	resCafe, _, _, err := d.MergeChannels(ctx, MergeChannelsInput{
		SourceChannelIDs: []string{cafe.ID, other1.ID},
		Name:             "Café",
	}, "me")
	if err != nil || !resCafe.ReusedTargetID || resCafe.TargetChannel.ID != cafe.ID || resCafe.TargetChannel.Slug != cafe.Slug {
		t.Fatalf("MergeChannels keep Café = %+v, %v", resCafe, err)
	}

	// Keeping selected #日本語's name MUST reuse its ID and original slug ("channel").
	prevJP, err := d.PreviewMergeChannels(ctx, MergeChannelsInput{
		SourceChannelIDs: []string{jp.ID, other2.ID},
		Name:             "日本語",
	})
	if err != nil || !prevJP.NameValid || prevJP.ReusingChannelID == nil || *prevJP.ReusingChannelID != jp.ID || prevJP.TargetSlug != jp.Slug {
		t.Fatalf("PreviewMergeChannels keep 日本語 = %+v, %v", prevJP, err)
	}
	resJP, _, _, err := d.MergeChannels(ctx, MergeChannelsInput{
		SourceChannelIDs: []string{jp.ID, other2.ID},
		Name:             "日本語",
	}, "me")
	if err != nil || !resJP.ReusedTargetID || resJP.TargetChannel.ID != jp.ID || resJP.TargetChannel.Slug != jp.Slug {
		t.Fatalf("MergeChannels keep 日本語 = %+v, %v", resJP, err)
	}
}
