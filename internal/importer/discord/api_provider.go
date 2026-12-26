package discord

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/user1303836/wzyrm/internal/importer"
)

const (
	defaultPreviewLimit      = 25
	defaultPreviewScanPages  = 5
	defaultCommitScanPages   = 25
	defaultSearch202Budget   = 60 * time.Second
	defaultSearch202Retries  = 2
	maxSearchExplicitChanIDs = 500
)

func Capabilities() importer.ProviderCapability {
	return importer.ProviderCapability{
		ID:   "discord",
		Name: "Discord",
		Modes: []importer.ModeCapability{
			{
				ID:                  importer.ModeArchiveJSON,
				Enabled:             true,
				SupportsDMs:         true,
				SupportsSearchAPI:   false,
				SupportsCDNRefresh:  true,
				SupportsLocalMedia:  true,
				SupportsRetryFailed: true,
			},
			{
				ID:                  importer.ModeAPIBot,
				Enabled:             true,
				SupportsDMs:         false,
				SupportsSearchAPI:   true,
				SupportsCDNRefresh:  true,
				SupportsLocalMedia:  false,
				SupportsRetryFailed: true,
			},
			{
				ID:                  importer.ModeAPIUser,
				Enabled:             true,
				SupportsDMs:         true,
				SupportsSearchAPI:   true,
				SupportsCDNRefresh:  true,
				SupportsLocalMedia:  false,
				SupportsRetryFailed: true,
			},
		},
	}
}

// Provider dispatches archive_json to ArchiveProvider and api_bot/api_user to APIProvider.
type Provider struct {
	API     *APIProvider
	Archive *ArchiveProvider
}

func NewProvider(client *Client) *Provider {
	if client == nil {
		client = NewClient(ClientConfig{})
	}
	return &Provider{
		API:     NewAPIProvider(client),
		Archive: NewArchiveProvider(client),
	}
}

func (p *Provider) ID() string { return "discord" }

func (p *Provider) Capabilities() importer.ProviderCapability { return Capabilities() }

func (p *Provider) delegate(creds importer.Credentials) importer.SourceProvider {
	if creds.Mode == importer.ModeArchiveJSON {
		return p.Archive
	}
	return p.API
}

func (p *Provider) Probe(ctx context.Context, creds importer.Credentials) (importer.ProbeResult, error) {
	return p.delegate(creds).Probe(ctx, creds)
}

func (p *Provider) ListSources(ctx context.Context, creds importer.Credentials) (importer.SourceInfo, error) {
	return p.delegate(creds).ListSources(ctx, creds)
}

func (p *Provider) ListGuildContainers(ctx context.Context, creds importer.Credentials, guildID string, includeThreads bool) (importer.ContainerTree, error) {
	return p.delegate(creds).ListGuildContainers(ctx, creds, guildID, includeThreads)
}

func (p *Provider) FetchPage(ctx context.Context, creds importer.Credentials, req importer.PageRequest) (importer.PageResult, error) {
	return p.delegate(creds).FetchPage(ctx, creds, req)
}

func (p *Provider) ResolveAttachment(ctx context.Context, creds importer.Credentials, msg importer.NormalizedMessage, att importer.NormalizedAttachment) (importer.DownloadSource, error) {
	return p.delegate(creds).ResolveAttachment(ctx, creds, msg, att)
}

func (p *Provider) RefreshCDNURLs(ctx context.Context, creds importer.Credentials, urls []string) (map[string]string, error) {
	return p.delegate(creds).RefreshCDNURLs(ctx, creds, urls)
}

func (p *Provider) EvictArchive(archivePath string) {
	if p.Archive != nil {
		p.Archive.Evict(archivePath)
	}
}

type cachedChannelNames struct {
	names     map[string]string
	expiresAt time.Time
}

type APIProvider struct {
	Client           *Client
	Search202Budget  time.Duration
	Search202Retries int
	PreviewScanPages int

	chMu         sync.Mutex
	channelNames map[string]cachedChannelNames
}

func NewAPIProvider(client *Client) *APIProvider {
	if client == nil {
		client = NewClient(ClientConfig{})
	}
	return &APIProvider{
		Client:           client,
		Search202Budget:  defaultSearch202Budget,
		Search202Retries: defaultSearch202Retries,
		PreviewScanPages: defaultPreviewScanPages,
		channelNames:     make(map[string]cachedChannelNames),
	}
}

