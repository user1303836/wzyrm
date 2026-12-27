package xdl

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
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
	defaultVideoDLTimeout   = 5 * time.Minute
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

// ToolEnsureFunc ensures required media tools (yt-dlp, ffmpeg/ffprobe, JS runtime) are installed.
type ToolEnsureFunc func(ctx context.Context) error

type ytdlpExecFunc func(ctx context.Context, ytdlpPath string, args []string, outDir string, maxBytes int64) error

type Worker struct {
	cfg              *config.Config
	db               *db.DB
	store            *storage.Manager
	bus              *events.Bus
	media            *media.Processor
	tools            *tools.Manager
	binMu            sync.RWMutex
	ytdlpPath        string // explicit test override only
	ensureTools      ToolEnsureFunc
	jsRuntimesFn     func(dataDir string) []tools.JSRuntime
	execCmd          ytdlpExecFunc
	updateYtdlp      func(ctx context.Context) (tools.ToolStatus, error)
	updateMu         sync.Mutex
	lastAutoUpdate   time.Time
	client           *http.Client
	fxAPIBase        string
	bskyAPIBase      string
	arenaAPIBase     string
	arenaMaxBlocks   int
	arenaDownloads   chan struct{}
	arenaSpace       arenaSpace
	arenaAPI         arenaRateLimit
	arenaCDN         arenaRateLimit
	arxivMu          sync.Mutex
	lastArxivQuery   time.Time
	processing       sync.Map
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
		cfg:            cfg,
		db:             database,
		store:          store,
		bus:            bus,
		media:          mediaProc,
		tools:          tools.NewManager(cfg.DataDir, cfg.Media.YtdlpPath),
		fxAPIBase:      defaultFxAPIBase,
		bskyAPIBase:    defaultBskyAPIBase,
		arenaAPIBase:   "https://api.are.na/v3",
		arenaMaxBlocks: 200,
		arenaDownloads: make(chan struct{}, 4),
		ytdlpTimeout:   defaultYtdlpTimeout,
		queue:          make(chan string, 512),
		client: &http.Client{
			Transport:     transport,
			Timeout:       defaultMediaDLTimeout,
			CheckRedirect: publicRedirect,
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

func (w *Worker) SetEnsureTools(fn ToolEnsureFunc) {
	if w != nil {
		w.binMu.Lock()
		w.ensureTools = fn
		w.binMu.Unlock()
	}
}

func (w *Worker) getEnsureTools() ToolEnsureFunc {
	if w == nil {
		return nil
	}
	w.binMu.RLock()
	fn := w.ensureTools
	w.binMu.RUnlock()
	return fn
}

func (w *Worker) dataDir() string {
	if w == nil || w.cfg == nil {
		return ""
	}
	return w.cfg.DataDir
}

func (w *Worker) findJSRuntimes() []tools.JSRuntime {
	if w != nil {
		w.binMu.RLock()
		fn := w.jsRuntimesFn
		w.binMu.RUnlock()
		if fn != nil {
			return fn(w.dataDir())
		}
	}
	return tools.FindJSRuntimes(w.dataDir())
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
		if configured := media.FindBinary(w.cfg.Media.YtdlpPath, "yt-dlp"); configured != "" {
			return configured
		}
		if p, managed := tm.Resolve(); managed {
			return p
		}
		return ""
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
	if settings.MaxDownloadMB > 0 && settings.MaxDownloadMB < 1<<43 {
		return settings.MaxDownloadMB * 1024 * 1024
	}
	return defaultMaxDownloadBytes
}

func (w *Worker) ProcessItem(ctx context.Context, itemID string) {
	if w == nil || w.cfg == nil {
		return
	}
	// The two queue consumers can receive Retry for the same item at the same time.
	if _, busy := w.processing.LoadOrStore(itemID, struct{}{}); busy {
		return
	}
	defer w.processing.Delete(itemID)
	settings := EffectiveSettings(ctx, w.db, w.cfg)
	if !settings.AutoDownloadMedia {
		return
	}

	item, err := w.db.GetItem(ctx, itemID)
	if err != nil {
		return
	}

	links := captureLinks(item.Body, settings.AutoDownloadDirectFiles)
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
		if link.Platform != "direct" && !settings.Platforms[link.Platform] {
			continue
		}
		w.processMediaLink(ctx, item, link, existingHashes, maxBytes)
	}
}

var (
	errYtdlpRequired         = errors.New("yt-dlp is required to download this video")
	errMediaToolsSetupFailed = errors.New("media tools setup failed")
)

func wrapSetupErr(err error) error {
	if err == nil {
		return errMediaToolsSetupFailed
	}
	return fmt.Errorf("%w: %v", errMediaToolsSetupFailed, err)
}

func (w *Worker) needsToolsUpfront(link MediaLink, spec PlatformSpec, ytdlpBin string) bool {
	if link.Platform == "arena" {
		return false
	}
	if ytdlpBin == "" && spec.NeedsYtdlp && !spec.HasFallback {
		return true
	}
	if link.Platform == "bilibili" && w.media != nil && !w.media.HasFFmpeg() {
		return true
	}
	if link.Platform == "youtube" {
		if w.media != nil && !w.media.HasFFmpeg() {
			return true
		}
		if len(w.findJSRuntimes()) == 0 {
			return true
		}
	}
	return false
}

func (w *Worker) publishDownload(ctx context.Context, itemID, eventType string, payload any) {
	if w.bus == nil {
		return
	}
	// A merge or move can finish while the download is waiting on the network.
	channelID, threadID, err := w.db.ItemLocation(ctx, itemID)
	if err != nil {
		return
	}
	w.bus.Publish(&model.Event{
		Type:      eventType,
		ChannelID: channelID,
		ThreadID:  threadID,
		ItemID:    itemID,
		ActorID:   "system:xdl",
		Timestamp: time.Now().UTC(),
		Payload:   payload,
	})
}

func (w *Worker) processMediaLink(ctx context.Context, item *model.Item, link MediaLink, existingHashes map[string]bool, maxBytes int64) {
	spec := platformByID[link.Platform]
	platformLabel := spec.Label
	if link.Platform == "direct" {
		platformLabel = "Direct file"
	}
	if platformLabel == "" {
		platformLabel = link.Platform
	}
	missingTool := func() {
		log.Printf("xdl: yt-dlp not found for %s (%s)", link.Platform, link.CanonicalURL)
		w.publishDownload(ctx, item.ID, "xdl.missing_tool", map[string]string{
			"tool":           "yt-dlp",
			"platform":       link.Platform,
			"platform_label": platformLabel,
			"item_id":        item.ID,
			"url":            link.CanonicalURL,
		})
	}
	basePayload := func() map[string]any {
		return map[string]any{
			"item_id":        item.ID,
			"platform":       link.Platform,
			"platform_label": platformLabel,
			"url":            link.CanonicalURL,
		}
	}
	emitStarted := func(phase string) {
		p := basePayload()
		p["phase"] = phase
		w.publishDownload(ctx, item.ID, "xdl.started", p)
	}

	var ytdlpBin string
	if link.Platform != "arena" && link.Platform != "direct" && (spec.extract == nil || spec.HasFallback) {
		ytdlpBin = w.resolveYtdlpPath()
	}

	ensureFn := w.getEnsureTools()
	ensured := false
	if w.needsToolsUpfront(link, spec, ytdlpBin) && ensureFn != nil {
		emitStarted("preparing")
		ensureErr := ensureFn(ctx)
		ensured = true
		ytdlpBin = w.resolveYtdlpPath()
		if ytdlpBin == "" && spec.NeedsYtdlp && !spec.HasFallback {
			log.Printf("xdl: prepare media tools failed for %s (%s): %v", link.Platform, link.CanonicalURL, ensureErr)
			p := basePayload()
			p["status"] = "failed"
			p["error"] = trimErrMsg(sanitizeXdlError(wrapSetupErr(ensureErr)), 240)
			p["retryable"] = true
			w.publishDownload(ctx, item.ID, "xdl.finished", p)
			return
		}
		if ensureErr != nil {
			log.Printf("xdl: partial media tools setup warning for %s (%s): %v", link.Platform, link.CanonicalURL, ensureErr)
		}
	} else if ytdlpBin == "" && spec.NeedsYtdlp && !spec.HasFallback {
		missingTool()
		return
	}

	before := len(existingHashes)
	// A status-shaped URL on an unknown host is only a candidate until
	// the instance confirms the public post and its author.
	probe := link.Platform == "direct" && link.Kind == "probe"
	if !probe && link.Platform != "mastodon" {
		emitStarted("downloading")
	}
	var lazyEnsure func(canFallback bool) (string, error)
	if ensureFn != nil && !ensured {
		lazyEnsure = func(canFallback bool) (string, error) {
			if ensured {
				return ytdlpBin, nil
			}
			emitStarted("preparing")
			ensureErr := ensureFn(ctx)
			ensured = true
			ytdlpBin = w.resolveYtdlpPath()
			if ensureErr != nil {
				log.Printf("xdl: lazy media tools setup warning for %s (%s): %v", link.Platform, link.CanonicalURL, ensureErr)
			}
			if ytdlpBin != "" || canFallback {
				emitStarted("downloading")
			}
			return ytdlpBin, ensureErr
		}
	}

	var err error
	if probe {
		started := false
		err = w.probeFile(ctx, item, link.CanonicalURL, existingHashes, maxBytes, func() {
			started = true
			emitStarted("downloading")
		})
		if !started {
			if !errors.Is(err, errDownloadLimit) {
				return
			}
			emitStarted("downloading")
		}
	} else if spec.extract != nil {
		post, lookupErr := spec.extract(w, ctx, link, maxBytes)
		if link.Platform == "mastodon" {
			if lookupErr != nil {
				return
			}
			emitStarted("downloading")
		}
		err = w.archiveSource(ctx, item, link, post, lookupErr, existingHashes, maxBytes)
		if err != nil && spec.HasFallback && canRetrySource(err) && ctx.Err() == nil && len(existingHashes) == before {
			err = w.downloadLink(ctx, ytdlpBin, item, link, existingHashes, maxBytes, lazyEnsure)
		}
	} else {
		err = w.downloadLink(ctx, ytdlpBin, item, link, existingHashes, maxBytes, lazyEnsure)
	}
	needsLazyYouTubeJS := link.Platform == "youtube" && !ensured && !w.hasManagedDeno() && isYouTubeJSRuntimeOrChallengeError(err)
	if ensureFn != nil && !ensured && ctx.Err() == nil && (errors.Is(err, errYtdlpRequired) || needsLazyYouTubeJS) {
		wasYtdlpMissing := errors.Is(err, errYtdlpRequired)
		emitStarted("preparing")
		ensureErr := ensureFn(ctx)
		ensured = true
		ytdlpBin = w.resolveYtdlpPath()
		if ytdlpBin != "" && (!needsLazyYouTubeJS || ensureErr == nil || w.hasManagedDeno()) {
			emitStarted("downloading")
			err = w.downloadLink(ctx, ytdlpBin, item, link, existingHashes, maxBytes, nil)
		} else if wasYtdlpMissing {
			log.Printf("xdl: lazy media tools setup failed for %s (%s): %v", link.Platform, link.CanonicalURL, ensureErr)
			err = wrapSetupErr(ensureErr)
		}
	}

	payload := basePayload()
	switch {
	case err != nil:
		if errors.Is(err, errYtdlpRequired) {
			missingTool()
		}
		payload["status"] = "failed"
		payload["error"] = trimErrMsg(sanitizeXdlError(err), 240)
		payload["retryable"] = true
	case len(existingHashes) > before || link.Platform == "arena":
		payload["status"] = "ok"
	default:
		payload["status"] = "skipped"
	}
	w.publishDownload(ctx, item.ID, "xdl.finished", payload)
}

func (w *Worker) downloadLink(ctx context.Context, ytdlpBin string, item *model.Item, link MediaLink, existingHashes map[string]bool, maxBytes int64, lazyEnsure func(bool) (string, error)) error {
	if link.Kind == "short" && (link.Platform == "bilibili" || link.Platform == "facebook") {
		resolved, err := w.resolveShortVideo(ctx, link)
		if err != nil {
			return err
		}
		link.CanonicalURL = resolved
	}
	if platformByID[link.Platform].extract != nil {
		if ytdlpBin == "" {
			return errYtdlpRequired
		}
		count, err := w.downloadWithYtdlp(ctx, ytdlpBin, item, link, existingHashes, maxBytes)
		if count == 0 && err == nil {
			return errors.New("no public media was available within the download limit")
		}
		return err
	}
	prefix, user := link.Platform, link.User
	var files []fxMediaItem
	var lookupErr error
	probeWithYtdlp := false
	switch link.Platform {
	case "direct":
		_, err := w.downloadFile(ctx, item, remoteFile{URL: link.CanonicalURL}, existingHashes, maxBytes)
		return err
	case "arena":
		return w.archiveArena(ctx, item, link, existingHashes, maxBytes)

	case "instagram":
		return w.archiveInstagram(ctx, ytdlpBin, item, link, existingHashes, maxBytes, lazyEnsure)

	case "x":
		ref := TweetRef{User: link.User, TweetID: link.ItemID, OriginalURL: link.OriginalURL, CanonicalURL: link.CanonicalURL}
		var tweet *fxTweet
		tweet, lookupErr = w.fetchFxTwitter(ctx, ref)
		if lookupErr == nil {
			w.enrichLinkEmbed(ctx, item, ref, tweet)
			files = collectFxMedia(tweet)
			if tweet.Author != nil && strings.TrimSpace(tweet.Author.ScreenName) != "" {
				user = strings.TrimSpace(tweet.Author.ScreenName)
			}
		}
	case "bluesky":
		prefix = "bsky"
		files, lookupErr = w.fetchBlueskyMedia(ctx, link)
	case "reddit":
		files, lookupErr = w.fetchRedditMedia(ctx, link)
	default:
		probeWithYtdlp = true
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if !probeWithYtdlp && lookupErr == nil && len(files) == 0 {
		return nil
	}

	// Only the X extractor uses a different service from the metadata lookup.
	httpErr, _ := lookupErr.(*postHTTPError)
	if httpErr != nil && httpErr.status == http.StatusTooManyRequests && link.Platform != "x" {
		return lookupErr
	}
	var setupErr error
	if link.Platform == "x" && lazyEnsure != nil && slices.ContainsFunc(files, fxMediaItem.isVideo) {
		hasHLSVideo := slices.ContainsFunc(files, func(f fxMediaItem) bool {
			return f.isVideo() && (f.hasHLS || f.requiresYtdlp())
		})
		canFallback := slices.ContainsFunc(files, func(f fxMediaItem) bool {
			return !f.requiresYtdlp()
		})
		if ytdlpBin == "" || (hasHLSVideo && w.media != nil && !w.media.HasFFmpeg()) {
			var ensuredBin string
			ensuredBin, setupErr = lazyEnsure(canFallback)
			if ensuredBin != "" {
				ytdlpBin = ensuredBin
			}
		}
	}

	var mainVideos, quoteVideos, articleVideos int
	for _, f := range files {
		if !f.isVideo() {
			continue
		}
		switch {
		case f.fromArticle:
			articleVideos++
		case f.fromQuote:
			quoteVideos++
		default:
			mainVideos++
		}
	}

	var downloaded int
	var ytErr error
	if ytdlpBin != "" && (probeWithYtdlp || lookupErr != nil || slices.ContainsFunc(files, fxMediaItem.isVideo)) {
		downloaded, ytErr = w.downloadWithYtdlp(ctx, ytdlpBin, item, link, existingHashes, maxBytes)
	}
	if downloaded > 0 {
		if link.Platform != "x" {
			files = slices.DeleteFunc(files, fxMediaItem.isVideo)
		} else {
			dropQuoteVideos := quoteVideos > 0 && downloaded >= mainVideos+quoteVideos
			dropArticleVideos := articleVideos > 0 && mainVideos == 0 && quoteVideos == 0 && downloaded >= articleVideos
			files = slices.DeleteFunc(files, func(f fxMediaItem) bool {
				if !f.isVideo() {
					return false
				}
				if f.fromArticle {
					return dropArticleVideos
				}
				if f.fromQuote {
					return dropQuoteVideos
				}
				return true
			})
		}
	} else {
		switch link.Platform {
		case "pinterest":
			prefix, user = "pin", "pin"
			files = w.fetchPinterestPhotos(ctx, link)
		case "reddit":
			if httpErr != nil && httpErr.status == http.StatusForbidden {
				if imgURL := w.fetchOGImage(ctx, link.CanonicalURL); imgURL != "" {
					files = []fxMediaItem{{Type: "photo", URL: imgURL}}
				}
			}
		}
		if len(files) == 0 {
			if lookupErr != nil {
				return lookupErr
			}
			return ytErr
		}
	}

	var downloadErr error
	if downloaded > 0 {
		downloadErr = ytErr
	}
	quoteErrs := make(map[string]error)
	if link.Platform == "x" && ytdlpBin != "" {
		var quotes []MediaLink
		seenQuotes := make(map[string]bool)
		for _, f := range files {
			if !f.isVideo() || !f.fromQuote || f.fromArticle || f.sourceURL == "" {
				continue
			}
			qLink, ok := ParseMediaURL(f.sourceURL)
			if !ok || qLink.Platform != "x" || qLink.ItemID == "" || qLink.ItemID == link.ItemID || seenQuotes[qLink.ItemID] {
				continue
			}
			seenQuotes[qLink.ItemID] = true
			quotes = append(quotes, qLink)
		}
		for _, qLink := range quotes {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			qDownloaded, qErr := w.downloadWithYtdlpOpts(ctx, ytdlpBin, item, qLink, existingHashes, maxBytes, false)
			if qDownloaded > 0 {
				qID := qLink.ItemID
				files = slices.DeleteFunc(files, func(it fxMediaItem) bool {
					if !it.isVideo() || !it.fromQuote || it.fromArticle {
						return false
					}
					parsed, ok := ParseMediaURL(it.sourceURL)
					return ok && parsed.Platform == "x" && parsed.ItemID == qID
				})
				if qErr != nil && downloadErr == nil {
					downloadErr = qErr
				}
			} else if qErr != nil {
				quoteErrs[qLink.ItemID] = qErr
			}
		}
	}
	for i, file := range files {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if file.requiresYtdlp() {
			errForFile := ytErr
			if file.fromQuote {
				if qLink, ok := ParseMediaURL(file.sourceURL); ok && qLink.Platform == "x" && quoteErrs[qLink.ItemID] != nil {
					errForFile = quoteErrs[qLink.ItemID]
				}
			}
			switch {
			case ytdlpBin == "" && setupErr != nil:
				downloadErr = wrapSetupErr(setupErr)
			case ytdlpBin == "":
				downloadErr = errYtdlpRequired
			case errForFile != nil:
				downloadErr = errForFile
			default:
				downloadErr = errors.New("yt-dlp returned no video")
			}
			continue
		}
		if err := w.downloadAndAttachMedia(ctx, item, prefix, user, link.ItemID, i+1, file, existingHashes, maxBytes); err != nil {
			log.Printf("xdl: %s media download %s: %v", link.Platform, link.ItemID, err)
			if downloadErr == nil {
				downloadErr = err
			}
		}
	}
	return downloadErr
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
	return w.downloadWithYtdlpOpts(ctx, ytdlpBin, item, link, existingHashes, maxBytes, true)
}

func (w *Worker) downloadWithYtdlpOpts(ctx context.Context, ytdlpBin string, item *model.Item, link MediaLink, existingHashes map[string]bool, maxBytes int64, enrichLink bool) (int, error) {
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

	if enrichLink {
		if info := readYtdlpInfoJSON(tmpDir, names); info != nil {
			w.enrichLinkFromInfoJSON(ctx, item.ID, link, info)
		}
	}

	if runErr != nil {
		log.Printf("xdl: yt-dlp failed for %s (%s): %v", link.Platform, link.CanonicalURL, runErr)
		return 0, runErr
	}

	extractedTranscript, cues := readSubtitlesFromDir(tmpDir)

	attached, duplicates := 0, 0
	var outputErr error
	firstAttID := ""
	for _, name := range names {
		if isIgnoredYtdlpFile(name) {
			continue
		}
		fp := filepath.Join(tmpDir, name)
		st, err := os.Stat(fp)
		if err != nil || st.Size() <= 0 {
			outputErr = errors.New("downloaded media is empty or unreadable")
			continue
		}
		if st.Size() > maxBytes {
			outputErr = errDownloadLimit
			continue
		}

		finish := w.store.BeginIngest()
		hash, size, mode, err := w.store.Store.PutFromFile(ctx, fp, false)
		if err != nil {
			finish()
			log.Printf("xdl: store yt-dlp output %s: %v", name, err)
			outputErr = errors.New("could not save the downloaded file to storage")
			continue
		}
		if existingHashes[hash] {
			finish()
			duplicates++
			continue
		}

		fallbackName := fmt.Sprintf("%s_%s_%d%s", link.Platform, sanitizeUserToken(link.ItemID), attached+1, filepath.Ext(name))
		filename := sanitizeFilename(name, fallbackName)
		kind, normMime := storage.ClassifyAttachment(filename, "")

		transcript := ""
		var timed []model.TranscriptCue
		if attached == 0 && extractedTranscript != "" {
			transcript, timed = extractedTranscript, cues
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
			TranscriptCues: timed,
		}, "system:xdl")
		if err != nil {
			finish()
			log.Printf("xdl: attach yt-dlp file %s: %v", filename, err)
			outputErr = errors.New("could not attach the downloaded file to the post")
			continue
		}

		existingHashes[hash] = true
		if firstAttID == "" {
			firstAttID = att.ID
		}
		attached++
		w.ensureAttachmentView(ctx, ev.ChannelID, att)
		finish()
		if w.media != nil {
			w.media.Enqueue(att.ID)
		}
		if w.bus != nil {
			w.bus.Publish(ev)
		}
	}

	// Best-effort separate subtitle pass on YouTube so timedtext HTTP 429s never abort or discard video downloads.
	if link.Platform == "youtube" && firstAttID != "" && extractedTranscript == "" && w.runYtdlp == nil && w.execCmd == nil && ctx.Err() == nil {
		if transcript, timed := w.fetchYouTubeSubtitles(ctx, ytdlpBin, link); transcript != "" {
			if ev, err := w.db.UpdateAttachmentTranscript(ctx, firstAttID, transcript, timed, "system:xdl"); err == nil && ev != nil && w.bus != nil {
				w.bus.Publish(ev)
			}
		}
	}
	return attached + duplicates, outputErr
}

var (
	xSizeStepDownRes       = []int{1080, 720, 480}
	defaultSizeStepDownRes = []int{720, 480}
)

func (w *Worker) buildYtdlpArgs(link MediaLink, outDir string, maxBytes int64) []string {
	return w.buildYtdlpArgsWithMaxRes(link, outDir, maxBytes, 0)
}

func (w *Worker) buildYtdlpArgsWithMaxRes(link MediaLink, outDir string, maxBytes int64, maxRes int) []string {
	spec := platformByID[link.Platform]
	maxMB := maxBytes / (1024 * 1024)
	if maxMB <= 0 {
		maxMB = 1
	}

	playlist := "--no-playlist"
	if link.Platform == "instagram" {
		playlist = "--yes-playlist"
	}
	args := []string{
		playlist,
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

	hasFFmpeg := w.media != nil && w.media.HasFFmpeg()
	switch {
	case spec.AudioOnly:
		// Prefer MP3/M4A/FLAC so SoundCloud/Bandcamp downloads play natively in macOS WKWebView and DAWs.
		args = append(args, "-f", "bestaudio[ext=mp3]/bestaudio[ext=m4a]/bestaudio[ext=flac]/bestaudio/best")

	case link.Platform == "x":
		// X inflates filesize_approx 3-10x above actual Content-Length; rely on --max-filesize + step-down retries,
		// and use -S res (min(w,h)) without [height<=1080] or ba[ext=m4a] so portrait 4K/1080p and HLS audio stay lossless.
		sortSpec := "res,fps,proto:https,tbr,vcodec:h264,acodec:aac,ext:mp4:m4a"
		if maxRes > 0 {
			sortSpec = fmt.Sprintf("res:%d,fps,proto:https,tbr,vcodec:h264,acodec:aac,ext:mp4:m4a", maxRes)
		}
		if hasFFmpeg {
			args = append(args,
				"-f", "bv*+ba/b/bv*",
				"-S", sortSpec,
				"--merge-output-format", "mp4",
			)
		} else {
			args = append(args,
				"-f", "b[ext=mp4]/b/bv*/best",
				"-S", sortSpec,
			)
		}

	case link.Platform == "youtube":
		capHeight := 1080
		if maxRes > 0 && maxRes < capHeight {
			capHeight = maxRes
		}
		if hasFFmpeg {
			args = append(args,
				"-f", fmt.Sprintf("bv*[height<=%d][vcodec^=avc1][ext=mp4]+ba[ext=m4a]/bv*[height<=%d][ext=mp4]+ba[ext=m4a]/b[height<=%d][ext=mp4]/bv*[height<=%d]+ba/best", capHeight, capHeight, capHeight, capHeight),
				"--merge-output-format", "mp4",
			)
		} else {
			args = append(args, "-f", fmt.Sprintf("b[height<=%d][ext=mp4]/best[ext=mp4]/best", capHeight))
		}

	default:
		// Use -S res:N (min(w,h)) so vertical 1080x1920/720x1280 videos aren't rejected by [height<=1080]
		// and HLS audio streams with non-m4a extensions still merge cleanly.
		resCap := 1080
		if maxRes > 0 && maxRes < resCap {
			resCap = maxRes
		}
		sortSpec := fmt.Sprintf("res:%d,fps,vcodec:h264,acodec:aac,ext:mp4:m4a,tbr", resCap)
		if hasFFmpeg {
			args = append(args,
				"-f", "bv*+ba/b/bv*",
				"-S", sortSpec,
				"--merge-output-format", "mp4",
			)
		} else {
			args = append(args,
				"-f", "b[ext=mp4]/b/bv*/best",
				"-S", sortSpec,
			)
		}
	}

	if link.Platform == "youtube" {
		args = append(args, "--remote-components", "ejs:github")
		for _, rt := range w.findJSRuntimes() {
			args = append(args, "--js-runtimes", rt.YtdlpArg())
		}
	}

	args = append(args, "-o", filepath.Join(outDir, "%(id)s_%(playlist_index|1)s.%(ext)s"), link.CanonicalURL)
	return args
}

func (w *Worker) buildYtdlpYouTubeFallbackArgs(link MediaLink, outDir string, maxBytes int64) []string {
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

	if w.media != nil && w.media.HasFFmpeg() {
		args = append(args,
			"-f", "bv*[height<=1080]+ba/b[height<=1080]/bv*+ba/best",
			"--merge-output-format", "mp4",
		)
	} else {
		args = append(args, "-f", "b[height<=1080]/best")
	}

	args = append(args,
		"--extractor-args", "youtube:player_client=android_vr,web",
		"--remote-components", "ejs:github",
	)
	for _, rt := range w.findJSRuntimes() {
		args = append(args, "--js-runtimes", rt.YtdlpArg())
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
		"--remote-components", "ejs:github",
	}
	for _, rt := range w.findJSRuntimes() {
		args = append(args, "--js-runtimes", rt.YtdlpArg())
	}
	args = append(args, "-o", filepath.Join(outDir, "%(id)s_%(playlist_index|1)s.%(ext)s"), link.CanonicalURL)
	return args
}

func (w *Worker) fetchYouTubeSubtitles(ctx context.Context, ytdlpPath string, link MediaLink) (string, []model.TranscriptCue) {
	subDir, err := os.MkdirTemp(w.store.TempDir, "xdl-subs-*")
	if err != nil {
		return "", nil
	}
	defer os.RemoveAll(subDir)

	subCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	cmd := exec.CommandContext(subCtx, ytdlpPath, w.buildYtdlpSubtitleArgs(link, subDir)...)
	if env := w.ytdlpSubprocessEnv(); env != nil {
		cmd.Env = env
	}
	_ = cmd.Run()
	return readSubtitlesFromDir(subDir)
}

func readSubtitlesFromDir(dir string) (string, []model.TranscriptCue) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", nil
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	var parts []string
	var cues []model.TranscriptCue
	for _, name := range names {
		lower := strings.ToLower(name)
		if strings.HasSuffix(lower, ".vtt") || strings.HasSuffix(lower, ".srt") {
			if raw, err := os.ReadFile(filepath.Join(dir, name)); err == nil {
				if parsed, timed := ParseSubtitles(string(raw)); parsed != "" {
					parts = append(parts, parsed)
					cues = append(cues, timed...)
				}
			}
		}
	}
	return strings.Join(parts, "\n"), cues
}

func findJSRuntimes() []string {
	rts := tools.FindJSRuntimes("")
	out := make([]string, 0, len(rts))
	for _, rt := range rts {
		out = append(out, rt.YtdlpArg())
	}
	return out
}

func (w *Worker) ytdlpSubprocessEnv() []string {
	dir := w.dataDir()
	if strings.TrimSpace(dir) == "" {
		return nil
	}
	return prependBinDirEnv(os.Environ(), filepath.Join(dir, "bin"))
}

func prependBinDirEnv(baseEnv []string, binDir string) []string {
	binDir = strings.TrimSpace(binDir)
	if binDir == "" {
		return nil
	}
	sep := string(os.PathListSeparator)
	out := make([]string, 0, len(baseEnv)+1)
	updated := false
	for _, entry := range baseEnv {
		eq := strings.IndexByte(entry, '=')
		if eq > 0 && strings.EqualFold(entry[:eq], "PATH") {
			key := entry[:eq]
			val := entry[eq+1:]
			if !updated {
				if val == "" {
					out = append(out, key+"="+binDir)
				} else if strings.HasPrefix(val, binDir+sep) || val == binDir {
					out = append(out, entry)
				} else {
					out = append(out, key+"="+binDir+sep+val)
				}
				updated = true
			}
			continue
		}
		out = append(out, entry)
	}
	if !updated {
		out = append(out, "PATH="+binDir)
	}
	return out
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

func (w *Worker) hasManagedDeno() bool {
	return slices.ContainsFunc(w.findJSRuntimes(), func(rt tools.JSRuntime) bool {
		return rt.Name == "deno" && rt.Managed
	})
}

func isYtdlpUnknownOptionError(err error) bool {
	if err == nil {
		return false
	}
	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "no such option") || strings.Contains(lower, "unrecognized arguments")
}

func isYouTubeJSRuntimeOrChallengeError(err error) bool {
	if err == nil {
		return false
	}
	if isYouTubeFormatOrChallengeError(err) {
		return true
	}
	lower := strings.ToLower(err.Error())
	for _, needle := range []string{
		"unsupported version",
		"javascript runtime",
		"js runtime",
		"--js-runtimes",
		"--remote-components",
		"ejs:",
	} {
		if strings.Contains(lower, needle) {
			return true
		}
	}
	return false
}

func isYouTubeFormatOrChallengeError(err error) bool {
	if err == nil {
		return false
	}
	lower := strings.ToLower(err.Error())
	for _, needle := range []string{
		"requested format is not available",
		"--list-formats",
		"no video formats found",
		"only images are available for download",
		"signature extraction failed",
		"signature solving failed",
		"n challenge solving failed",
		"challenge solving failed",
		"challenge solver",
		"no supported javascript runtime",
		"failed to extract any player response",
		"unable to extract",
		"sabr",
	} {
		if strings.Contains(lower, needle) {
			return true
		}
	}
	return false
}

func sanitizeXdlError(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, errMediaToolsSetupFailed) {
		return "Couldn’t finish setting up media saving right now. Check your internet connection and try again."
	}
	if errors.Is(err, errYtdlpRequired) {
		return "Media saving isn’t ready for this link yet. Try again in a moment."
	}
	raw := strings.TrimSpace(err.Error())
	lower := strings.ToLower(raw)

	switch {
	case strings.Contains(lower, "requested format is not available"),
		strings.Contains(lower, "--list-formats"),
		strings.Contains(lower, "no video formats found"),
		strings.Contains(lower, "only images are available for download"):
		return "Couldn’t save a playable version of this video right now. Try again in a moment."
	case strings.Contains(lower, "no supported javascript runtime"),
		strings.Contains(lower, "javascript runtime"),
		strings.Contains(lower, "js runtime"),
		strings.Contains(lower, "unsupported version"),
		strings.Contains(lower, "no such option"),
		strings.Contains(lower, "unrecognized arguments"),
		strings.Contains(lower, "--js-runtimes"),
		strings.Contains(lower, "--remote-components"),
		strings.Contains(lower, "ejs:"),
		strings.Contains(lower, "n challenge solving failed"),
		strings.Contains(lower, "challenge solving failed"),
		strings.Contains(lower, "challenge solver"),
		strings.Contains(lower, "signature extraction failed"),
		strings.Contains(lower, "signature solving failed"):
		return "Couldn’t prepare playback for this video right now. Try again in a moment."
	case strings.Contains(lower, "sign in to confirm you're not a bot"),
		strings.Contains(lower, "sign in to confirm you’re not a bot"):
		return "YouTube asked for verification for this video. Try again in a moment."
	case strings.Contains(lower, "sign in to confirm your age"),
		strings.Contains(lower, "age-restricted"):
		return "This video is age-restricted and can’t be saved automatically."
	case strings.Contains(lower, "private video"):
		return "This video is private and can’t be saved."
	case strings.Contains(lower, "members-only"),
		strings.Contains(lower, "join this channel"):
		return "This video is members-only and can’t be saved."
	case strings.Contains(lower, "video unavailable"):
		return "Video unavailable on YouTube."
	case strings.Contains(lower, "this live event will begin"),
		strings.Contains(lower, "premieres in"):
		return "This stream hasn’t started yet. Try again once it’s live."
	case strings.Contains(lower, "http error 429"):
		return "This site is temporarily rate-limiting downloads (429). Try again in a moment."
	case strings.Contains(lower, "http error 403"):
		return "Couldn’t download this media right now (403). Try again in a moment."
	case strings.Contains(lower, "unable to download webpage"),
		strings.Contains(lower, "urlopen error"),
		strings.Contains(lower, "no such host"),
		strings.Contains(lower, "nodename nor servname"),
		strings.Contains(lower, "temporary failure in name resolution"):
		return "Couldn’t reach the site to save this media. Check your connection and try again."
	case strings.Contains(lower, "yt-dlp"),
		strings.Contains(lower, "ffmpeg"),
		strings.Contains(lower, "ffprobe"),
		strings.Contains(lower, "deno"):
		return "Couldn’t save this media right now. Try again in a moment."
	}

	if strings.HasPrefix(raw, "[") {
		if idx := strings.Index(raw, ": "); idx > 0 && idx < 64 {
			if closeIdx := strings.Index(raw[:idx], "]"); closeIdx > 1 {
				if cleaned := strings.TrimSpace(raw[idx+2:]); cleaned != "" {
					return cleaned
				}
			}
		}
	}
	return raw
}

