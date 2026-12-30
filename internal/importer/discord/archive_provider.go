package discord

import (
	"context"
	"fmt"
	"io"
	"mime"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/user1303836/wzyrm/internal/importer"
)

const (
	defaultArchiveCacheMaxEntries = 4
	defaultArchiveCacheTTL        = 5 * time.Minute
)

type ArchiveProvider struct {
	Client              *Client
	MaxZipEntryBytes    int64
	MaxTotalParseBytes  int64
	MaxZipEntries       int
	MaxJSONArchiveBytes int64
	MaxCacheEntries     int
	CacheTTL            time.Duration

	mu    sync.Mutex
	cache map[string]cachedArchive
}

type cachedArchive struct {
	modTime   int64
	size      int64
	expiresAt time.Time
	lastUsed  time.Time
	parsed    *parsedArchive
}

func NewArchiveProvider(client *Client) *ArchiveProvider {
	if client == nil {
		client = NewClient(ClientConfig{})
	}
	return &ArchiveProvider{
		Client:              client,
		MaxZipEntryBytes:    DefaultMaxZipEntryBytes,
		MaxTotalParseBytes:  DefaultMaxTotalArchiveParseBytes,
		MaxZipEntries:       DefaultMaxZipEntries,
		MaxJSONArchiveBytes: DefaultMaxJSONArchiveBytes,
		MaxCacheEntries:     defaultArchiveCacheMaxEntries,
		CacheTTL:            defaultArchiveCacheTTL,
		cache:               make(map[string]cachedArchive),
	}
}

func (p *ArchiveProvider) parseLimits() archiveParseLimits {
	lim := archiveParseLimits{
		MaxZipEntryBytes:   p.MaxZipEntryBytes,
		MaxTotalParseBytes: p.MaxTotalParseBytes,
		MaxZipEntries:      p.MaxZipEntries,
		MaxJSONBytes:       p.MaxJSONArchiveBytes,
		MaxDirFiles:        defaultMaxArchiveDirFiles,
	}
	if lim.MaxZipEntryBytes <= 0 {
		lim.MaxZipEntryBytes = DefaultMaxZipEntryBytes
	}
	if lim.MaxTotalParseBytes <= 0 {
		lim.MaxTotalParseBytes = DefaultMaxTotalArchiveParseBytes
	}
	if lim.MaxZipEntries <= 0 {
		lim.MaxZipEntries = DefaultMaxZipEntries
	}
	if lim.MaxJSONBytes <= 0 {
		lim.MaxJSONBytes = DefaultMaxJSONArchiveBytes
	}
	return lim
}

func (p *ArchiveProvider) ID() string { return "discord" }

func (p *ArchiveProvider) Capabilities() importer.ProviderCapability { return Capabilities() }

func (p *ArchiveProvider) Evict(archivePath string) {
	prefix := archivePath + "|"
	p.mu.Lock()
	for k := range p.cache {
		if strings.HasPrefix(k, prefix) {
			delete(p.cache, k)
		}
	}
	p.mu.Unlock()
}

func (p *ArchiveProvider) EvictArchive(archivePath string) {
	p.Evict(archivePath)
}

func (p *ArchiveProvider) ClearCache() {
	p.mu.Lock()
	clear(p.cache)
	p.mu.Unlock()
}

