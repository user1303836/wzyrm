package xdl

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/model"
)

const (
	samplePNG  = "\x89PNG\r\n\x1a\ncontents"
	sampleJPEG = "\xff\xd8\xff\xe0image"
	sampleWAV  = "RIFF\x24\x00\x00\x00WAVEdata"
	samplePDF  = "%PDF-1.7\nsample\n%%EOF"
	sampleMP4  = "\x00\x00\x00\x18ftypisom\x00\x00\x02\x00isom"
	sampleMP3  = "ID3\x03\x00\x00\x00\x00\x00\x00sample"
)

type fixtureTransport struct{ server *url.URL }

func (f fixtureTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.Host = req.URL.Host
	clone.URL.Scheme, clone.URL.Host = f.server.Scheme, f.server.Host
	resp, err := http.DefaultTransport.RoundTrip(clone)
	if resp != nil {
		resp.Request = req
	}
	return resp, err
}

func fixtureWorker(t *testing.T, h http.HandlerFunc) *Worker {
	t.Helper()
	server := httptest.NewServer(h)
	t.Cleanup(server.Close)
	u, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	w, _, _, _ := newTestWorkerEnv(t)
	w.client.Transport = fixtureTransport{u}
	return w
}

func capturePost(t *testing.T, w *Worker, body string) *model.Item {
	t.Helper()
	return arenaProcess(t, w, arenaPost(t, w, body))
}

func serveBytes(w http.ResponseWriter, mt, body string) {
	w.Header().Set("Content-Type", mt)
	_, _ = io.WriteString(w, body)
}

func TestDownloadsAcrossChannelMerge(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	started, resume := make(chan struct{}), make(chan struct{})
	w := fixtureWorker(t, func(rw http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/loop.wav":
			close(started)
			select {
			case <-resume:
			case <-ctx.Done():
				return
			}
			serveBytes(rw, "audio/wav", sampleWAV)
		case "/api/query":
			serveBytes(rw, "application/atom+xml", `<feed><entry><id>https://arxiv.org/abs/1706.03762v2</id><title>Paper</title></entry></feed>`)
		case "/pdf/1706.03762v2.pdf":
			serveBytes(rw, "application/pdf", samplePDF)
		case "/lin/plates":
			serveBytes(rw, "text/html", `<script>data.push({"data":{"cluster":{"name":"Prints","id":12},"clusterConnections":{"items":[{"element":{"id":42,"media":{"url":"https://cdn.cosmos.so/art"},"multipleMedia":[{"url":"https://cdn.cosmos.so/art"},{"url":"https://cdn.cosmos.so/last"}]}}],"meta":{}}}})</script>`)
		case "/art", "/last":
			serveBytes(rw, "image/jpeg", sampleJPEG+r.URL.Path)
		case "/people/Mira/sounds/42/":
			serveBytes(rw, "text/html", `<meta property="og:title" content="Wind.wav by Mira"><div id="share-link" data-static-file-url="https://cdn.example.org/hq.mp3"></div>`)
		case "/hq.mp3":
			serveBytes(rw, "audio/mpeg", sampleMP3)
		default:
			t.Errorf("unexpected URL %s", r.URL)
			http.NotFound(rw, r)
		}
	})
	item := arenaPost(t, w, "https://cdn.example.org/loop.wav https://arxiv.org/abs/1706.03762 https://www.cosmos.so/lin/plates https://freesound.org/people/Mira/sounds/42/")
	other, err := w.db.GetChannel(ctx, "notes")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		w.ProcessItem(ctx, item.ID)
	}()
	select {
	case <-started:
	case <-done:
		t.Fatal("worker did not request the direct file")
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	unlock := w.store.BeginRemoval()
	merge, _, _, err := w.db.MergeChannels(ctx, db.MergeChannelsInput{
		SourceChannelIDs: []string{item.ChannelID, other.ID}, Name: "Archives",
	}, "test")
	unlock()
	if err != nil {
		t.Fatal(err)
	}
	target := merge.TargetChannel
	sub := w.bus.Subscribe([]string{target.ID}, 32)
	close(resume)
	<-done
	w.bus.Unsubscribe(sub)
	fresh, err := w.db.GetItem(ctx, item.ID)
	if err != nil || fresh.ChannelID != target.ID {
		t.Fatalf("merged post = %+v, %v", fresh, err)
	}
	assertFiles(t, fresh, "loop.wav", "1706.03762v2.pdf", "Cosmos 42.jpg", "Cosmos 42-2.jpg", "Wind.mp3")
	for _, a := range fresh.Attachments {
		path := w.store.ViewSymlinkPath(target.Slug, a.BlobHash, "", a.Filename, a.CreatedAt)
		if !w.store.ViewsEnabled() {
			path, _ = w.store.OriginalLocalPath(a.BlobHash)
		}
		if _, err := os.Stat(path); err != nil {
			t.Error(err)
		}
	}
	if _, err := os.Stat(filepath.Join(w.store.ViewsDir, item.ChannelSlug)); !os.IsNotExist(err) {
		t.Errorf("retired view directory exists: %v", err)
	}
	var finished []string
	for ev := range sub.C {
		if ev.Type == "xdl.finished" {
			p := ev.Payload.(map[string]any)
			if p["status"] != "ok" {
				t.Errorf("unexpected completion: %v", p)
			}
			finished = append(finished, p["platform"].(string))
		}
	}
	if strings.Join(finished, " ") != "direct arxiv cosmos freesound" {
		t.Errorf("merged channel received completions for %v", finished)
	}
}

