package plugins

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/user1303836/wzyrm/internal/events"
	"github.com/user1303836/wzyrm/internal/model"
)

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
