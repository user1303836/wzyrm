package db

import (
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"
)

// Seed in bulk so setup is independent of the indexing path under test.
func benchmarkInbox(b *testing.B) *DB {
	b.Helper()
	d, err := Open(filepath.Join(b.TempDir(), "inbox.db"))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { d.Close() })
	_, err = d.sql.Exec(`
		BEGIN;
		WITH RECURSIVE nums(n) AS (VALUES(0) UNION ALL SELECT n+1 FROM nums WHERE n < 5999)
		INSERT INTO items(id, seq, channel_id, body, pinned, metadata_json, created_at, updated_at)
		SELECT printf('%026d', n), n+1, c.id,
		       printf('Saved %s reference %d for project %d', CASE WHEN n%9=0 THEN 'synth' ELSE 'design' END, n, n%43),
		       n%37=0, CASE WHEN n%100=0 THEN '{"kind":"tab_dump","total_tabs":20}' ELSE '{}' END,
		       strftime('%Y-%m-%dT%H:%M:%SZ', '2026-01-01', n || ' hours'),
		       strftime('%Y-%m-%dT%H:%M:%SZ', '2026-01-01', n || ' hours')
		FROM nums JOIN channels c ON c.position = 1 + (n/100)%6;
		UPDATE items SET pinned_at=created_at WHERE pinned=1;
		INSERT INTO threads(id, channel_id, parent_item_id, title, created_at, last_activity_at)
		SELECT 't'||(seq-1), channel_id, id, 'Thread', created_at, created_at FROM items WHERE (seq-1)%25=0;
		UPDATE threads SET parent_item_id=NULL WHERE cast(substr(id,2) AS INTEGER)%400=25;
		UPDATE items SET thread_id='t'||(((seq-1)/25)*25)
		WHERE (seq-1)%100 BETWEEN 1 AND 20 OR (seq-1)%25 BETWEEN 1 AND 3;
		UPDATE items SET metadata_json='{"kind":"tab","tab_kind":"content"}' WHERE (seq-1)%100 BETWEEN 1 AND 20;
		INSERT INTO attachments(id, item_id, kind, filename, mime_type, size_bytes, blob_hash, created_at)
		SELECT 'a'||seq, id,
		       CASE seq%8 WHEN 0 THEN 'audio' WHEN 2 THEN 'file' ELSE 'image' END,
		       'sample-'||seq||CASE seq%8 WHEN 0 THEN '.wav' WHEN 2 THEN '.PDF' ELSE '.jpg' END,
		       CASE seq%8 WHEN 0 THEN 'audio/wav' WHEN 2 THEN 'application/pdf' ELSE 'image/jpeg' END,
		       1048576, printf('%064x', seq), created_at
		FROM items WHERE seq%2=0 AND thread_id IS NULL;
		UPDATE attachments SET waveform_json='['||rtrim(replace(hex(zeroblob(60)), '0', '0.25,'), ',')||']' WHERE kind='audio';
		INSERT INTO link_embeds(id, item_id, url, domain, title, status, created_at)
		SELECT 'l'||seq, id, 'https://example.org/'||seq, 'example.org', body, 'ready', created_at
		FROM items WHERE seq%7=0 OR (seq-1)%100 BETWEEN 1 AND 20;
		INSERT INTO tags(id, name, created_at)
		SELECT 'tag'||seq, 'project'||seq, created_at FROM items WHERE seq<=20;
		INSERT INTO item_tags(item_id, tag_id) SELECT id, 'tag'||(1+seq%20) FROM items WHERE seq%3!=0;
		INSERT INTO item_tags(item_id, tag_id) SELECT id, 'tag'||(1+(seq+1)%20) FROM items WHERE seq%11=0;
		INSERT INTO item_refs(source_item_id, target_item_id) SELECT id, printf('%026d', seq-5) FROM items WHERE seq%113=0;
		INSERT INTO items_fts(item_id, body, filenames, extracted_text, link_text, tags)
		SELECT i.id, i.body, coalesce(a.filename,''), '', coalesce(l.url,''), coalesce(group_concat(t.name, ' '),'')
		FROM items i LEFT JOIN attachments a ON a.item_id=i.id LEFT JOIN link_embeds l ON l.item_id=i.id
		LEFT JOIN item_tags it ON it.item_id=i.id LEFT JOIN tags t ON t.id=it.tag_id GROUP BY i.id;
		UPDATE meta SET value='6000' WHERE key='seq';
		COMMIT;
	`)
	if err != nil {
		b.Fatal(err)
	}
	return d
}

func measureInbox(b *testing.B, op func() error) {
	b.Helper()
	if err := op(); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	samples := make([]time.Duration, 0, 10000)
	for b.Loop() {
		start := time.Now()
		if err := op(); err != nil {
			b.Fatal(err)
		}
		if len(samples) < cap(samples) {
			samples = append(samples, time.Since(start))
		}
	}
	slices.Sort(samples)
	b.ReportMetric(float64(samples[(len(samples)-1)/2]), "p50-ns")
	b.ReportMetric(float64(samples[(95*len(samples)-1)/100]), "p95-ns")
}

