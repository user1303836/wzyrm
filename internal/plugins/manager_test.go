package plugins

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/user1303836/wzyrm/internal/events"
	"github.com/user1303836/wzyrm/internal/model"
)

func TestPluginEndpointDoesNotReportTruncatedOutputAsSuccess(t *testing.T) {
	const limit = 64 * 1024
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/interrupted":
			w.Header().Set("Content-Length", "100")
			io.WriteString(w, "unfinished")
		case "/large":
			io.WriteString(w, strings.Repeat("a", limit+1))
		case "/exact":
			io.WriteString(w, strings.Repeat("b", limit))
		}
	}))
	defer srv.Close()
	m := NewManager(t.TempDir(), events.NewBus())
	for _, path := range []string{"/interrupted", "/large", "/exact"} {
		m.manifests = []Manifest{{Name: "test", Actions: []ActionSpec{{ID: "export", Endpoint: srv.URL + path}}}}
		out, err := m.InvokeAction(t.Context(), "test", "export", nil)
		if path == "/exact" {
			if err != nil || len(out) != limit {
				t.Errorf("valid response: %d, %v", len(out), err)
			}
		} else if err == nil {
			t.Errorf("%s reported success with %d bytes", path, len(out))
		}
	}
}

func TestChannelSlugFilterNotBypassedForNonItemPayload(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "fired")
	m := NewManager(dir, events.NewBus())
	m.manifests = []Manifest{
		{
			Name: "audio-only",
			Triggers: []TriggerSpec{
				{
					Event:       "attachment.ready",
					ChannelSlug: "audio",
					Command:     []string{"/bin/sh", "-c", "touch " + marker},
				},
			},
		},
	}

	// attachment.ready carries a map payload without channel_slug; must NOT bypass ChannelSlug filter.
	m.dispatchEvent(context.Background(), model.Event{
		Type:    "attachment.ready",
		Payload: map[string]any{"attachment_id": "a1", "item_id": "i1"},
	})
	time.Sleep(120 * time.Millisecond)
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("plugin trigger with ChannelSlug=audio must not fire when event payload lacks matching channel_slug")
	}
}