func (p *APIProvider) cacheGuildChannelNames(guildID string, chans []importer.ChannelInfo) {
	if guildID == "" {
		return
	}
	names := make(map[string]string, len(chans))
	for _, ch := range chans {
		if ch.ID != "" && ch.Name != "" {
			names[ch.ID] = ch.Name
		}
		for _, t := range ch.Threads {
			if t.ID != "" && t.Name != "" {
				names[t.ID] = t.Name
			}
		}
	}
	now := p.Client.Now()
	p.chMu.Lock()
	if p.channelNames == nil {
		p.channelNames = make(map[string]cachedChannelNames)
	}
	if len(p.channelNames) >= 64 {
		clear(p.channelNames)
	}
	p.channelNames[guildID] = cachedChannelNames{
		names:     names,
		expiresAt: now.Add(10 * time.Minute),
	}
	p.chMu.Unlock()
}

func (p *APIProvider) resolveChannelNames(ctx context.Context, creds importer.Credentials, guildID string, threads map[string]importer.ThreadInfo) map[string]string {
	out := make(map[string]string, len(threads)+8)
	if guildID != "" {
		now := p.Client.Now()
		p.chMu.Lock()
		entry, ok := p.channelNames[guildID]
		if ok && entry.expiresAt.After(now) {
			for k, v := range entry.names {
				out[k] = v
			}
			p.chMu.Unlock()
		} else {
			p.chMu.Unlock()
			rl := p.Client.LimiterFor(creds.Mode, creds.Token)
			if !rl.IsAuthFailed() {
				if _, chans, err := p.Client.ListGuildChannels(ctx, creds.Mode, creds.Token, guildID); err == nil {
					p.cacheGuildChannelNames(guildID, chans)
					for _, ch := range chans {
						if ch.ID != "" && ch.Name != "" {
							out[ch.ID] = ch.Name
						}
					}
				} else {
					// Cache miss briefly on unavailable guilds so pagination doesn't retry every page.
					p.cacheGuildChannelNames(guildID, nil)
				}
			}
		}
	}
	for tid, ti := range threads {
		if tid != "" && ti.Name != "" {
			out[tid] = ti.Name
		}
	}
	return out
}

func (p *APIProvider) ID() string { return "discord" }

func (p *APIProvider) Capabilities() importer.ProviderCapability { return Capabilities() }

func (p *APIProvider) Probe(ctx context.Context, creds importer.Credentials) (importer.ProbeResult, error) {
	if creds.Mode != importer.ModeAPIBot && creds.Mode != importer.ModeAPIUser {
		return importer.ProbeResult{}, fmt.Errorf("unsupported live mode %q", creds.Mode)
	}
	return p.Client.Probe(ctx, creds.Mode, creds.Token)
}

func (p *APIProvider) ListSources(ctx context.Context, creds importer.Credentials) (importer.SourceInfo, error) {
	guilds, err := p.Client.ListGuilds(ctx, creds.Mode, creds.Token)
	if err != nil {
		return importer.SourceInfo{}, err
	}
	var dms []importer.DMChannelSummary
	var warnings []string
	if creds.Mode == importer.ModeAPIUser {
		dms, err = p.Client.ListDMs(ctx, creds.Mode, creds.Token)
		if err != nil {
			if errors.Is(err, importer.ErrAuthFailed) {
				return importer.SourceInfo{}, err
			}
			warnings = append(warnings, fmt.Sprintf("could not list DMs: %v", err))
		}
	}
	if guilds == nil {
		guilds = []importer.GuildSummary{}
	}
	if dms == nil {
		dms = []importer.DMChannelSummary{}
	}
	return importer.SourceInfo{Guilds: guilds, DMs: dms, Warnings: warnings}, nil
}

func (p *APIProvider) ListGuildContainers(ctx context.Context, creds importer.Credentials, guildID string, includeThreads bool) (importer.ContainerTree, error) {
	cats, chans, err := p.Client.ListGuildChannels(ctx, creds.Mode, creds.Token, guildID)
	if err != nil {
		return importer.ContainerTree{}, err
	}
	var warnings []string
	if includeThreads {
		byParent, tw, err := p.Client.ListThreads(ctx, creds.Mode, creds.Token, guildID, chans)
		if err != nil {
			return importer.ContainerTree{}, err
		}
		warnings = append(warnings, tw...)
		for i := range chans {
			if ts := byParent[chans[i].ID]; len(ts) > 0 {
				chans[i].Threads = ts
			}
		}
	}
	if cats == nil {
		cats = []importer.CategoryInfo{}
	}
	if chans == nil {
		chans = []importer.ChannelInfo{}
	}
	p.cacheGuildChannelNames(guildID, chans)
	return importer.ContainerTree{
		GuildID:    guildID,
		Categories: cats,
		Channels:   chans,
		Warnings:   warnings,
	}, nil
}

