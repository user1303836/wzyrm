package xdl

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"time"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/model"
)

type arenaCollection struct {
	Slug            string   `json:"slug"`
	Title           string   `json:"title"`
	Owner           string   `json:"owner"`
	URL             string   `json:"url"`
	ThreadID        string   `json:"thread_id"`
	TotalBlocks     int      `json:"total_blocks"`
	ArchivedBlocks  int      `json:"archived_blocks"`
	DownloadedFiles int      `json:"downloaded_files"`
	FailedFiles     int      `json:"failed_files"`
	PreviewIDs      []string `json:"preview_attachment_ids"`
	PreviewVideos   []string `json:"preview_video_ids"`
	Status          string   `json:"status"`
	Message         string   `json:"message"`
	Truncated       bool     `json:"truncated"`
	Retryable       bool     `json:"retryable"`
}

// Channels and blocks have separate numeric ID spaces.
type arenaKey struct {
	id        int64
	isChannel bool
}

type arenaArchive struct {
	worker     *Worker
	parent     *model.Item
	thread     *model.Thread
	collection arenaCollection
	primary    bool
	maxBytes   int64
	previous   map[arenaKey]db.ArenaImport
	seen       map[arenaKey]bool
	blocks     []*db.ArenaImport
	lastUpdate time.Time
}

func (w *Worker) archiveArenaChannel(ctx context.Context, item *model.Item, link MediaLink, channel arenaEntry, maxBytes int64) error {
	title := arenaFirst(channel.Title, link.ItemID)
	thread, ev, err := w.db.CreateThread(ctx, item.ChannelID, &item.ID, title, "", "system:arena")
	if err != nil {
		return err
	}
	if w.bus != nil && ev != nil {
		w.bus.Publish(ev)
	}
	imports, err := w.db.ArenaImports(ctx, item.ID, link.ItemID, thread.ID)
	if err != nil {
		return err
	}
	total := max(channel.Counts.Contents, channel.Counts.Blocks+channel.Counts.Channels)
	a := arenaArchive{
		worker: w, parent: item, thread: thread, maxBytes: maxBytes,
		collection: arenaCollection{
			Slug: link.ItemID, Title: title, Owner: arenaFirst(channel.Owner.Username, channel.Owner.Slug, link.User),
			URL: link.CanonicalURL, ThreadID: thread.ID, TotalBlocks: total,
			Status: "archiving", Truncated: total > w.arenaMaxBlocks,
		},
		previous: make(map[arenaKey]db.ArenaImport), seen: make(map[arenaKey]bool),
	}
	for _, l := range ExtractMediaURLs(item.Body) {
		if l.Platform == "arena" && l.Kind == ArenaChannel {
			a.primary = l.ItemID == link.ItemID
			break
		}
	}
	for _, b := range imports {
		a.previous[arenaKey{b.BlockID, b.BlockType == "Channel"}] = b
	}
	if err := a.publish(ctx); err != nil {
		return err
	}
	err = a.importPages(ctx)
	c := &a.collection
	c.Status = "partial"
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		err = errors.New("Archiving stopped. Retry to continue from the saved blocks.")
	}
	switch {
	case err != nil:
		c.Message = err.Error()
	case c.FailedFiles == 1:
		c.Message = "One file could not be saved."
	case c.FailedFiles > 0:
		c.Message = fmt.Sprintf("%d files could not be saved.", c.FailedFiles)
	case c.Truncated:
		c.Message = fmt.Sprintf("Saved up to the %d-block limit.", w.arenaMaxBlocks)
	case c.ArchivedBlocks < c.TotalBlocks:
		c.Message = fmt.Sprintf("Are.na returned %d of %d blocks.", c.ArchivedBlocks, c.TotalBlocks)
	default:
		c.Status = "done"
	}
	c.Retryable = c.Status == "partial" && (!c.Truncated || err != nil || c.FailedFiles > 0)
	// A stopped worker must leave a resumable collection, not a permanent progress indicator.
	finalCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	return errors.Join(err, a.publish(finalCtx))
}

func (a *arenaArchive) publish(ctx context.Context) error {
	c := &a.collection
	c.PreviewIDs, c.PreviewVideos = []string{}, []string{}
	for _, b := range a.blocks {
		if b.InCollection && (b.Kind == "image" || b.Kind == "video") {
			c.PreviewIDs = append(c.PreviewIDs, b.AttachmentID)
			if b.Kind == "video" {
				c.PreviewVideos = append(c.PreviewVideos, b.AttachmentID)
			}
			if len(c.PreviewIDs) == 4 {
				break
			}
		}
	}
	patch := map[string]any{"arena_collection": c}
	if !a.primary {
		patch = map[string]any{"arena_collections": map[string]any{c.Slug: c}}
	}
	_, events, err := a.worker.db.UpdateItem(ctx, a.parent.ID, db.UpdateItemInput{MetadataPatch: patch}, "system:arena")
	if err == nil && a.worker.bus != nil {
		for _, ev := range events {
			a.worker.bus.Publish(ev)
		}
	}
	a.lastUpdate = time.Now()
	return err
}

