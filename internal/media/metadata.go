package media

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"maps"
	"math"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	_ "golang.org/x/image/webp"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/model"
)

func FileExtension(filename string) string {
	return model.FileExtension(filename)
}

func FriendlyFileType(ext, mimeType string) string {
	return model.FriendlyFileType(ext, mimeType)
}

func friendlyImageFormat(format, ext, mimeType string) string {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "jpeg", "jpg":
		return "JPEG"
	case "png":
		return "PNG"
	case "webp":
		return "WebP"
	case "gif":
		return "GIF"
	}
	switch strings.ToLower(strings.TrimSpace(ext)) {
	case "jpg", "jpeg":
		return "JPEG"
	case "png":
		return "PNG"
	case "webp":
		return "WebP"
	case "gif":
		return "GIF"
	case "svg":
		return "SVG"
	case "heic":
		return "HEIC"
	case "heif":
		return "HEIF"
	case "avif":
		return "AVIF"
	}
	if strings.Contains(strings.ToLower(mimeType), "svg") {
		return "SVG"
	}
	return ""
}

func friendlyVideoCodec(codec string) string {
	switch strings.ToLower(strings.TrimSpace(codec)) {
	case "h264", "avc1":
		return "H.264"
	case "hevc", "h265", "hvc1", "hev1":
		return "HEVC"
	case "vp9":
		return "VP9"
	case "vp8":
		return "VP8"
	case "av1", "av01":
		return "AV1"
	case "prores":
		return "ProRes"
	case "mpeg4":
		return "MPEG-4"
	case "mjpeg":
		return "MJPEG"
	case "":
		return ""
	default:
		return strings.ToUpper(codec)
	}
}

func friendlyAudioCodec(codec string, bitDepth int) string {
	c := strings.ToLower(strings.TrimSpace(codec))
	switch {
	case c == "":
		return ""
	case strings.HasPrefix(c, "pcm_"):
		if bitDepth > 0 {
			return fmt.Sprintf("PCM %d-bit", bitDepth)
		}
		if strings.Contains(c, "24") {
			return "PCM 24-bit"
		}
		if strings.Contains(c, "32") || strings.Contains(c, "f32") {
			return "PCM 32-bit"
		}
		if strings.Contains(c, "16") {
			return "PCM 16-bit"
		}
		return "PCM"
	case c == "aac":
		return "AAC"
	case c == "mp3":
		return "MP3"
	case c == "flac":
		return "FLAC"
	case c == "alac":
		return "ALAC"
	case c == "opus":
		return "Opus"
	case c == "vorbis":
		return "Vorbis"
	case c == "ac3":
		return "AC-3"
	case c == "eac3":
		return "E-AC-3"
	default:
		return strings.ToUpper(codec)
	}
}

func friendlyContainer(formatName, ext string) string {
	ext = strings.ToLower(strings.TrimSpace(ext))
	switch ext {
	case "mp4", "m4v":
		return "MP4"
	case "m4a":
		return "M4A"
	case "mov":
		return "MOV"
	case "webm":
		return "WebM"
	case "mkv":
		return "MKV"
	case "wav", "wave":
		return "WAV"
	case "flac":
		return "FLAC"
	case "aif", "aiff":
		return "AIFF"
	case "mp3":
		return "MP3"
	case "ogg", "opus":
		return "Ogg"
	}
	fn := strings.ToLower(formatName)
	switch {
	case strings.Contains(fn, "matroska"):
		return "MKV"
	case strings.Contains(fn, "webm"):
		return "WebM"
	case strings.Contains(fn, "mp4"), strings.Contains(fn, "mov"):
		return "MP4"
	case strings.Contains(fn, "wav"):
		return "WAV"
	case strings.Contains(fn, "flac"):
		return "FLAC"
	case strings.Contains(fn, "mp3"):
		return "MP3"
	case strings.Contains(fn, "ogg"):
		return "Ogg"
	default:
		return ""
	}
}