type apiCursor struct {
	Engine          string                         `json:"e"`
	MaxID           string                         `json:"max_id,omitempty"`
	SnapshotMaxID   string                         `json:"snap,omitempty"`
	ChannelIdx      int                            `json:"ci,omitempty"`
	Channels        []string                       `json:"chs,omitempty"`
	Threads         map[string]importer.ThreadInfo `json:"th,omitempty"`
	Search202WaitMS int64                          `json:"w202,omitempty"`
}

func encodeAPICursor(c apiCursor) string {
	b, _ := json.Marshal(c)
	return base64.RawURLEncoding.EncodeToString(b)
}

func decodeAPICursor(raw string) (apiCursor, error) {
	if strings.TrimSpace(raw) == "" {
		return apiCursor{}, nil
	}
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return apiCursor{}, fmt.Errorf("invalid cursor: %w", err)
	}
	var c apiCursor
	if err := json.Unmarshal(b, &c); err != nil {
		return apiCursor{}, fmt.Errorf("invalid cursor payload: %w", err)
	}
	if c.ChannelIdx < 0 {
		return apiCursor{}, fmt.Errorf("invalid cursor: negative channel index %d", c.ChannelIdx)
	}
	return c, nil
}

func filterSupportsNativeSearch(f importer.FilterSpec) (supported bool, passHasToSearch bool) {
	hasNative := strings.TrimSpace(f.Keyword) != "" ||
		f.Pinned != nil ||
		len(f.AuthorIDs) > 0 ||
		len(f.MentionIDs) > 0 ||
		len(f.Domains) > 0

	// Discord Search API combines multiple has[] parameters with AND semantics only.
	if len(f.Has) == 1 || (len(f.Has) > 1 && strings.EqualFold(strings.TrimSpace(f.HasMatch), importer.HasMatchAll)) {
		passHasToSearch = true
		hasNative = true
	}
	return hasNative, passHasToSearch
}

func (p *APIProvider) shouldUseSearchAPI(creds importer.Credentials, req importer.PageRequest, cur apiCursor) (useSearch bool, dmSearch bool, passHas bool) {
	if cur.Engine == importer.QueryEngineHistoryAPI {
		return false, false, false
	}
	if req.Options.ExhaustiveScan {
		return false, false, false
	}
	native, passHas := filterSupportsNativeSearch(req.Filters)
	if !native {
		return false, false, false
	}

	explicitChans := len(req.Scope.ChannelIDs) + len(req.Scope.ThreadIDs)
	if req.Scope.GuildID != "" && len(req.Scope.DMChannelIDs) == 0 {
		if explicitChans > maxSearchExplicitChanIDs {
			return false, false, false
		}
		return true, false, passHas
	}
	if creds.Mode == importer.ModeAPIUser && req.Scope.GuildID == "" && len(req.Scope.DMChannelIDs) == 1 {
		return true, true, passHas
	}
	return false, false, false
}

func (p *APIProvider) FetchPage(ctx context.Context, creds importer.Credentials, req importer.PageRequest) (importer.PageResult, error) {
	compiled, err := importer.CompileFilter(req.Filters)
	if err != nil {
		return importer.PageResult{}, err
	}
	minID, maxID, err := DateBoundsToSnowflakes(req.Filters.AfterTS, req.Filters.BeforeTS)
	if err != nil {
		return importer.PageResult{}, err
	}
	cur, err := decodeAPICursor(req.Cursor)
	if err != nil {
		return importer.PageResult{}, err
	}

	limit := req.Limit
	if limit <= 0 {
		limit = defaultPreviewLimit
	}
	maxScanPages := req.MaxScanPages
	if maxScanPages <= 0 {
		if req.ForCommit {
			maxScanPages = defaultCommitScanPages
		} else if p.PreviewScanPages > 0 {
			maxScanPages = p.PreviewScanPages
		} else {
			maxScanPages = defaultPreviewScanPages
		}
	}

	useSearch, dmSearch, passHas := p.shouldUseSearchAPI(creds, req, cur)
	if useSearch {
		res, fallbackWarn, fallback, err := p.fetchSearchPage(ctx, creds, req, cur, compiled, minID, maxID, limit, maxScanPages, dmSearch, passHas)
		if err != nil {
			return importer.PageResult{}, err
		}
		if !fallback {
			return res, nil
		}
		// Automatic fallback to History API preserving date bounds and snapshot.
		histCur := apiCursor{
			Engine:        importer.QueryEngineHistoryAPI,
			SnapshotMaxID: firstNonEmpty(cur.SnapshotMaxID, req.SnapshotMaxID),
		}
		hRes, hErr := p.fetchHistoryPage(ctx, creds, req, histCur, compiled, minID, maxID, limit, maxScanPages)
		if hErr != nil {
			return importer.PageResult{}, hErr
		}
		if fallbackWarn != "" {
			hRes.Warnings = append([]string{fallbackWarn}, hRes.Warnings...)
		}
		return hRes, nil
	}

	return p.fetchHistoryPage(ctx, creds, req, cur, compiled, minID, maxID, limit, maxScanPages)
}

