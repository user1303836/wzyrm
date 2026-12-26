package db

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestShareMigrationV7ToV8(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "legacy.db")
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ch, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}
	item, _, err := d.CreateItem(ctx, CreateItemInput{ChannelID: ch.ID, Body: "Old note", Metadata: map[string]any{"private": "hidden metadata"}})
	if err != nil {
		t.Fatal(err)
	}
	legacy, err := d.CreateShare(ctx, []string{item.ID}, "Kept", "owner", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.sql.Exec(`
		ALTER TABLE shares DROP COLUMN is_live;
		ALTER TABLE shares DROP COLUMN snapshot_json;
		UPDATE meta SET value='7' WHERE key='schema_version'`); err != nil {
		t.Fatal(err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}

	d, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	frozen, err := d.CreateShare(ctx, []string{item.ID}, "New", "owner", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	var snapshot string
	var live bool
	if err := d.sql.QueryRow("SELECT snapshot_json, is_live FROM shares WHERE id=?", frozen.ID).Scan(&snapshot, &live); err != nil || live || !strings.Contains(snapshot, "Old note") || strings.Contains(snapshot, "hidden metadata") {
		t.Fatalf("snapshot %q, live %v, err %v", snapshot, live, err)
	}
	edited := "Later edit"
	if _, _, err := d.UpdateItem(ctx, item.ID, UpdateItemInput{Body: &edited}, "owner"); err != nil {
		t.Fatal(err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		d, err = Open(path)
		if err != nil {
			t.Fatal(err)
		}
		if version, _, err := d.GetMeta(ctx, "schema_version"); err != nil || version != "9" {
			t.Fatal(version, err)
		}
		for _, tc := range []struct {
			token, body string
			live        bool
		}{{legacy.Token, edited, true}, {frozen.Token, item.Body, false}} {
			sh, err := d.GetShareByToken(ctx, tc.token)
			if err != nil || sh.Live != tc.live || sh.ItemIDs[0] != item.ID {
				t.Fatal(sh, err)
			}
			got, err := d.SharedItems(ctx, sh)
			if err != nil || len(got) != 1 || got[0].Body != tc.body {
				t.Fatal(got, err)
			}
		}
		if err := d.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestShareSnapshotRetention(t *testing.T) {
	ctx := t.Context()
	d := openTestDB(t)
	ch, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}
	item, _, err := d.CreateItem(ctx, CreateItemInput{ChannelID: ch.ID, Body: "Keep only while active"})
	if err != nil {
		t.Fatal(err)
	}
	for _, state := range []string{"revoked", "expired", "active"} {
		sh, err := d.CreateShare(ctx, []string{item.ID}, "", "owner", time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		switch state {
		case "revoked":
			err = d.RevokeShare(ctx, sh.ID)
		case "expired":
			_, err = d.sql.Exec("UPDATE shares SET expires_at='2000-01-01T00:00:00Z' WHERE id=?", sh.ID)
		}
		if err != nil {
			t.Fatal(err)
		}
		if _, err := d.SweepExpired(ctx); err != nil {
			t.Fatal(err)
		}
		got, err := d.GetShareByToken(ctx, sh.Token)
		if err != nil || got.Live || (len(got.Snapshot) > 0) != (state == "active") {
			t.Fatalf("%s: %+v, %v", state, got, err)
		}
	}
}
