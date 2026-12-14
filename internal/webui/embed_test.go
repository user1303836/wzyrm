package webui

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
)

func TestEmbeddedAssetEncodings(t *testing.T) {
	raw := bytes.Repeat([]byte("body{color:inherit}"), 200)
	h := serveUI(fstest.MapFS{
		"assets/app-123.css":   {Data: raw},
		"sw.js":                {Data: raw},
		"manifest.webmanifest": {Data: []byte(`{"icons":[]}`)},
	})
	request := func(method, path, accept, byteRange string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, nil)
		r.Header.Set("Accept-Encoding", accept)
		if byteRange != "" {
			r.Header.Set("Range", byteRange)
		}
		w := httptest.NewRecorder()
		w.Header().Set("Vary", "Origin")
		h.ServeHTTP(w, r)
		return w
	}
	const path = "/assets/app-123.css"
	w := request("GET", path, "br, GZip;q=0.8", "")
	if w.Code != 200 || w.Header().Get("Content-Encoding") != "gzip" || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/css") || !strings.Contains(w.Header().Get("Cache-Control"), "immutable") || !slices.Equal(w.Header().Values("Vary"), []string{"Origin", "Accept-Encoding"}) {
		t.Fatalf("unexpected gzip response %d: %v", w.Code, w.Header())
	}
	size := w.Body.Len()
	gz, err := gzip.NewReader(w.Body)
	if err != nil {
		t.Fatal(err)
	}
	defer gz.Close()
	data, err := io.ReadAll(gz)
	if err != nil || !bytes.Equal(raw, data) {
		t.Fatalf("wrong decompressed content: %v", err)
	}
	head := request("HEAD", path, "gzip", "")
	if head.Body.Len() != 0 || head.Header().Get("Content-Length") != strconv.Itoa(size) {
		t.Fatalf("wrong HEAD response: %v", head.Header())
	}
	for _, accept := range []string{"", "br", "xgzip", "gzip;q=0, br", "gzip;q=bad"} {
		w := request("GET", path, accept, "")
		if w.Header().Get("Content-Encoding") != "" || !bytes.Equal(raw, w.Body.Bytes()) || !slices.Contains(w.Header().Values("Vary"), "Accept-Encoding") {
			t.Fatalf("wrong identity response for %q: %v", accept, w.Header())
		}
	}
	partial := request("GET", path, "gzip", "bytes=2-7")
	if partial.Code != 206 || partial.Header().Get("Content-Encoding") != "" || !bytes.Equal(partial.Body.Bytes(), raw[2:8]) {
		t.Fatalf("bad range: %d %v", partial.Code, partial.Header())
	}
	sw := request("GET", "/sw.js", "gzip", "")
	if sw.Header().Get("Cache-Control") != "no-cache" || !bytes.Equal(raw, sw.Body.Bytes()) {
		t.Fatal("unexpected service worker response")
	}
	manifest := request("GET", "/manifest.webmanifest", "", "")
	if manifest.Header().Get("Content-Type") != "application/manifest+json" || manifest.Header().Get("Cache-Control") != "no-cache" {
		t.Fatalf("unexpected manifest headers: %v", manifest.Header())
	}
}