func TestDirectAVIFCompatibleBrand(t *testing.T) {
	const box = "\x00\x00\x00\x18ftypmif1\x00\x00\x00\x00miaf"
	for _, tc := range []struct{ data, want string }{
		{box + "avif", ".avif"}, {box + "avis", ".avif"},
		{box + "heicavif", ""}, {box + "avi", ""},
	} {
		if got := sniffFile([]byte(tc.data), "image/avif", ".avif"); got != tc.want {
			t.Errorf("type for %q = %q, want %q", tc.data, got, tc.want)
		}
	}
}

func TestDirectFileTypes(t *testing.T) {
	epub := "PK\x03\x04" + strings.Repeat("\x00", 22) + "\x08\x00\x00\x00mimetypeapplication/epub+zip"
	cases := []struct{ ext, kind, data string }{
		{"png", "image", samplePNG}, {"jpeg", "image", sampleJPEG}, {"jpg", "image", sampleJPEG},
		{"gif", "image", "GIF89a..."}, {"webp", "image", "RIFF\x00\x00\x00\x00WEBP"},
		{"avif", "image", "\x00\x00\x00\x18ftypavif"}, {"svg", "image", `<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg"><path d="M0 0"/></svg>`},
		{"wav", "audio", sampleWAV}, {"mp3", "audio", sampleMP3}, {"flac", "audio", "fLaCdata"},
		{"aiff", "audio", "FORM\x00\x00\x00\x00AIFF"}, {"ogg", "audio", "OggS\x00vorbis"}, {"opus", "audio", "OggS\x00OpusHead"},
		{"m4a", "audio", "\x00\x00\x00\x18ftypM4A "}, {"mp4", "video", sampleMP4},
		{"mov", "video", "\x00\x00\x00\x18ftypqt  "}, {"webm", "video", "\x1a\x45\xdf\xa3\x84webm"},
		{"pdf", "document", samplePDF}, {"epub", "document", epub}, {"psd", "file", "8BPS\x00\x01image"},
		{"mid", "file", "MThd\x00\x00\x00\x06notes"}, {"midi", "file", "MThd\x00\x00\x00\x06notes"},
		{"woff", "file", "wOFFfont"}, {"woff2", "file", "wOF2font"}, {"otf", "file", "OTTOfont"}, {"ttf", "file", "\x00\x01\x00\x00font"},
	}
	payloads := map[string]string{}
	for _, tc := range cases {
		payloads["/Original name."+tc.ext] = tc.data
	}
	w := fixtureWorker(t, func(rw http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.RawQuery != "ex=abc%2Fxyz" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
		}
		serveBytes(rw, "application/octet-stream", payloads[r.URL.Path])
	})
	for _, tc := range cases {
		t.Run(tc.ext, func(t *testing.T) {
			raw := "https://cdn.example.org/Original%20name." + tc.ext + "?ex=abc%2Fxyz"
			p := capturePost(t, w, raw+" "+raw+"#part")
			if len(p.Attachments) != 1 {
				t.Fatalf("got %d attachments", len(p.Attachments))
			}
			a := p.Attachments[0]
			if a.Kind != tc.kind || a.MimeType != fileTypes["."+tc.ext] || a.Filename != "Original name."+tc.ext {
				t.Fatalf("attachment %+v", a)
			}
			f, _, err := w.store.Store.Open(t.Context(), a.BlobHash)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			b, err := io.ReadAll(f)
			if err != nil || string(b) != tc.data {
				t.Fatalf("bytes %q, error %v", b, err)
			}
		})
	}
}

