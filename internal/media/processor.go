package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"log"
	"maps"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	_ "golang.org/x/image/webp"
	"golang.org/x/sync/singleflight"

	"github.com/user1303836/wzyrm/internal/config"
	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/events"
	"github.com/user1303836/wzyrm/internal/model"
	"github.com/user1303836/wzyrm/internal/storage"
)

const (
	SpriteFrameCount     = 10
	SpriteFilenameSuffix = "_sprite_v3.jpg"
)

// LegacySpriteFilenameSuffixes lists older sprite filenames superseded by SpriteFilenameSuffix.
var LegacySpriteFilenameSuffixes = []string{"_sprite_v2.jpg", "_sprite.jpg"}

var (
	ErrInvalidSliceRange  = errors.New("slice range out of bounds")
	ErrUnprocessableMedia = errors.New("attachment has no playable audio stream")
)

type Processor struct {
	db          *db.DB
	store       *storage.Manager
	bus         *events.Bus
	toolsMu     sync.RWMutex
	tools       FFmpegPaths
	enabled     bool
	queue       chan string
	rebuild     chan struct{}
	backfill    chan struct{}
	visualMu    sync.Mutex
	visualAfter string
	visualWork  chan struct{}
	imageSlots  chan struct{}
	imageJobs   singleflight.Group
	cacheMu     sync.Mutex
}

func NewProcessor(cfg *config.Config, database *db.DB, store *storage.Manager, bus *events.Bus) *Processor {
	return &Processor{
		db:         database,
		store:      store,
		bus:        bus,
		tools:      ResolveFFmpeg(cfg),
		enabled:    cfg.Media.EnableProcessing,
		queue:      make(chan string, 256),
		rebuild:    make(chan struct{}, 1),
		backfill:   make(chan struct{}, 1),
		visualWork: make(chan struct{}, 1),
		imageSlots: make(chan struct{}, 2),
	}
}

func FindBinary(configured, name string) string {
	if configured != "" {
		if executable(configured) {
			return configured
		}
		if !strings.ContainsAny(configured, "/\\") {
			if p, err := exec.LookPath(configured); err == nil && p != "" {
				return p
			}
		}
		return ""
	}
	if p, err := exec.LookPath(name); err == nil && p != "" {
		return p
	}
	if runtime.GOOS == "darwin" || runtime.GOOS == "linux" {
		dirs := []string{"/opt/homebrew/bin", "/usr/local/bin", "/usr/bin"}
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			dirs = append(dirs,
				filepath.Join(home, ".local", "bin"),
				filepath.Join(home, "bin"),
				filepath.Join(home, ".pyenv", "shims"),
				filepath.Join(home, ".nix-profile", "bin"),
			)
		}
		for _, dir := range dirs {
			candidate := filepath.Join(dir, name)
			if executable(candidate) {
				return candidate
			}
		}
	}
	return ""
}

func executable(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.Mode().IsRegular() && (runtime.GOOS == "windows" || st.Mode().Perm()&0o111 != 0)
}

type FFmpegPaths struct {
	FFmpeg, FFprobe string
	Managed         bool
}

func ResolveFFmpeg(cfg *config.Config) FFmpegPaths {
	resolve := func(configured, name string) (string, bool) {
		configured = strings.TrimSpace(configured)
		if configured != "" {
			if path := FindBinary(configured, name); path != "" {
				return path, false
			}
		}
		managed := filepath.Join(cfg.DataDir, "bin", name)
		if runtime.GOOS == "windows" {
			managed += ".exe"
		}
		if executable(managed) {
			return managed, true
		}
		// A broken explicit override must not silently run an unrelated PATH binary.
		if configured != "" {
			return "", false
		}
		return FindBinary("", name), false
	}
	ffmpeg, managed := resolve(cfg.Media.FFmpegPath, "ffmpeg")
	ffprobe, probeManaged := resolve(cfg.Media.FFprobePath, "ffprobe")
	return FFmpegPaths{FFmpeg: ffmpeg, FFprobe: ffprobe, Managed: managed || probeManaged}
}

func (paths FFmpegPaths) Available() bool {
	return paths.FFmpeg != "" && paths.FFprobe != ""
}

