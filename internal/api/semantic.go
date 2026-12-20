package api

import (
	"container/list"
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/model"
	"github.com/user1303836/wzyrm/internal/semantic"
)

const (
	defaultSemanticLimit = 250
	maxSemanticLimit     = 500
	maxSemanticTopics    = 10
	semanticCacheMaxSize = 64
)

type semanticCacheKey struct {
	seq       int64
	authScope string
	channelID string
	threadID  string
	topLevel  bool
	lens      string
	device    string
	deviceID  string
	q         string
	itemType  string
	tag       string
	ext       string
	after     string
	before    string
	mode      semantic.Mode
	limit     int
	topics    int
}

type semanticCacheEntry struct {
	key        semanticCacheKey
	resp       semantic.Response
	cachedJSON []byte // pre-marshaled JSON with cached=true when no linked files require live stat
	hasLinked  bool
}

type semanticGridCache struct {
	mu      sync.Mutex
	maxSize int
	lastSeq int64
	order   *list.List
	entries map[semanticCacheKey]*list.Element
}

func newSemanticGridCache(maxSize int) *semanticGridCache {
	if maxSize <= 0 {
		maxSize = semanticCacheMaxSize
	}
	return &semanticGridCache{
		maxSize: maxSize,
		order:   list.New(),
		entries: make(map[semanticCacheKey]*list.Element, maxSize),
	}
}

