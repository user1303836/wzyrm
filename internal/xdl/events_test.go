package xdl

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/model"
	"github.com/user1303836/wzyrm/internal/storage"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func processPost(t *testing.T, w *Worker, body, status string) (*model.Item, string) {
	t.Helper()
	ctx := context.Background()
	ch, err := w.db.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}
	item, _, err := w.db.CreateItem(ctx, db.CreateItemInput{ChannelID: ch.ID, Body: body})
	if err != nil {
		t.Fatal(err)
	}
	link, ok := ParseMediaURL(body)
	if !ok {
		t.Fatalf("unrecognized post %q", body)
	}
	sub := w.bus.Subscribe(nil, 64)
	w.ProcessItem(ctx, item.ID)
	w.bus.Unsubscribe(sub)

	var progress []string
	var msg string
	for ev := range sub.C {
		if ev.Type == "xdl.missing_tool" && status != "failed" {
			t.Errorf("unexpected install prompt for %s", body)
		}
		if ev.Type != "xdl.started" && ev.Type != "xdl.finished" {
			continue
		}
		progress = append(progress, ev.Type)
		p, _ := ev.Payload.(map[string]any)
		if ev.Seq != 0 || ev.ChannelID != ch.ID || ev.ItemID != item.ID || p["item_id"] != item.ID || p["platform"] != link.Platform ||
			p["platform_label"] != platformByID[link.Platform].Label || p["url"] != link.CanonicalURL {
			t.Fatalf("unexpected progress event: %+v", ev)
		}
		if ev.Type == "xdl.finished" {
			msg, _ = p["error"].(string)
			if p["status"] != status || (status == "failed" && msg == "") || (status != "failed" && p["error"] != nil) {
				t.Errorf("want %s, got xdl.finished %+v", status, p)
			}
		}
	}
	if !slices.Equal(progress, []string{"xdl.started", "xdl.finished"}) {
		t.Fatalf("expected one start and matching finish, got %v", progress)
	}
	updated, err := w.db.GetItem(ctx, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	return updated, msg
}

const (
	xPost      = "https://x.com/alice/status/1900000000000000001"
	bskyPost   = "https://bsky.app/profile/alice.bsky.social/post/3kxy12345"
	redditPost = "https://www.reddit.com/r/music/comments/1abcde/test/"
)

func TestTextOnlyPostEvents(t *testing.T) {
	note := strings.Repeat("This is the full Note Tweet. ", 50) + "End of note."
	for _, tt := range []struct {
		name, url, response, wantText string
	}{
		{"tweet", xPost, `{"code":200,"tweet":{"id":"1900000000000000001","text":"Hello"}}`, "Hello"},
		{"note", strings.Replace(xPost, "x.com", "twitter.com", 1), `{"tweet":{"text":"Start","raw_text":{"text":"` + note + `"},"media":{"all":[]}}}`, note},
		{"article", xPost, `{"tweet":{"article":{"title":"Title","content":{"blocks":[{"text":"First"},{"text":"Last"}]},"media_entities":[]}}}`, "Title\n\nFirst\n\nLast"},
		{"quote", xPost, `{"tweet":{"text":"Comment","quote":{"text":"Original","media":{"photos":[],"videos":[]}}}}`, "Comment\n\nQuoted:\nOriginal"},
		{"bluesky", bskyPost, `{"thread":{"post":{"record":{"text":"Hello"}}}}`, ""},
		{"Bluesky link preview", bskyPost, `{"thread":{"post":{"record":{"text":"Read this"},"embed":{"$type":"app.bsky.embed.external#view","external":{"uri":"https://example.org/article","thumb":"https://cdn.test/preview.jpg"}}}}}`, ""},
		{"Bluesky quote", bskyPost, `{"thread":{"post":{"record":{"text":"Comment"},"embed":{"$type":"app.bsky.embed.record#view","record":{"value":{"text":"Original"},"embeds":[]}}}}}`, ""},
		{"reddit", redditPost, `[{"data":{"children":[{"data":{"is_self":true,"selftext":"Hello","media":null,"is_video":false}}]}}]`, ""},
		{"Reddit link preview", redditPost, `[{"data":{"children":[{"data":{"post_hint":"link","url":"https://example.org/article","thumbnail":"https://cdn.test/preview.jpg"}}]}}]`, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w, _, _, _ := newTestWorkerEnv(t)
			calls := 0
			w.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				calls++
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(tt.response))}, nil
			})
			w.ytdlpPath = "/mock/yt-dlp"
			w.runYtdlp = func(context.Context, string, string, string) error {
				t.Error("unexpected yt-dlp invocation for text-only post")
				return errors.New("ERROR: No video could be found in this tweet")
			}
			item, _ := processPost(t, w, tt.url, "skipped")
			if calls != 1 || len(item.Attachments) != 0 {
				t.Errorf("got %d HTTP requests, %d attachments, want one lookup and no attachments", calls, len(item.Attachments))
			}
			if tt.wantText != "" && (len(item.Links) != 1 || item.Links[0].Status != "ready" || item.Links[0].ArticleText != tt.wantText) {
				t.Errorf("missing full post text: %+v", item.Links)
			}
		})
	}
}

