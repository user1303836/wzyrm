package unfurl

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"golang.org/x/net/html"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/model"
)

func encodePNG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

func encodeJPEG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}); err != nil {
		t.Fatalf("jpeg.Encode: %v", err)
	}
	return buf.Bytes()
}

func encodeGIF(t *testing.T, w, h int) []byte {
	t.Helper()
	pal := color.Palette{color.White, color.Black}
	img := image.NewPaletted(image.Rect(0, 0, w, h), pal)
	var buf bytes.Buffer
	if err := gif.Encode(&buf, img, nil); err != nil {
		t.Fatalf("gif.Encode: %v", err)
	}
	return buf.Bytes()
}

func makeMinimalAVIF(w, h uint32) []byte {
	// Minimal ISO BMFF: ftyp(avif) + meta(iprp(ipco(ispe)))
	var ispe bytes.Buffer
	_ = binary.Write(&ispe, binary.BigEndian, uint32(20))
	ispe.WriteString("ispe")
	_ = binary.Write(&ispe, binary.BigEndian, uint32(0)) // version+flags
	_ = binary.Write(&ispe, binary.BigEndian, w)
	_ = binary.Write(&ispe, binary.BigEndian, h)

	wrap := func(typ string, fullBox bool, payload []byte) []byte {
		extra := 0
		if fullBox {
			extra = 4
		}
		var b bytes.Buffer
		_ = binary.Write(&b, binary.BigEndian, uint32(8+extra+len(payload)))
		b.WriteString(typ)
		if fullBox {
			_ = binary.Write(&b, binary.BigEndian, uint32(0))
		}
		b.Write(payload)
		return b.Bytes()
	}

	ipco := wrap("ipco", false, ispe.Bytes())
	iprp := wrap("iprp", false, ipco)
	meta := wrap("meta", true, iprp)

	var ftyp bytes.Buffer
	_ = binary.Write(&ftyp, binary.BigEndian, uint32(24))
	ftyp.WriteString("ftyp")
	ftyp.WriteString("avif")
	_ = binary.Write(&ftyp, binary.BigEndian, uint32(0))
	ftyp.WriteString("mif1")
	ftyp.WriteString("avif")

	return append(ftyp.Bytes(), meta...)
}

func TestExtractMarkdownImageURLs(t *testing.T) {
	md := strings.Join([]string{
		"Intro ![Fig 1](https://cdn.example/one.png) and duplicate ![Again](https://cdn.example/one.png).",
		"Inline code `![skip](https://cdn.example/inline-code.png)` should not match.",
		"```md",
		"![in-fence](https://cdn.example/fenced.png)",
		"",
		"```",
		"inner block",
		"```",
		"",
		"![after-inner-fence](https://cdn.example/still-fenced.png)",
		"```",
		"[![Cover](https://cdn.example/cover_(1).jpg)](https://example.org/page)",
		"![Bad](javascript:alert(1)) ![Data](data:image/png;base64,abc)",
		"![Fig 2](https://cdn.example/two.svg)",
	}, "\n")

	got := ExtractMarkdownImageURLs(md, 40)
	want := []string{
		"https://cdn.example/one.png",
		"https://cdn.example/cover_(1).jpg",
		"https://cdn.example/two.svg",
	}
	if len(got) != len(want) {
		t.Fatalf("ExtractMarkdownImageURLs got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("url[%d] = %q, want %q", i, got[i], want[i])
		}
	}

	// Verify per-article cap enforcement.
	var many strings.Builder
	for i := 0; i < 60; i++ {
		fmt.Fprintf(&many, "![f%d](https://cdn.example/%d.png)\n\n", i, i)
	}
	capped := ExtractMarkdownImageURLs(many.String(), maxArticleImages)
	if len(capped) != maxArticleImages {
		t.Fatalf("expected cap %d, got %d", maxArticleImages, len(capped))
	}
}

func TestPickSrcsetURL(t *testing.T) {
	base, _ := url.Parse("https://www.paradigm.xyz/writing/liquid-software")
	srcset := "https://images.ctfassets.net/img.png?w=480 480w, https://images.ctfassets.net/img.png?w=800 800w, https://images.ctfassets.net/img.png?w=1600 1600w, https://images.ctfassets.net/img.png?w=4000 4000w"
	if got := pickSrcsetURL(srcset, base); got != "https://images.ctfassets.net/img.png?w=1600" {
		t.Fatalf("got %q, want 1600w candidate", got)
	}

	cloudinary := "https://res.cloudinary.com/demo/image/upload/w_600,q_auto/diagram.png 600w, https://res.cloudinary.com/demo/image/upload/w_1400,q_auto/diagram.png 1400w"
	if got := pickSrcsetURL(cloudinary, base); got != "https://res.cloudinary.com/demo/image/upload/w_1400,q_auto/diagram.png" {
		t.Fatalf("cloudinary comma URL failed: %q", got)
	}
}

