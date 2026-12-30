package xdl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/model"
)

type linkCase struct{ raw, platform, id, canonical string }

func checkSourceURLs(t *testing.T, cases []linkCase, invalid []string) {
	t.Helper()
	for _, tc := range cases {
		link, ok := ParseMediaURL(tc.raw)
		if !ok || link.Platform != tc.platform || link.ItemID != tc.id || link.OriginalURL != tc.raw || link.CanonicalURL != tc.canonical {
			t.Errorf("%s: got %+v (%v), expected %+v", tc.raw, link, ok, tc)
		}
		if got := captureLinks(tc.raw+" "+tc.canonical, true); len(got) != 1 || got[0].Platform != tc.platform {
			t.Errorf("duplicate or direct takeover: %+v", got)
		}
	}
	for _, raw := range invalid {
		if l, ok := ParseMediaURL(raw); ok {
			t.Errorf("%q matched %+v", raw, l)
		}
	}
}

func TestPrioritySourceURLs(t *testing.T) {
	checkSourceURLs(t, []linkCase{
		{"https://kick.com/creator?clip=clip_a12&foo=b", "kick", "clip_a12", "https://kick.com/creator/clips/clip_a12"},
		{"https://kick.com/creator/videos/0123-456a?x=y", "kick", "0123-456a", "https://kick.com/creator/videos/0123-456a"},
		{"https://arxiv.org/pdf/1706.03762v2.pdf?download=1", "arxiv", "1706.03762v2", "https://arxiv.org/abs/1706.03762v2"},
		{"https://arxiv.org/abs/hep-th/9901001", "arxiv", "hep-th/9901001", "https://arxiv.org/abs/hep-th/9901001"},
		{"https://cdn.discordapp.com/attachments/1/2/a%20b.wav?ex=83&hm=x%2Fy", "discord", "2", "https://cdn.discordapp.com/attachments/1/2/a%20b.wav?ex=83&hm=x%2Fy"},
		{"https://media.discordapp.net/attachments/3/4/demo.png?width=3", "discord", "4", "https://media.discordapp.net/attachments/3/4/demo.png?width=3"},
		{"https://imgur.com/gallery/a-new-work-X6aKb", "imgur", "X6aKb", "https://imgur.com/gallery/X6aKb"},
		{"https://i.imgur.com/jxBXAMC.gifv", "imgur", "jxBXAMC", "https://i.imgur.com/jxBXAMC.mp4"},
		{"https://archive.org/details/Studio.10/page/n1", "internet_archive", "Studio.10", "https://archive.org/details/Studio.10"},
		{"https://streamable.com/e/abc23?t=2", "streamable", "abc23", "https://streamable.com/abc23"},
		{"https://freesound.org/people/Mix/sounds/34/?x=y", "freesound", "34", "https://freesound.org/people/Mix/sounds/34/"},
		{"https://podcasts.apple.com/gb/podcast/episode/id12?i=33&uo=5", "apple_podcasts", "33", "https://podcasts.apple.com/podcast/id12?i=33"},
	}, []string{"https://user@arxiv.org/pdf/1706.03762", "https://arxiv.org/abs/171.1", "https://arxiv.org/abs/1706.03762v0", "https://kick.com/person", "https://cdn.discordapp.com/icons/123/4.png", "https://evilcdn.discordapp.com/attachments/1/2/x.wav", "https://imgur.com/gallery", "https://imgur.com/search", "https://archive.org/details/..", "https://podcasts.apple.com/gb/podcast/id12", "https://freesound.org/search", "https://streamable.com/login"})
}

func assertFiles(t *testing.T, item *model.Item, names ...string) {
	t.Helper()
	if len(item.Attachments) != len(names) {
		t.Fatalf("expected %v, got %+v", names, item.Attachments)
	}
	for i, name := range names {
		if item.Attachments[i].Filename != name || item.Attachments[i].BlobHash == "" {
			t.Errorf("file %d: wanted %s, got %+v", i, name, item.Attachments[i])
		}
	}
}

func assertPost(t *testing.T, item *model.Item, title string, contains ...string) {
	t.Helper()
	if len(item.Links) != 1 || item.Links[0].Status != "ready" || item.Links[0].Title != title {
		t.Fatalf("expected saved %s: %+v", title, item.Links)
	}
	l := item.Links[0]
	for _, part := range contains {
		if !strings.Contains(l.Description+"\n"+l.ArticleText, part) {
			t.Errorf("missing %q from %+v", part, l)
		}
	}
}