func TestPostLookupFailuresRemainRetryable(t *testing.T) {
	for _, tt := range []struct {
		name, url  string
		code       int
		body, want string
	}{
		{"rate limited", xPost, 429, "", "429"},
		{"server error", xPost, 503, "", "503"},
		{"api error", xPost, 200, `{"code":403,"tweet":{"text":"unavailable"}}`, "403"},
		{"wrong tweet", xPost, 200, `{"tweet":{"id":"10000","text":"unrelated"}}`, "ID"},
		{"missing tweet", xPost, 200, `{"tweet":null}`, "empty"},
		{"empty tweet", xPost, 200, `{"tweet":{}}`, "empty"},
		{"malformed", xPost, 200, `{"tweet":`, "JSON"},
		{"timeout", xPost, 0, "", "deadline exceeded"},
		{"blocked Bluesky post", bskyPost, 200, `{"thread":{"blocked":true}}`, "empty"},
		{"Bluesky outage", bskyPost, 502, "", "502"},
		{"Bluesky rate limit", bskyPost, 429, "", "429"},
		{"empty Reddit listing", redditPost, 200, `[]`, "empty"},
		{"Reddit rate limit", redditPost, 429, "", "429"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w, _, _, _ := newTestWorkerEnv(t)
			w.client.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
				if tt.code == 0 {
					return nil, context.DeadlineExceeded
				}
				return &http.Response{StatusCode: tt.code, Body: io.NopCloser(strings.NewReader(tt.body))}, nil
			})
			w.ytdlpPath = "/mock/yt-dlp"
			w.runYtdlp = func(context.Context, string, string, string) error {
				if tt.code == 429 && tt.url != xPost {
					t.Error("yt-dlp would retry a rate-limited service")
				}
				return errors.New("No video could be found in this tweet")
			}
			item, msg := processPost(t, w, tt.url, "failed")
			if len(item.Attachments) != 0 || !strings.Contains(msg, tt.want) {
				t.Errorf("expected no attachments and error containing %q, got %d and %q", tt.want, len(item.Attachments), msg)
			}
		})
	}
}

func TestBlockedPostMediaRemainsRetryable(t *testing.T) {
	w, _, _, _ := newTestWorkerEnv(t)
	w.ytdlpPath = "/mock/yt-dlp"
	w.runYtdlp = func(context.Context, string, string, string) error {
		t.Fatal("photo-only tweet invoked yt-dlp")
		return nil
	}
	transport := &http.Transport{DialContext: safeDialContext}
	defer transport.CloseIdleConnections()
	w.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Hostname() == "api.fxtwitter.com" {
			body := `{"tweet":{"media":{"photos":[{"url":"http://[::1]/photo.jpg"}]}}}`
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
		}
		return transport.RoundTrip(r)
	})
	item, msg := processPost(t, w, xPost, "failed")
	if len(item.Attachments) != 0 || !strings.Contains(msg, "blocked private/internal address") {
		t.Fatalf("expected blocked media, got %d attachments and error %q", len(item.Attachments), msg)
	}
}

