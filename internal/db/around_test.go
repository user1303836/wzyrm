package db

import (
	"context"
	"errors"
	"fmt"
	"math"
	"testing"
	"time"
)

func TestListItemsAroundWindowsAndHydration(t *testing.T) {
	ctx := t.Context()
	d := openTestDB(t)
	general, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}
	audio, err := d.GetChannel(ctx, "audio")
	if err != nil {
		t.Fatal(err)
	}
	thread, _, err := d.CreateThread(ctx, audio.ID, nil, "Studio", "", "me")
	if err != nil {
		t.Fatal(err)
	}
	center := time.Date(2026, 12, 1, 23, 45, 0, 100000000, time.UTC)
	create := func(delta time.Duration, in CreateItemInput) string {
		t.Helper()
		if in.ChannelID == "" {
			in.ChannelID = general.ID
		}
		if in.Body == "" {
			in.Body = delta.String()
		}
		item, _, err := d.CreateItem(ctx, in)
		if err != nil {
			t.Fatal(err)
		}
		_, err = d.sql.ExecContext(ctx, "UPDATE items SET created_at=? WHERE id=?", center.Add(delta).Format(time.RFC3339Nano), item.ID)
		if err != nil {
			t.Fatal(err)
		}
		return item.ID
	}
	anchor := create(0, CreateItemInput{Body: "Anchor", SourceDevice: "Tablet"})
	const day = 24 * time.Hour
	for _, delta := range []time.Duration{7 * day, 15 * time.Minute, time.Hour, day} {
		create(delta, CreateItemInput{})
		create(-delta, CreateItemInput{})
	}
	create(7*day+time.Nanosecond, CreateItemInput{})
	create(-7*day-time.Nanosecond, CreateItemInput{})
	near := create(-time.Nanosecond, CreateItemInput{
		ChannelID: audio.ID, ThreadID: &thread.ID, SourceDevice: "Studio", Body: "https://example.org/notes #edit",
		Attachments: []CreateAttachmentInput{{Kind: "audio", Filename: "loop.wav", MimeType: "audio/wav", BlobHash: "testwave", Waveform: []float32{0, 0.5}}},
		RefItemIDs:  []string{anchor},
	})
	dump := create(time.Nanosecond, CreateItemInput{Metadata: map[string]any{"kind": "tab_dump", "total_tabs": 3}})
	deleted := create(5*time.Second, CreateItemInput{})
	if _, err := d.SoftDeleteItem(ctx, deleted, "me"); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		sec     int64
		perSide int
	}{{900, 2}, {3600, 3}, {86400, 4}, {604800, 5}} {
		t.Run(fmt.Sprint(tc.sec), func(t *testing.T) {
			result, err := d.ListItemsAround(ctx, anchor, tc.sec, 80)
			if err != nil {
				t.Fatal(err)
			}
			n := tc.perSide
			if result.Anchor.ID != anchor || result.Anchor.SourceDevice != "Tablet" || result.WindowSec != tc.sec ||
				len(result.Items) != 2*n+1 || result.BeforeCount != n || result.AfterCount != n ||
				result.Items[n].ID != anchor || result.HasEarlier || result.HasLater {
				t.Fatalf("got %d items, before=%d after=%d window=%d", len(result.Items), result.BeforeCount, result.AfterCount, result.WindowSec)
			}
			for i, it := range result.Items {
				if it.ID == deleted || it.CreatedAt.Sub(center).Abs() > time.Duration(tc.sec)*time.Second ||
					(i > 0 && !it.CreatedAt.After(result.Items[i-1].CreatedAt)) {
					t.Fatalf("unexpected item %d: %+v", i, it)
				}
			}
			file := result.Items[n-1]
			if file.ID != near || file.ChannelSlug != "audio" || file.ThreadID == nil || *file.ThreadID != thread.ID ||
				file.SourceDevice != "Studio" || len(file.Links) != 1 || file.Links[0].Domain != "example.org" ||
				len(file.Tags) != 1 || file.Tags[0].Name != "edit" || len(file.Attachments) != 1 ||
				file.Attachments[0].Filename != "loop.wav" || len(file.Attachments[0].Waveform) != 2 ||
				len(file.Refs) != 1 || file.Refs[0].Target == nil || file.Refs[0].Target.ID != anchor {
				t.Fatalf("incomplete hydration: %+v", file)
			}
			if it := result.Items[n+1]; it.ID != dump || it.Metadata["kind"] != "tab_dump" || it.Metadata["total_tabs"] != float64(3) {
				t.Fatalf("unexpected dump: %+v", it)
			}
		})
	}
	for _, id := range []string{"unknown", deleted} {
		if _, err := d.ListItemsAround(ctx, id, 0, 0); !errors.Is(err, ErrNotFound) {
			t.Fatalf("anchor %q: %v", id, err)
		}
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := d.ListItemsAround(canceled, anchor, 0, 0); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled request: %v", err)
	}
}

