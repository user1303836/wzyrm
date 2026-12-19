package xdl

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMediaRegistryAndSharedURLs(t *testing.T) {
	if len(SupportedPlatforms) != 36 || len(platformByID) != 36 {
		t.Fatalf("registry: %d entries, %d unique IDs", len(SupportedPlatforms), len(platformByID))
	}
	if _, ok := platformByID["direct"]; ok {
		t.Fatal("direct files need an independent switch")
	}
	checkSourceURLs(t, []linkCase{
		{"https://m.bilibili.com/video/BV13x41117TL?p=2&share_source=x", "bilibili", "BV13x41117TL", "https://www.bilibili.com/video/BV13x41117TL?p=2"},
		{"https://www.bilibili.com/video/av1074402/", "bilibili", "av1074402", "https://www.bilibili.com/video/av1074402"},
		{"https://b23.tv/xyZ?f=1", "bilibili", "xyZ", "https://b23.tv/xyZ"},
		{"https://www.bilibili.com/bangumi/play/ep123", "bilibili", "ep123", "https://www.bilibili.com/bangumi/play/ep123"},
		{"https://medal.tv/games/hades/clip/qx_3?invite=x", "medal", "qx_3", "https://medal.tv/games/hades/clips/qx_3"},
		{"https://m.facebook.com/story/videos/12345/", "facebook", "12345", "https://www.facebook.com/watch?v=12345"},
		{"https://facebook.com/reel/123/?s=x", "facebook", "123", "https://www.facebook.com/reel/123"},
		{"https://fb.watch/xyz/", "facebook", "xyz", "https://fb.watch/xyz"},
		{"https://social.art.example/users/jo/statuses/112233445566778899", "mastodon", "112233445566778899", "https://social.art.example/@jo/112233445566778899"},
		{"https://server.example/@artist@remote.example/1213?foo=b", "mastodon", "1213", "https://server.example/@artist@remote.example/1213"},
		{"https://drive.google.com/file/d/1-Az/view?usp=sharing&resourcekey=one", "gdrive", "1-Az", "https://drive.google.com/file/d/1-Az/view?resourcekey=one"},
		{"https://drive.google.com/open?id=123", "gdrive", "123", "https://drive.google.com/file/d/123/view"},
		{"https://drive.usercontent.google.com/download?id=Z&confirm=x", "gdrive", "Z", "https://drive.google.com/file/d/Z/view"},
		{"https://www.dropbox.com/scl/fi/a_b/Fx%20A.wav?rlkey=key&st=m&raw=1", "dropbox", "a_b", "https://www.dropbox.com/scl/fi/a_b/Fx%20A.wav?dl=1&rlkey=key&st=m"},
		{"https://www.dropbox.com/s/bc/video.mp4?dl=0", "dropbox", "bc", "https://www.dropbox.com/s/bc/video.mp4?dl=1"},
		{"https://openreview.net/pdf?id=abc-Def&x=2", "openreview", "abc-Def", "https://openreview.net/forum?id=abc-Def"},
		{"https://hf.co/papers/1706.03762v1?sort=1", "huggingface_papers", "1706.03762v1", "https://huggingface.co/papers/1706.03762v1"},
	}, []string{
		"https://b23.tv/", "https://www.bilibili.com/video/other", "https://medal.tv/games/abc/profile/ccc", "https://www.facebook.com/groups/123", "https://www.facebook.com/watch?v=abc",
		"https://social.example/@jo/article", "https://social.example/jo/12345", "https://social.example/@jo/123/other", "https://127.0.0.1/@jo/12345", "https://social.example:8000/users/jo/statuses/10",
		"https://drive.google.com/drive/folders/xyz", "https://drive.google.com/file/d/..", "https://dropbox.com/sh/ab/cd", "https://dropbox.com/scl/fo/abc/a", "https://openreview.net/forum?id=abc%26other", "https://huggingface.co/papers/trending",
	})
}

