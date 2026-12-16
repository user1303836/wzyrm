package unfurl

import (
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCacheRemoteImageRequiresCompleteBody(t *testing.T) {
	w, _, _ := newTestUnfurlEnv(t)
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		rw.Header().Set("Content-Type", "image/png")
		switch r.URL.Path {
		case "/chunked":
			rw.(http.Flusher).Flush()
			io.WriteString(rw, "oversize!")
		case "/known":
			io.WriteString(rw, "too large")
		case "/partial":
			rw.WriteHeader(http.StatusPartialContent)
			io.WriteString(rw, "part")
		case "/empty":
		case "/exact":
			io.WriteString(rw, "complete")
		}
	}))
	defer srv.Close()
	w.SetHTTPClient(srv.Client())
	for path, prefix := range map[string]string{"/chunked": "oversize", "/known": "too larg", "/partial": "part", "/empty": ""} {
		if hash := w.cacheRemoteImage(t.Context(), srv.URL+path, 8); hash != "" {
			t.Errorf("%s cached as %s", path, hash)
		}
		if _, ok := w.store.Store.LocalPath(fmt.Sprintf("%x", sha256.Sum256([]byte(prefix)))); ok {
			t.Errorf("%s published incomplete bytes", path)
		}
	}
	if got := w.cacheRemoteImage(t.Context(), srv.URL+"/exact", 8); got != fmt.Sprintf("%x", sha256.Sum256([]byte("complete"))) {
		t.Errorf("exact size rejected: %s", got)
	}
}
