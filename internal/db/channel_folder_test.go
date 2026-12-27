package db

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/user1303836/wzyrm/internal/storage"
)

func TestChannelFolderMigrationAndSnapshots(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "hub.db")
	legacy, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer legacy.Close()
	post := recallPost(t, legacy, CreateItemInput{Body: "studio notes"})
	if _, err := legacy.sql.Exec(`UPDATE channels SET settings_json='{"layout":"list"}' WHERE id=?;
		DROP TABLE channel_local_folders; DROP INDEX idx_attachments_linked_path`, post.ChannelID); err != nil {
		t.Fatal(err)
	}
	before := filepath.Join(t.TempDir(), "before.db")
	if err := legacy.VacuumInto(ctx, before); err != nil {
		t.Fatal(err)
	}
	if err := legacy.Close(); err != nil {
		t.Fatal(err)
	}
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	check := func() {
		t.Helper()
		it, err := d.GetItem(ctx, post.ID)
		if err != nil || it.Body != post.Body {
			t.Fatal("lost existing post", err)
		}
		var settings string
		if err := d.sql.QueryRow("SELECT settings_json FROM channels WHERE id=?", post.ChannelID).Scan(&settings); err != nil || settings != `{"layout":"list"}` {
			t.Fatal("changed channel settings", settings, err)
		}
		if any, err := d.HasChannelFolders(ctx); err != nil || any {
			t.Fatal("unexpected folder binding", any, err)
		}
	}
	check()
	folder := storage.ChannelFolder{Path: t.TempDir(), Identity: "private-folder-identity"}
	_, ev, err := d.UpdateChannel(ctx, post.ChannelID, UpdateChannelInput{LocalFolder: &folder}, "owner")
	if err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(ev.Payload)
	if err != nil || strings.Contains(string(payload), "local_folder") || strings.Contains(string(payload), folder.Identity) {
		t.Fatalf("channel event exposed folder: %s (%v)", payload, err)
	}
	for _, kind := range []string{"backup", "handoff"} {
		snap := filepath.Join(t.TempDir(), kind+".db")
		if err := d.VacuumInto(ctx, snap); err != nil {
			t.Fatal(err)
		}
		switch kind {
		case "backup":
			err = PrepareBackup(ctx, snap, nil, nil)
		case "handoff":
			err = PrepareHandoff(ctx, snap, nil)
		}
		if err != nil {
			t.Fatal(err)
		}
		outgoing, err := Open(snap)
		if err != nil {
			t.Fatal(err)
		}
		any, err := outgoing.HasChannelFolders(ctx)
		outgoing.Close()
		if err != nil || any {
			t.Fatalf("%s carried a host folder: %v", kind, err)
		}
		if _, got, err := d.ChannelFolder(ctx, post.ChannelID); err != nil || got != folder {
			t.Fatal("changed live mapping", got, err)
		}
	}
	raw := filepath.Join(t.TempDir(), "raw.db")
	if err := d.VacuumInto(ctx, raw); err != nil {
		t.Fatal(err)
	}
	if _, err := d.ImportHandoff(ctx, raw, ""); err != nil {
		t.Fatal(err)
	}
	check()
	if _, err := d.RestoreFromSnapshot(ctx, before, ""); err != nil {
		t.Fatal(err)
	}
	check()
}

func TestChannelFolderRejectsStaleDestination(t *testing.T) {
	d := openTestDB(t)
	ctx := t.Context()
	channel, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}
	previous := storage.ChannelFolder{Path: t.TempDir(), Identity: "old"}
	for _, folder := range []storage.ChannelFolder{previous, {Path: previous.Path, Identity: "replacement"}} {
		if _, _, err := d.UpdateChannel(ctx, channel.ID, UpdateChannelInput{LocalFolder: &folder}, "owner"); err != nil {
			t.Fatal(err)
		}
	}
	att := CreateAttachmentInput{Filename: "note.txt", UploadFolder: &previous, StorageMode: "linked",
		LinkedPath: filepath.Join(previous.Path, "note.txt"), Kind: "file"}
	for _, importing := range []bool{false, true} {
		_, _, err := d.CreateItem(ctx, CreateItemInput{ChannelID: channel.ID, FolderImport: importing, Attachments: []CreateAttachmentInput{att}})
		if !errors.Is(err, ErrConflict) {
			t.Fatalf("accepted stale binding (import=%v): %v", importing, err)
		}
	}
	if page, err := d.ListItemsPage(ctx, ListItemsFilter{}); err != nil || page.TotalCount != 0 {
		t.Fatal(page, err)
	}
}