func TestPublicVideosViaYtdlp(t *testing.T) {
	for _, raw := range []string{"https://www.bilibili.com/video/BV13x41117TL?p=2", "https://www.facebook.com/reel/111", "https://www.facebook.com/watch?v=123", "https://medal.tv/clips/xy"} {
		t.Run(raw, func(t *testing.T) {
			w := fixtureWorker(t, func(rw http.ResponseWriter, r *http.Request) { http.NotFound(rw, r) })
			w.ytdlpPath = "/test/yt-dlp"
			w.runYtdlp = func(_ context.Context, bin, media, dir string) error {
				if media != raw || bin != w.ytdlpPath {
					t.Errorf("unexpected arguments %s %s", bin, media)
				}
				return os.WriteFile(filepath.Join(dir, "film.mp4"), []byte(sampleMP4), 0600)
			}
			item, _ := processPost(t, w, raw, "ok")
			assertFiles(t, item, "film.mp4")
		})
	}
}

func TestMedalStructuredVideo(t *testing.T) {
	w := fixtureWorker(t, func(rw http.ResponseWriter, r *http.Request) {
		switch r.Host {
		case "medal.tv":
			serveBytes(rw, "text/html", `<script type="application/ld+json">{"@type":"VideoObject","name":"Whistle","author":{"name":"Alex"},"contentUrl":"https://cdn.medal.tv/media/clip.mp4?auth=ab"}</script>`)
		case "cdn.medal.tv":
			if r.URL.RawQuery != "auth=ab" {
				t.Error("lost signature")
			}
			serveBytes(rw, "video/mp4", sampleMP4)
		default:
			t.Errorf("unexpected request %s", r.Host)
		}
	})
	item, _ := processPost(t, w, "https://medal.tv/games/trial/clips/a17", "ok")
	assertFiles(t, item, "Medal-a17.mp4")
	assertPost(t, item, "Whistle", "Alex")
}

func TestMastodonChecksIdentityBeforeDownloading(t *testing.T) {
	w := fixtureWorker(t, func(rw http.ResponseWriter, r *http.Request) {
		switch r.Host {
		case "files.example":
			if r.URL.Path == "/one.jpg" {
				serveBytes(rw, "image/jpeg", sampleJPEG)
			} else {
				serveBytes(rw, "audio/wav", sampleWAV)
			}
		case "social.art.example":
			if r.URL.Path != "/api/v1/statuses/123" {
				t.Error(r.URL)
			}
			serveBytes(rw, "application/json", `{"id":"123","uri":"https://social.art.example/users/jo/statuses/123","visibility":"public","account":{"acct":"jo","display_name":"Jo"},"content":"<p>Light &amp; sound</p>","media_attachments":[{"type":"image","url":"https://files.example/one.jpg","description":"Storm at sea"},{"type":"audio","url":"https://files.example/two.wav"}]}`)
		case "private.example":
			serveBytes(rw, "application/json", `{"id":"123","url":"https://private.example/@jo/123","visibility":"private","account":{"acct":"jo"},"media_attachments":[{"type":"image","url":"https://files.example/one.jpg"}]}`)
		case "not.social.example":
			serveBytes(rw, "text/html", "<h1>Unrelated post</h1>")
		default:
			t.Errorf("unexpected request %s", r.Host)
		}
	})
	item, _ := processPost(t, w, "https://social.art.example/@jo/123", "ok")
	assertFiles(t, item, "one.jpg", "two.wav")
	assertPost(t, item, "Jo", "@jo@social.art.example", "Light & sound")
	if item.Attachments[0].Metadata["alt_text"] != "Storm at sea" {
		t.Error("missing description")
	}
	for _, raw := range []string{"https://social.art.example/@other/123", "https://private.example/@jo/123", "https://not.social.example/@jo/123"} {
		sub := w.bus.Subscribe(nil, 64)
		post := capturePost(t, w, raw)
		w.bus.Unsubscribe(sub)
		assertFiles(t, post)
		for ev := range sub.C {
			if strings.HasPrefix(ev.Type, "xdl.") {
				t.Errorf("%s triggered %s", raw, ev.Type)
			}
		}
	}
}