func BenchmarkInbox(b *testing.B) {
	d := benchmarkInbox(b)
	ctx := b.Context()
	channel, err := d.GetChannel(ctx, "general")
	if err != nil {
		b.Fatal(err)
	}
	const parent = "00000000000000000000005900"
	b.Run("HubCounts", func(b *testing.B) {
		measureInbox(b, func() error { _, _, _, err := d.HubCounts(ctx); return err })
	})
	b.Run("ListTags", func(b *testing.B) {
		measureInbox(b, func() error { _, err := d.ListTags(ctx); return err })
	})
	b.Run("ListChannels", func(b *testing.B) {
		measureInbox(b, func() error {
			_, err := d.ListChannels(ctx)
			return err
		})
	})
	b.Run("ListThreads", func(b *testing.B) {
		measureInbox(b, func() error {
			_, err := d.ListThreads(ctx, channel.ID, false)
			return err
		})
	})
	for _, tc := range []struct {
		name string
		f    ListItemsFilter
	}{
		{"ListItems", ListItemsFilter{}},
		{"ListChannelItems", ListItemsFilter{ChannelID: channel.ID, TopLevel: true}},
		{"Media", ListItemsFilter{Lens: "media"}},
		{"Pinned", ListItemsFilter{Lens: "pinned"}},
	} {
		b.Run(tc.name, func(b *testing.B) {
			measureInbox(b, func() error {
				items, err := d.ListItems(ctx, tc.f)
				if err == nil && len(items) != 60 {
					b.Fatalf("got %d items, want 60", len(items))
				}
				return err
			})
		})
	}
	b.Run("GetItem", func(b *testing.B) {
		measureInbox(b, func() error {
			_, err := d.GetItem(ctx, parent)
			return err
		})
	})
	b.Run("GetTabDump", func(b *testing.B) {
		measureInbox(b, func() error {
			it, err := d.GetItem(ctx, parent)
			if err != nil {
				return err
			}
			if _, err = d.GetThread(ctx, *it.ReplyThreadID); err != nil {
				return err
			}
			tabs, err := d.ListAllThreadItems(ctx, *it.ReplyThreadID)
			if err == nil && len(tabs) != 20 {
				b.Fatalf("got %d tabs, want 20", len(tabs))
			}
			return err
		})
	})
	for _, query := range []string{"synth", "design", "5991", "nohits", "ext:pdf", "ext:missing", "date:2026-02-10", "after:2026-02 before:2026-03", "after:2026-01", "type:tab_dump"} {
		b.Run("Search/"+query, func(b *testing.B) {
			measureInbox(b, func() error {
				items, err := d.Search(ctx, ParseSearchQuery(query))
				if err == nil && (len(items) == 0) != (query == "ext:missing" || query == "nohits") {
					b.Fatalf("unexpected result count: %d", len(items))
				}
				return err
			})
		})
	}
	b.Run("Reindex", func(b *testing.B) {
		measureInbox(b, func() error {
			tx, err := d.sql.BeginTx(ctx, nil)
			if err != nil {
				return err
			}
			defer tx.Rollback()
			return d.reindexItemTx(ctx, tx, parent)
		})
	})
	b.Run("TogglePin", func(b *testing.B) {
		var pinned bool
		measureInbox(b, func() error {
			pinned = !pinned
			_, _, err := d.UpdateItem(ctx, parent, UpdateItemInput{Pinned: &pinned}, "me")
			return err
		})
	})
	b.Run("CreateItem", func(b *testing.B) {
		measureInbox(b, func() error {
			_, _, err := d.CreateItem(ctx, CreateItemInput{ChannelID: channel.ID, Body: "New #design sketch https://example.org/sketch"})
			return err
		})
	})
}

func BenchmarkTaggedCorpus(b *testing.B) {
	d := benchmarkInbox(b)
	ctx := b.Context()
	measureInbox(b, func() error {
		docs, err := d.ListTaggedCorpus(ctx, "", 1500)
		if err == nil && len(docs) != 1500 {
			b.Fatalf("got %d docs, want 1500", len(docs))
		}
		return err
	})
}

func BenchmarkRecentWrites(b *testing.B) {
	d := benchmarkInbox(b)
	ctx := b.Context()
	ch, err := d.GetChannel(ctx, "general")
	if err != nil {
		b.Fatal(err)
	}
	tabs := make([]TabDumpTabInput, 128)
	for i := range tabs {
		tabs[i] = TabDumpTabInput{URL: "https://example.org/post/" + strconv.Itoa(i)}
	}
	if _, err := d.CreateTabDump(ctx, CreateTabDumpInput{ChannelID: ch.ID, Tabs: tabs}); err != nil {
		b.Fatal(err)
	}
	links, err := d.ListPendingLinks(ctx, len(tabs))
	if err != nil || len(links) != len(tabs) {
		b.Fatalf("pending links: %d, err %v", len(links), err)
	}
	b.Run("LinkReady", func(b *testing.B) {
		i := 0
		measureInbox(b, func() error {
			link := links[i%len(links)]
			i++
			_, err := d.UpdateLinkEmbed(ctx, link.ID, link.URL, link.Domain, "Synth design", "Article", "", "", "ready")
			return err
		})
	})
	item, _, err := d.CreateItem(ctx, CreateItemInput{ChannelID: ch.ID, Body: "Sketch"})
	if err != nil {
		b.Fatal(err)
	}
	b.Run("Edit", func(b *testing.B) {
		i := 0
		measureInbox(b, func() error {
			i++
			body := "Updated sketch " + strconv.Itoa(i)
			_, _, err := d.UpdateItem(ctx, item.ID, UpdateItemInput{Body: &body}, "me")
			return err
		})
	})
	b.Run("Tags", func(b *testing.B) {
		add, remove := []string{"synth"}, []string{"keys"}
		measureInbox(b, func() error {
			add, remove = remove, add
			_, _, err := d.ModifyItemTags(ctx, item.ID, add, remove, "manual", "me")
			return err
		})
	})
}
