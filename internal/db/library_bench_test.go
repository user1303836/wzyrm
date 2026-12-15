package db

import (
	"fmt"
	"path/filepath"
	"strconv"
	"testing"
)

func BenchmarkLibraryRetrieval(b *testing.B) {
	for _, size := range []int{1000, 10000, 50001} {
		b.Run(strconv.Itoa(size), func(b *testing.B) {
			d, err := Open(filepath.Join(b.TempDir(), "library.db"))
			if err != nil {
				b.Fatal(err)
			}
			b.Cleanup(func() { d.Close() })
			_, err = d.sql.Exec(`
				BEGIN;
				WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<?)
				INSERT INTO items(id,seq,channel_id,body,created_at,updated_at)
				SELECT printf('%026d',i),i,c.id,
					CASE WHEN i<=60 THEN 'retrievaltest' ELSE 'Studio bounce' END,
					strftime('%Y-%m-%dT%H:%M:%SZ','2025-01-01',i||' minutes'),'2026-01-01T00:00:00Z'
				FROM n JOIN channels c ON c.slug=CASE WHEN i%3=0 THEN 'notes' ELSE 'general' END;
				INSERT INTO attachments(id,item_id,kind,filename,size_bytes,created_at)
				SELECT 'a'||id,id,CASE WHEN seq=1 THEN 'file' ELSE 'audio' END,
					CASE seq WHEN 1 THEN 'Archive.ZIP' WHEN 2 THEN 'marimba_128bpm.wav'
						ELSE printf('loop_%d_90bpm_Am.wav',seq) END,
					CASE WHEN seq=1 THEN 1073741824 ELSE seq+1000 END,created_at FROM items;
				INSERT INTO items_fts(item_id,body,filenames)
				SELECT i.id,i.body,a.filename FROM items i JOIN attachments a ON a.item_id=i.id;
				UPDATE meta SET value='6' WHERE key='schema_version';
				COMMIT;`, size)
			if err != nil {
				b.Fatal(err)
			}
			ctx := b.Context()
			if err := d.migrateFileIndex(ctx); err != nil {
				b.Fatal(err)
			}
			zip, minBPM, maxBPM := "zip", 125.0, 130.0
			estimates := make(map[string]MusicInfo, 1000)
			for i := 1; i <= 1000; i++ {
				estimates[fmt.Sprintf("a%026d", i)] = MusicInfo{BPM: 110, Key: "F"}
			}
			for _, tc := range []struct {
				name  string
				query FileQuery
				count int
			}{
				{"FilesSize", FileQuery{Sort: "size_desc"}, size},
				{"FilesName", FileQuery{Sort: "name_asc"}, size},
				{"FilesExtension", FileQuery{Extension: &zip}, 1},
				{"FilesFilename", FileQuery{Filename: "marimba"}, 1},
				{"FilesSavedView", FileQuery{Scope: "type:audio"}, size - 1},
				{"Audio", FileQuery{Audio: true}, size - 1},
				{"AudioName", FileQuery{Audio: true, Sort: "name_asc"}, size - 1},
				{"AudioFirstLetter", FileQuery{Audio: true, Text: "m"}, size - 1},
				{"AudioQuery", FileQuery{Audio: true, Text: "marimba"}, 1},
				{"AudioBPM", FileQuery{Audio: true, MinBPM: &minBPM, MaxBPM: &maxBPM}, 1},
				{"AudioEstimates", FileQuery{Audio: true, Estimates: estimates}, size - 1},
			} {
				b.Run(tc.name, func(b *testing.B) {
					measureInbox(b, func() error {
						page, err := d.ListFiles(ctx, tc.query)
						if err == nil && (page.TotalCount != tc.count || len(page.Rows) != min(100, tc.count)) {
							return fmt.Errorf("got %d matches, %d rows", page.TotalCount, len(page.Rows))
						}
						return err
					})
				})
			}
			b.Run("QuickFind", func(b *testing.B) {
				q := ParseSearchQuery("retrievaltest")
				q.Limit = 40
				measureInbox(b, func() error {
					rows, total, err := d.SearchPage(ctx, q)
					if err == nil && (len(rows) != 40 || total != 60) {
						return fmt.Errorf("got %d of %d", len(rows), total)
					}
					return err
				})
			})
		})
	}
}