func clampUpperSnowflake(a, b string) string {
	switch {
	case a == "":
		return b
	case b == "":
		return a
	case CompareSnowflakes(a, b) < 0:
		return a
	default:
		return b
	}
}

func (p *APIProvider) fetchSearchPage(
	ctx context.Context,
	creds importer.Credentials,
	req importer.PageRequest,
	cur apiCursor,
	compiled *importer.CompiledFilter,
	minID, maxID string,
	limit, maxScanPages int,
	dmSearch, passHas bool,
) (res importer.PageResult, fallbackWarn string, fallback bool, err error) {
	res.QueryEngine = importer.QueryEngineSearchAPI
	res.TotalIsApproximate = true
	res.Items = []importer.NormalizedMessage{}
	res.Threads = make(map[string]importer.ThreadInfo)

	rl := p.Client.LimiterFor(creds.Mode, creds.Token)
	budget := p.Search202Budget
	if budget <= 0 {
		budget = defaultSearch202Budget
	}
	retries := p.Search202Retries
	if retries <= 0 {
		retries = defaultSearch202Retries
	}

	searchChannels := make([]string, 0, len(req.Scope.ChannelIDs)+len(req.Scope.ThreadIDs))
	allowedChannels := make(map[string]struct{}, len(req.Scope.ChannelIDs)+len(req.Scope.ThreadIDs))
	for _, cid := range req.Scope.ChannelIDs {
		if cid != "" {
			if _, ok := allowedChannels[cid]; !ok {
				allowedChannels[cid] = struct{}{}
				searchChannels = append(searchChannels, cid)
			}
		}
	}
	explicitThreads := make(map[string]struct{}, len(req.Scope.ThreadIDs))
	for _, tid := range req.Scope.ThreadIDs {
		if tid != "" {
			explicitThreads[tid] = struct{}{}
			if _, ok := allowedChannels[tid]; !ok {
				allowedChannels[tid] = struct{}{}
				searchChannels = append(searchChannels, tid)
			}
		}
	}
	seenMsgIDs := make(map[string]struct{})

	snapshotMax := firstNonEmpty(cur.SnapshotMaxID, req.SnapshotMaxID)
	curMaxID := cur.MaxID
	if curMaxID == "" {
		curMaxID = clampUpperSnowflake(maxID, snapshotMax)
	}
	waited202 := time.Duration(cur.Search202WaitMS) * time.Millisecond

	pagesScanned := 0
	for pagesScanned < maxScanPages {
		params := SearchParams{
			ChannelIDs:    searchChannels,
			AuthorIDs:     req.Filters.AuthorIDs,
			MentionIDs:    req.Filters.MentionIDs,
			Pinned:        req.Filters.Pinned,
			LinkHostnames: req.Filters.Domains,
			Content:       req.Filters.Keyword,
			MinID:         minID,
			MaxID:         curMaxID,
		}
		if passHas {
			params.Has = req.Filters.Has
		}

		var sResp SearchResponse
		var callErr error
		max202Attempts := retries
		if req.ForCommit {
			max202Attempts = 30
		}
		for attempt202 := 0; ; attempt202++ {
			if dmSearch {
				sResp, callErr = p.Client.SearchDMMessages(ctx, creds.Mode, creds.Token, req.Scope.DMChannelIDs[0], params)
			} else {
				sResp, callErr = p.Client.SearchGuildMessages(ctx, creds.Mode, creds.Token, req.Scope.GuildID, params)
			}
			if callErr == nil {
				break
			}
			var idxErr *importer.ErrIndexing
			if errors.As(callErr, &idxErr) {
				if waited202+idxErr.RetryAfter > budget {
					return importer.PageResult{}, "Discord search index remained busy beyond 60s; switched to Channel History scan.", true, nil
				}
				if attempt202 >= max202Attempts {
					nextCur := apiCursor{
						Engine:          importer.QueryEngineSearchAPI,
						MaxID:           curMaxID,
						SnapshotMaxID:   snapshotMax,
						Search202WaitMS: waited202.Milliseconds(),
					}
					res.HasMore = true
					res.NextCursor = encodeAPICursor(nextCur)
					res.SnapshotMaxID = snapshotMax
					res.IndexingRetryAfterMS = idxErr.RetryAfter.Milliseconds()
					return res, "", false, nil
				}
				if err := rl.Sleep(ctx, idxErr.RetryAfter); err != nil {
					return importer.PageResult{}, "", false, err
				}
				waited202 += idxErr.RetryAfter
				continue
			}
			var rlErr *importer.ErrRateLimited
			if errors.As(callErr, &rlErr) {
				nextCur := apiCursor{
					Engine:          importer.QueryEngineSearchAPI,
					MaxID:           curMaxID,
					SnapshotMaxID:   snapshotMax,
					Search202WaitMS: waited202.Milliseconds(),
				}
				res.HasMore = true
				res.NextCursor = encodeAPICursor(nextCur)
				res.SnapshotMaxID = snapshotMax
				res.RateLimitRetryAfterMS = rlErr.RetryAfter.Milliseconds()
				return res, "", false, nil
			}
			if errors.Is(callErr, importer.ErrForbidden) || errors.Is(callErr, importer.ErrNotFound) {
				return importer.PageResult{}, fmt.Sprintf("Search API unavailable (%v); switched to Channel History scan.", callErr), true, nil
			}
			return importer.PageResult{}, "", false, callErr
		}

		pagesScanned++
		if res.TotalResults == nil {
			total := sResp.TotalResults
			res.TotalResults = &total
		}
		for tid, ti := range sResp.Threads {
			res.Threads[tid] = ti
		}

		if len(sResp.Hits) == 0 {
			res.HasMore = false
			res.SnapshotMaxID = snapshotMax
			return res, "", false, nil
		}

		res.ScannedCount += len(sResp.Hits)
		if snapshotMax == "" {
			newestID := sResp.Hits[0].ID
			for _, h := range sResp.Hits[1:] {
				if CompareSnowflakes(h.ID, newestID) > 0 {
					newestID = h.ID
				}
			}
			if snap, err := SnapshotMaxID(newestID); err == nil {
				snapshotMax = snap
			}
		}

		oldestRawID := sResp.Hits[0].ID
		for _, h := range sResp.Hits[1:] {
			if CompareSnowflakes(h.ID, oldestRawID) < 0 {
				oldestRawID = h.ID
			}
		}

		now := p.Client.Now()
		chNames := p.resolveChannelNames(ctx, creds, req.Scope.GuildID, res.Threads)
		for _, h := range sResp.Hits {
			if h.ID != "" {
				if _, dup := seenMsgIDs[h.ID]; dup {
					continue
				}
				seenMsgIDs[h.ID] = struct{}{}
			}
			// Parent channel_id and guild-wide Search queries include child threads/forum posts;
			// strip thread messages locally when the user unchecked IncludeThreads.
			if !dmSearch && !req.Scope.IncludeThreads {
				if len(allowedChannels) > 0 {
					if _, ok := allowedChannels[h.ChannelID]; !ok {
						continue
					}
				} else if _, isThread := res.Threads[h.ChannelID]; isThread {
					if _, explicit := explicitThreads[h.ChannelID]; !explicit {
						continue
					}
				}
			}
			msg := h.toNormalized(req.Scope.GuildID, importer.ResolveMaps{Channels: chNames}, now)
			if isEmptySystemMessage(msg.MessageType, msg.Content, len(msg.Attachments), len(msg.Embeds), len(msg.Stickers), msg.Poll != nil) {
				continue
			}
			if ti, ok := res.Threads[msg.ChannelID]; ok {
				msg.ThreadID = ti.ID
				msg.ThreadName = ti.Name
				msg.ParentChannelID = ti.ParentID
				if parentName := chNames[ti.ParentID]; parentName != "" {
					msg.ChannelName = parentName
				}
			}
			if !compiled.Matches(msg) {
				continue
			}
			res.Items = append(res.Items, msg)
		}

		passedMin := minID != "" && CompareSnowflakes(oldestRawID, minID) <= 0
		stuck := curMaxID != "" && CompareSnowflakes(oldestRawID, curMaxID) >= 0

		if len(res.Items) > limit {
			res.Items = res.Items[:limit]
			nextMax := res.Items[len(res.Items)-1].ID
			res.HasMore = true
			res.SnapshotMaxID = snapshotMax
			res.NextCursor = encodeAPICursor(apiCursor{
				Engine:          importer.QueryEngineSearchAPI,
				MaxID:           nextMax,
				SnapshotMaxID:   snapshotMax,
				Search202WaitMS: waited202.Milliseconds(),
			})
			return res, "", false, nil
		}

		if passedMin || stuck {
			res.HasMore = false
			res.SnapshotMaxID = snapshotMax
			return res, "", false, nil
		}

		curMaxID = oldestRawID
		// Do NOT treat short Search pages (< 25) as EOF; return collected hits with next max_id cursor.
		if len(res.Items) > 0 {
			res.HasMore = true
			res.SnapshotMaxID = snapshotMax
			res.NextCursor = encodeAPICursor(apiCursor{
				Engine:          importer.QueryEngineSearchAPI,
				MaxID:           curMaxID,
				SnapshotMaxID:   snapshotMax,
				Search202WaitMS: waited202.Milliseconds(),
			})
			return res, "", false, nil
		}
	}

	res.PartialScan = true
	res.HasMore = true
	res.SnapshotMaxID = snapshotMax
	res.NextCursor = encodeAPICursor(apiCursor{
		Engine:          importer.QueryEngineSearchAPI,
		MaxID:           curMaxID,
		SnapshotMaxID:   snapshotMax,
		Search202WaitMS: waited202.Milliseconds(),
	})
	return res, "", false, nil
}