func (p *Processor) FFmpegPaths() FFmpegPaths {
	if p == nil {
		return FFmpegPaths{}
	}
	p.toolsMu.RLock()
	defer p.toolsMu.RUnlock()
	return p.tools
}

func (p *Processor) ReloadFFmpeg(cfg *config.Config) {
	paths := ResolveFFmpeg(cfg)
	p.toolsMu.Lock()
	p.tools = paths
	p.toolsMu.Unlock()
}

func (p *Processor) HasFFmpeg() bool {
	return p.FFmpegPaths().Available()
}

func (p *Processor) FFmpegPath() string {
	return p.FFmpegPaths().FFmpeg
}

func (p *Processor) Start(ctx context.Context) {
	if !p.enabled {
		return
	}
	for i := 0; i < 2; i++ {
		go p.worker(ctx)
	}
	go p.visualWorker(ctx)
	go p.previewWorker(ctx)
}

func (p *Processor) RegeneratePreviews() {
	select {
	case p.rebuild <- struct{}{}:
	default:
	}
}

func (p *Processor) previewWorker(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-p.backfill:
			p.backfillMedia(ctx)
			continue
		case <-p.rebuild:
		}
		after := ""
		for {
			ids, err := p.db.MissingPreviews(ctx, after)
			if err != nil || len(ids) == 0 {
				break
			}
			for _, id := range ids {
				select {
				case <-ctx.Done():
					return
				case p.queue <- id:
				}
				after = id
			}
		}
	}
}

func (p *Processor) Enqueue(attachmentID string) {
	if !p.enabled || attachmentID == "" {
		return
	}
	select {
	case p.queue <- attachmentID:
	default:
	}
}

func (p *Processor) worker(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case attID := <-p.queue:
			p.ProcessAttachment(ctx, attID)
		}
	}
}

func (p *Processor) ProcessAttachment(ctx context.Context, attID string) {
	att, err := p.db.GetAttachment(ctx, attID)
	if err != nil {
		return
	}

	switch att.Kind {
	case "image":
		_, _ = p.EnsureImageThumb(ctx, att)
	case "video":
		p.processVideo(ctx, att)
	case "audio":
		p.processAudio(ctx, att)
	default:
		ext := FileExtension(att.Filename)
		meta := buildGenericFileMetadata(ext, att.MimeType)
		_ = p.db.SaveAttachmentMetadata(ctx, att.ID, db.MediaMetaUpdate{Metadata: meta})
	}
}

// ResolveInputPath uses the hub's local cache for remote media.
func (p *Processor) ResolveInputPath(ctx context.Context, att *model.Attachment) (string, error) {
	if att.StorageMode == "linked" {
		if !p.store.CheckLinkedOriginal(att.LinkedPath, att.BlobHash) {
			return "", storage.ErrSourceOffline
		}
		return att.LinkedPath, nil
	}
	if path, ok := p.store.Store.LocalPath(att.BlobHash); ok {
		return path, nil
	}
	f, _, err := p.store.Store.Open(ctx, att.BlobHash)
	if err != nil {
		return "", err
	}
	f.Close()
	if path, ok := p.store.Store.LocalPath(att.BlobHash); ok {
		return path, nil
	}
	return "", storage.ErrBlobNotFound
}

func (p *Processor) EnsureImageThumb(ctx context.Context, att *model.Attachment) (string, error) {
	return p.imageJob(ctx, "thumb:"+att.ID, func() (string, error) {
		defer p.store.BeginIngest()()
		current, err := p.db.GetAttachment(ctx, att.ID)
		if err != nil {
			return "", err
		}
		if previewExists(current.ThumbPath) {
			return current.ThumbPath, nil
		}
		return p.processImage(ctx, current)
	})
}