func (c *semanticGridCache) get(key semanticCacheKey) (*semanticCacheEntry, bool) {
	if c == nil {
		return nil, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if key.seq > c.lastSeq {
		// Hub event seq advanced: evict all stale entries immediately.
		c.order.Init()
		clear(c.entries)
		c.lastSeq = key.seq
		return nil, false
	}
	el, ok := c.entries[key]
	if !ok {
		return nil, false
	}
	c.order.MoveToFront(el)
	entry := el.Value.(*semanticCacheEntry)
	return entry, true
}

func (c *semanticGridCache) put(key semanticCacheKey, resp semantic.Response, hasLinked bool) {
	if c == nil {
		return
	}
	var cachedJSON []byte
	if !hasLinked {
		cachedCopy := resp
		cachedCopy.Cached = true
		cachedCopy.ComputeMs = 0
		if b, err := json.Marshal(cachedCopy); err == nil {
			cachedJSON = b
		}
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if key.seq > c.lastSeq {
		c.order.Init()
		clear(c.entries)
		c.lastSeq = key.seq
	} else if key.seq < c.lastSeq {
		// Do not re-insert stale snapshots computed before a newer seq arrived.
		return
	}
	entry := &semanticCacheEntry{
		key:        key,
		resp:       resp,
		cachedJSON: cachedJSON,
		hasLinked:  hasLinked,
	}
	if el, ok := c.entries[key]; ok {
		el.Value = entry
		c.order.MoveToFront(el)
		return
	}
	el := c.order.PushFront(entry)
	c.entries[key] = el
	for c.order.Len() > c.maxSize {
		back := c.order.Back()
		if back == nil {
			break
		}
		old := back.Value.(*semanticCacheEntry)
		delete(c.entries, old.key)
		c.order.Remove(back)
	}
}

func (s *Server) handleSemanticGrid(w http.ResponseWriter, r *http.Request) {
	channels, ok := readableChannels(w, r)
	if !ok {
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")

	p := r.URL.Query()
	modeStr := strings.ToLower(strings.TrimSpace(p.Get("mode")))
	var mode semantic.Mode
	switch modeStr {
	case "", "semantic":
		mode = semantic.ModeSemantic
	case "color":
		mode = semantic.ModeColor
	default:
		writeError(w, http.StatusBadRequest, "invalid mode: expected semantic or color")
		return
	}

	limit := defaultSemanticLimit
	if p.Has("limit") && strings.TrimSpace(p.Get("limit")) != "" {
		v, err := strconv.Atoi(strings.TrimSpace(p.Get("limit")))
		if err != nil || v < 1 || v > maxSemanticLimit {
			writeError(w, http.StatusBadRequest, "invalid limit: expected 1..500")
			return
		}
		limit = v
	}

	topics := 0
	if p.Has("topics") && strings.TrimSpace(p.Get("topics")) != "" {
		v, err := strconv.Atoi(strings.TrimSpace(p.Get("topics")))
		if err != nil || v < 0 || v > maxSemanticTopics {
			writeError(w, http.StatusBadRequest, "invalid topics: expected 0..10")
			return
		}
		topics = v
	}

	rawQ := strings.TrimSpace(p.Get("q"))
	if rawQ != "" {
		if _, ok := requireScope(w, r, "search:read"); !ok {
			return
		}
	}

	lens := strings.ToLower(strings.TrimSpace(p.Get("lens")))
	if lens == "file" {
		lens = "files"
	}

	typeFilter := strings.ToLower(strings.TrimSpace(p.Get("type")))
	if typeFilter != "" && !slices.Contains([]string{"all", "image", "video", "audio", "link", "file", "document", "other", "tab_dump", "note", "text", "media", "files", "pinned"}, typeFilter) {
		writeError(w, http.StatusBadRequest, "invalid type filter")
		return
	}
	if typeFilter == "all" {
		typeFilter = ""
	}

	var filter db.ListItemsFilter
	filter.Type = typeFilter
	applyListItemQueryParams(p, &filter)
	if p.Has("date") && (filter.After == nil || filter.Before == nil) {
		writeError(w, http.StatusBadRequest, "invalid date range")
		return
	}
	if p.Has("after") && strings.TrimSpace(p.Get("after")) != "" && filter.After == nil {
		writeError(w, http.StatusBadRequest, "invalid after date")
		return
	}
	if p.Has("before") && strings.TrimSpace(p.Get("before")) != "" && filter.Before == nil {
		writeError(w, http.StatusBadRequest, "invalid before date")
		return
	}
	filter.BeforeID = ""
	filter.AfterID = ""
	filter.AroundID = ""

	// Normalize readable channel scopes and build canonical authScopeKey.
	readableSet, authScopeKey, normalizedReadable := normalizeReadableChannels(channels)
	refreshReadable := func() bool {
		a := authFromCtx(r.Context())
		if !a.reloadTokenScopes(r.Context()) {
			return false
		}
		freshCh, ok := db.ReadableChannelsFromScopes(a.Scopes)
		if !ok {
			return false
		}
		channels = freshCh
		readableSet, authScopeKey, normalizedReadable = normalizeReadableChannels(channels)
		return true
	}

	ctx := r.Context()
	channelParam := strings.TrimSpace(p.Get("channel"))
	threadID := strings.TrimSpace(p.Get("thread_id"))
	rawIncludeThreads := strings.TrimSpace(p.Get("include_threads"))

	var resolvedChannelID, resolvedChannelSlug string
	if channelParam != "" {
		chID, chSlug, err := s.db.ResolveChannel(ctx, channelParam)
		if err != nil {
			mapDBError(w, err)
			return
		}
		if channels != nil && !readableSet[strings.ToLower(chSlug)] {
			if !(refreshReadable() && (channels == nil || readableSet[strings.ToLower(chSlug)])) {
				writeError(w, http.StatusForbidden, "missing required scope: items:read:"+chSlug)
				return
			}
		}
		resolvedChannelID = chID
		resolvedChannelSlug = chSlug
	}

	threadChannelMismatch := false
	if threadID != "" {
		th, err := s.db.GetThread(ctx, threadID)
		if err != nil {
			mapDBError(w, err)
			return
		}
		_, thSlug, err := s.db.ResolveChannel(ctx, th.ChannelID)
		if err != nil {
			mapDBError(w, err)
			return
		}
		if channels != nil && !readableSet[strings.ToLower(thSlug)] {
			if !(refreshReadable() && (channels == nil || readableSet[strings.ToLower(thSlug)])) {
				writeError(w, http.StatusForbidden, "missing required scope: items:read:"+thSlug)
				return
			}
		}
		if resolvedChannelID != "" && th.ChannelID != resolvedChannelID {
			threadChannelMismatch = true
		} else if resolvedChannelID == "" {
			resolvedChannelID = th.ChannelID
			resolvedChannelSlug = thSlug
		}
	}

	auth := authFromCtx(ctx)
	var effDevice, effDeviceID string
	if lens == "recent" {
		rawDevice := strings.TrimSpace(p.Get("device"))
		if rawDevice == "" {
			rawDevice = strings.TrimSpace(r.Header.Get("X-Device-Name"))
		}
		effDevice = auth.sourceName(rawDevice)
		effDeviceID = auth.DeviceID
	}

	latestSeq, err := s.db.LatestSeq(ctx)
	if err != nil {
		mapDBError(w, err)
		return
	}

	topLevel := false
	if threadID == "" && resolvedChannelID != "" {
		topLevel = rawIncludeThreads != "true"
		if lens == "pinned" && rawIncludeThreads != "false" {
			topLevel = false
		}
	}

	cacheKey := semanticCacheKey{
		seq:       latestSeq,
		authScope: authScopeKey,
		channelID: resolvedChannelID,
		threadID:  threadID,
		topLevel:  topLevel,
		lens:      lens,
		device:    strings.ToLower(effDevice),
		deviceID:  effDeviceID,
		q:         rawQ,
		itemType:  filter.Type,
		tag:       strings.ToLower(filter.Tag),
		ext:       strings.ToLower(filter.Ext),
		after:     formatOptionalCacheTime(filter.After),
		before:    formatOptionalCacheTime(filter.Before),
		mode:      mode,
		limit:     limit,
		topics:    topics,
	}

	if entry, hit := s.semanticCache.get(cacheKey); hit {
		if len(entry.cachedJSON) > 0 && !entry.hasLinked {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(entry.cachedJSON)
			return
		}
		resp := cloneResponseWithLinkedStatus(s, entry.resp)
		resp.Cached = true
		resp.ComputeMs = 0
		writeJSON(w, http.StatusOK, resp)
		return
	}

	var items []model.Item
	var totalItems int
	if !threadChannelMismatch {
		if rawQ != "" {
			items, totalItems, err = s.fetchSemanticSearchItems(ctx, rawQ, resolvedChannelSlug, threadID, lens, channels, readableSet, normalizedReadable, filter, limit)
		} else {
			items, totalItems, err = s.fetchSemanticListItems(ctx, resolvedChannelID, threadID, topLevel, lens, effDevice, effDeviceID, channels, normalizedReadable, filter, limit)
		}
		if err != nil {
			mapDBError(w, err)
			return
		}
	}

	hasLinked := s.markLinkedStatusAndCheck(items)
	truncated := totalItems > len(items)
	resp := semantic.Build(items, semantic.Options{
		Mode:       mode,
		Topics:     topics,
		Seq:        latestSeq,
		TotalItems: totalItems,
		Truncated:  truncated,
	})
	s.semanticCache.put(cacheKey, resp, hasLinked)
	writeJSON(w, http.StatusOK, resp)
}

func normalizeReadableChannels(channels []string) (map[string]bool, string, []string) {
	if channels == nil {
		return nil, "*", nil
	}
	set := make(map[string]bool, len(channels))
	out := make([]string, 0, len(channels))
	for _, slug := range channels {
		low := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(slug), "#"))
		if low == "" || set[low] {
			continue
		}
		set[low] = true
		out = append(out, low)
	}
	sort.Strings(out)
	return set, "ch:" + strings.Join(out, ","), out
}

func formatOptionalCacheTime(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.UTC().Format(time.RFC3339Nano)
}

func (s *Server) markLinkedStatusAndCheck(items []model.Item) bool {
	hasLinked := false
	for i := range items {
		for j := range items[i].Attachments {
			if items[i].Attachments[j].StorageMode == "linked" {
				hasLinked = true
				items[i].Attachments[j].SourceOffline = !s.store.CheckLinkedOnline(items[i].Attachments[j].LinkedPath)
			}
		}
	}
	return hasLinked
}

func cloneResponseWithLinkedStatus(s *Server, src semantic.Response) semantic.Response {
	out := src
	if len(src.Cells) == 0 {
		return out
	}
	cells := make([]semantic.Cell, len(src.Cells))
	for i, c := range src.Cells {
		if len(c.Item.Attachments) > 0 {
			atts := make([]model.Attachment, len(c.Item.Attachments))
			copy(atts, c.Item.Attachments)
			for j := range atts {
				if atts[j].StorageMode == "linked" {
					atts[j].SourceOffline = !s.store.CheckLinkedOnline(atts[j].LinkedPath)
				}
			}
			c.Item.Attachments = atts
		}
		cells[i] = c
	}
	out.Cells = cells
	return out
}

func (s *Server) fetchSemanticListItems(
	ctx context.Context,
	channelID, threadID string,
	topLevel bool,
	lens, effDevice, effDeviceID string,
	rawReadable []string,
	normalizedReadable []string,
	baseFilter db.ListItemsFilter,
	limit int,
) ([]model.Item, int, error) {
	// Channel-scoped token requesting a global view (no specific channel or thread):
	// fetch strictly from allowed readable channels and merge in canonical order.
	if channelID == "" && threadID == "" && rawReadable != nil {
		if len(normalizedReadable) == 0 {
			return nil, 0, nil
		}
		seen := make(map[string]struct{}, limit)
		merged := make([]model.Item, 0, limit)
		total := 0
		for _, slug := range normalizedReadable {
			cid, resolvedSlug, err := s.db.ResolveChannelExact(ctx, slug)
			if err != nil || !strings.EqualFold(resolvedSlug, slug) {
				continue
			}
			f := baseFilter
			f.ChannelID = cid
			f.Lens = lens
			f.DeviceName = effDevice
			f.DeviceID = effDeviceID
			f.TopLevel = false
			batch, cnt, err := s.paginateListItems(ctx, f, limit)
			if err != nil {
				return nil, 0, err
			}
			total += cnt
			for _, it := range batch {
				if _, dup := seen[it.ID]; dup {
					continue
				}
				seen[it.ID] = struct{}{}
				merged = append(merged, it)
			}
		}
		sort.Slice(merged, func(i, j int) bool {
			if lens == "pinned" {
				pi, pj := merged[i].PinnedAt, merged[j].PinnedAt
				if pi != nil && pj != nil && !pi.Equal(*pj) {
					return pi.After(*pj)
				}
			}
			return merged[i].ID > merged[j].ID
		})
		if len(merged) > limit {
			merged = merged[:limit]
		}
		return merged, total, nil
	}

	f := baseFilter
	f.ChannelID = channelID
	f.Lens = lens
	f.DeviceName = effDevice
	f.DeviceID = effDeviceID
	if threadID != "" {
		tid := threadID
		f.ThreadID = &tid
		f.TopLevel = false
	} else if channelID != "" {
		f.TopLevel = topLevel
	}

	return s.paginateListItems(ctx, f, limit)
}

func (s *Server) paginateListItems(ctx context.Context, filter db.ListItemsFilter, limit int) ([]model.Item, int, error) {
	items := make([]model.Item, 0, min(limit, 200))
	seen := make(map[string]struct{}, min(limit, 200))
	totalCount := 0
	cur := filter
	for len(items) < limit {
		remaining := limit - len(items)
		cur.Limit = min(200, remaining)
		page, err := s.db.ListItemsPage(ctx, cur)
		if err != nil {
			return nil, 0, err
		}
		if cur.BeforeID == "" {
			totalCount = page.TotalCount
		}
		if len(page.Items) == 0 {
			break
		}
		added := 0
		for _, it := range page.Items {
			if _, dup := seen[it.ID]; dup {
				continue
			}
			seen[it.ID] = struct{}{}
			items = append(items, it)
			added++
			if len(items) >= limit {
				break
			}
		}
		if !page.HasOlder || added == 0 {
			break
		}
		cur.BeforeID = page.Items[len(page.Items)-1].ID
	}
	if totalCount < len(items) {
		totalCount = len(items)
	}
	return items, totalCount, nil
}

func (s *Server) fetchSemanticSearchItems(
	ctx context.Context,
	rawQ, resolvedChannelSlug, threadID, lens string,
	rawReadable []string,
	readableSet map[string]bool,
	normalizedReadable []string,
	filter db.ListItemsFilter,
	limit int,
) ([]model.Item, int, error) {
	sq := db.ParseSearchQuery(rawQ)
	if sq.Usage != nil && rawReadable != nil {
		sq.Usage.ReadChannels = normalizedReadable
	}

	// Resolve any redirected channel slugs in the query BEFORE intersecting with readableChannels
	// so scoped tokens cannot bypass channel permissions via an old merged slug.
	if len(sq.ChannelSlugs) > 0 {
		resolvedSlugs := make([]string, 0, len(sq.ChannelSlugs))
		seenSlug := make(map[string]bool, len(sq.ChannelSlugs))
		for _, rawSlug := range sq.ChannelSlugs {
			canon := strings.ToLower(rawSlug)
			if _, slug, err := s.db.ResolveChannel(ctx, rawSlug); err == nil && slug != "" {
				canon = strings.ToLower(slug)
			}
			if !seenSlug[canon] {
				seenSlug[canon] = true
				resolvedSlugs = append(resolvedSlugs, canon)
			}
		}
		sq.ChannelSlugs = resolvedSlugs
	}

	// Intersect explicit channel param with query channels.
	if resolvedChannelSlug != "" {
		lowCh := strings.ToLower(resolvedChannelSlug)
		if len(sq.ChannelSlugs) == 0 {
			sq.ChannelSlugs = []string{lowCh}
		} else {
			if !slices.ContainsFunc(sq.ChannelSlugs, func(s string) bool { return strings.EqualFold(s, lowCh) }) {
				return nil, 0, nil
			}
			sq.ChannelSlugs = []string{lowCh}
		}
	}

	// Enforce readableChannels via exact non-redirected AllowedChannelSlugs (never mix
	// authorization scopes into redirect-resolved user ChannelSlugs).
	if rawReadable != nil {
		if len(normalizedReadable) == 0 {
			return nil, 0, nil
		}
		sq.AllowedChannelSlugs = normalizedReadable
		if len(sq.ChannelSlugs) > 0 {
			allowed := make([]string, 0, len(sq.ChannelSlugs))
			for _, slug := range sq.ChannelSlugs {
				if readableSet[strings.ToLower(slug)] {
					allowed = append(allowed, strings.ToLower(slug))
				}
			}
			if len(allowed) == 0 {
				return nil, 0, nil
			}
			sq.ChannelSlugs = allowed
		}
	}

	applyTypeConstraint := func(raw string) bool {
		t := strings.ToLower(strings.TrimSpace(raw))
		switch t {
		case "", "all", "everything", "recent", "files":
			return true
		case "text":
			t = "note"
		case "other":
			t = "file"
		case "pinned":
			b := true
			sq.PinnedOnly = &b
			return true
		}
		if len(sq.Types) == 0 {
			sq.Types = []string{t}
			return true
		}
		matched := make([]string, 0, len(sq.Types))
		for _, cur := range sq.Types {
			if cur == t || (cur == "media" && (t == "image" || t == "video")) {
				matched = append(matched, t)
			} else if t == "media" && (cur == "image" || cur == "video") {
				matched = append(matched, cur)
			}
		}
		if len(matched) == 0 {
			return false
		}
		sq.Types = matched
		return true
	}
	if !applyTypeConstraint(lens) || !applyTypeConstraint(filter.Type) {
		return nil, 0, nil
	}
	requireAnyAttachment := lens == "files" || filter.Type == "files"
	if filter.Tag != "" {
		sq.Tags = append(sq.Tags, strings.ToLower(strings.TrimPrefix(filter.Tag, "#")))
	}
	if filter.Ext != "" {
		for _, part := range strings.Split(filter.Ext, ",") {
			if clean := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(part)), "."); clean != "" {
				sq.Extensions = append(sq.Extensions, clean)
			}
		}
	}
	if filter.After != nil && (sq.After == nil || filter.After.After(*sq.After)) {
		sq.After = filter.After
	}
	if filter.Before != nil && (sq.Before == nil || filter.Before.Before(*sq.Before)) {
		sq.Before = filter.Before
	}

	if sq.SimilarTo != nil || sq.Color != "" || sq.Orientation != "" || sq.Screenshot {
		if s.media != nil {
			s.media.BackfillVisuals(ctx)
		}
	}

	postFilter := threadID != "" || requireAnyAttachment
	items := make([]model.Item, 0, min(limit, 200))
	seen := make(map[string]struct{}, min(limit, 200))
	totalCount := 0
	offset := 0
	for len(items) < limit {
		batchLimit := min(200, limit-len(items))
		if postFilter {
			batchLimit = 200
		}
		sq.Limit = batchLimit
		sq.Offset = offset
		batch, total, err := s.db.SearchPage(ctx, sq)
		if err != nil {
			return nil, 0, err
		}
		if offset == 0 {
			totalCount = total
		}
		if len(batch) == 0 {
			break
		}
		offset += len(batch)
		for _, it := range batch {
			if threadID != "" && (it.ThreadID == nil || *it.ThreadID != threadID) {
				continue
			}
			if requireAnyAttachment && len(it.Attachments) == 0 {
				continue
			}
			if _, dup := seen[it.ID]; dup {
				continue
			}
			seen[it.ID] = struct{}{}
			items = append(items, it)
			if len(items) >= limit {
				break
			}
		}
		if offset >= total || len(batch) < batchLimit {
			break
		}
	}
	if postFilter {
		totalCount = len(items)
	} else if totalCount < len(items) {
		totalCount = len(items)
	}
	return items, totalCount, nil
}
