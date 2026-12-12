package config

import (
	"path/filepath"
	"testing"
)

func TestSetDataDirReDerivesDefaultSubdirs(t *testing.T) {
	cfg := Default()
	cfg.Normalize()

	tmp := t.TempDir()
	cfg.SetDataDir(tmp)

	if cfg.DataDir != tmp {
		t.Fatalf("DataDir = %q, want %q", cfg.DataDir, tmp)
	}
	if want := filepath.Join(tmp, "blobs"); cfg.Storage.BlobDir != want {
		t.Fatalf("BlobDir = %q, want %q", cfg.Storage.BlobDir, want)
	}
	if want := filepath.Join(tmp, "tsnet"); cfg.Tailscale.StateDir != want {
		t.Fatalf("StateDir = %q, want %q", cfg.Tailscale.StateDir, want)
	}
}

func TestSetDataDirPreservesCustomBlobAndStateDirs(t *testing.T) {
	cfg := Default()
	customBlobs := filepath.Join(t.TempDir(), "custom-blobs")
	customState := filepath.Join(t.TempDir(), "custom-tsnet")
	cfg.Storage.BlobDir = customBlobs
	cfg.Tailscale.StateDir = customState
	cfg.Normalize()

	newData := t.TempDir()
	cfg.SetDataDir(newData)

	if cfg.DataDir != newData {
		t.Fatalf("DataDir = %q, want %q", cfg.DataDir, newData)
	}
	if cfg.Storage.BlobDir != customBlobs {
		t.Fatalf("expected custom BlobDir %q preserved, got %q", customBlobs, cfg.Storage.BlobDir)
	}
	if cfg.Tailscale.StateDir != customState {
		t.Fatalf("expected custom StateDir %q preserved, got %q", customState, cfg.Tailscale.StateDir)
	}
}
