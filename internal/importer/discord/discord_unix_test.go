//go:build !windows

package discord

import (
	"context"
	"errors"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/user1303836/wzyrm/internal/importer"
)

func TestArchiveDoSLimitsFIFORejection(t *testing.T) {
	tmp := t.TempDir()
	ap := NewArchiveProvider(NewClient(ClientConfig{}))

	// FIFO special file rejected immediately without hanging!
	fifoPath := filepath.Join(tmp, "hang.json")
	if err := syscall.Mkfifo(fifoPath, 0o600); err != nil {
		t.Fatalf("mkfifo: %v", err)
	}
	if _, err := ap.Probe(context.Background(), importer.Credentials{Mode: importer.ModeArchiveJSON, ArchivePath: fifoPath}); !errors.Is(err, importer.ErrUnsafePath) {
		t.Fatalf("expected ErrUnsafePath for FIFO archive, got %v", err)
	}
	if _, _, err := openConfinedRootFile(tmp, "hang.json"); !errors.Is(err, importer.ErrUnsafePath) {
		t.Fatalf("expected ErrUnsafePath for FIFO in openConfinedRootFile, got %v", err)
	}
}
