package xdl

import (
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
	"time"

	"github.com/user1303836/wzyrm/internal/config"
	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/events"
	"github.com/user1303836/wzyrm/internal/media"
	"github.com/user1303836/wzyrm/internal/model"
	"github.com/user1303836/wzyrm/internal/storage"
)

const (
	PrefKeyAutoDownloadXMedia = "auto_download_x_media"

	defaultFxAPIBase        = "https://api.fxtwitter.com"
	defaultMaxDownloadBytes = 256 * 1024 * 1024 // 256 MB per attachment
	defaultYtdlpTimeout     = 90 * time.Second
	defaultHTTPAPITimeout   = 10 * time.Second
	defaultMediaDLTimeout   = 45 * time.Second
)

// TweetRef represents a parsed X/Twitter status URL found in an item body.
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

// ExtractTweetURLs finds unique X/Twitter status links in body text (deduplicated by tweet ID).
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

// ParseTweetURL parses a single URL if it points to an X/Twitter status.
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

// EffectiveAutoDownload resolves whether X/Twitter auto-media download is enabled by
// checking user_prefs["auto_download_x_media"] first, then falling back to cfgDefault.
func EffectiveAutoDownload(ctx context.Context, database *db.DB, cfgDefault bool) bool {
	if database == nil {
		return cfgDefault
	}
	prefs, err := database.GetUserPrefs(ctx)
	if err != nil {
		return cfgDefault
	}
	if raw, ok := prefs[PrefKeyAutoDownloadXMedia]; ok {
		if b, isBool := raw.(bool); isBool {
			return b
		}
	}
	return cfgDefault
}

// YtdlpRunner runs yt-dlp into outDir for tweetURL. Injectable for offline unit tests.
type YtdlpRunner func(ctx context.Context, ytdlpPath, tweetURL, outDir string) error

// Worker asynchronously downloads video, GIF, and photo media from X/Twitter links
// and attaches them natively to the originating wzyrm item.
type Worker struct {
	cfg              *config.Config
	db               *db.DB
	store            *storage.Manager
	bus              *events.Bus
	media            *media.Processor
	ytdlpPath        string
	client           *http.Client
	fxAPIBase        string
	maxDownloadBytes int64
	ytdlpTimeout     time.Duration
	runYtdlp         YtdlpRunner
	queue            chan string
}