func TestCacheArticleImagesValidationTransparencyAndIsolation(t *testing.T) {
	ctx := context.Background()
	w, database, _ := newTestUnfurlEnv(t)

	// 1. Opaque RGBA dark screenshot (should NOT trigger light diagram mat).
	opaqueDark := image.NewNRGBA(image.Rect(0, 0, 120, 80))
	for y := 0; y < 80; y++ {
		for x := 0; x < 120; x++ {
			opaqueDark.SetNRGBA(x, y, color.NRGBA{R: 20, G: 22, B: 28, A: 255})
		}
	}
	opaquePNG := encodePNG(t, opaqueDark)

	// 2. Transparent black-ink diagram PNG (MUST trigger Transparent=true for dark-mode legibility!).
	transDiag := image.NewNRGBA(image.Rect(0, 0, 160, 90))
	for x := 10; x < 150; x++ {
		transDiag.SetNRGBA(x, 45, color.NRGBA{R: 12, G: 12, B: 14, A: 255})
	}
	transPNG := encodePNG(t, transDiag)

	// 3. Valid JPEG photo.
	jpgBytes := encodeJPEG(t, opaqueDark)

	// 4. Valid GIF diagram.
	gifBytes := encodeGIF(t, 64, 48)

	// 5. Valid SVG diagram with viewBox.
	svgBytes := []byte(`<?xml version="1.0" encoding="UTF-8"?><svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 420 180"><rect width="400" height="160" fill="none" stroke="#111"/></svg>`)

	// 6. Valid AVIF.
	avifBytes := makeMinimalAVIF(320, 180)

	// 7. 1x1 tracking pixel PNG (MUST be skipped).
	pixelPNG := encodePNG(t, image.NewNRGBA(image.Rect(0, 0, 1, 1)))

	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/post":
			rw.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprintf(rw, `<!doctype html><html><head><title>Diagrams</title></head><body><article>
				<p>A thorough technical essay about inline figures, transparent vector diagrams, and local archival storage so readers never rely on external CDNs.</p>
				<figure><img src="/opaque.png" alt="Dark UI screenshot"></figure>
				<figure><img src="/diagram.png" alt="System topology"></figure>
				<figure><img src="/photo.jpg" alt="Hardware photo"></figure>
				<figure><img src="/anim.gif" alt="State machine"></figure>
				<figure><img src="/vector.svg" alt="Flow graph"></figure>
				<figure><img src="/modern.avif" alt="AVIF figure"></figure>
				<img src="/pixel.png" alt="tracker">
				<img src="/fake.png" alt="HTML error masquerading as PNG">
				<img src="/missing.png" alt="Missing figure">
			</article></body></html>`)
		case "/opaque.png":
			rw.Header().Set("Content-Type", "image/png")
			_, _ = rw.Write(opaquePNG)
		case "/diagram.png":
			rw.Header().Set("Content-Type", "image/png")
			_, _ = rw.Write(transPNG)
		case "/photo.jpg":
			rw.Header().Set("Content-Type", "image/jpeg")
			_, _ = rw.Write(jpgBytes)
		case "/anim.gif":
			rw.Header().Set("Content-Type", "image/gif")
			_, _ = rw.Write(gifBytes)
		case "/vector.svg":
			rw.Header().Set("Content-Type", "image/svg+xml")
			_, _ = rw.Write(svgBytes)
		case "/modern.avif":
			rw.Header().Set("Content-Type", "image/avif")
			_, _ = rw.Write(avifBytes)
		case "/pixel.png":
			rw.Header().Set("Content-Type", "image/png")
			_, _ = rw.Write(pixelPNG)
		case "/fake.png":
			// Spoofed image/png Content-Type with HTML payload!
			rw.Header().Set("Content-Type", "image/png")
			_, _ = rw.Write([]byte("<!doctype html><html><body>403 Forbidden</body></html>"))
		default:
			http.NotFound(rw, r)
		}
	}))
	defer srv.Close()
	w.SetHTTPClient(srv.Client())

	ch, err := database.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}
	item, _, err := database.CreateItem(ctx, db.CreateItemInput{
		ChannelID: ch.ID,
		Body:      srv.URL + "/post",
	})
	if err != nil {
		t.Fatal(err)
	}

	w.processLink(ctx, item.Links[0])

	got, err := database.GetItem(ctx, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Attachments) != 0 {
		t.Fatalf("inline article images polluted attachments: %+v", got.Attachments)
	}
	if len(got.Links) != 1 || !got.Links[0].MediaHydrated {
		t.Fatalf("expected hydrated link embed, got %+v", got.Links)
	}
	byURL := make(map[string]struct {
		mime        string
		w, h        int
		transparent bool
		blobURL     string
	})
	for _, m := range got.Links[0].Media {
		byURL[m.URL] = struct {
			mime        string
			w, h        int
			transparent bool
			blobURL     string
		}{m.MimeType, m.Width, m.Height, m.Transparent, m.BlobURL}
	}
	if len(byURL) != 6 {
		t.Fatalf("expected 6 valid cached images (excluding tracker, spoofed HTML, 404), got %d: %+v", len(byURL), got.Links[0].Media)
	}
	if m := byURL[srv.URL+"/opaque.png"]; m.mime != "image/png" || m.w != 120 || m.h != 80 || m.transparent || !strings.HasPrefix(m.blobURL, "/api/v1/blobs/") {
		t.Errorf("unexpected opaque PNG media: %+v", m)
	}
	if m := byURL[srv.URL+"/diagram.png"]; m.mime != "image/png" || m.w != 160 || m.h != 90 || !m.transparent {
		t.Errorf("expected transparent black-line PNG to have transparent=true: %+v", m)
	}
	if m := byURL[srv.URL+"/photo.jpg"]; m.mime != "image/jpeg" || m.w != 120 || m.h != 80 || m.transparent {
		t.Errorf("unexpected JPEG media: %+v", m)
	}
	if m := byURL[srv.URL+"/anim.gif"]; m.mime != "image/gif" || m.w != 64 || m.h != 48 {
		t.Errorf("unexpected GIF media: %+v", m)
	}
	if m := byURL[srv.URL+"/vector.svg"]; m.mime != "image/svg+xml" || m.w != 420 || m.h != 180 || !m.transparent {
		t.Errorf("unexpected SVG media: %+v", m)
	}
	if m := byURL[srv.URL+"/modern.avif"]; m.mime != "image/avif" || m.w != 320 || m.h != 180 {
		t.Errorf("unexpected AVIF media: %+v", m)
	}
}

