package xdl

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/html"

	"github.com/user1303836/wzyrm/internal/config"
	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/events"
	"github.com/user1303836/wzyrm/internal/media"
	"github.com/user1303836/wzyrm/internal/model"
	"github.com/user1303836/wzyrm/internal/storage"
	"github.com/user1303836/wzyrm/internal/tools"
)

const (
	defaultFxAPIBase        = "https://api.fxtwitter.com"
	defaultBskyAPIBase      = "https://public.api.bsky.app"
	defaultMaxDownloadBytes = 500 * 1024 * 1024
	defaultYtdlpTimeout     = 10 * time.Minute
	defaultHTTPAPITimeout   = 10 * time.Second
	defaultMediaDLTimeout   = 60 * time.Second
)

type TweetRef struct {
	User         string
	TweetID      string
	OriginalURL  string
	CanonicalURL string
}

var tweetIDRegex = regexp.MustCompile(`^[0-9]{5,25}$`)

var supportedTweetHosts = map[string]bool{
	"x.com":         true,
	"twitter.com":   true,
	"fxtwitter.com": true,
	"vxtwitter.com": true,
	"fixupx.com":    true,
}

func ExtractTweetURLs(body string) []TweetRef {
	urls := db.ExtractURLs(body)
	if len(urls) == 0 {
		return nil
	}

	seen := make(map[string]struct{}, len(urls))
	var out []TweetRef
	for _, raw := range urls {
		ref, ok := ParseTweetURL(raw)
		if !ok {
			continue
		}
		if _, dup := seen[ref.TweetID]; dup {
			continue
		}
		seen[ref.TweetID] = struct{}{}
		out = append(out, ref)
	}
	return out
}

func ParseTweetURL(raw string) (TweetRef, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return TweetRef{}, false
	}
	host := strings.ToLower(u.Hostname())
	host = strings.TrimPrefix(host, "www.")
	host = strings.TrimPrefix(host, "mobile.")
	host = strings.TrimPrefix(host, "m.")
	if !supportedTweetHosts[host] {
		return TweetRef{}, false
	}

	segs := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(segs) < 3 {
		return TweetRef{}, false
	}

	var user, tweetID string
	switch {
	case len(segs) >= 4 && strings.EqualFold(segs[0], "i") && strings.EqualFold(segs[1], "web") &&
		(strings.EqualFold(segs[2], "status") || strings.EqualFold(segs[2], "statuses")):
		user = "i"
		tweetID = segs[3]
	case strings.EqualFold(segs[1], "status") || strings.EqualFold(segs[1], "statuses"):
		user = segs[0]
		tweetID = segs[2]
	default:
		return TweetRef{}, false
	}

	if user == "" || !tweetIDRegex.MatchString(tweetID) {
		return TweetRef{}, false
	}
	return TweetRef{
		User:         user,
		TweetID:      tweetID,
		OriginalURL:  raw,
		CanonicalURL: fmt.Sprintf("https://x.com/%s/status/%s", user, tweetID),
	}, true
}

func EffectiveAutoDownload(ctx context.Context, database *db.DB, cfgDefault bool) bool {
	cfg := config.Default()
	cfg.Media.AutoDownloadMedia = cfgDefault
	cfg.Media.AutoDownloadXMedia = cfgDefault
	return EffectiveSettings(ctx, database, cfg).AutoDownloadXMedia
}

type YtdlpRunner func(ctx context.Context, ytdlpPath, mediaURL, outDir string) error

type Worker struct {
	cfg              *config.Config
	db               *db.DB
	store            *storage.Manager
	bus              *events.Bus
	media            *media.Processor
	tools            *tools.Manager
	binMu            sync.RWMutex
	ytdlpPath        string // explicit test override only
	client           *http.Client
	fxAPIBase        string
	bskyAPIBase      string
	maxDownloadBytes int64
	ytdlpTimeout     time.Duration
	runYtdlp         YtdlpRunner
	queue            chan string
}

func NewWorker(cfg *config.Config, database *db.DB, store *storage.Manager, bus *events.Bus, mediaProc *media.Processor) *Worker {
	transport := &http.Transport{
		DialContext:     safeDialContext,
		MaxIdleConns:    16,
		IdleConnTimeout: 30 * time.Second,
	}
	w := &Worker{
		cfg:          cfg,
		db:           database,
		store:        store,
		bus:          bus,
		media:        mediaProc,
		tools:        tools.NewManager(cfg.DataDir, cfg.Media.YtdlpPath),
		fxAPIBase:    defaultFxAPIBase,
		bskyAPIBase:  defaultBskyAPIBase,
		ytdlpTimeout: defaultYtdlpTimeout,
		queue:        make(chan string, 512),
		client: &http.Client{
			Transport: transport,
			Timeout:   defaultMediaDLTimeout,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 6 {
					return errors.New("too many redirects")
				}
				return nil
			},
		},
	}
	return w
}

func (w *Worker) SetToolsManager(m *tools.Manager) {
	if w != nil && m != nil {
		w.binMu.Lock()
		w.tools = m
		w.binMu.Unlock()
	}
}

func (w *Worker) resolveYtdlpPath() string {
	if w == nil {
		return ""
	}
	w.binMu.RLock()
	override := w.ytdlpPath
	tm := w.tools
	w.binMu.RUnlock()
	if override != "" {
		return override
	}
	if w.cfg != nil && strings.TrimSpace(w.cfg.Media.YtdlpPath) != "" {
		return media.FindBinary(w.cfg.Media.YtdlpPath, "yt-dlp")
	}
	if tm != nil {
		if p, _ := tm.Resolve(); p != "" {
			return p
		}
	}
	if w.cfg != nil {
		return media.FindBinary(w.cfg.Media.YtdlpPath, "yt-dlp")
	}
	return ""
}