func cleanDirEntries(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		_ = os.RemoveAll(filepath.Join(dir, e.Name()))
	}
}

func (w *Worker) shouldAutoUpdateManagedYtdlp(ytdlpPath string, ignoreAge bool) bool {
	w.binMu.RLock()
	tm := w.tools
	canUpdate := w.ensureTools != nil || w.updateYtdlp != nil
	w.binMu.RUnlock()

	if !canUpdate || tm == nil {
		return false
	}
	isManaged := filepath.Clean(ytdlpPath) == filepath.Clean(tm.ManagedPath())
	if !isManaged {
		// On unknown-option errors (pre-2025.11 system yt-dlp), allow installing managed yt-dlp
		// when no explicit custom ytdlp_path override is configured.
		if !ignoreAge || (w.cfg != nil && strings.TrimSpace(w.cfg.Media.YtdlpPath) != "") {
			return false
		}
	}
	if !ignoreAge {
		info, err := os.Stat(ytdlpPath)
		if err != nil || time.Since(info.ModTime()) <= 24*time.Hour {
			return false
		}
	}

	w.updateMu.Lock()
	defer w.updateMu.Unlock()
	if !w.lastAutoUpdate.IsZero() && time.Since(w.lastAutoUpdate) < time.Hour {
		return false
	}
	w.lastAutoUpdate = time.Now()
	return true
}