func TestRetryMediaAlongsideTextPost(t *testing.T) {
	ctx := context.Background()
	w, database, _, bus := newTestWorkerEnv(t)
	ch, err := database.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}
	item, _, err := database.CreateItem(ctx, db.CreateItemInput{ChannelID: ch.ID, Body: xPost + "\n" + bskyPost})
	if err != nil {
		t.Fatal(err)
	}
	w.ytdlpPath = "/mock/yt-dlp"
	w.runYtdlp = func(_ context.Context, _, target, dir string) error {
		if target != xPost {
			t.Fatalf("unexpected yt-dlp target %s", target)
		}
		return os.WriteFile(filepath.Join(dir, "clip.mp4"), []byte("clip"), 0o644)
	}
	photoStatus := http.StatusServiceUnavailable
	w.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		code := http.StatusOK
		var body string
		switch r.URL.Hostname() {
		case "api.fxtwitter.com":
			body = `{"tweet":{"media":{"videos":[{"url":"https://cdn.test/clip.mp4"}],"photos":[{"url":"https://cdn.test/photo.jpg"}]}}}`
		case "public.api.bsky.app":
			body = `{"thread":{"post":{"record":{"text":"Hello"}}}}`
		case "cdn.test":
			if r.URL.Path != "/photo.jpg" {
				t.Fatalf("unexpected fallback for a saved video: %s", r.URL)
			}
			code, body = photoStatus, "photo"
		default:
			t.Fatalf("unexpected URL %s", r.URL)
		}
		return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	for _, want := range []string{"failed", "ok", "skipped"} {
		sub := bus.Subscribe(nil, 32)
		w.ProcessItem(ctx, item.ID)
		bus.Unsubscribe(sub)
		var got []string
		for ev := range sub.C {
			if ev.Type == "xdl.finished" {
				p := ev.Payload.(map[string]any)
				got = append(got, p["url"].(string)+" "+p["status"].(string))
			}
		}
		if !slices.Equal(got, []string{xPost + " " + want, bskyPost + " skipped"}) {
			t.Fatalf("expected X status %s and skipped Bluesky, got %v", want, got)
		}
		photoStatus = http.StatusOK
	}
	updated, err := database.GetItem(ctx, item.ID)
	if err != nil || len(updated.Attachments) != 2 {
		t.Fatalf("expected one video and one photo after retries, got %+v, err=%v", updated, err)
	}
}

