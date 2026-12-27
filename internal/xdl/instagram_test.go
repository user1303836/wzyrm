package xdl

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/user1303836/wzyrm/internal/model"
)

func TestInstagramURLs(t *testing.T) {
	checkSourceURLs(t, []linkCase{
		{"https://www.instagram.com/p/C_x-0/?img_index=2&igsh=abc", "instagram", "C_x-0", "https://www.instagram.com/p/C_x-0/"},
		{"https://instagram.com/a.b_9/p/C_x-0#first", "instagram", "C_x-0", "https://www.instagram.com/p/C_x-0/"},
		{"https://m.instagram.com/reel/Ab/", "instagram", "Ab", "https://www.instagram.com/reel/Ab/"},
		{"https://mobile.instagram.com/a/reel/Ab/", "instagram", "Ab", "https://www.instagram.com/reel/Ab/"},
		{"https://www.instagram.com/reels/Ab", "instagram", "Ab", "https://www.instagram.com/reel/Ab/"},
		{"https://instagram.com/artist/reels/Ab?igsh=xyz", "instagram", "Ab", "https://www.instagram.com/reel/Ab/"},
		{"http://instagr.am/tv/Ab/", "instagram", "Ab", "https://www.instagram.com/tv/Ab/"},
		{"https://www.ddinstagram.com/artist/p/Ab/", "instagram", "Ab", "https://www.instagram.com/p/Ab/"},
		{"https://www.instagram.com/p/Ab/embed/captioned/", "instagram", "Ab", "https://www.instagram.com/p/Ab/"},
		{"https://instagram.com/share/p/BACiUUUYQV?igsh=xyz", "instagram", "BACiUUUYQV", "https://www.instagram.com/share/p/BACiUUUYQV/"},
		{"https://instagram.com/share/reel/AB12/", "instagram", "AB12", "https://www.instagram.com/share/reel/AB12/"},
		{"https://instagram.com/share/AB12", "instagram", "AB12", "https://www.instagram.com/share/AB12/"},
	}, []string{
		"https://www.instagram.com/", "https://instagram.com/artist", "https://instagram.com/artist/reels/",
		"https://instagram.com/reels/audio/123", "https://instagram.com/explore/tags/abc/",
		"https://instagram.com/explore/p/abc", "https://instagram.com/stories/artist/123",
		"https://instagram.com/stories/reel/abc", "https://instagram.com/accounts/login/?next=/p/abc",
		"https://instagram.com/login/p/abc", "https://instagram.com/share/p/", "https://instagram.com/p/",
		"https://instagram.com/p/bad.id", "https://instagram.com/some..user/p/abc",
		"https://instagram.com/p/a%2Fb", "https://instagram.com/p//abc", "https://instagram.com/p/abc/other",
		"https://instagram.com/p/..", "https://instagram.com:8080/p/abc/", "https://name@instagram.com/p/abc/",
		"https://instagram.com.example.org/p/abc", "https://evilinstagram.com/p/abc",
	})
	links := ExtractMediaURLs("https://instagr.am/a.b_9/p/Code/?img_index=2 https://instagram.com/reels/Code/ https://instagram.com/p/code/")
	if len(links) != 2 || links[0].Key != "instagram:Code" || links[0].User != "a.b_9" || links[1].ItemID != "code" {
		t.Fatalf("lost username or shortcode identity: %+v", links)
	}
}

const igPostURL = "https://www.instagram.com/p/Code/"

const igGraph = `{"shortcode":"Code","__typename":"GraphSidecar","display_url":"https://cdn.example/cover",
 "owner":{"username":"mira","full_name":"Mira June"},
 "edge_media_to_caption":{"edges":[{"node":{"text":"Night rain\n\nSecond line & snow"}}]},
 "edge_sidecar_to_children":{"edges":[
 {"node":{"shortcode":"Z","is_video":false,"dimensions":{"width":1440,"height":1800},"display_url":"https://cdn.example/first?x=1\u0026y=2","display_resources":[{"src":"https://cdn.example/small","config_width":640,"config_height":800}]}},
 {"node":{"shortcode":"A","display_url":"https://cdn.example/small","dimensions":{"width":150,"height":150},"display_resources":[{"src":"https://cdn.example/last","config_width":1080,"config_height":1350},{"src":"https://cdn.example/small","config_width":150,"config_height":150}]}}]}}`

const igPolaris = `{"code":"Code","media_type":8,"user":{"username":"mira","full_name":"Mira June"},
 "caption":{"text":"Night rain\n\nSecond line & snow"},"carousel_media":[
 {"code":"Z","media_type":1,"display_uri":"https://cdn.example/crop","image_versions2":{"candidates":[
 {"url":"https://cdn.example/small","width":150,"height":150},{"url":"https://cdn.example/first?x=1&y=2","width":1440,"height":1800}]}},
 {"code":"A","media_type":1,"original_width":1080,"original_height":1350,"image_versions2":{"candidates":[
 {"url":"https://cdn.example/last"},{"url":"https://cdn.example/small"}]}}]}`