func (w *Worker) runManagedYtdlpUpdate(ctx context.Context) (tools.ToolStatus, error) {
	w.binMu.RLock()
	custom := w.updateYtdlp
	tm := w.tools
	w.binMu.RUnlock()
	if custom != nil {
		return custom(ctx)
	}
	if tm == nil {
		return tools.ToolStatus{}, errors.New("tools manager unavailable")
	}
	return tm.InstallOrUpdate(ctx)
}

func oversizedOutput(dir string, limit int64) bool {
	if limit <= 0 {
		return false
	}
	files, _ := os.ReadDir(dir)
	for _, entry := range files {
		if entry.IsDir() || strings.HasSuffix(entry.Name(), ".info.json") {
			continue
		}
		if st, err := entry.Info(); err == nil && st.Size() > limit {
			return true
		}
	}
	return false
}

func (w *Worker) runYtdlpCommand(ctx context.Context, ytdlpPath string, args []string, outDir string, maxBytes int64) error {
	if w.execCmd != nil {
		return w.execCmd(ctx, ytdlpPath, args, outDir, maxBytes)
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	cmd := exec.CommandContext(ctx, ytdlpPath, args...)
	cmd.WaitDelay = 2 * time.Second
	if env := w.ytdlpSubprocessEnv(); env != nil {
		cmd.Env = env
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	// HLS fragment downloads can have no declared size and ignore --max-filesize.
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	var runErr error
wait:
	for {
		select {
		case runErr = <-done:
			break wait
		case <-ticker.C:
			if oversizedOutput(outDir, maxBytes) {
				cancel(errDownloadLimit)
				<-done
				return errDownloadLimit
			}
		}
	}
	if runErr != nil {
		msg := extractYtdlpErrorLine(stderr.String())
		if msg != "" {
			return fmt.Errorf("%s", msg)
		}
		return runErr
	}
	combined := strings.ToLower(stdout.String() + "\n" + stderr.String())
	if strings.Contains(combined, "larger than max-filesize") && !hasDownloadedMediaFile(outDir) {
		maxMB := maxBytes / (1024 * 1024)
		if maxMB <= 0 {
			maxMB = 1
		}
		return fmt.Errorf("%w (%d MB)", errDownloadLimit, maxMB)
	}
	if oversizedOutput(outDir, maxBytes) && !hasFittingMediaFile(outDir, maxBytes) {
		return errDownloadLimit
	}
	return nil
}

func isYtdlpSizeLimitError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, errDownloadLimit) {
		return true
	}
	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "larger than max-filesize") || strings.Contains(lower, "exceeds max download size")
}

