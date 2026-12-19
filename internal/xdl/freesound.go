package xdl

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
)

func licenseLabel(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || strings.TrimPrefix(u.Hostname(), "www.") != "creativecommons.org" {
		return raw
	}
	s := splitPathSegs(u.Path)
	if len(s) < 3 {
		return raw
	}
	if s[0] == "publicdomain" && s[1] == "zero" {
		return "CC0 " + s[2]
	}
	if s[0] == "licenses" {
		return "CC " + strings.ToUpper(s[1]) + " " + s[2]
	}
	return raw
}

func (w *Worker) freesound(ctx context.Context, l MediaLink, _ int64) (sourcePost, error) {
	token := strings.TrimSpace(w.cfg.Media.FreesoundToken)
	var p sourcePost
	var raw string
	if token != "" {
		var sound struct {
			Name, Username, License, Description string
			Previews                             map[string]string
		}
		endpoint := "https://freesound.org/apiv2/sounds/" + l.ItemID + "/"
		err := w.fetch(ctx, endpoint, http.Header{"Authorization": {"Token " + token}}, func(r io.Reader) error { return json.NewDecoder(r).Decode(&sound) })
		if err == nil {
			raw = first(sound.Previews["preview-hq-mp3"], sound.Previews["preview-hq-ogg"], sound.Previews["preview-lq-mp3"])
			p = sourcePost{Title: sound.Name, Creator: sound.Username, License: licenseLabel(sound.License), Text: plainText(sound.Description)}
		}
	}
	if raw == "" {
		page, err := w.page(ctx, l.CanonicalURL)
		if err != nil {
			return p, err
		}
		p = page.post()
		p.Creator = first(l.User, p.Creator)
		if title, creator, ok := strings.Cut(p.Title, " by "); ok {
			p.Title = title
			p.Creator = first(p.Creator, creator)
		}
		raw = first(page.meta["twitter:player:stream"], page.meta["og:audio:secure_url"], page.meta["og:audio"])
		for n := range page.doc.Descendants() {
			if attr(n, "data-sound-id") == l.ItemID {
				p.Title = first(attr(n, "data-title"), p.Title)
				raw = first(attr(n, "data-mp3"), attr(n, "data-ogg"), raw)
			}
			if attr(n, "id") == "share-link" {
				raw = first(attr(n, "data-static-file-url"), raw)
			}
			if n.Data == "a" {
				if href := attr(n, "href"); strings.Contains(href, "creativecommons.org/") && p.License == "" {
					p.License = licenseLabel(href)
				}
			}
		}
	}
	if raw == "" {
		return p, errors.New("Freesound has no public preview")
	}
	p.Detail = "Audio preview"
	name := strings.TrimSuffix(p.Title, path.Ext(p.Title))
	p.Files = []remoteFile{{URL: absoluteURL(l.CanonicalURL, raw), Filename: first(name, "Freesound "+l.ItemID), Want: "audio"}}
	return p, nil
}