func TestArxivVersionAndAttribution(t *testing.T) {
	w := fixtureWorker(t, func(rw http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/query":
			if r.URL.Query().Get("id_list") != "1706.03762" {
				t.Error("wrong arXiv query")
			}
			serveBytes(rw, "application/atom+xml", `<feed xmlns="http://www.w3.org/2005/Atom"><entry><id>http://arxiv.org/abs/1706.03762v2</id><title>Paper
     title</title><author><name>Alice</name></author><author><name>Bob</name></author><summary>One &amp; two.
   Three.</summary><category term="cs.AI"/><category term="cs.LG"/></entry></feed>`)
		case "/pdf/1706.03762v2.pdf":
			http.NotFound(rw, r)
		case "/pdf/1706.03762v2":
			serveBytes(rw, "application/pdf", samplePDF)
		default:
			t.Error(r.URL)
		}
	})
	p := capturePost(t, w, "https://arxiv.org/pdf/1706.03762.pdf")
	assertFiles(t, p, "1706.03762v2.pdf")
	assertPost(t, p, "Paper title", "Alice, Bob", "cs.AI, cs.LG", "One & two. Three.", "1706.03762v2")
	if ev, err := w.db.FinishUnfurl(t.Context(), model.LinkEmbed{ID: p.Links[0].ID, Title: "stale"}); err != nil || ev != nil {
		t.Errorf("late unfurl won: %v %v", ev, err)
	}
}

func TestSignedDiscordOnlyOnce(t *testing.T) {
	var requests atomic.Int32
	w := fixtureWorker(t, func(rw http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.RawQuery != "ex=abcd&is=dce&hm=a%2Fb" || r.Method != "GET" {
			t.Errorf("changed signature or issued probe: %s %s", r.Method, r.URL)
		}
		serveBytes(rw, "audio/wav", sampleWAV)
	})
	raw := "https://cdn.discordapp.com/attachments/234/456/Soft%20Loop.wav?ex=abcd&is=dce&hm=a%2Fb"
	assertFiles(t, capturePost(t, w, raw+" "+strings.Replace(raw, "cdn.discordapp.com", "media.discordapp.net", 1)), "Soft Loop.wav")
	if _, _, err := w.db.UpdateUserPrefs(t.Context(), map[string]any{PrefKeyMediaPlatforms: map[string]bool{"discord": false}}, "test"); err != nil {
		t.Fatal(err)
	}
	assertFiles(t, capturePost(t, w, raw))
	if requests.Load() != 1 {
		t.Fatalf("%d fetches", requests.Load())
	}
}

func TestImgurOrderedMediaAndFallback(t *testing.T) {
	w := fixtureWorker(t, func(rw http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/a/abc12":
			data, _ := json.Marshal(`{"id":"abc12","title":"Artist's book","account":{"username":"aria"},"media":[{"url":"https://i.imgur.com/b.jpg"},{"url":"https://i.imgur.com/a.png"},{"url":"https://i.imgur.com/b.jpg"},{"url":"https://i.imgur.com/c.mp4"}]}`)
			serveBytes(rw, "text/html", "<script>window.postDataJSON="+strings.ReplaceAll(string(data), "'", "\\'")+";</script>")
		case "/gallery/efg34":
			serveBytes(rw, "text/html", "<title>Prints</title>")
		case "/ajaxalbums/getimages/efg34/hit.json":
			serveBytes(rw, "application/json", `{"data":{"images":[{"hash":"abcde","ext":".gif"}]}}`)
		case "/abcde.gif":
			serveBytes(rw, "image/gif", "GIF89aimage")
		case "/a.png":
			serveBytes(rw, "image/png", samplePNG)
		case "/b.jpg":
			serveBytes(rw, "image/jpeg", sampleJPEG)
		case "/c.mp4", "/xyz123.mp4":
			serveBytes(rw, "video/mp4", sampleMP4)
		default:
			t.Error(r.URL)
		}
	})
	p := capturePost(t, w, "https://imgur.com/a/abc12")
	assertFiles(t, p, "b.jpg", "a.png", "c.mp4")
	assertPost(t, p, "Artist's book", "aria")
	assertFiles(t, capturePost(t, w, "https://imgur.com/gallery/efg34"), "abcde.gif")
	assertFiles(t, capturePost(t, w, "https://i.imgur.com/xyz123.gifv"), "xyz123.mp4")
}