func NewWorker(cfg *config.Config, database *db.DB, store *storage.Manager, bus *events.Bus, mediaProc *media.Processor) *Worker {
	ytdlp := media.FindBinary(cfg.Media.YtdlpPath, "yt-dlp")

	transport := &http.Transport{
		DialContext:     safeDialContext,
		MaxIdleConns:    16,
		IdleConnTimeout: 30 * time.Second,
	}
	w := &Worker{
		cfg:              cfg,
		db:               database,
		store:            store,
		bus:              bus,
		media:            mediaProc,
		ytdlpPath:        ytdlp,
		fxAPIBase:        defaultFxAPIBase,
		maxDownloadBytes: defaultMaxDownloadBytes,
		ytdlpTimeout:     defaultYtdlpTimeout,
		queue:            make(chan string, 128),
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
	w.runYtdlp = w.execYtdlp
	return w
}

func (w *Worker) HasYtdlp() bool {
	return w != nil && w.ytdlpPath != ""
}

func (w *Worker) IsEnabled(ctx context.Context) bool {
	if w == nil || w.cfg == nil {
		return false
	}
	return EffectiveAutoDownload(ctx, w.db, w.cfg.Media.AutoDownloadXMedia)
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

// ProcessItem downloads any X/Twitter media referenced in the item's body and attaches
// them directly to the item. Safe to invoke synchronously in tests.
func (w *Worker) ProcessItem(ctx context.Context, itemID string) {
	if w == nil || !w.IsEnabled(ctx) {
		return
	}

	item, err := w.db.GetItem(ctx, itemID)
	if err != nil {
		return
	}

	tweets := ExtractTweetURLs(item.Body)
	if len(tweets) == 0 {
		return
	}

	existingHashes := make(map[string]bool, len(item.Attachments))
	for _, att := range item.Attachments {
		if att.BlobHash != "" {
			existingHashes[att.BlobHash] = true
		}
	}

	for _, tw := range tweets {
		if ctx.Err() != nil {
			return
		}
		w.processTweet(ctx, item, tw, existingHashes)
	}
}

func (w *Worker) processTweet(ctx context.Context, item *model.Item, tw TweetRef, existingHashes map[string]bool) {
	ytdlpAttached := 0

	// 1. Try yt-dlp first when installed (best for X videos / GIFs / multi-video posts).
	if w.ytdlpPath != "" && w.runYtdlp != nil {
		ytdlpAttached = w.downloadWithYtdlp(ctx, item, tw, existingHashes)
	}

	// 2. Query fxtwitter API for photo-only tweets, mixed photo+video tweets, yt-dlp-absent video fallback,
	//    and clean link_embed author/text enrichment.
	fxTweet, err := w.fetchFxTwitter(ctx, tw)
	if err != nil || fxTweet == nil {
		return
	}

	w.enrichLinkEmbed(ctx, item, tw, fxTweet)

	mediaItems := collectFxMedia(fxTweet, ytdlpAttached > 0)
	if len(mediaItems) == 0 {
		return
	}

	screenName := tw.User
	if fxTweet.Author != nil && strings.TrimSpace(fxTweet.Author.ScreenName) != "" {
		screenName = strings.TrimSpace(fxTweet.Author.ScreenName)
	}

	for idx, m := range mediaItems {
		if ctx.Err() != nil {
			return
		}
		if err := w.downloadAndAttachMedia(ctx, item, screenName, tw.TweetID, idx+1, m, existingHashes); err != nil {
			log.Printf("xdl: media download %s (%s): %v", tw.TweetID, m.URL, err)
		}
	}
}

func (w *Worker) downloadWithYtdlp(ctx context.Context, item *model.Item, tw TweetRef, existingHashes map[string]bool) int {
	tmpDir, err := os.MkdirTemp(w.store.TempDir, "xdl-*")
	if err != nil {
		return 0
	}
	defer os.RemoveAll(tmpDir)

	ytCtx, cancel := context.WithTimeout(ctx, w.ytdlpTimeout)
	defer cancel()

	if err := w.runYtdlp(ytCtx, w.ytdlpPath, tw.CanonicalURL, tmpDir); err != nil {
		// Photo-only tweets routinely return a "No video could be found" error; fxtwitter handles them next.
		return 0
	}

	entries, err := os.ReadDir(tmpDir)
	if err != nil {
		return 0
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		names = append(names, e.Name())
	}
	sort.Strings(names)

	attached := 0
	for _, name := range names {
		if isIgnoredYtdlpFile(name) {
			continue
		}
		fp := filepath.Join(tmpDir, name)
		st, err := os.Stat(fp)
		if err != nil || st.Size() <= 0 || st.Size() > w.maxDownloadBytes {
			continue
		}

		hash, size, mode, err := w.store.Store.PutFromFile(ctx, fp, false)
		if err != nil {
			log.Printf("xdl: store yt-dlp output %s: %v", name, err)
			continue
		}
		if existingHashes[hash] {
			continue
		}

		filename := sanitizeFilename(name, fmt.Sprintf("x_%s_%s_%d%s", tw.User, tw.TweetID, attached+1, filepath.Ext(name)))
		kind, normMime := storage.ClassifyAttachment(filename, "")
		att, ev, err := w.db.AddAttachmentToItem(ctx, item.ID, db.CreateAttachmentInput{
			Kind:           kind,
			StorageMode:    mode,
			StorageBackend: w.store.Store.BackendName(),
			BlobHash:       hash,
			Filename:       filename,
			MimeType:       normMime,
			SizeBytes:      size,
		}, "system:xdl")
		if err != nil {
			log.Printf("xdl: attach yt-dlp file %s: %v", filename, err)
			continue
		}

		existingHashes[hash] = true
		attached++
		w.store.EnsureViewSymlink(item.ChannelSlug, att.StorageMode, att.BlobHash, att.LinkedPath, att.Filename, att.CreatedAt)
		if w.media != nil {
			w.media.Enqueue(att.ID)
		}
		if w.bus != nil {
			w.bus.Publish(ev)
		}
	}
	return attached
}

func (w *Worker) execYtdlp(ctx context.Context, ytdlpPath, tweetURL, outDir string) error {
	formatExpr := "best[ext=mp4]/best"
	if w.media != nil && w.media.HasFFmpeg() {
		formatExpr = "bv*[ext=mp4]+ba[ext=m4a]/b[ext=mp4]/best"
	}
	maxMB := w.maxDownloadBytes / (1024 * 1024)
	if maxMB <= 0 {
		maxMB = 256
	}

	args := []string{
		"--no-playlist",
		"--no-warnings",
		"--no-progress",
		"--no-call-home",
		"--max-filesize", fmt.Sprintf("%dM", maxMB),
		"-f", formatExpr,
		"-o", filepath.Join(outDir, "%(id)s_%(playlist_index|1)s.%(ext)s"),
	}
	if w.media != nil && w.media.HasFFmpeg() {
		args = append(args, "--merge-output-format", "mp4")
	}
	args = append(args, tweetURL)

	cmd := exec.CommandContext(ctx, ytdlpPath, args...)
	return cmd.Run()
}

// --- fxtwitter API fallback & metadata enrichment ---

type fxAPIResponse struct {
	Code    int      `json:"code"`
	Message string   `json:"message"`
	Tweet   *fxTweet `json:"tweet"`
}

type fxTweet struct {
	URL    string    `json:"url"`
	ID     string    `json:"id"`
	Text   string    `json:"text"`
	Author *fxAuthor `json:"author"`
	Media  *fxMedia  `json:"media"`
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
	Type         string `json:"type"` // "photo" | "video" | "gif"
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

func (w *Worker) downloadAndAttachMedia(
	ctx context.Context,
	item *model.Item,
	screenName, tweetID string,
	idx int,
	m fxMediaItem,
	existingHashes map[string]bool,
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
	if resp.ContentLength > w.maxDownloadBytes {
		return fmt.Errorf("remote media exceeds max size (%d > %d)", resp.ContentLength, w.maxDownloadBytes)
	}

	// Stream into a bounded temp file first so we enforce maxDownloadBytes cleanly before storing.
	tmpFile, err := os.CreateTemp(w.store.TempDir, "xdl-media-*")
	if err != nil {
		return err
	}
	tmpPath := tmpFile.Name()
	defer os.Remove(tmpPath)

	limited := io.LimitReader(resp.Body, w.maxDownloadBytes+1)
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
	if written > w.maxDownloadBytes {
		return fmt.Errorf("download exceeded max size (%d bytes)", w.maxDownloadBytes)
	}

	hash, size, mode, err := w.store.Store.PutFromFile(ctx, tmpPath, false)
	if err != nil {
		return err
	}
	if existingHashes[hash] {
		return nil
	}

	ct := resp.Header.Get("Content-Type")
	ext := inferMediaExt(m.URL, m.Type, ct)
	safeUser := sanitizeUserToken(screenName)
	filename := fmt.Sprintf("x_%s_%s_%d%s", safeUser, tweetID, idx, ext)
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

func (w *Worker) enrichLinkEmbed(ctx context.Context, item *model.Item, tw TweetRef, fx *fxTweet) {
	if fx == nil || len(item.Links) == 0 {
		return
	}
	var title string
	if fx.Author != nil {
		name := strings.TrimSpace(fx.Author.Name)
		handle := strings.TrimSpace(fx.Author.ScreenName)
		switch {
		case name != "" && handle != "":
			title = fmt.Sprintf("%s (@%s)", name, handle)
		case handle != "":
			title = "@" + handle
		case name != "":
			title = name
		}
	}
	desc := strings.TrimSpace(fx.Text)
	if len(desc) > 600 {
		desc = desc[:600]
	}
	if title == "" && desc == "" {
		return
	}

	for _, l := range item.Links {
		if l.URL == tw.OriginalURL || strings.Contains(l.URL, "/status/"+tw.TweetID) || strings.Contains(l.URL, "/statuses/"+tw.TweetID) {
			if ev, err := w.db.UpdateLinkEmbed(ctx, l.ID, tw.CanonicalURL, "x.com", title, desc, l.ImageBlobHash, l.FaviconHash, "ready"); err == nil && ev != nil && w.bus != nil {
				w.bus.Publish(ev)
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
		return "tweet"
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

// --- SSRF-safe dialer (mirrors internal/unfurl) ---

var cgnatNet = func() *net.IPNet {
	_, n, _ := net.ParseCIDR("100.64.0.0/10")
	return n
}()

func safeDialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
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
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() {
		return true
	}
	if cgnatNet != nil && cgnatNet.Contains(ip) {
		return true
	}
	return false
}