func (w *Worker) execYtdlpForPlatform(ctx context.Context, ytdlpPath string, link MediaLink, outDir string, maxBytes int64, extra ...string) error {
	run := func(maxRes int) error {
		args := w.buildYtdlpArgsWithMaxRes(link, outDir, maxBytes, maxRes)
		return w.runYtdlpCommand(ctx, ytdlpPath, append(extra, args...), outDir, maxBytes)
	}
	err := run(0)
	if err == nil || ctx.Err() != nil {
		return err
	}

	if isYtdlpUnknownOptionError(err) && w.shouldAutoUpdateManagedYtdlp(ytdlpPath, true) {
		log.Printf("xdl: yt-dlp rejected modern CLI options (%v); updating managed yt-dlp before retrying %s", err, link.CanonicalURL)
		if st, upErr := w.runManagedYtdlpUpdate(ctx); upErr == nil && st.Path != "" {
			ytdlpPath = st.Path
			cleanDirEntries(outDir)
			err = run(0)
			if err == nil || ctx.Err() != nil {
				return err
			}
		} else if upErr != nil {
			log.Printf("xdl: managed yt-dlp auto-update failed: %v", upErr)
			return err
		}
	}

	spec := platformByID[link.Platform]
	if isYtdlpSizeLimitError(err) && !spec.AudioOnly {
		caps := defaultSizeStepDownRes
		if link.Platform == "x" {
			caps = xSizeStepDownRes
		}
		for _, maxRes := range caps {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			cleanDirEntries(outDir)
			err = run(maxRes)
			if err == nil || ctx.Err() != nil || !isYtdlpSizeLimitError(err) {
				return err
			}
		}
		return err
	}

	if link.Platform != "youtube" || !isYouTubeFormatOrChallengeError(err) {
		return err
	}

	log.Printf("xdl: YouTube primary attempt failed (%v); retrying with fallback player clients", err)
	cleanDirEntries(outDir)
	fallbackArgs := w.buildYtdlpYouTubeFallbackArgs(link, outDir, maxBytes)
	err = w.runYtdlpCommand(ctx, ytdlpPath, fallbackArgs, outDir, maxBytes)
	if err == nil || ctx.Err() != nil {
		return err
	}

	if isYouTubeFormatOrChallengeError(err) && w.shouldAutoUpdateManagedYtdlp(ytdlpPath, false) {
		log.Printf("xdl: managed yt-dlp is older than 24h; updating once before retrying %s", link.CanonicalURL)
		if st, upErr := w.runManagedYtdlpUpdate(ctx); upErr == nil && st.Path != "" {
			cleanDirEntries(outDir)
			retryArgs := w.buildYtdlpArgs(link, outDir, maxBytes)
			return w.runYtdlpCommand(ctx, st.Path, retryArgs, outDir, maxBytes)
		} else if upErr != nil {
			log.Printf("xdl: managed yt-dlp auto-update skipped/failed: %v", upErr)
		}
	}
	return err
}

