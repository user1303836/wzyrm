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
	if err != nil || reqSess.Status != "requested" || reqSess.DeviceKind != "android" {
		t.Fatalf("RequestPairing = %+v err=%v", reqSess, err)
	}

	// Wrong token on poll fails.
	if _, err := d.GetPairingSessionByToken(ctx, sess.ID, "wrong-token"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound for wrong token, got %v", err)
	}

	// Approve -> issues wzyrm_dev_ secret (hashed only in DB) and auto-enables require_device_pairing.
	appSess, dev, secret, err := d.ApprovePairingSession(ctx, sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if appSess.Status != "approved" || !strings.HasPrefix(secret, DeviceTokenPrefix) {
		t.Fatalf("unexpected approve result: sess=%+v secretPrefix=%v", appSess, strings.HasPrefix(secret, DeviceTokenPrefix))
	}
	if !d.RequireDevicePairing(ctx) {
		t.Fatal("expected require_device_pairing auto-enabled after first device paired")
	}

	var devHash string
	if err := d.sql.QueryRowContext(ctx, `SELECT session_hash FROM devices WHERE id = ?`, dev.ID).Scan(&devHash); err != nil {
		t.Fatal(err)
	}
	if devHash == secret || strings.Contains(devHash, secret) {
		t.Fatal("plaintext device secret leaked into SQLite")
	}

	// Claim once succeeds; second claim fails with ErrConflict.
	claimedSess, claimedDev, err := d.ClaimPairingSession(ctx, sess.ID, pairToken)
	if err != nil || claimedSess.Status != "claimed" || claimedDev.ID != dev.ID {
		t.Fatalf("ClaimPairingSession = %+v dev=%+v err=%v", claimedSess, claimedDev, err)
	}
	if _, _, err := d.ClaimPairingSession(ctx, sess.ID, pairToken); !errors.Is(err, ErrConflict) {
		t.Fatalf("second ClaimPairingSession = %v, want ErrConflict", err)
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
	if _, _, _, err := d.ApprovePairingSession(ctx, s2.ID); err != nil {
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
	if _, _, _, err := d.ApprovePairingSession(ctx, sDeny.ID); !errors.Is(err, ErrConflict) {
		t.Fatalf("Approve after Deny = %v, want ErrConflict", err)
	}
}
