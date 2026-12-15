package media

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode"
)

func clipFilename(filename string, start, end int64) string {
	name := filepath.Base(strings.ReplaceAll(filename, `\`, "/"))
	name = strings.TrimSuffix(name, filepath.Ext(name))
	stem := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || strings.ContainsRune(`<>:"/\|?*`, r) {
			return '_'
		}
		return r
	}, name)
	stem = strings.Trim(stem, " .")
	if stem == "" {
		stem = "video"
	}
	return fmt.Sprintf("%s_clip_%d-%d.mp4", stem, start, end)
}

// Seek before decoding, then re-encode so the export cannot include an earlier keyframe.
func (p *Processor) SliceVideo(ctx context.Context, inputPath, filename string, start, end int64, outDir string) (string, string, string, error) {
	if start < 0 || end <= start {
		return "", "", "", ErrInvalidSliceRange
	}
	if !p.HasFFmpeg() || !filepath.IsAbs(inputPath) {
		return "", "", "", ErrUnprocessableMedia
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	source := p.probeMedia(ctx, inputPath)
	if !source.OK || source.Width == nil || source.DurationMs == nil {
		return "", "", "", ErrUnprocessableMedia
	}
	if end > *source.DurationMs {
		return "", "", "", ErrInvalidSliceRange
	}
	f, err := os.CreateTemp(outDir, "clip-*.mp4")
	if err != nil {
		return "", "", "", err
	}
	path := f.Name()
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return "", "", "", err
	}
	cmd := exec.CommandContext(ctx, p.FFmpegPath(), "-nostdin", "-y", "-v", "error",
		"-ss", fmt.Sprintf("%dms", start), "-protocol_whitelist", "file", "-i", inputPath, "-t", fmt.Sprintf("%dms", end-start),
		"-map", "0:v:0", "-map", "0:a:0?", "-map_metadata", "-1", "-map_chapters", "-1",
		"-vf", "pad=ceil(iw/2)*2:ceil(ih/2)*2", "-c:v", "libx264", "-preset", "veryfast", "-crf", "18", "-pix_fmt", "yuv420p",
		"-c:a", "aac", "-movflags", "+faststart", path)
	if err := cmd.Run(); err != nil {
		_ = os.Remove(path)
		return "", "", "", fmt.Errorf("%w: video trim failed", ErrUnprocessableMedia)
	}
	if result := p.probeMedia(ctx, path); !result.OK || result.Width == nil || result.DurationMs == nil || *result.DurationMs <= 0 {
		_ = os.Remove(path)
		return "", "", "", ErrInvalidSliceRange
	}
	return path, clipFilename(filename, start, end), "video/mp4", nil
}