func TestInstagramPostData(t *testing.T) {
	doubleEncoded, _ := json.Marshal(`{"context":{"type":"GraphSidecar"},"gql_data":{"shortcode_media":` + igGraph + `}}`)
	for _, tc := range []struct{ name, raw string }{
		{"GraphQL", `{"data":{"xdt_shortcode_media":` + igGraph + `}}`},
		{"additional data", `window.__additionalDataLoaded('/p/Code/',{"graphql":{"shortcode_media":` + igGraph + `}});`},
		{"captioned embed", `s.handle({"require":[["PolarisEmbedSimple","init",[],[{"isSidecar":true,"contextJSON":` + string(doubleEncoded) + `}]]]});`},
		{"Polaris Relay", `{"require":[["PolarisPostRoot",[],[{"__bbox":{"result":{"data":{"xig_polaris_media":{"code":"Code","if_not_gated_logged_out":` + igPolaris + `}}}}}]]]}`},
		{"web info", `{"data":{"xdt_api__v1__media__shortcode__web_info":{"items":[` + igPolaris + `]}}}`},
		{"mobile", `{"items":[` + igPolaris + `]}`},
		{"media", `{"media":` + igPolaris + `}`},
		{"direct", igPolaris},
		{"recommended posts", `{"media":{"code":"Wrong","display_url":"https://cdn.example/unrelated"},"shortcode_media":` + igGraph + `}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := readInstagramJSON(tc.raw, "Code")
			if !p.complete() || p.Expected != 2 || p.Name != "Mira June" || p.Username != "mira" || p.Caption != "Night rain\n\nSecond line & snow" {
				t.Fatalf("post metadata %+v", p)
			}
			for i, want := range []instagramSlide{
				{Code: "Z", URL: "https://cdn.example/first?x=1&y=2", Width: 1440, Height: 1800},
				{Code: "A", URL: "https://cdn.example/last", Width: 1080, Height: 1350},
			} {
				if p.Slides[i] != want {
					t.Errorf("slide %d got %+v, want %+v", i+1, p.Slides[i], want)
				}
			}
		})
	}
}

func igWorker(t *testing.T, handler http.HandlerFunc) *Worker {
	t.Helper()
	w := fixtureWorker(t, handler)
	w.cfg.Media.YtdlpPath = filepath.Join(t.TempDir(), "absent")
	w.runYtdlp = func(context.Context, string, string, string) error {
		t.Error("unexpected video downloader")
		return errors.New("There is no video in this post")
	}
	w.SetEnsureTools(func(context.Context) error {
		t.Error("unexpected tools setup")
		return errors.New("no tools")
	})
	return w
}

func assertIGSlides(t *testing.T, item *model.Item, names ...string) {
	t.Helper()
	assertFiles(t, item, names...)
	for i, a := range item.Attachments {
		m := a.Metadata
		if m["source_platform"] != "instagram" || m["source_link_id"] != item.Links[0].ID || m["source_position"] != float64(i+1) || m["source_asset"] == nil {
			t.Errorf("slide %d metadata %+v", i+1, m)
		}
	}
}

func TestInstagramPhotoCarousel(t *testing.T) {
	for _, viaEmbed := range []bool{false, true} {
		t.Run(fmt.Sprintf("viaEmbed=%t", viaEmbed), func(t *testing.T) {
			var downloads atomic.Int32
			w := igWorker(t, func(rw http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/p/Code/":
					if r.Host != "www.instagram.com" || r.URL.RawQuery != "" || r.Header.Get("Cookie") != "" {
						t.Error("unexpected post request")
					}
					if viaEmbed {
						serveBytes(rw, "text/html", `<meta property="og:image" content="https://cdn.example/cover">`)
					} else {
						serveBytes(rw, "text/html", `<script type="application/json" data-sjs>{"require":[{"data":{"xig_polaris_media":{"if_not_gated_logged_out":`+igPolaris+`}}}]}</script>`)
					}
				case "/p/Code/embed/captioned/":
					if !viaEmbed {
						t.Error("unnecessary embed request")
					}
					encoded, _ := json.Marshal(`{"gql_data":{"shortcode_media":` + igGraph + `}}`)
					serveBytes(rw, "text/html", `<div class="Embed" data-media-type="GraphSidecar"><img class="EmbeddedMediaImage" src="https://cdn.example/cover"></div><script>s.handle({"contextJSON":`+string(encoded)+`});</script>`)
				case "/first":
					if r.URL.RawQuery != "x=1&y=2" {
						t.Errorf("signature changed: %s", r.URL)
					}
					downloads.Add(1)
					rw.Header().Set("Content-Disposition", `attachment; filename="bad.jpg"`)
					serveBytes(rw, "image/jpeg", sampleJPEG)
				case "/last":
					downloads.Add(1)
					serveBytes(rw, "image/png", samplePNG)
				default:
					t.Errorf("unexpected URL: %v", r.URL)
					http.NotFound(rw, r)
				}
			})
			if viaEmbed {
				w.ytdlpPath = "/installed/yt-dlp"
			}
			item, _ := processPost(t, w, "https://ddinstagram.com/user/p/Code/?img_index=2&igsh=abc", "ok")
			want := []string{"ig_mira_Code_1.jpg", "ig_mira_Code_2.png"}
			assertIGSlides(t, item, want...)
			assertPost(t, item, "Mira June (@mira)", "Night rain")
			l := item.Links[0]
			if l.Description != "Night rain Second line & snow" || l.ArticleText != "Night rain\n\nSecond line & snow" || l.ArticleMarkdown != l.ArticleText || l.CanonicalURL != igPostURL || l.Domain != "instagram.com" || l.ImageBlobHash != item.Attachments[0].BlobHash {
				t.Errorf("embed %+v", l)
			}
			if a := item.Attachments[0]; a.Width == nil || *a.Width != 1440 || a.Height == nil || *a.Height != 1800 || a.Metadata["source_creator"] != "Mira June (@mira)" {
				t.Errorf("original: %+v", a)
			}
			arenaSearch(t, w, "snow", item.ID)
			assertIGSlides(t, arenaProcess(t, w, item), want...)
			if downloads.Load() != 2 {
				t.Errorf("downloaded %d images", downloads.Load())
			}
		})
	}
}

func TestInstagramSingleAndShare(t *testing.T) {
	for _, tc := range []struct{ name, raw, body string }{
		{"share redirect to single", "https://www.instagram.com/share/p/ShareID/", `{"data":{"shortcode_media":{"__typename":"GraphImage","shortcode":"Code","owner":{"username":"mira"},"caption":"A caption","display_url":"https://cdn.example/full","thumbnail_src":"https://cdn.example/tiny"}}}`},
		{"embed srcset", igPostURL, `<div class="Embed" data-media-type="GraphImage" data-permalink="https://www.instagram.com/p/Code/"><img src="https://cdn.example/avatar"><img class="EmbeddedMediaImage" src="https://cdn.example/tiny" srcset="https://cdn.example/tiny 640w,https://cdn.example/full 1440w,https://cdn.example/crop 1080w"><div class="Caption"><a class="CaptionUsername">mira</a><br>A caption</div></div>`},
		{"Open Graph", igPostURL, `<meta property="og:url" content="https://instagram.com/mira/p/Code/"><meta content="A caption" property="og:description"><meta property="og:image" content="https://cdn.example/full">`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := igWorker(t, func(rw http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/share/p/ShareID/":
					http.Redirect(rw, r, "https://www.instagram.com/mira/p/Code/?img_index=1", 302)
				case "/mira/p/Code/", "/p/Code/":
					serveBytes(rw, "text/html", tc.body)
				case "/p/Code/embed/captioned/":
					http.NotFound(rw, r)
				case "/full":
					serveBytes(rw, "image/jpeg", sampleJPEG)
				default:
					t.Error(r.URL)
					http.NotFound(rw, r)
				}
			})
			if tc.name == "Open Graph" {
				w.ytdlpPath = "/installed/yt-dlp"
				w.runYtdlp = func(context.Context, string, string, string) error {
					return errors.New("There is no video in this post")
				}
			}
			item, _ := processPost(t, w, tc.raw, "ok")
			assertIGSlides(t, item, "ig_mira_Code_1.jpg")
			assertPost(t, item, "@mira", "A caption")
			if l := item.Links[0]; l.URL != tc.raw || l.CanonicalURL != igPostURL {
				t.Errorf("lost original/canonical pair: %+v", l)
			}
		})
	}
}

const igMixed = `{"shortcode":"Code","owner":{"username":"mira","full_name":"Mira June"},"caption":"A mixed album","edge_sidecar_to_children":{"edges":[
 {"node":{"display_url":"https://cdn.example/1"}},
 {"node":{"shortcode":"z","__typename":"GraphVideo","display_url":"https://cdn.example/poster","video_versions":[
 {"url":"https://cdn.example/low","width":360,"height":640},{"url":"https://cdn.example/2","width":1080,"height":1920}]}},
 {"node":{"display_url":"https://cdn.example/3"}},
 {"node":{"shortcode":"a","is_video":true,"display_url":"https://cdn.example/poster","video_url":"https://cdn.example/4"}},
 {"node":{"display_url":"https://cdn.example/5"}}]}}`

func TestInstagramMixedCarousel(t *testing.T) {
	for _, tc := range []struct {
		name   string
		tool   bool
		files  int
		runErr error
	}{
		{"direct", false, 0, nil},
		{"tool success", true, 2, nil},
		{"tool fails on photo", true, 2, errors.New("No video formats found!")},
		{"partial output", true, 1, errors.New("video unavailable")},
		{"direct fallback", true, 0, errors.New("There is no video in this post")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var videos atomic.Int32
			w := igWorker(t, func(rw http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/p/Code/":
					serveBytes(rw, "application/json", igMixed)
				case "/1", "/3", "/5":
					serveBytes(rw, "image/jpeg", sampleJPEG+r.URL.Path)
				case "/2", "/4":
					videos.Add(1)
					serveBytes(rw, "video/mp4", sampleMP4+"direct"+r.URL.Path)
				default:
					t.Errorf("unexpected: %s", r.URL)
					http.NotFound(rw, r)
				}
			})
			calls := 0
			if tc.tool {
				w.runYtdlp = nil
				w.ytdlpPath = "/mock/yt-dlp"
				setTestFFmpegState(t, w, true)
				w.execCmd = func(ctx context.Context, bin string, args []string, dir string, maxBytes int64) error {
					calls++
					for flag, value := range map[string]string{"--playlist-items": "2,4", "-f": "bv*+ba/b/bv*", "-S": "res:1080,fps,vcodec:h264,acodec:aac,ext:mp4:m4a,tbr", "--downloader": "native"} {
						if got, _ := flagValue(args, flag); got != value {
							t.Errorf("expected %s %s, got %q", flag, value, got)
						}
					}
					if !slices.Contains(args, "--yes-playlist") || slices.Contains(args, "--no-playlist") || !slices.Contains(args, "--ignore-config") || args[len(args)-1] != igPostURL {
						t.Errorf("unexpected command: %v", args)
					}
					files := map[string]string{
						"a_4.jpg": sampleJPEG + "poster", "a_4.f32.mp4": sampleMP4 + "unmerged", "z_2.mp4.part": sampleMP4 + "partial",
						"a_4.info.json": `{"title":"Video by mira","description":"Just a child","channel":"other"}`,
					}
					if tc.files >= 1 {
						files["a_4.mp4"] = sampleMP4 + "tool/4"
					}
					if tc.files == 2 {
						files["z_2.mp4"] = sampleMP4 + "tool/2"
					}
					for name, data := range files {
						if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
							return err
						}
					}
					return tc.runErr
				}
			}
			it, _ := processPost(t, w, igPostURL, "ok")
			want := []string{"ig_mira_Code_1.jpg", "ig_mira_Code_2.mp4", "ig_mira_Code_3.jpg", "ig_mira_Code_4.mp4", "ig_mira_Code_5.jpg"}
			assertIGSlides(t, it, want...)
			assertPost(t, it, "Mira June (@mira)", "A mixed album")
			for _, pos := range []int{2, 4} {
				a := it.Attachments[pos-1]
				src := "direct"
				if tc.files == 2 || tc.files == 1 && pos == 4 {
					src = "tool"
				}
				h := sha256.Sum256([]byte(fmt.Sprintf("%s%s/%d", sampleMP4, src, pos)))
				if a.Kind != "video" || a.BlobHash != fmt.Sprintf("%x", h) {
					t.Errorf("position %d should have %s video: %+v", pos, src, a)
				}
			}
			assertIGSlides(t, arenaProcess(t, w, it), want...)
			if (tc.tool && calls != 1) || videos.Load() != int32(2-tc.files) {
				t.Errorf("tool called %d times, %d direct video requests", calls, videos.Load())
			}
		})
	}
}

func TestInstagramMultiVideo(t *testing.T) {
	var nodes, names, indexes []string
	for i := 1; i <= 12; i++ {
		nodes = append(nodes, `{"media_type":2,"image_versions2":{"candidates":[{"url":"https://cdn.example/poster"}]}}`)
		names = append(names, fmt.Sprintf("ig_mira_Code_%d.mp4", i))
		indexes = append(indexes, fmt.Sprint(i))
	}
	w := igWorker(t, func(rw http.ResponseWriter, r *http.Request) {
		if r.Host != "www.instagram.com" {
			t.Errorf("poster requested: %s", r.URL)
		}
		serveBytes(rw, "application/json", `{"user":{"username":"mira"},"carousel_media":[`+strings.Join(nodes, ",")+`]}`)
	})
	w.ytdlpPath = "/mock/yt-dlp"
	w.runYtdlp = nil
	w.execCmd = func(ctx context.Context, bin string, args []string, dir string, maxBytes int64) error {
		if got, _ := flagValue(args, "--playlist-items"); got != strings.Join(indexes, ",") || !slices.Contains(args, "--yes-playlist") || slices.Contains(args, "--no-playlist") {
			t.Errorf("incomplete playlist: %v", args)
		}
		for _, index := range indexes {
			if err := os.WriteFile(filepath.Join(dir, "clip_"+index+".mp4"), []byte(sampleMP4+index), 0600); err != nil {
				return err
			}
		}
		return nil
	}
	item, _ := processPost(t, w, igPostURL, "ok")
	assertIGSlides(t, item, names...)
	for i, a := range item.Attachments {
		if a.BlobHash != fmt.Sprintf("%x", sha256.Sum256([]byte(sampleMP4+indexes[i]))) {
			t.Errorf("wrong video at %d", i+1)
		}
	}
}

func TestInstagramBlocksPrivateDestinations(t *testing.T) {
	for _, tc := range []struct{ name, body, redirect string }{
		{"local photo", `{"carousel_media":[{"display_url":"http://127.0.0.1/cover"},{"display_url":"https://cdn.example/ok"}]}`, ""},
		{"private video", `{"media_type":2,"video_versions":[{"url":"https://192.168.0.2/internal"}]}`, ""},
		{"local hostname", `{"display_url":"https://camera.local/image.jpg"}`, ""},
		{"metadata redirect", "", "http://[::1]/private"},
		{"photo redirect", `{"display_url":"https://cdn.example/source?secret=abc"}`, "http://10.0.0.1/private"},
		{"video redirect", `{"video_url":"https://cdn.example/source"}`, "http://169.254.169.254/"},
		{"preview", `<meta property="og:image" content="http://localhost/photo.jpg">`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := igWorker(t, func(rw http.ResponseWriter, r *http.Request) {
				switch {
				case r.Host == "www.instagram.com" && tc.body != "":
					serveBytes(rw, "text/html", tc.body)
				case tc.redirect != "" && (r.Host == "www.instagram.com" || r.Host == "cdn.example" && r.URL.Path == "/source"):
					http.Redirect(rw, r, tc.redirect, http.StatusFound)
				default:
					t.Errorf("unexpected network call to %s", r.URL)
					http.Error(rw, "unexpected", 500)
				}
			})
			it, msg := processPost(t, w, igPostURL, "failed")
			assertFiles(t, it)
			if !strings.Contains(msg, "blocked") || strings.Contains(msg, "secret") {
				t.Errorf("failure: %q", msg)
			}
		})
	}
	for _, addr := range []string{"127.0.0.1:443", "instagram.com:80", "www.instagram.com.example.org:443", "fakecdninstagram.com:443", "example.org:443"} {
		if _, err := instagramDial(t.Context(), "tcp", addr); !errors.Is(err, errBlockedURL) {
			t.Errorf("did not reject %s: %v", addr, err)
		}
	}
}

func TestInstagramUnavailable(t *testing.T) {
	const og = `<meta property="og:image" content="https://cdn.example/avatar">`
	for _, tc := range []struct{ name, body, want string }{
		{"login form", og + `<form action="/accounts/login/"></form>`, "sign-in"},
		{"login title", og + `<title>Instagram • Login</title>`, "sign-in"},
		{"login redirect", "", "sign-in"},
		{"login JSON", `{"message":"login_required","status":"fail","display_url":"https://cdn.example/avatar"}`, "sign-in"},
		{"gated", og + `<script>{"xig_polaris_media":{"code":"Code","if_not_gated_logged_out":null}}</script>`, "sign-in"},
		{"private", `{"owner":{"is_private":true},"display_url":"https://cdn.example/avatar"}`, "sign-in"},
		{"other post", `{"data":{"shortcode_media":{"shortcode":"Different","display_url":"https://cdn.example/unrelated","media":{"display_url":"https://cdn.example/avatar"}}}}`, "sign-in"},
		{"cover only", og + `<script>{"shortcode_media":{"__typename":"GraphSidecar","display_url":"https://cdn.example/cover"}}</script>`, "all slides"},
		{"empty album", `{"carousel_media":[],"display_url":"https://cdn.example/cover"}`, "all slides"},
		{"rate limit", "", "rate limiting"},
		{"oversized post", `{"display_url":"https://cdn.example/avatar"}` + strings.Repeat(" ", 8<<20), "sign-in"},
		{"empty", "", "sign-in"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := igWorker(t, func(rw http.ResponseWriter, r *http.Request) {
				if r.Host != "www.instagram.com" {
					t.Errorf("unexpected request for %s", r.URL)
					http.NotFound(rw, r)
					return
				}
				switch tc.name {
				case "rate limit":
					if r.URL.Path != "/p/Code/" {
						t.Errorf("retried on 429: %s", r.URL)
					}
					rw.WriteHeader(http.StatusTooManyRequests)
				case "login redirect":
					if r.URL.Path == "/accounts/login/" {
						serveBytes(rw, "text/html", og)
						return
					}
					http.Redirect(rw, r, "https://www.instagram.com/accounts/login/", http.StatusFound)
				default:
					serveBytes(rw, "text/html", tc.body)
				}
			})
			it, msg := processPost(t, w, igPostURL, "failed")
			assertFiles(t, it)
			if !strings.Contains(msg, tc.want) {
				t.Errorf("wanted %q in %q", tc.want, msg)
			}
		})
	}
}

func TestInstagramSlideValidation(t *testing.T) {
	for _, tc := range []struct {
		name, media, mime, data, want string
		chunked                       bool
	}{
		{"login HTML", "display_url", "text/html", "<form>Log in</form>", "supported file", false},
		{"fake JPEG", "display_url", "image/jpeg", "<html>Log in</html>", "supported file", false},
		{"poster for video", "video_url", "image/jpeg", sampleJPEG, "supported file", false},
		{"file cap", "display_url", "image/jpeg", sampleJPEG + strings.Repeat("x", 1024), "max size", false},
		{"stream cap", "video_url", "video/mp4", sampleMP4 + strings.Repeat("x", 1024), "max size", true},
		{"at cap", "video_url", "video/mp4", sampleMP4 + strings.Repeat("x", 1024-len(sampleMP4)), "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := igWorker(t, func(rw http.ResponseWriter, r *http.Request) {
				if r.Host == "www.instagram.com" {
					serveBytes(rw, "application/json", fmt.Sprintf(`{"%s":"https://cdn.example/file?secret=test"}`, tc.media))
					return
				}
				rw.Header().Set("Content-Type", tc.mime)
				if tc.chunked {
					rw.(http.Flusher).Flush()
				}
				serveBytes(rw, tc.mime, tc.data)
			})
			w.maxDownloadBytes = 1024
			if tc.want == "" {
				it, _ := processPost(t, w, igPostURL, "ok")
				assertIGSlides(t, it, "ig_ig_Code_1.mp4")
			} else {
				it, msg := processPost(t, w, igPostURL, "failed")
				assertFiles(t, it)
				if !strings.Contains(msg, tc.want) || strings.Contains(msg, "secret") {
					t.Errorf("wanted %q in %q", tc.want, msg)
				}
			}
			if entries, err := os.ReadDir(w.store.TempDir); err != nil || len(entries) != 0 {
				t.Errorf("left temporary files %v: %v", entries, err)
			}
		})
	}
}

func TestInstagramRetryRestoresOrder(t *testing.T) {
	var requests, good atomic.Int32
	w := igWorker(t, func(rw http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/p/Code/":
			n := requests.Add(1)
			serveBytes(rw, "application/json", fmt.Sprintf(`{"user":{"username":"mira.j"},"carousel_media":[
			{"display_url":"https://cdn.example/one?token=%[1]d"},
			{"video_url":"https://cdn.example/two?token=%[1]d"},
			{"display_url":"https://cdn.example/three?token=%[1]d"}]}`, n))
		case "/one", "/three":
			good.Add(1)
			serveBytes(rw, "image/jpeg", sampleJPEG+r.URL.Path)
		case "/two":
			if r.URL.Query().Get("token") == "1" {
				http.NotFound(rw, r)
				return
			}
			serveBytes(rw, "video/mp4", sampleMP4)
		default:
			t.Error(r.URL)
			http.NotFound(rw, r)
		}
	})
	it, msg := processPost(t, w, igPostURL, "failed")
	if !strings.Contains(msg, "slide 2 of 3") || strings.Contains(msg, "token") {
		t.Errorf("unhelpful error %q", msg)
	}
	want := []string{"ig_mira.j_Code_1.jpg", "ig_mira.j_Code_2.mp4", "ig_mira.j_Code_3.jpg"}
	assertFiles(t, it, want[0], want[2])
	cover := it.Links[0].ImageBlobHash
	if cover == "" || it.Attachments[1].Metadata["source_position"] != float64(3) {
		t.Fatal("lost cover or position")
	}
	w.ytdlpPath = "/mock/yt-dlp"
	w.runYtdlp = func(ctx context.Context, bin, raw, dir string) error {
		return os.WriteFile(filepath.Join(dir, "clip_2.mp4"), []byte(sampleMP4+"retry"), 0600)
	}
	it = arenaProcess(t, w, it)
	assertIGSlides(t, it, want...)
	if it.Links[0].ImageBlobHash != cover || good.Load() != 2 {
		t.Fatal("retry lost the cover or fetched saved slides")
	}
}

func TestInstagramLimitsAndDuplicates(t *testing.T) {
	for _, tc := range []struct {
		count, expected int
		status          string
	}{
		{20, 20, "ok"}, {21, 21, "failed"}, {2, 4, "failed"},
	} {
		t.Run(fmt.Sprintf("%d of %d", tc.count, tc.expected), func(t *testing.T) {
			var nodes, names []string
			for i := 1; i <= tc.count; i++ {
				nodes = append(nodes, fmt.Sprintf(`{"display_url":"https://cdn.example/%d"}`, i))
				if i < 20 {
					names = append(names, fmt.Sprintf("ig_ig_Code_%d.jpg", i))
				}
			}
			w := igWorker(t, func(rw http.ResponseWriter, r *http.Request) {
				if r.Host == "www.instagram.com" {
					serveBytes(rw, "application/json", fmt.Sprintf(`{"carousel_media_count":%d,"carousel_media":[%s]}`, tc.expected, strings.Join(nodes, ",")))
				} else {
					path := r.URL.Path
					if path == "/20" {
						path = "/1"
					}
					serveBytes(rw, "image/jpeg", sampleJPEG+path)
				}
			})
			it, msg := processPost(t, w, igPostURL, tc.status)
			if tc.count > 20 {
				assertFiles(t, it)
				if !strings.Contains(msg, "20") {
					t.Error(msg)
				}
				return
			}
			assertIGSlides(t, it, names...)
			if tc.count < tc.expected && !strings.Contains(msg, "all slides") {
				t.Error(msg)
			}
		})
	}
}

func TestInstagramVideoFallback(t *testing.T) {
	const url = "https://www.instagram.com/reel/Code/"
	for _, tc := range []struct{ name, data, want string }{
		{"metadata only", sampleMP4, ""},
		{"file too large", sampleMP4 + strings.Repeat("x", 1024), "max size"},
		{"disguised HTML", "<html>sign in</html>", "playable video"},
		{"missing", "", "playable video"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := igWorker(t, func(rw http.ResponseWriter, r *http.Request) {
				if r.Host != "www.instagram.com" {
					t.Error("fetched a poster")
				}
				serveBytes(rw, "text/html", `<meta property="og:image" content="https://cdn.example/poster">`)
			})
			w.maxDownloadBytes = 1024
			w.ytdlpPath = "/mock/yt-dlp"
			w.runYtdlp = func(ctx context.Context, bin, raw, dir string) error {
				if raw != url {
					t.Errorf("incorrect URL %s", raw)
				}
				if err := os.WriteFile(filepath.Join(dir, "Code_1.info.json"), []byte(`{"title":"Reel by mira","channel":"mira","uploader":"Mira June","uploader_id":"123","description":"Full reel caption"}`), 0600); err != nil {
					return err
				}
				if tc.data == "" {
					return errors.New("login required")
				}
				return os.WriteFile(filepath.Join(dir, "Code_1.mp4"), []byte(tc.data), 0600)
			}
			if tc.want == "" {
				it, _ := processPost(t, w, url, "ok")
				assertIGSlides(t, it, "ig_mira_Code_1.mp4")
				assertPost(t, it, "Mira June (@mira)", "Full reel caption")
			} else {
				it, msg := processPost(t, w, url, "failed")
				assertFiles(t, it)
				if !strings.Contains(msg, tc.want) {
					t.Errorf("wanted %q in %q", tc.want, msg)
				}
			}
			if files, err := os.ReadDir(w.store.TempDir); err != nil || len(files) > 0 {
				t.Errorf("video staging files remain: %v %v", files, err)
			}
		})
	}
}

func TestInstagramIncompletePreviews(t *testing.T) {
	const preview = `<meta property="og:image" content="https://cdn.example/cover"><meta property="og:title" content="An album">`
	for _, tc := range []struct{ name, raw, embed, tool string }{
		{"requested another slide", igPostURL + "?img_index=4", "", ""},
		{"embed is a login page", igPostURL, `<title>Login • Instagram</title>`, ""},
		{"tool sees login", igPostURL, "", "Instagram requires login"},
		{"tool sees rate limit", igPostURL, "", "HTTP Error 429: Too Many Requests"},
		{"playlist without formats", igPostURL, "", "No video formats found!"},
		{"incomplete video playlist", igPostURL, "", "partial"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := igWorker(t, func(rw http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/p/Code/":
					serveBytes(rw, "text/html", preview)
				case "/p/Code/embed/captioned/":
					serveBytes(rw, "text/html", tc.embed)
				case "/cover":
					serveBytes(rw, "image/jpeg", sampleJPEG)
				default:
					t.Error(r.URL)
					http.NotFound(rw, r)
				}
			})
			if tc.tool != "" {
				w.ytdlpPath = "/mock/yt-dlp"
				w.runYtdlp = func(ctx context.Context, bin, raw, dir string) error {
					if tc.tool == "partial" {
						if err := os.WriteFile(filepath.Join(dir, "z_1.info.json"), []byte(`{"playlist_count":4,"title":"A video"}`), 0600); err != nil {
							return err
						}
						return os.WriteFile(filepath.Join(dir, "z_1.mp4"), []byte(sampleMP4), 0600)
					}
					return errors.New(tc.tool)
				}
			}
			it, msg := processPost(t, w, tc.raw, "failed")
			if tc.tool == "partial" {
				assertFiles(t, it, "ig_ig_Code_1.mp4")
			} else if tc.tool == "No video formats found!" || strings.Contains(tc.raw, "img_index") {
				assertFiles(t, it, "ig_ig_Code_1.jpg")
			} else {
				assertFiles(t, it)
			}
			if !strings.Contains(msg, "Instagram") && !strings.Contains(msg, "rate limiting") {
				t.Errorf("unclear message %q", msg)
			}
		})
	}
}

func TestInstagramMediaSelection(t *testing.T) {
	for _, tc := range []struct{ name, raw, want string }{
		{"unknown original dimensions", `{"display_url":"https://cdn.example/original","display_resources":[{"src":"https://cdn.example/crop","config_width":640,"config_height":640}]}`, "original"},
		{"known larger version", `{"display_url":"https://cdn.example/crop","display_resources":[{"src":"https://cdn.example/original","config_width":1440,"config_height":1800},{"src":"https://cdn.example/crop","config_width":640,"config_height":800}]}`, "original"},
		{"undimensioned candidates", `{"image_versions2":{"candidates":[{"url":"https://cdn.example/original"},{"url":"https://cdn.example/tiny"}]}}`, "original"},
		{"video not preview", `{"video_url":"https://cdn.example/video","video_versions":[{"url":"https://cdn.example/low","width":360,"height":640}],"image_versions2":{"candidates":[{"url":"https://cdn.example/poster"}]}}`, "video"},
		{"Polaris root", `{"require":[["PolarisPostRoot","load",[],[{"media":{"code":"Code","display_url":"https://cdn.example/original"}}]]]}`, "original"},
		{"additional info", `window.__additionalDataLoaded('/p/Code/',{"items":[{"code":"Code","display_url":"https://cdn.example/original"}]});`, "original"},
		{"ignored unrelated", `{"data":{"suggested":{"media":{"display_url":"https://cdn.example/unrelated"}}}}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := readInstagramJSON(tc.raw, "Code")
			if tc.want == "" {
				if len(p.Slides) > 0 {
					t.Error("unrelated media", p)
				}
			} else if len(p.Slides) != 1 || p.Slides[0].URL != "https://cdn.example/"+tc.want {
				t.Errorf("expected %s: %+v", tc.want, p)
			}
		})
	}
}

