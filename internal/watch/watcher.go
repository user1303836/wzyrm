package watch

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/user1303836/wzyrm/internal/config"
	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/events"
	"github.com/user1303836/wzyrm/internal/media"
	"github.com/user1303836/wzyrm/internal/storage"
)

type Watcher struct {
	watches    []config.WatchConfig
	db         *db.DB
	store      *storage.Manager
	bus        *events.Bus
	media      *media.Processor
	minFileAge time.Duration
}

func NewWatcher(watches []config.WatchConfig, database *db.DB, store *storage.Manager, bus *events.Bus, mediaProc *media.Processor) *Watcher {
	return &Watcher{
		watches:    watches,
		db:         database,
		store:      store,
		bus:        bus,
		media:      mediaProc,
		minFileAge: 500 * time.Millisecond,
	}
}

func (w *Watcher) Start(ctx context.Context) {
	if w == nil || len(w.watches) == 0 {
		return
	}
	for _, cfg := range w.watches {
		wc := cfg
		if wc.Path == "" {
			continue
		}
		interval := time.Duration(wc.IntervalSeconds) * time.Second
		if interval <= 0 {
			interval = 5 * time.Second
		}
		go func() {
			w.scanWatch(ctx, wc)
			ticker := time.NewTicker(interval)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					w.scanWatch(ctx, wc)
				}
			}
		}()
	}
}

func (w *Watcher) ScanOnce(ctx context.Context) {
	if w == nil {
		return
	}
	for _, wc := range w.watches {
		if ctx.Err() != nil {
			return
		}
		w.scanWatch(ctx, wc)
	}
}

func (w *Watcher) scanWatch(ctx context.Context, wc config.WatchConfig) {
	if wc.Path == "" || w.db.RelocatedTo(ctx) != "" {
		return
	}
	entries, err := os.ReadDir(wc.Path)
	if err != nil {
		return
	}

	slug := strings.TrimPrefix(strings.TrimSpace(wc.Channel), "#")
	if slug == "" {
		slug = "_"
	}
	ch, err := w.db.GetChannel(ctx, slug)
	if err != nil {
		ch, err = w.db.GetChannel(ctx, "_")
		if err != nil {
			return
		}
	}

	sort.Slice(entries, func(i, j int) bool {
		return entries[i].Name() < entries[j].Name()
	})

	for _, e := range entries {
		if ctx.Err() != nil {
			return
		}
		if e.IsDir() || isIgnoredWatchedFile(e.Name()) {
			continue
		}
		absPath, err := filepath.Abs(filepath.Join(wc.Path, e.Name()))
		if err != nil {
			continue
		}
		info, err := os.Stat(absPath)
		if err != nil || info.IsDir() || info.Size() <= 0 {
			continue
		}
		if w.minFileAge > 0 && time.Since(info.ModTime()) < w.minFileAge {
			continue
		}

		mtimeNs := info.ModTime().UTC().UnixNano()
		size := info.Size()
		prevMtime, prevSize, prevHash, found, err := w.db.GetWatchedFile(ctx, absPath)
		if err != nil {
			continue
		}
		if found && prevMtime == mtimeNs && prevSize == size {
			continue
		}

		finish := w.store.BeginIngest()
		var attIn db.CreateAttachmentInput
		var blobHash string
		kind, normMime := storage.ClassifyAttachment(e.Name(), "")

		if strings.EqualFold(wc.Mode, "linked") {
			attIn = db.CreateAttachmentInput{
				Kind:           kind,
				StorageMode:    "linked",
				StorageBackend: "local",
				LinkedPath:     absPath,
				Filename:       e.Name(),
				MimeType:       normMime,
				SizeBytes:      size,
			}
		} else {
			hash, sz, mode, err := w.store.Store.PutFromFile(ctx, absPath, w.store.EnableCoWClone)
			if err != nil {
				finish()
				log.Printf("watch: ingest %s: %v", absPath, err)
				continue
			}
			blobHash = hash
			if found && prevHash != "" && prevHash == hash {
				finish()
				_ = w.db.RecordWatchedFile(ctx, absPath, mtimeNs, size, hash, "")
				continue
			}
			attIn = db.CreateAttachmentInput{
				Kind:           kind,
				StorageMode:    mode,
				StorageBackend: w.store.Store.BackendName(),
				BlobHash:       hash,
				Filename:       e.Name(),
				MimeType:       normMime,
				SizeBytes:      sz,
			}
		}

		item, ev, err := w.db.CreateItem(ctx, db.CreateItemInput{
			ChannelID:    ch.ID,
			AuthorKind:   "plugin",
			AuthorName:   "folder-watch",
			ActorID:      "system:watch",
			SourceDevice: "watch",
			Tags:         wc.Tags,
			Attachments:  []db.CreateAttachmentInput{attIn},
		})
		if err != nil {
			finish()
			log.Printf("watch: create item for %s: %v", absPath, err)
			continue
		}

		if err := w.db.RecordWatchedFile(ctx, absPath, mtimeNs, size, blobHash, item.ID); err != nil {
			log.Printf("watch: record %s: %v", absPath, err)
		}

		for _, att := range item.Attachments {
			w.store.EnsureViewSymlink(item.ChannelSlug, att.StorageMode, att.BlobHash, att.LinkedPath, att.Filename, item.CreatedAt)
			if w.media != nil {
				w.media.Enqueue(att.ID)
			}
		}
		finish()
		if w.bus != nil {
			w.bus.Publish(ev)
		}
	}
}

func isIgnoredWatchedFile(name string) bool {
	lower := strings.ToLower(name)
	if strings.HasPrefix(lower, ".") {
		return true
	}
	for _, suf := range []string{".tmp", ".part", ".crdownload", ".download", ".partial"} {
		if strings.HasSuffix(lower, suf) {
			return true
		}
	}
	return false
}