func isForumContainerType(t int) bool {
	return t == 15 || t == 16
}

func (p *APIProvider) resolveHistoryChannels(ctx context.Context, creds importer.Credentials, req importer.PageRequest) ([]string, map[string]importer.ThreadInfo, []string, error) {
	var channels []string
	seen := make(map[string]struct{})
	add := func(id string) {
		if id == "" {
			return
		}
		if _, ok := seen[id]; ok {
			return
		}
		seen[id] = struct{}{}
		channels = append(channels, id)
	}

	threadsMap := make(map[string]importer.ThreadInfo)
	var warnings []string

	allGuild := len(req.Scope.ChannelIDs) == 0 && len(req.Scope.ThreadIDs) == 0 && len(req.Scope.DMChannelIDs) == 0
	if req.Scope.GuildID != "" && (allGuild || req.Scope.IncludeThreads) {
		tree, err := p.ListGuildContainers(ctx, creds, req.Scope.GuildID, req.Scope.IncludeThreads)
		if err != nil {
			return nil, nil, nil, err
		}
		warnings = append(warnings, tree.Warnings...)

		forumContainers := make(map[string]struct{})
		allThreadsByID := make(map[string]importer.ThreadInfo)
		for _, ch := range tree.Channels {
			if isForumContainerType(ch.Type) {
				forumContainers[ch.ID] = struct{}{}
			}
			for _, t := range ch.Threads {
				allThreadsByID[t.ID] = t
			}
		}

		requestedParents := make(map[string]struct{}, len(req.Scope.ChannelIDs))
		for _, id := range req.Scope.ChannelIDs {
			requestedParents[id] = struct{}{}
			// Forum/Media containers have no direct messages; only scan their child threads.
			if _, isForum := forumContainers[id]; !isForum {
				add(id)
			}
		}
		for _, ch := range tree.Channels {
			if allGuild && !isForumContainerType(ch.Type) {
				add(ch.ID)
			}
			_, wantParent := requestedParents[ch.ID]
			if req.Scope.IncludeThreads && (allGuild || wantParent) {
				for _, t := range ch.Threads {
					threadsMap[t.ID] = t
					add(t.ID)
				}
			}
		}
		for _, tid := range req.Scope.ThreadIDs {
			if ti, ok := allThreadsByID[tid]; ok {
				threadsMap[tid] = ti
			}
			add(tid)
		}
		for _, id := range req.Scope.DMChannelIDs {
			add(id)
		}
		return channels, threadsMap, warnings, nil
	}

	for _, id := range req.Scope.ChannelIDs {
		add(id)
	}
	for _, id := range req.Scope.ThreadIDs {
		add(id)
	}
	for _, id := range req.Scope.DMChannelIDs {
		add(id)
	}
	return channels, threadsMap, warnings, nil
}