func TestSharedFileConfirmationAndDropbox(t *testing.T) {
	w := fixtureWorker(t, func(rw http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch r.Host {
		case "drive.google.com":
			if r.URL.Path != "/uc" || q.Get("id") != "abc" || q.Get("resourcekey") != "key" {
				t.Errorf("drive request %s", r.URL)
			}
			serveBytes(rw, "text/html", `<form id="download-form" action="https://drive.usercontent.google.com/download"><input type="hidden" name="id" value="abc"><input type="hidden" name="confirm" value="t"><input type="hidden" name="uuid" value="test"><input type="hidden" name="bad" value="any"></form>`)
		case "drive.usercontent.google.com":
			if r.URL.RawQuery != "confirm=t&export=download&id=abc&resourcekey=key&uuid=test" {
				t.Errorf("drive confirmation %s", r.URL)
			}
			rw.Header().Set("Content-Disposition", "attachment; filename*=UTF-8''Autumn%20field.wav")
			serveBytes(rw, "application/octet-stream", sampleWAV)
		case "www.dropbox.com":
			if q.Get("dl") != "1" || q.Get("rlkey") != "abc" || q.Has("raw") {
				t.Error(r.URL)
			}
			http.Redirect(rw, r, "https://files.example/blob", 302)
		case "files.example":
			serveBytes(rw, "application/binary", sampleMP4)
		default:
			t.Errorf("unexpected host %s", r.Host)
		}
	})
	drive, _ := processPost(t, w, "https://drive.google.com/uc?id=abc&resourcekey=key", "ok")
	assertFiles(t, drive, "Autumn field.wav")
	drop, _ := processPost(t, w, "https://www.dropbox.com/scl/fi/a/Day%20One.mp4?raw=1&rlkey=abc", "ok")
	assertFiles(t, drop, "Day One.mp4")
}

func TestDriveConfirmationRejectsHostFileAndRedirectChanges(t *testing.T) {
	for _, href := range []string{"https://169.254.169.254/uc?id=abc&confirm=t", "https://drive.google.com.evil.org/uc?id=abc&confirm=t", "https://drive.google.com/uc?id=xyz&confirm=t", "/uc?id=abc&confirm=t", "/uc?id=abc"} {
		t.Run(href, func(t *testing.T) {
			w := fixtureWorker(t, func(rw http.ResponseWriter, r *http.Request) {
				if r.Host != "drive.google.com" {
					t.Errorf("blocked request reached %s", r.Host)
				}
				if r.URL.Query().Has("confirm") {
					if href != "/uc?id=abc&confirm=t" {
						t.Error("submitted a mismatched confirmation")
					}
					http.Redirect(rw, r, "http://127.0.0.1/image.jpg", 302)
					return
				}
				serveBytes(rw, "text/html", fmt.Sprintf(`<a id="uc-download-link" href="%s">download</a>`, href))
			})
			item, _ := processPost(t, w, "https://drive.google.com/file/d/abc/view", "failed")
			assertFiles(t, item)
		})
	}
}

func TestOpenReviewVersionedAndLegacyNotes(t *testing.T) {
	w := fixtureWorker(t, func(rw http.ResponseWriter, r *http.Request) {
		id := r.URL.Query().Get("id")
		switch r.Host {
		case "api2.openreview.net":
			if r.URL.Query().Get("details") != "directReplies" {
				t.Error(r.URL)
			}
			if id == "new" {
				serveBytes(rw, "application/json", `{"notes":[{"id":"new","content":{"title":{"value":"Smooth\n  Signals"},"authors":{"value":["Jo","Pia"]},"abstract":{"value":"An experiment."},"venue":{"value":"ICLR 2025"}},"details":{"directReplies":[{"invitations":["ICLR/Submission1/-/Official_Review"],"readers":["everyone"],"content":{"rating":{"value":"7: Accept"},"summary":{"value":"Nice results"}}},{"invitation":"test/-/Review","readers":["chairs"],"content":{"review":"private text"}},{"invitation":"test/-/Decision","content":{"decision":"Poster"}}]}}]}`)
				return
			}
			http.NotFound(rw, r)
		case "api.openreview.net":
			if id == "old" {
				serveBytes(rw, "application/json", `{"notes":[{"id":"old","content":{"title":"Light","authors":["Leo"],"abstract":"New work.","venue":"Workshop"},"details":{"directReplies":[{"invitation":"a/-/Official_Review","content":{"recommendation":8,"review":"Clear."}}]}}]}`)
				return
			}
			http.NotFound(rw, r)
		case "openreview.net":
			if r.URL.Path == "/forum" {
				serveBytes(rw, "text/html", `<meta name="citation_title" content="Poster"><meta name="citation_author" content="Jill"><meta name="description" content="A public abstract">`)
				return
			}
			serveBytes(rw, "application/pdf", samplePDF)
		default:
			t.Error(r.Host)
		}
	})
	for _, tc := range []struct {
		id, title string
		want      []string
	}{
		{"new", "Smooth Signals", []string{"Jo, Pia", "An experiment.", "ICLR 2025 · Poster", "Public reviews", "7: Accept · Nice results"}},
		{"old", "Light", []string{"Leo", "Workshop", "8 · Clear."}},
		{"page", "Poster", []string{"Jill", "A public abstract"}},
	} {
		p, _ := processPost(t, w, "https://openreview.net/forum?id="+tc.id, "ok")
		assertFiles(t, p, tc.id+".pdf")
		assertPost(t, p, tc.title, tc.want...)
		if strings.Contains(p.Links[0].ArticleText, "private text") {
			t.Error("included a restricted review")
		}
	}
}