func TestArticleImageSSRFBlocked(t *testing.T) {
	w, _, _ := newTestUnfurlEnv(t)
	// Use the real default SSRF-hardened client (NOT overridden).
	localPNG := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		rw.Header().Set("Content-Type", "image/png")
		_, _ = rw.Write(encodePNG(t, image.NewNRGBA(image.Rect(0, 0, 20, 20))))
	}))
	defer localPNG.Close()

	for _, target := range []string{
		localPNG.URL + "/secret.png",
		"http://127.0.0.1:80/img.png",
		"http://169.254.169.254/latest/meta-data/",
		"http://10.0.0.1/internal.png",
		"http://100.64.0.1/tailscale.png",
		"http://[::1]/loopback.png",
		"http://[64:ff9b::127.0.0.1]/nat64.png",
		"file:///etc/passwd",
	} {
		if m, ok := w.cacheArticleImage(t.Context(), target); ok {
			t.Fatalf("SSRF bypass! cached blocked URL %s as %+v", target, m)
		}
	}

	// Verify CheckRedirect rejects non-http(s) schemes and excessive redirect hops.
	reqFile, _ := http.NewRequest(http.MethodGet, "file:///etc/passwd", nil)
	if err := w.client.CheckRedirect(reqFile, []*http.Request{reqFile}); err == nil {
		t.Fatalf("expected CheckRedirect to block file:// scheme")
	}
	reqHTTP, _ := http.NewRequest(http.MethodGet, "https://example.com/img.png", nil)
	if err := w.client.CheckRedirect(reqHTTP, make([]*http.Request, 6)); err == nil {
		t.Fatalf("expected CheckRedirect to block >= 6 redirects")
	}
}

func TestHydrateLinkMediaDiscardsSupersededArticle(t *testing.T) {
	ctx := t.Context()
	w, database, _ := newTestUnfurlEnv(t)
	ch, err := database.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}
	item, _, err := database.CreateItem(ctx, db.CreateItemInput{ChannelID: ch.ID, Body: "https://example.org/story"})
	if err != nil {
		t.Fatal(err)
	}
	link := item.Links[0]
	img := encodePNG(t, image.NewNRGBA(image.Rect(0, 0, 40, 20)))
	var replacementSeq atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/old.png" {
			replacement := model.LinkEmbed{ID: link.ID, ArticleMarkdown: "![New](http://" + r.Host + "/new.png)"}
			ev, err := database.SetArchivedLink(ctx, replacement)
			if err != nil {
				t.Error(err)
				rw.WriteHeader(500)
				return
			}
			replacementSeq.Store(ev.Seq)
		}
		rw.Header().Set("Content-Type", "image/png")
		_, _ = rw.Write(img)
	}))
	defer srv.Close()
	w.SetHTTPClient(srv.Client())
	link.ArticleMarkdown = "![Old](" + srv.URL + "/old.png)"
	if _, err := database.SetArchivedLink(ctx, link); err != nil {
		t.Fatal(err)
	}
	got, err := w.HydrateLinkMedia(ctx, link.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.MediaHydrated || len(got.Media) != 0 || !strings.Contains(got.ArticleMarkdown, "/new.png") {
		t.Fatalf("late figure applied to a different article: %+v", got)
	}
	if seq, err := database.LatestSeq(ctx); err != nil || seq != replacementSeq.Load() {
		t.Fatalf("stale hydration changed sequence to %d: %v", seq, err)
	}
	got, err = w.HydrateLinkMedia(ctx, link.ID)
	if err != nil || !got.MediaHydrated || len(got.Media) != 1 || got.Media[0].URL != srv.URL+"/new.png" {
		t.Fatalf("replacement figures: %+v %v", got, err)
	}
}