func (w *Worker) HasYtdlp() bool {
	return w.resolveYtdlpPath() != ""
}

func (w *Worker) EnqueueItem(item *model.Item) {
	if w == nil || item == nil || item.ID == "" {
		return
	}
	w.Enqueue(item.ID)
}

func (w *Worker) IsEnabled(ctx context.Context) bool {
	if w == nil || w.cfg == nil {
		return false
	}
	return EffectiveSettings(ctx, w.db, w.cfg).AutoDownloadMedia
}

func (w *Worker) Settings(ctx context.Context) MediaSettings {
	if w == nil {
		return EffectiveSettings(ctx, nil, nil)
	}
	return EffectiveSettings(ctx, w.db, w.cfg)
}

func (w *Worker) Start(ctx context.Context) {
	if w == nil {
		return
	}
	for i := 0; i < 2; i++ {
		go w.loop(ctx)
	}
}

func (w *Worker) Enqueue(itemID string) {
	if w == nil || itemID == "" {
		return
	}
	select {
	case w.queue <- itemID:
	default:
	}
}

func (w *Worker) loop(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case itemID := <-w.queue:
			w.ProcessItem(ctx, itemID)
		}
	}
}

func (w *Worker) effectiveMaxBytes(settings MediaSettings) int64 {
	if w.maxDownloadBytes > 0 {
		return w.maxDownloadBytes
	}
	if settings.MaxDownloadMB > 0 {
		return settings.MaxDownloadMB * 1024 * 1024
	}
	return defaultMaxDownloadBytes
}

func (w *Worker) ProcessItem(ctx context.Context, itemID string) {
	if w == nil || w.cfg == nil {
		return
	}
	settings := EffectiveSettings(ctx, w.db, w.cfg)
	if !settings.AutoDownloadMedia {
		return
	}

	item, err := w.db.GetItem(ctx, itemID)
	if err != nil {
		return
	}

	links := ExtractMediaURLs(item.Body)
	if len(links) == 0 {
		return
	}

	existingHashes := make(map[string]bool, len(item.Attachments))
	for _, att := range item.Attachments {
		if att.BlobHash != "" {
			existingHashes[att.BlobHash] = true
		}
	}

	maxBytes := w.effectiveMaxBytes(settings)
	for _, link := range links {
		if ctx.Err() != nil {
			return
		}
		if !settings.Platforms[link.Platform] {
			continue
		}
		w.processMediaLink(ctx, item, link, existingHashes, maxBytes)
	}
}