func TestPostMediaEvents(t *testing.T) {
	const video = `{"tweet":{"media":{"videos":[{"url":"https://cdn.test/clip.mp4"}]}}}`
	const photo = `{"tweet":{"media":{"photos":[{"url":"https://cdn.test/photo.jpg"}]}}}`
	const bskyVideo = `{"thread":{"post":{"embed":{"$type":"app.bsky.embed.video#view","playlist":"https://cdn.test/watch.m3u8"}}}}`
	const redditVideo = `[{"data":{"children":[{"data":{"is_video":true,"media":{"reddit_video":{}}}}]}}]`
	for _, tt := range []struct {
		name, url, post, tool, status, kinds string
		cdnStatus                            int
	}{
		{"photo fails", xPost, photo, "", "failed", "", 503},
		{"video fails", xPost, video, "error", "failed", "", 403},
		{"video succeeds", xPost, video, "video", "ok", "video", 0},
		{"video falls back", xPost, video, "error", "ok", "video", 200},
		{"video without tool", xPost, video, "missing", "ok", "video", 200},
		{"playlist needs tool", xPost, `{"tweet":{"media":{"videos":[{"url":"https://cdn.test/live.m3u8?token=abc"}]}}}`, "missing", "failed", "", 0},
		{"quoted photo", xPost, `{"tweet":{"text":"Comment","quote":{"media":{"all":[{"type":"photo","url":"https://cdn.test/photo.jpg"}]}}}}`, "", "ok", "image", 200},
		{"quoted gif", xPost, `{"tweet":{"quote":{"media":{"all":[{"type":"gif","url":"https://cdn.test/loop.mp4"}]}}}}`, "video", "ok", "video", 0},
		{"article photo", xPost, `{"tweet":{"article":{"title":"Title","media_entities":[{"media_info":{"original_img_url":"https://cdn.test/inline.jpg"}}]}}}`, "", "ok", "image", 200},
		{"partial failure", xPost, `{"tweet":{"media":{"all":[{"type":"video","url":"https://cdn.test/clip.mp4"},{"type":"photo","url":"https://cdn.test/photo.jpg"}]}}}`, "video", "failed", "video", 502},
		{"external video needs tool", xPost, `{"tweet":{"media":{"external":{"type":"video","url":"https://example.com/watch"}}}}`, "missing", "failed", "", 0},
		{"invalid photo", xPost, `{"tweet":{"media":{"photos":[{"url":":bad"}]}}}`, "", "failed", "", 0},
		{"Bluesky video needs tool", bskyPost, bskyVideo, "missing", "failed", "", 0},
		{"Bluesky missing video file", bskyPost, bskyVideo, "empty", "failed", "", 0},
		{"Bluesky video", bskyPost, bskyVideo, "video", "ok", "video", 0},
		{"Bluesky embedded YouTube", bskyPost, `{"thread":{"post":{"embed":{"external":{"uri":"https://youtu.be/abc12345678"}}}}}`, "video", "ok", "video", 0},
		{"Bluesky photo and quoted video", bskyPost, `{"thread":{"post":{"embed":{"media":{"images":[{"fullsize":"https://cdn.test/photo.jpg"}]},"record":{"record":{"embeds":[{"playlist":"https://cdn.test/watch.m3u8"}]}}}}}}`, "missing", "failed", "image", 200},
		{"Reddit video needs tool", redditPost, redditVideo, "missing", "failed", "", 0},
		{"Reddit video fails", redditPost, redditVideo, "error", "failed", "", 0},
		{"Reddit photo", redditPost, `[{"data":{"children":[{"data":{"post_hint":"image","url":"https://cdn.test/photo.jpg"}}]}}]`, "", "ok", "image", 200},
		{"Reddit inline photo", redditPost, `[{"data":{"children":[{"data":{"is_self":true,"media_metadata":{"abc":{"s":{"u":"https://cdn.test/inline.jpg"}}}}}]}}]`, "", "ok", "image", 200},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w, _, _, _ := newTestWorkerEnv(t)
			var requests, runs int
			w.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				requests++
				if requests == 1 {
					return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(tt.post))}, nil
				}
				if tt.cdnStatus == 0 || r.URL.Host != "cdn.test" {
					t.Fatalf("unexpected download %s", r.URL)
				}
				return &http.Response{StatusCode: tt.cdnStatus, Body: io.NopCloser(strings.NewReader(r.URL.Path))}, nil
			})
			if tt.tool == "missing" {
				w.cfg.Media.YtdlpPath = filepath.Join(t.TempDir(), "missing")
			} else {
				w.ytdlpPath = "/mock/yt-dlp"
			}
			w.runYtdlp = func(_ context.Context, _, mediaURL, dir string) error {
				runs++
				if link, _ := ParseMediaURL(tt.url); mediaURL != link.CanonicalURL {
					t.Errorf("unexpected yt-dlp target %q", mediaURL)
				}
				if tt.tool == "video" {
					return os.WriteFile(filepath.Join(dir, "clip.mp4"), []byte("video"), 0o644)
				}
				if tt.tool == "empty" {
					return nil
				}
				return errors.New("No video could be found in this tweet")
			}
			item, _ := processPost(t, w, tt.url, tt.status)
			var kinds []string
			for _, a := range item.Attachments {
				kinds = append(kinds, a.Kind)
			}
			if strings.Join(kinds, ",") != tt.kinds {
				t.Errorf("attachments = %v, want %q", kinds, tt.kinds)
			}
			wantRequests, wantRuns := 1, 0
			if tt.cdnStatus != 0 {
				wantRequests++
			}
			if tt.tool != "" && tt.tool != "missing" {
				wantRuns++
			}
			if requests != wantRequests || runs != wantRuns {
				t.Errorf("got %d HTTP requests and %d yt-dlp runs, want %d and %d", requests, runs, wantRequests, wantRuns)
			}
		})
	}
}