func hasFittingMediaFile(dir string, limit int64) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if e.IsDir() || isIgnoredYtdlpFile(e.Name()) {
			continue
		}
		if info, err := e.Info(); err == nil && info.Size() > 0 && (limit <= 0 || info.Size() <= limit) {
			return true
		}
	}
	return false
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
	URL       string     `json:"url"`
	ID        string     `json:"id"`
	Text      string     `json:"text"`
	RawText   *fxRawText `json:"raw_text"`
	Author    *fxAuthor  `json:"author"`
	Quote     *fxTweet   `json:"quote"`
	Article   *fxArticle `json:"article"`
	Media     *fxMedia   `json:"media"`
	EmbedCard string     `json:"embed_card"`
}

type fxRawText struct {
	Text string `json:"text"`
}

type fxArticle struct {
	Title         string           `json:"title"`
	PreviewText   string           `json:"preview_text"`
	CoverMedia    *fxArticleMedia  `json:"cover_media"`
	MediaEntities []fxArticleMedia `json:"media_entities"`
	Content       *struct {
		Blocks []struct {
			Text string `json:"text"`
		} `json:"blocks"`
	} `json:"content"`
}

type fxVideoVariant struct {
	Bitrate     int    `json:"bitrate"`
	ContentType string `json:"content_type"`
	URL         string `json:"url"`
}