func (w *Worker) processMediaLink(ctx context.Context, item *model.Item, link MediaLink, existingHashes map[string]bool, maxBytes int64) {
	spec := platformByID[link.Platform]
	platformLabel := spec.Label
	if platformLabel == "" {
		platformLabel = link.Platform
	}

	ytdlpBin := w.resolveYtdlpPath()
	if ytdlpBin == "" && spec.NeedsYtdlp && !spec.HasFallback {
		log.Printf("xdl: skipping %s (%s): yt-dlp not found (install via Settings or 'wzyrm setup --install-ytdlp')", link.Platform, link.CanonicalURL)
		if w.bus != nil {
			w.bus.Publish(&model.Event{
				Seq:       0,
				Type:      "xdl.missing_tool",
				ChannelID: item.ChannelID,
				ThreadID:  item.ThreadID,
				ItemID:    item.ID,
				ActorID:   "system:xdl",
				Timestamp: time.Now().UTC(),
				Payload: map[string]string{
					"tool":           "yt-dlp",
					"platform":       spec.ID,
					"platform_label": platformLabel,
					"item_id":        item.ID,
				},
			})
		}
		return
	}

	if w.bus != nil {
		w.bus.Publish(&model.Event{
			Seq:       0,
			Type:      "xdl.started",
			ChannelID: item.ChannelID,
			ThreadID:  item.ThreadID,
			ItemID:    item.ID,
			ActorID:   "system:xdl",
			Timestamp: time.Now().UTC(),
			Payload: map[string]any{
				"item_id":        item.ID,
				"platform":       link.Platform,
				"platform_label": platformLabel,
				"url":            link.CanonicalURL,
			},
		})
	}

	attached := 0
	var lastErr error
	defer func() {
		if w.bus == nil {
			return
		}
		status := "skipped"
		errMsg := ""
		if attached > 0 {
			status = "ok"
		} else if lastErr != nil {
			status = "failed"
			errMsg = trimErrMsg(lastErr.Error(), 240)
		}
		payload := map[string]any{
			"item_id":        item.ID,
			"platform":       link.Platform,
			"platform_label": platformLabel,
			"status":         status,
		}
		if errMsg != "" {
			payload["error"] = errMsg
		}
		w.bus.Publish(&model.Event{
			Seq:       0,
			Type:      "xdl.finished",
			ChannelID: item.ChannelID,
			ThreadID:  item.ThreadID,
			ItemID:    item.ID,
			ActorID:   "system:xdl",
			Timestamp: time.Now().UTC(),
			Payload:   payload,
		})
	}()

	ytdlpAttached := 0
	if ytdlpBin != "" {
		n, err := w.downloadWithYtdlp(ctx, ytdlpBin, item, link, existingHashes, maxBytes)
		ytdlpAttached = n
		attached += n
		if err != nil {
			lastErr = err
		}
	}

	switch link.Platform {
	case "x":
		tw := TweetRef{
			User:         link.User,
			TweetID:      link.ItemID,
			OriginalURL:  link.OriginalURL,
			CanonicalURL: link.CanonicalURL,
		}
		fxTweet, err := w.fetchFxTwitter(ctx, tw)
		if err != nil || fxTweet == nil {
			if err != nil && attached == 0 {
				lastErr = err
			}
			return
		}
		w.enrichLinkEmbed(ctx, item, tw, fxTweet)
		mediaItems := collectFxMedia(fxTweet, ytdlpAttached > 0)
		screenName := tw.User
		if fxTweet.Author != nil && strings.TrimSpace(fxTweet.Author.ScreenName) != "" {
			screenName = strings.TrimSpace(fxTweet.Author.ScreenName)
		}
		for idx, m := range mediaItems {
			if ctx.Err() != nil {
				return
			}
			if err := w.downloadAndAttachMedia(ctx, item, "x", screenName, tw.TweetID, idx+1, m, existingHashes, maxBytes); err != nil {
				log.Printf("xdl: x media download %s: %v", tw.TweetID, err)
				lastErr = err
			} else {
				attached++
			}
		}

	case "bluesky":
		if ytdlpAttached > 0 {
			return
		}
		imgs := w.fetchBlueskyPhotos(ctx, link)
		for idx, m := range imgs {
			if ctx.Err() != nil {
				return
			}
			if err := w.downloadAndAttachMedia(ctx, item, "bsky", link.User, link.ItemID, idx+1, m, existingHashes, maxBytes); err != nil {
				log.Printf("xdl: bluesky image download %s: %v", link.ItemID, err)
				lastErr = err
			} else {
				attached++
			}
		}

	case "reddit":
		if ytdlpAttached > 0 {
			return
		}
		imgs := w.fetchRedditPhotos(ctx, link)
		for idx, m := range imgs {
			if ctx.Err() != nil {
				return
			}
			if err := w.downloadAndAttachMedia(ctx, item, "reddit", link.User, link.ItemID, idx+1, m, existingHashes, maxBytes); err != nil {
				log.Printf("xdl: reddit image download %s: %v", link.ItemID, err)
				lastErr = err
			} else {
				attached++
			}
		}

	case "pinterest":
		if ytdlpAttached > 0 {
			return
		}
		imgs := w.fetchPinterestPhotos(ctx, link)
		for idx, m := range imgs {
			if ctx.Err() != nil {
				return
			}
			if err := w.downloadAndAttachMedia(ctx, item, "pin", "pin", link.ItemID, idx+1, m, existingHashes, maxBytes); err != nil {
				log.Printf("xdl: pinterest image download %s: %v", link.ItemID, err)
				lastErr = err
			} else {
				attached++
			}
		}

	case "instagram":
		if ytdlpAttached > 0 {
			return
		}
		if imgURL := w.fetchOGImage(ctx, link.CanonicalURL); imgURL != "" {
			if err := w.downloadAndAttachMedia(ctx, item, "ig", "ig", link.ItemID, 1, fxMediaItem{Type: "photo", URL: imgURL}, existingHashes, maxBytes); err != nil {
				lastErr = err
			} else {
				attached++
			}
		}
	}
}

func trimErrMsg(s string, max int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max])
}

func (w *Worker) downloadWithYtdlp(ctx context.Context, ytdlpBin string, item *model.Item, link MediaLink, existingHashes map[string]bool, maxBytes int64) (int, error) {
	tmpDir, err := os.MkdirTemp(w.store.TempDir, "xdl-*")
	if err != nil {
		return 0, err
	}
	defer os.RemoveAll(tmpDir)

	ytCtx, cancel := context.WithTimeout(ctx, w.ytdlpTimeout)
	defer cancel()

	var runErr error
	if w.runYtdlp != nil {
		runErr = w.runYtdlp(ytCtx, ytdlpBin, link.CanonicalURL, tmpDir)
	} else {
		runErr = w.execYtdlpForPlatform(ytCtx, ytdlpBin, link, tmpDir, maxBytes)
	}
	entries, err := os.ReadDir(tmpDir)
	if err != nil {
		if runErr != nil {
			return 0, runErr
		}
		return 0, err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)

	if info := readYtdlpInfoJSON(tmpDir, names); info != nil {
		w.enrichLinkFromInfoJSON(ctx, item.ID, link, info)
	}

	if runErr != nil {
		log.Printf("xdl: yt-dlp failed for %s (%s): %v", link.Platform, link.CanonicalURL, runErr)
		return 0, runErr
	}

	extractedTranscript := readSubtitlesFromDir(tmpDir)

	attached := 0
	firstAttID := ""
	for _, name := range names {
		if isIgnoredYtdlpFile(name) {
			continue
		}
		fp := filepath.Join(tmpDir, name)
		st, err := os.Stat(fp)
		if err != nil || st.Size() <= 0 || st.Size() > maxBytes {
			continue
		}

		finish := w.store.BeginIngest()
		hash, size, mode, err := w.store.Store.PutFromFile(ctx, fp, false)
		if err != nil {
			finish()
			log.Printf("xdl: store yt-dlp output %s: %v", name, err)
			continue
		}
		if existingHashes[hash] {
			finish()
			continue
		}

		fallbackName := fmt.Sprintf("%s_%s_%d%s", link.Platform, sanitizeUserToken(link.ItemID), attached+1, filepath.Ext(name))
		filename := sanitizeFilename(name, fallbackName)
		kind, normMime := storage.ClassifyAttachment(filename, "")

		transcript := ""
		if attached == 0 && extractedTranscript != "" {
			transcript = extractedTranscript
		}

		att, ev, err := w.db.AddAttachmentToItem(ctx, item.ID, db.CreateAttachmentInput{
			Kind:           kind,
			StorageMode:    mode,
			StorageBackend: w.store.Store.BackendName(),
			BlobHash:       hash,
			Filename:       filename,
			MimeType:       normMime,
			SizeBytes:      size,
			ExtractedText:  transcript,
		}, "system:xdl")
		if err != nil {
			finish()
			log.Printf("xdl: attach yt-dlp file %s: %v", filename, err)
			continue
		}

		existingHashes[hash] = true
		if firstAttID == "" {
			firstAttID = att.ID
		}
		attached++
		w.store.EnsureViewSymlink(item.ChannelSlug, att.StorageMode, att.BlobHash, att.LinkedPath, att.Filename, att.CreatedAt)
		finish()
		if w.media != nil {
			w.media.Enqueue(att.ID)
		}
		if w.bus != nil {
			w.bus.Publish(ev)
		}
	}

	// Best-effort separate subtitle pass on YouTube so timedtext HTTP 429s never abort or discard video downloads.
	if link.Platform == "youtube" && firstAttID != "" && extractedTranscript == "" && w.runYtdlp == nil && ctx.Err() == nil {
		if transcript := w.fetchYouTubeSubtitles(ctx, ytdlpBin, link); transcript != "" {
			if ev, err := w.db.UpdateAttachmentExtractedText(ctx, firstAttID, transcript, "system:xdl"); err == nil && ev != nil && w.bus != nil {
				w.bus.Publish(ev)
			}
		}
	}
	return attached, nil
}