func TestInstagramLazyVideoSetup(t *testing.T) {
	w := igWorker(t, func(rw http.ResponseWriter, r *http.Request) {
		if r.Host != "www.instagram.com" {
			t.Errorf("unexpected poster request %s", r.URL)
		}
		serveBytes(rw, "application/json", `{"media_type":2,"user":{"username":"mira"},"title":"Winter","caption":{"text":"First snow"},"display_url":"https://cdn.example/poster"}`)
	})
	var setup, runs int
	var idle net.Conn
	w.runYtdlp = nil
	w.SetEnsureTools(func(context.Context) error {
		setup++
		w.ytdlpPath = "/mock/yt-dlp"
		return nil
	})
	w.execCmd = func(ctx context.Context, bin string, args []string, dir string, maxBytes int64) error {
		runs++
		raw, _ := flagValue(args, "--proxy")
		u, err := url.Parse(raw)
		if err != nil || u.Scheme != "socks5h" || u.Hostname() != "127.0.0.1" || u.User == nil {
			t.Fatal("missing checked loopback proxy")
		}
		if password, _ := u.User.Password(); password == "" {
			t.Fatal("anonymous proxy")
		}
		idle, err = net.DialTimeout("tcp", u.Host, 2*time.Second)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dir, "Code_1.mp4"), []byte(sampleMP4), 0600)
	}
	it := capturePost(t, w, "https://www.instagram.com/mira/reel/Code/")
	if idle == nil {
		t.Fatal("downloader did not start")
	}
	defer idle.Close()
	assertIGSlides(t, it, "ig_mira_Code_1.mp4")
	assertPost(t, it, "@mira · Winter", "First snow")
	if err := idle.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := idle.Read(make([]byte, 1)); err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
		t.Errorf("proxy connection still open: %v", err)
	}
	assertIGSlides(t, arenaProcess(t, w, it), "ig_mira_Code_1.mp4")
	if setup != 1 || runs != 1 {
		t.Errorf("setup %d, runs %d", setup, runs)
	}
}

