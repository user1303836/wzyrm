package db

import (
	"context"
	"errors"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestDevicePairingDBLifecycleAndSecurity(t *testing.T) {
	ctx := context.Background()
	d, err := Open(filepath.Join(t.TempDir(), "wzyrm.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	// Fresh DB has 0 devices and require_device_pairing = false.
	if d.RequireDevicePairing(ctx) {
		t.Fatal("expected require_device_pairing=false on fresh DB")
	}

	pairToken, sess, err := d.CreatePairingSession(ctx, 5*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if len(pairToken) < 32 {
		t.Fatalf("expected strong pairToken, got len=%d", len(pairToken))
	}
	if !regexp.MustCompile(`^\d{3} \d{3}$`).MatchString(sess.VerifyCode) {
		t.Fatalf("unexpected verify_code format: %q", sess.VerifyCode)
	}

	// Token must never be stored in plaintext in SQLite.
	var storedHash string
	if err := d.sql.QueryRowContext(ctx, `SELECT token_hash FROM pairing_sessions WHERE id = ?`, sess.ID).Scan(&storedHash); err != nil {
		t.Fatal(err)
	}
	if storedHash == pairToken || strings.Contains(storedHash, pairToken) {
		t.Fatal("plaintext pair_token leaked into SQLite")
	}

	// Request pairing -> status becomes requested.
	reqSess, err := d.RequestPairing(ctx, pairToken, "Pixel 9 Pro", "android", "Android 16")
	if err != nil || reqSess.Status != "requested" || reqSess.State() != "waiting" || reqSess.DeviceKind != "android" {
		t.Fatalf("RequestPairing = %+v err=%v", reqSess, err)
	}

	// Wrong token on poll fails.
	if _, err := d.GetPairingSessionByToken(ctx, sess.ID, "wrong-token"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound for wrong token, got %v", err)
	}

	appSess, dev, err := d.ApprovePairingSession(ctx, sess.ID)
	if err != nil || appSess.Status != "approved" || appSess.State() != "approved" {
		t.Fatalf("approve = %+v, %v", appSess, err)
	}
	if !d.RequireDevicePairing(ctx) {
		t.Fatal("expected require_device_pairing auto-enabled after approval")
	}
	if devices, err := d.ListDevices(ctx); err != nil || len(devices) != 0 {
		t.Fatalf("approval registered a device before claim: %+v, %v", devices, err)
	}
	if _, _, secret, err := d.ClaimPairingSession(ctx, sess.ID, "wrong-token"); !errors.Is(err, ErrNotFound) || secret != "" {
		t.Fatal("a failed claim must leave the session available to its holder")
	}
	claimedSess, claimedDev, secret, err := d.ClaimPairingSession(ctx, sess.ID, pairToken)
	if err != nil || claimedSess.Status != "claimed" || claimedSess.State() != "connected" || claimedDev.ID != dev.ID || !strings.HasPrefix(secret, DeviceTokenPrefix) {
		t.Fatalf("ClaimPairingSession = %+v dev=%+v err=%v", claimedSess, claimedDev, err)
	}
	if _, _, _, err := d.ClaimPairingSession(ctx, sess.ID, pairToken); !errors.Is(err, ErrConflict) {
		t.Fatalf("second ClaimPairingSession = %v, want ErrConflict", err)
	}

	var devHash string
	if err := d.sql.QueryRowContext(ctx, `SELECT session_hash FROM devices WHERE id = ?`, dev.ID).Scan(&devHash); err != nil {
		t.Fatal(err)
	}
	if devHash == secret || strings.Contains(devHash, secret) {
		t.Fatal("plaintext device secret leaked into SQLite")
	}

	// Authenticate + rename + revoke.
	authed, err := d.AuthenticateDeviceSession(ctx, secret)
	if err != nil || authed.ID != dev.ID {
		t.Fatalf("AuthenticateDeviceSession = %+v err=%v", authed, err)
	}
	renamed, err := d.RenameDevice(ctx, dev.ID, "Studio Phone")
	if err != nil || renamed.Name != "Studio Phone" {
		t.Fatalf("RenameDevice = %+v err=%v", renamed, err)
	}
	if _, err := d.RevokeDevice(ctx, dev.ID); err != nil {
		t.Fatalf("RevokeDevice: %v", err)
	}
	if _, err := d.AuthenticateDeviceSession(ctx, secret); !errors.Is(err, ErrNotFound) {
		t.Fatalf("AuthenticateDeviceSession after revoke = %v, want ErrNotFound", err)
	}

	// Respect explicit user opt-out of require_device_pairing when pairing subsequent devices.
	if _, _, err := d.UpdateUserPrefs(ctx, map[string]any{"require_device_pairing": false}, "local-owner"); err != nil {
		t.Fatal(err)
	}
	pt2, s2, err := d.CreatePairingSession(ctx, 5*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.RequestPairing(ctx, pt2, "iPad Pro", "ios", "iPadOS"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.ApprovePairingSession(ctx, s2.ID); err != nil {
		t.Fatal(err)
	}
	if d.RequireDevicePairing(ctx) {
		t.Fatal("explicit require_device_pairing=false must not be overwritten on subsequent pairing")
	}

	// Expired pairing session returns ErrPairingExpired.
	ptExp, _, err := d.CreatePairingSession(ctx, 1*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond)
	if _, err := d.RequestPairing(ctx, ptExp, "Late Phone", "ios", "iOS"); !errors.Is(err, ErrPairingExpired) {
		t.Fatalf("expected ErrPairingExpired, got %v", err)
	}

	// Deny flow.
	ptDeny, sDeny, err := d.CreatePairingSession(ctx, 5*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.RequestPairing(ctx, ptDeny, "Stranger", "web", "Chrome"); err != nil {
		t.Fatal(err)
	}
	if denied, err := d.DenyPairingSession(ctx, sDeny.ID); err != nil || denied.Status != "denied" {
		t.Fatalf("DenyPairingSession = %+v err=%v", denied, err)
	}
	if _, _, err := d.ApprovePairingSession(ctx, sDeny.ID); !errors.Is(err, ErrConflict) {
		t.Fatalf("Approve after Deny = %v, want ErrConflict", err)
	}
}

func TestPairingApprovalSurvivesRestartAndClaimsExactlyOnce(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "library.db")
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	token, session, err := d.CreateNearbyPairingRequest(ctx, "Studio", "desktop", "macOS", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	_, reserved, err := d.ApprovePairingSession(ctx, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	d, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	resumed, err := d.RequestPairing(ctx, token, "Other", "web", "Linux")
	if err != nil || resumed.State() != "approved" || resumed.DeviceName != "Studio" {
		t.Fatalf("resume changed approval: %+v, %v", resumed, err)
	}

	type result struct {
		token string
		err   error
	}
	results := make(chan result, 5)
	for range cap(results) {
		go func() {
			_, _, secret, err := d.ClaimPairingSession(ctx, session.ID, token)
			results <- result{secret, err}
		}()
	}
	var winner string
	for range cap(results) {
		got := <-results
		if errors.Is(got.err, ErrConflict) && got.token == "" {
			continue
		}
		if got.err != nil || winner != "" || got.token == "" {
			t.Fatalf("unexpected claim result: %v", got.err)
		}
		winner = got.token
	}
	authed, err := d.AuthenticateDeviceSession(ctx, winner)
	if err != nil || authed.ID != reserved.ID || authed.Name != "Studio" || authed.LastSeenAt == nil {
		t.Fatalf("claimed device = %+v, %v", authed, err)
	}
}

func TestPairingExpiryIndependentOfPolling(t *testing.T) {
	d := openTestDB(t)
	ctx := t.Context()
	for _, poll := range []bool{false, true} {
		for _, action := range []string{"approve", "deny", "cancel approved"} {
			token, session, err := d.CreateNearbyPairingRequest(ctx, "Phone", "ios", "", time.Minute)
			if err != nil {
				t.Fatal(err)
			}
			if action == "cancel approved" {
				if _, _, err := d.ApprovePairingSession(ctx, session.ID); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := d.sql.ExecContext(ctx, "UPDATE pairing_sessions SET expires_at=? WHERE id=?", time.Unix(1, 0).UTC().Format(time.RFC3339Nano), session.ID); err != nil {
				t.Fatal(err)
			}
			if poll {
				if got, err := d.GetPairingSessionByToken(ctx, session.ID, token); err != nil || got.Status != "expired" {
					t.Fatal(got, err)
				}
			}
			if action == "approve" {
				_, _, err = d.ApprovePairingSession(ctx, session.ID)
			} else {
				_, err = d.DenyPairingSession(ctx, session.ID)
			}
			if !errors.Is(err, ErrPairingExpired) {
				t.Errorf("%s with poll=%t: got %v instead of expired", action, poll, err)
			}
			if got, err := d.GetPairingSession(ctx, session.ID); err != nil || got.Status != "expired" {
				t.Errorf("expiry replaced with a different state: %+v, %v", got, err)
			}
		}
	}
}

func TestPairingCancelledOrExpiredAfterApproval(t *testing.T) {
	ctx := t.Context()
	d, err := Open(filepath.Join(t.TempDir(), "library.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	for _, expire := range []bool{false, true} {
		token, session, err := d.CreateNearbyPairingRequest(ctx, "Phone", "ios", "", time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := d.ApprovePairingSession(ctx, session.ID); err != nil {
			t.Fatal(err)
		}
		want := ErrConflict
		if expire {
			_, err = d.sql.ExecContext(ctx, "UPDATE pairing_sessions SET expires_at = ? WHERE id = ?", time.Now().Add(-time.Hour).Format(time.RFC3339Nano), session.ID)
			want = ErrPairingExpired
		} else {
			_, err = d.DenyPairingSession(ctx, session.ID)
		}
		if err != nil {
			t.Fatal(err)
		}
		if _, _, token, err := d.ClaimPairingSession(ctx, session.ID, token); !errors.Is(err, want) || token != "" {
			t.Fatalf("claim after cancellation or expiry: %v, want %v", err, want)
		}
	}
	if devices, err := d.ListDevices(ctx); err != nil || len(devices) != 0 {
		t.Fatalf("abandoned approvals left devices: %+v, %v", devices, err)
	}
}

func TestLegacyApprovedPairingCannotReactivateRevokedOrUsedDevice(t *testing.T) {
	ctx := t.Context()
	d, err := Open(filepath.Join(t.TempDir(), "library.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	for _, state := range []string{"unused", "revoked", "used"} {
		token, session, err := d.CreateNearbyPairingRequest(ctx, "Phone", "ios", "", time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		_, dev, err := d.ApprovePairingSession(ctx, session.ID)
		if err != nil {
			t.Fatal(err)
		}
		legacy := DeviceTokenPrefix + dev.ID
		_, err = d.sql.ExecContext(ctx, `
			INSERT INTO devices (id, name, kind, platform, session_hash, created_at)
			VALUES (?, ?, ?, ?, ?, ?)
		`, dev.ID, dev.Name, dev.Kind, dev.Platform, sha256Hex(legacy), dev.CreatedAt.Format(time.RFC3339Nano))
		if err != nil {
			t.Fatal(err)
		}
		switch state {
		case "revoked":
			_, err = d.RevokeDevice(ctx, dev.ID)
		case "used":
			_, err = d.AuthenticateDeviceSession(ctx, legacy)
		}
		if err != nil {
			t.Fatal(err)
		}
		_, claimed, secret, err := d.ClaimPairingSession(ctx, session.ID, token)
		if state == "unused" {
			if err != nil || claimed.ID != dev.ID || secret == "" || secret == legacy {
				t.Fatalf("failed to upgrade unused approval: %v", err)
			}
			if _, err := d.AuthenticateDeviceSession(ctx, legacy); !errors.Is(err, ErrNotFound) {
				t.Fatal("old session still works after claim")
			}
		} else if !errors.Is(err, ErrConflict) || secret != "" {
			t.Fatalf("claim replaced %s legacy session: %v", state, err)
		}
	}
}

func TestRequestPairingByCodeLifecycleAndSecurity(t *testing.T) {
	ctx := t.Context()
	d := openTestDB(t)

	// NormalizeVerifyCode validation
	if digits, ok := NormalizeVerifyCode("482 910"); !ok || digits != "482910" {
		t.Fatalf("NormalizeVerifyCode spaced = %q, %v", digits, ok)
	}
	if digits, ok := NormalizeVerifyCode("482-910"); !ok || digits != "482910" {
		t.Fatalf("NormalizeVerifyCode dashed = %q, %v", digits, ok)
	}
	for _, bad := range []string{"", "12345", "1234567", "123abc", "482.910"} {
		if _, ok := NormalizeVerifyCode(bad); ok {
			t.Fatalf("NormalizeVerifyCode(%q) should fail", bad)
		}
	}

	origToken, sess, err := d.CreatePairingSession(ctx, 5*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	rawDigits, _ := NormalizeVerifyCode(sess.VerifyCode)

	// Match via 6-digit code transitions waiting -> requested and rotates to a fresh claimToken.
	claimToken, reqSess, err := d.RequestPairingByCode(ctx, rawDigits, "MacBook Pro", "desktop", "macOS")
	if err != nil || reqSess.ID != sess.ID || reqSess.Status != "requested" || claimToken == "" || claimToken == origToken {
		t.Fatalf("RequestPairingByCode = token=%q sess=%+v err=%v", claimToken, reqSess, err)
	}

	// Second caller guessing the SAME 6-digit code must NOT hijack the already-requested session.
	if tok2, _, err := d.RequestPairingByCode(ctx, sess.VerifyCode, "Attacker", "web", "Linux"); !errors.Is(err, ErrNotFound) || tok2 != "" {
		t.Fatalf("hijack attempt on requested session = tok=%q err=%v, want ErrNotFound", tok2, err)
	}

	// Code alone NEVER grants access; claim before owner approval fails.
	if _, _, secret, err := d.ClaimPairingSession(ctx, sess.ID, claimToken); !errors.Is(err, ErrConflict) || secret != "" {
		t.Fatalf("claim before approval = secret=%q err=%v, want ErrConflict", secret, err)
	}
	// Original QR token was rotated out when bound by code so only this requester can poll/claim.
	if _, err := d.GetPairingSessionByToken(ctx, sess.ID, origToken); !errors.Is(err, ErrNotFound) {
		t.Fatalf("old pair_token should no longer match after code bind, got %v", err)
	}

	// Owner approves -> only requester's claimToken can claim.
	if _, _, err := d.ApprovePairingSession(ctx, sess.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := d.ClaimPairingSession(ctx, sess.ID, rawDigits); !errors.Is(err, ErrNotFound) {
		t.Fatalf("verify_code alone must never claim session, got %v", err)
	}
	if _, _, _, err := d.ClaimPairingSession(ctx, sess.ID, origToken); !errors.Is(err, ErrNotFound) {
		t.Fatalf("original rotated token must not claim session, got %v", err)
	}
	claimedSess, dev, secret, err := d.ClaimPairingSession(ctx, sess.ID, claimToken)
	if err != nil || claimedSess.Status != "claimed" || dev.Name != "MacBook Pro" || !strings.HasPrefix(secret, DeviceTokenPrefix) {
		t.Fatalf("ClaimPairingSession = sess=%+v dev=%+v err=%v", claimedSess, dev, err)
	}

	// 5 failed code guesses must invalidate an active waiting session.
	_, sess2, err := d.CreatePairingSession(ctx, 5*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	wrongCode := "000000"
	if digits2, _ := NormalizeVerifyCode(sess2.VerifyCode); digits2 == wrongCode {
		wrongCode = "999999"
	}
	for i := 0; i < MaxPairingCodeAttempts; i++ {
		if _, _, err := d.RequestPairingByCode(ctx, wrongCode, "Guess", "web", ""); !errors.Is(err, ErrNotFound) {
			t.Fatalf("attempt %d: got %v, want ErrNotFound", i+1, err)
		}
	}
	// Session must now be invalidated so even the REAL code fails!
	after, err := d.GetPairingSession(ctx, sess2.ID)
	if err != nil || after.Status != "expired" {
		t.Fatalf("waiting session should expire after %d failed attempts, got %+v err=%v", MaxPairingCodeAttempts, after, err)
	}
	if _, _, err := d.RequestPairingByCode(ctx, sess2.VerifyCode, "Real", "desktop", "macOS"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("real code after session invalidation = %v, want ErrNotFound", err)
	}
}