func (p *ArchiveProvider) load(creds importer.Credentials) (*parsedArchive, error) {
	if strings.TrimSpace(creds.ArchivePath) == "" {
		return nil, fmt.Errorf("archive_path is required")
	}
	info, err := os.Stat(creds.ArchivePath)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() && !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: archive path must be a regular file or directory", importer.ErrUnsafePath)
	}
	now := p.Client.Now()
	limits := p.parseLimits()
	// Never cache directory paths: os.Stat on a directory misses edits to nested files.
	if info.IsDir() {
		return parseArchivePathWithLimits(creds.ArchivePath, creds.MediaDir, limits, now)
	}

	maxEntries := p.MaxCacheEntries
	if maxEntries <= 0 {
		maxEntries = defaultArchiveCacheMaxEntries
	}
	ttl := p.CacheTTL
	if ttl <= 0 {
		ttl = defaultArchiveCacheTTL
	}
	cacheKey := creds.ArchivePath + "|" + creds.MediaDir

	p.mu.Lock()
	for k, ce := range p.cache {
		if !ce.expiresAt.After(now) {
			delete(p.cache, k)
		}
	}
	if ce, ok := p.cache[cacheKey]; ok && ce.modTime == info.ModTime().UnixNano() && ce.size == info.Size() {
		ce.lastUsed = now
		ce.expiresAt = now.Add(ttl)
		p.cache[cacheKey] = ce
		p.mu.Unlock()
		return ce.parsed, nil
	}
	p.mu.Unlock()

	pa, err := parseArchivePathWithLimits(creds.ArchivePath, creds.MediaDir, limits, now)
	if err != nil {
		return nil, err
	}

	p.mu.Lock()
	for len(p.cache) >= maxEntries {
		var oldestKey string
		var oldestTime time.Time
		for k, ce := range p.cache {
			if oldestKey == "" || ce.lastUsed.Before(oldestTime) {
				oldestKey = k
				oldestTime = ce.lastUsed
			}
		}
		if oldestKey == "" {
			break
		}
		delete(p.cache, oldestKey)
	}
	p.cache[cacheKey] = cachedArchive{
		modTime:   info.ModTime().UnixNano(),
		size:      info.Size(),
		expiresAt: now.Add(ttl),
		lastUsed:  now,
		parsed:    pa,
	}
	p.mu.Unlock()
	return pa, nil
}

func (p *ArchiveProvider) Probe(_ context.Context, creds importer.Credentials) (importer.ProbeResult, error) {
	pa, err := p.load(creds)
	if err != nil {
		return importer.ProbeResult{}, err
	}
	return importer.ProbeResult{
		Provider:                  "discord",
		Mode:                      importer.ModeArchiveJSON,
		Format:                    pa.Format,
		Label:                     pa.Label,
		Guilds:                    pa.Guilds,
		Channels:                  pa.Channels,
		DMs:                       pa.DMs,
		Authors:                   pa.Authors,
		MessageCountEstimate:      len(pa.Messages),
		HasLocalMedia:             pa.HasLocalMedia,
		ExpiredAttachmentEstimate: pa.ExpiredAttCount,
		Warnings:                  pa.Warnings,
	}, nil
}

func (p *ArchiveProvider) ListSources(_ context.Context, creds importer.Credentials) (importer.SourceInfo, error) {
	pa, err := p.load(creds)
	if err != nil {
		return importer.SourceInfo{}, err
	}
	guilds := pa.Guilds
	if guilds == nil {
		guilds = []importer.GuildSummary{}
	}
	dms := pa.DMs
	if dms == nil {
		dms = []importer.DMChannelSummary{}
	}
	return importer.SourceInfo{
		Guilds:   guilds,
		DMs:      dms,
		Warnings: pa.Warnings,
	}, nil
}

func (p *ArchiveProvider) ListGuildContainers(_ context.Context, creds importer.Credentials, guildID string, _ bool) (importer.ContainerTree, error) {
	pa, err := p.load(creds)
	if err != nil {
		return importer.ContainerTree{}, err
	}
	cats := pa.Categories[guildID]
	if cats == nil {
		cats = []importer.CategoryInfo{}
	}
	var chans []importer.ChannelInfo
	for _, ch := range pa.Channels {
		if guildID == "" || ch.GuildID == guildID {
			chans = append(chans, ch)
		}
	}
	if chans == nil {
		chans = []importer.ChannelInfo{}
	}
	guildName := ""
	for _, g := range pa.Guilds {
		if g.ID == guildID {
			guildName = g.Name
			break
		}
	}
	return importer.ContainerTree{
		GuildID:    guildID,
		GuildName:  guildName,
		Categories: cats,
		Channels:   chans,
		Authors:    pa.Authors,
		Warnings:   pa.Warnings,
	}, nil
}

