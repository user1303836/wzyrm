package xdl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/model"
	"github.com/user1303836/wzyrm/internal/storage"
)

const (
	ArenaBlock   = "block"
	ArenaChannel = "channel"
	arenaBase    = "https://www.are.na"
)

var arenaSlug = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

func parseArenaURL(raw string, u *url.URL) (MediaLink, bool) {
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) < 2 || u.User != nil || strings.Contains(strings.ToLower(u.EscapedPath()), "%2f") {
		return MediaLink{}, false
	}
	user, id := parts[0], parts[1]
	switch strings.ToLower(user) {
	case "block":
		n, err := strconv.ParseUint(id, 10, 63)
		if err != nil || n == 0 {
			return MediaLink{}, false
		}
		id = strconv.FormatUint(n, 10)
		return MediaLink{Platform: "arena", Kind: ArenaBlock, Key: "arena:block:" + id, ItemID: id,
			OriginalURL: raw, CanonicalURL: arenaBase + "/block/" + id}, true
	case "about", "explore", "search", "settings", "pricing", "blog", "developers", "log_in", "sign_up",
		"blocks", "feed", "notifications", "tools", "channels", "users", "groups", "editorial", "oauth",
		"login", "signup", "logout", "help", "privacy", "terms", "api":
		return MediaLink{}, false
	}
	if len(parts) != 2 || !arenaSlug.MatchString(user) || !arenaSlug.MatchString(id) {
		return MediaLink{}, false
	}
	return MediaLink{Platform: "arena", Kind: ArenaChannel, Key: "arena:channel:" + id, User: user, ItemID: id,
		OriginalURL: raw, CanonicalURL: arenaBase + "/" + user + "/" + id}, true
}

type arenaText struct {
	Markdown string
	Plain    string
}

func (t *arenaText) UnmarshalJSON(data []byte) error {
	if len(data) > 0 && data[0] == '"' {
		return json.Unmarshal(data, &t.Plain)
	}
	type richText arenaText
	return json.Unmarshal(data, (*richText)(t))
}

type arenaOwner struct {
	Slug     string
	Username string
	Name     string
}

type arenaFile struct {
	URL         string
	Src         string
	Filename    string
	ContentType string `json:"content_type"`
	Extension   string `json:"file_extension"`
	Size        int64  `json:"file_size"`
	Width       int
	Height      int
	Alt         string `json:"alt_text"`
}

type arenaEntry struct {
	ID          int64
	Type        string
	Title       string
	Slug        string
	Owner       arenaOwner
	Description arenaText
	Content     arenaText
	Source      struct{ URL, Title string }
	Image       arenaFile
	Attachment  arenaFile
	Counts      struct{ Blocks, Channels, Contents int }
}

type arenaPage struct {
	Meta struct {
		NextPage   int  `json:"next_page"`
		TotalPages int  `json:"total_pages"`
		TotalCount int  `json:"total_count"`
		HasMore    bool `json:"has_more_pages"`
	}
	Data []arenaEntry
}

func arenaFirst(values ...string) string {
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			return value
		}
	}
	return ""
}

