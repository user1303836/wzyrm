package db

import (
	"slices"
	"testing"
)

func TestCascadedDeletionCleansNestedItemsAndSync(t *testing.T) {
	for _, kind := range []string{"channel", "thread"} {
		t.Run(kind, func(t *testing.T) {
			d := openTestDB(t)
			ctx := t.Context()
			ch, err := d.GetChannel(ctx, "notes")
			if err != nil {
				t.Fatal(err)
			}
			root, _, err := d.CreateItem(ctx, CreateItemInput{ChannelID: ch.ID, Body: "keep if only the thread goes"})
			if err != nil {
				t.Fatal(err)
			}
			parent := root
			var firstThread string
			var ids []string
			for _, body := range []string{"child", "grandchild"} {
				th, _, err := d.CreateThread(ctx, ch.ID, &parent.ID, body, "", "test")
				if err != nil {
					t.Fatal(err)
				}
				if firstThread == "" {
					firstThread = th.ID
				}
				parent, _, err = d.CreateItem(ctx, CreateItemInput{ChannelID: ch.ID, ThreadID: &th.ID, Body: body})
				if err != nil {
					t.Fatal(err)
				}
				ids = append(ids, parent.ID)
			}
			path := t.TempDir() + "/watched.txt"
			if err := d.RecordWatchedFile(ctx, path, 1, 1, "hash", parent.ID); err != nil {
				t.Fatal(err)
			}
			cursor := parent.Seq
			if kind == "channel" {
				ids = append(ids, root.ID)
				_, err = d.DeleteChannel(ctx, ch.ID, "test")
			} else {
				_, err = d.DeleteThread(ctx, firstThread, "test")
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, _, _, found, err := d.GetWatchedFile(ctx, path); err != nil || found {
				t.Errorf("deleted post still suppresses watched file: %v", err)
			}
			var stale int
			if err := d.sql.QueryRowContext(ctx, "SELECT COUNT(*) FROM items_fts WHERE item_id NOT IN (SELECT id FROM items)").Scan(&stale); err != nil || stale != 0 {
				t.Errorf("stale search rows: %d, %v", stale, err)
			}
			if kind == "thread" {
				if _, err := d.GetItem(ctx, root.ID); err != nil {
					t.Fatal("lost parent", err)
				}
			}
			for len(ids) > 0 {
				live, gone, next, err := d.ListItemsSince(ctx, cursor, 1)
				if err != nil || next <= cursor || len(live) != 0 || len(gone) != 1 || !slices.Contains(ids, gone[0]) {
					t.Fatalf("sync missing deletions %v at %d: got %v, %v", ids, cursor, gone, err)
				}
				ids = slices.DeleteFunc(ids, func(id string) bool { return id == gone[0] })
				cursor = next
			}
		})
	}
}