func (p *APIProvider) fetchHistoryPage(
	ctx context.Context,
	creds importer.Credentials,
	req importer.PageRequest,
	cur apiCursor,
	compiled *importer.CompiledFilter,
	minID, maxID string,
	limit, maxScanPages int,
) (importer.PageResult, error) {
	res := importer.PageResult{
		Items:       []importer.NormalizedMessage{},
		QueryEngine: importer.QueryEngineHistoryAPI,
		Threads:     make(map[string]importer.ThreadInfo),
	}

	channels := cur.Channels
	if len(channels) == 0 {
		var err error
		var tw []string
		channels, res.Threads, tw, err = p.resolveHistoryChannels(ctx, creds, req)
		if err != nil {
			return importer.PageResult{}, err
		}
		res.Warnings = append(res.Warnings, tw...)
	} else {
		for tid, ti := range cur.Threads {
			res.Threads[tid] = ti
		}
	}
	if cur.ChannelIdx < 0 {
		return importer.PageResult{}, fmt.Errorf("invalid cursor: negative channel index %d", cur.ChannelIdx)
	}
	if len(channels) == 0 || cur.ChannelIdx >= len(channels) {
		res.HasMore = false
		return res, nil
	}

	rl := p.Client.LimiterFor(creds.Mode, creds.Token)
	snapshotMax := firstNonEmpty(cur.SnapshotMaxID, req.SnapshotMaxID)
	if snapshotMax == "" && len(channels) > 1 {
		snapshotMax = FormatSnowflake(TimeToSnowflake(p.Client.Now().UTC().Add(time.Millisecond)))
	}

	chIdx := cur.ChannelIdx
	beforeID := cur.MaxID
	if beforeID == "" {
		beforeID = clampUpperSnowflake(maxID, snapshotMax)
	}
	chNames := p.resolveChannelNames(ctx, creds, req.Scope.GuildID, res.Threads)

	pagesScanned := 0
	for chIdx < len(channels) && pagesScanned < maxScanPages {
		cid := channels[chIdx]
		msgPermKey := "messages:" + cid
		if rl.IsForbidden(msgPermKey) {
			chIdx++
			beforeID = clampUpperSnowflake(maxID, snapshotMax)
			continue
		}

		rawMsgs, err := p.Client.GetChannelMessages(ctx, creds.Mode, creds.Token, cid, beforeID, "", 100)
		if err != nil {
			if errors.Is(err, importer.ErrForbidden) {
				rl.MarkForbidden(msgPermKey)
				res.Warnings = append(res.Warnings, fmt.Sprintf("skipped channel %s: missing read permission (403)", cid))
				chIdx++
				beforeID = clampUpperSnowflake(maxID, snapshotMax)
				continue
			}
			if errors.Is(err, importer.ErrNotFound) {
				res.Warnings = append(res.Warnings, fmt.Sprintf("skipped channel %s: not found (404)", cid))
				chIdx++
				beforeID = clampUpperSnowflake(maxID, snapshotMax)
				continue
			}
			var apiErr *discordAPIError
			if errors.As(err, &apiErr) && (apiErr.Code == 50024 || apiErr.Status == 400) {
				res.Warnings = append(res.Warnings, fmt.Sprintf("skipped non-messageable channel %s: %s", cid, apiErr.Message))
				chIdx++
				beforeID = clampUpperSnowflake(maxID, snapshotMax)
				continue
			}
			var rlErr *importer.ErrRateLimited
			if errors.As(err, &rlErr) {
				res.HasMore = true
				res.RateLimitRetryAfterMS = rlErr.RetryAfter.Milliseconds()
				res.SnapshotMaxID = snapshotMax
				res.NextCursor = encodeAPICursor(apiCursor{
					Engine:        importer.QueryEngineHistoryAPI,
					MaxID:         beforeID,
					SnapshotMaxID: snapshotMax,
					ChannelIdx:    chIdx,
					Channels:      channels,
					Threads:       res.Threads,
				})
				return res, nil
			}
			return importer.PageResult{}, err
		}

		pagesScanned++
		if len(rawMsgs) == 0 {
			chIdx++
			beforeID = clampUpperSnowflake(maxID, snapshotMax)
			continue
		}

		res.ScannedCount += len(rawMsgs)
		if snapshotMax == "" && len(channels) == 1 {
			if snap, err := SnapshotMaxID(rawMsgs[0].ID); err == nil {
				snapshotMax = snap
			}
		}

		now := p.Client.Now()
		var lastEmittedID string
		reachedLimit := false
		lastIdx := -1
		oldestRawID := rawMsgs[len(rawMsgs)-1].ID

		for i, rm := range rawMsgs {
			if CompareSnowflakes(rm.ID, oldestRawID) < 0 {
				oldestRawID = rm.ID
			}
			if beforeID != "" && CompareSnowflakes(rm.ID, beforeID) >= 0 {
				continue
			}
			if minID != "" && CompareSnowflakes(rm.ID, minID) <= 0 {
				continue
			}
			msg := rm.toNormalized(req.Scope.GuildID, importer.ResolveMaps{Channels: chNames}, now)
			if isEmptySystemMessage(msg.MessageType, msg.Content, len(msg.Attachments), len(msg.Embeds), len(msg.Stickers), msg.Poll != nil) {
				continue
			}
			if ti, ok := res.Threads[msg.ChannelID]; ok {
				msg.ThreadID = ti.ID
				msg.ThreadName = ti.Name
				msg.ParentChannelID = ti.ParentID
				if parentName := chNames[ti.ParentID]; parentName != "" {
					msg.ChannelName = parentName
				}
			}
			if !compiled.Matches(msg) {
				continue
			}
			res.Items = append(res.Items, msg)
			lastEmittedID = msg.ID
			lastIdx = i
			if len(res.Items) >= limit {
				reachedLimit = true
				break
			}
		}

		if reachedLimit {
			channelDone := lastIdx == len(rawMsgs)-1 && (len(rawMsgs) < 100 || (minID != "" && CompareSnowflakes(oldestRawID, minID) <= 0))
			nextChIdx := chIdx
			nextMaxID := lastEmittedID
			if channelDone {
				nextChIdx = chIdx + 1
				nextMaxID = clampUpperSnowflake(maxID, snapshotMax)
			}
			res.SnapshotMaxID = snapshotMax
			if nextChIdx >= len(channels) {
				res.HasMore = false
			} else {
				res.HasMore = true
				res.NextCursor = encodeAPICursor(apiCursor{
					Engine:        importer.QueryEngineHistoryAPI,
					MaxID:         nextMaxID,
					SnapshotMaxID: snapshotMax,
					ChannelIdx:    nextChIdx,
					Channels:      channels,
					Threads:       res.Threads,
				})
			}
			return res, nil
		}

		passedMin := minID != "" && CompareSnowflakes(oldestRawID, minID) <= 0
		stuck := beforeID != "" && CompareSnowflakes(oldestRawID, beforeID) >= 0
		if len(rawMsgs) < 100 || passedMin || stuck {
			chIdx++
			beforeID = clampUpperSnowflake(maxID, snapshotMax)
		} else {
			beforeID = oldestRawID
		}
	}

	if chIdx < len(channels) {
		res.HasMore = true
		res.PartialScan = len(res.Items) < limit
		res.SnapshotMaxID = snapshotMax
		res.NextCursor = encodeAPICursor(apiCursor{
			Engine:        importer.QueryEngineHistoryAPI,
			MaxID:         beforeID,
			SnapshotMaxID: snapshotMax,
			ChannelIdx:    chIdx,
			Channels:      channels,
			Threads:       res.Threads,
		})
	} else {
		res.HasMore = false
		res.SnapshotMaxID = snapshotMax
	}
	return res, nil
}