func TestHuggingFacePaperMetadata(t *testing.T) {
	w := fixtureWorker(t, func(rw http.ResponseWriter, r *http.Request) {
		switch r.Host {
		case "huggingface.co":
			if r.URL.Path != "/api/papers/2310.06825" {
				t.Error(r.URL)
			}
			serveBytes(rw, "application/json", `{"id":"2310.06825","title":"Light\n  rain","authors":[{"name":"Lin"},{"name":"Lea"}],"summary":"We present\nsome data.","upvotes":14,"githubRepo":"https://github.com/org/rain","linkedModels":[{"id":"org/model"}],"linkedSpaces":[{"id":"../hidden"}],"projectPage":"javascript:abc"}`)
		case "arxiv.org":
			if r.URL.Path != "/pdf/2310.06825v1.pdf" {
				t.Error(r.URL)
			}
			serveBytes(rw, "application/pdf", samplePDF)
		default:
			t.Error(r.Host)
		}
	})
	p, _ := processPost(t, w, "https://huggingface.co/papers/2310.06825v1", "ok")
	assertFiles(t, p, "2310.06825v1.pdf")
	assertPost(t, p, "Light rain", "Lin, Lea", "14 upvotes", "We present some data.", "https://github.com/org/rain", "https://huggingface.co/org/model", "https://arxiv.org/abs/2310.06825v1")
	if strings.Contains(p.Links[0].ArticleText, "javascript:") || strings.Contains(p.Links[0].ArticleText, "hidden") {
		t.Error("invalid links retained")
	}
}

func TestVideoShortLinksStayOnPlatform(t *testing.T) {
	w := fixtureWorker(t, func(rw http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/good":
			http.Redirect(rw, r, "https://www.bilibili.com/video/av123?share=x", 302)
		case "/private":
			http.Redirect(rw, r, "http://169.254.169.254/watch?v=4", 302)
		case "/other":
			http.Redirect(rw, r, "https://example.org/view", 302)
		case "/video/av123", "/view":
			serveBytes(rw, "text/html", "<h1>Video</h1>")
		default:
			t.Errorf("unexpected request %s", r.URL)
		}
	})
	w.ytdlpPath = "/test/yt-dlp"
	calls := 0
	w.runYtdlp = func(_ context.Context, bin, media, dir string) error {
		calls++
		if media != "https://www.bilibili.com/video/av123" {
			t.Errorf("unverified redirect %s", media)
		}
		return os.WriteFile(filepath.Join(dir, "video.mp4"), []byte(sampleMP4), 0600)
	}
	processPost(t, w, "https://b23.tv/good", "ok")
	processPost(t, w, "https://fb.watch/private", "failed")
	processPost(t, w, "https://b23.tv/other", "failed")
	if calls != 1 {
		t.Errorf("yt-dlp ran %d times", calls)
	}
}

func TestBilibiliUsesDownloadedTitleInsteadOfChallenge(t *testing.T) {
	w, database, _, _ := newTestWorkerEnv(t)
	raw := "https://www.bilibili.com/video/BV13x41117TL"
	item := arenaPost(t, w, raw)
	if _, err := database.UpdateLinkEmbed(t.Context(), item.Links[0].ID, raw, "bilibili.com", "验证码_哔哩哔哩", "", "", "", "ready"); err != nil {
		t.Fatal(err)
	}
	w.ytdlpPath = "/test/yt-dlp"
	w.runYtdlp = func(_ context.Context, _, _, dir string) error {
		if err := os.WriteFile(filepath.Join(dir, "clip.info.json"), []byte(`{"title":"Animation study","description":"By Lin"}`), 0600); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dir, "clip.mp4"), []byte(sampleMP4), 0600)
	}
	item = arenaProcess(t, w, item)
	assertPost(t, item, "Animation study", "By Lin")
}