func (w *Worker) buildYtdlpArgs(link MediaLink, outDir string, maxBytes int64) []string {
	spec := platformByID[link.Platform]
	maxMB := maxBytes / (1024 * 1024)
	if maxMB <= 0 {
		maxMB = 1
	}

	args := []string{
		"--no-playlist",
		"--no-warnings",
		"--no-progress",
		"--write-info-json",
		"--max-filesize", fmt.Sprintf("%dM", maxMB),
	}

	if w.media != nil {
		if ff := w.media.FFmpegPath(); ff != "" {
			args = append(args, "--ffmpeg-location", filepath.Dir(ff))
		}
	}

	if spec.AudioOnly {
		// Prefer MP3/M4A/FLAC so SoundCloud/Bandcamp downloads play natively in macOS WKWebView and DAWs.
		args = append(args, "-f", "bestaudio[ext=mp3]/bestaudio[ext=m4a]/bestaudio[ext=flac]/bestaudio/best")
	} else if w.media != nil && w.media.HasFFmpeg() {
		// Prefer H.264/MP4 <=1080p + M4A so downloaded videos play natively with hardware decode across WKWebView/Safari/Android.
		args = append(args,
			"-f", "bv*[height<=1080][vcodec^=avc1][ext=mp4]+ba[ext=m4a]/bv*[height<=1080][ext=mp4]+ba[ext=m4a]/b[height<=1080][ext=mp4]/bv*[height<=1080]+ba/best",
			"--merge-output-format", "mp4",
		)
	} else {
		args = append(args, "-f", "b[height<=1080][ext=mp4]/best[ext=mp4]/best")
	}

	if link.Platform == "youtube" {
		for _, rt := range findJSRuntimes() {
			args = append(args, "--js-runtimes", rt)
		}
	}

	args = append(args, "-o", filepath.Join(outDir, "%(id)s_%(playlist_index|1)s.%(ext)s"), link.CanonicalURL)
	return args
}

func (w *Worker) buildYtdlpSubtitleArgs(link MediaLink, outDir string) []string {
	args := []string{
		"--no-playlist",
		"--no-warnings",
		"--no-progress",
		"--skip-download",
		"--ignore-errors",
		"--write-subs",
		"--write-auto-subs",
		"--sub-langs", "en",
		"--sub-format", "vtt/srt/best",
	}
	for _, rt := range findJSRuntimes() {
		args = append(args, "--js-runtimes", rt)
	}
	args = append(args, "-o", filepath.Join(outDir, "%(id)s_%(playlist_index|1)s.%(ext)s"), link.CanonicalURL)
	return args
}

func (w *Worker) fetchYouTubeSubtitles(ctx context.Context, ytdlpPath string, link MediaLink) string {
	subDir, err := os.MkdirTemp(w.store.TempDir, "xdl-subs-*")
	if err != nil {
		return ""
	}
	defer os.RemoveAll(subDir)

	subCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	cmd := exec.CommandContext(subCtx, ytdlpPath, w.buildYtdlpSubtitleArgs(link, subDir)...)
	_ = cmd.Run()
	return readSubtitlesFromDir(subDir)
}

func readSubtitlesFromDir(dir string) string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	var parts []string
	for _, name := range names {
		lower := strings.ToLower(name)
		if strings.HasSuffix(lower, ".vtt") || strings.HasSuffix(lower, ".srt") {
			if raw, err := os.ReadFile(filepath.Join(dir, name)); err == nil {
				if parsed := ParseSubtitleText(string(raw)); parsed != "" {
					parts = append(parts, parsed)
				}
			}
		}
	}
	return strings.Join(parts, "\n")
}

