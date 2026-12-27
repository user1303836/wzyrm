//go:build !windows

package main

import (
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestCLIImportRejectsFIFO(t *testing.T) {
	tmp := t.TempDir()
	c := NewClient("http://127.0.0.1:1", "", "cli-test")

	// Reject FIFO without opening/hanging.
	fifoPath := filepath.Join(tmp, "trap.fifo")
	if err := syscall.Mkfifo(fifoPath, 0o600); err != nil {
		t.Fatalf("mkfifo: %v", err)
	}
	if err := cmdImport(t.Context(), c, []string{"discord", "--file", fifoPath}, false); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("expected regular-file error for FIFO, got %v", err)
	}
}