func (p *Processor) processImage(ctx context.Context, att *model.Attachment) (string, error) {
	if strings.Contains(att.MimeType, "svg") {
		return "", nil
	}
	inputPath, err := p.ResolveInputPath(ctx, att)
	if err != nil {
		return "", err
	}

	f, err := os.Open(inputPath)
	if err != nil {
		return "", err
	}
	defer f.Close()

	thumbPath := filepath.Join(p.store.DerivedDir, att.ID+".jpg")
	orientation, _ := imageProperties(f)
	_, err = imageConfig(f)
	var img image.Image
	var format string
	if err == nil {
		img, format, err = decodeImage(ctx, f)
	}
	if err != nil {
		// Fallback to ffmpeg thumbnail for HEIC/AVIF/etc.
		if ctx.Err() == nil && !errors.Is(err, ErrImageTooLarge) && p.FFmpegPath() != "" {
			p.extractVideoOrImageThumbFFmpeg(ctx, att, inputPath, true)
			if previewExists(thumbPath) {
				return thumbPath, nil
			}
		}
		return "", err
	}
	bounds := img.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	if orientation >= 5 {
		w, h = h, w
	}
	thumbErr := saveImageThumb(img, thumbPath, orientation)
	if thumbErr != nil {
		log.Printf("media: thumb resize %s: %v", att.ID, thumbErr)
		thumbPath = ""
	}

	metaMap := buildImageMetadata(FileExtension(att.Filename), att.MimeType, format, img)
	ev, err := p.db.UpdateAttachmentMediaDetails(ctx, att.ID, db.MediaMetaUpdate{
		Width:     &w,
		Height:    &h,
		ThumbPath: thumbPath,
		Metadata:  metaMap,
	})
	if err != nil {
		return "", err
	}
	if ev != nil {
		p.bus.Publish(ev)
	}
	return thumbPath, thumbErr
}

func (p *Processor) processVideo(ctx context.Context, att *model.Attachment) {
	if !p.HasFFmpeg() {
		return
	}
	inputPath, err := p.ResolveInputPath(ctx, att)
	if err != nil {
		return
	}

	p.extractVideoOrImageThumbFFmpeg(ctx, att, inputPath, false)
}

func preserveMetadata(existing, probed map[string]any) map[string]any {
	if len(existing) == 0 || len(probed) == 0 {
		return probed
	}
	merged := maps.Clone(existing)
	maps.Copy(merged, probed)
	return merged
}

func (p *Processor) extractVideoOrImageThumbFFmpeg(ctx context.Context, att *model.Attachment, inputPath string, isImage bool) {
	probeCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	meta := p.probeMedia(probeCtx, inputPath)
	if !isImage && meta.HasAudio && !meta.HasVideo {
		switch FileExtension(att.Filename) {
		case "webm":
			p.saveAudioDetails(ctx, att, inputPath, "audio/webm", meta)
			return
		case "mp4", "m4v":
			p.saveAudioDetails(ctx, att, inputPath, "audio/mp4", meta)
			return
		}
	}

	var thumbPath, spritePath string
	var spriteFrames *int
	if !previewExists(att.ThumbPath) {
		thumbPath = p.generatePoster(ctx, att.ID, inputPath, isImage || (meta.DurationMs != nil && *meta.DurationMs < 1500))
	}
	if !isImage && !hasVideoSprite(att) {
		sp, frames := p.generateVideoSprite(ctx, att.ID, inputPath, meta.DurationMs)
		if sp != "" && frames > 0 {
			spritePath = sp
			spriteFrames = &frames
		}
	}
	if !meta.OK && thumbPath == "" && spritePath == "" {
		return
	}

	var metaMap map[string]any
	if isImage {
		var thumbImg image.Image
		if thumbPath != "" {
			if tf, err := os.Open(thumbPath); err == nil {
				thumbImg, _, _ = image.Decode(tf)
				tf.Close()
			}
		}
		metaMap = buildImageMetadata(FileExtension(att.Filename), att.MimeType, "", thumbImg)
	} else if meta.OK {
		metaMap = preserveMetadata(att.Metadata, buildVideoMetadata(FileExtension(att.Filename), att.MimeType, meta))
	}

	if ev, err := p.db.UpdateAttachmentMediaDetails(ctx, att.ID, db.MediaMetaUpdate{
		Width:         meta.Width,
		Height:        meta.Height,
		DurationMs:    meta.DurationMs,
		SampleRate:    meta.SampleRate,
		BitDepth:      meta.BitDepth,
		AudioChannels: meta.AudioChannels,
		ThumbPath:     thumbPath,
		SpritePath:    spritePath,
		SpriteFrames:  spriteFrames,
		Metadata:      metaMap,
	}); err == nil && ev != nil {
		p.bus.Publish(ev)
	}
}

