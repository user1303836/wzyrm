package media

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFindBinaryRejectsNonexistentConfiguredPath(t *testing.T) {
	if got := FindBinary("/nonexistent/path/to/ffmpeg-missing", "ffmpeg"); got != "" {
		t.Fatalf("FindBinary nonexistent configured path = %q, want empty", got)
	}
	dir := t.TempDir()
	if got := FindBinary(dir, "ffmpeg"); got != "" {
		t.Fatalf("FindBinary directory configured path = %q, want empty", got)
	}
	bin := filepath.Join(dir, "fake-ffmpeg")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := FindBinary(bin, "ffmpeg"); got != bin {
		t.Fatalf("FindBinary existing configured path = %q, want %q", got, bin)
	}
}
