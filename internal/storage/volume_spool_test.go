package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/user1303836/wzyrm/internal/config"
)

func TestUnmountedVolumeProtectionAndOfflineSpoolReconnect(t *testing.T) {
	ctx := context.Background()
	base := t.TempDir()
	dataDir := filepath.Join(base, "data")
	unmountedBlobDir := filepath.Join(base, "Volumes", "StudioNAS", "blobs")

	cfg := config.Default()
	cfg.SetDataDir(dataDir)
	cfg.Storage.BlobDir = unmountedBlobDir
	cfg.Storage.VolumeID = "nas-studio-01"
	cfg.Storage.VolumeLabel = "Home NAS"

	mgr, err := NewManager(cfg)
	if err != nil {
		t.Fatalf("NewManager should start in offline spool mode when external volume unmounted: %v", err)
	}
	if !mgr.IsExternal() {
		t.Fatal("expected IsExternal() == true")
	}

	// CRITICAL: NewManager MUST NEVER create a phantom local directory on an unmounted path.
	if _, err := os.Stat(unmountedBlobDir); !os.IsNotExist(err) {
		t.Fatalf("phantom directory was created at unmounted path %s (err=%v)", unmountedBlobDir, err)
	}
	if _, err := os.Stat(filepath.Dir(unmountedBlobDir)); !os.IsNotExist(err) {
		t.Fatalf("phantom parent mount dir was created at %s (err=%v)", filepath.Dir(unmountedBlobDir), err)
	}

	snap := mgr.VolumeStatus(true)
	if snap.Available || snap.VolumeID != "nas-studio-01" || snap.VolumeLabel != "Home NAS" || snap.OfflineReason == "" || snap.FreeBytes != 0 {
		t.Fatalf("unexpected offline VolumeStatus: %+v", snap)
	}

	// 1. Write via Put, PutFromFile, and CommitTempFile while volume is unmounted -> must spool locally.
	payload1 := []byte("spooled-via-put-001")
	h1, s1, err := mgr.Store.Put(ctx, bytes.NewReader(payload1))
	if err != nil || s1 != int64(len(payload1)) {
		t.Fatalf("Put while offline: hash=%q size=%d err=%v", h1, s1, err)
	}

	srcFile := filepath.Join(base, "input.bin")
	payload2 := []byte("spooled-via-putfromfile-002")
	if err := os.WriteFile(srcFile, payload2, 0o644); err != nil {
		t.Fatal(err)
	}
	h2, s2, _, err := mgr.Store.PutFromFile(ctx, srcFile, true)
	if err != nil || s2 != int64(len(payload2)) {
		t.Fatalf("PutFromFile while offline: hash=%q size=%d err=%v", h2, s2, err)
	}

	tmpUpload := filepath.Join(mgr.TempDir, "chunked-upload.tmp")
	payload3 := []byte("spooled-via-commit-003")
	if err := os.WriteFile(tmpUpload, payload3, 0o644); err != nil {
		t.Fatal(err)
	}
	h3, s3, err := mgr.CommitTempFile(ctx, tmpUpload)
	if err != nil || s3 != int64(len(payload3)) {
		t.Fatalf("CommitTempFile while offline: hash=%q size=%d err=%v", h3, s3, err)
	}

	// Still ZERO phantom directory at unmountedBlobDir!
	if _, err := os.Stat(unmountedBlobDir); !os.IsNotExist(err) {
		t.Fatalf("phantom directory created after offline writes at %s", unmountedBlobDir)
	}

	// Reading spooled blobs works transparently while offline.
	for _, tc := range []struct {
		hash string
		want []byte
	}{{h1, payload1}, {h2, payload2}, {h3, payload3}} {
		rsc, sz, err := mgr.Store.Open(ctx, tc.hash)
		if err != nil {
			t.Fatalf("Open spooled %s: %v", tc.hash, err)
		}
		got, _ := io.ReadAll(rsc)
		rsc.Close()
		if sz != int64(len(tc.want)) || !bytes.Equal(got, tc.want) {
			t.Fatalf("spooled content mismatch for %s", tc.hash)
		}
		if lp, ok := mgr.Store.LocalPath(tc.hash); !ok || lp == "" {
			t.Fatalf("expected LocalPath for spooled blob %s", tc.hash)
		}
	}

	// Reading a missing/unspooled blob while offline reports ErrVolumeOffline.
	unspooledHash := "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
	if _, _, err := mgr.Store.Open(ctx, unspooledHash); !errors.Is(err, ErrVolumeOffline) {
		t.Fatalf("Open unspooled hash offline = %v, want ErrVolumeOffline", err)
	}

	snap = mgr.VolumeStatus(true)
	if snap.SpooledCount != 3 || snap.SpooledBytes != int64(len(payload1)+len(payload2)+len(payload3)) {
		t.Fatalf("expected 3 spooled blobs, got %+v", snap)
	}

	// 2. Empty directory at mount point WITHOUT .wzyrm-volume-id must be rejected!
	if err := os.MkdirAll(unmountedBlobDir, 0o755); err != nil {
		t.Fatal(err)
	}
	resMissing := mgr.Reconnect(ctx)
	if resMissing.Available || resMissing.FlushedCount != 0 || resMissing.SpooledCount != 3 {
		t.Fatalf("expected Reconnect to reject dir without marker, got %+v", resMissing)
	}

	// 3. Mismatched .wzyrm-volume-id must also be rejected!
	if err := WriteVolumeMarker(unmountedBlobDir, "wrong-nas-99"); err != nil {
		t.Fatal(err)
	}
	resWrong := mgr.Reconnect(ctx)
	if resWrong.Available || resWrong.FlushedCount != 0 || resWrong.SpooledCount != 3 {
		t.Fatalf("expected Reconnect to reject wrong marker, got %+v", resWrong)
	}

	// 4. Write matching marker + also pre-seed a corrupted copy of h1 on destination to prove SHA-256 verification repairs it!
	if err := WriteVolumeMarker(unmountedBlobDir, "nas-studio-01"); err != nil {
		t.Fatal(err)
	}
	corruptDst, _ := mgr.Local.BlobPath(h1)
	if err := os.MkdirAll(filepath.Dir(corruptDst), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(corruptDst, []byte("corrupted-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}

	resOK := mgr.Reconnect(ctx)
	if !resOK.Available || resOK.FlushedCount != 3 || resOK.SpooledCount != 0 || resOK.SpooledBytes != 0 {
		t.Fatalf("expected clean reconnect flush of 3 blobs, got %+v", resOK)
	}

	// Verify all 3 blobs exist in unmountedBlobDir with exact SHA-256 and spool is completely drained.
	for _, tc := range []struct {
		hash string
		want []byte
	}{{h1, payload1}, {h2, payload2}, {h3, payload3}} {
		if _, ok := mgr.Spool.LocalPath(tc.hash); ok {
			t.Fatalf("blob %s still present in spool after flush", tc.hash)
		}
		dst, err := mgr.Local.BlobPath(tc.hash)
		if err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(dst)
		if err != nil {
			t.Fatalf("read flushed blob %s: %v", dst, err)
		}
		sum := sha256.Sum256(got)
		if hex.EncodeToString(sum[:]) != tc.hash || !bytes.Equal(got, tc.want) {
			t.Fatalf("flushed blob %s failed SHA-256 / content verification", tc.hash)
		}
	}

	snapOnline := mgr.VolumeStatus(true)
	if !snapOnline.Available || snapOnline.FreeBytes <= 0 || snapOnline.SpooledCount != 0 {
		t.Fatalf("unexpected online VolumeStatus: %+v", snapOnline)
	}
}

func TestExternalAutoMarkerAndConcurrentSpoolRace(t *testing.T) {
	ctx := context.Background()
	base := t.TempDir()
	dataDir := filepath.Join(base, "data")
	extDir := filepath.Join(base, "ext-blobs")
	if err := os.MkdirAll(extDir, 0o755); err != nil {
		t.Fatal(err)
	}

	cfg := config.Default()
	cfg.SetDataDir(dataDir)
	cfg.Storage.BlobDir = extDir

	mgr, err := NewManager(cfg)
	if err != nil {
		t.Fatal(err)
	}
	snap := mgr.VolumeStatus(true)
	if !snap.Available || snap.VolumeID == "" {
		t.Fatalf("expected auto-initialized volume marker, got %+v", snap)
	}
	marker, err := ReadVolumeMarker(extDir)
	if err != nil || marker != snap.VolumeID {
		t.Fatalf("marker mismatch: file=%q status=%q err=%v", marker, snap.VolumeID, err)
	}

	// Simulate unmount leaving empty dir without marker -> must immediately go offline!
	if err := os.Remove(filepath.Join(extDir, VolumeMarkerFile)); err != nil {
		t.Fatal(err)
	}
	if s2 := mgr.VolumeStatus(true); s2.Available {
		t.Fatalf("expected offline after marker removed, got %+v", s2)
	}

	// Concurrent spooling + status + reconnect under -race
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			data := []byte{byte('a' + idx), byte('0' + idx), 'x', 'y'}
			h, _, err := mgr.Store.Put(ctx, bytes.NewReader(data))
			if err != nil {
				t.Errorf("concurrent Put: %v", err)
				return
			}
			if rsc, _, err := mgr.Store.Open(ctx, h); err == nil {
				_, _ = io.ReadAll(rsc)
				rsc.Close()
			}
			_ = mgr.VolumeStatus(true)
			_ = mgr.Reconnect(ctx)
		}(i)
	}
	wg.Wait()

	// Restore marker and flush everything cleanly.
	if err := WriteVolumeMarker(extDir, marker); err != nil {
		t.Fatal(err)
	}
	res := mgr.Reconnect(ctx)
	if !res.Available || res.FlushedCount != 6 || res.SpooledCount != 0 {
		t.Fatalf("expected 6 flushed blobs after restore, got %+v", res)
	}
}

func TestDiskFreeBytes(t *testing.T) {
	free, ok := DiskFreeBytes(t.TempDir())
	if !ok || free <= 0 {
		t.Fatalf("DiskFreeBytes(TempDir) = (%d, %v), want (>0, true)", free, ok)
	}
	if f2, ok2 := DiskFreeBytes(filepath.Join(t.TempDir(), "does-not-exist")); ok2 || f2 != 0 {
		t.Fatalf("DiskFreeBytes(nonexistent) = (%d, %v), want (0, false)", f2, ok2)
	}
}
