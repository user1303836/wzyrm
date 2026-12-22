package db

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"testing"

	"github.com/user1303836/wzyrm/internal/model"
)

func TestConcurrentChannelUpdatesAndAttachmentTags(t *testing.T) {
	ctx := t.Context()
	d := openTestDB(t)
	post := recallPost(t, d, CreateItemInput{Body: "takes", Attachments: []CreateAttachmentInput{
		{Kind: "audio", Filename: "lead.wav", BlobHash: "a"},
		{Kind: "audio", Filename: "bass.wav", BlobHash: "b"},
	}})
	file := post.Attachments[0].ID
	name := "recordings"
	tasks := []func() error{
		func() error {
			_, _, err := d.UpdateChannel(ctx, post.ChannelID, UpdateChannelInput{Name: &name}, "test")
			return err
		},
		func() error {
			_, err := d.ReorderChannels(ctx, ChannelMove{ChannelID: post.ChannelID}, "test")
			return err
		},
		func() error {
			_, err := d.DeleteChannel(ctx, "misc", "test")
			return err
		},
	}
	for _, tag := range []string{"review", "lead"} {
		tasks = append(tasks, func() error {
			_, _, err := d.ModifyAttachmentTags(ctx, file, []string{tag}, nil, "manual", "test")
			return err
		})
	}
	start, result := make(chan struct{}), make(chan error, len(tasks))
	for _, task := range tasks {
		go func() { <-start; result <- task() }()
	}
	close(start)
	for range tasks {
		if err := <-result; err != nil {
			t.Error(err)
		}
	}
	channels, err := d.ListChannels(ctx)
	if err != nil || channels[len(channels)-1].Slug != name {
		t.Fatal("lost channel edit", channels, err)
	}
	hits, err := d.Search(ctx, ParseSearchQuery("in:#recordings tag:review tag:lead"))
	if err != nil || len(hits) != 1 || !slices.Equal(hits[0].MatchedAttachmentIDs, []string{file}) ||
		len(hits[0].Attachments[0].Tags) != 2 || len(hits[0].Attachments[1].Tags) != 0 {
		t.Fatal("lost or misattributed concurrent edits", hits, err)
	}
}