func (p *Processor) generatePoster(ctx context.Context, id, inputPath string, firstFrame bool) string {
	tmp, err := os.CreateTemp(p.store.DerivedDir, id+"-*.jpg")
	if err != nil {
		return ""
	}
	path := tmp.Name()
	tmp.Close()
	defer os.Remove(path)
	seek := "00:00:01"
	if firstFrame {
		seek = "00:00:00"
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, p.FFmpegPath(),
		"-y", "-ss", seek, "-i", inputPath,
		"-vframes", "1", "-vf", "scale='min(800,iw)':-2", "-q:v", "4", path)
	dest := filepath.Join(p.store.DerivedDir, id+".jpg")
	if cmd.Run() != nil || !previewExists(path) || os.Rename(path, dest) != nil {
		return ""
	}
	return dest
}

func (p *Processor) generateVideoSprite(ctx context.Context, attID, inputPath string, durMs *int64) (string, int) {
	if p.FFmpegPath() == "" {
		return "", 0
	}
	const targetFrames = SpriteFrameCount
	spritePath := filepath.Join(p.store.DerivedDir, attID+SpriteFilenameSuffix)

	// Normalize SAR first, then keep each contact-sheet frame sharp for large square/justified
	// cover tiles: target >=480px on the shorter edge while capping frame width <=768 (10-frame
	// strip <=7680px, safe under 8192px GPU texture limits), frame height <=854, and never
	// upscaling past native dimensions.
	scaleFactor := "min(1,min(480/min(iw,ih),min(768/iw,854/ih)))"
	scaleChain := fmt.Sprintf(
		"scale='max(2,trunc(iw*sar/2)*2)':'max(2,trunc(ih/2)*2)',setsar=1,scale='max(2,trunc(iw*%s/2)*2)':'max(2,trunc(ih*%s/2)*2)',tile=%dx1",
		scaleFactor, scaleFactor, targetFrames,
	)
	vf := scaleChain
	if durMs != nil && *durMs > 0 {
		durSec := float64(*durMs) / 1000.0
		fps := float64(targetFrames) / durSec
		if fps < 0.01 {
			fps = 0.01
		}
		vf = fmt.Sprintf("fps=%.6f,%s", fps, scaleChain)
	}

	tmpFile, err := os.CreateTemp(p.store.DerivedDir, attID+"_sprite_v3_*.jpg")
	if err != nil {
		return "", 0
	}
	tmpPath := tmpFile.Name()
	tmpFile.Close()

	sCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()

	cmd := exec.CommandContext(sCtx, p.FFmpegPath(),
		"-y", "-v", "error", "-i", inputPath,
		"-frames:v", "1",
		"-vf", vf,
		"-q:v", "3",
		tmpPath,
	)
	if err := cmd.Run(); err != nil {
		_ = os.Remove(tmpPath)
		return "", 0
	}
	st, err := os.Stat(tmpPath)
	if err != nil || st.Size() <= 0 {
		_ = os.Remove(tmpPath)
		return "", 0
	}
	if err := os.Rename(tmpPath, spritePath); err != nil {
		_ = os.Remove(tmpPath)
		return "", 0
	}
	for _, legacy := range LegacySpriteFilenameSuffixes {
		_ = os.Remove(filepath.Join(p.store.DerivedDir, attID+legacy))
	}
	return spritePath, targetFrames
}

