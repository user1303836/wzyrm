package db

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestReadFieldsWhitelistAndAuthBoundaries(t *testing.T) {
	d := openTestDB(t)
	ctx := context.Background()

	general, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}
	secret, _, err := d.CreateChannel(ctx, CreateChannelInput{Name: "Secret", Slug: "secret"}, "owner")
	if err != nil {
		t.Fatal(err)
	}

	pubItem, _, err := d.CreateItem(ctx, CreateItemInput{
		ChannelID: general.ID,
		Body:      "public note https://example.com/policy",
		Attachments: []CreateAttachmentInput{{
			Kind: "document", StorageMode: "managed", StorageBackend: "local",
			Filename: "spec.pdf", MimeType: "application/pdf", SizeBytes: 12,
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.UpdateAttachmentExtractedText(ctx, pubItem.Attachments[0].ID, "extracted pdf text", "owner"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.UpdateLinkEmbedWithArticle(ctx, pubItem.Links[0].ID, "https://example.com/policy", "example.com", "Policy", "desc", "", "", "# Policy\nmd body", "plain article body", "ready"); err != nil {
		t.Fatal(err)
	}

	secItem, _, err := d.CreateItem(ctx, CreateItemInput{
		ChannelID: secret.ID,
		Body:      "classified launch code",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Reject any non-whitelisted column.
	for _, bad := range []string{"items.metadata_json", "attachments.filename", "link_embeds.title", "api_tokens.token_hash", "body"} {
		_, err := d.ReadFields(ctx, FieldReadAuth{Scopes: []string{"*"}}, []FieldReadRequest{
			{Field: bad, ItemID: pubItem.ID},
		})
		if !errors.Is(err, ErrInvalidField) {
			t.Fatalf("expected ErrInvalidField for %q, got %v", bad, err)
		}
	}

	// search:read alone MUST NOT grant detail field reads (#227).
	_, searchTok, err := d.CreateAPIToken(ctx, "search-only", []string{"search:read"}, "agent:search")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.ReadFields(ctx, FieldReadAuth{TokenID: searchTok.ID, Scopes: searchTok.Scopes}, []FieldReadRequest{
		{Field: FieldItemsBody, ItemID: pubItem.ID},
	}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden for search:read-only token, got %v", err)
	}

	// Scoped items:read:general reads general cleanly, returns opaque unavailable for secret.
	_, genTok, err := d.CreateAPIToken(ctx, "gen-reader", []string{"items:read:general"}, "agent:gen")
	if err != nil {
		t.Fatal(err)
	}
	resp, err := d.ReadFields(ctx, FieldReadAuth{TokenID: genTok.ID, Scopes: genTok.Scopes}, []FieldReadRequest{
		{Field: FieldItemsBody, ItemID: pubItem.ID},
		{Field: FieldLinkEmbedsArticleText, ItemID: pubItem.ID, LinkID: pubItem.Links[0].ID},
		{Field: FieldLinkEmbedsArticleMarkdown, ItemID: pubItem.ID, LinkID: pubItem.Links[0].ID},
		{Field: FieldAttachmentsExtractedText, ItemID: pubItem.ID, AttachmentID: pubItem.Attachments[0].ID},
		{Field: FieldItemsBody, ItemID: secItem.ID},
	})
	if err != nil {
		t.Fatalf("ReadFields: %v", err)
	}
	if len(resp.Results) != 5 {
		t.Fatalf("expected 5 results, got %d", len(resp.Results))
	}
	if resp.Results[0].Text != "public note https://example.com/policy" ||
		resp.Results[1].Text != "plain article body" ||
		resp.Results[2].Text != "# Policy\nmd body" ||
		resp.Results[3].Text != "extracted pdf text" {
		t.Fatalf("unexpected readable results: %+v", resp.Results[:4])
	}
	unavail := resp.Results[4]
	if unavail.Status != FieldStatusUnavailable || unavail.OctetLength != 0 || unavail.FieldSHA256 != "" || unavail.Text != "" {
		t.Fatalf("expected opaque unavailable for unauthorized channel, got %+v", unavail)
	}

	// Revoking token immediately blocks continuation/reads.
	if err := d.RevokeAPIToken(ctx, genTok.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.ReadFields(ctx, FieldReadAuth{TokenID: genTok.ID, Scopes: genTok.Scopes}, []FieldReadRequest{
		{Field: FieldItemsBody, ItemID: pubItem.ID},
	}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden after token revocation, got %v", err)
	}
}

func TestReadFieldsOctetLengthEmojiNULAndOversizedGuard(t *testing.T) {
	d := openTestDB(t)
	ctx := context.Background()

	ch, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}

	// #229/#247: 135,000 4-byte emoji = 135,000 SQL length() runes (< 512 KiB) but 540,000 octets (> 512 KiB).
	emojiBig := strings.Repeat("🔥", 135000)
	emojiItem, _, err := d.CreateItem(ctx, CreateItemInput{ChannelID: ch.ID, Body: emojiBig})
	if err != nil {
		t.Fatal(err)
	}

	// #229/#247: embedded U+0000 NUL with >512 KiB after NUL (SQL length() returns 2, octet_length returns 600,003).
	nulBig := "ab\x00" + strings.Repeat("x", 600000)
	nulBigItem, _, err := d.CreateItem(ctx, CreateItemInput{ChannelID: ch.ID, Body: nulBig})
	if err != nil {
		t.Fatal(err)
	}

	// Embedded U+0000 NUL under 512 KiB must return binary_or_invalid_utf8 (never silently truncated at NUL).
	nulSmallItem, _, err := d.CreateItem(ctx, CreateItemInput{ChannelID: ch.ID, Body: "ab\x00cd"})
	if err != nil {
		t.Fatal(err)
	}

	// Raw invalid UTF-8 bytes stored directly in SQLite column must return binary_or_invalid_utf8.
	invalidUTFItem, _, err := d.CreateItem(ctx, CreateItemInput{ChannelID: ch.ID, Body: "placeholder"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.sql.ExecContext(ctx, `UPDATE items SET body = ? WHERE id = ?`, []byte{'o', 'k', 0xff, 0xfe}, invalidUTFItem.ID); err != nil {
		t.Fatal(err)
	}

	// #250: 4 MiB field must be rejected pre-load with field_too_large and exact octet_length (zero full load).
	fourMiB := strings.Repeat("a", 4*1024*1024)
	fourMiBItem, _, err := d.CreateItem(ctx, CreateItemInput{
		ChannelID: ch.ID,
		Body:      "4 MiB doc",
		Attachments: []CreateAttachmentInput{{
			Kind: "document", StorageMode: "managed", StorageBackend: "local",
			Filename: "huge.txt", MimeType: "text/plain", SizeBytes: int64(len(fourMiB)),
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.sql.ExecContext(ctx, `UPDATE attachments SET extracted_text = ? WHERE id = ?`, fourMiB, fourMiBItem.Attachments[0].ID); err != nil {
		t.Fatal(err)
	}

	resp, err := d.ReadFields(ctx, FieldReadAuth{Scopes: []string{"*"}}, []FieldReadRequest{
		{Field: FieldItemsBody, ItemID: emojiItem.ID},
		{Field: FieldItemsBody, ItemID: nulBigItem.ID},
		{Field: FieldItemsBody, ItemID: nulSmallItem.ID},
		{Field: FieldItemsBody, ItemID: invalidUTFItem.ID},
		{Field: FieldAttachmentsExtractedText, ItemID: fourMiBItem.ID, AttachmentID: fourMiBItem.Attachments[0].ID},
	})
	if err != nil {
		t.Fatalf("ReadFields: %v", err)
	}

	if got := resp.Results[0]; got.Status != FieldStatusTooLarge || got.OctetLength != int64(len(emojiBig)) || got.Text != "" {
		t.Fatalf("emoji >512 KiB: got %+v, want field_too_large with octet_length=%d", got, len(emojiBig))
	}
	if got := resp.Results[1]; got.Status != FieldStatusTooLarge || got.OctetLength != int64(len(nulBig)) || got.Text != "" {
		t.Fatalf("NUL >512 KiB: got %+v, want field_too_large with octet_length=%d", got, len(nulBig))
	}
	if got := resp.Results[2]; got.Status != FieldStatusBinaryOrInvalidUTF || got.OctetLength != 5 || got.Text != "" {
		t.Fatalf("small NUL: got %+v, want binary_or_invalid_utf8 with octet_length=5", got)
	}
	if got := resp.Results[3]; got.Status != FieldStatusBinaryOrInvalidUTF || got.OctetLength != 4 || got.Text != "" {
		t.Fatalf("invalid UTF-8: got %+v, want binary_or_invalid_utf8 with octet_length=4", got)
	}
	if got := resp.Results[4]; got.Status != FieldStatusTooLarge || got.OctetLength != 4*1024*1024 || got.Text != "" {
		t.Fatalf("4 MiB #250 guard: got %+v, want field_too_large with octet_length=4194304", got)
	}
	// Pre-load guards must not charge oversized fields to scanned octets.
	if resp.ScannedOctets != 5+4 {
		t.Fatalf("expected ScannedOctets=9 (only small fields loaded), got %d", resp.ScannedOctets)
	}
}

func TestReadFieldsBatchBudgetUTF8PagingAndChangedGuard(t *testing.T) {
	d := openTestDB(t)
	ctx := context.Background()

	ch, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}

	// 1 MiB batch cap across three 400 KiB fields: first two load (800 KiB), third rejected pre-load.
	chunk400K := strings.Repeat("z", 400*1024)
	it1, _, err := d.CreateItem(ctx, CreateItemInput{ChannelID: ch.ID, Body: chunk400K})
	if err != nil {
		t.Fatal(err)
	}
	it2, _, err := d.CreateItem(ctx, CreateItemInput{ChannelID: ch.ID, Body: chunk400K})
	if err != nil {
		t.Fatal(err)
	}
	it3, _, err := d.CreateItem(ctx, CreateItemInput{ChannelID: ch.ID, Body: chunk400K})
	if err != nil {
		t.Fatal(err)
	}

	batchResp, err := d.ReadFields(ctx, FieldReadAuth{Scopes: []string{"*"}}, []FieldReadRequest{
		{Field: FieldItemsBody, ItemID: it1.ID, MaxBytes: 64},
		{Field: FieldItemsBody, ItemID: it2.ID, MaxBytes: 64},
		{Field: FieldItemsBody, ItemID: it3.ID, MaxBytes: 64},
	})
	if err != nil {
		t.Fatalf("batch ReadFields: %v", err)
	}
	if batchResp.Results[0].Status != FieldStatusOK || batchResp.Results[1].Status != FieldStatusOK {
		t.Fatalf("expected first two 400 KiB fields ok: %+v", batchResp.Results[:2])
	}
	if batchResp.Results[2].Status != FieldStatusTooLarge || batchResp.Results[2].Reason != "batch_cap_exceeded" {
		t.Fatalf("expected third 400 KiB field to trip 1 MiB batch cap, got %+v", batchResp.Results[2])
	}
	if batchResp.ScannedOctets != 800*1024 {
		t.Fatalf("expected ScannedOctets=%d, got %d", 800*1024, batchResp.ScannedOctets)
	}

	// UTF-8 rune-safe paging over multi-byte characters, continuation offset validation, and digest pinning.
	payload := "αβ" + "🔥🔥🔥" + "end"
	item, _, err := d.CreateItem(ctx, CreateItemInput{ChannelID: ch.ID, Body: payload})
	if err != nil {
		t.Fatal(err)
	}

	// Continuation without expected_field_sha256 must fail with ErrExpectedSHA256Req.
	if _, err := d.ReadFields(ctx, FieldReadAuth{Scopes: []string{"*"}}, []FieldReadRequest{
		{Field: FieldItemsBody, ItemID: item.ID, Offset: 2, MaxBytes: 8},
	}); !errors.Is(err, ErrExpectedSHA256Req) {
		t.Fatalf("expected ErrExpectedSHA256Req, got %v", err)
	}

	// Walk full text in 5-byte chunks (never splitting a 2-byte or 4-byte rune, never stalling).
	var rebuilt strings.Builder
	var digest string
	offset := 0
	for steps := 0; steps < 20; steps++ {
		r, err := d.ReadFields(ctx, FieldReadAuth{Scopes: []string{"*"}}, []FieldReadRequest{
			{Field: FieldItemsBody, ItemID: item.ID, Offset: offset, MaxBytes: 5, ExpectedFieldSHA256: digest},
		})
		if err != nil {
			t.Fatalf("step %d offset %d: %v", steps, offset, err)
		}
		got := r.Results[0]
		if got.Status != FieldStatusOK || !utf8.ValidString(got.Text) {
			t.Fatalf("unexpected chunk: %+v", got)
		}
		if got.NextOffset <= offset {
			t.Fatalf("zero-progress cursor at offset %d: %+v", offset, got)
		}
		digest = got.FieldSHA256
		rebuilt.WriteString(got.Text)
		offset = got.NextOffset
		if !got.HasMore {
			break
		}
		if !got.Partial || !r.Partial {
			t.Fatalf("expected partial=true on mid-field read: %+v", got)
		}
	}
	if rebuilt.String() != payload {
		t.Fatalf("rebuilt %q != %q", rebuilt.String(), payload)
	}

	// Continuation byte offset (byte 1 inside 2-byte 'α') must return ErrInvalidUTF8Offset.
	if _, err := d.ReadFields(ctx, FieldReadAuth{Scopes: []string{"*"}}, []FieldReadRequest{
		{Field: FieldItemsBody, ItemID: item.ID, Offset: 1, MaxBytes: 8, ExpectedFieldSHA256: digest},
	}); !errors.Is(err, ErrInvalidUTF8Offset) {
		t.Fatalf("expected ErrInvalidUTF8Offset on continuation byte, got %v", err)
	}

	// Mutating field invalidates continuation digest and returns status:"changed" (even if offset would now be out of range).
	newBody := "short"
	if _, _, err := d.UpdateItem(ctx, item.ID, UpdateItemInput{Body: &newBody}, "owner"); err != nil {
		t.Fatal(err)
	}
	changedResp, err := d.ReadFields(ctx, FieldReadAuth{Scopes: []string{"*"}}, []FieldReadRequest{
		{Field: FieldItemsBody, ItemID: item.ID, Offset: 12, MaxBytes: 8, ExpectedFieldSHA256: digest},
	})
	if err != nil {
		t.Fatalf("changed ReadFields: %v", err)
	}
	wantNewHash := sha256.Sum256([]byte(newBody))
	if got := changedResp.Results[0]; got.Status != FieldStatusChanged || got.FieldSHA256 != hex.EncodeToString(wantNewHash[:]) || got.Text != "" {
		t.Fatalf("expected changed status with updated sha256, got %+v", got)
	}

	// Expired unpinned item is unavailable; pinned item with past expiry remains readable.
	past := time.Now().UTC().Add(-time.Minute)
	expItem, _, err := d.CreateItem(ctx, CreateItemInput{ChannelID: ch.ID, Body: "ephemeral", ExpiresAt: &past})
	if err != nil {
		t.Fatal(err)
	}
	pinItem, _, err := d.CreateItem(ctx, CreateItemInput{ChannelID: ch.ID, Body: "pinned", Pinned: true, ExpiresAt: &past})
	if err != nil {
		t.Fatal(err)
	}
	expResp, err := d.ReadFields(ctx, FieldReadAuth{Scopes: []string{"*"}}, []FieldReadRequest{
		{Field: FieldItemsBody, ItemID: expItem.ID},
		{Field: FieldItemsBody, ItemID: pinItem.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	if expResp.Results[0].Status != FieldStatusUnavailable {
		t.Fatalf("expected expired unpinned item unavailable, got %+v", expResp.Results[0])
	}
	if expResp.Results[1].Status != FieldStatusOK || expResp.Results[1].Text != "pinned" {
		t.Fatalf("expected pinned item readable, got %+v", expResp.Results[1])
	}
}

func TestReadFieldsEmptyDeletedMismatchBoundaryAndRevokedDevice(t *testing.T) {
	d := openTestDB(t)
	ctx := context.Background()

	ch, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}

	// Empty body item (two attachments) must distinguish status:"empty" from "unavailable" when one attachment is deleted.
	emptyBodyItem, _, err := d.CreateItem(ctx, CreateItemInput{
		ChannelID: ch.ID,
		Body:      "",
		Attachments: []CreateAttachmentInput{
			{
				Kind: "document", StorageMode: "managed", StorageBackend: "local",
				Filename: "del.txt", MimeType: "text/plain", SizeBytes: 4,
			},
			{
				Kind: "document", StorageMode: "managed", StorageBackend: "local",
				Filename: "keep.txt", MimeType: "text/plain", SizeBytes: 4,
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.UpdateAttachmentExtractedText(ctx, emptyBodyItem.Attachments[0].ID, "to be deleted", "owner"); err != nil {
		t.Fatal(err)
	}
	// Soft-delete first attachment; deleted attachment returns unavailable while parent item stays live with empty body.
	if _, _, err := d.DeleteAttachment(ctx, emptyBodyItem.Attachments[0].ID, "owner"); err != nil {
		t.Fatal(err)
	}

	// Link item to test mismatched item_id + link_id.
	linkItem, _, err := d.CreateItem(ctx, CreateItemInput{
		ChannelID: ch.ID,
		Body:      "https://example.com/mismatch",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.UpdateLinkEmbedWithArticle(ctx, linkItem.Links[0].ID, "https://example.com/mismatch", "example.com", "T", "D", "", "", "# md", "txt", "ready"); err != nil {
		t.Fatal(err)
	}

	// Exact 512 KiB boundary allowed; 512 KiB + 1 rejected pre-load.
	exact512, _, err := d.CreateItem(ctx, CreateItemInput{ChannelID: ch.ID, Body: strings.Repeat("b", FieldReadMaxFieldBytes)})
	if err != nil {
		t.Fatal(err)
	}
	over512, _, err := d.CreateItem(ctx, CreateItemInput{ChannelID: ch.ID, Body: strings.Repeat("b", FieldReadMaxFieldBytes+1)})
	if err != nil {
		t.Fatal(err)
	}

	resp, err := d.ReadFields(ctx, FieldReadAuth{Scopes: []string{"*"}}, []FieldReadRequest{
		{Field: FieldItemsBody, ItemID: emptyBodyItem.ID},
		{Field: FieldAttachmentsExtractedText, ItemID: emptyBodyItem.ID, AttachmentID: emptyBodyItem.Attachments[0].ID},
		{Field: FieldLinkEmbedsArticleText, ItemID: emptyBodyItem.ID, LinkID: linkItem.Links[0].ID}, // wrong parent item_id
		{Field: FieldItemsBody, ItemID: exact512.ID, MaxBytes: 16},
		{Field: FieldItemsBody, ItemID: over512.ID, MaxBytes: 16},
	})
	if err != nil {
		t.Fatalf("ReadFields: %v", err)
	}
	if got := resp.Results[0]; got.Status != FieldStatusEmpty || got.OctetLength != 0 || got.FieldSHA256 == "" || got.Partial {
		t.Fatalf("expected status:empty for empty body, got %+v", got)
	}
	if got := resp.Results[1]; got.Status != FieldStatusUnavailable {
		t.Fatalf("expected status:unavailable for soft-deleted attachment, got %+v", got)
	}
	if got := resp.Results[2]; got.Status != FieldStatusUnavailable {
		t.Fatalf("expected status:unavailable for mismatched item_id/link_id, got %+v", got)
	}
	if got := resp.Results[3]; got.Status != FieldStatusOK || got.OctetLength != FieldReadMaxFieldBytes || !got.HasMore || !got.Partial {
		t.Fatalf("expected exact 512 KiB field ok/partial, got %+v", got)
	}
	if got := resp.Results[4]; got.Status != FieldStatusTooLarge || got.OctetLength != FieldReadMaxFieldBytes+1 {
		t.Fatalf("expected 512 KiB+1 field_too_large, got %+v", got)
	}

	// Revoked paired device session must return ErrForbidden inside tx.
	if _, err := d.sql.ExecContext(ctx, `INSERT INTO devices (id, name, kind, session_hash, created_at, revoked_at) VALUES ('dev-rev', 'Old Mac', 'desktop', 'hash-rev', ?, ?)`,
		formatSortableTime(time.Now().UTC()), formatSortableTime(time.Now().UTC())); err != nil {
		t.Fatal(err)
	}
	if _, err := d.ReadFields(ctx, FieldReadAuth{DeviceID: "dev-rev", Scopes: []string{"*"}}, []FieldReadRequest{
		{Field: FieldItemsBody, ItemID: linkItem.ID},
	}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden for revoked device session, got %v", err)
	}
}