func TestTagThreeOfNineAttachments(t *testing.T) {
	ctx := t.Context()
	d := openTestDB(t)
	files := make([]CreateAttachmentInput, 9)
	for i := range files {
		files[i] = CreateAttachmentInput{Kind: "image", Filename: fmt.Sprintf("frame-%d.jpg", i), BlobHash: "same-content"}
	}
	post := recallPost(t, d, CreateItemInput{Body: "Contact sheet", Attachments: files})
	ids := []string{post.Attachments[1].ID, post.Attachments[4].ID, post.Attachments[7].ID}
	parents, events, err := d.BatchModifyAttachmentTags(ctx, ids, []string{" #PICK ", "pick"}, nil, "", "tester")
	if err != nil || len(parents) != 1 || len(events) != 1 {
		t.Fatal(err, len(parents), len(events))
	}
	got, ev := parents[0], events[0]
	if got.ID != post.ID || got.Seq != post.Seq+1 || !got.UpdatedAt.After(post.UpdatedAt) ||
		ev.Type != "item.updated" || ev.ItemID != post.ID || ev.Seq != got.Seq || ev.ActorID != "tester" ||
		len(got.Tags) != 0 || len(got.Attachments) != 9 {
		t.Fatalf("unexpected parent or event: %+v %+v", got, ev)
	}
	for _, file := range got.Attachments {
		if slices.Contains(ids, file.ID) {
			if len(file.Tags) != 1 || file.Tags[0].Name != "pick" || file.Tags[0].Source != "manual" {
				t.Fatal(file)
			}
		} else if len(file.Tags) != 0 {
			t.Fatalf("tag leaked to sibling %s", file.Filename)
		}
	}
	check := func(want []string) {
		t.Helper()
		listed, err := d.ListItems(ctx, ListItemsFilter{Tag: "#PICK"})
		if err != nil || len(listed) != 1 || !slices.Equal(listed[0].MatchedAttachmentIDs, want) {
			t.Fatal("list", listed, err)
		}
		hits, err := d.Search(ctx, ParseSearchQuery("tag:Pick"))
		if err != nil || len(hits) != 1 || !slices.Equal(hits[0].MatchedAttachmentIDs, want) {
			t.Fatal("search", hits, err)
		}
		if len(want) > 0 {
			m := hits[0].MatchContext
			if m == nil || m.Source != "tag" || m.AttachmentID != want[0] || m.Snippet != "#pick" || len(m.Highlights) != 1 {
				t.Fatal("file tag attribution", m)
			}
		}
		tags, err := d.ListTags(ctx)
		if err != nil || len(tags) != 1 || tags[0].Name != "pick" || tags[0].Count != 1 {
			t.Fatal(tags, err)
		}
		var text string
		if err := d.sql.QueryRow("SELECT tags FROM items_fts WHERE item_id = ?", post.ID).Scan(&text); err != nil || text != "pick" {
			t.Fatalf("FTS tag union = %q, %v", text, err)
		}
	}
	check(ids)
	if _, _, err := d.ModifyItemTags(ctx, post.ID, []string{"pick"}, nil, "auto", "system:autotag"); err != nil {
		t.Fatal(err)
	}
	check(ids)
	hits, err := d.Search(ctx, ParseSearchQuery("pic"))
	if err != nil || len(hits) != 1 || hits[0].MatchContext == nil || hits[0].MatchContext.AttachmentID != ids[0] {
		t.Fatal("FTS file tag", hits, err)
	}
	if _, _, err := d.ModifyItemTags(ctx, post.ID, []string{"pick"}, nil, "", "tester"); err != nil {
		t.Fatal(err)
	}
	check(nil)
	if _, _, err := d.ModifyAttachmentTags(ctx, ids[0], nil, []string{"#Pick"}, "", "tester"); err != nil {
		t.Fatal(err)
	}
	check(nil)
	if _, _, err := d.ModifyItemTags(ctx, post.ID, nil, []string{"pick"}, "", "tester"); err != nil {
		t.Fatal(err)
	}
	check(ids[1:])
	if _, _, err := d.BatchModifyAttachmentTags(ctx, ids[1:], nil, []string{"pick"}, "", "tester"); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"pick", "#pick"} {
		if hits, err := d.Search(ctx, ParseSearchQuery(q)); err != nil || len(hits) != 0 {
			t.Fatal(q, hits, err)
		}
	}
}

func TestListTagsCountsEachLiveParentOnceAcrossFilesAndPosts(t *testing.T) {
	ctx := t.Context()
	d := openTestDB(t)
	files := []CreateAttachmentInput{{Kind: "file", Filename: "a"}, {Kind: "file", Filename: "b"}}
	post := recallPost(t, d, CreateItemInput{Tags: []string{"pick"}, Attachments: files})
	other := recallPost(t, d, CreateItemInput{Attachments: files})
	ids := []string{post.Attachments[0].ID, other.Attachments[0].ID, other.Attachments[1].ID}
	if _, _, err := d.BatchModifyAttachmentTags(ctx, ids, []string{"pick", "review"}, nil, "manual", "test"); err != nil {
		t.Fatal(err)
	}
	check := func(review int) {
		t.Helper()
		tags, err := d.ListTags(ctx)
		if err != nil || len(tags) != 2 || tags[0].Name != "pick" || tags[0].Count != 2 ||
			tags[1].Name != "review" || tags[1].Count != review {
			t.Fatalf("unexpected live tag counts: %+v, %v", tags, err)
		}
	}
	check(2)
	if _, _, err := d.DeleteAttachment(ctx, ids[0], "test"); err != nil {
		t.Fatal(err)
	}
	check(1)
}