// EnsureVideoSprite lazily regenerates legacy or missing video contact sheets into v2 aspect-preserving sprites.
func (p *Processor) EnsureVideoSprite(ctx context.Context, att *model.Attachment) (string, int, error) {
	if p == nil || att == nil || att.Kind != "video" {
		return "", 0, fmt.Errorf("video attachment required")
	}
	if !p.HasFFmpeg() {
		return "", 0, fmt.Errorf("ffmpeg unavailable")
	}
	if strings.HasSuffix(att.SpritePath, SpriteFilenameSuffix) {
		if st, err := os.Stat(att.SpritePath); err == nil && st.Size() > 0 {
			frames := SpriteFrameCount
			if att.SpriteFrames != nil && *att.SpriteFrames > 0 {
				frames = *att.SpriteFrames
			}
			return att.SpritePath, frames, nil
		}
	}

	inputPath, err := p.ResolveInputPath(ctx, att)
	if err != nil {
		return "", 0, err
	}

	durMs := att.DurationMs
	if durMs == nil {
		probeCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		meta := p.probeMedia(probeCtx, inputPath)
		cancel()
		durMs = meta.DurationMs
	}

	sp, frames := p.generateVideoSprite(ctx, att.ID, inputPath, durMs)
	if sp == "" || frames <= 0 {
		return "", 0, fmt.Errorf("failed to generate video sprite")
	}
	_, _ = p.db.UpdateAttachmentMediaDetails(ctx, att.ID, db.MediaMetaUpdate{
		SpritePath:   sp,
		SpriteFrames: &frames,
	})
	return sp, frames, nil
}

func (p *Processor) processAudio(ctx context.Context, att *model.Attachment) {
	if !p.HasFFmpeg() {
		return
	}
	inputPath, err := p.ResolveInputPath(ctx, att)
	if err != nil {
		return
	}

	probeCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	meta := p.probeMedia(probeCtx, inputPath)
	p.saveAudioDetails(ctx, att, inputPath, att.MimeType, meta)
}

func (p *Processor) saveAudioDetails(ctx context.Context, att *model.Attachment, inputPath, mimeType string, meta probedMedia) {
	var waveform []float32
	if len(att.Waveform) == 0 {
		wfCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
		defer cancel()
		waveform = p.computeAudioWaveform(wfCtx, inputPath, 120, meta.DurationMs)
	}
	if !meta.OK && len(waveform) == 0 {
		return
	}
	var metadata map[string]any
	if meta.OK {
		metadata = preserveMetadata(att.Metadata, buildAudioMetadata(FileExtension(att.Filename), mimeType, meta))
	}

	if ev, err := p.db.UpdateAttachmentMediaDetails(ctx, att.ID, db.MediaMetaUpdate{
		Kind:          "audio",
		MimeType:      mimeType,
		DurationMs:    meta.DurationMs,
		SampleRate:    meta.SampleRate,
		BitDepth:      meta.BitDepth,
		AudioChannels: meta.AudioChannels,
		Waveform:      waveform,
		Metadata:      metadata,
	}); err == nil && ev != nil {
		p.bus.Publish(ev)
	}
}

