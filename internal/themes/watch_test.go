package themes

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/user1303836/wzyrm/internal/model"
)

func waitEvent(t *testing.T, ch <-chan []model.CustomTheme, timeout time.Duration) []model.CustomTheme {
	t.Helper()
	select {
	case ev := <-ch:
		return ev
	case <-time.After(timeout):
		t.Fatalf("timed out waiting for themes watcher event")
		return nil
	}
}

func assertNoEvent(t *testing.T, ch <-chan []model.CustomTheme, wait time.Duration) {
	t.Helper()
	select {
	case ev := <-ch:
		t.Fatalf("unexpected themes watcher event: %+v", ev)
	case <-time.After(wait):
	}
}

func TestWatcherCreateModifyRenameDeleteAndDebounce(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "themes")
	st := NewStore(dir)

	events := make(chan []model.CustomTheme, 16)
	w := NewWatcher(st, func(_ context.Context, list []model.CustomTheme) {
		events <- list
	}, WatcherOptions{
		PollInterval: 20 * time.Millisecond,
		Debounce:     60 * time.Millisecond,
	})

	ctx, cancel := context.WithCancel(t.Context())
	defer func() {
		cancel()
		w.Wait()
	}()
	w.Start(ctx)

	// Directory does not exist yet -> no initial spurious event.
	assertNoEvent(t, events, 100*time.Millisecond)

	// 1. Create theme externally.
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	v1CSS := "/* @wzyrm-theme\nname: Editorial\nappearance: light\nswatches: #fff, #111\n*/\n:root { --accent: #111; }\n"
	if err := os.WriteFile(filepath.Join(dir, "editorial.css"), []byte(v1CSS), 0o644); err != nil {
		t.Fatal(err)
	}
	ev := waitEvent(t, events, 2*time.Second)
	if len(ev) != 1 || ev[0].ID != "editorial" || ev[0].Revision != ContentRevision([]byte(v1CSS)) {
		t.Fatalf("create event mismatch: %+v", ev)
	}

	// 2. Intermediate broken editor saves (unclosed brace, remote @import, empty truncate) must NOT publish.
	for _, broken := range []string{
		"",
		":root { --accent: #222;",
		`@import "https://evil.example/x.css"; :root { --accent: #222; }`,
	} {
		if err := os.WriteFile(filepath.Join(dir, "editorial.css"), []byte(broken), 0o644); err != nil {
			t.Fatal(err)
		}
		assertNoEvent(t, events, 140*time.Millisecond)
	}

	// 3. Rapid burst of valid writes should coalesce via debounce into a single final event.
	var finalCSS string
	for i := 0; i < 4; i++ {
		finalCSS = "/* @wzyrm-theme\nname: Editorial\nappearance: dark\nswatches: #000, #fff\n*/\n:root { --accent: #" + string(rune('1'+i)) + "23456; }\n"
		if err := os.WriteFile(filepath.Join(dir, "editorial.css"), []byte(finalCSS), 0o644); err != nil {
			t.Fatal(err)
		}
		time.Sleep(15 * time.Millisecond)
	}
	ev = waitEvent(t, events, 2*time.Second)
	if len(ev) != 1 || ev[0].Appearance != "dark" || ev[0].Revision != ContentRevision([]byte(finalCSS)) {
		t.Fatalf("debounced modify event mismatch: %+v", ev)
	}
	assertNoEvent(t, events, 120*time.Millisecond)

	// 4. Atomic rename (new temp file -> rename over slug, and rename slug -> new-slug).
	tmpFile := filepath.Join(dir, ".editorial.tmp")
	v3CSS := ":root { --accent: #abcdef; }\n"
	if err := os.WriteFile(tmpFile, []byte(v3CSS), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmpFile, filepath.Join(dir, "editorial-v2.css")); err != nil {
		t.Fatal(err)
	}
	ev = waitEvent(t, events, 2*time.Second)
	if len(ev) != 2 {
		t.Fatalf("expected 2 themes after atomic rename create, got %+v", ev)
	}

	// 5. Delete theme.
	if err := os.Remove(filepath.Join(dir, "editorial.css")); err != nil {
		t.Fatal(err)
	}
	ev = waitEvent(t, events, 2*time.Second)
	if len(ev) != 1 || ev[0].ID != "editorial-v2" {
		t.Fatalf("expected only editorial-v2 after delete, got %+v", ev)
	}
}

func TestWatcherSuppressesAPIDuplicatesAndStopsCleanly(t *testing.T) {
	dir := t.TempDir()
	st := NewStore(dir)

	var mu sync.Mutex
	var count int
	events := make(chan []model.CustomTheme, 8)
	w := NewWatcher(st, func(_ context.Context, list []model.CustomTheme) {
		mu.Lock()
		count++
		mu.Unlock()
		events <- list
	}, WatcherOptions{
		PollInterval: 15 * time.Millisecond,
		Debounce:     30 * time.Millisecond,
	})

	ctx, cancel := context.WithCancel(t.Context())
	w.Start(ctx)

	// Simulate API save + RecordPublished: watcher must NOT emit duplicate event.
	css := ":root { --accent: #205ea6; }\n"
	if _, err := st.Save("api-theme", css); err != nil {
		t.Fatal(err)
	}
	all, err := st.List()
	if err != nil {
		t.Fatal(err)
	}
	w.RecordPublished(all)
	assertNoEvent(t, events, 140*time.Millisecond)

	// Simulate API delete + RecordPublished: watcher must NOT emit duplicate event.
	if err := st.Delete("api-theme"); err != nil {
		t.Fatal(err)
	}
	all, err = st.List()
	if err != nil {
		t.Fatal(err)
	}
	w.RecordPublished(all)
	assertNoEvent(t, events, 140*time.Millisecond)

	mu.Lock()
	gotCount := count
	mu.Unlock()
	if gotCount != 0 {
		t.Fatalf("expected 0 watcher events for API-recorded mutations, got %d", gotCount)
	}

	cancel()
	done := make(chan struct{})
	go func() {
		w.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("watcher did not exit cleanly after context cancellation")
	}
}
