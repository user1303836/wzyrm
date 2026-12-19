package xdl

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
)

func (w *Worker) imgur(ctx context.Context, l MediaLink, _ int64) (sourcePost, error) {
	if l.Kind == "file" {
		return sourcePost{Files: []remoteFile{{URL: l.CanonicalURL}}}, nil
	}
	page, err := w.page(ctx, l.CanonicalURL)
	var p sourcePost
	if err == nil {
		p = page.post()
		for n := range page.doc.Descendants() {
			if n.Data != "script" || n.FirstChild == nil {
				continue
			}
			_, data, ok := strings.Cut(n.FirstChild.Data, "postDataJSON=")
			if !ok {
				continue
			}
			var raw string
			var post struct {
				ID, Title, Description string
				Account                struct{ Username string }
				Media                  []struct {
					URL, ID, Ext string
					Metadata     struct {
						HasSound bool `json:"has_sound"`
					}
				}
			}
			if json.NewDecoder(strings.NewReader(strings.ReplaceAll(data, `\'`, "'"))).Decode(&raw) != nil || json.Unmarshal([]byte(raw), &post) != nil || post.ID != l.ItemID {
				continue
			}
			p.Title, p.Creator, p.Text = first(post.Title, p.Title), post.Account.Username, post.Description
			for _, m := range post.Media {
				raw := m.URL
				if m.Metadata.HasSound && strings.HasSuffix(raw, ".gif") {
					raw = strings.TrimSuffix(raw, ".gif") + ".mp4"
				}
				p.add(raw)
			}
			if len(p.Files) > 0 {
				return p, nil
			}
		}
		if raw := first(page.meta["og:video:secure_url"], page.meta["og:video"]); raw != "" && l.Kind != "a" {
			p.add(raw)
			return p, nil
		}
	}
	if err == errSourceLimited {
		return p, err
	}
	if l.Kind == "a" || l.Kind == "gallery" {
		var result struct {
			Data struct{ Images []struct{ Hash, Ext string } }
		}
		if err := w.getJSON(ctx, "https://imgur.com/ajaxalbums/getimages/"+l.ItemID+"/hit.json", &result); err == nil {
			for _, i := range result.Data.Images {
				if imgurID.MatchString(i.Hash) && fileTypes[i.Ext] != "" {
					p.add("https://i.imgur.com/" + i.Hash + i.Ext)
				}
			}
			if len(p.Files) > 0 {
				return p, nil
			}
		}
		if l.Kind == "a" {
			return p, errors.New("Imgur album is unavailable")
		}
	}
	if raw := page.meta["og:image"]; strings.Contains(raw, "/"+l.ItemID+".") {
		p.add(strings.SplitN(raw, "?", 2)[0])
	} else if l.Kind == "image" {
		p.add("https://i.imgur.com/" + l.ItemID + ".jpg")
	}
	if len(p.Files) == 0 {
		return p, errors.New("Imgur post is unavailable")
	}
	return p, nil
}