func (b arenaEntry) embed() model.LinkEmbed {
	blockURL := fmt.Sprintf("%s/block/%d", arenaBase, b.ID)
	if b.Type == "Channel" {
		owner := arenaFirst(b.Owner.Slug, b.Owner.Username)
		if !arenaSlug.MatchString(owner) || !arenaSlug.MatchString(b.Slug) {
			blockURL = fmt.Sprintf("%s/channels/%d", arenaBase, b.ID)
		} else {
			blockURL = arenaBase + "/" + owner + "/" + b.Slug
		}
	}
	link := model.LinkEmbed{URL: blockURL, CanonicalURL: blockURL, Domain: "are.na"}
	if source, ok := arenaHTTPURL(b.Source.URL); ok {
		link.CanonicalURL = source.String()
		link.Domain = strings.TrimPrefix(strings.ToLower(source.Hostname()), "www.")
	}
	desc := arenaFirst(b.Description.Plain, b.Description.Markdown)
	if alt := strings.TrimSpace(b.Image.Alt); alt != "" && alt != desc {
		desc = strings.TrimSpace(desc + "\n" + alt)
	}
	if b.Type == "Text" {
		link.ArticleMarkdown, link.ArticleText = b.Content.Markdown, b.Content.Plain
		if strings.TrimSpace(link.ArticleMarkdown) == "" {
			link.ArticleMarkdown = link.ArticleText
		}
		if strings.TrimSpace(link.ArticleText) == "" {
			link.ArticleText = link.ArticleMarkdown
		}
	}
	link.Title = arenaFirst(b.Title, b.Source.Title, b.Attachment.Filename, b.Image.Filename,
		buildConcisePreview(link.ArticleText, 80), b.Slug, "Are.na "+strings.ToLower(b.Type))
	link.Description = arenaFirst(desc, buildConcisePreview(link.ArticleText, 240))
	return link
}

func arenaHTTPURL(raw string) (*url.URL, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	return u, err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Hostname() != "" && u.User == nil
}

func (b arenaEntry) file() (arenaFile, bool) {
	switch b.Type {
	case "Attachment":
		return b.Attachment, true
	case "Image", "Link", "Embed":
		f := b.Image
		f.URL = f.Src
		return f, b.Type == "Image" || f.URL != ""
	default:
		return arenaFile{}, false
	}
}

func (f arenaFile) filename(b arenaEntry, contentType string) string {
	name := strings.TrimSpace(f.Filename)
	if name != "" {
		name = path.Base(strings.ReplaceAll(name, "\\", "/"))
	}
	if name == "" || name == "." || name == ".." {
		name = strings.TrimSpace(b.Title)
		if strings.Contains(name, "://") {
			name = ""
		}
	}
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || strings.ContainsRune(`/\:*?"<>|`, r) {
			return '_'
		}
		return r
	}, name)
	name = strings.Trim(name, ". ")
	if name == "" {
		name = fmt.Sprintf("arena-%d", b.ID)
	}
	ext := path.Ext(name)
	if ext == "" || (f.Filename == "" && mime.TypeByExtension(ext) == "") {
		switch {
		case f.Extension != "" && len(f.Extension) <= 12 && arenaSlug.MatchString(strings.TrimPrefix(f.Extension, ".")):
			ext = "." + strings.TrimPrefix(f.Extension, ".")
		case b.Type != "Attachment":
			ext = inferMediaExt(f.URL, "photo", contentType)
		default:
			ext = ".bin"
			if u, ok := arenaHTTPURL(f.URL); ok {
				if suffix := path.Ext(u.Path); len(suffix) > 1 && len(suffix) <= 12 && arenaSlug.MatchString(suffix[1:]) {
					ext = suffix
				}
			}
			if ext == ".bin" && contentType != "application/octet-stream" {
				if exts, _ := mime.ExtensionsByType(contentType); len(exts) > 0 {
					ext = exts[0]
				}
			}
		}
		name += ext
	}
	if len(name) > 240 {
		if len(ext) > 16 {
			ext = ""
		}
		name = name[:240-len(ext)]
		for !utf8.ValidString(name) {
			name = name[:len(name)-1]
		}
		name += ext
	}
	return name
}

var errArenaRateLimit = errors.New("Are.na is rate limiting requests. Please retry in a few minutes.")

type arenaRateLimit struct {
	mu       sync.Mutex
	until    time.Time
	requests []time.Time
}