func parseFrameRateRational(raw string) (float64, string) {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "0/0" || raw == "0" {
		return 0, ""
	}
	var fps float64
	normalized := raw
	if numStr, denStr, ok := strings.Cut(raw, "/"); ok {
		numStr = strings.TrimSpace(numStr)
		denStr = strings.TrimSpace(denStr)
		num, err1 := strconv.ParseFloat(numStr, 64)
		den, err2 := strconv.ParseFloat(denStr, 64)
		if err1 != nil || err2 != nil || math.IsNaN(num) || math.IsInf(num, 0) || math.IsNaN(den) || math.IsInf(den, 0) || den <= 0 || num <= 0 {
			return 0, ""
		}
		fps = num / den
		normalized = numStr + "/" + denStr
	} else {
		v, err := strconv.ParseFloat(raw, 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 {
			return 0, ""
		}
		fps = v
	}
	if math.IsNaN(fps) || math.IsInf(fps, 0) || fps > 1000 {
		return 0, ""
	}
	return math.Round(fps*100) / 100, normalized
}

func parseFrameRate(raw string) float64 {
	fps, _ := parseFrameRateRational(raw)
	return fps
}

type colorBucket struct {
	rSum, gSum, bSum uint32
	count            uint32
	score            float64
}

type paletteColor struct{ r, g, b float64 }

func (bk *colorBucket) average() paletteColor {
	return paletteColor{float64(bk.rSum) / float64(bk.count), float64(bk.gSum) / float64(bk.count), float64(bk.bSum) / float64(bk.count)}
}

func (bk *colorBucket) outranks(other *colorBucket) bool {
	if bk.score == 0 {
		return false
	}
	if other == nil {
		return true
	}
	if bk.score != other.score {
		return bk.score > other.score
	}
	return bk.count > other.count
}

// extractDominantColors computes 3-5 well-separated #rrggbb hex swatches in pure Go.
func extractDominantColors(img image.Image) []string {
	if img == nil {
		return nil
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil
	}
	stepX := max(1, w/48)
	stepY := max(1, h/48)

	// Four bits per channel, at most 95 samples on each axis.
	var buckets [1 << 12]colorBucket
	var slots [len(buckets)]uint16
	used := 0
	direct, _ := img.(image.RGBA64Image)
	for y := b.Min.Y; y < b.Max.Y; y += stepY {
		for x := b.Min.X; x < b.Max.X; x += stepX {
			var r, g, bl, a uint32
			if direct != nil {
				c := direct.RGBA64At(x, y)
				r, g, bl, a = uint32(c.R), uint32(c.G), uint32(c.B), uint32(c.A)
			} else {
				r, g, bl, a = img.At(x, y).RGBA()
			}
			if a>>8 < 128 {
				continue
			}
			key := (r>>12)<<8 | (g>>12)<<4 | (bl >> 12)
			slot := slots[key]
			if slot == 0 {
				used++
				slot = uint16(used)
				slots[key] = slot
			}
			bk := &buckets[slot-1]
			bk.rSum += r >> 8
			bk.gSum += g >> 8
			bk.bSum += bl >> 8
			bk.count++
		}
	}
	if used == 0 {
		return nil
	}
	for key := range used {
		bk := &buckets[key]
		avg := bk.average()
		maxC := max(avg.r, avg.g, avg.b)
		minC := min(avg.r, avg.g, avg.b)
		sat := 0.0
		if maxC > 0 {
			sat = (maxC - minC) / maxC
		}
		// Gently prefer saturated accents without drowning dominant neutrals.
		bk.score = float64(bk.count) * (1.0 + 0.35*sat)
	}
	chosen := make([]paletteColor, 0, 5)
	const minDistSq = 42.0 * 42.0

	for len(chosen) < 5 {
		var best *colorBucket
		var next paletteColor
		for key := range used {
			bk := &buckets[key]
			if !bk.outranks(best) {
				continue
			}
			cand := bk.average()
			for _, prev := range chosen {
				dr, dg, db := cand.r-prev.r, cand.g-prev.g, cand.b-prev.b
				if dr*dr+dg*dg+db*db < minDistSq {
					bk.score = 0
					break
				}
			}
			if bk.score > 0 {
				best, next = bk, cand
			}
		}
		if best == nil {
			break
		}
		chosen = append(chosen, next)
		best.score = 0
	}

	out := make([]string, 0, len(chosen))
	for _, c := range chosen {
		out = append(out, fmt.Sprintf("#%02x%02x%02x", clampByte(c.r), clampByte(c.g), clampByte(c.b)))
	}
	return out
}

func clampByte(v float64) uint8 {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return uint8(math.Round(v))
}

var musicKey = regexp.MustCompile(`(?i)^[a-g][#b♯♭]?\s*(m|maj(or)?|min(or)?)?$`)

func (m *probedMedia) readMusicTags(tags map[string]string) {
	for _, name := range slices.Sorted(maps.Keys(tags)) {
		value := strings.TrimSpace(tags[name])
		switch strings.ToLower(name) {
		case "tbpm", "bpm":
			bpm, err := strconv.ParseFloat(strings.TrimSpace(strings.TrimSuffix(strings.ToLower(value), "bpm")), 64)
			if err == nil && bpm >= 20 && bpm <= 400 && (m.BPM == 0 || strings.EqualFold(name, "tbpm")) {
				m.BPM = bpm
			}
		case "tkey", "initialkey", "initial key", "key":
			if len(value) <= 20 && musicKey.MatchString(value) && (m.MusicalKey == "" || strings.EqualFold(name, "tkey")) {
				m.MusicalKey = value
			}
		}
	}
}

func buildAudioMetadata(ext, mimeType string, m probedMedia) map[string]any {
	meta := map[string]any{
		"friendly_type": FriendlyFileType(ext, mimeType),
	}
	if ext != "" {
		meta["extension"] = ext
	}
	bd := 0
	if m.BitDepth != nil {
		bd = *m.BitDepth
	}
	if ac := friendlyAudioCodec(m.AudioCodec, bd); ac != "" {
		meta["audio_codec"] = ac
	}
	if m.BPM > 0 {
		meta["bpm"] = m.BPM
	}
	if m.MusicalKey != "" {
		meta["key"] = m.MusicalKey
	}
	if m.SampleRate != nil && *m.SampleRate > 0 {
		meta["sample_rate"] = *m.SampleRate
	}
	if m.AudioChannels != nil && *m.AudioChannels > 0 {
		meta["channels"] = *m.AudioChannels
	}
	if bd > 0 {
		meta["bit_depth"] = bd
	}
	if m.Bitrate > 0 {
		meta["bitrate"] = m.Bitrate
	}
	if cont := friendlyContainer(m.Container, ext); cont != "" {
		meta["container"] = cont
	}
	return meta
}

func buildVideoMetadata(ext, mimeType string, m probedMedia) map[string]any {
	meta := map[string]any{
		"friendly_type": FriendlyFileType(ext, mimeType),
	}
	if ext != "" {
		meta["extension"] = ext
	}
	if vc := friendlyVideoCodec(m.VideoCodec); vc != "" {
		meta["video_codec"] = vc
	}
	bd := 0
	if m.BitDepth != nil {
		bd = *m.BitDepth
	}
	if ac := friendlyAudioCodec(m.AudioCodec, bd); ac != "" {
		meta["audio_codec"] = ac
	}
	if m.FPS > 0 {
		meta["fps"] = m.FPS
	}
	if m.FrameRate != "" {
		meta["frame_rate"] = m.FrameRate
	}
	if m.Bitrate > 0 {
		meta["bitrate"] = m.Bitrate
	}
	if m.PixelFormat != "" {
		meta["pixel_format"] = m.PixelFormat
	}
	if m.SampleRate != nil && *m.SampleRate > 0 {
		meta["sample_rate"] = *m.SampleRate
	}
	if m.AudioChannels != nil && *m.AudioChannels > 0 {
		meta["channels"] = *m.AudioChannels
	}
	if cont := friendlyContainer(m.Container, ext); cont != "" {
		meta["container"] = cont
	}
	return meta
}

// Average small cells before comparing neighbors so resizing and JPEG noise change few bits.
func differenceHash(img image.Image) uint64 {
	b := img.Bounds()
	direct, _ := img.(image.RGBA64Image)
	var xs [9][8]int
	for col := range xs {
		for dx := range xs[col] {
			xs[col][dx] = b.Min.X + (16*col+2*dx+1)*b.Dx()/(16*9)
		}
	}
	var hash uint64
	for row := range 8 {
		var previous uint64
		for col := range xs {
			var sum uint64
			for dy := range 8 {
				y := b.Min.Y + (16*row+2*dy+1)*b.Dy()/(16*8)
				for _, x := range xs[col] {
					var r, g, bl uint32
					if direct != nil {
						r, g, bl, _ = direct.RGBA64At(x, y).RGBA()
					} else {
						r, g, bl, _ = img.At(x, y).RGBA()
					}
					sum += uint64(299*r + 587*g + 114*bl)
				}
			}
			if col > 0 {
				hash <<= 1
				if previous > sum+64*257*1000 {
					hash |= 1
				}
			}
			previous = sum
		}
	}
	return hash
}

func signature(img image.Image) model.ImageSignature {
	return model.ImageSignature{DHash: fmt.Sprintf("%016x", differenceHash(img)), Colors: extractDominantColors(img)}
}

func decodeVisual(f io.ReadSeeker) (image.Image, string, error) {
	cfg, _, err := image.DecodeConfig(f)
	if err != nil {
		return nil, "", err
	}
	if cfg.Height <= 0 || cfg.Width <= 0 || cfg.Width > 40_000_000/cfg.Height {
		return nil, "", fmt.Errorf("image exceeds 40 megapixels")
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, "", err
	}
	return image.Decode(f)
}

func DecodeSignature(f io.ReadSeeker) (model.ImageSignature, error) {
	img, _, err := decodeVisual(f)
	if err != nil {
		return model.ImageSignature{}, err
	}
	return signature(img), nil
}

func buildImageMetadata(ext, mimeType, format string, img image.Image) map[string]any {
	meta := map[string]any{
		"friendly_type": FriendlyFileType(ext, mimeType),
	}
	if ext != "" {
		meta["extension"] = ext
	}
	if f := friendlyImageFormat(format, ext, mimeType); f != "" {
		meta["format"] = f
	}
	if img != nil {
		sig := signature(img)
		meta["dhash"] = sig.DHash
		if len(sig.Colors) > 0 {
			meta["dominant_colors"] = sig.Colors
		}
	}
	return meta
}

func buildGenericFileMetadata(ext, mimeType string) map[string]any {
	meta := map[string]any{
		"friendly_type": FriendlyFileType(ext, mimeType),
	}
	if ext != "" {
		meta["extension"] = ext
	}
	return meta
}

// ExtractAttachmentMetadata lazily analyzes an attachment (extension/friendly type, image palette,
// or ffprobe codecs/fps/bitrate) and persists the result into attachments.metadata_json.
func (p *Processor) ExtractAttachmentMetadata(ctx context.Context, att *model.Attachment) (map[string]any, db.MediaMetaUpdate) {
	ext := FileExtension(att.Filename)
	var update db.MediaMetaUpdate

	switch att.Kind {
	case "image":
		var img image.Image
		var format string
		var wPtr, hPtr *int

		decodePath := ""
		if att.ThumbPath != "" {
			if _, err := os.Stat(att.ThumbPath); err == nil {
				decodePath = att.ThumbPath
			}
		}
		if p != nil && (decodePath == "" || att.Width == nil || att.Height == nil) {
			if inPath, err := p.ResolveInputPath(ctx, att); err == nil {
				if f, err := os.Open(inPath); err == nil {
					orientation, _ := imageProperties(f)
					if cfg, fmtName, decErr := image.DecodeConfig(f); decErr == nil {
						format = fmtName
						if (att.Width == nil || att.Height == nil) && cfg.Width > 0 {
							wv, hv := cfg.Width, cfg.Height
							if orientation >= 5 {
								wv, hv = hv, wv
							}
							wPtr, hPtr = &wv, &hv
						}
					}
					f.Close()
				}
				if decodePath == "" {
					decodePath = inPath
				}
			}
		}
		if decodePath != "" && !strings.Contains(strings.ToLower(att.MimeType), "svg") {
			if p != nil && decodePath != att.ThumbPath {
				if p.acquireImageSlot(ctx) != nil {
					return nil, update
				}
				defer p.releaseImageSlot()
			}
			if f, err := os.Open(decodePath); err == nil {
				decoded, fmtName, decErr := decodeVisual(f)
				f.Close()
				if decErr == nil {
					img = decoded
					if format == "" && decodePath != att.ThumbPath {
						format = fmtName
					}
				}
			}
		}
		meta := buildImageMetadata(ext, att.MimeType, format, img)
		update = db.MediaMetaUpdate{Width: wPtr, Height: hPtr, Metadata: meta}
		return meta, update

	case "audio":
		var probed probedMedia
		if p != nil && p.FFmpegPaths().FFprobe != "" {
			if inPath, err := p.ResolveInputPath(ctx, att); err == nil {
				pCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
				probed = p.probeMedia(pCtx, inPath)
				cancel()
			}
		}
		meta := buildAudioMetadata(ext, att.MimeType, probed)
		update = db.MediaMetaUpdate{
			DurationMs:    probed.DurationMs,
			SampleRate:    probed.SampleRate,
			BitDepth:      probed.BitDepth,
			AudioChannels: probed.AudioChannels,
			Metadata:      meta,
		}
		return meta, update

	case "video":
		var probed probedMedia
		if p != nil && p.FFmpegPaths().FFprobe != "" {
			if inPath, err := p.ResolveInputPath(ctx, att); err == nil {
				pCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
				probed = p.probeMedia(pCtx, inPath)
				cancel()
			}
		}
		meta := buildVideoMetadata(ext, att.MimeType, probed)
		update = db.MediaMetaUpdate{
			Width:         probed.Width,
			Height:        probed.Height,
			DurationMs:    probed.DurationMs,
			SampleRate:    probed.SampleRate,
			BitDepth:      probed.BitDepth,
			AudioChannels: probed.AudioChannels,
			Metadata:      meta,
		}
		return meta, update

	default:
		meta := buildGenericFileMetadata(ext, att.MimeType)
		update = db.MediaMetaUpdate{Metadata: meta}
		return meta, update
	}
}

// BackfillVisuals indexes a small batch on demand and reports if more results may appear.
func (p *Processor) BackfillVisuals(ctx context.Context) bool {
	if p == nil {
		return false
	}
	if !p.visualMu.TryLock() {
		return true
	}
	defer p.visualMu.Unlock()
	const batch = 6
	ids, err := p.db.UnhashedImages(ctx, p.visualAfter, batch+1)
	if err != nil {
		return false
	}
	for _, id := range ids[:min(batch, len(ids))] {
		att, err := p.db.GetAttachment(ctx, id)
		if err == nil && (att.ThumbPath != "" || att.StorageMode == "linked" || att.StorageBackend == "local") {
			p.ImageSignature(ctx, att)
		}
		if ctx.Err() != nil {
			return false
		}
		p.visualAfter = id
	}
	if len(ids) > batch {
		select {
		case p.visualWork <- struct{}{}:
		default:
		}
		return true
	}
	return false
}

func (p *Processor) visualWorker(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-p.visualWork:
			select {
			case <-ctx.Done():
				return
			case <-time.After(100 * time.Millisecond):
				p.BackfillVisuals(ctx)
			}
		}
	}
}