func TestArticleImageRejectsIncompleteResponsesAndInvalidSVGDocuments(t *testing.T) {
	w, _, _ := newTestUnfurlEnv(t)
	pngBytes := encodePNG(t, image.NewNRGBA(image.Rect(0, 0, 40, 20)))
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		rw.Header().Set("Content-Type", "image/svg+xml")
		switch r.URL.Path {
		case "/short.png":
			rw.Header().Set("Content-Type", "image/png")
			rw.Header().Set("Content-Length", fmt.Sprint(len(pngBytes)+100))
			_, _ = rw.Write(pngBytes)
		case "/two.svg":
			fmt.Fprint(rw, `<svg width="50" height="40"/><svg/>`)
		case "/trailing.svg":
			fmt.Fprint(rw, `<svg width="50" height="40"/>incomplete`)
		case "/wrong.svg":
			fmt.Fprint(rw, `<svg xmlns="urn:icons" width="50" height="40"/>`)
		case "/nested.svg":
			fmt.Fprint(rw, `<svg xmlns="http://www.w3.org/2000/svg" width="50" height="40"><svg/></svg><!--done-->`)
		}
	}))
	defer srv.Close()
	w.SetHTTPClient(srv.Client())
	for _, name := range []string{"short.png", "two.svg", "trailing.svg", "wrong.svg", "nested.svg"} {
		if _, ok := w.cacheArticleImage(t.Context(), srv.URL+"/"+name); ok != (name == "nested.svg") {
			t.Errorf("%s cached=%v", name, ok)
		}
	}
}

func TestHydrateLinkMediaRetroactiveSingleflightAndIdempotent(t *testing.T) {
	ctx := context.Background()
	w, database, _ := newTestUnfurlEnv(t)

	var hits atomic.Int32
	imgBytes := encodePNG(t, image.NewNRGBA(image.Rect(0, 0, 80, 60)))
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		rw.Header().Set("Content-Type", "image/png")
		_, _ = rw.Write(imgBytes)
	}))
	defer srv.Close()
	w.SetHTTPClient(srv.Client())

	ch, _ := database.GetChannel(ctx, "general")
	item, _, err := database.CreateItem(ctx, db.CreateItemInput{
		ChannelID: ch.ID,
		Body:      "https://example.org/legacy-article",
	})
	if err != nil {
		t.Fatal(err)
	}
	// Simulate an already-saved pre-feature article (media_hydrated = 0).
	md := "Legacy essay paragraph.\n\n![Figure 1](" + srv.URL + "/fig1.png)"
	if _, err := database.UpdateLinkEmbedWithArticle(ctx, item.Links[0].ID, "https://example.org/legacy-article", "example.org", "Legacy Essay", "Desc", "", "", md, "Legacy essay paragraph.", "ready"); err != nil {
		t.Fatal(err)
	}

	// Concurrent retroactive hydration should singleflight into a single HTTP request.
	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			lk, err := w.HydrateLinkMedia(ctx, item.Links[0].ID)
			if err != nil {
				errs <- err
				return
			}
			if !lk.MediaHydrated || len(lk.Media) != 1 {
				errs <- fmt.Errorf("unexpected hydrated link: %+v", lk)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	if n := hits.Load(); n != 1 {
		t.Fatalf("expected singleflight 1 HTTP hit, got %d", n)
	}

	// Second call must be a zero-network idempotent no-op.
	if _, err := w.HydrateLinkMedia(ctx, item.Links[0].ID); err != nil {
		t.Fatal(err)
	}
	if n := hits.Load(); n != 1 {
		t.Fatalf("expected idempotent 0 additional hits, got total %d", n)
	}
}