func archiveScopeMatches(scope importer.ScopeSpec, msg importer.NormalizedMessage) bool {
	hasChannelFilter := len(scope.ChannelIDs) > 0 || len(scope.ThreadIDs) > 0 || len(scope.DMChannelIDs) > 0
	if hasChannelFilter {
		for _, id := range scope.ChannelIDs {
			if msg.ChannelID == id || (scope.IncludeThreads && msg.ParentChannelID == id) {
				return true
			}
		}
		for _, id := range scope.ThreadIDs {
			if msg.ChannelID == id || msg.ThreadID == id {
				return true
			}
		}
		for _, id := range scope.DMChannelIDs {
			if msg.ChannelID == id {
				return true
			}
		}
		return false
	}
	if scope.GuildID != "" && msg.GuildID != scope.GuildID {
		return false
	}
	return true
}

func (p *ArchiveProvider) FetchPage(_ context.Context, creds importer.Credentials, req importer.PageRequest) (importer.PageResult, error) {
	pa, err := p.load(creds)
	if err != nil {
		return importer.PageResult{}, err
	}
	compiled, err := importer.CompileFilter(req.Filters)
	if err != nil {
		return importer.PageResult{}, err
	}

	offset := 0
	if strings.TrimSpace(req.Cursor) != "" {
		n, err := strconv.Atoi(strings.TrimSpace(req.Cursor))
		if err != nil || n < 0 {
			return importer.PageResult{}, fmt.Errorf("invalid archive cursor %q", req.Cursor)
		}
		offset = n
	}
	limit := req.Limit
	if limit <= 0 {
		limit = defaultPreviewLimit
	}

	matched := make([]importer.NormalizedMessage, 0, min(len(pa.Messages), limit))
	scanned := 0
	for _, m := range pa.Messages {
		if !archiveScopeMatches(req.Scope, m) {
			continue
		}
		scanned++
		if !compiled.Matches(m) {
			continue
		}
		matched = append(matched, m)
	}

	var pageWarnings []string
	if offset == 0 {
		pageWarnings = pa.Warnings
	}

	total := len(matched)
	if offset >= total {
		return importer.PageResult{
			Items:              []importer.NormalizedMessage{},
			HasMore:            false,
			TotalResults:       &total,
			TotalIsApproximate: false,
			ScannedCount:       scanned,
			QueryEngine:        importer.QueryEngineArchiveLocal,
			Threads:            pa.Threads,
			Warnings:           pageWarnings,
		}, nil
	}

	end := min(offset+limit, total)
	pageItems := matched[offset:end]
	// Staging normalizes refs and the runner refreshes URLs in place.
	for i := range pageItems {
		pageItems[i].Attachments = slices.Clone(pageItems[i].Attachments)
	}
	hasMore := end < total
	nextCursor := ""
	if hasMore {
		nextCursor = strconv.Itoa(end)
	}

	return importer.PageResult{
		Items:              pageItems,
		NextCursor:         nextCursor,
		HasMore:            hasMore,
		TotalResults:       &total,
		TotalIsApproximate: false,
		ScannedCount:       scanned,
		QueryEngine:        importer.QueryEngineArchiveLocal,
		Threads:            pa.Threads,
		Warnings:           pageWarnings,
	}, nil
}

func (p *ArchiveProvider) RefreshCDNURLs(ctx context.Context, creds importer.Credentials, urls []string) (map[string]string, error) {
	token := firstNonEmpty(creds.RefreshToken, creds.Token)
	if token == "" {
		return nil, importer.ErrAuthFailed
	}
	return p.Client.RefreshCDNURLs(ctx, importer.ModeAPIBot, token, urls)
}