func (a *arenaArchive) importPages(ctx context.Context) error {
	c := &a.collection
	capacity := a.worker.arenaMaxBlocks
	for page := 1; page <= capacity; {
		endpoint := fmt.Sprintf("/channels/%s/contents?per=100&page=%d", url.PathEscape(c.Slug), page)
		var result arenaPage
		if err := a.worker.arenaJSON(ctx, endpoint, &result); err != nil {
			return err
		}
		if result.Data == nil {
			break
		}
		c.TotalBlocks = max(c.TotalBlocks, result.Meta.TotalCount)
		c.Truncated = c.Truncated || c.TotalBlocks > capacity
		more := result.Meta.HasMore || result.Meta.NextPage > page || result.Meta.TotalPages > page
		previous := len(a.seen)
		if err := a.importPage(ctx, result.Data); err != nil {
			return err
		}
		if len(a.seen) >= capacity {
			c.Truncated = c.Truncated || more
			return nil
		}
		if !more {
			return nil
		}
		if len(a.seen) == previous || (result.Meta.NextPage != 0 && result.Meta.NextPage <= page) {
			break
		}
		page = max(page+1, result.Meta.NextPage)
	}
	return errors.New("Are.na returned an incomplete list. Please retry.")
}

func (a *arenaArchive) child(ctx context.Context, b arenaEntry) (*db.ArenaImport, error) {
	key := arenaKey{b.ID, b.Type == "Channel"}
	if existing, ok := a.previous[key]; ok {
		return &existing, nil
	}
	if len(a.previous) >= a.worker.arenaMaxBlocks {
		a.collection.Truncated = true
		return nil, nil
	}
	link := b.embed()
	body := link.Title
	if b.Type == "Text" && link.ArticleMarkdown != "" {
		body = link.ArticleMarkdown
	}
	item, ev, err := a.worker.db.CreateItem(ctx, db.CreateItemInput{
		ChannelID: a.thread.ChannelID, ThreadID: &a.thread.ID, ActorID: "system:arena",
		Body: body, ArchivedLink: &link,
		Metadata: map[string]any{
			"arena_parent_id": a.parent.ID, "arena_channel_slug": a.collection.Slug,
			"arena_block_id": b.ID, "arena_block_type": b.Type, "arena_source_url": link.CanonicalURL,
		},
	})
	if err != nil {
		return nil, err
	}
	if a.worker.bus != nil {
		a.worker.bus.Publish(ev)
	}
	saved := db.ArenaImport{ItemID: item.ID, BlockID: b.ID, BlockType: b.Type, InCollection: true}
	a.previous[key] = saved
	return &saved, nil
}

func (a *arenaArchive) importPage(ctx context.Context, entries []arenaEntry) error {
	type result struct {
		block *db.ArenaImport
		file  *model.Attachment
		err   error
	}
	results := make(chan result, cap(a.worker.arenaDownloads))
	active := 0
	c := &a.collection
	var firstErr error
	record := func(r result) {
		if r.err != nil {
			c.FailedFiles++
			if errors.Is(r.err, errArenaRateLimit) || errors.Is(r.err, errArenaSpace) {
				firstErr = r.err
			}
		}
		if r.file != nil {
			r.block.AttachmentID, r.block.Kind = r.file.ID, r.file.Kind
		}
		if r.block.AttachmentID != "" {
			c.DownloadedFiles++
		}
		c.ArchivedBlocks++
		c.TotalBlocks = max(c.TotalBlocks, c.ArchivedBlocks)
		if firstErr == nil && (c.ArchivedBlocks <= 4 || time.Since(a.lastUpdate) >= 350*time.Millisecond) {
			firstErr = a.publish(ctx)
		}
	}

	for _, entry := range entries {
		if active == cap(results) {
			record(<-results)
			active--
		}
		if firstErr != nil || ctx.Err() != nil {
			break
		}
		key := arenaKey{entry.ID, entry.Type == "Channel"}
		if entry.ID <= 0 || entry.Type == "" || a.seen[key] {
			continue
		}
		if len(a.seen) >= a.worker.arenaMaxBlocks {
			c.Truncated = true
			break
		}
		a.seen[key] = true
		block, err := a.child(ctx, entry)
		if err != nil {
			firstErr = err
			break
		}
		if block == nil {
			continue
		}
		a.blocks = append(a.blocks, block)
		file, hasFile := entry.file()
		if !hasFile || !block.InCollection || block.AttachmentID != "" {
			record(result{block: block})
			continue
		}
		active++
		go func() {
			target := &model.Item{ID: block.ItemID, ChannelSlug: a.parent.ChannelSlug}
			att, err := a.worker.downloadArena(ctx, target, entry, file, make(map[string]bool), a.maxBytes)
			results <- result{block: block, file: att, err: err}
		}()
	}
	for ; active > 0; active-- {
		record(<-results)
	}
	return errors.Join(firstErr, ctx.Err())
}
