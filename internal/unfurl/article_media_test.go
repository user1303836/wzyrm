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
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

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
