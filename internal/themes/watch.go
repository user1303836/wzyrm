package themes

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/user1303836/wzyrm/internal/model"
)

const (
	defaultWatchPollInterval = 400 * time.Millisecond
	defaultWatchDebounce     = 250 * time.Millisecond
)

type WatcherOptions struct {
	PollInterval time.Duration
	Debounce     time.Duration
}

type cachedFile struct {
	size    int64
	modNano int64
	valid   bool
	theme   model.CustomTheme
}

type Watcher struct {
	store    *Store
	onChange func(ctx context.Context, list []model.CustomTheme)
	poll     time.Duration
	debounce time.Duration

	mu           sync.Mutex
	initialized  bool
	started      bool
	done         chan struct{}
	published    map[string]model.CustomTheme
	pending      map[string]model.CustomTheme
	pendingSince time.Time
	statCache    map[string]cachedFile
}

func NewWatcher(store *Store, onChange func(ctx context.Context, list []model.CustomTheme), opts WatcherOptions) *Watcher {
	poll := opts.PollInterval
	if poll <= 0 {
		poll = defaultWatchPollInterval
	}
	debounce := opts.Debounce
	if debounce < 0 {
		debounce = 0
	} else if opts.Debounce == 0 && opts.PollInterval == 0 {
		debounce = defaultWatchDebounce
	}
	return &Watcher{
		store:     store,
		onChange:  onChange,
		poll:      poll,
		debounce:  debounce,
		published: make(map[string]model.CustomTheme),
		statCache: make(map[string]cachedFile),
	}
}

// RecordPublished synchronizes the watcher baseline after an API-initiated save or delete
// so the filesystem watcher suppresses duplicate themes.updated events.
func (w *Watcher) RecordPublished(list []model.CustomTheme) {
	if w == nil {
		return
	}
	next := make(map[string]model.CustomTheme, len(list))
	for _, th := range list {
		next[th.ID] = th
	}
	w.mu.Lock()
	w.published = next
	w.initialized = true
	w.pending = nil
	w.pendingSince = time.Time{}
	w.statCache = make(map[string]cachedFile)
	w.mu.Unlock()
}

func (w *Watcher) Start(ctx context.Context) {
	if w == nil || w.store == nil {
		return
	}
	w.mu.Lock()
	if w.started {
		w.mu.Unlock()
		return
	}
	w.started = true
	done := make(chan struct{})
	w.done = done
	if !w.initialized {
		if snap, err := w.scanLocked(); err == nil {
			w.published = snap
			w.initialized = true
		}
	}
	w.mu.Unlock()

	go func() {
		defer close(done)
		ticker := time.NewTicker(w.poll)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				w.step(ctx, now)
			}
		}
	}()
}

// Wait blocks until the watcher goroutine has exited after context cancellation.
func (w *Watcher) Wait() {
	if w == nil {
		return
	}
	w.mu.Lock()
	done := w.done
	w.mu.Unlock()
	if done != nil {
		<-done
	}
}

func (w *Watcher) step(ctx context.Context, now time.Time) {
	if ctx.Err() != nil {
		return
	}

	var toPublish []model.CustomTheme

	w.mu.Lock()
	candidate, err := w.scanLocked()
	if err != nil {
		w.mu.Unlock()
		return
	}
	if !w.initialized {
		w.published = candidate
		w.initialized = true
		w.pending = nil
		w.pendingSince = time.Time{}
		w.mu.Unlock()
		return
	}

	if snapshotsEqual(candidate, w.published) {
		w.pending = nil
		w.pendingSince = time.Time{}
		w.mu.Unlock()
		return
	}

	if w.pending == nil || !snapshotsEqual(candidate, w.pending) {
		w.pending = candidate
		w.pendingSince = now
		if w.debounce > 0 {
			w.mu.Unlock()
			return
		}
	}

	if now.Sub(w.pendingSince) >= w.debounce {
		w.published = w.pending
		w.pending = nil
		w.pendingSince = time.Time{}
		toPublish = snapshotToSortedList(w.published)
	}
	w.mu.Unlock()

	if toPublish != nil && w.onChange != nil && ctx.Err() == nil {
		w.onChange(ctx, toPublish)
	}
}

func (w *Watcher) scanLocked() (map[string]model.CustomTheme, error) {
	entries, err := os.ReadDir(w.store.Dir)
	if err != nil {
		if os.IsNotExist(err) {
			w.statCache = make(map[string]cachedFile)
			return make(map[string]model.CustomTheme), nil
		}
		return nil, err
	}

	candidate := make(map[string]model.CustomTheme)
	seen := make(map[string]bool)
	now := time.Now()

	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".css") {
			continue
		}
		slug := strings.TrimSuffix(e.Name(), ".css")
		if !ValidSlug(slug) {
			continue
		}
		seen[slug] = true

		fp := filepath.Join(w.store.Dir, e.Name())
		linfo, lerr := os.Lstat(fp)
		if lerr != nil || !linfo.Mode().IsRegular() {
			delete(w.statCache, slug)
			continue
		}

		modNano := linfo.ModTime().UnixNano()
		if cached, ok := w.statCache[slug]; ok &&
			cached.size == linfo.Size() &&
			cached.modNano == modNano &&
			now.Sub(linfo.ModTime()) >= 2*time.Second {
			if cached.valid {
				candidate[slug] = cached.theme
			} else if prev, had := w.published[slug]; had {
				candidate[slug] = prev
			}
			continue
		}

		raw, info, rerr := readRegularThemeFile(w.store.Dir, slug)
		if rerr != nil {
			w.statCache[slug] = cachedFile{size: linfo.Size(), modNano: modNano, valid: false}
			if prev, had := w.published[slug]; had {
				candidate[slug] = prev
			}
			continue
		}

		val := Validate(slug, string(raw))
		if !val.Valid {
			w.statCache[slug] = cachedFile{size: linfo.Size(), modNano: modNano, valid: false}
			if prev, had := w.published[slug]; had {
				candidate[slug] = prev
			}
			continue
		}

		th := buildThemeMeta(slug, raw, info.ModTime().UTC())
		w.statCache[slug] = cachedFile{size: info.Size(), modNano: info.ModTime().UnixNano(), valid: true, theme: th}
		candidate[slug] = th
	}

	for slug := range w.statCache {
		if !seen[slug] {
			delete(w.statCache, slug)
		}
	}
	return candidate, nil
}

func snapshotsEqual(a, b map[string]model.CustomTheme) bool {
	if len(a) != len(b) {
		return false
	}
	for k, va := range a {
		vb, ok := b[k]
		if !ok || va.Revision != vb.Revision {
			return false
		}
	}
	return true
}

func snapshotToSortedList(m map[string]model.CustomTheme) []model.CustomTheme {
	out := make([]model.CustomTheme, 0, len(m))
	for _, th := range m {
		out = append(out, th)
	}
	sortThemes(out)
	return out
}