func (r *arenaRateLimit) wait(ctx context.Context, guest bool) error {
	for {
		r.mu.Lock()
		now := time.Now()
		until := r.until
		if guest {
			for len(r.requests) != 0 && !r.requests[0].After(now.Add(-time.Minute)) {
				r.requests = r.requests[1:]
			}
			if len(r.requests) >= 30 {
				if next := r.requests[0].Add(time.Minute); next.After(until) {
					until = next
				}
			} else if !until.After(now) {
				r.requests = append(r.requests, now)
			}
		}
		r.mu.Unlock()
		if !until.After(now) {
			return ctx.Err()
		}
		delay := time.Until(until)
		if delay > 65*time.Second {
			return errArenaRateLimit
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
	}
}

func (r *arenaRateLimit) retryAfter(header http.Header) {
	now := time.Now()
	until := now.Add(2 * time.Second)
	raw := strings.TrimSpace(header.Get("Retry-After"))
	if seconds, err := strconv.ParseUint(raw, 10, 32); err == nil {
		until = now.Add(time.Duration(seconds) * time.Second)
	} else if date, err := http.ParseTime(raw); err == nil {
		until = date
	} else if reset, err := strconv.ParseInt(header.Get("X-RateLimit-Reset"), 10, 64); err == nil {
		until = time.Unix(reset, 0)
	}
	r.mu.Lock()
	if until.After(r.until) {
		r.until = until
	}
	r.mu.Unlock()
}

func (w *Worker) arenaGet(ctx context.Context, raw string, api bool) (*http.Response, error) {
	u, ok := arenaHTTPURL(raw)
	if !ok {
		return nil, errors.New("Are.na did not provide a valid download URL")
	}
	client := *w.client
	limit := &w.arenaCDN
	token := ""
	if api {
		limit = &w.arenaAPI
		token = strings.TrimSpace(w.cfg.Media.ArenaToken)
		client.Timeout = defaultHTTPAPITimeout
		// API credentials must never follow a redirect, even to a sibling CDN.
		client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	}
	for attempt := 0; ; attempt++ {
		if err := limit.wait(ctx, api && token == ""); err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", "wzyrm/0.2 (+https://github.com/user1303836/wzyrm)")
		if api {
			req.Header.Set("Accept", "application/json")
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := client.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, errors.New("Could not reach Are.na. Please try again.")
		}
		if resp.StatusCode == http.StatusOK {
			return resp, nil
		}
		resp.Body.Close()
		switch {
		case api && (resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden):
			resource := "channel"
			if strings.Contains(u.Path, "/blocks/") {
				resource = "block"
			}
			return nil, fmt.Errorf("Private Are.na %s. Add a token with read access to the hub’s media.arena_token setting or WZYRM_ARENA_TOKEN, then retry.", resource)
		case resp.StatusCode == http.StatusTooManyRequests:
			limit.retryAfter(resp.Header)
			if attempt > 0 {
				return nil, errArenaRateLimit
			}
		default:
			return nil, fmt.Errorf("Are.na returned HTTP %d", resp.StatusCode)
		}
	}
}

func (w *Worker) arenaJSON(ctx context.Context, endpoint string, out any) error {
	resp, err := w.arenaGet(ctx, strings.TrimRight(w.arenaAPIBase, "/")+endpoint, true)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(out); err != nil {
		return errors.New("Could not read the Are.na response. Please retry.")
	}
	return nil
}

var errArenaSpace = errors.New("Low storage on the hub. Free up space, then retry the Are.na archive.")

type arenaSpace struct {
	mu       sync.Mutex
	reserved int64
}

func (s *arenaSpace) reserve(free, length, maxBytes int64) (int64, func(), error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	// The temporary download and its managed copy can coexist. Leave room for SQLite.
	limit := min(maxBytes, (free-s.reserved-(16<<20))/2)
	if limit <= 0 || length > limit {
		return 0, nil, errArenaSpace
	}
	if length < 0 {
		length = limit
	}
	s.reserved += 2 * length
	return limit, func() {
		s.mu.Lock()
		s.reserved -= 2 * length
		s.mu.Unlock()
	}, nil
}

func (w *Worker) downloadArena(ctx context.Context, item *model.Item, b arenaEntry, file arenaFile, hashes map[string]bool, maxBytes int64) (*model.Attachment, error) {
	if file.Size > maxBytes {
		return nil, errors.New("Are.na file exceeds the download size limit")
	}
	select {
	case w.arenaDownloads <- struct{}{}:
		defer func() { <-w.arenaDownloads }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	resp, err := w.arenaGet(ctx, file.URL, false)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.ContentLength > maxBytes {
		return nil, errors.New("Are.na file exceeds the download size limit")
	}
	limit := maxBytes
	free, known := storage.DiskFreeBytes(w.store.TempDir)
	if volume := w.store.VolumeStatus(false); volume.FreeBytes > 0 && (!known || volume.FreeBytes < free) {
		free, known = volume.FreeBytes, true
	}
	if known {
		var release func()
		limit, release, err = w.arenaSpace.reserve(free, resp.ContentLength, maxBytes)
		if err != nil {
			return nil, err
		}
		defer release()
	}
	responseType, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	ct, _, _ := mime.ParseMediaType(file.ContentType)
	if ct == "" || ct == "application/octet-stream" {
		ct = responseType
	}
	if b.Type != "Attachment" {
		if responseType == "text/html" || responseType == "application/xhtml+xml" {
			return nil, errors.New("Are.na returned a web page instead of an image")
		}
		if !strings.HasPrefix(ct, "image/") {
			ct = ""
		}
	}
	name := file.filename(b, ct)
	kind, mt := storage.ClassifyAttachment(name, ct)
	input := db.CreateAttachmentInput{Filename: name, Kind: kind, MimeType: mt}
	if file.Width > 0 && file.Height > 0 {
		input.Width, input.Height = &file.Width, &file.Height
	}
	att, err := w.attachMediaResponse(ctx, item, resp, input, hashes, limit)
	if limit < maxBytes && errors.Is(err, errDownloadLimit) {
		return nil, errArenaSpace
	}
	return att, err
}

func (w *Worker) archiveArena(ctx context.Context, item *model.Item, link MediaLink, hashes map[string]bool, maxBytes int64) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	endpoint := "/blocks/" + link.ItemID
	if link.Kind == ArenaChannel {
		endpoint = "/channels/" + url.PathEscape(link.ItemID)
	}
	var entry arenaEntry
	if err := w.arenaJSON(ctx, endpoint, &entry); err != nil {
		return err
	}
	if link.Kind == ArenaChannel {
		if (entry.Type != "" && entry.Type != "Channel") || (entry.ID == 0 && entry.Title == "" && entry.Slug == "") {
			return errors.New("Are.na returned incomplete channel details. Please retry.")
		}
		entry.Type, entry.Slug = "Channel", link.ItemID
	} else if strconv.FormatInt(entry.ID, 10) != link.ItemID || entry.Type == "" {
		return errors.New("Are.na returned an incomplete block")
	}

	embed := entry.embed()
	if link.Kind == ArenaChannel {
		embed.CanonicalURL = link.CanonicalURL
	}
	for _, l := range item.Links {
		if l.URL == link.OriginalURL {
			embed.ID = l.ID
			ev, err := w.db.SetArchivedLink(ctx, embed)
			if err != nil {
				return err
			}
			w.publishLinkEnriched(ctx, ev, item.ID)
			break
		}
	}
	if link.Kind == ArenaChannel {
		return w.archiveArenaChannel(ctx, item, link, entry, maxBytes)
	}
	if file, ok := entry.file(); ok {
		files, _ := item.Metadata["arena_block_files"].(map[string]any)
		if hash, ok := files[link.ItemID].(string); ok && hashes[hash] {
			return nil
		}
		att, err := w.downloadArena(ctx, item, entry, file, hashes, maxBytes)
		if err != nil || att == nil {
			return err
		}
		_, events, err := w.db.UpdateItem(ctx, item.ID, db.UpdateItemInput{
			MetadataPatch: map[string]any{"arena_block_files": map[string]string{link.ItemID: att.BlobHash}},
		}, "system:arena")
		if err == nil && w.bus != nil {
			for _, ev := range events {
				w.bus.Publish(ev)
			}
		}
		return err
	}
	return nil
}
