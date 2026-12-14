package xdl

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/user1303836/wzyrm/internal/db"
)

func TestYtdlpInfoJSONEnrichesAndPreservesLongerText(t *testing.T) {
	ctx := context.Background()
	w, database, _, bus := newTestWorkerEnv(t)
	sub := bus.Subscribe(nil, 32)
	defer bus.Unsubscribe(sub)

	w.ytdlpPath = "/mock/yt-dlp"

	ml := ExtractMediaURLs("https://www.youtube.com/watch?v=dQw4w9WgXcQ")[0]
	args := w.buildYtdlpArgs(ml, "/tmp/out", 500*1024*1024)
	if !slices.Contains(args, "--write-info-json") {
		t.Fatalf("expected --write-info-json in yt-dlp args: %v", args)
	}

	ch, err := database.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}

	// Case 1: Empty link_embed gets enriched with full info.json description, indexed in FTS5, and broadcasts item.updated.
	item1, _, err := database.CreateItem(ctx, db.CreateItemInput{
		ChannelID: ch.ID,
		Body:      "https://www.youtube.com/watch?v=abc123XYZ00",
	})
	if err != nil {
		t.Fatal(err)
	}

	fullDesc := "Full tutorial prompt and shader breakdown:\nStep 1: Set up instanced geometry.\nStep 2: Unique token YTLDP_SHADER_TOKEN_777."
	w.runYtdlp = func(ctx context.Context, bin, mediaURL, outDir string) error {
		infoBytes, _ := json.Marshal(map[string]any{
			"fulltitle":   "Procedural Shaders in Three.js",
			"description": fullDesc,
			"uploader":    "Shader Studio",
			"uploader_id": "@shaderstudio",
		})
		if err := os.WriteFile(filepath.Join(outDir, "abc123XYZ00_1.info.json"), infoBytes, 0o644); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(outDir, "abc123XYZ00_1.mp4"), []byte("fake-mp4-data"), 0o644)
	}

	w.ProcessItem(ctx, item1.ID)

	reloaded1, err := database.GetItem(ctx, item1.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(reloaded1.Links) != 1 || reloaded1.Links[0].ArticleText != fullDesc || reloaded1.Links[0].Title != "Procedural Shaders in Three.js" {
		t.Fatalf("expected link embed enriched from info.json, got %+v", reloaded1.Links)
	}
	hits, err := database.Search(ctx, db.ParseSearchQuery("YTLDP_SHADER_TOKEN_777"))
	if err != nil || len(hits) != 1 || hits[0].ID != item1.ID {
		t.Fatalf("expected FTS5 hit from info.json description, got %d err=%v", len(hits), err)
	}

	sawUpdated := false
	deadline := time.After(50 * time.Millisecond)
drain:
	for {
		select {
		case ev := <-sub.C:
			if ev.ItemID == item1.ID && ev.Type == "item.updated" {
				sawUpdated = true
			}
		case <-deadline:
			break drain
		}
	}
	if !sawUpdated {
		t.Fatalf("expected item.updated WS event after info.json enrichment")
	}

	// Case 2: Existing longer article_text (e.g. from fxtwitter Note Tweet) MUST NOT be overwritten by shorter info.json text.
	item2, _, err := database.CreateItem(ctx, db.CreateItemInput{
		ChannelID: ch.ID,
		Body:      "https://soundcloud.com/artist/deep-mix",
	})
	if err != nil {
		t.Fatal(err)
	}
	richerExisting := strings.Repeat("Much longer previously saved liner notes with full tracklist and timestamps. ", 10)
	if _, err := database.UpdateLinkEmbedWithArticle(ctx, item2.Links[0].ID, item2.Links[0].URL, "soundcloud.com", "Deep Mix", "Liner notes", "", "", richerExisting, richerExisting, "ready"); err != nil {
		t.Fatal(err)
	}

	w.runYtdlp = func(ctx context.Context, bin, mediaURL, outDir string) error {
		infoBytes, _ := json.Marshal(map[string]any{
			"fulltitle":   "Short",
			"description": "Short caption",
			"uploader":    "Artist",
		})
		_ = os.WriteFile(filepath.Join(outDir, "deep-mix_1.info.json"), infoBytes, 0o644)
		return os.WriteFile(filepath.Join(outDir, "deep-mix_1.mp3"), []byte("ID3mp3bytes"), 0o644)
	}
	w.ProcessItem(ctx, item2.ID)

	reloaded2, _ := database.GetItem(ctx, item2.ID)
	if reloaded2.Links[0].ArticleText != richerExisting {
		t.Fatalf("shorter info.json overwrote richer existing article_text: got %q", reloaded2.Links[0].ArticleText)
	}
}