func (p *Processor) ImageSignature(ctx context.Context, att *model.Attachment) model.ImageSignature {
	meta := att.Metadata
	if p != nil && meta["dhash"] == nil {
		extracted, update := p.ExtractAttachmentMetadata(ctx, att)
		if extracted["dhash"] != nil {
			if colors := meta["dominant_colors"]; colors != nil {
				extracted["dominant_colors"] = colors
			}
			_ = p.db.SaveAttachmentMetadata(ctx, att.ID, update)
			meta = extracted
		}
	}
	// Fresh palettes are []string. Stored JSON decodes into []any.
	if hash, ok := meta["dhash"].(string); ok {
		switch colors := meta["dominant_colors"].(type) {
		case []string:
			return model.ImageSignature{BlobHash: att.BlobHash, DHash: hash, Colors: slices.Clone(colors)}
		case []any:
			if colors == nil {
				break
			}
			palette := make([]string, len(colors))
			for i, color := range colors {
				palette[i], _ = color.(string)
			}
			return model.ImageSignature{BlobHash: att.BlobHash, DHash: hash, Colors: palette}
		}
	}
	var sig model.ImageSignature
	data, _ := json.Marshal(meta)
	_ = json.Unmarshal(data, &sig)
	sig.BlobHash = att.BlobHash
	return sig
}
