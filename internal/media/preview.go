package media

import (
	"context"
	"encoding/hex"
	"errors"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/user1303836/wzyrm/internal/model"
)

const (
	DisplayVersion    = "display-v1"
	displayEdge       = 2400
	displayCacheBytes = 512 << 20
	displayCacheFiles = 2048
)

func (p *Processor) acquireImageSlot(ctx context.Context) error {
	select {
	case p.imageSlots <- struct{}{}:
		if err := ctx.Err(); err != nil {
			p.releaseImageSlot()
			return err
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (p *Processor) releaseImageSlot() { <-p.imageSlots }

func (p *Processor) imageJob(ctx context.Context, key string, render func() (string, error)) (string, error) {
	run := func() (any, error) {
		if err := p.acquireImageSlot(ctx); err != nil {
			return "", err
		}
		defer p.releaseImageSlot()
		return render()
	}
	for {
		result := p.imageJobs.DoChan(key, run)
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case out := <-result:
			// A canceled leader must not poison a still-visible pane waiting on the same hash.
			if out.Shared && ctx.Err() == nil && (errors.Is(out.Err, context.Canceled) || errors.Is(out.Err, context.DeadlineExceeded)) {
				continue
			}
			if out.Err != nil {
				return "", out.Err
			}
			return out.Val.(string), nil
		}
	}
}

func (p *Processor) displayBase(hash string) string {
	if len(hash) != 64 {
		return ""
	}
	if _, err := hex.DecodeString(hash); err != nil {
		return ""
	}
	return filepath.Join(p.store.DerivedDir, DisplayVersion, hash)
}

func cachedDisplay(base string) string {
	for _, ext := range []string{".jpg", ".png"} {
		if previewExists(base + ext) {
			return base + ext
		}
	}
	return ""
}

func (p *Processor) RemoveDisplayPreview(hash string) error {
	if base := p.displayBase(hash); base != "" {
		for _, ext := range []string{".jpg", ".png"} {
			if err := os.Remove(base + ext); err != nil && !os.IsNotExist(err) {
				return err
			}
		}
	}
	return nil
}

// DisplayPreview returns an empty path for pass-through images. A linked file
// can change outside the hub, so its caller owns a one-use temporary preview.
func (p *Processor) DisplayPreview(ctx context.Context, a *model.Attachment) (string, error) {
	if !a.SupportsDisplayPreview() {
		return "", nil
	}
	if a.StorageMode == "linked" {
		if err := p.acquireImageSlot(ctx); err != nil {
			return "", err
		}
		defer p.releaseImageSlot()
		return p.renderDisplay(ctx, a, "")
	}
	base := p.displayBase(a.BlobHash)
	if base == "" {
		return "", errors.New("invalid preview hash")
	}
	if path := cachedDisplay(base); path != "" {
		return path, nil
	}
	return p.imageJob(ctx, base, func() (string, error) {
		defer p.store.BeginIngest()()
		if path := cachedDisplay(base); path != "" {
			return path, nil
		}
		return p.renderDisplay(ctx, a, base)
	})
}

func (p *Processor) renderDisplay(ctx context.Context, a *model.Attachment, base string) (string, error) {
	src, size, err := p.store.OpenAttachment(ctx, a.StorageMode, a.BlobHash, a.LinkedPath)
	if err != nil {
		return "", err
	}
	defer src.Close()
	orientation, animated := imageProperties(src)
	if animated {
		return "", nil
	}
	cfg, err := imageConfig(src)
	if err != nil {
		return "", err
	}
	if !model.LargeImage(size, cfg.Width, cfg.Height) {
		return "", nil
	}
	img, _, err := decodeImage(ctx, src)
	if err != nil {
		return "", err
	}
	dst := oriented(resizeImage(img, displayEdge), orientation)
	if err := ctx.Err(); err != nil {
		return "", err
	}
	ext := ".jpg"
	if !dst.Opaque() {
		ext = ".png"
	}
	dir := p.store.TempDir
	if base != "" {
		dir = filepath.Dir(base)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return "", err
		}
	}
	tmp, err := os.CreateTemp(dir, ".preview-*"+ext)
	if err != nil {
		return "", err
	}
	if ext == ".png" {
		err = png.Encode(tmp, dst)
	} else {
		err = jpeg.Encode(tmp, dst, &jpeg.Options{Quality: 86})
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
		return "", err
	}
	if base == "" {
		return tmp.Name(), nil
	}
	p.cacheMu.Lock()
	defer p.cacheMu.Unlock()
	dest := base + ext
	if err := os.Rename(tmp.Name(), dest); err != nil {
		_ = os.Remove(tmp.Name())
		return "", err
	}
	pruneDisplays(dir, dest, displayCacheBytes, displayCacheFiles)
	return dest, nil
}

func pruneDisplays(dir, keep string, budget int64, limit int) {
	type entry struct {
		path     string
		size     int64
		modified time.Time
	}
	var files []entry
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if e.IsDir() || e.Name()[0] == '.' {
			continue
		}
		if info, err := e.Info(); err == nil {
			budget -= info.Size()
			limit--
			if path := filepath.Join(dir, e.Name()); path != keep {
				files = append(files, entry{path, info.Size(), info.ModTime()})
			}
		}
	}
	if budget >= 0 && limit >= 0 {
		return
	}
	slices.SortFunc(files, func(a, b entry) int { return a.modified.Compare(b.modified) })
	for _, file := range files {
		if err := os.Remove(file.path); err == nil {
			budget += file.size
			limit++
		}
		if budget >= 0 && limit >= 0 {
			break
		}
	}
}