func TestAttachmentTagSearchIntersectsBeforePaging(t *testing.T) {
	ctx := t.Context()
	d := openTestDB(t)
	var posts []*model.Item
	for i := range 3 {
		post := recallPost(t, d, CreateItemInput{Body: "Studio lighting", Tags: []string{"shoot", "archive"}, Attachments: []CreateAttachmentInput{
			{Kind: "image", Filename: "Screenshot.png", ExtractedText: "Exposure settings"},
			{Kind: "image", Filename: "proof.jpg"},
			{Kind: "video", Filename: "rushes.mp4"},
		}})
		posts = append(posts, post)
		for j, file := range post.Attachments {
			w, h := 100, 200
			if j > 0 {
				w, h = h, w
			}
			if err := d.SaveAttachmentMetadata(ctx, file.ID, MediaMetaUpdate{Width: &w, Height: &h,
				Metadata: map[string]any{"dominant_colors": []string{[]string{"#0000ff", "#ff0000", "#ffffff"}[j]}}}); err != nil {
				t.Fatal(err)
			}
			tags := [][]string{{"select", "blueprint"}, {"select", "proof"}, {"motion"}}[j]
			if i == 2 && j == 0 {
				tags = []string{"blueprint"}
			}
			if _, _, err := d.ModifyAttachmentTags(ctx, file.ID, tags, nil, "manual", "tester"); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, tc := range []struct {
		q       string
		count   int
		indexes []int
		source  string
	}{
		{"#shoot #archive", 3, nil, ""},
		{"#select #motion", 0, nil, ""},
		{"#shoot #select type:video", 0, nil, ""},
		{"#select ext:mp4", 0, nil, ""},
		{"#select color:blue orient:landscape", 0, nil, ""},
		{"#select tag:shoot,blueprint", 2, []int{0}, "tag"},
		{"#select type:image ext:png", 2, []int{0}, "tag"},
		{"#select is:screenshot", 2, []int{0}, "tag"},
		{"#select color:blue orient:portrait", 2, []int{0}, "tag"},
		{"#select tag:select #proof", 3, []int{1}, "tag"},
		{"#shoot type:video", 3, []int{2}, ""},
		{"#shoot #select #blueprint exposure", 2, []int{0}, "ocr"},
		{"#select #proof studio", 3, []int{1}, "body"},
	} {
		t.Run(tc.q, func(t *testing.T) {
			hits, err := d.Search(ctx, ParseSearchQuery(tc.q))
			if err != nil || len(hits) != tc.count {
				t.Fatalf("got %d hits, want %d, err %v", len(hits), tc.count, err)
			}
			for _, hit := range hits {
				var want []string
				for _, j := range tc.indexes {
					want = append(want, hit.Attachments[j].ID)
				}
				if !slices.Equal(hit.MatchedAttachmentIDs, want) {
					t.Fatalf("got %v want %v", hit.MatchedAttachmentIDs, want)
				}
				if tc.source != "" && (hit.MatchContext == nil || hit.MatchContext.Source != tc.source) {
					t.Fatal(hit.MatchContext)
				}
			}
		})
	}
	for offset := range 2 {
		q := ParseSearchQuery("#shoot #select #blueprint")
		q.Limit, q.Offset = 1, offset
		if hits, err := d.Search(ctx, q); err != nil || len(hits) != 1 || hits[0].ID != posts[1-offset].ID {
			t.Fatal(offset, hits, err)
		}
	}
	note := recallPost(t, d, CreateItemInput{Body: "Text", Tags: []string{"shoot", "select"}})
	if hits, err := d.Search(ctx, ParseSearchQuery("#shoot #select type:note")); err != nil || len(hits) != 1 || hits[0].ID != note.ID || len(hits[0].MatchedAttachmentIDs) != 0 {
		t.Fatal(hits, err)
	}
}

func TestAttachmentTagBatchRollsBackParentUpdatesAndSearch(t *testing.T) {
	ctx := t.Context()
	d := openTestDB(t)
	makePost := func() *model.Item {
		return recallPost(t, d, CreateItemInput{Attachments: []CreateAttachmentInput{{Kind: "file", Filename: "proof.txt"}}})
	}
	first, last := makePost(), makePost()
	ids := []string{first.Attachments[0].ID, last.Attachments[0].ID}
	if _, err := d.sql.Exec(`CREATE TRIGGER fail_update BEFORE UPDATE OF seq ON items
		WHEN OLD.id = (SELECT MAX(id) FROM items) BEGIN SELECT RAISE(ABORT, 'second post'); END`); err != nil {
		t.Fatal(err)
	}
	seq, _ := d.LatestSeq(ctx)
	if _, events, err := d.BatchModifyAttachmentTags(ctx, ids, []string{"uncommitted"}, nil, "", "test"); err == nil || len(events) != 0 {
		t.Fatal(events, err)
	}
	if n, err := d.LatestSeq(ctx); err != nil || n != seq {
		t.Fatal(n, err)
	}
	for _, post := range []*model.Item{first, last} {
		got, err := d.GetItem(ctx, post.ID)
		if err != nil || got.Seq != post.Seq || !got.UpdatedAt.Equal(post.UpdatedAt) || len(got.Attachments[0].Tags) != 0 {
			t.Fatal(got, err)
		}
	}
	if hits, err := d.Search(ctx, ParseSearchQuery("uncommitted")); err != nil || len(hits) != 0 {
		t.Fatal(hits, err)
	}
}

func TestAttachmentTagsMigrationRestoreAndRemoval(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "old.db")
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	post := recallPost(t, d, CreateItemInput{Body: "Keep", Tags: []string{"legacy"}, Attachments: []CreateAttachmentInput{{Kind: "file", Filename: "old.dat"}}})
	file := post.Attachments[0]
	if _, err := d.sql.Exec("DROP TABLE attachment_tags; UPDATE meta SET value = '3' WHERE key = 'schema_version'"); err != nil {
		t.Fatal(err)
	}
	legacy := filepath.Join(t.TempDir(), "before-upgrade.db")
	if err := d.VacuumInto(ctx, legacy); err != nil {
		t.Fatal(err)
	}
	d.Close()
	d, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if _, _, err := d.ModifyAttachmentTags(ctx, file.ID, []string{"explicit"}, nil, "manual", "test"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.ModifyAttachmentTags(ctx, file.ID, []string{"generated"}, nil, "auto", "test"); err != nil {
		t.Fatal(err)
	}
	snap := filepath.Join(t.TempDir(), "copy.db")
	if err := d.VacuumInto(ctx, snap); err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.DeleteAttachment(ctx, file.ID, "test"); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := d.sql.QueryRow("SELECT COUNT(*) FROM attachment_tags").Scan(&n); err != nil || n != 2 {
		t.Fatal(n, err)
	}
	if _, err := d.RestoreFromSnapshot(ctx, snap, ""); err != nil {
		t.Fatal(err)
	}
	got, err := d.GetAttachment(ctx, file.ID)
	if err != nil || len(got.Tags) != 2 || got.Tags[1].Source != "auto" {
		t.Fatal(got, err)
	}
	if hits, err := d.Search(ctx, ParseSearchQuery("explicit #legacy")); err != nil || len(hits) != 1 {
		t.Fatal(hits, err)
	}
	if vocab, err := d.ListUserVocabulary(ctx); err != nil || !slices.Equal(vocab, []string{"explicit", "legacy"}) {
		t.Fatal(vocab, err)
	}
	if _, err := d.SoftDeleteItem(ctx, post.ID, "test"); err != nil {
		t.Fatal(err)
	}
	if tags, err := d.ListTags(ctx); err != nil || len(tags) != 0 {
		t.Fatal(tags, err)
	}
	if vocab, err := d.ListUserVocabulary(ctx); err != nil || len(vocab) != 0 {
		t.Fatal(vocab, err)
	}
	if _, _, err := d.ModifyAttachmentTags(ctx, file.ID, []string{"ghost"}, nil, "", "test"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if _, err := d.RestoreFromSnapshot(ctx, legacy, ""); err != nil {
		t.Fatal(err)
	}
	if hits, err := d.Search(ctx, ParseSearchQuery("#legacy")); err != nil || len(hits) != 1 ||
		len(hits[0].Attachments) != 1 || len(hits[0].Attachments[0].Tags) != 0 {
		t.Fatal(hits, err)
	}
}
