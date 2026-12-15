package tools

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

type FFmpegArchive struct {
	URL, SHA256 string
}

type FFmpegInstaller struct {
	Archives []FFmpegArchive
	Client   *http.Client
}

func NewFFmpegInstaller() *FFmpegInstaller {
	return &FFmpegInstaller{
		Archives: ffmpegArchives(runtime.GOOS, runtime.GOARCH),
		Client: &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if req.URL.Scheme != "https" || len(via) >= 10 {
				return errors.New("invalid media tools redirect")
			}
			return nil
		}},
	}
}

// Pin the ZIPs themselves so a replaced build or checksum cannot change what we run.
func ffmpegArchives(goos, arch string) []FFmpegArchive {
	pair := func(path, ffmpeg, ffprobe string) []FFmpegArchive {
		base := "https://ffmpeg.martin-riedl.de/download/" + path
		return []FFmpegArchive{{base + "/ffmpeg.zip", ffmpeg}, {base + "/ffprobe.zip", ffprobe}}
	}
	switch goos + "/" + arch {
	case "darwin/arm64":
		return pair("macos/arm64/1795207104_9.1",
			"1f66e9a690a7f1c9e60b012379f8869c11818d1797f45b21dbb2f2564ba61ae1",
			"6ef2df5f575042923a28537ab37adf936f28bf3e7b85de23a1447ed447ec1dbd")
	case "darwin/amd64":
		return pair("macos/amd64/1795212433_9.1",
			"35b3d82cccc2c1d644d49d15f5e57eb913a08ef68f798042c90eecec62c51f1e",
			"41ca7b7cba7992e33f1da3f1bf54db8ec103a4d387b1bfac3162062e8b1074ad")
	case "linux/amd64":
		return pair("linux/amd64/1795205506_9.1",
			"707d4fa675932cc310e39e1506ac9224049786119689e345fed1c453a8a0896e",
			"5e4c53c9c86d6371027efa83d62c2cea00e02ded0234d8cc952d06c9259e4b33")
	case "linux/arm64":
		return pair("linux/arm64/1795204341_9.1",
			"e42242dd20b01cf9fe6cff1902b6e5e72be07c2b551d95abc8f332cdb0ff7d86",
			"a1561aa2136bce9f51dac9b13be4480466a3031f82907d551619dcdc3b867ccc")
	case "windows/amd64":
		return []FFmpegArchive{{
			"https://github.com/GyanD/codexffmpeg/releases/download/9.1/ffmpeg-9.1-essentials_build.zip",
			"b9bbbb3acece000cbeec994f856649354e52c773807841e78908374b24d658fd",
		}}
	}
	return nil
}

var (
	ErrUnsupportedFFmpeg  = errors.New("no managed audio and video tools for this platform")
	ErrIncompatibleFFmpeg = errors.New("downloaded media tool did not run")
)

func (i *FFmpegInstaller) Install(ctx context.Context, dataDir string) error {
	if len(i.Archives) == 0 {
		return ErrUnsupportedFFmpeg
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	bin := filepath.Join(dataDir, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(bin, ".media-tools-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)

	names := []string{"ffmpeg", "ffprobe"}
	if runtime.GOOS == "windows" {
		names = []string{"ffmpeg.exe", "ffprobe.exe"}
	}
	for _, archive := range i.Archives {
		if err := i.download(ctx, archive, stage, names); err != nil {
			return err
		}
	}
	for _, name := range names {
		path := filepath.Join(stage, name)
		probe, stop := context.WithTimeout(ctx, 5*time.Second)
		out, err := exec.CommandContext(probe, path, "-version").Output()
		stop()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil || !strings.HasPrefix(string(out), strings.TrimSuffix(name, ".exe")+" version ") {
			return fmt.Errorf("%w: %s", ErrIncompatibleFFmpeg, name)
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return commitFFmpegPair(stage, bin, names[0], names[1])
}

func (i *FFmpegInstaller) download(ctx context.Context, archive FFmpegArchive, stage string, names []string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, archive.URL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "wzyrm (+https://github.com/user1303836/wzyrm)")
	resp, err := i.Client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download media tools: HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength > maxBinaryBytes {
		return errors.New("media tools archive exceeds size limit")
	}
	f, err := os.CreateTemp(stage, "*.zip")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	digest := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, digest), io.LimitReader(resp.Body, maxBinaryBytes+1))
	if err != nil {
		return err
	}
	if n == 0 || n > maxBinaryBytes || hex.EncodeToString(digest.Sum(nil)) != archive.SHA256 {
		return errors.New("media tools archive failed SHA-256 verification")
	}
	r, err := zip.NewReader(f, n)
	if err != nil {
		return err
	}
	for _, entry := range r.File {
		for _, name := range names {
			if entry.Name == name || entry.Name == "ffmpeg-9.1-essentials_build/bin/"+name {
				if err := extractExecutable(entry, filepath.Join(stage, name)); err != nil {
					return err
				}
			}
		}
	}
	return ctx.Err()
}

func extractExecutable(entry *zip.File, path string) error {
	if !entry.Mode().IsRegular() || entry.UncompressedSize64 == 0 || entry.UncompressedSize64 > maxBinaryBytes {
		return errors.New("invalid media tool in archive")
	}
	src, err := entry.Open()
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	n, err := io.Copy(dst, io.LimitReader(src, maxBinaryBytes+1))
	closeErr := dst.Close()
	if err != nil {
		return err
	}
	if uint64(n) != entry.UncompressedSize64 {
		return errors.New("incomplete media tool in archive")
	}
	return closeErr
}

// Keep the first executable available for rollback until both atomic renames succeed.
func commitFFmpegPair(stage, bin, first, second string) error {
	dest := filepath.Join(bin, first)
	backup := filepath.Join(stage, "previous")
	err := os.Link(dest, backup)
	hadPrevious := err == nil
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if err := os.Rename(filepath.Join(stage, first), dest); err != nil {
		return err
	}
	if err := os.Rename(filepath.Join(stage, second), filepath.Join(bin, second)); err != nil {
		if hadPrevious {
			return errors.Join(err, os.Rename(backup, dest))
		}
		return errors.Join(err, os.Remove(dest))
	}
	return nil
}