func findJSRuntimes() []string {
	candidates := []struct {
		name      string
		extraDirs []string
	}{
		{"deno", []string{".deno/bin"}},
		{"node", nil},
		{"bun", []string{".bun/bin"}},
		{"quickjs", nil},
	}
	home, _ := os.UserHomeDir()
	var found []string
	for _, c := range candidates {
		p := media.FindBinary("", c.name)
		if p == "" && home != "" {
			for _, rel := range c.extraDirs {
				cand := filepath.Join(home, rel, c.name)
				if st, err := os.Stat(cand); err == nil && !st.IsDir() {
					p = cand
					break
				}
			}
		}
		if p != "" {
			found = append(found, c.name+":"+p)
		}
	}
	return found
}

func extractYtdlpErrorLine(stderr string) string {
	lines := strings.Split(stderr, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		ln := strings.TrimSpace(lines[i])
		if strings.HasPrefix(ln, "ERROR:") {
			return strings.TrimSpace(strings.TrimPrefix(ln, "ERROR:"))
		}
	}
	tail := strings.TrimSpace(stderr)
	if len(tail) > 300 {
		tail = tail[len(tail)-300:]
	}
	return tail
}

func (w *Worker) execYtdlpForPlatform(ctx context.Context, ytdlpPath string, link MediaLink, outDir string, maxBytes int64) error {
	args := w.buildYtdlpArgs(link, outDir, maxBytes)
	cmd := exec.CommandContext(ctx, ytdlpPath, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := extractYtdlpErrorLine(stderr.String())
		if msg != "" {
			return fmt.Errorf("%s", msg)
		}
		return err
	}
	combined := strings.ToLower(stdout.String() + "\n" + stderr.String())
	if strings.Contains(combined, "larger than max-filesize") && !hasDownloadedMediaFile(outDir) {
		return fmt.Errorf("media exceeds max download size (%d MB)", maxBytes/(1024*1024))
	}
	return nil
}

func hasDownloadedMediaFile(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if e.IsDir() || isIgnoredYtdlpFile(e.Name()) {
			continue
		}
		if info, err := e.Info(); err == nil && info.Size() > 0 {
			return true
		}
	}
	return false
}

type fxAPIResponse struct {
	Code    int      `json:"code"`
	Message string   `json:"message"`
	Tweet   *fxTweet `json:"tweet"`
}

type fxTweet struct {
	URL     string     `json:"url"`
	ID      string     `json:"id"`
	Text    string     `json:"text"`
	RawText *fxRawText `json:"raw_text"`
	Author  *fxAuthor  `json:"author"`
	Quote   *fxTweet   `json:"quote"`
	Article *fxArticle `json:"article"`
	Media   *fxMedia   `json:"media"`
}

type fxRawText struct {
	Text string `json:"text"`
}

type fxArticle struct {
	Title       string `json:"title"`
	PreviewText string `json:"preview_text"`
	Content     *struct {
		Blocks []struct {
			Text string `json:"text"`
		} `json:"blocks"`
	} `json:"content"`
}

type fxAuthor struct {
	Name       string `json:"name"`
	ScreenName string `json:"screen_name"`
	AvatarURL  string `json:"avatar_url"`
}

type fxMedia struct {
	All    []fxMediaItem `json:"all"`
	Photos []fxMediaItem `json:"photos"`
	Videos []fxMediaItem `json:"videos"`
}

type fxMediaItem struct {
	Type         string `json:"type"`
	URL          string `json:"url"`
	Width        int    `json:"width"`
	Height       int    `json:"height"`
	ThumbnailURL string `json:"thumbnail_url"`
	Format       string `json:"format"`
}

func (w *Worker) fetchFxTwitter(ctx context.Context, tw TweetRef) (*fxTweet, error) {
	apiCtx, cancel := context.WithTimeout(ctx, defaultHTTPAPITimeout)
	defer cancel()

	endpoint := fmt.Sprintf("%s/%s/status/%s", strings.TrimRight(w.fxAPIBase, "/"), url.PathEscape(tw.User), url.PathEscape(tw.TweetID))
	req, err := http.NewRequestWithContext(apiCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "wzyrm/0.1 (+https://github.com/user1303836/wzyrm)")
	req.Header.Set("Accept", "application/json")

	resp, err := w.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("fxtwitter HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
	if err != nil {
		return nil, err
	}
	var parsed fxAPIResponse
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, err
	}
	if parsed.Tweet == nil {
		return nil, errors.New("empty fxtwitter tweet payload")
	}
	return parsed.Tweet, nil
}

func collectFxMedia(t *fxTweet, photosOnly bool) []fxMediaItem {
	if t == nil || t.Media == nil {
		return nil
	}

	seen := make(map[string]struct{})
	var out []fxMediaItem
	add := func(m fxMediaItem, defaultType string) {
		u := strings.TrimSpace(m.URL)
		if u == "" {
			return
		}
		if m.Type == "" {
			m.Type = defaultType
		}
		typ := strings.ToLower(m.Type)
		if photosOnly && typ != "photo" && typ != "image" {
			return
		}
		if _, dup := seen[u]; dup {
			return
		}
		seen[u] = struct{}{}
		out = append(out, m)
	}

	if len(t.Media.All) > 0 {
		for _, m := range t.Media.All {
			add(m, "")
		}
	} else {
		for _, m := range t.Media.Photos {
			add(m, "photo")
		}
		if !photosOnly {
			for _, m := range t.Media.Videos {
				add(m, "video")
			}
		}
	}
	return out
}