func (p *ArchiveProvider) ResolveAttachment(ctx context.Context, creds importer.Credentials, msg importer.NormalizedMessage, att importer.NormalizedAttachment) (importer.DownloadSource, error) {
	pa, err := p.load(creds)
	if err != nil {
		return importer.DownloadSource{}, err
	}

	// 1. Confined local file via Go stdlib os.OpenRoot.
	if att.LocalRelPath != "" {
		baseDir := firstNonEmpty(creds.MediaDir, pa.MediaRootDir)
		rel, exists, vErr := validateConfinedLocalFile(baseDir, att.LocalRelPath)
		if vErr != nil {
			return importer.DownloadSource{}, vErr
		}
		if !exists {
			return importer.DownloadSource{}, importer.ErrNotFound
		}
		ct := firstNonEmpty(att.ContentType, mime.TypeByExtension(path.Ext(att.Filename)))
		return importer.DownloadSource{
			Kind:         "local",
			RootDir:      baseDir,
			LocalRelPath: rel,
			Filename:     att.Filename,
			ContentType:  ct,
			Size:         att.Size,
			Open: func(_ context.Context) (io.ReadCloser, int64, string, error) {
				rc, sz, err := openConfinedRootFile(baseDir, rel)
				return rc, sz, ct, err
			},
		}, nil
	}

	// 2. Confined ZIP entry with symlink rejection & decompression cap.
	if att.ZipEntryPath != "" && pa.ZipPath != "" {
		ct := firstNonEmpty(att.ContentType, mime.TypeByExtension(path.Ext(att.Filename)))
		maxBytes := p.MaxZipEntryBytes
		if maxBytes <= 0 {
			maxBytes = DefaultMaxZipEntryBytes
		}
		zipPath := pa.ZipPath
		entryPath := att.ZipEntryPath
		return importer.DownloadSource{
			Kind:         "zip",
			ZipPath:      zipPath,
			ZipEntryPath: entryPath,
			MaxBytes:     maxBytes,
			Filename:     att.Filename,
			ContentType:  ct,
			Size:         att.Size,
			Open: func(_ context.Context) (io.ReadCloser, int64, string, error) {
				rc, sz, err := openZipEntryStream(zipPath, entryPath, maxBytes)
				return rc, sz, ct, err
			},
		}, nil
	}

	// 3. Remote CDN URL (with optional Bot token batch-refresh for expired ?ex= signatures).
	targetURL := firstNonEmpty(att.URL, att.BaseURL)
	if targetURL == "" {
		return importer.DownloadSource{}, importer.ErrNotFound
	}
	_, expired := ParseCDNExpiry(targetURL, p.Client.Now())
	if expired || att.MediaStatus == importer.MediaStatusCDNExpired {
		refreshToken := firstNonEmpty(creds.RefreshToken, creds.Token)
		if refreshToken == "" {
			return importer.DownloadSource{}, importer.ErrAttachmentExpired
		}
		api := NewAPIProvider(p.Client)
		refreshed, err := api.refreshSingleAttachment(ctx, importer.ModeAPIBot, refreshToken, msg, att, targetURL)
		if err != nil {
			return importer.DownloadSource{}, err
		}
		targetURL = refreshed
	}
	if err := p.Client.ValidateCDNURL(targetURL); err != nil {
		return importer.DownloadSource{}, err
	}
	return importer.DownloadSource{
		Kind:        "remote",
		URL:         targetURL,
		Filename:    att.Filename,
		ContentType: att.ContentType,
		Size:        att.Size,
		HTTPClient:  p.Client.CDNClient(),
		Open: func(ctx context.Context) (io.ReadCloser, int64, string, error) {
			return p.Client.openRemoteCDN(ctx, targetURL)
		},
	}, nil
}
