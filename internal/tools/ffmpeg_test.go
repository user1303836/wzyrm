package tools

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestFFmpegArchives(t *testing.T) {
	for _, platform := range []string{"darwin/arm64", "darwin/amd64", "linux/amd64", "linux/arm64", "windows/amd64"} {
		goos, arch, _ := strings.Cut(platform, "/")
		archives := ffmpegArchives(goos, arch)
		if len(archives) != 2 && !(goos == "windows" && len(archives) == 1) {
			t.Fatalf("invalid builds for %s: %v", platform, archives)
		}
		for _, a := range archives {
			if !strings.HasPrefix(a.URL, "https://") || !strings.HasSuffix(a.URL, ".zip") || !isHexDigest(a.SHA256) {
				t.Fatalf("invalid archive for %s: %v", platform, a)
			}
		}
	}
	if len(ffmpegArchives("freebsd", "riscv64")) != 0 {
		t.Fatal("unsupported platform selected a binary")
	}
	if err := (&FFmpegInstaller{}).Install(t.Context(), t.TempDir()); !errors.Is(err, ErrUnsupportedFFmpeg) {
		t.Fatal(err)
	}
}

func zipTools(t *testing.T, entries map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for name, body := range entries {
		entry, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func testFFmpegInstaller(t *testing.T, archives ...[]byte) *FFmpegInstaller {
	t.Helper()
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	i := &FFmpegInstaller{Client: srv.Client()}
	for index, raw := range archives {
		path := fmt.Sprintf("/%d.zip", index)
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(raw) })
		i.Archives = append(i.Archives, FFmpegArchive{srv.URL + path, fmt.Sprintf("%x", sha256.Sum256(raw))})
	}
	return i
}

func TestFFmpegInstallVerifiesAndCommitsBothBinaries(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses shell fixtures")
	}
	dir := t.TempDir()
	mp := "#!/bin/sh\necho ffmpeg version fixture\n"
	probe := "#!/bin/sh\necho ffprobe version fixture\n"
	i := testFFmpegInstaller(t, zipTools(t, map[string]string{"ffmpeg": mp}), zipTools(t, map[string]string{"ffprobe": probe}))
	if err := i.Install(t.Context(), dir); err != nil {
		t.Fatal(err)
	}
	check := func() {
		t.Helper()
		bin := filepath.Join(dir, "bin")
		for name, want := range map[string]string{"ffmpeg": mp, "ffprobe": probe} {
			path := filepath.Join(bin, name)
			if b, err := os.ReadFile(path); err != nil || string(b) != want || !isExecutableFile(path) {
				t.Fatalf("%s: %q, %v", name, b, err)
			}
		}
		if entries, err := os.ReadDir(bin); err != nil || len(entries) != 2 {
			t.Fatalf("staging files leaked: %v, %v", entries, err)
		}
	}
	check()
	update := zipTools(t, map[string]string{"ffmpeg": mp + "# updated\n"})
	for name, bad := range map[string][]byte{
		"truncated":     []byte("PK"),
		"missing":       zipTools(t, map[string]string{"../../ffprobe": probe}),
		"duplicate":     zipTools(t, map[string]string{"ffmpeg": mp, "ffprobe": probe}),
		"wrong program": zipTools(t, map[string]string{"ffprobe": mp}),
	} {
		t.Run(name, func(t *testing.T) {
			if err := testFFmpegInstaller(t, update, bad).Install(t.Context(), dir); err == nil {
				t.Fatal("accepted invalid archive")
			}
			check()
		})
	}
	i.Archives[1].SHA256 = strings.Repeat("0", 64)
	if err := i.Install(t.Context(), dir); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Fatalf("accepted mismatched checksum: %v", err)
	}
	check()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := i.Install(ctx, dir); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	check()
}

func TestFFmpegWindowsArchiveOnlyExtractsNamedExecutables(t *testing.T) {
	raw := zipTools(t, map[string]string{
		"ffmpeg-9.1-essentials_build/bin/ffmpeg.exe":  "mp",
		"ffmpeg-9.1-essentials_build/bin/ffprobe.exe": "probe",
		"ffmpeg-9.1-essentials_build/bin/ffplay.exe":  "play",
		"unrelated/ffmpeg.exe":                        "wrong",
	})
	i := testFFmpegInstaller(t, raw)
	stage := t.TempDir()
	if err := i.download(t.Context(), i.Archives[0], stage, []string{"ffmpeg.exe", "ffprobe.exe"}); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(stage)
	if err != nil || len(entries) != 2 || entries[0].Name() != "ffmpeg.exe" || entries[1].Name() != "ffprobe.exe" {
		t.Fatalf("unexpected files: %v, %v", entries, err)
	}
}

func TestFFmpegRejectsCorruptMemberEvenWhenArchiveDigestMatches(t *testing.T) {
	var payload bytes.Buffer
	zw := zip.NewWriter(&payload)
	f, err := zw.CreateHeader(&zip.FileHeader{Name: "ffmpeg", Method: zip.Store})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write([]byte("original executable")); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	raw := bytes.Replace(payload.Bytes(), []byte("original"), []byte("modified"), 1)
	i := testFFmpegInstaller(t, raw)
	if err := i.download(t.Context(), i.Archives[0], t.TempDir(), []string{"ffmpeg"}); !errors.Is(err, zip.ErrChecksum) {
		t.Fatalf("expected ZIP integrity failure, got %v", err)
	}
}

func TestFFmpegRejectsUnsafeArchiveEntriesBeforeExtraction(t *testing.T) {
	dst := filepath.Join(t.TempDir(), "ffprobe")
	for _, test := range []struct {
		size uint64
		mode os.FileMode
	}{
		{0, 0o755},
		{maxBinaryBytes + 1, 0o755},
		{10, os.ModeSymlink | 0o755},
	} {
		entry := &zip.File{}
		entry.SetMode(test.mode)
		entry.UncompressedSize64 = test.size
		if err := extractExecutable(entry, dst); err == nil {
			t.Fatalf("accepted unsafe entry: %+v", test)
		}
		if _, err := os.Stat(dst); !os.IsNotExist(err) {
			t.Fatalf("unexpected extracted file: %v", err)
		}
	}
}

func TestFFmpegRollbackIfSecondRenameFails(t *testing.T) {
	for _, upgrade := range []bool{true, false} {
		dir := t.TempDir()
		stage := filepath.Join(dir, "stage")
		if err := os.Mkdir(stage, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(stage, "ffmpeg"), []byte("new"), 0o755); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, "ffmpeg")
		if upgrade {
			if err := os.WriteFile(path, []byte("old"), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		if err := commitFFmpegPair(stage, dir, "ffmpeg", "ffprobe"); err == nil {
			t.Fatal("committed a partial pair")
		}
		b, err := os.ReadFile(path)
		if (upgrade && string(b) != "old") || (!upgrade && !os.IsNotExist(err)) {
			t.Fatalf("rollback: %q, %v", b, err)
		}
	}
}
