package db

import (
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func strPtr(s string) *string { return &s }

func TestMigrateAddsCategoryAndChannelSymbolColumns(t *testing.T) {
	ctx := t.Context()
	dbPath := filepath.Join(t.TempDir(), "legacy_symbols.db")

	rawConn, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	_, err = rawConn.Exec(`
		PRAGMA foreign_keys = ON;
		CREATE TABLE meta (key TEXT PRIMARY KEY, value TEXT NOT NULL);
		INSERT INTO meta (key, value) VALUES ('seq', '2'), ('schema_version', '8');
		CREATE TABLE categories (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			position INTEGER NOT NULL DEFAULT 0,
			collapsed INTEGER NOT NULL DEFAULT 0,
			created_at TEXT NOT NULL
		);
		CREATE TABLE channels (
			id TEXT PRIMARY KEY,
			slug TEXT NOT NULL UNIQUE,
			name TEXT NOT NULL,
			icon TEXT NOT NULL DEFAULT '',
			category_id TEXT REFERENCES categories(id) ON DELETE SET NULL,
			position INTEGER NOT NULL DEFAULT 0,
			kind TEXT NOT NULL DEFAULT 'stream',
			default_view TEXT NOT NULL DEFAULT 'stream',
			default_ttl_sec INTEGER,
			settings_json TEXT NOT NULL DEFAULT '{}',
			created_at TEXT NOT NULL
		);
		INSERT INTO categories (id, name, position, collapsed, created_at)
			VALUES ('cat1', 'Studio', 1, 0, '2026-01-01T00:00:00Z');
		INSERT INTO channels (id, slug, name, icon, category_id, position, created_at)
			VALUES ('ch1', 'general', 'general', '🎛️', 'cat1', 0, '2026-01-01T00:00:00Z'),
			       ('ch2', 'notes', 'notes', '', NULL, 1, '2026-01-01T00:00:00Z');
	`)
	if err != nil {
		rawConn.Close()
		t.Fatalf("seed legacy db: %v", err)
	}
	rawConn.Close()

	d, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open migrated db: %v", err)
	}

	cats, err := d.ListCategories(ctx)
	if err != nil || len(cats) != 1 {
		t.Fatalf("ListCategories: %+v, %v", cats, err)
	}
	if cats[0].ID != "cat1" || cats[0].Name != "Studio" || cats[0].Icon != "" || cats[0].Tint != "" {
		t.Fatalf("migrated category mismatch: %+v", cats[0])
	}

	ch1, err := d.GetChannel(ctx, "ch1")
	if err != nil {
		t.Fatalf("GetChannel(ch1): %v", err)
	}
	if ch1.Icon != "🎛️" || ch1.Tint != "" {
		t.Fatalf("migrated ch1 mismatch: %+v", ch1)
	}
	ch2, err := d.GetChannel(ctx, "ch2")
	if err != nil {
		t.Fatalf("GetChannel(ch2): %v", err)
	}
	if ch2.Icon != "" || ch2.Tint != "" {
		t.Fatalf("migrated ch2 mismatch: %+v", ch2)
	}

	updatedCat, changed, err := d.UpdateCategory(ctx, "cat1", UpdateCategoryInput{
		Icon: strPtr("bookshelf"),
		Tint: strPtr("amber"),
	})
	if err != nil || !changed || updatedCat.Icon != "bookshelf" || updatedCat.Tint != "amber" {
		t.Fatalf("UpdateCategory on migrated db: %+v changed=%v err=%v", updatedCat, changed, err)
	}
	updatedCh, _, err := d.UpdateChannel(ctx, "ch2", UpdateChannelInput{
		Icon: strPtr("waveform"),
		Tint: strPtr("teal"),
	}, "owner")
	if err != nil || updatedCh.Icon != "waveform" || updatedCh.Tint != "teal" {
		t.Fatalf("UpdateChannel on migrated db: %+v err=%v", updatedCh, err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}

	// Re-open to verify idempotent migration and persisted columns.
	d2, err := Open(dbPath)
	if err != nil {
		t.Fatalf("re-open migrated db: %v", err)
	}
	defer d2.Close()

	cats2, err := d2.ListCategories(ctx)
	if err != nil || len(cats2) != 1 || cats2[0].Icon != "bookshelf" || cats2[0].Tint != "amber" {
		t.Fatalf("persisted category after reopen: %+v, %v", cats2, err)
	}
	ch2After, err := d2.GetChannel(ctx, "ch2")
	if err != nil || ch2After.Icon != "waveform" || ch2After.Tint != "teal" {
		t.Fatalf("persisted channel after reopen: %+v, %v", ch2After, err)
	}
}

func TestSymbolIconAndTintValidation(t *testing.T) {
	for _, tc := range []struct {
		raw     string
		want    string
		wantErr bool
	}{
		{"", "", false},
		{"   ", "", false},
		{"bookshelf", "bookshelf", false},
		{"  chan-def-chamfer  ", "chan-def-chamfer", false},
		{"🅰", "🅰", false},
		{strings.Repeat("a", 64), strings.Repeat("a", 64), false},
		{strings.Repeat("a", 65), "", true},
		{strings.Repeat("é", 33), "", true}, // 66 UTF-8 bytes
		{"bad\nicon", "", true},
		{"bad\ricon", "", true},
		{"bad\ticon", "", true},
		{"bad\x00icon", "", true},
		{"icon\n", "", true},
		{string([]byte{0xff, 0xfe}), "", true},
	} {
		got, err := ValidateSymbolIcon(tc.raw)
		if tc.wantErr {
			if !errors.Is(err, ErrInvalidInput) {
				t.Errorf("ValidateSymbolIcon(%q): err=%v, want ErrInvalidInput", tc.raw, err)
			}
			continue
		}
		if err != nil || got != tc.want {
			t.Errorf("ValidateSymbolIcon(%q) = (%q, %v), want (%q, nil)", tc.raw, got, err, tc.want)
		}
	}

	validTints := []string{"", "amber", "coral", "sage", "teal", "sky", "violet", "rose"}
	for _, tint := range validTints {
		got, err := ValidateRowTint(tint)
		if err != nil || got != tint {
			t.Errorf("ValidateRowTint(%q) = (%q, %v), want (%q, nil)", tint, got, err, tint)
		}
	}
	for _, bad := range []string{"AMBER", " amber", "amber ", " ", "blue", "purple", "amber\n"} {
		if _, err := ValidateRowTint(bad); !errors.Is(err, ErrInvalidInput) {
			t.Errorf("ValidateRowTint(%q): err=%v, want ErrInvalidInput", bad, err)
		}
	}
}

func TestCategoryAndChannelIconTintCRUDAndClearSemantics(t *testing.T) {
	ctx := t.Context()
	d := openTestDB(t)

	// Category create with trimmed icon + tint.
	cat, err := d.CreateCategoryWithInput(ctx, CreateCategoryInput{
		Name:     "Audio",
		Icon:     "  bookshelf  ",
		Tint:     "sage",
		Position: 2,
	})
	if err != nil {
		t.Fatalf("CreateCategoryWithInput: %v", err)
	}
	if cat.Icon != "bookshelf" || cat.Tint != "sage" {
		t.Fatalf("created category = %+v", cat)
	}

	// Clear ONLY icon, preserve tint.
	cat, changed, err := d.UpdateCategory(ctx, cat.ID, UpdateCategoryInput{Icon: strPtr("")})
	if err != nil || !changed || cat.Icon != "" || cat.Tint != "sage" {
		t.Fatalf("clear category icon only: %+v changed=%v err=%v", cat, changed, err)
	}

	// Set icon again, then clear ONLY tint, preserve icon.
	cat, changed, err = d.UpdateCategory(ctx, cat.ID, UpdateCategoryInput{Icon: strPtr("  folder  ")})
	if err != nil || !changed || cat.Icon != "folder" || cat.Tint != "sage" {
		t.Fatalf("set category icon: %+v changed=%v err=%v", cat, changed, err)
	}
	cat, changed, err = d.UpdateCategory(ctx, cat.ID, UpdateCategoryInput{Tint: strPtr("")})
	if err != nil || !changed || cat.Icon != "folder" || cat.Tint != "" {
		t.Fatalf("clear category tint only: %+v changed=%v err=%v", cat, changed, err)
	}

	// Empty update is a no-op for existing category, ErrNotFound for missing.
	same, changed, err := d.UpdateCategory(ctx, cat.ID, UpdateCategoryInput{})
	if err != nil || changed || same.Icon != "folder" || same.Tint != "" {
		t.Fatalf("empty category update: %+v changed=%v err=%v", same, changed, err)
	}
	if _, _, err := d.UpdateCategory(ctx, "missing", UpdateCategoryInput{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing category update err=%v, want ErrNotFound", err)
	}

	// Invalid category updates fail cleanly without mutating state.
	if _, _, err := d.UpdateCategory(ctx, cat.ID, UpdateCategoryInput{
		Name: strPtr("Renamed"),
		Tint: strPtr("magenta"),
	}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("invalid category tint err=%v, want ErrInvalidInput", err)
	}
	cats, err := d.ListCategories(ctx)
	if err != nil || len(cats) != 1 || cats[0].Name != "Audio" || cats[0].Icon != "folder" || cats[0].Tint != "" {
		t.Fatalf("category mutated after invalid update: %+v, %v", cats, err)
	}

	// New channel defaults icon and tint to "" (never "#").
	defaultCh, _, err := d.CreateChannel(ctx, CreateChannelInput{Name: "Fresh"}, "owner")
	if err != nil {
		t.Fatalf("CreateChannel default: %v", err)
	}
	if defaultCh.Icon != "" || defaultCh.Tint != "" {
		t.Fatalf("expected empty default icon & tint, got icon=%q tint=%q", defaultCh.Icon, defaultCh.Tint)
	}

	// Channel create with trimmed icon + tint.
	styledCh, _, err := d.CreateChannel(ctx, CreateChannelInput{
		Name: "Synths",
		Icon: "  waveform  ",
		Tint: "violet",
	}, "owner")
	if err != nil {
		t.Fatalf("CreateChannel styled: %v", err)
	}
	if styledCh.Icon != "waveform" || styledCh.Tint != "violet" {
		t.Fatalf("styled channel = %+v", styledCh)
	}
	listed, err := d.ListChannels(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, c := range listed {
		if c.ID == styledCh.ID {
			found = true
			if c.Icon != "waveform" || c.Tint != "violet" {
				t.Fatalf("ListChannels mismatch: %+v", c)
			}
		}
	}
	if !found {
		t.Fatal("styled channel missing from ListChannels")
	}

	// Clear ONLY channel icon, preserve tint.
	updated, ev, err := d.UpdateChannel(ctx, styledCh.ID, UpdateChannelInput{Icon: strPtr("")}, "owner")
	if err != nil || ev == nil || updated.Icon != "" || updated.Tint != "violet" {
		t.Fatalf("clear channel icon only: ch=%+v ev=%v err=%v", updated, ev, err)
	}

	// Set icon again, then clear ONLY tint, preserve icon.
	updated, _, err = d.UpdateChannel(ctx, styledCh.ID, UpdateChannelInput{Icon: strPtr("  compass  ")}, "owner")
	if err != nil || updated.Icon != "compass" || updated.Tint != "violet" {
		t.Fatalf("set channel icon: %+v err=%v", updated, err)
	}
	updated, ev, err = d.UpdateChannel(ctx, styledCh.ID, UpdateChannelInput{Tint: strPtr("")}, "owner")
	if err != nil || ev == nil || updated.Icon != "compass" || updated.Tint != "" {
		t.Fatalf("clear channel tint only: ch=%+v ev=%v err=%v", updated, ev, err)
	}

	// Reject invalid tint & control-char icon.
	if _, _, err := d.UpdateChannel(ctx, styledCh.ID, UpdateChannelInput{Tint: strPtr("neon")}, "owner"); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("invalid channel tint err=%v, want ErrInvalidInput", err)
	}
	if _, _, err := d.UpdateChannel(ctx, styledCh.ID, UpdateChannelInput{Icon: strPtr("bad\nicon")}, "owner"); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("invalid channel icon err=%v, want ErrInvalidInput", err)
	}
}

func TestChannelMergePreservesAndOverridesIconAndTint(t *testing.T) {
	ctx := t.Context()
	d := openTestDB(t)

	// 1. New target inherits first non-empty icon and tint (or defaults to "").
	src1, _, err := d.CreateChannel(ctx, CreateChannelInput{Name: "m-one", Icon: "", Tint: "coral"}, "me")
	if err != nil {
		t.Fatal(err)
	}
	src2, _, err := d.CreateChannel(ctx, CreateChannelInput{Name: "m-two", Icon: "bookshelf", Tint: "sky"}, "me")
	if err != nil {
		t.Fatal(err)
	}
	preview, err := d.PreviewMergeChannels(ctx, MergeChannelsInput{
		SourceChannelIDs: []string{src1.ID, src2.ID},
		Name:             "merged-new",
	})
	if err != nil {
		t.Fatalf("PreviewMergeChannels: %v", err)
	}
	if len(preview.Sources) != 2 || preview.Sources[0].Tint != "coral" || preview.Sources[1].Icon != "bookshelf" || preview.Sources[1].Tint != "sky" {
		t.Fatalf("unexpected preview sources: %+v", preview.Sources)
	}

	res, _, _, err := d.MergeChannels(ctx, MergeChannelsInput{
		SourceChannelIDs: []string{src1.ID, src2.ID},
		Name:             "merged-new",
	}, "me")
	if err != nil {
		t.Fatalf("MergeChannels new target: %v", err)
	}
	if res.TargetChannel.Icon != "bookshelf" || res.TargetChannel.Tint != "coral" {
		t.Fatalf("expected inherited icon=bookshelf tint=coral, got %+v", res.TargetChannel)
	}

	// 2. Reused target preserves its own tint while allowing independent icon/tint overrides.
	src3, _, err := d.CreateChannel(ctx, CreateChannelInput{Name: "m-three", Icon: "spark", Tint: "rose"}, "me")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := d.MergeChannels(ctx, MergeChannelsInput{
		SourceChannelIDs: []string{res.TargetChannel.ID, src3.ID},
		Name:             "merged-new",
		Tint:             strPtr("invalid-hue"),
	}, "me"); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for bad merge tint, got %v", err)
	}

	res2, _, _, err := d.MergeChannels(ctx, MergeChannelsInput{
		SourceChannelIDs: []string{res.TargetChannel.ID, src3.ID},
		Name:             "merged-new",
		Icon:             strPtr(""),
	}, "me")
	if err != nil {
		t.Fatalf("MergeChannels reuse target: %v", err)
	}
	if !res2.ReusedTargetID || res2.TargetChannel.Icon != "" || res2.TargetChannel.Tint != "coral" {
		t.Fatalf("reused merge target mismatch: %+v", res2.TargetChannel)
	}

	// 3. Merging two untinted/default-icon channels produces empty "" defaults.
	plain1, _, _ := d.CreateChannel(ctx, CreateChannelInput{Name: "plain-a"}, "me")
	plain2, _, _ := d.CreateChannel(ctx, CreateChannelInput{Name: "plain-b"}, "me")
	res3, _, _, err := d.MergeChannels(ctx, MergeChannelsInput{
		SourceChannelIDs: []string{plain1.ID, plain2.ID},
		Name:             "plain-merged",
	}, "me")
	if err != nil {
		t.Fatalf("MergeChannels plain: %v", err)
	}
	if res3.TargetChannel.Icon != "" || res3.TargetChannel.Tint != "" {
		t.Fatalf("expected empty defaults on plain merge, got %+v", res3.TargetChannel)
	}
}
