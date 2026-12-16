package plugins

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/user1303836/wzyrm/internal/events"
	"github.com/user1303836/wzyrm/internal/model"
)

type Manifest struct {
	Name        string        `toml:"name" json:"name"`
	Description string        `toml:"description" json:"description"`
	Triggers    []TriggerSpec `toml:"triggers" json:"triggers,omitempty"`
	Actions     []ActionSpec  `toml:"actions" json:"actions,omitempty"`
}

type TriggerSpec struct {
	Event       string   `toml:"event" json:"event"`               // e.g. "item.created", "attachment.ready"
	ChannelSlug string   `toml:"channel_slug" json:"channel_slug"` // optional filter
	Command     []string `toml:"command" json:"-"`                 // local executable invoked with event JSON on stdin
	WebhookURL  string   `toml:"webhook_url" json:"-"`             // optional HTTP POST target
}

type ActionSpec struct {
	ID          string   `toml:"id" json:"id"`
	Label       string   `toml:"label" json:"label"`
	Description string   `toml:"description" json:"description,omitempty"`
	Scope       string   `toml:"scope" json:"scope"` // "channel" | "thread" | "item"
	Command     []string `toml:"command" json:"-"`
	Endpoint    string   `toml:"endpoint" json:"-"`
}

type PublicAction struct {
	Plugin      string `json:"plugin"`
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
	Scope       string `json:"scope"`
}

type Manager struct {
	dir       string
	bus       *events.Bus
	mu        sync.RWMutex
	manifests []Manifest
	client    *http.Client
}

func NewManager(dir string, bus *events.Bus) *Manager {
	return &Manager{
		dir:    dir,
		bus:    bus,
		client: &http.Client{Timeout: 30 * time.Second},
	}
}

func (m *Manager) Load() error {
	if err := os.MkdirAll(m.dir, 0o755); err != nil {
		return err
	}
	entries, err := os.ReadDir(m.dir)
	if err != nil {
		return err
	}
	var loaded []Manifest
	for _, e := range entries {
		var manifestPath string
		if e.IsDir() {
			p := filepath.Join(m.dir, e.Name(), "plugin.toml")
			if _, err := os.Stat(p); err == nil {
				manifestPath = p
			}
		} else if strings.HasSuffix(e.Name(), ".toml") {
			manifestPath = filepath.Join(m.dir, e.Name())
		}
		if manifestPath == "" {
			continue
		}
		var mf Manifest
		if _, err := toml.DecodeFile(manifestPath, &mf); err != nil {
			log.Printf("plugins: skip invalid manifest %s: %v", manifestPath, err)
			continue
		}
		if mf.Name == "" {
			mf.Name = strings.TrimSuffix(e.Name(), ".toml")
		}
		loaded = append(loaded, mf)
	}
	m.mu.Lock()
	m.manifests = loaded
	m.mu.Unlock()
	return nil
}

func (m *Manager) ListActions() []PublicAction {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]PublicAction, 0)
	for _, mf := range m.manifests {
		for _, act := range mf.Actions {
			out = append(out, PublicAction{
				Plugin:      mf.Name,
				ID:          act.ID,
				Label:       act.Label,
				Description: act.Description,
				Scope:       act.Scope,
			})
		}
	}
	return out
}

func (m *Manager) Start(ctx context.Context) {
	sub := m.bus.Subscribe(nil, 128)
	go func() {
		defer m.bus.Unsubscribe(sub)
		for {
			select {
			case <-ctx.Done():
				return
			case ev, ok := <-sub.C:
				if !ok {
					return
				}
				m.dispatchEvent(ctx, ev)
			}
		}
	}()
}

func (m *Manager) dispatchEvent(ctx context.Context, ev model.Event) {
	m.mu.RLock()
	manifests := append([]Manifest(nil), m.manifests...)
	m.mu.RUnlock()

	if len(manifests) == 0 {
		return
	}
	payloadBytes, err := json.Marshal(ev)
	if err != nil {
		return
	}

	var chSlug string
	switch p := ev.Payload.(type) {
	case *model.Item:
		if p != nil {
			chSlug = p.ChannelSlug
		}
	case *model.Channel:
		if p != nil {
			chSlug = p.Slug
		}
	case map[string]string:
		chSlug = p["channel_slug"]
	case map[string]any:
		if s, ok := p["channel_slug"].(string); ok {
			chSlug = s
		}
	}

	for _, mf := range manifests {
		for _, trig := range mf.Triggers {
			if trig.Event != "*" && trig.Event != ev.Type {
				continue
			}
			if trig.ChannelSlug != "" && trig.ChannelSlug != chSlug {
				continue
			}
			go m.runTrigger(ctx, mf.Name, trig, payloadBytes)
		}
	}
}

func (m *Manager) runTrigger(ctx context.Context, pluginName string, trig TriggerSpec, payload []byte) {
	tctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	if len(trig.Command) > 0 {
		cmd := exec.CommandContext(tctx, trig.Command[0], trig.Command[1:]...)
		cmd.Stdin = bytes.NewReader(payload)
		if out, err := cmd.CombinedOutput(); err != nil {
			log.Printf("plugin %s trigger cmd error: %v (%s)", pluginName, err, strings.TrimSpace(string(out)))
		}
	}
	if trig.WebhookURL != "" {
		req, err := http.NewRequestWithContext(tctx, http.MethodPost, trig.WebhookURL, bytes.NewReader(payload))
		if err != nil {
			return
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := m.client.Do(req)
		if err != nil {
			log.Printf("plugin %s webhook error: %v", pluginName, err)
			return
		}
		resp.Body.Close()
	}
}

func (m *Manager) InvokeAction(ctx context.Context, pluginName, actionID string, payload map[string]any) (string, error) {
	m.mu.RLock()
	var target *ActionSpec
	for _, mf := range m.manifests {
		if mf.Name != pluginName {
			continue
		}
		for i := range mf.Actions {
			if mf.Actions[i].ID == actionID {
				a := mf.Actions[i]
				target = &a
				break
			}
		}
	}
	m.mu.RUnlock()

	if target == nil {
		return "", fmt.Errorf("plugin action %s/%s not found", pluginName, actionID)
	}

	body, _ := json.Marshal(payload)
	tctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()

	if len(target.Command) > 0 {
		cmd := exec.CommandContext(tctx, target.Command[0], target.Command[1:]...)
		cmd.Stdin = bytes.NewReader(body)
		out, err := cmd.CombinedOutput()
		if err != nil {
			return string(out), fmt.Errorf("plugin command failed: %w", err)
		}
		return strings.TrimSpace(string(out)), nil
	}

	if target.Endpoint != "" {
		req, err := http.NewRequestWithContext(tctx, http.MethodPost, target.Endpoint, bytes.NewReader(body))
		if err != nil {
			return "", err
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := m.client.Do(req)
		if err != nil {
			return "", err
		}
		defer resp.Body.Close()
		const limit = 64 * 1024
		out, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
		if err != nil {
			return "", fmt.Errorf("read plugin response: %w", err)
		}
		if resp.StatusCode >= 400 {
			return string(out[:min(len(out), limit)]), fmt.Errorf("plugin endpoint returned %d", resp.StatusCode)
		}
		if len(out) > limit {
			return "", fmt.Errorf("plugin response exceeds 64 KiB")
		}
		return strings.TrimSpace(string(out)), nil
	}

	return "", fmt.Errorf("action %s/%s has no command or endpoint", pluginName, actionID)
}
