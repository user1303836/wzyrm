package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"log"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"

	"github.com/user1303836/wzyrm/internal/config"
	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/events"
	"github.com/user1303836/wzyrm/internal/model"
	"github.com/user1303836/wzyrm/internal/storage"
)

type Processor struct {
	db          *db.DB
	store       *storage.Manager
	bus         *events.Bus
	ffmpegPath  string
	ffprobePath string
	enabled     bool
	queue       chan string
}

func NewProcessor(cfg *config.Config, database *db.DB, store *storage.Manager, bus *events.Bus) *Processor {
	ffmpeg := FindBinary(cfg.Media.FFmpegPath, "ffmpeg")
	ffprobe := FindBinary(cfg.Media.FFprobePath, "ffprobe")
	return &Processor{
		db:          database,
		store:       store,
		bus:         bus,
		ffmpegPath:  ffmpeg,
		ffprobePath: ffprobe,
		enabled:     cfg.Media.EnableProcessing,
		queue:       make(chan string, 256),
	}
}

// FindBinary resolves an external media binary from explicit config, PATH, or common Homebrew/system locations.
func FindBinary(configured, name string) string {
	if configured != "" {
		if st, err := os.Stat(configured); err == nil && !st.IsDir() {
			return configured
		}
		return configured
	}
	if p, err := exec.LookPath(name); err == nil && p != "" {
		return p
	}
	if runtime.GOOS == "darwin" || runtime.GOOS == "linux" {
		for _, dir := range []string{"/opt/homebrew/bin", "/usr/local/bin", "/usr/bin"} {
			candidate := filepath.Join(dir, name)
			if st, err := os.Stat(candidate); err == nil && !st.IsDir() {
				return candidate
			}
		}
	}
	return ""
}

func (p *Processor) HasFFmpeg() bool {
	return p.ffmpegPath != "" && p.ffprobePath != ""
}

func (p *Processor) Start(ctx context.Context) {
	if !p.enabled {
		return
	}
	for i := 0; i < 2; i++ {
		go p.worker(ctx)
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
			p.processOne(ctx, attID)
		}
	}
}

func (p *Processor) processOne(ctx context.Context, attID string) {
	att, err := p.db.GetAttachment(ctx, attID)
	if err != nil {
		return
	}

	switch att.Kind {
	case "image":
		p.processImage(ctx, att)
	case "video":
		p.processVideo(ctx, att)
	case "audio":
		p.processAudio(ctx, att)
	}
}

func (p *Processor) resolveInputPath(ctx context.Context, att *model.Attachment) (string, func(), error) {
	if att.StorageMode == "linked" {
		return att.LinkedPath, func() {}, nil
	}
	if lp, ok := p.store.Store.LocalPath(att.BlobHash); ok {
		return lp, func() {}, nil
	}
	// Remote store (e.g. S3) — Open populates local cache
	rsc, _, err := p.store.Store.Open(ctx, att.BlobHash)
	if err != nil {
		return "", nil, err
	}
	rsc.Close()
	if lp, ok := p.store.Store.LocalPath(att.BlobHash); ok {
		return lp, func() {}, nil
	}
	return "", nil, fmt.Errorf("unable to resolve local path for %s", att.ID)
}

func (p *Processor) processImage(ctx context.Context, att *model.Attachment) {
	if strings.Contains(att.MimeType, "svg") {
		return
	}
	inputPath, cleanup, err := p.resolveInputPath(ctx, att)
	if err != nil {
		return
	}
	defer cleanup()

	f, err := os.Open(inputPath)
	if err != nil {
		return
	}
	defer f.Close()

	img, _, err := image.Decode(f)
	if err != nil {
		// Fallback to ffmpeg thumbnail for HEIC/AVIF/etc.
		if p.ffmpegPath != "" {
			p.extractVideoOrImageThumbFFmpeg(ctx, att, inputPath, true)
		}
		return
	}

	bounds := img.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	thumbPath := filepath.Join(p.store.DerivedDir, att.ID+".jpg")

	if err := saveResizedJPEG(img, thumbPath, 800, 82); err != nil {
		log.Printf("media: thumb resize %s: %v", att.ID, err)
		thumbPath = ""
	}

	if ev, err := p.db.UpdateAttachmentMedia(ctx, att.ID, &w, &h, nil, nil, thumbPath, nil); err == nil && ev != nil {
		p.bus.Publish(ev)
	}
}

func (p *Processor) processVideo(ctx context.Context, att *model.Attachment) {
	if !p.HasFFmpeg() {
		return
	}
	inputPath, cleanup, err := p.resolveInputPath(ctx, att)
	if err != nil {
		return
	}
	defer cleanup()

	p.extractVideoOrImageThumbFFmpeg(ctx, att, inputPath, false)
}

