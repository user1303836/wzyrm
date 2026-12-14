package webui

import (
	"bytes"
	"compress/gzip"
	"embed"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed all:dist
var distFS embed.FS

// Handler serves the embedded Svelte 5 SPA/PWA assets with clean SPA fallback.
func Handler() http.Handler {
	sub, err := fs.Sub(distFS, "dist")
	if err != nil {
		return http.NotFoundHandler()
	}
	return serveUI(sub)
}

func serveUI(sub fs.FS) http.Handler {
	const immutable = "public, max-age=31536000, immutable"
	fileServer := http.FileServer(http.FS(sub))
	compressed := make(map[string]func() []byte)
	entries, _ := fs.ReadDir(sub, "assets")
	for _, entry := range entries {
		name := "assets/" + entry.Name()
		if !entry.IsDir() && (strings.HasSuffix(name, ".js") || strings.HasSuffix(name, ".css")) {
			compressed[name] = sync.OnceValue(func() []byte { return compressAsset(sub, name) })
		}
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(r.URL.Path, "/")
		if p == "" {
			p = "index.html"
		}
		if asset := compressed[p]; asset != nil {
			w.Header().Set("Cache-Control", immutable)
			w.Header().Add("Vary", "Accept-Encoding")
			if r.Header.Get("Range") == "" && acceptsGzip(r.Header) {
				if data := asset(); data != nil {
					w.Header().Set("Content-Encoding", "gzip")
					w.Header().Set("Content-Length", strconv.Itoa(len(data)))
					http.ServeContent(w, r, p, time.Time{}, bytes.NewReader(data))
					return
				}
			}
			fileServer.ServeHTTP(w, r)
			return
		}
		// Serve exact static file if it exists
		if f, err := sub.Open(p); err == nil {
			stat, _ := f.Stat()
			f.Close()
			if stat != nil && !stat.IsDir() {
				if strings.HasPrefix(p, "assets/") {
					w.Header().Set("Cache-Control", immutable)
				} else if p == "sw.js" || p == "manifest.webmanifest" {
					w.Header().Set("Cache-Control", "no-cache")
				}
				if p == "manifest.webmanifest" {
					w.Header().Set("Content-Type", "application/manifest+json")
				}
				fileServer.ServeHTTP(w, r)
				return
			}
		}

		// SPA fallback to index.html
		data, err := fs.ReadFile(sub, "index.html")
		if err != nil {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("wzyrmd is running. Build the web UI with `make build-ui`.\n"))
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(data)
	})
}

func compressAsset(sub fs.FS, name string) []byte {
	f, err := sub.Open(name)
	if err != nil {
		return nil
	}
	defer f.Close()
	var buf bytes.Buffer
	writer := gzip.NewWriter(&buf)
	n, err := io.Copy(writer, f)
	if writer.Close() != nil || err != nil || int64(buf.Len()) >= n {
		return nil
	}
	return buf.Bytes()
}

func acceptsGzip(header http.Header) bool {
	for _, line := range header.Values("Accept-Encoding") {
		for part := range strings.SplitSeq(line, ",") {
			name, params, err := mime.ParseMediaType(part)
			if err != nil || name != "gzip" {
				continue
			}
			raw, ok := params["q"]
			if !ok {
				return true
			}
			quality, err := strconv.ParseFloat(raw, 64)
			return err == nil && quality > 0 && quality <= 1
		}
	}
	return false
}
