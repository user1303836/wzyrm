package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/user1303836/wzyrm/internal/api"
	"github.com/user1303836/wzyrm/internal/config"
	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/events"
	"github.com/user1303836/wzyrm/internal/media"
	"github.com/user1303836/wzyrm/internal/model"
	"github.com/user1303836/wzyrm/internal/plugins"
	"github.com/user1303836/wzyrm/internal/storage"
	"github.com/user1303836/wzyrm/internal/unfurl"
)

func TestCLIUnderHubPath(t *testing.T) {
	cfg := config.Default()
	cfg.SetDataDir(t.TempDir())
	cfg.Media.EnableProcessing, cfg.Media.EnableUnfurl = false, false
	cfg.Normalize()
	d, err := db.Open(cfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	store, err := storage.NewManager(cfg)
	if err != nil {
		t.Fatal(err)
	}
	bus := events.NewBus()
	hub := api.NewServer(cfg, d, store, bus, media.NewProcessor(cfg, d, store, bus),
		unfurl.NewWorker(false, d, store, bus), plugins.NewManager(cfg.PluginsDir(), bus), nil)
	srv := httptest.NewServer(http.StripPrefix("/studio", hub.Handler()))
	defer srv.Close()
	client := NewClient(srv.URL+"/studio/", "", "test")
	ctx := t.Context()
	base, err := d.AppendEvent(ctx, "prefs.updated", "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	args := []string{"general", "mixed files"}
	for name, size := range map[string]int64{"empty.txt": 0, "part.bin": 8<<20 + 1} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, nil, 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Truncate(path, size); err != nil {
			t.Fatal(err)
		}
		args = append(args, "--file", path)
	}
	if err := cmdPost(ctx, client, args, false); err != nil {
		t.Fatal(err)
	}
	items, err := fetchAllChannelItems(ctx, client, "general")
	if err != nil || len(items) != 1 || len(items[0].Attachments) != 2 {
		t.Fatalf("items=%v, error=%v", items, err)
	}
	if err := cmdExport(ctx, client, []string{dir, "--channel", "general"}); err != nil {
		t.Fatal(err)
	}
	for _, att := range items[0].Attachments {
		info, err := os.Stat(filepath.Join(dir, "general", "attachments", att.Filename))
		if err != nil || info.Size() != att.SizeBytes {
			t.Fatalf("bad export of %s: %v", att.Filename, err)
		}
	}
	watch, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var got model.Event
	err = client.WatchEvents(watch, "#general", base.Seq, func(raw []byte) {
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Error(err)
		}
		cancel()
	})
	if !got.Replayed || got.Type != "item.created" || got.ItemID != items[0].ID {
		t.Fatalf("watch missed the post: event=%+v, err=%v", got, err)
	}
}

func TestWatchExplicitZeroCursor(t *testing.T) {
	cursor := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cursor <- r.URL.Query().Get("since_seq")
		http.NotFound(w, r)
	}))
	defer srv.Close()
	for _, value := range []string{"", "0", "42"} {
		var args []string
		if value != "" {
			args = []string{"--since", value}
		}
		_ = cmdWatch(t.Context(), NewClient(srv.URL, "", "test"), args)
		select {
		case got := <-cursor:
			if got != value {
				t.Errorf("cursor %q, want %q", got, value)
			}
		default:
			t.Fatal("missing event stream request")
		}
	}
}