func TestListItemsAroundCentersDenseWindowsAndTies(t *testing.T) {
	d := openTestDB(t)
	_, err := d.sql.Exec(`
  WITH RECURSIVE nums(n) AS (VALUES(0) UNION ALL SELECT n+1 FROM nums WHERE n < 450)
  INSERT INTO items(id,seq,channel_id,created_at,updated_at)
  SELECT printf('%026d',n),451-n,c.id,
    CASE WHEN n%2=0 THEN '2026-06-01T12:00:00Z' ELSE '2026-06-01T12:00:00.000000000Z' END,
    '2026-06-01T12:00:01Z'
  FROM nums JOIN channels c ON c.slug='general'
 `)
	if err != nil {
		t.Fatal(err)
	}
	id := func(n int) string { return fmt.Sprintf("%026d", n) }
	for _, tc := range []struct {
		anchor, limit, before, after int
		sec, wantWindow              int64
	}{
		{220, 0, 40, 39, 0, 3600},
		{220, -1, 40, 39, -50, 60},
		{220, 1, 0, 0, 1, 60},
		{220, 2, 1, 0, 60, 60},
		{220, 7, 3, 3, 900, 900},
		{220, 80, 40, 39, 3600, 3600},
		{220, math.MaxInt, 100, 99, math.MaxInt64, 30 * 86400},
		{0, 9, 0, 8, 1, 60},
		{2, 11, 2, 8, 0, 3600},
		{449, 11, 9, 1, 3600, 3600},
		{450, 8, 7, 0, 3600, 3600},
	} {
		t.Run(fmt.Sprintf("anchor=%d/limit=%d", tc.anchor, tc.limit), func(t *testing.T) {
			result, err := d.ListItemsAround(t.Context(), id(tc.anchor), tc.sec, tc.limit)
			if err != nil {
				t.Fatal(err)
			}
			if result.BeforeCount != tc.before || result.AfterCount != tc.after || len(result.Items) != tc.before+1+tc.after ||
				result.HasEarlier != (tc.anchor > tc.before) || result.HasLater != (450-tc.anchor > tc.after) ||
				result.WindowSec != tc.wantWindow || result.Anchor.ID != id(tc.anchor) {
				t.Fatalf("before=%d after=%d hasEarlier=%t hasLater=%t window=%d", result.BeforeCount, result.AfterCount, result.HasEarlier, result.HasLater, result.WindowSec)
			}
			for i, item := range result.Items {
				if want := id(tc.anchor - tc.before + i); item.ID != want {
					t.Fatalf("item %d: got %s want %s", i, item.ID, want)
				}
			}
		})
	}
}

func BenchmarkListItemsAround(b *testing.B) {
	d := benchmarkInbox(b)
	anchor := fmt.Sprintf("%026d", 3000)
	for b.Loop() {
		page, err := d.ListItemsAround(b.Context(), anchor, 30*86400, 80)
		if err != nil {
			b.Fatal(err)
		}
		if len(page.Items) != 80 || page.Items[40].ID != anchor {
			b.Fatal("page is not centered")
		}
	}
}