func TestCollectDocumentStylesheetsBoundsCrossOriginDarkAndImport(t *testing.T) {
	var hits atomic.Int32
	cdn := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		rw.Header().Set("Content-Type", "text/css")
		switch r.URL.Path {
		case "/cdn.css":
			_, _ = rw.Write([]byte(`.cdn { fill: #444; }`))
		case "/redir.css":
			_, _ = rw.Write([]byte(`.redir { fill: #555; }`))
		default:
			http.NotFound(rw, r)
		}
	}))
	defer cdn.Close()

	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		switch r.URL.Path {
		case "/a.css":
			rw.Header().Set("Content-Type", "text/css; charset=utf-8")
			_, _ = rw.Write([]byte(`@import url("/imported.css") (prefers-color-scheme: dark); .a { fill: #111; }`))
		case "/imported.css":
			rw.Header().Set("Content-Type", "text/css")
			_, _ = rw.Write([]byte(`@import url("/depth2.css"); .imp { fill: #999; }`))
		case "/depth2.css":
			t.Errorf("depth-2 @import must not be fetched")
			rw.Header().Set("Content-Type", "text/css")
			_, _ = rw.Write([]byte(`.depth2 { fill: #000; }`))
		case "/b.css":
			rw.Header().Set("Content-Type", "text/css")
			_, _ = rw.Write([]byte(`.b { fill: #222; }`))
		case "/dark.css":
			rw.Header().Set("Content-Type", "text/css")
			_, _ = rw.Write([]byte(`:root { --bg: #111; }`))
		case "/wrong-ct.css":
			rw.Header().Set("Content-Type", "text/html")
			_, _ = rw.Write([]byte(`<html>not css</html>`))
		case "/redirect-cdn.css":
			http.Redirect(rw, r, cdn.URL+"/redir.css", http.StatusFound)
		case "/huge.css":
			rw.Header().Set("Content-Type", "text/css")
			_, _ = rw.Write(bytes.Repeat([]byte("a"), maxSingleStylesheetBytes+10))
		default:
			http.NotFound(rw, r)
		}
	}))
	defer srv.Close()

	rawHTML := `<!doctype html><html><head>
		<link rel="stylesheet" href="/a.css">
		<style>.inline-mid { stroke: #333; }</style>
		<link rel="stylesheet" href="/b.css">
		<link rel="stylesheet" href="/a.css">
		<link rel="stylesheet" media="(prefers-color-scheme: dark)" href="/dark.css">
		<link rel="stylesheet" href="/wrong-ct.css">
		<link rel="stylesheet" href="/redirect-cdn.css">
		<link rel="stylesheet" href="/huge.css">
		<link rel="stylesheet" media="print" href="/b.css">
		<link rel="alternate stylesheet" href="/b.css">
		<link rel="stylesheet" disabled href="/b.css">
		<link rel="stylesheet" href="` + cdn.URL + `/cdn.css">
	</head><body><article><p>test</p></article></body></html>`

	doc, err := html.Parse(strings.NewReader(rawHTML))
	if err != nil {
		t.Fatal(err)
	}
	base, _ := url.Parse(srv.URL + "/post")
	sheets := collectDocumentStylesheets(t.Context(), doc, base, srv.Client())
	// Expected cascade order: /a.css (with 1-level @import), inline, /b.css, /a.css, /dark.css (wrapped), /redirect-cdn.css, cdn/cdn.css.
	if len(sheets) != 7 {
		t.Fatalf("expected 7 sheets in cascade order, got %d: %+v", len(sheets), sheets)
	}
	if !strings.Contains(sheets[0].CSS, ".imp { fill: #999; }") || !strings.Contains(sheets[0].CSS, "@media (prefers-color-scheme: dark)") || !strings.Contains(sheets[0].CSS, ".a { fill: #111; }") {
		t.Fatalf("expected 1-level @import inlined with media wrapper: %q", sheets[0].CSS)
	}
	if !sheets[1].IsInline || sheets[2].CSS != `.b { fill: #222; }` {
		t.Fatalf("unexpected inline/b.css order: %+v", sheets[1:3])
	}
	if !strings.Contains(sheets[4].CSS, "@media (prefers-color-scheme: dark)") || !strings.Contains(sheets[4].CSS, "--bg: #111") {
		t.Fatalf("dark media stylesheet not preserved/wrapped: %q", sheets[4].CSS)
	}
	if sheets[5].CSS != `.redir { fill: #555; }` || sheets[6].CSS != `.cdn { fill: #444; }` {
		t.Fatalf("cross-origin CDN stylesheets missing: %+v", sheets[5:])
	}
	for _, sh := range sheets {
		if strings.Contains(sh.CSS, "not css") || strings.Contains(sh.CSS, ".depth2") {
			t.Fatalf("rejected stylesheet leaked: %+v", sh)
		}
	}
}

