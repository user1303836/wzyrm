package xdl

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
)

func (w *Worker) medal(ctx context.Context, l MediaLink, _ int64) (sourcePost, error) {
	page, err := w.page(ctx, l.CanonicalURL)
	if err != nil {
		return sourcePost{}, err
	}
	p := page.post()
	var video string
	for n := range page.doc.Descendants() {
		if n.Data != "script" || attr(n, "type") != "application/ld+json" || n.FirstChild == nil {
			continue
		}
		var data struct {
			Type             string `json:"@type"`
			Name, ContentURL string
			Author           struct{ Name string }
		}
		if json.Unmarshal([]byte(n.FirstChild.Data), &data) == nil && data.Type == "VideoObject" {
			p.Title = first(data.Name, p.Title)
			p.Creator = first(data.Author.Name, p.Creator)
			video = data.ContentURL
			break
		}
	}
	if raw := first(video, page.meta["og:video:secure_url"], page.meta["og:video:url"], page.meta["og:video"]); raw != "" {
		p.Files = []remoteFile{{URL: raw, Want: "video", Filename: "Medal-" + l.ItemID + ".mp4"}}
		return p, nil
	}
	return p, errYtdlpRequired
}

func (w *Worker) mastodon(ctx context.Context, l MediaLink, _ int64) (sourcePost, error) {
	u, _ := url.Parse(l.CanonicalURL)
	var status struct {
		ID, Visibility, URL, URI, Content string
		Account                           struct {
			Acct, Username string
			DisplayName    string `json:"display_name"`
		}
		Media []struct {
			Type, URL, Description string
			RemoteURL              string `json:"remote_url"`
		} `json:"media_attachments"`
	}
	if err := w.getJSON(ctx, "https://"+u.Host+"/api/v1/statuses/"+l.ItemID, &status); err != nil {
		return sourcePost{}, err
	}
	a := status.Account
	if status.ID != l.ItemID || (status.Visibility != "public" && status.Visibility != "unlisted") || !strings.EqualFold(first(a.Acct, a.Username), l.User) {
		return sourcePost{}, errPrivateSource
	}
	// Local URLs and ActivityPub URIs both identify the status. A remote
	// account may point to its original server with a different post ID.
	valid := false
	for _, raw := range []string{status.URL, status.URI} {
		ref, err := url.Parse(raw)
		if err != nil || checkPublicURL(ref) != nil {
			continue
		}
		other, ok := mastodonURL(raw, ref.Hostname(), strings.Split(strings.Trim(ref.Path, "/"), "/"))
		if !ok {
			continue
		}
		if other.ItemID == l.ItemID && strings.EqualFold(other.User, l.User) && strings.EqualFold(ref.Hostname(), u.Hostname()) || strings.EqualFold(other.User+"@"+ref.Hostname(), l.User) {
			valid = true
			break
		}
	}
	if !valid || len(status.Media) == 0 {
		return sourcePost{}, errors.New("no public Mastodon attachments")
	}
	handle := a.Acct
	if !strings.Contains(handle, "@") {
		handle = first(handle, a.Username) + "@" + u.Hostname()
	}
	p := sourcePost{Title: first(a.DisplayName, a.Username, l.User), Creator: "@" + handle, Text: plainText(status.Content)}
	for _, media := range status.Media {
		switch media.Type {
		case "image", "audio", "video", "gifv", "unknown":
			file := remoteFile{URL: first(media.URL, media.RemoteURL)}
			if media.RemoteURL != "" && media.RemoteURL != file.URL {
				file.Alternatives = []string{media.RemoteURL}
			}
			if media.Description != "" {
				file.Metadata = map[string]any{"alt_text": buildConcisePreview(media.Description, 1024)}
			}
			if file.URL != "" {
				p.Files = append(p.Files, file)
			}
		}
	}
	if len(p.Files) == 0 {
		return sourcePost{}, errInvalidFile
	}
	return p, nil
}

func (w *Worker) resolveShortVideo(ctx context.Context, link MediaLink) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, defaultHTTPAPITimeout)
	defer cancel()
	resp, err := w.request(ctx, http.MethodGet, link.CanonicalURL, nil)
	if err != nil {
		return "", err
	}
	resp.Body.Close()
	video, ok := ParseMediaURL(resp.Request.URL.String())
	if !ok || video.Platform != link.Platform || video.Kind == "short" {
		return "", errors.New("this link did not lead to a public video")
	}
	return video.CanonicalURL, nil
}