func TestInternetArchiveSelection(t *testing.T) {
	w := fixtureWorker(t, func(rw http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/metadata/album":
			serveBytes(rw, "application/json", `{"metadata":{"title":"Samples","creator":["Mira","Ivan"],"mediatype":"audio","description":"<p>Two loops</p>"},"files":[{"name":"b.mp3","source":"derivative","original":"b.wav"},{"name":"b.wav","source":"original","track":"2/2"},{"name":"a 1.wav","source":"original","track":"1/2"},{"name":"big.flac","size":"9000000000"},{"name":"_meta.xml"},{"name":"p.mp3","private":true}]}`)
		case "/download/album/a 1.wav", "/download/album/b.wav":
			serveBytes(rw, "audio/wav", sampleWAV+r.URL.Path)
		case "/metadata/book":
			serveBytes(rw, "application/json", `{"metadata":{"mediatype":"texts"},"files":[{"name":"cover.jpg"},{"name":"book.pdf","size":500}]}`)
		case "/download/book/book.pdf":
			serveBytes(rw, "application/pdf", samplePDF)
		case "/metadata/video":
			serveBytes(rw, "application/json", `{"metadata":{"mediatype":"movies"},"files":[{"name":"film.mp4","size":"8000000000"},{"name":"small.mp4","source":"derivative"}]}`)
		case "/download/video/small.mp4":
			serveBytes(rw, "video/mp4", sampleMP4)
		default:
			t.Error(r.URL)
		}
	})
	item := capturePost(t, w, "https://archive.org/details/album")
	assertFiles(t, item, "a 1.wav", "b.wav")
	assertPost(t, item, "Samples", "Mira, Ivan", "Two loops")
	assertFiles(t, capturePost(t, w, "https://archive.org/details/book"), "book.pdf")
	assertFiles(t, capturePost(t, w, "https://archive.org/details/video"), "small.mp4")
}

func TestPublicClipAndToolFallback(t *testing.T) {
	w := fixtureWorker(t, func(rw http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/clips/clip_1":
			serveBytes(rw, "application/json", `{"clip":{"title":"Highlight","video_url":"https://cdn.example.org/clip.mp4"}}`)
		case "/videos/s01":
			serveBytes(rw, "application/json", `{"title":"Match","files":{"mp4":{"url":"//cdn.example.org/match.mp4"}}}`)
		case "/clip.mp4", "/match.mp4":
			serveBytes(rw, "video/mp4", sampleMP4)
		default:
			http.NotFound(rw, r)
		}
	})
	w.ytdlpPath = "/test/yt-dlp"
	w.runYtdlp = func(_ context.Context, bin, raw, dir string) error {
		if !strings.Contains(raw, "videos/01") && !strings.HasSuffix(raw, "/s02") && !strings.HasSuffix(raw, "/footage") {
			t.Errorf("unexpected tool URL %s", raw)
		}
		return os.WriteFile(filepath.Join(dir, "fallback.mp4"), []byte(sampleMP4), 0600)
	}
	assertFiles(t, capturePost(t, w, "https://kick.com/user/clips/clip_1"), "clip.mp4")
	assertFiles(t, capturePost(t, w, "https://streamable.com/e/s01"), "s01.mp4")
	for _, raw := range []string{"https://kick.com/user/videos/01", "https://streamable.com/s02", "https://archive.org/details/footage"} {
		assertFiles(t, capturePost(t, w, raw), "fallback.mp4")
	}
}