func TestDirectProbeAndFilename(t *testing.T) {
	var gets, heads atomic.Int32
	w := fixtureWorker(t, func(rw http.ResponseWriter, r *http.Request) {
		if r.Method == "HEAD" {
			heads.Add(1)
		} else {
			gets.Add(1)
		}
		switch r.URL.Path {
		case "/article":
			if r.Method != "HEAD" {
				t.Error("downloaded article")
			}
			serveBytes(rw, "text/html; charset=UTF-8", "<html>news</html>")
		case "/get":
			if r.URL.Query().Get("download") != "1" {
				t.Error("lost query")
			}
			rw.Header().Set("Content-Disposition", "attachment; filename*=UTF-8''..%2FDrum%20loop.wav")
			serveBytes(rw, "audio/x-wav", sampleWAV)
		case "/signed":
			if r.Method == "HEAD" {
				rw.WriteHeader(405)
				return
			}
			http.Redirect(rw, r, "https://assets.example.org/Kit%20Book.pdf", 302)
		case "/Kit Book.pdf":
			if r.Referer() != "" {
				t.Error("forwarded signed URL")
			}
			serveBytes(rw, "application/pdf", samplePDF)
		case "/empty":
			serveBytes(rw, "font/woff2", "wOF2font")
		default:
			t.Errorf("unexpected request %s", r.URL)
		}
	})
	p := capturePost(t, w, "https://example.org/article https://example.org/get?download=1 https://example.org/signed https://example.org/empty")
	if heads.Load() != 4 || gets.Load() != 4 || len(p.Attachments) != 3 {
		t.Fatalf("heads %d, gets %d: %+v", heads.Load(), gets.Load(), p.Attachments)
	}
	for i, n := range []string{"Drum loop.wav", "Kit Book.pdf", "empty.woff2"} {
		if p.Attachments[i].Filename != n {
			t.Fatalf("wrong filename: %+v", p.Attachments[i])
		}
	}
}

func TestDirectProbeProgress(t *testing.T) {
	w := fixtureWorker(t, func(rw http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/news":
			if r.Method == "HEAD" {
				rw.WriteHeader(405)
				return
			}
			serveBytes(rw, "text/html", "<html>Story</html>")
		case "/text":
			serveBytes(rw, "text/plain", "A regular page")
		case "/feed", "/large":
			if r.Method != "HEAD" {
				t.Error("unnecessary GET", r.URL)
			}
			if r.URL.Path == "/feed" {
				serveBytes(rw, "application/rss+xml", "<rss/>")
				return
			}
			rw.Header().Set("Content-Type", "application/pdf")
			rw.Header().Set("Content-Length", "1025")
		case "/ok":
			serveBytes(rw, "application/octet-stream", samplePDF)
		default:
			t.Error(r.URL)
		}
	})
	w.maxDownloadBytes = 1024
	for _, tc := range []struct{ path, status string }{
		{"/news", ""}, {"/text", ""}, {"/feed", ""}, {"/large", "failed"}, {"/ok", "ok"},
	} {
		sub := w.bus.Subscribe(nil, 16)
		p := capturePost(t, w, "https://example.org"+tc.path)
		w.bus.Unsubscribe(sub)
		var progress []string
		for ev := range sub.C {
			if ev.Type == "xdl.started" {
				progress = append(progress, "started")
			} else if ev.Type == "xdl.finished" {
				progress = append(progress, ev.Payload.(map[string]any)["status"].(string))
			}
		}
		if tc.status == "" && len(progress) != 0 || tc.status != "" && strings.Join(progress, " ") != "started "+tc.status {
			t.Errorf("%s progress %v", tc.path, progress)
		}
		if tc.status == "ok" {
			assertFiles(t, p, "ok.pdf")
		} else {
			assertFiles(t, p)
		}
	}
}

func TestDirectRejections(t *testing.T) {
	for _, c := range []struct{ name, ct, data string }{
		{"masquerade.pdf", "application/pdf", "<!DOCTYPE html>Login"},
		{"bad.wav", "audio/wav", "<html>Cloudflare</html>"},
		{"bad.png", "application/octet-stream", "<html>challenge</html>"},
		{"login.jpg", "text/html", sampleJPEG},
		{"mismatch.png", "image/jpeg", samplePNG}, {"mismatch.pdf", "application/octet-stream", sampleWAV},
		{"bad.epub", "application/zip", "PK\x03\x04other"},
		{"bad.svg", "image/svg+xml", "<html><svg/></html>"},
		{"bad.svg", "image/svg+xml", "<svg><script>alert(1)</script></svg>"},
		{"bad.svg", "image/svg+xml", `<svg onload="alert(1)"/>`},
		{"bad.svg", "image/svg+xml", `<svg><a href="java&#x73;cript:alert(1)"/></svg>`},
		{"bad.svg", "image/svg+xml", `<!DOCTYPE svg [<!ENTITY e SYSTEM "file:///test">]><svg>&e;</svg>`},
		{"bad.svg", "image/svg+xml", "<svg><path></svg>"},
		{"bad.svg", "image/svg+xml", "<svg/><svg/>"},
		{"bad.svg", "image/svg+xml", "<svg>" + strings.Repeat(" ", 3<<20) + "</svg>"},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := fixtureWorker(t, func(rw http.ResponseWriter, r *http.Request) { serveBytes(rw, c.ct, c.data) })
			if p := capturePost(t, w, "https://example.org/"+c.name); len(p.Attachments) != 0 {
				t.Errorf("unsafe file saved: %+v", p.Attachments)
			}
		})
	}
}