type fullStorage struct{ storage.BlobStore }

func (fullStorage) PutFromFile(context.Context, string, bool) (string, int64, string, error) {
	return "", 0, "", errors.New("disk full")
}

func TestDownloaderOutputFailureCanBeRetried(t *testing.T) {
	for _, mode := range []string{"oversize", "database", "partial", "storage"} {
		t.Run(mode, func(t *testing.T) {
			w, d, _, _ := newTestWorkerEnv(t)
			w.ytdlpPath = "/fake/yt-dlp"
			w.maxDownloadBytes = 8
			w.runYtdlp = func(_ context.Context, _, _, dir string) error {
				if mode == "partial" {
					if err := os.WriteFile(filepath.Join(dir, "a.mp3"), []byte("good"), 0600); err != nil {
						return err
					}
				}
				return os.WriteFile(filepath.Join(dir, "b.mp3"), []byte("ninebytes"), 0600)
			}
			var conn *sql.DB
			original := w.store.Store
			switch mode {
			case "storage":
				w.maxDownloadBytes = 32
				w.store.Store = fullStorage{original}
			case "database":
				w.maxDownloadBytes = 32
				var err error
				conn, err = sql.Open("sqlite", w.cfg.DBPath())
				if err != nil {
					t.Fatal(err)
				}
				defer conn.Close()
				if _, err := conn.Exec("CREATE TRIGGER reject BEFORE INSERT ON attachments BEGIN SELECT RAISE(ABORT, 'no space'); END"); err != nil {
					t.Fatal(err)
				}
			}
			item, _ := processPost(t, w, "https://soundcloud.com/artist/broken-track", "failed")
			want := 0
			if mode == "partial" {
				want = 1
			}
			if len(item.Attachments) != want {
				t.Fatal("unexpected successful file count", len(item.Attachments))
			}
			w.store.Store = original
			if conn != nil {
				if _, err := conn.Exec("DROP TRIGGER reject"); err != nil {
					t.Fatal(err)
				}
			}
			w.maxDownloadBytes = 32
			w.ProcessItem(t.Context(), item.ID)
			item, err := d.GetItem(t.Context(), item.ID)
			if err != nil || len(item.Attachments) != want+1 {
				t.Fatal("retry failed or duplicated a successful attachment", err)
			}
		})
	}
}

func TestXdlProgressWSEventsStartedAndFinished(t *testing.T) {
	w, _, _, _ := newTestWorkerEnv(t)
	w.ytdlpPath = "/fake/yt-dlp"
	w.runYtdlp = func(_ context.Context, _, _, outDir string) error {
		return os.WriteFile(filepath.Join(outDir, "demo-mix.mp3"), []byte("ID3fakeaudio"), 0o644)
	}
	processPost(t, w, "https://soundcloud.com/artist/demo-mix", "ok")

	w.runYtdlp = func(context.Context, string, string, string) error {
		return errors.New("HTTP Error 403: Forbidden")
	}
	processPost(t, w, "https://soundcloud.com/artist/broken-track", "failed")

	w.runYtdlp = func(context.Context, string, string, string) error { return nil }
	processPost(t, w, "https://soundcloud.com/artist/empty-track", "skipped")
}