type fxArticleMedia struct {
	Info struct {
		ImageURL string `json:"original_img_url"`
		Width    int    `json:"original_img_width"`
		Height   int    `json:"original_img_height"`
		Video    *struct {
			Variants []fxVideoVariant `json:"variants"`
		} `json:"video_info"`
	} `json:"media_info"`
}

func (m fxArticleMedia) file() fxMediaItem {
	if m.Info.Video == nil {
		return fxMediaItem{Type: "photo", URL: m.Info.ImageURL, Width: m.Info.Width, Height: m.Info.Height, fromArticle: true}
	}
	ranked, hasHLS := rankFxVideoVariants("", m.Info.Video.Variants)
	file := fxMediaItem{
		Type:          "video",
		Variants:      m.Info.Video.Variants,
		candidateURLs: ranked,
		hasHLS:        hasHLS,
		fromArticle:   true,
	}
	if len(ranked) > 0 {
		file.URL = ranked[0]
	}
	return file
}

type fxAuthor struct {
	Name       string `json:"name"`
	ScreenName string `json:"screen_name"`
	AvatarURL  string `json:"avatar_url"`
}

type fxMedia struct {
	All      []fxMediaItem `json:"all"`
	Photos   []fxMediaItem `json:"photos"`
	Videos   []fxMediaItem `json:"videos"`
	External *fxMediaItem  `json:"external"`
}

type fxMediaItem struct {
	Type          string           `json:"type"`
	URL           string           `json:"url"`
	Width         int              `json:"width"`
	Height        int              `json:"height"`
	ThumbnailURL  string           `json:"thumbnail_url"`
	Format        string           `json:"format"`
	Variants      []fxVideoVariant `json:"variants"`
	candidateURLs []string
	hasHLS        bool
	fromQuote     bool
	fromArticle   bool
	sourceURL     string
}

type postHTTPError struct {
	platform string
	status   int
}

func (e *postHTTPError) Error() string {
	return fmt.Sprintf("%s HTTP %d", e.platform, e.status)
}

func (w *Worker) fetchPostJSON(ctx context.Context, endpoint, platform string, dst any) error {
	apiCtx, cancel := context.WithTimeout(ctx, defaultHTTPAPITimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(apiCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "wzyrm/0.1 (+https://github.com/user1303836/wzyrm)")
	req.Header.Set("Accept", "application/json")
	resp, err := w.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return &postHTTPError{platform, resp.StatusCode}
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, dst)
}

func (w *Worker) fetchFxTwitter(ctx context.Context, tw TweetRef) (*fxTweet, error) {
	endpoint := fmt.Sprintf("%s/%s/status/%s", strings.TrimRight(w.fxAPIBase, "/"), url.PathEscape(tw.User), url.PathEscape(tw.TweetID))
	var parsed fxAPIResponse
	if err := w.fetchPostJSON(ctx, endpoint, "fxtwitter", &parsed); err != nil {
		return nil, err
	}
	if parsed.Code != 0 && parsed.Code != http.StatusOK {
		return nil, fmt.Errorf("fxtwitter %d: %s", parsed.Code, parsed.Message)
	}
	t := parsed.Tweet
	if t == nil || (t.ID == "" && fxPrimaryText(t) == "" && t.Media == nil && t.Article == nil && t.Quote == nil) {
		return nil, errors.New("empty fxtwitter tweet payload")
	}
	if t.ID != "" && t.ID != tw.TweetID {
		return nil, errors.New("unexpected fxtwitter tweet ID")
	}
	return t, nil
}

var videoResPathRe = regexp.MustCompile(`(?:^|[/_\-])(\d{2,5})[xX](\d{2,5})(?:$|[/._\-])`)

func normalizeMediaContentType(raw string) string {
	ct := strings.TrimSpace(raw)
	if i := strings.IndexByte(ct, ';'); i >= 0 {
		ct = ct[:i]
	}
	return strings.ToLower(strings.TrimSpace(ct))
}

func isHLSContentType(ct string) bool {
	return ct == "application/x-mpegurl" || ct == "application/vnd.apple.mpegurl" || ct == "application/dash+xml"
}

func isPlaylistURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	ext := strings.ToLower(path.Ext(u.Path))
	return ext == ".m3u8" || ext == ".mpd"
}

func isMP4URL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	if strings.EqualFold(path.Ext(u.Path), ".mp4") {
		return true
	}
	return strings.EqualFold(strings.TrimSpace(u.Query().Get("format")), "mp4")
}

func parseURLVideoDims(rawURL string) (int, int) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return 0, 0
	}
	var bestW, bestH int
	var bestPx int64
	for _, m := range videoResPathRe.FindAllStringSubmatch(u.Path, -1) {
		w, errW := strconv.Atoi(m[1])
		h, errH := strconv.Atoi(m[2])
		if errW != nil || errH != nil || w <= 0 || h <= 0 || w > 16384 || h > 16384 {
			continue
		}
		if px := int64(w) * int64(h); px > bestPx {
			bestW, bestH, bestPx = w, h, px
		}
	}
	return bestW, bestH
}

func parseURLVideoPixels(rawURL string) int64 {
	w, h := parseURLVideoDims(rawURL)
	return int64(w) * int64(h)
}

type rankedVideoCandidate struct {
	url     string
	bitrate int
	pixels  int64
	order   int
}

func rankFxVideoVariants(fallbackURL string, variants []fxVideoVariant) ([]string, bool) {
	byURL := make(map[string]rankedVideoCandidate, len(variants)+1)
	hasHLS := false
	order := 0

	upsert := func(rawURL string, bitrate int) {
		rawURL = strings.TrimSpace(rawURL)
		if rawURL == "" {
			return
		}
		if bitrate < 0 {
			bitrate = 0
		}
		px := parseURLVideoPixels(rawURL)
		if cur, ok := byURL[rawURL]; ok {
			if bitrate > cur.bitrate {
				cur.bitrate = bitrate
			}
			if px > cur.pixels {
				cur.pixels = px
			}
			byURL[rawURL] = cur
			return
		}
		byURL[rawURL] = rankedVideoCandidate{
			url:     rawURL,
			bitrate: bitrate,
			pixels:  px,
			order:   order,
		}
		order++
	}

	for _, v := range variants {
		rawURL := strings.TrimSpace(v.URL)
		ct := normalizeMediaContentType(v.ContentType)
		if isHLSContentType(ct) || isPlaylistURL(rawURL) {
			hasHLS = true
			continue
		}
		if rawURL == "" {
			continue
		}
		if ct == "video/mp4" || (ct == "" && isMP4URL(rawURL)) {
			upsert(rawURL, v.Bitrate)
		}
	}

	if fb := strings.TrimSpace(fallbackURL); fb != "" {
		if isPlaylistURL(fb) {
			hasHLS = true
		} else if isMP4URL(fb) {
			upsert(fb, 0)
		}
	}

	if len(byURL) == 0 {
		return nil, hasHLS
	}

	list := make([]rankedVideoCandidate, 0, len(byURL))
	for _, c := range byURL {
		list = append(list, c)
	}
	slices.SortStableFunc(list, func(a, b rankedVideoCandidate) int {
		if a.bitrate != b.bitrate {
			if a.bitrate > b.bitrate {
				return -1
			}
			return 1
		}
		if a.pixels != b.pixels {
			if a.pixels > b.pixels {
				return -1
			}
			return 1
		}
		if a.order < b.order {
			return -1
		}
		if a.order > b.order {
			return 1
		}
		return 0
	})

	urls := make([]string, len(list))
	for i, c := range list {
		urls[i] = c.url
	}
	return urls, hasHLS
}

func fxTweetCanonicalURL(t *fxTweet) string {
	if t == nil {
		return ""
	}
	if ref, ok := ParseTweetURL(t.URL); ok {
		return ref.CanonicalURL
	}
	id := strings.TrimSpace(t.ID)
	if !tweetIDRegex.MatchString(id) {
		return ""
	}
	user := "i"
	if t.Author != nil {
		if handle := strings.TrimPrefix(strings.TrimSpace(t.Author.ScreenName), "@"); handle != "" {
			user = handle
		}
	}
	return fmt.Sprintf("https://x.com/%s/status/%s", user, id)
}

func (m fxMediaItem) isVideo() bool {
	return !strings.EqualFold(m.Type, "photo") && !strings.EqualFold(m.Type, "image")
}

func (m fxMediaItem) downloadCandidates() []string {
	if len(m.candidateURLs) > 0 {
		return m.candidateURLs
	}
	if u := strings.TrimSpace(m.URL); u != "" {
		return []string{u}
	}
	return nil
}