func (w *Worker) fetchBlueskyPhotos(ctx context.Context, link MediaLink) []fxMediaItem {
	apiCtx, cancel := context.WithTimeout(ctx, defaultHTTPAPITimeout)
	defer cancel()

	atURI := fmt.Sprintf("at://%s/app.bsky.feed.post/%s", link.User, link.ItemID)
	endpoint := fmt.Sprintf("%s/xrpc/app.bsky.feed.getPostThread?uri=%s&depth=0",
		strings.TrimRight(w.bskyAPIBase, "/"), url.QueryEscape(atURI))
	req, err := http.NewRequestWithContext(apiCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil
	}
	req.Header.Set("Accept", "application/json")
	resp, err := w.client.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil
	}

	var parsed struct {
		Thread struct {
			Post struct {
				Embed struct {
					Images []struct {
						Fullsize    string `json:"fullsize"`
						AspectRatio *struct {
							Width  int `json:"width"`
							Height int `json:"height"`
						} `json:"aspectRatio"`
					} `json:"images"`
					Media *struct {
						Images []struct {
							Fullsize    string `json:"fullsize"`
							AspectRatio *struct {
								Width  int `json:"width"`
								Height int `json:"height"`
							} `json:"aspectRatio"`
						} `json:"images"`
					} `json:"media"`
				} `json:"embed"`
			} `json:"post"`
		} `json:"thread"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2*1024*1024)).Decode(&parsed); err != nil {
		return nil
	}

	var out []fxMediaItem
	for _, img := range parsed.Thread.Post.Embed.Images {
		if img.Fullsize == "" {
			continue
		}
		item := fxMediaItem{Type: "photo", URL: img.Fullsize}
		if img.AspectRatio != nil {
			item.Width = img.AspectRatio.Width
			item.Height = img.AspectRatio.Height
		}
		out = append(out, item)
	}
	if len(out) == 0 && parsed.Thread.Post.Embed.Media != nil {
		for _, img := range parsed.Thread.Post.Embed.Media.Images {
			if img.Fullsize == "" {
				continue
			}
			item := fxMediaItem{Type: "photo", URL: img.Fullsize}
			if img.AspectRatio != nil {
				item.Width = img.AspectRatio.Width
				item.Height = img.AspectRatio.Height
			}
			out = append(out, item)
		}
	}
	return out
}

func (w *Worker) fetchRedditPhotos(ctx context.Context, link MediaLink) []fxMediaItem {
	apiCtx, cancel := context.WithTimeout(ctx, defaultHTTPAPITimeout)
	defer cancel()

	jsonURL := strings.TrimRight(link.CanonicalURL, "/") + ".json?raw_json=1"
	req, err := http.NewRequestWithContext(apiCtx, http.MethodGet, jsonURL, nil)
	if err != nil {
		return nil
	}
	req.Header.Set("User-Agent", "wzyrm/0.1 (personal archiver)")
	req.Header.Set("Accept", "application/json")

	resp, err := w.client.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if img := w.fetchOGImage(ctx, link.CanonicalURL); img != "" {
			return []fxMediaItem{{Type: "photo", URL: img}}
		}
		return nil
	}

	var listings []struct {
		Data struct {
			Children []struct {
				Data struct {
					URL         string `json:"url"`
					PostHint    string `json:"post_hint"`
					IsGallery   bool   `json:"is_gallery"`
					GalleryData *struct {
						Items []struct {
							MediaID string `json:"media_id"`
						} `json:"items"`
					} `json:"gallery_data"`
					MediaMetadata map[string]struct {
						S struct {
							U string `json:"u"`
							X int    `json:"x"`
							Y int    `json:"y"`
						} `json:"s"`
					} `json:"media_metadata"`
				} `json:"data"`
			} `json:"children"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2*1024*1024)).Decode(&listings); err != nil || len(listings) == 0 || len(listings[0].Data.Children) == 0 {
		return nil
	}

	post := listings[0].Data.Children[0].Data
	var out []fxMediaItem
	if post.IsGallery && post.GalleryData != nil {
		for _, gi := range post.GalleryData.Items {
			meta, ok := post.MediaMetadata[gi.MediaID]
			if !ok || meta.S.U == "" {
				continue
			}
			out = append(out, fxMediaItem{Type: "photo", URL: meta.S.U, Width: meta.S.X, Height: meta.S.Y})
		}
		if len(out) > 0 {
			return out
		}
	}
	if post.PostHint == "image" || strings.Contains(strings.ToLower(post.URL), "i.redd.it/") {
		if post.URL != "" {
			return []fxMediaItem{{Type: "photo", URL: post.URL}}
		}
	}
	return nil
}

var pinimgSizeRe = regexp.MustCompile(`/(236x|474x|564x|736x)/`)

func (w *Worker) fetchPinterestPhotos(ctx context.Context, link MediaLink) []fxMediaItem {
	imgURL := w.fetchOGImage(ctx, link.CanonicalURL)
	if imgURL == "" {
		return nil
	}
	if strings.Contains(imgURL, "pinimg.com/") && pinimgSizeRe.MatchString(imgURL) {
		orig := pinimgSizeRe.ReplaceAllString(imgURL, "/originals/")
		hctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		req, err := http.NewRequestWithContext(hctx, http.MethodHead, orig, nil)
		if err == nil {
			if resp, err := w.client.Do(req); err == nil {
				resp.Body.Close()
				if resp.StatusCode >= 200 && resp.StatusCode < 300 {
					imgURL = orig
				}
			}
		}
		cancel()
	}
	return []fxMediaItem{{Type: "photo", URL: imgURL}}
}