func TestFreesoundPreviewAndToken(t *testing.T) {
	w := fixtureWorker(t, func(rw http.ResponseWriter, r *http.Request) {
		if r.Host != "freesound.org" && r.Header.Get("Authorization") != "" {
			t.Error("token leaked")
		}
		switch r.URL.Path {
		case "/apiv2/sounds/42/":
			if r.Header.Get("Authorization") != "Token secret" {
				t.Error("token missing")
			}
			serveBytes(rw, "application/json", `{"name":"Bass.wav","username":"Mira","previews":{"preview-hq-mp3":"https://cdn.example.org/hq.mp3"},"license":"https://creativecommons.org/publicdomain/zero/1.0/"}`)
		case "/people/Mira/sounds/42/":
			serveBytes(rw, "text/html", `<meta property="og:title" content="Wind.wav by Mira"><a href="https://creativecommons.org/licenses/by/4.0/">License</a><div data-sound-id="42" data-mp3="https://cdn.example.org/lq.mp3"></div><div id="share-link" data-static-file-url="https://cdn.example.org/hq.mp3"></div>`)
		case "/hq.mp3":
			serveBytes(rw, "audio/mpeg", sampleMP3)
		default:
			t.Error(r.URL)
		}
	})
	raw := "https://freesound.org/people/Mira/sounds/42/"
	post := capturePost(t, w, raw)
	assertFiles(t, post, "Wind.mp3")
	assertPost(t, post, "Wind.wav", "Mira", "CC BY 4.0")
	a := post.Attachments[0]
	if err := w.db.SaveAttachmentMetadata(t.Context(), a.ID, db.MediaMetaUpdate{Metadata: map[string]any{"codec": "mp3"}}); err != nil {
		t.Fatal(err)
	}
	updated, err := w.db.GetAttachment(t.Context(), a.ID)
	if err != nil || updated.Metadata["source_license"] != "CC BY 4.0" || updated.Metadata["codec"] != "mp3" {
		t.Fatalf("lost attribution: %v %v", updated, err)
	}
	w.cfg.Media.FreesoundToken = "secret"
	p := capturePost(t, w, raw)
	assertFiles(t, p, "Bass.mp3")
	assertPost(t, p, "Bass.wav", "Mira", "CC0 1.0")
}

func TestApplePodcastRSSMatch(t *testing.T) {
	w := fixtureWorker(t, func(rw http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/lookup":
			if r.URL.Query().Get("id") != "55" || r.URL.Query().Get("entity") != "podcastEpisode" {
				t.Error("wrong show")
			}
			fmt.Fprint(rw, `{"results":[{"trackId":55,"feedUrl":"https://example.org/show.xml"},{"trackId":333,"episodeGuid":"wanted","trackName":"Same title","episodeUrl":"https://example.org/fallback.mp3"}]}`)
		case "/show.xml":
			serveBytes(rw, "application/rss+xml", `<rss xmlns:itunes="http://www.itunes.com/dtds/podcast-1.0.dtd"><channel><title>Daylight</title><item><guid>other</guid><title>Same title</title><enclosure url="https://example.org/wrong.mp3"/></item><item><guid>wanted</guid><title>Same title</title><description><![CDATA[<p>Notes &amp; links</p>]]></description><enclosure url="https://example.org/right.mp3"/><itunes:image href="https://example.org/art.jpg"/></item></channel></rss>`)
		case "/right.mp3":
			serveBytes(rw, "audio/mpeg", sampleMP3)
		case "/art.jpg":
			serveBytes(rw, "image/jpeg", sampleJPEG)
		default:
			t.Error(r.URL)
		}
	})
	p := capturePost(t, w, "https://podcasts.apple.com/us/podcast/test/id55?i=333")
	assertPost(t, p, "Same title", "Daylight", "Notes & links")
	assertFiles(t, p, "Same title.mp3", "Same title artwork.jpg")
}

func TestApplePodcastPrefersEpisodeIdentityToTitle(t *testing.T) {
	const sameTitle = `<item><title>Daily</title><enclosure url="https://example.org/other.mp3"/></item>`
	for _, tc := range []struct{ name, items, want string }{
		{"unique title fallback", sameTitle, "other.mp3"},
		{"later exact GUID", sameTitle + `<item><guid>requested</guid><title>Daily</title><enclosure url="https://example.org/right.mp3"/></item>`, "right.mp3"},
		{"ambiguous title", sameTitle + `<item><title>Daily</title><enclosure url="https://example.org/second.mp3"/></item>`, "lookup.mp3"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := fixtureWorker(t, func(rw http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/lookup":
					fmt.Fprint(rw, `{"results":[{"trackId":55,"feedUrl":"https://example.org/show.xml"},{"trackId":333,"episodeGuid":"requested","trackName":"Daily","episodeUrl":"https://example.org/lookup.mp3"}]}`)
				case "/show.xml":
					serveBytes(rw, "application/rss+xml", "<rss><channel>"+tc.items+"</channel></rss>")
				default:
					t.Error(r.URL)
				}
			})
			post, err := w.applePodcasts(t.Context(), MediaLink{User: "55", ItemID: "333"}, 0)
			if err != nil || len(post.Files) != 1 || post.Files[0].URL != "https://example.org/"+tc.want {
				t.Fatalf("wanted %s, got %+v (%v)", tc.want, post.Files, err)
			}
		})
	}
}