func TestDetectBlobContentTypeVisualBundles(t *testing.T) {
	styleBytes := []byte(VisualStylePrefix + ".rlm-setup { display: grid; }")
	if got := DetectBlobContentType(styleBytes); got != "text/plain; charset=utf-8" {
		t.Fatalf("style blob Content-Type = %q, want text/plain; charset=utf-8", got)
	}
	if !IsVisualArchiveBlob(styleBytes) {
		t.Fatalf("expected IsVisualArchiveBlob=true for style blob")
	}

	bundleBytes := []byte(`{"schema":"wzyrm.visual_bundle.v1","style_blob_url":"/api/v1/blobs/abc","capsules":{}}`)
	if got := DetectBlobContentType(bundleBytes); got != "application/json; charset=utf-8" {
		t.Fatalf("bundle blob Content-Type = %q, want application/json; charset=utf-8", got)
	}
	if !IsVisualArchiveBlob(bundleBytes) {
		t.Fatalf("expected IsVisualArchiveBlob=true for bundle JSON")
	}

	pngBytes := encodePNG(t, image.NewNRGBA(image.Rect(0, 0, 8, 8)))
	if IsVisualArchiveBlob(pngBytes) {
		t.Fatalf("expected IsVisualArchiveBlob=false for PNG")
	}

	// Inline <svg><style> blocks must be collected, and quoted/brace media preludes must be rejected.
	doc, err := html.Parse(strings.NewReader(`<!doctype html><html><head>
		<style media='screen and "evil" { body{} }'>.bad-media { color: red; }</style>
	</head><body><svg viewBox="0 0 10 10"><style>.svg-in { fill: #333; }</style></svg></body></html>`))
	if err != nil {
		t.Fatal(err)
	}
	sheets := collectDocumentStylesheets(t.Context(), doc, nil, nil)
	if len(sheets) != 2 {
		t.Fatalf("expected 2 inline sheets (including svg style), got %d: %+v", len(sheets), sheets)
	}
	if strings.Contains(sheets[0].CSS, "@media") || strings.Contains(sheets[0].CSS, "evil") {
		t.Fatalf("unsafe media prelude was not neutralized: %q", sheets[0].CSS)
	}
	if !strings.Contains(sheets[1].CSS, ".svg-in") {
		t.Fatalf("inline SVG <style> missing from collected sheets: %+v", sheets)
	}
}

func TestExtractMarkdownImageURLsSkipsReservedFigureKeysAndSanitizesRemoteSVG(t *testing.T) {
	md := strings.Join([]string{
		"![Inline](https://example.org/post#wzyrm-figure-" + strings.Repeat("a", 64) + ")",
		"![Remote](https://cdn.example.org/real.svg)",
	}, "\n\n")
	urls := ExtractMarkdownImageURLs(md, 40)
	if len(urls) != 1 || urls[0] != "https://cdn.example.org/real.svg" {
		t.Fatalf("reserved figure URL leaked into remote fetch list: %v", urls)
	}

	w, _, _ := newTestUnfurlEnv(t)
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/xss.svg":
			rw.Header().Set("Content-Type", "image/svg+xml")
			_, _ = rw.Write([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 120 60" onload="alert(1)"><script>alert(2)</script><rect width="120" height="60" fill="#222"/></svg>`))
		case "/script-only.svg":
			rw.Header().Set("Content-Type", "image/svg+xml")
			_, _ = rw.Write([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 120 60"><script>alert(3)</script></svg>`))
		case "/_next/image":
			http.Error(rw, "blocked optimizer", http.StatusForbidden)
		case "/real-next.png":
			rw.Header().Set("Content-Type", "image/png")
			_, _ = rw.Write(encodePNG(t, image.NewNRGBA(image.Rect(0, 0, 80, 50))))
		default:
			http.NotFound(rw, r)
		}
	}))
	defer srv.Close()
	w.SetHTTPClient(srv.Client())

	// Remote SVG must be sanitized before storage.
	m, ok := w.cacheArticleImage(t.Context(), srv.URL+"/xss.svg")
	if !ok || m.BlobHash == "" || m.MimeType != "image/svg+xml" {
		t.Fatalf("expected sanitized remote SVG, got ok=%v m=%+v", ok, m)
	}
	rc, _, err := w.store.Store.Open(t.Context(), m.BlobHash)
	if err != nil {
		t.Fatal(err)
	}
	stored, _ := io.ReadAll(rc)
	rc.Close()
	if strings.Contains(strings.ToLower(string(stored)), "<script") || strings.Contains(strings.ToLower(string(stored)), "onload") || !strings.Contains(string(stored), "<rect") {
		t.Fatalf("stored remote SVG not sanitized: %s", string(stored))
	}

	// Script-only zero-geometry remote SVG must be rejected.
	if _, ok := w.cacheArticleImage(t.Context(), srv.URL+"/script-only.svg"); ok {
		t.Fatalf("expected script-only remote SVG to be rejected")
	}

	// Next.js /_next/image fallback unwraps cleanly and retains key URL.
	nextURL := srv.URL + "/_next/image?url=" + url.QueryEscape("/real-next.png") + "&w=1200&q=75"
	nm, ok := w.cacheArticleImage(t.Context(), nextURL)
	if !ok || nm.URL != nextURL || nm.MimeType != "image/png" || nm.Width != 80 {
		t.Fatalf("expected /_next/image fallback success, got ok=%v m=%+v", ok, nm)
	}
}

