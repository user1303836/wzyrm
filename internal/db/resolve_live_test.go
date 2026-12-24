package db

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func openResolveTestDB(t *testing.T) *DB {
	t.Helper()
	d, err := Open(filepath.Join(t.TempDir(), "resolve.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

func TestExpiresAtNineDigitNormalizationAndMigration(t *testing.T) {
	ctx := t.Context()
	dbPath := filepath.Join(t.TempDir(), "expiry.db")
	d, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	ch, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}

	exp := time.Date(2026, 6, 1, 12, 0, 0, 200_000_000, time.UTC)
	it, _, err := d.CreateItem(ctx, CreateItemInput{
		ChannelID: ch.ID,
		Body:      "expiring",
		ExpiresAt: &exp,
	})
	if err != nil {
		t.Fatal(err)
	}
	var stored string
	if err := d.sql.QueryRowContext(ctx, `SELECT expires_at FROM items WHERE id = ?`, it.ID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	const wantNorm = "2026-06-01T12:00:00.200000000Z"
	if stored != wantNorm {
		t.Fatalf("stored expires_at = %q, want %q", stored, wantNorm)
	}

	// Simulate legacy variable-width RFC3339Nano written before Repair 2.
	if _, err := d.sql.ExecContext(ctx, `UPDATE items SET expires_at = ? WHERE id = ?`, "2026-06-01T12:00:00.2Z", it.ID); err != nil {
		t.Fatal(err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}

	d2, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer d2.Close()

	if err := d2.sql.QueryRowContext(ctx, `SELECT expires_at FROM items WHERE id = ?`, it.ID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored != wantNorm {
		t.Fatalf("migrated legacy expires_at = %q, want %q", stored, wantNorm)
	}
}

func TestResolveLiveExpiryBoundariesPinsAndLegacyFormat(t *testing.T) {
	d := openResolveTestDB(t)
	ctx := t.Context()
	ch, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}

	mkItem := func(body, rawExpiry string, pinned bool) string {
		it, _, err := d.CreateItem(ctx, CreateItemInput{ChannelID: ch.ID, Body: body, Pinned: pinned})
		if err != nil {
			t.Fatal(err)
		}
		if rawExpiry != "" {
			if _, err := d.sql.ExecContext(ctx, `UPDATE items SET expires_at = ?, pinned = ? WHERE id = ?`, rawExpiry, map[bool]int{true: 1}[pinned], it.ID); err != nil {
				t.Fatal(err)
			}
		}
		return it.ID
	}

	// #208: ".2Z" sorts after ".25Z" lexically, but 200ms <= 250ms must be expired.
	legacyExpired := mkItem("legacy-200ms", "2026-06-01T12:00:00.2Z", false)
	exactBound := mkItem("exact-250ms", "2026-06-01T12:00:00.250000000Z", false)
	oneNanoAfter := mkItem("live-250ms+1ns", "2026-06-01T12:00:00.250000001Z", false)
	wholeSecExpired := mkItem("whole-sec", "2026-06-01T12:00:00Z", false)
	pinnedPast := mkItem("pinned-past", "2026-06-01T12:00:00.2Z", true)
	corruptExpiry := mkItem("corrupt", "not-a-timestamp", false)
	pinnedCorrupt := mkItem("pinned-corrupt", "not-a-timestamp", true)

	evalNow := time.Date(2026, 6, 1, 12, 0, 0, 250_000_000, time.UTC)
	refs := []LiveRef{
		{ItemID: legacyExpired},
		{ItemID: exactBound},
		{ItemID: oneNanoAfter},
		{ItemID: wholeSecExpired},
		{ItemID: pinnedPast},
		{ItemID: corruptExpiry},
		{ItemID: pinnedCorrupt},
	}

	slots, err := d.ResolveLive(ctx, LiveScope{LocalOwner: true}, evalNow, refs)
	if err != nil {
		t.Fatal(err)
	}
	want := []LiveStatus{
		LiveStatusUnavailable, // .2Z <= .25Z
		LiveStatusUnavailable, // .250000000Z <= .25Z
		LiveStatusOK,          // .250000001Z > .25Z
		LiveStatusUnavailable, // 12:00:00Z <= .25Z
		LiveStatusOK,          // pinned exempt
		LiveStatusUnavailable, // malformed fails closed
		LiveStatusOK,          // pinned exempt
	}
	for i, w := range want {
		if slots[i].Ordinal != i || slots[i].Status != w {
			t.Fatalf("slot[%d] = %+v, want status=%s", i, slots[i], w)
		}
		if w == LiveStatusUnavailable && (slots[i].ItemID != "" || slots[i].ChannelSlug != "" || slots[i].Filename != "") {
			t.Fatalf("unavailable slot[%d] leaked metadata: %+v", i, slots[i])
		}
	}
}

func TestResolveLivePreservesDuplicateOrdinalsAndOpaqueGaps(t *testing.T) {
	d := openResolveTestDB(t)
	ctx := t.Context()
	gen, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}
	notes, err := d.GetChannel(ctx, "notes")
	if err != nil {
		t.Fatal(err)
	}

	sameHash := hex.EncodeToString(sha256.New().Sum(nil))
	leftItem, _, err := d.CreateItem(ctx, CreateItemInput{
		ChannelID: gen.ID,
		Body:      "left",
		Attachments: []CreateAttachmentInput{
			{Filename: "left.wav", StorageMode: "managed", BlobHash: sameHash, SizeBytes: 128, Kind: "audio"},
			{Filename: "linked.wav", StorageMode: "linked", LinkedPath: "/tmp/linked.wav", BlobHash: sameHash, SizeBytes: 128, Kind: "audio"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Identical bytes under a separate channel/grant must NEVER borrow left's rights.
	rightItem, _, err := d.CreateItem(ctx, CreateItemInput{
		ChannelID: notes.ID,
		Body:      "right-secret",
		Attachments: []CreateAttachmentInput{
			{Filename: "right-secret.wav", StorageMode: "managed", BlobHash: sameHash, SizeBytes: 128, Kind: "audio"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	_, tok, err := d.CreateAPIToken(ctx, "gen-only", []string{"items:read:general"}, "agent:gen")
	if err != nil {
		t.Fatal(err)
	}

	attLeft := leftItem.Attachments[0].ID
	attLinked := leftItem.Attachments[1].ID
	attRight := rightItem.Attachments[0].ID
	size128 := int64(128)
	size999 := int64(999)

	// [A, B, A, linked(RequireManaged), wrong-parent, wrong-size]
	refs := []LiveRef{
		{ItemID: leftItem.ID, AttachmentID: attLeft, ExpectedHash: sameHash, ExpectedSize: &size128, RequireManaged: true},
		{ItemID: rightItem.ID, AttachmentID: attRight, ExpectedHash: sameHash, ExpectedSize: &size128, RequireManaged: true},
		{ItemID: leftItem.ID, AttachmentID: attLeft, ExpectedHash: sameHash, ExpectedSize: &size128, RequireManaged: true},
		{ItemID: leftItem.ID, AttachmentID: attLinked, RequireManaged: true},
		{ItemID: leftItem.ID, AttachmentID: attRight},
		{ItemID: leftItem.ID, AttachmentID: attLeft, ExpectedSize: &size999},
	}

	slots, err := d.ResolveLive(ctx, LiveScope{IsToken: true, TokenID: tok.ID}, time.Now().UTC(), refs)
	if err != nil {
		t.Fatal(err)
	}
	if len(slots) != len(refs) {
		t.Fatalf("len(slots) = %d, want %d", len(slots), len(refs))
	}
	// Ordinals 0 and 2 are both A and both preserved!
	for _, idx := range []int{0, 2} {
		if slots[idx].Ordinal != idx || slots[idx].Status != LiveStatusOK || slots[idx].AttachmentID != attLeft || slots[idx].Filename != "left.wav" {
			t.Fatalf("slot[%d] = %+v, want OK left.wav", idx, slots[idx])
		}
	}
	// Ordinals 1, 3, 4, 5 must be opaque unavailable gaps with zero leaked metadata.
	for _, idx := range []int{1, 3, 4, 5} {
		s := slots[idx]
		if s.Ordinal != idx || s.Status != LiveStatusUnavailable {
			t.Fatalf("slot[%d] = %+v, want unavailable", idx, s)
		}
		if s.ItemID != "" || s.ChannelSlug != "" || s.AttachmentID != "" || s.Filename != "" || s.BlobHash != "" || s.SizeBytes != 0 {
			t.Fatalf("slot[%d] leaked metadata: %+v", idx, s)
		}
	}
}

func TestResolveLiveOnOpenTxNeverDeadlocksSetMaxOpenConns1(t *testing.T) {
	d := openResolveTestDB(t)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()

	ch, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}
	it, _, err := d.CreateItem(ctx, CreateItemInput{
		ChannelID:   ch.ID,
		Body:        "live",
		Attachments: []CreateAttachmentInput{{Filename: "a.wav", StorageMode: "managed", BlobHash: "abc", SizeBytes: 4, Kind: "audio"}},
	})
	if err != nil {
		t.Fatal(err)
	}

	_, tok, err := d.CreateAPIToken(ctx, "tok", []string{"items:read:general"}, "agent:tok")
	if err != nil {
		t.Fatal(err)
	}
	secret := DeviceTokenPrefix + "deadlocktestsecret"
	hash := sha256Hex(secret)
	devID := d.NewID()
	if _, err := d.sql.ExecContext(ctx, `
		INSERT INTO devices (id, name, kind, platform, session_hash, created_at)
		VALUES (?, 'Mac', 'desktop', 'darwin', ?, ?)
	`, devID, hash, formatSortableTime(time.Now().UTC())); err != nil {
		t.Fatal(err)
	}

	refs := []LiveRef{{ItemID: it.ID, AttachmentID: it.Attachments[0].ID}}

	// Run inside an already-open tx on the single-connection pool: calling d.sql here would deadlock until timeout.
	tx, err := d.sql.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	slotsTok, err := resolveLive(ctx, tx, LiveScope{IsToken: true, TokenID: tok.ID}, time.Now().UTC(), refs)
	if err != nil || len(slotsTok) != 1 || slotsTok[0].Status != LiveStatusOK {
		tx.Rollback()
		t.Fatalf("token resolveLive on open tx failed: slots=%+v err=%v", slotsTok, err)
	}
	slotsDev, err := resolveLive(ctx, tx, LiveScope{IsDevice: true, DeviceID: devID, DeviceSessionHash: hash}, time.Now().UTC(), refs)
	if err != nil || len(slotsDev) != 1 || slotsDev[0].Status != LiveStatusOK {
		tx.Rollback()
		t.Fatalf("device resolveLive on open tx failed: slots=%+v err=%v", slotsDev, err)
	}
	// Missing credential identity must fail closed, never widen access.
	if _, err := resolveLive(ctx, tx, LiveScope{IsToken: true}, time.Now().UTC(), refs); !errors.Is(err, ErrForbidden) {
		tx.Rollback()
		t.Fatalf("empty token identity err = %v, want ErrForbidden", err)
	}
	if _, err := resolveLive(ctx, tx, LiveScope{IsDevice: true}, time.Now().UTC(), refs); !errors.Is(err, ErrForbidden) {
		tx.Rollback()
		t.Fatalf("empty device identity err = %v, want ErrForbidden", err)
	}
	if _, err := resolveLive(ctx, tx, LiveScope{}, time.Now().UTC(), refs); !errors.Is(err, ErrForbidden) {
		tx.Rollback()
		t.Fatalf("empty scope err = %v, want ErrForbidden", err)
	}
	tx.Rollback()

	// Verify revocation is seen live on tx for both token and paired device.
	if err := d.RevokeAPIToken(ctx, tok.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.RevokeDevice(ctx, devID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.ResolveLive(ctx, LiveScope{IsToken: true, TokenID: tok.ID}, time.Now().UTC(), refs); !errors.Is(err, ErrForbidden) {
		t.Fatalf("revoked token err = %v, want ErrForbidden", err)
	}
	if _, err := d.ResolveLive(ctx, LiveScope{IsDevice: true, DeviceID: devID}, time.Now().UTC(), refs); !errors.Is(err, ErrForbidden) {
		t.Fatalf("revoked device err = %v, want ErrForbidden", err)
	}
}
