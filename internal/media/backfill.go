package media

import (
	"context"
	"log"
	"os"
	"strings"
	"time"

	"github.com/user1303836/wzyrm/internal/model"
)

func (p *Processor) BackfillMedia() {
	if !p.enabled || !p.HasFFmpeg() {
		return
	}
	select {
	case p.backfill <- struct{}{}:
	default:
	}
}

func previewExists(path string) bool {
	if path == "" {
		return false
	}
	st, err := os.Stat(path)
	return err == nil && st.Mode().IsRegular() && st.Size() > 0
}

func needsMediaPreview(a *model.Attachment) bool {
	if a.DurationMs == nil || *a.DurationMs <= 0 {
		return true
	}
	audio, _ := a.Metadata["audio_codec"].(string)
	if a.Kind == "audio" || audio != "" || a.AudioChannels != nil || a.SampleRate != nil {
		if audio == "" || a.AudioChannels == nil || *a.AudioChannels <= 0 || a.SampleRate == nil || *a.SampleRate <= 0 {
			return true
		}
		lossless := strings.HasPrefix(audio, "PCM") || audio == "FLAC" || audio == "ALAC" || audio == "WAVPACK"
		if lossless && (a.BitDepth == nil || *a.BitDepth <= 0) {
			return true
		}
	}
	if a.Kind == "audio" {
		return len(a.Waveform) == 0
	}
	codec, _ := a.Metadata["video_codec"].(string)
	return codec == "" || a.Width == nil || *a.Width <= 0 || a.Height == nil || *a.Height <= 0 ||
		!previewExists(a.ThumbPath) || !hasVideoSprite(a)
}

func hasVideoSprite(a *model.Attachment) bool {
	return a.SpriteFrames != nil && *a.SpriteFrames > 0 &&
		strings.HasSuffix(a.SpritePath, SpriteFilenameSuffix) && previewExists(a.SpritePath)
}

// Process newest first, one at a time, keeping the upload queue free for new saves.
func (p *Processor) backfillMedia(ctx context.Context) {
	before := ""
	for ctx.Err() == nil {
		batch, err := p.db.MediaPreviewBatch(ctx, before)
		if err != nil {
			if ctx.Err() == nil {
				log.Printf("media: preview backfill: %v", err)
			}
			return
		}
		if len(batch) == 0 {
			return
		}
		for i := range batch {
			before = batch[i].ID
			if needsMediaPreview(&batch[i]) {
				p.ProcessAttachment(ctx, before)
			} else if i < len(batch)-1 {
				continue
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(100 * time.Millisecond):
			}
		}
	}
}