func TestWorkerRefreshLinkFailClosedAndSuccess(t *testing.T) {
	ctx := t.Context()
	w, database, _ := newTestUnfurlEnv(t)

	var mode atomic.Int32 // 0=ok v2, 1=500 error, 2=empty paywall
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		switch mode.Load() {
		case 1:
			http.Error(rw, "upstream error", http.StatusInternalServerError)
		case 2:
			rw.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = rw.Write([]byte(`<!doctype html><html><head><title>Paywall</title></head><body><main><p>Subscribe now.</p></main></body></html>`))
		default:
			rw.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = rw.Write([]byte(`<!doctype html><html><head><title>Refreshed Essay</title></head><body><article>
				<p>Updated essay body with uniqueRefreshedPhraseGamma and full vector diagrams archived cleanly.</p>
				<figure><svg viewBox="0 0 300 120" role="img" aria-label="Fresh Graph"><rect x="4" y="4" width="292" height="112" fill="none" stroke="#111"/></svg><figcaption>Fresh diagram caption.</figcaption></figure>
				<table><thead><tr><th>Model</th><th>Score</th></tr></thead><tbody><tr><td>Raw Log</td><td>85.7%</td></tr></tbody></table>
			</article></body></html>`))
		}
	}))
	defer srv.Close()
	w.SetHTTPClient(srv.Client())

	ch, _ := database.GetChannel(ctx, "general")
	item, _, err := database.CreateItem(ctx, db.CreateItemInput{ChannelID: ch.ID, Body: srv.URL + "/essay"})
	if err != nil {
		t.Fatal(err)
	}
	linkID := item.Links[0].ID
	if _, err := database.SetArchivedLink(ctx, model.LinkEmbed{
		ID:              linkID,
		CanonicalURL:    srv.URL + "/essay",
		Domain:          "127.0.0.1",
		Title:           "Old Essay",
		ArticleMarkdown: "Preserved original archived text.",
		ArticleText:     "Preserved original archived text.",
		MediaHydrated:   true,
	}); err != nil {
		t.Fatal(err)
	}

	// 1. Upstream 500 must fail closed and preserve original archive.
	mode.Store(1)
	if _, err := w.RefreshLink(ctx, linkID, "user:test"); err == nil {
		t.Fatalf("expected error on upstream 500")
	}
	after500, _ := database.GetLinkEmbed(ctx, linkID)
	if after500.ArticleMarkdown != "Preserved original archived text." {
		t.Fatalf("500 clobbered existing archive: %+v", after500)
	}

	// 2. Empty/paywalled refresh must fail closed and preserve original archive.
	mode.Store(2)
	if _, err := w.RefreshLink(ctx, linkID, "user:test"); err == nil {
		t.Fatalf("expected error on degraded empty page")
	}
	afterEmpty, _ := database.GetLinkEmbed(ctx, linkID)
	if afterEmpty.ArticleMarkdown != "Preserved original archived text." {
		t.Fatalf("empty page clobbered existing archive: %+v", afterEmpty)
	}

	// 3. Valid refresh replaces article + caches inline SVG + updates FTS5.
	mode.Store(0)
	refreshed, err := w.RefreshLink(ctx, linkID, "user:test")
	if err != nil {
		t.Fatalf("RefreshLink failed: %v", err)
	}
	if !strings.Contains(refreshed.ArticleMarkdown, "| Model | Score |") || len(refreshed.Media) != 1 || refreshed.Media[0].MimeType != "image/svg+xml" || len(refreshed.Omissions) != 0 {
		t.Fatalf("unexpected refreshed link: %+v", refreshed)
	}
	hits, err := database.Search(ctx, db.ParseSearchQuery("uniqueRefreshedPhraseGamma"))
	if err != nil || len(hits) != 1 || hits[0].ID != item.ID {
		t.Fatalf("FTS5 search failed after RefreshLink: len=%d err=%v", len(hits), err)
	}
}