func TestFragmentDownloadBudget(t *testing.T) {
	if os.Getenv("WZYRM_TEST_FRAGMENTS") == "1" {
		dir := os.Args[len(os.Args)-1]
		if err := os.WriteFile(filepath.Join(dir, "clip.mp4.part"), []byte(sampleMP4), 0600); err != nil {
			os.Exit(2)
		}
		time.Sleep(12 * time.Second)
		os.Exit(0)
	}
	t.Setenv("WZYRM_TEST_FRAGMENTS", "1")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	w, _, _, _ := newTestWorkerEnv(t)
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := w.runYtdlpCommand(ctx, exe, []string{"-test.run=^TestFragmentDownloadBudget$", "--", dir}, dir, 10); !errors.Is(err, errDownloadLimit) {
		t.Fatalf("size cap: %v", err)
	}
}

func TestArxivHTMLFallback(t *testing.T) {
	w := fixtureWorker(t, func(rw http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/query":
			rw.WriteHeader(429)
		case "/abs/1706.03762":
			serveBytes(rw, "text/html", `<meta name="citation_title" content="Papers"><meta name="citation_abstract" content="Abstract."><div class="authors"><a>First Last</a></div><div class="submission-history"><strong>[v7]</strong></div><div class="tablecell subjects">Science</div>`)
		case "/pdf/1706.03762v7.pdf":
			serveBytes(rw, "application/pdf", samplePDF)
		default:
			t.Error(r.URL)
		}
	})
	p := capturePost(t, w, "https://arxiv.org/abs/1706.03762")
	assertFiles(t, p, "1706.03762v7.pdf")
	assertPost(t, p, "Papers", "First Last", "Abstract.", "Science", "v7")
}

func TestSharedAttachmentScope(t *testing.T) {
	w := fixtureWorker(t, func(rw http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, ".txt") {
			serveBytes(rw, "text/plain", "<html>Not a text file</html>")
			return
		}
		serveBytes(rw, "application/zip", "PK\x03\x04data")
	})
	assertFiles(t, capturePost(t, w, "https://cdn.discordapp.com/attachments/1/2/Mix.zip"), "Mix.zip")
	assertFiles(t, capturePost(t, w, "https://example.org/Mix.zip"))
	assertFiles(t, capturePost(t, w, "https://cdn.discordapp.com/attachments/1/2/Mix.txt"))
}

func TestSourceRedirectAndRateLimits(t *testing.T) {
	w := fixtureWorker(t, func(rw http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/apiv2/sounds/401/":
			http.Redirect(rw, r, "https://other.example.org/token", 302)
		case "/people/user/sounds/401/":
			serveBytes(rw, "text/html", `<meta name="twitter:player:stream" content="https://example.org/safe.mp3">`)
		case "/safe.mp3":
			serveBytes(rw, "audio/mpeg", sampleMP3)
		case "/videos/limited":
			rw.WriteHeader(429)
		case "/videos/bad":
			serveBytes(rw, "application/json", `{"files":{"mp4":{"url":"https://public.example.org/trap.mp4"}}}`)
		case "/trap.mp4":
			http.Redirect(rw, r, "http://127.0.0.1/trap", 302)
		default:
			t.Errorf("unexpected request to %s", r.URL)
		}
	})
	w.cfg.Media.FreesoundToken = "secret"
	w.ytdlpPath = "/test/yt-dlp"
	w.runYtdlp = func(context.Context, string, string, string) error { t.Fatal("unsafe fallback"); return nil }
	p := capturePost(t, w, "https://freesound.org/people/user/sounds/401/")
	assertFiles(t, p, "Freesound 401.mp3")
	for _, id := range []string{"limited", "bad"} {
		assertFiles(t, capturePost(t, w, "https://streamable.com/"+id))
	}
}