func (m fxMediaItem) requiresYtdlp() bool {
	if !m.isVideo() {
		return false
	}
	if len(m.candidateURLs) > 0 {
		return false
	}
	if m.URL == "" {
		return true
	}
	// Playlists are inputs to the extractor, never playable attachments.
	return isPlaylistURL(m.URL) || strings.EqualFold(m.Format, "m3u8")
}

func collectFxMedia(t *fxTweet) []fxMediaItem {
	idxByURL := make(map[string]int)
	addEmpty := make(map[string]bool)
	var out []fxMediaItem

	registerURLs := func(idx int, urls ...string) {
		for _, u := range urls {
			if u = strings.TrimSpace(u); u != "" {
				idxByURL[u] = idx
			}
		}
	}
	registerVariants := func(idx int, variants []fxVideoVariant) {
		for _, v := range variants {
			if u := strings.TrimSpace(v.URL); u != "" {
				idxByURL[u] = idx
			}
		}
	}

	add := func(m fxMediaItem, defaultType string, fromQuote, fromArticle bool, sourceURL string) {
		origURL := strings.TrimSpace(m.URL)
		m.URL = origURL
		if m.Type == "" {
			m.Type = defaultType
		}
		m.fromQuote = fromQuote
		m.fromArticle = fromArticle
		m.sourceURL = sourceURL

		if m.isVideo() {
			ranked, hasHLS := rankFxVideoVariants(origURL, m.Variants)
			m.hasHLS = m.hasHLS || hasHLS
			if len(ranked) > 0 {
				m.URL = ranked[0]
				m.candidateURLs = ranked
			}
		}

		existingIdx := -1
		if origURL != "" {
			if idx, ok := idxByURL[origURL]; ok {
				existingIdx = idx
			}
		}
		if existingIdx < 0 && m.URL != "" {
			if idx, ok := idxByURL[m.URL]; ok {
				existingIdx = idx
			}
		}
		if existingIdx < 0 {
			for _, u := range m.candidateURLs {
				if idx, ok := idxByURL[u]; ok {
					existingIdx = idx
					break
				}
			}
		}
		if existingIdx < 0 {
			for _, v := range m.Variants {
				if u := strings.TrimSpace(v.URL); u != "" {
					if idx, ok := idxByURL[u]; ok {
						existingIdx = idx
						break
					}
				}
			}
		}

		if existingIdx >= 0 {
			if out[existingIdx].isVideo() && m.isVideo() && (len(m.Variants) > 0 || len(m.candidateURLs) > 0 || m.hasHLS) {
				mergedVariants := make([]fxVideoVariant, 0, len(out[existingIdx].Variants)+len(m.Variants))
				mergedVariants = append(mergedVariants, out[existingIdx].Variants...)
				mergedVariants = append(mergedVariants, m.Variants...)
				extra := make([]fxVideoVariant, len(mergedVariants), len(mergedVariants)+len(out[existingIdx].candidateURLs)+len(m.candidateURLs))
				copy(extra, mergedVariants)
				for _, u := range out[existingIdx].candidateURLs {
					extra = append(extra, fxVideoVariant{ContentType: "video/mp4", URL: u})
				}
				for _, u := range m.candidateURLs {
					extra = append(extra, fxVideoVariant{ContentType: "video/mp4", URL: u})
				}
				fallback := out[existingIdx].URL
				if fallback == "" {
					fallback = m.URL
				}
				ranked, hasHLS := rankFxVideoVariants(fallback, extra)
				out[existingIdx].Variants = mergedVariants
				out[existingIdx].hasHLS = out[existingIdx].hasHLS || m.hasHLS || hasHLS
				if len(ranked) > 0 {
					out[existingIdx].URL = ranked[0]
					out[existingIdx].candidateURLs = ranked
				}
				if out[existingIdx].sourceURL == "" {
					out[existingIdx].sourceURL = sourceURL
				}
				if out[existingIdx].Width == 0 && m.Width > 0 {
					out[existingIdx].Width = m.Width
				}
				if out[existingIdx].Height == 0 && m.Height > 0 {
					out[existingIdx].Height = m.Height
				}
				if out[existingIdx].Type == "" && m.Type != "" {
					out[existingIdx].Type = m.Type
				}
				registerURLs(existingIdx, origURL, m.URL)
				registerURLs(existingIdx, out[existingIdx].candidateURLs...)
				registerVariants(existingIdx, out[existingIdx].Variants)
			}
			return
		}

		if m.URL == "" {
			emptyKey := fmt.Sprintf("%v|%v|%s", fromQuote, fromArticle, sourceURL)
			if addEmpty[emptyKey] {
				return
			}
			addEmpty[emptyKey] = true
		}

		idx := len(out)
		out = append(out, m)
		registerURLs(idx, origURL, m.URL)
		registerURLs(idx, m.candidateURLs...)
		registerVariants(idx, m.Variants)
	}

	var player, playerFromQuote bool
	var playerSourceURL string
	isQuote := false
	for ; t != nil; t, isQuote = t.Quote, true {
		srcURL := fxTweetCanonicalURL(t)
		if t.EmbedCard == "player" && !player {
			player = true
			playerFromQuote = isQuote
			playerSourceURL = srcURL
		}
		if media := t.Media; media != nil {
			for _, m := range media.All {
				add(m, "", isQuote, false, srcURL)
			}
			for _, m := range media.Photos {
				add(m, "photo", isQuote, false, srcURL)
			}
			for _, m := range media.Videos {
				add(m, "video", isQuote, false, srcURL)
			}
			if media.External != nil {
				add(fxMediaItem{Type: "video"}, "", isQuote, false, srcURL)
			}
		}
		if a := t.Article; a != nil {
			if cover := a.CoverMedia; cover != nil && (cover.Info.ImageURL != "" || cover.Info.Video != nil) {
				add(cover.file(), "", isQuote, true, srcURL)
			}
			for _, m := range a.MediaEntities {
				add(m.file(), "", isQuote, true, srcURL)
			}
		}
	}
	if player && !slices.ContainsFunc(out, fxMediaItem.isVideo) {
		add(fxMediaItem{Type: "video"}, "", playerFromQuote, false, playerSourceURL)
	}
	return out
}

func isLinkPreview(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	if _, supported := ParseMediaURL(raw); supported {
		return false
	}
	kind, _ := storage.ClassifyAttachment(u.Path, "")
	ext := strings.ToLower(path.Ext(u.Path))
	return (kind == "file" || kind == "document") && ext != ".m3u8" && ext != ".mpd"
}

type bskyEmbed struct {
	Type   string `json:"$type"`
	Images []struct {
		Fullsize    string `json:"fullsize"`
		AspectRatio struct {
			Width  int `json:"width"`
			Height int `json:"height"`
		} `json:"aspectRatio"`
	} `json:"images"`
	Playlist string `json:"playlist"`
	External *struct {
		URI string `json:"uri"`
	} `json:"external"`
	Media  *bskyEmbed  `json:"media"`
	Record *bskyEmbed  `json:"record"`
	Embeds []bskyEmbed `json:"embeds"`
}

func (e *bskyEmbed) files() []fxMediaItem {
	if e == nil {
		return nil
	}
	var out []fxMediaItem
	for _, img := range e.Images {
		out = append(out, fxMediaItem{Type: "photo", URL: img.Fullsize, Width: img.AspectRatio.Width, Height: img.AspectRatio.Height})
	}
	if e.Playlist != "" || strings.HasPrefix(e.Type, "app.bsky.embed.video") || (e.External != nil && !isLinkPreview(e.External.URI)) {
		out = append(out, fxMediaItem{Type: "video"})
	}
	out = append(out, e.Media.files()...)
	out = append(out, e.Record.files()...)
	for _, embed := range e.Embeds {
		out = append(out, embed.files()...)
	}
	return out
}

func (w *Worker) fetchBlueskyMedia(ctx context.Context, link MediaLink) ([]fxMediaItem, error) {
	atURI := fmt.Sprintf("at://%s/app.bsky.feed.post/%s", link.User, link.ItemID)
	endpoint := fmt.Sprintf("%s/xrpc/app.bsky.feed.getPostThread?uri=%s&depth=0",
		strings.TrimRight(w.bskyAPIBase, "/"), url.QueryEscape(atURI))
	var parsed struct {
		Thread struct {
			Post *struct {
				URI    string `json:"uri"`
				Record struct {
					Text  string    `json:"text"`
					Embed *struct{} `json:"embed"`
				} `json:"record"`
				Embed *bskyEmbed `json:"embed"`
			} `json:"post"`
		} `json:"thread"`
	}
	if err := w.fetchPostJSON(ctx, endpoint, "Bluesky", &parsed); err != nil {
		return nil, err
	}
	post := parsed.Thread.Post
	if post == nil || (post.URI == "" && post.Record.Text == "" && post.Embed == nil) {
		return nil, errors.New("empty Bluesky post")
	}
	if post.Embed == nil && post.Record.Embed != nil {
		return nil, errors.New("missing Bluesky embed")
	}
	return post.Embed.files(), nil
}

