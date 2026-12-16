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

func (p *Processor) SliceVideo(ctx context.Context, inputPath, filename string, start, end int64, outDir string) (string, string, string, error) {
	clip, err := p.renderVideoClip(ctx, inputPath, filename, start, end, outDir, false)
	if err != nil {
		return "", "", "", err
	}
	return clip.Path, clip.Filename, "video/mp4", nil
}

type VideoClip struct {
	Path, Filename string
	EndMs          int64
	Width, Height  *int
	DurationMs     *int64
}

// StageVideoClip clamps the requested end to the current source. The caller owns the temp file.
func (p *Processor) StageVideoClip(ctx context.Context, inputPath, filename string, start, end int64) (*VideoClip, error) {
	return p.renderVideoClip(ctx, inputPath, filename, start, end, p.store.TempDir, true)
}

func (p *Processor) renderVideoClip(ctx context.Context, inputPath, filename string, start, end int64, outDir string, clampEnd bool) (*VideoClip, error) {
	if start < 0 || end <= start {
		return nil, ErrInvalidSliceRange
	}
	if !p.HasFFmpeg() || !filepath.IsAbs(inputPath) {
		return nil, ErrUnprocessableMedia
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	source := p.probeMedia(ctx, inputPath)
	if !source.OK || source.Width == nil || source.DurationMs == nil {
		return nil, ErrUnprocessableMedia
	}
	if clampEnd {
		end = min(end, *source.DurationMs)
	}
	if end <= start || end > *source.DurationMs {
		return nil, ErrInvalidSliceRange
	}
	f, err := os.CreateTemp(outDir, "clip-*.mp4")
	if err != nil {
		return nil, err
	}
	path := f.Name()
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return nil, err
	}
	// Seek before decoding, then re-encode so the export cannot include an earlier keyframe.
	cmd := exec.CommandContext(ctx, p.FFmpegPath(), "-nostdin", "-y", "-v", "error",
		"-ss", fmt.Sprintf("%dms", start), "-protocol_whitelist", "file", "-i", inputPath, "-t", fmt.Sprintf("%dms", end-start),
		"-map", "0:V:0", "-map", "0:a:0?", "-map_metadata", "-1", "-map_chapters", "-1",
		"-vf", "pad=ceil(iw/2)*2:ceil(ih/2)*2", "-c:v", "libx264", "-preset", "veryfast", "-crf", "18", "-pix_fmt", "yuv420p",
		"-c:a", "aac", "-movflags", "+faststart", path)
	if err := cmd.Run(); err != nil {
		_ = os.Remove(path)
		return nil, fmt.Errorf("%w: video trim failed", ErrUnprocessableMedia)
	}
	result := p.probeMedia(ctx, path)
	if !result.OK || result.Width == nil || result.DurationMs == nil || *result.DurationMs <= 0 {
		_ = os.Remove(path)
		return nil, ErrInvalidSliceRange
	}
	return &VideoClip{
		Path: path, Filename: clipFilename(filename, start, end), EndMs: end,
		Width: result.Width, Height: result.Height, DurationMs: result.DurationMs,
	}, nil
}
