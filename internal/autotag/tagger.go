package autotag

import (
	"context"
	"sort"
	"strings"
	"sync"

	"github.com/user1303836/wzyrm/internal/model"
)

type Suggestion struct {
	Tag    string  `json:"tag"`
	Score  float64 `json:"score"`
	Reason string  `json:"reason"`
}

type CorpusDoc struct {
	Text string
	Tags []string
}

type Input struct {
	Item           *model.Item
	ChannelSlug    string
	ChannelName    string
	ArticleTexts   []string
	UserVocabulary []string
	TaggedCorpus   []CorpusDoc
	MaxTags        int
	VocabularyOnly bool
	Dismissed      map[string]bool
}

type Tagger interface {
	Name() string
	Priority() int
	Suggest(ctx context.Context, in Input) ([]Suggestion, error)
}

type Pipeline struct {
	mu      sync.RWMutex
	taggers []Tagger
}

func NewPipeline(taggers ...Tagger) *Pipeline {
	p := &Pipeline{}
	for _, t := range taggers {
		p.Register(t)
	}
	return p
}

func (p *Pipeline) Register(t Tagger) {
	if t == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.taggers = append(p.taggers, t)
	sort.SliceStable(p.taggers, func(i, j int) bool {
		return p.taggers[i].Priority() > p.taggers[j].Priority()
	})
}

func (p *Pipeline) ActiveProvider() string {
	if p == nil {
		return "local"
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	if len(p.taggers) == 0 {
		return "local"
	}
	return p.taggers[0].Name()
}

func (p *Pipeline) Suggest(ctx context.Context, in Input) []Suggestion {
	if p == nil || in.Item == nil {
		return nil
	}
	maxTags := clampMaxTags(in.MaxTags)

	existing := make(map[string]bool, len(in.Item.Tags))
	for _, tg := range in.Item.Tags {
		existing[strings.ToLower(strings.TrimSpace(tg.Name))] = true
	}
	// Enrichment must never promote a file selection to a post-wide tag.
	for _, file := range in.Item.Attachments {
		for _, tg := range file.Tags {
			existing[strings.ToLower(strings.TrimSpace(tg.Name))] = true
		}
	}

	channelSlug := normalizeTagName(in.ChannelSlug)
	if channelSlug == "" {
		channelSlug = normalizeTagName(in.Item.ChannelSlug)
	}

	p.mu.RLock()
	taggers := append([]Tagger(nil), p.taggers...)
	p.mu.RUnlock()

	seen := make(map[string]bool)
	out := make([]Suggestion, 0, maxTags)

	for _, tg := range taggers {
		if ctx.Err() != nil {
			break
		}
		candidates, err := tg.Suggest(ctx, in)
		if err != nil || len(candidates) == 0 {
			continue
		}
		sort.SliceStable(candidates, func(i, j int) bool {
			if candidates[i].Score != candidates[j].Score {
				return candidates[i].Score > candidates[j].Score
			}
			return candidates[i].Tag < candidates[j].Tag
		})
		for _, c := range candidates {
			norm := normalizeTagName(c.Tag)
			if norm == "" || isBlockedTag(norm) || (channelSlug != "" && norm == channelSlug) || existing[norm] || in.Dismissed[norm] || seen[norm] {
				continue
			}
			seen[norm] = true
			c.Tag = norm
			out = append(out, c)
			if len(out) >= maxTags {
				return out
			}
		}
	}
	return out
}

func clampMaxTags(n int) int {
	if n <= 0 {
		return 2
	}
	if n > 4 {
		return 4
	}
	return n
}

func normalizeTagName(raw string) string {
	s := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(raw), "#"))
	if len(s) < 2 || len(s) > 40 {
		return ""
	}
	for _, r := range s {
		if !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_') {
			return ""
		}
	}
	return s
}

var blockedTags = map[string]bool{
	"image": true, "images": true, "img": true, "pic": true, "photo": true, "photos": true,
	"video": true, "videos": true, "vid": true,
	"audio": true, "sound": true,
	"file": true, "files": true, "document": true, "doc": true, "docs": true,
	"link": true, "links": true, "url": true, "urls": true, "note": true, "notes": true,
	"media": true, "attachment": true, "download": true, "untitled": true,
	"png": true, "jpg": true, "jpeg": true, "webp": true, "gif": true, "svg": true, "heic": true, "avif": true,
	"mp4": true, "mov": true, "webm": true, "mkv": true, "avi": true,
	"mp3": true, "wav": true, "wave": true, "flac": true, "m4a": true, "ogg": true, "opus": true, "aif": true, "aiff": true,
	"pdf": true, "txt": true, "md": true, "html": true, "htm": true, "json": true, "zip": true, "tar": true, "gz": true,
	"http": true, "https": true, "www": true, "com": true, "org": true, "net": true, "io": true, "app": true, "co": true,
}

func isBlockedTag(tag string) bool {
	return blockedTags[tag]
}
