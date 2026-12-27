//go:build !windows

package importer

import (
	"errors"
	"path/filepath"
	"syscall"
	"testing"
)

func TestWave5ArchiveSecurityRejectsFIFO(t *testing.T) {
	tmp := t.TempDir()
	as := NewArchiveStore(tmp)
	as.SetDiskSpaceGuard(0, nil)

	// RegisterLocalPath must reject FIFOs / special files without opening/hanging.
	fifoPath := filepath.Join(tmp, "trap.fifo")
	if err := syscall.Mkfifo(fifoPath, 0o600); err != nil {
		t.Fatalf("mkfifo: %v", err)
	}
	if _, err := as.RegisterLocalPath(fifoPath, ""); !errors.Is(err, ErrUnsafePath) {
		t.Fatalf("expected ErrUnsafePath for FIFO local_path, got %v", err)
	}
}