func (w *Worker) fetchOGImage(ctx context.Context, pageURL string) string {
	hctx, cancel := context.WithTimeout(ctx, defaultHTTPAPITimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(hctx, http.MethodGet, pageURL, nil)
	if err != nil {
		return ""
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; wzyrm/0.1)")
	req.Header.Set("Accept", "text/html,application/xhtml+xml;q=0.9,*/*;q=0.8")

	resp, err := w.client.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return ""
	}

	doc, err := html.Parse(io.LimitReader(resp.Body, 1*1024*1024))
	if err != nil {
		return ""
	}
	var imgURL string
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if imgURL != "" {
			return
		}
		if n.Type == html.ElementNode && strings.EqualFold(n.Data, "meta") {
			var prop, name, content string
			for _, a := range n.Attr {
				switch strings.ToLower(a.Key) {
				case "property":
					prop = strings.ToLower(a.Val)
				case "name":
					name = strings.ToLower(a.Val)
				case "content":
					content = strings.TrimSpace(a.Val)
				}
			}
			if content != "" && (prop == "og:image" || prop == "og:image:secure_url" || name == "twitter:image") {
				if u, err := url.Parse(content); err == nil {
					u = resp.Request.URL.ResolveReference(u)
					if u.Scheme == "http" || u.Scheme == "https" {
						imgURL = u.String()
						return
					}
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return imgURL
}

func (w *Worker) downloadAndAttachMedia(
	ctx context.Context,
	item *model.Item,
	prefix, user, refID string,
	idx int,
	m fxMediaItem,
	existingHashes map[string]bool,
	maxBytes int64,
) error {
	dlCtx, cancel := context.WithTimeout(ctx, defaultMediaDLTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(dlCtx, http.MethodGet, m.URL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; wzyrm/0.1)")

	resp, err := w.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength > maxBytes {
		return fmt.Errorf("remote media exceeds max size (%d > %d)", resp.ContentLength, maxBytes)
	}

	tmpFile, err := os.CreateTemp(w.store.TempDir, "xdl-media-*")
	if err != nil {
		return err
	}
	tmpPath := tmpFile.Name()
	defer os.Remove(tmpPath)

	limited := io.LimitReader(resp.Body, maxBytes+1)
	written, copyErr := io.Copy(tmpFile, limited)
	closeErr := tmpFile.Close()
	if copyErr != nil {
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	if written <= 0 {
		return errors.New("empty response body")
	}
	if written > maxBytes {
		return fmt.Errorf("download exceeded max size (%d bytes)", maxBytes)
	}

	defer w.store.BeginIngest()()
	hash, size, mode, err := w.store.Store.PutFromFile(ctx, tmpPath, false)
	if err != nil {
		return err
	}
	if existingHashes[hash] {
		return nil
	}

	ct := resp.Header.Get("Content-Type")
	ext := inferMediaExt(m.URL, m.Type, ct)
	safeUser := sanitizeUserToken(user)
	filename := fmt.Sprintf("%s_%s_%s_%d%s", prefix, safeUser, sanitizeUserToken(refID), idx, ext)
	kind, normMime := storage.ClassifyAttachment(filename, ct)

	var widthPtr, heightPtr *int
	if m.Width > 0 {
		wv := m.Width
		widthPtr = &wv
	}
	if m.Height > 0 {
		hv := m.Height
		heightPtr = &hv
	}

	att, ev, err := w.db.AddAttachmentToItem(ctx, item.ID, db.CreateAttachmentInput{
		Kind:           kind,
		StorageMode:    mode,
		StorageBackend: w.store.Store.BackendName(),
		BlobHash:       hash,
		Filename:       filename,
		MimeType:       normMime,
		SizeBytes:      size,
		Width:          widthPtr,
		Height:         heightPtr,
	}, "system:xdl")
	if err != nil {
		return err
	}

	existingHashes[hash] = true
	w.store.EnsureViewSymlink(item.ChannelSlug, att.StorageMode, att.BlobHash, att.LinkedPath, att.Filename, att.CreatedAt)
	if w.media != nil {
		w.media.Enqueue(att.ID)
	}
	if w.bus != nil {
		w.bus.Publish(ev)
	}
	return nil
}

func fxPrimaryText(t *fxTweet) string {
	if t == nil {
		return ""
	}
	best := strings.TrimSpace(t.Text)
	if t.RawText != nil {
		if raw := strings.TrimSpace(t.RawText.Text); len([]rune(raw)) > len([]rune(best)) {
			best = raw
		}
	}
	return best
}

func formatFxAuthor(a *fxAuthor) string {
	if a == nil {
		return ""
	}
	name := strings.TrimSpace(a.Name)
	handle := strings.TrimPrefix(strings.TrimSpace(a.ScreenName), "@")
	switch {
	case name != "" && handle != "":
		return fmt.Sprintf("%s (@%s)", name, handle)
	case handle != "":
		return "@" + handle
	default:
		return name
	}
}

func (w *Worker) enrichLinkEmbed(ctx context.Context, item *model.Item, tw TweetRef, fx *fxTweet) {
	if fx == nil || item == nil {
		return
	}
	fresh, err := w.db.GetItem(ctx, item.ID)
	if err != nil || fresh == nil || len(fresh.Links) == 0 {
		return
	}
	title := formatFxAuthor(fx.Author)
	mainText := fxPrimaryText(fx)

	var textParts []string
	var mdParts []string
	if mainText != "" {
		textParts = append(textParts, mainText)
		mdParts = append(mdParts, mainText)
	}
	if fx.Article != nil {
		var artParts []string
		if at := strings.TrimSpace(fx.Article.Title); at != "" {
			artParts = append(artParts, at)
		}
		if fx.Article.Content != nil && len(fx.Article.Content.Blocks) > 0 {
			var blks []string
			for _, b := range fx.Article.Content.Blocks {
				if bt := strings.TrimSpace(b.Text); bt != "" {
					blks = append(blks, bt)
				}
			}
			if len(blks) > 0 {
				artParts = append(artParts, strings.Join(blks, "\n\n"))
			}
		} else if p := strings.TrimSpace(fx.Article.PreviewText); p != "" {
			artParts = append(artParts, p)
		}
		if joined := strings.Join(artParts, "\n\n"); joined != "" && !strings.Contains(mainText, joined) {
			textParts = append(textParts, joined)
			mdParts = append(mdParts, joined)
		}
	}
	if fx.Quote != nil {
		if qText := fxPrimaryText(fx.Quote); qText != "" {
			qAuthor := formatFxAuthor(fx.Quote.Author)
			if qAuthor != "" {
				textParts = append(textParts, fmt.Sprintf("Quoted %s:\n%s", qAuthor, qText))
			} else {
				textParts = append(textParts, "Quoted:\n"+qText)
			}
			var qLines []string
			if qAuthor != "" {
				qLines = append(qLines, "> **"+qAuthor+"**")
			}
			for _, ln := range strings.Split(qText, "\n") {
				qLines = append(qLines, "> "+ln)
			}
			mdParts = append(mdParts, strings.Join(qLines, "\n"))
		}
	}

	fullText := strings.TrimSpace(strings.Join(textParts, "\n\n"))
	fullMD := strings.TrimSpace(strings.Join(mdParts, "\n\n"))
	previewBase := mainText
	if previewBase == "" {
		previewBase = fullText
	}
	desc := buildConcisePreview(previewBase, 240)
	if title == "" && desc == "" && fullText == "" {
		return
	}

	for _, l := range fresh.Links {
		if l.URL == tw.OriginalURL || strings.Contains(l.URL, "/status/"+tw.TweetID) || strings.Contains(l.URL, "/statuses/"+tw.TweetID) {
			writeText, writeMD := fullText, fullMD
			if len([]rune(strings.TrimSpace(l.ArticleText))) > len([]rune(writeText)) {
				writeText, writeMD = "", ""
			}
			if ev, err := w.db.UpdateLinkEmbedWithArticle(ctx, l.ID, tw.CanonicalURL, "x.com", title, desc, l.ImageBlobHash, l.FaviconHash, writeMD, writeText, "ready"); err == nil {
				w.publishLinkEnriched(ctx, ev, item.ID)
			}
			return
		}
	}
}

func inferMediaExt(rawURL, mediaType, contentType string) string {
	if u, err := url.Parse(rawURL); err == nil {
		if f := strings.ToLower(strings.TrimSpace(u.Query().Get("format"))); f != "" {
			switch f {
			case "jpg", "jpeg":
				return ".jpg"
			case "png":
				return ".png"
			case "webp":
				return ".webp"
			case "gif":
				return ".gif"
			case "mp4":
				return ".mp4"
			}
		}
		if ext := strings.ToLower(path.Ext(u.Path)); ext != "" && len(ext) <= 5 {
			switch ext {
			case ".jpg", ".jpeg", ".png", ".webp", ".gif", ".mp4", ".webm", ".mov":
				return ext
			}
		}
	}
	mt := strings.ToLower(strings.TrimSpace(strings.Split(contentType, ";")[0]))
	switch mt {
	case "image/jpeg":
		return ".jpg"
	case "image/png":
		return ".png"
	case "image/webp":
		return ".webp"
	case "image/gif":
		return ".gif"
	case "video/mp4":
		return ".mp4"
	case "video/webm":
		return ".webm"
	}
	if exts, err := mime.ExtensionsByType(mt); err == nil && len(exts) > 0 {
		return exts[0]
	}
	if strings.EqualFold(mediaType, "video") || strings.EqualFold(mediaType, "gif") {
		return ".mp4"
	}
	return ".jpg"
}

func isIgnoredYtdlpFile(name string) bool {
	lower := strings.ToLower(name)
	if strings.HasPrefix(lower, ".") {
		return true
	}
	for _, suf := range []string{".part", ".ytdl", ".json", ".description", ".tmp", ".aria2", ".vtt", ".srt"} {
		if strings.HasSuffix(lower, suf) {
			return true
		}
	}
	return false
}

func sanitizeUserToken(s string) string {
	s = strings.TrimSpace(s)
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "media"
	}
	return b.String()
}

func sanitizeFilename(name, fallback string) string {
	base := filepath.Base(strings.TrimSpace(name))
	if base == "" || base == "." || base == "/" {
		return fallback
	}
	return base
}

var (
	cgnatNet = func() *net.IPNet {
		_, n, _ := net.ParseCIDR("100.64.0.0/10")
		return n
	}()
	thisNet = func() *net.IPNet {
		_, n, _ := net.ParseCIDR("0.0.0.0/8")
		return n
	}()
)

func safeDialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	if len(ips) == 0 {
		return nil, errors.New("no ip addresses resolved")
	}
	for _, ipAddr := range ips {
		if isBlockedIP(ipAddr.IP) {
			return nil, errors.New("blocked private/internal address")
		}
	}
	dialer := &net.Dialer{Timeout: 8 * time.Second}
	return dialer.DialContext(ctx, network, net.JoinHostPort(ips[0].IP.String(), port))
}

func isBlockedIP(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if ip4 := ip.To4(); ip4 != nil {
		ip = ip4
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return true
	}
	if ip.Equal(net.IPv4bcast) {
		return true
	}
	if cgnatNet != nil && cgnatNet.Contains(ip) {
		return true
	}
	if thisNet != nil && thisNet.Contains(ip) {
		return true
	}
	return false
}