func TestDirectLimits(t *testing.T) {
	w := fixtureWorker(t, func(rw http.ResponseWriter, r *http.Request) {
		rw.Header().Set("Content-Type", "application/pdf")
		switch r.URL.Path {
		case "/known.pdf":
			rw.Header().Set("Content-Length", "99999")
		case "/chunked.pdf":
			rw.(http.Flusher).Flush()
		}
		_, _ = fmt.Fprint(rw, samplePDF+strings.Repeat("x", 2048))
	})
	p := arenaPost(t, w, "https://example.org/known.pdf")
	for _, name := range []string{"known", "chunked"} {
		_, err := w.downloadFile(t.Context(), p, remoteFile{URL: "https://example.org/" + name + ".pdf"}, map[string]bool{}, 1024)
		if !errors.Is(err, errDownloadLimit) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if entries, err := os.ReadDir(w.store.TempDir); err != nil || len(entries) != 0 {
		t.Errorf("temporary files: %v %v", entries, err)
	}
	if a, err := w.downloadFile(t.Context(), p, remoteFile{URL: "https://example.org/exact.pdf"}, map[string]bool{}, int64(len(samplePDF)+2048)); err != nil || a == nil {
		t.Errorf("exact limit: %v %v", a, err)
	}
}

func TestDirectSSRF(t *testing.T) {
	for _, raw := range []string{"http://localhost/x", "http://127.0.0.1/x", "http://10.2.1.1/", "http://[::1]/", "http://[::ffff:127.0.0.1]/", "http://169.254.169.254/latest/meta-data", "http://100.100.100.200/", "http://[fe80::1%25en0]/", "file:///bad", "https://u:p@example.com/x"} {
		t.Run(raw, func(t *testing.T) {
			w := fixtureWorker(t, func(rw http.ResponseWriter, r *http.Request) {
				switch r.Host {
				case "public.example.org":
					http.Redirect(rw, r, "https://cdn.example.org/next", 302)
				case "cdn.example.org":
					http.Redirect(rw, r, raw, 307)
				default:
					t.Errorf("redirect reached %q", r.Host)
				}
			})
			for _, addr := range []string{raw, "https://public.example.org/file.pdf"} {
				if _, err := w.request(t.Context(), "GET", addr, nil); !errors.Is(err, errBlockedURL) {
					t.Errorf("%s: %v", addr, err)
				}
			}
		})
	}
	for _, addr := range []string{"127.0.0.1:0", "[::1]:0", "169.254.169.254:0", "10.2.3.4:0"} {
		if _, err := safeDialContext(context.Background(), "tcp", addr); err == nil || !strings.Contains(err.Error(), "blocked") {
			t.Errorf("%q %v", addr, err)
		}
	}
}

func TestDirectSettingsAndOwnership(t *testing.T) {
	var requests atomic.Int32
	w := fixtureWorker(t, func(rw http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		serveBytes(rw, "image/png", samplePNG)
	})
	ctx := t.Context()
	prefs := func(values map[string]any) {
		t.Helper()
		if _, _, err := w.db.UpdateUserPrefs(ctx, values, "test"); err != nil {
			t.Fatal(err)
		}
	}
	prefs(map[string]any{PrefKeyAutoDownloadXMedia: false, PrefKeyMediaPlatforms: map[string]bool{"youtube": false}})
	if s := w.Settings(ctx); !s.AutoDownloadDirectFiles || s.Platforms["youtube"] || s.Platforms["x"] {
		t.Fatalf("legacy settings: %+v", s)
	}
	raw := "https://example.org/test.png https://youtu.be/image.png"
	for _, p := range []map[string]any{
		{PrefKeyAutoDownloadMedia: false},
		{PrefKeyAutoDownloadMedia: true, PrefKeyAutoDownloadDirectFiles: false},
	} {
		prefs(p)
		capturePost(t, w, raw)
	}
	if requests.Load() != 0 {
		t.Fatal("disabled downloads sent requests")
	}
	prefs(map[string]any{PrefKeyAutoDownloadDirectFiles: true})
	item := capturePost(t, w, raw)
	if requests.Load() != 1 || len(item.Attachments) != 1 {
		t.Fatal("platform disabled but file not independent")
	}
	if len(arenaProcess(t, w, item).Attachments) != 1 {
		t.Fatal("retry duplicated content")
	}
	if cleanFilename(`..\x\safe?.png`) != "safe_.png" {
		t.Error("unsafe filename")
	}
}