func (p *APIProvider) RefreshCDNURLs(ctx context.Context, creds importer.Credentials, urls []string) (map[string]string, error) {
	token := firstNonEmpty(creds.Token, creds.RefreshToken)
	mode := creds.Mode
	if mode == importer.ModeArchiveJSON {
		mode = importer.ModeAPIBot
	}
	return p.Client.RefreshCDNURLs(ctx, mode, token, urls)
}

func (p *APIProvider) ResolveAttachment(ctx context.Context, creds importer.Credentials, msg importer.NormalizedMessage, att importer.NormalizedAttachment) (importer.DownloadSource, error) {
	targetURL := strings.TrimSpace(att.URL)
	if targetURL == "" {
		targetURL = strings.TrimSpace(att.BaseURL)
	}
	if targetURL == "" {
		return importer.DownloadSource{}, importer.ErrNotFound
	}

	_, expired := ParseCDNExpiry(targetURL, p.Client.Now())
	if expired || att.MediaStatus == importer.MediaStatusCDNExpired {
		refreshed, err := p.refreshSingleAttachment(ctx, creds.Mode, creds.Token, msg, att, targetURL)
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

func (p *APIProvider) refreshSingleAttachment(ctx context.Context, mode, token string, msg importer.NormalizedMessage, att importer.NormalizedAttachment, targetURL string) (string, error) {
	if strings.TrimSpace(token) == "" || att.RefreshAttempted {
		return "", importer.ErrAttachmentExpired
	}
	now := p.Client.Now()
	if refreshedMap, err := p.Client.RefreshCDNURLs(ctx, mode, token, []string{targetURL}); err == nil {
		if fresh := strings.TrimSpace(refreshedMap[targetURL]); fresh != "" {
			if _, stillExpired := ParseCDNExpiry(fresh, now); !stillExpired {
				return fresh, nil
			}
		}
	}
	// Fallback: re-fetch the single message (checking both direct and forwarded snapshot attachments).
	if msg.ChannelID != "" && msg.ID != "" {
		rm, err := p.Client.GetMessage(ctx, mode, token, msg.ChannelID, msg.ID)
		if err == nil {
			checkAtts := func(list []rawAttachment) string {
				for _, a := range list {
					if (att.ID != "" && a.ID == att.ID) || (att.BaseURL != "" && StripCDNQuery(a.URL) == att.BaseURL) || (att.Filename != "" && a.Filename == att.Filename) {
						if a.URL != "" {
							if _, stillExpired := ParseCDNExpiry(a.URL, now); !stillExpired {
								return a.URL
							}
						}
					}
				}
				return ""
			}
			if fresh := checkAtts(rm.Attachments); fresh != "" {
				return fresh, nil
			}
			for _, snap := range rm.MessageSnapshots {
				if fresh := checkAtts(snap.Message.Attachments); fresh != "" {
					return fresh, nil
				}
			}
		}
	}
	return "", importer.ErrAttachmentExpired
}