// SliceAudio trims [startMs, endMs] from inputPath into a temp file in outDir.
// Caller is responsible for removing outPath after serving.
func (p *Processor) SliceAudio(ctx context.Context, inputPath, origFilename string, startMs, endMs int64, outDir string) (outPath, outFilename, outMime string, err error) {
	if p.FFmpegPath() == "" {
		return "", "", "", fmt.Errorf("ffmpeg not available")
	}
	if startMs < 0 || endMs <= startMs {
		return "", "", "", ErrInvalidSliceRange
	}

	sCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	var pcmCodec string
	if p.FFmpegPaths().FFprobe != "" {
		meta := p.probeMedia(sCtx, inputPath)
		if strings.HasPrefix(meta.AudioCodec, "pcm_") {
			pcmCodec = meta.AudioCodec
		}
		if !meta.OK || !meta.HasAudio {
			return "", "", "", ErrUnprocessableMedia
		}
		if meta.DurationMs != nil && *meta.DurationMs > 0 && startMs >= *meta.DurationMs {
			return "", "", "", ErrInvalidSliceRange
		}
	}

	origBase := filepath.Base(origFilename)
	origExt := strings.ToLower(filepath.Ext(origBase))
	stem := strings.TrimSuffix(origBase, filepath.Ext(origBase))
	if stem == "" {
		stem = "audio"
	}

	outExt := origExt
	outMime = "audio/wav"
	var codecArgs []string

	switch origExt {
	case ".wav", ".wave":
		outExt = ".wav"
		outMime = "audio/wav"
		// Stream copy rounds to packet boundaries and can drop short drum hits.
		if pcmCodec == "" {
			pcmCodec = "pcm_s16le"
		}
		codecArgs = []string{"-c:a", pcmCodec}
	case ".aif", ".aiff":
		outExt = ".aiff"
		outMime = "audio/aiff"
		if pcmCodec == "" {
			pcmCodec = "pcm_s16be"
		}
		codecArgs = []string{"-c:a", pcmCodec}
	case ".flac":
		outExt = ".flac"
		outMime = "audio/flac"
		codecArgs = []string{"-c:a", "flac"}
	case ".mp3":
		outExt = ".mp3"
		outMime = "audio/mpeg"
		codecArgs = []string{"-c:a", "libmp3lame", "-q:a", "2"}
	case ".m4a":
		outExt = ".m4a"
		outMime = "audio/mp4"
		codecArgs = []string{"-c:a", "aac", "-b:a", "192k"}
	case ".ogg":
		outExt = ".ogg"
		outMime = "audio/ogg"
		codecArgs = []string{"-c:a", "libvorbis", "-q:a", "5"}
	default:
		outExt = ".wav"
		outMime = "audio/wav"
		codecArgs = []string{"-c:a", "pcm_s16le"}
	}

	tmp, err := os.CreateTemp(outDir, "slice-*"+outExt)
	if err != nil {
		return "", "", "", err
	}
	outPath = tmp.Name()
	tmp.Close()

	startSec := fmt.Sprintf("%.3f", float64(startMs)/1000.0)
	durSec := fmt.Sprintf("%.3f", float64(endMs-startMs)/1000.0)

	args := []string{"-y", "-v", "error", "-i", inputPath, "-ss", startSec, "-t", durSec, "-vn"}
	args = append(args, codecArgs...)
	args = append(args, outPath)

	triedPCM := len(codecArgs) == 2 && codecArgs[1] == "pcm_s16le"
	if err := exec.CommandContext(sCtx, p.FFmpegPath(), args...).Run(); err != nil {
		// Fall back to PCM WAV if the original codec is unavailable.
		_ = os.Remove(outPath)
		if !triedPCM {
			outExt = ".wav"
			outMime = "audio/wav"
			tmp2, err2 := os.CreateTemp(outDir, "slice-*.wav")
			if err2 != nil {
				return "", "", "", err2
			}
			outPath = tmp2.Name()
			tmp2.Close()
			fbArgs := []string{"-y", "-v", "error", "-i", inputPath, "-ss", startSec, "-t", durSec, "-vn", "-c:a", "pcm_s16le", outPath}
			if err3 := exec.CommandContext(sCtx, p.FFmpegPath(), fbArgs...).Run(); err3 != nil {
				_ = os.Remove(outPath)
				return "", "", "", fmt.Errorf("%w: %v", ErrUnprocessableMedia, err3)
			}
		} else {
			return "", "", "", fmt.Errorf("%w: %v", ErrUnprocessableMedia, err)
		}
	}

	if st, statErr := os.Stat(outPath); statErr != nil || st.Size() <= 0 {
		_ = os.Remove(outPath)
		return "", "", "", ErrInvalidSliceRange
	}
	if p.FFmpegPaths().FFprobe != "" {
		outMeta := p.probeMedia(sCtx, outPath)
		if !outMeta.OK || !outMeta.HasAudio || outMeta.DurationMs == nil || *outMeta.DurationMs <= 0 {
			_ = os.Remove(outPath)
			return "", "", "", ErrInvalidSliceRange
		}
	}

	outFilename = fmt.Sprintf("%s_slice%s", stem, outExt)
	return outPath, outFilename, outMime, nil
}

type ffprobeOutput struct {
	Streams []struct {
		CodecType        string            `json:"codec_type"`
		CodecName        string            `json:"codec_name"`
		Width            int               `json:"width"`
		Height           int               `json:"height"`
		PixFmt           string            `json:"pix_fmt"`
		AvgFrameRate     string            `json:"avg_frame_rate"`
		RFrameRate       string            `json:"r_frame_rate"`
		SampleRate       string            `json:"sample_rate"`
		Channels         int               `json:"channels"`
		BitsPerSample    int               `json:"bits_per_sample"`
		BitsPerRawSample string            `json:"bits_per_raw_sample"`
		SampleFmt        string            `json:"sample_fmt"`
		BitRate          string            `json:"bit_rate"`
		Duration         string            `json:"duration"`
		Tags             map[string]string `json:"tags"`
		Disposition      struct {
			AttachedPic int `json:"attached_pic"`
		} `json:"disposition"`
		SideDataList []struct {
			Rotation int `json:"rotation"`
		} `json:"side_data_list"`
	} `json:"streams"`
	Format struct {
		FormatName string            `json:"format_name"`
		BitRate    string            `json:"bit_rate"`
		Duration   string            `json:"duration"`
		Tags       map[string]string `json:"tags"`
	} `json:"format"`
}