func (p *Processor) extractVideoOrImageThumbFFmpeg(ctx context.Context, att *model.Attachment, inputPath string, isImage bool) {
	probeCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	w, h, durMs, _ := p.probeMedia(probeCtx, inputPath)

	thumbPath := filepath.Join(p.store.DerivedDir, att.ID+".jpg")
	ffCtx, cancel2 := context.WithTimeout(ctx, 30*time.Second)
	defer cancel2()

	seek := "00:00:01"
	if isImage || (durMs != nil && *durMs < 1500) {
		seek = "00:00:00"
	}

	cmd := exec.CommandContext(ffCtx, p.ffmpegPath,
		"-y", "-ss", seek, "-i", inputPath,
		"-vframes", "1",
		"-vf", "scale='min(800,iw)':-2",
		"-q:v", "4",
		thumbPath,
	)
	if err := cmd.Run(); err != nil {
		thumbPath = ""
	}

	if ev, err := p.db.UpdateAttachmentMedia(ctx, att.ID, w, h, durMs, nil, thumbPath, nil); err == nil && ev != nil {
		p.bus.Publish(ev)
	}
}

func (p *Processor) processAudio(ctx context.Context, att *model.Attachment) {
	if !p.HasFFmpeg() {
		return
	}
	inputPath, cleanup, err := p.resolveInputPath(ctx, att)
	if err != nil {
		return
	}
	defer cleanup()

	probeCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	_, _, durMs, sampleRate := p.probeMedia(probeCtx, inputPath)

	// Extract compact 120-bin RMS waveform peaks via 8kHz mono s16le downmix
	wfCtx, cancel2 := context.WithTimeout(ctx, 45*time.Second)
	defer cancel2()
	waveform := p.computeAudioWaveform(wfCtx, inputPath, 120)

	if ev, err := p.db.UpdateAttachmentMedia(ctx, att.ID, nil, nil, durMs, sampleRate, "", waveform); err == nil && ev != nil {
		p.bus.Publish(ev)
	}
}

type ffprobeOutput struct {
	Streams []struct {
		CodecType  string `json:"codec_type"`
		Width      int    `json:"width"`
		Height     int    `json:"height"`
		SampleRate string `json:"sample_rate"`
		Duration   string `json:"duration"`
	} `json:"streams"`
	Format struct {
		Duration string `json:"duration"`
	} `json:"format"`
}

func (p *Processor) probeMedia(ctx context.Context, inputPath string) (*int, *int, *int64, *int) {
	if p.ffprobePath == "" {
		return nil, nil, nil, nil
	}
	cmd := exec.CommandContext(ctx, p.ffprobePath,
		"-v", "quiet", "-print_format", "json", "-show_format", "-show_streams", inputPath,
	)
	out, err := cmd.Output()
	if err != nil {
		return nil, nil, nil, nil
	}
	var parsed ffprobeOutput
	if err := json.Unmarshal(out, &parsed); err != nil {
		return nil, nil, nil, nil
	}

	var w, h, sr *int
	var durMs *int64

	if parsed.Format.Duration != "" {
		if sec, err := strconv.ParseFloat(parsed.Format.Duration, 64); err == nil && sec > 0 {
			ms := int64(sec * 1000)
			durMs = &ms
		}
	}

	for _, st := range parsed.Streams {
		if st.CodecType == "video" && st.Width > 0 && st.Height > 0 && w == nil {
			wv, hv := st.Width, st.Height
			w, h = &wv, &hv
		}
		if st.CodecType == "audio" && st.SampleRate != "" && sr == nil {
			if rate, err := strconv.Atoi(st.SampleRate); err == nil && rate > 0 {
				sr = &rate
			}
		}
		if durMs == nil && st.Duration != "" {
			if sec, err := strconv.ParseFloat(st.Duration, 64); err == nil && sec > 0 {
				ms := int64(sec * 1000)
				durMs = &ms
			}
		}
	}
	return w, h, durMs, sr
}

func (p *Processor) computeAudioWaveform(ctx context.Context, inputPath string, bins int) []float32 {
	if bins <= 0 {
		bins = 120
	}
	// Limit PCM read to first 15 minutes at 8kHz mono s16le (~14.4 MB max) to stay fast & bounded
	cmd := exec.CommandContext(ctx, p.ffmpegPath,
		"-v", "error", "-i", inputPath,
		"-t", "900",
		"-ac", "1", "-ar", "8000", "-f", "s16le", "-",
	)
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil {
		return nil
	}

	raw := stdout.Bytes()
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
		var sumSq float64
		for i := start; i < end; i++ {
			sample := int16(binary.LittleEndian.Uint16(raw[i*2 : i*2+2]))
			norm := float64(sample) / 32768.0
			sumSq += norm * norm
		}
		rms := math.Sqrt(sumSq / float64(end-start))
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

func saveResizedJPEG(src image.Image, dstPath string, maxDim int, quality int) error {
	bounds := src.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	if w <= 0 || h <= 0 {
		return io.ErrUnexpectedEOF
	}
	newW, newH := w, h
	if w > maxDim || h > maxDim {
		if w >= h {
			newW = maxDim
			newH = int(math.Max(1, math.Round(float64(h)*float64(maxDim)/float64(w))))
		} else {
			newH = maxDim
			newW = int(math.Max(1, math.Round(float64(w)*float64(maxDim)/float64(h))))
		}
	}

	dst := image.NewRGBA(image.Rect(0, 0, newW, newH))
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, bounds, draw.Over, nil)

	tmp := dstPath + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if err := jpeg.Encode(f, dst, &jpeg.Options{Quality: quality}); err != nil {
		f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dstPath)
}