func TestCollectDocumentStylesheetsPreDownloadBudgetAndAppliedCap(t *testing.T) {
	// 1. 18 distinct 512 KiB stylesheets must NOT transfer more than 2 MiB from the server.
	sheet512K := "/*a*/" + strings.Repeat("x", maxSingleStylesheetBytes-len("/*a*/.c{fill:#111}")) + ".c{fill:#111}"
	var (
		reqCount  atomic.Int64
		bytesSent atomic.Int64
	)
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		reqCount.Add(1)
		rw.Header().Set("Content-Type", "text/css")
		switch {
		case strings.HasPrefix(r.URL.Path, "/big-"):
			n, _ := rw.Write([]byte(sheet512K))
			bytesSent.Add(int64(n))
		case r.URL.Path == "/shared.css":
			body := []byte(`.shared{fill:#222}`)
			n, _ := rw.Write(body)
			bytesSent.Add(int64(n))
		default:
			http.NotFound(rw, r)
		}
	}))
	defer srv.Close()

	var linksHTML strings.Builder
	for i := 0; i < 18; i++ {
		fmt.Fprintf(&linksHTML, `<link rel="stylesheet" href="/big-%d.css">`, i)
	}
	doc1, err := html.Parse(strings.NewReader(`<!doctype html><html><head>` + linksHTML.String() + `</head><body></body></html>`))
	if err != nil {
		t.Fatal(err)
	}
	base, _ := url.Parse(srv.URL + "/post")
	sheets1 := collectDocumentStylesheets(t.Context(), doc1, base, srv.Client())
	if len(sheets1) != 4 {
		t.Fatalf("expected exactly 4 retained 512 KiB sheets (2 MiB), got %d", len(sheets1))
	}
	if sent := bytesSent.Load(); sent > maxTotalCSSBytes {
		t.Fatalf("server transferred %d bytes exceeding pre-download budget %d (requests=%d)", sent, maxTotalCSSBytes, reqCount.Load())
	}
	if reqs := reqCount.Load(); reqs > 4 {
		t.Fatalf("expected scheduler to stop after 4 sheets filled budget, got %d requests", reqs)
	}

	// 2. Inline <style> bytes deduct from download budget BEFORE external fetching.
	reqCount.Store(0)
	bytesSent.Store(0)
	doc2, err := html.Parse(strings.NewReader(`<!doctype html><html><head>` +
		`<style>` + sheet512K + `</style><style>` + sheet512K + `</style><style>` + sheet512K + `</style>` +
		`<link rel="stylesheet" href="/big-0.css"><link rel="stylesheet" href="/big-1.css"><link rel="stylesheet" href="/big-2.css">` +
		`</head><body></body></html>`))
	if err != nil {
		t.Fatal(err)
	}
	sheets2 := collectDocumentStylesheets(t.Context(), doc2, base, srv.Client())
	if len(sheets2) != 4 {
		t.Fatalf("expected 3 inline + 1 external sheet = 4 total, got %d", len(sheets2))
	}
	if sent := bytesSent.Load(); sent > maxSingleStylesheetBytes {
		t.Fatalf("expected inline CSS to deduct from download budget (<= 512 KiB external), sent=%d reqs=%d", sent, reqCount.Load())
	}
	if reqs := reqCount.Load(); reqs != 1 {
		t.Fatalf("expected exactly 1 external CSS request after 1.5 MiB inline CSS, got %d", reqs)
	}

	// 3. 18 references to 1 URL + 18 inline blocks must cap unique requests to 1 AND applied cascade positions to <= 16.
	reqCount.Store(0)
	bytesSent.Store(0)
	var dupHTML strings.Builder
	for i := 0; i < 18; i++ {
		dupHTML.WriteString(`<link rel="stylesheet" href="/shared.css">`)
		fmt.Fprintf(&dupHTML, `<style>.in-%d{stroke:#333}</style>`, i)
	}
	doc3, err := html.Parse(strings.NewReader(`<!doctype html><html><head>` + dupHTML.String() + `</head><body></body></html>`))
	if err != nil {
		t.Fatal(err)
	}
	sheets3 := collectDocumentStylesheets(t.Context(), doc3, base, srv.Client())
	if reqs := reqCount.Load(); reqs != 1 {
		t.Fatalf("expected 1 unique external fetch, got %d", reqs)
	}
	if len(sheets3) > maxAppliedStylesheets {
		t.Fatalf("expected <= %d applied cascade positions, got %d", maxAppliedStylesheets, len(sheets3))
	}
	if len(sheets3) != maxAppliedStylesheets || sheets3[0].IsInline || !sheets3[1].IsInline {
		t.Fatalf("expected alternating DOM cascade order up to %d positions, got len=%d", maxAppliedStylesheets, len(sheets3))
	}
}