type probedMedia struct {
	OK            bool
	HasAudio      bool
	HasVideo      bool
	Width         *int
	Height        *int
	DurationMs    *int64
	SampleRate    *int
	BitDepth      *int
	AudioChannels *int
	VideoCodec    string
	AudioCodec    string
	BPM           float64
	MusicalKey    string
	FPS           float64
	FrameRate     string
	Bitrate       int
	PixelFormat   string
	Container     string
}

func (p *Processor) probeMedia(ctx context.Context, inputPath string) probedMedia {
	var res probedMedia
	probe := p.FFmpegPaths().FFprobe
	if probe == "" {
		return res
	}
	cmd := exec.CommandContext(ctx, probe,
		"-v", "quiet", "-print_format", "json", "-show_format", "-show_streams", inputPath,
	)
	out, err := cmd.Output()
	if err != nil {
		return res
	}
	var parsed ffprobeOutput
	if err := json.Unmarshal(out, &parsed); err != nil {
		return res
	}
	res.OK = true
	res.readMusicTags(parsed.Format.Tags)
	res.Container = parsed.Format.FormatName
	if parsed.Format.BitRate != "" {
		if br, err := strconv.Atoi(parsed.Format.BitRate); err == nil && br > 0 {
			res.Bitrate = br
		}
	}

	if parsed.Format.Duration != "" {
		if sec, err := strconv.ParseFloat(parsed.Format.Duration, 64); err == nil && sec > 0 {
			ms := int64(sec * 1000)
			res.DurationMs = &ms
		}
	}

	for _, st := range parsed.Streams {
		if st.Disposition.AttachedPic != 0 {
			continue
		}
		if st.CodecType == "video" && res.Width == nil {
			res.HasVideo = true
			if st.Width > 0 && st.Height > 0 {
				wv, hv := st.Width, st.Height
				rot := 0
				if rStr := st.Tags["rotate"]; rStr != "" {
					if r, err := strconv.Atoi(strings.TrimSpace(rStr)); err == nil {
						rot = r
					}
				}
				if rot == 0 {
					for _, sd := range st.SideDataList {
						if sd.Rotation != 0 {
							rot = sd.Rotation
							break
						}
					}
				}
				if rot < 0 {
					rot = -rot
				}
				if rot%180 == 90 {
					wv, hv = hv, wv
				}
				res.Width, res.Height = &wv, &hv
			}
			if res.VideoCodec == "" && st.CodecName != "" {
				res.VideoCodec = st.CodecName
			}
			if res.PixelFormat == "" && st.PixFmt != "" {
				res.PixelFormat = st.PixFmt
			}
			if res.FPS == 0 {
				if fps, rational := parseFrameRateRational(st.AvgFrameRate); fps > 0 {
					res.FPS = fps
					res.FrameRate = rational
				} else if fps, rational := parseFrameRateRational(st.RFrameRate); fps > 0 {
					res.FPS = fps
					res.FrameRate = rational
				}
			}
		}
		if st.CodecType == "audio" {
			res.readMusicTags(st.Tags)
			res.HasAudio = true
			if res.AudioCodec == "" && st.CodecName != "" {
				res.AudioCodec = st.CodecName
			}
			if res.Bitrate == 0 && st.BitRate != "" {
				if br, err := strconv.Atoi(st.BitRate); err == nil && br > 0 {
					res.Bitrate = br
				}
			}
			if st.SampleRate != "" && res.SampleRate == nil {
				if rate, err := strconv.Atoi(st.SampleRate); err == nil && rate > 0 {
					res.SampleRate = &rate
				}
			}
			if st.Channels > 0 && res.AudioChannels == nil {
				ch := st.Channels
				res.AudioChannels = &ch
			}
			if res.BitDepth == nil {
				if bd := detectBitDepth(st.BitsPerSample, st.BitsPerRawSample, st.CodecName, st.SampleFmt); bd > 0 {
					res.BitDepth = &bd
				}
			}
		}
		if res.DurationMs == nil && st.Duration != "" {
			if sec, err := strconv.ParseFloat(st.Duration, 64); err == nil && sec > 0 {
				ms := int64(sec * 1000)
				res.DurationMs = &ms
			}
		}
	}
	return res
}