func TestInstagramConflictingPreviews(t *testing.T) {
	const poster = `<div class="Embed" data-media-type="GraphImage"><img class="EmbeddedMediaImage" src="https://cdn.example/poster"></div>`
	const video = `<meta property="og:video" content="https://cdn.example/video">`
	for _, tc := range []struct{ name, body, embed, want string }{
		{"missing playback URL", `{"is_video":true,"display_url":"https://cdn.example/poster"}`, poster, "failed"},
		{"video metadata", video, poster, "ok"},
		{"embed missing URL", video, `<div class="Embed" data-media-type="GraphVideo"></div>`, "ok"},
		{"login with media", `<title>Log in • Instagram</title><script>{"media":{"display_url":"https://cdn.example/poster"}}</script>`, "", "failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := igWorker(t, func(rw http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/p/Code/":
					serveBytes(rw, "text/html", tc.body)
				case "/p/Code/embed/captioned/":
					serveBytes(rw, "text/html", tc.embed)
				case "/video":
					serveBytes(rw, "video/mp4", sampleMP4)
				default:
					t.Error("unexpected poster", r.URL)
					http.NotFound(rw, r)
				}
			})
			w.SetEnsureTools(nil)
			it, _ := processPost(t, w, igPostURL, tc.want)
			if tc.want == "ok" {
				assertIGSlides(t, it, "ig_ig_Code_1.mp4")
			} else {
				assertFiles(t, it)
			}
		})
	}
}