func (w *Worker) fetchRedditMedia(ctx context.Context, link MediaLink) ([]fxMediaItem, error) {
	if u, err := url.Parse(link.CanonicalURL); err == nil && strings.EqualFold(u.Hostname(), "v.redd.it") {
		return []fxMediaItem{{Type: "video"}}, nil
	}

	var listings []struct {
		Data struct {
			Children []struct {
				Data struct {
					URL         string                     `json:"url"`
					PostHint    string                     `json:"post_hint"`
					IsSelf      bool                       `json:"is_self"`
					IsVideo     bool                       `json:"is_video"`
					Media       map[string]json.RawMessage `json:"media"`
					SecureMedia map[string]json.RawMessage `json:"secure_media"`
					IsGallery   bool                       `json:"is_gallery"`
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
	endpoint := strings.TrimRight(link.CanonicalURL, "/") + ".json?raw_json=1&limit=1"
	if err := w.fetchPostJSON(ctx, endpoint, "Reddit", &listings); err != nil {
		return nil, err
	}
	if len(listings) == 0 || len(listings[0].Data.Children) == 0 {
		return nil, errors.New("empty Reddit listing")
	}
	post := listings[0].Data.Children[0].Data
	var out []fxMediaItem
	if post.IsGallery && post.GalleryData != nil {
		for _, gi := range post.GalleryData.Items {
			m := post.MediaMetadata[gi.MediaID].S
			out = append(out, fxMediaItem{Type: "photo", URL: m.U, Width: m.X, Height: m.Y})
		}
		if len(out) > 0 {
			return out, nil
		}
	}
	if post.PostHint == "image" || strings.Contains(strings.ToLower(post.URL), "i.redd.it/") {
		return []fxMediaItem{{Type: "photo", URL: post.URL}}, nil
	}
	if post.IsVideo || post.IsGallery || len(post.Media) > 0 || len(post.SecureMedia) > 0 || strings.Contains(post.PostHint, "video") {
		return []fxMediaItem{{Type: "video"}}, nil
	}
	if post.IsSelf || post.PostHint == "self" || (post.PostHint == "link" && isLinkPreview(post.URL)) {
		for _, id := range slices.Sorted(maps.Keys(post.MediaMetadata)) {
			m := post.MediaMetadata[id].S
			if m.U == "" {
				out = append(out, fxMediaItem{Type: "video"})
			} else {
				out = append(out, fxMediaItem{Type: "photo", URL: m.U, Width: m.X, Height: m.Y})
			}
		}
		return out, nil
	}
	if post.URL == "" {
		return nil, errors.New("empty Reddit post")
	}
	return []fxMediaItem{{Type: "video"}}, nil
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
	candidates := m.downloadCandidates()
	if len(candidates) == 0 {
		return errors.New("empty media URL")
	}
	var lastErr error
	for _, rawURL := range candidates {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		err := w.downloadAndAttachMediaURL(ctx, item, prefix, user, refID, idx, m, rawURL, existingHashes, maxBytes)
		if err == nil {
			return nil
		}
		lastErr = err
		if !errors.Is(err, errDownloadLimit) {
			return err
		}
	}
	return lastErr
}

func (w *Worker) downloadAndAttachMediaURL(
	ctx context.Context,
	item *model.Item,
	prefix, user, refID string,
	idx int,
	m fxMediaItem,
	rawURL string,
	existingHashes map[string]bool,
	maxBytes int64,
) error {
	timeout := defaultMediaDLTimeout
	if m.isVideo() {
		timeout = defaultVideoDLTimeout
	}
	dlCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(dlCtx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; wzyrm/0.1)")

	client := *w.client
	if m.isVideo() && client.Timeout > 0 && client.Timeout < timeout {
		client.Timeout = timeout
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	ct := resp.Header.Get("Content-Type")
	ext := inferMediaExt(rawURL, m.Type, ct)
	safeUser := sanitizeUserToken(user)
	filename := fmt.Sprintf("%s_%s_%s_%d%s", prefix, safeUser, sanitizeUserToken(refID), idx, ext)
	kind, normMime := storage.ClassifyAttachment(filename, ct)

	var widthPtr, heightPtr *int
	if rawURL == m.URL {
		if m.Width > 0 {
			wv := m.Width
			widthPtr = &wv
		}
		if m.Height > 0 {
			hv := m.Height
			heightPtr = &hv
		}
	}
	if (widthPtr == nil || heightPtr == nil) && m.isVideo() {
		if dw, dh := parseURLVideoDims(rawURL); dw > 0 && dh > 0 {
			widthPtr = &dw
			heightPtr = &dh
		}
	}

	_, err = w.attachMediaResponse(ctx, item, resp, db.CreateAttachmentInput{
		Kind: kind, Filename: filename, MimeType: normMime, Width: widthPtr, Height: heightPtr,
	}, existingHashes, maxBytes)
	return err
}

var errDownloadLimit = errors.New("download exceeded max size")

func (w *Worker) attachMediaResponse(ctx context.Context, item *model.Item, resp *http.Response, input db.CreateAttachmentInput, existingHashes map[string]bool, maxBytes int64) (*model.Attachment, error) {
	if resp.ContentLength > maxBytes {
		return nil, fmt.Errorf("%w (%d > %d)", errDownloadLimit, resp.ContentLength, maxBytes)
	}

	tmpFile, err := os.CreateTemp(w.store.TempDir, "xdl-media-*")
	if err != nil {
		return nil, err
	}
	tmpPath := tmpFile.Name()
	defer os.Remove(tmpPath)

	limited := io.LimitReader(resp.Body, maxBytes+1)
	written, copyErr := io.Copy(tmpFile, limited)
	closeErr := tmpFile.Close()
	if copyErr != nil {
		return nil, copyErr
	}
	if closeErr != nil {
		return nil, closeErr
	}
	if written <= 0 {
		return nil, errors.New("empty response body")
	}
	if resp.ContentLength > 0 && written < resp.ContentLength {
		return nil, io.ErrUnexpectedEOF
	}
	if written > maxBytes {
		return nil, fmt.Errorf("%w (%d bytes)", errDownloadLimit, maxBytes)
	}

	if input.MimeType == "image/svg+xml" {
		if err := validateSVG(tmpPath); err != nil {
			return nil, err
		}
	}

	return w.attachMediaFile(ctx, item, tmpPath, input, existingHashes)
}

func (w *Worker) attachMediaFile(ctx context.Context, item *model.Item, tmpPath string, input db.CreateAttachmentInput, existingHashes map[string]bool) (*model.Attachment, error) {
	defer w.store.BeginIngest()()
	hash, size, mode, err := w.store.Store.PutFromFile(ctx, tmpPath, false)
	if err != nil {
		return nil, err
	}
	if existingHashes[hash] {
		for i := range item.Attachments {
			if item.Attachments[i].BlobHash == hash {
				return &item.Attachments[i], nil
			}
		}
		return nil, nil
	}

	input.StorageMode = mode
	input.StorageBackend = w.store.Store.BackendName()
	input.BlobHash = hash
	input.SizeBytes = size
	att, ev, err := w.db.AddAttachmentToItem(ctx, item.ID, input, "system:xdl")
	if err != nil {
		return nil, err
	}

	existingHashes[hash] = true
	item.Attachments = append(item.Attachments, *att)
	w.ensureAttachmentView(ctx, ev.ChannelID, att)
	if w.media != nil {
		w.media.Enqueue(att.ID)
	}
	if w.bus != nil {
		w.bus.Publish(ev)
	}
	return att, nil
}

// Caller must hold w.store.BeginIngest() (re-locking RLock here would deadlock with BeginRemoval).
func (w *Worker) ensureAttachmentView(ctx context.Context, channelID string, att *model.Attachment) {
	if _, slug, err := w.db.ResolveChannel(ctx, channelID); err == nil {
		w.store.EnsureViewSymlink(slug, att.StorageMode, att.BlobHash, att.LinkedPath, att.Filename, att.CreatedAt)
	}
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
			return nil, errBlockedURL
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
	// A NAT64 translator can otherwise turn a public-looking IPv6 URL
	// into a request to the local network or a cloud metadata service.
	if len(ip) == net.IPv6len && bytes.Equal(ip[:12], []byte{0, 0x64, 0xff, 0x9b, 0, 0, 0, 0, 0, 0, 0, 0}) {
		return isBlockedIP(ip[12:])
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