func detectBitDepth(bitsPerSample int, bitsPerRawSample, codecName, sampleFmt string) int {
	if bitsPerSample > 0 {
		return bitsPerSample
	}
	if bitsPerRawSample != "" {
		if n, err := strconv.Atoi(bitsPerRawSample); err == nil && n > 0 {
			return n
		}
	}
	codec := strings.ToLower(codecName)
	isLossless := strings.HasPrefix(codec, "pcm_") || codec == "flac" || codec == "alac" || codec == "wavpack"
	if !isLossless {
		return 0
	}
	switch strings.ToLower(sampleFmt) {
	case "u8", "u8p":
		return 8
	case "s16", "s16p":
		return 16
	case "s32", "s32p", "flt", "fltp":
		return 32
	case "dbl", "dblp":
		return 64
	default:
		return 0
	}
}

func (p *Processor) computeAudioWaveform(ctx context.Context, inputPath string, bins int, durationMs *int64) []float32 {
	// Limit PCM read to first 15 minutes at 8kHz mono s16le (~14.4 MB max) to stay fast & bounded
	cmd := exec.CommandContext(ctx, p.FFmpegPath(),
		"-v", "error", "-i", inputPath,
		"-t", "900",
		"-ac", "1", "-ar", "8000", "-f", "s16le", "-",
	)
	var stdout bytes.Buffer
	if durationMs != nil && *durationMs > 0 {
		// Mono s16le at 8 kHz uses 16 bytes/ms. Allow for decoder padding and the final read.
		stdout.Grow(int(min(*durationMs, 900_000))*16 + 32*1024)
	}
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil {
		return nil
	}

	return waveformFromPCM(stdout.Bytes(), bins)
}

func waveformFromPCM(raw []byte, bins int) []float32 {
	if bins <= 0 {
		bins = 120
	}
	numSamples := len(raw) / 2
	if numSamples < bins {
		return nil
	}

	peaks := make([]float32, bins)
	step := float64(numSamples) / float64(bins)
	var maxVal float64

	for b := 0; b < bins; b++ {
		start := int(float64(b) * step)
		end := int(float64(b+1) * step)
		if end > numSamples {
			end = numSamples
		}
		if end <= start {
			continue
		}
		// Even the full 15 minutes of squared int16 samples fit exactly in 53 bits.
		var sumSq int64
		for samples := raw[start*2 : end*2]; len(samples) >= 2; samples = samples[2:] {
			v := int64(int16(binary.LittleEndian.Uint16(samples)))
			sumSq += v * v
		}
		rms := math.Sqrt(float64(sumSq)/float64(end-start)) / 32768
		if rms > maxVal {
			maxVal = rms
		}
		peaks[b] = float32(rms)
	}

	if maxVal <= 0 {
		return nil
	}
	for i := range peaks {
		v := float64(peaks[i]) / maxVal
		if v < 0.06 {
			v = 0.06
		}
		// Round to 3 decimal places for compact JSON
		peaks[i] = float32(math.Round(v*1000) / 1000)
	}
	return peaks
}

func saveImageThumb(src image.Image, dstPath string, orientation int) error {
	bounds := src.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	if w <= 0 || h <= 0 {
		return io.ErrUnexpectedEOF
	}
	dst := oriented(resizeImage(src, 800), orientation)
	f, err := os.CreateTemp(filepath.Dir(dstPath), ".thumb-*.jpg")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if err := jpeg.Encode(f, dst, &jpeg.Options{Quality: 82}); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, dstPath)
}
