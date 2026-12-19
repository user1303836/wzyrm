package xdl

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
)

type tumblrMedia struct {
	URL      string
	Width    int
	Original bool `json:"hasOriginalDimensions"`
}
type tumblrBlock struct {
	Type, Text, URL string
	Media           json.RawMessage
}

func (b tumblrBlock) best() string {
	var images []tumblrMedia
	if json.Unmarshal(b.Media, &images) != nil {
		var video tumblrMedia
		_ = json.Unmarshal(b.Media, &video)
		return first(video.URL, b.URL)
	}
	var best tumblrMedia
	for _, m := range images {
		if m.URL != "" && (m.Original || best.URL == "" || m.Width > best.Width) {
			best = m
		}
		if best.Original {
			break
		}
	}
	return first(best.URL, b.URL)
}

func (w *Worker) tumblr(ctx context.Context, l MediaLink, _ int64) (sourcePost, error) {
	page, err := w.page(ctx, l.CanonicalURL)
	if err != nil {
		return sourcePost{}, err
	}
	p := page.post()
	p.Creator = l.User
	for n := range page.doc.Descendants() {
		if n.Data != "script" || n.FirstChild == nil || attr(n, "id") != "___INITIAL_STATE___" {
			continue
		}
		var state struct {
			PeeprRoute struct {
				InitialTimeline struct {
					Objects []struct {
						ID                json.Number
						Summary, BlogName string
						Content           []tumblrBlock
						Trail             []struct{ Content []tumblrBlock }
					}
				}
			}
		}
		if json.Unmarshal([]byte(n.FirstChild.Data), &state) != nil {
			continue
		}
		for _, post := range state.PeeprRoute.InitialTimeline.Objects {
			if post.ID.String() != l.ItemID {
				continue
			}
			p.Title, p.Creator = first(post.Summary, p.Title), first(post.BlogName, l.User)
			var text []string
			add := func(blocks []tumblrBlock) {
				for _, b := range blocks {
					switch b.Type {
					case "text":
						text = append(text, b.Text)
					case "image", "video", "audio":
						p.add(b.best())
					}
				}
			}
			for _, trail := range post.Trail {
				add(trail.Content)
			}
			add(post.Content)
			p.Text = strings.Join(text, "\n\n")
			if len(p.Files) > 0 || p.Text != "" {
				return p, nil
			}
		}
	}
	for n := range page.doc.Descendants() {
		if n.Data == "img" || n.Data == "video" || n.Data == "source" {
			if raw := first(bestSrcset(attr(n, "srcset")), attr(n, "src")); strings.Contains(raw, "media.tumblr.com/") {
				p.add(raw)
			}
		}
	}
	if len(p.Files) == 0 {
		p.add(first(page.meta["og:video:secure_url"], page.meta["og:video"], page.meta["og:image"]))
	}
	if len(p.Files) == 0 {
		return p, errors.New("no public Tumblr post media were available")
	}
	return p, nil
}
