package xdl

import (
	"context"
	"errors"
	"net/url"
	"path"
	"strings"
)

func discord(_ *Worker, _ context.Context, l MediaLink, _ int64) (sourcePost, error) {
	u, _ := url.Parse(l.CanonicalURL)
	return sourcePost{Files: []remoteFile{{URL: l.CanonicalURL, Filename: path.Base(u.Path), Shared: true}}}, nil
}

func (w *Worker) kick(ctx context.Context, l MediaLink, _ int64) (sourcePost, error) {
	if l.Kind == "vod" {
		return sourcePost{}, errYtdlpRequired
	}
	var result struct {
		Clip struct {
			Title       string
			Channel     struct{ Username string }
			ClipURL     string `json:"clip_url"`
			VideoURL    string `json:"video_url"`
			PlaybackURL string `json:"playback_url"`
		}
	}
	if err := w.getJSON(ctx, "https://kick.com/api/v2/clips/"+l.ItemID, &result); err != nil {
		return sourcePost{}, err
	}
	clip := result.Clip
	p := sourcePost{Title: clip.Title, Creator: clip.Channel.Username}
	for _, raw := range []string{clip.VideoURL, clip.ClipURL, clip.PlaybackURL} {
		if u, ok := arenaHTTPURL(raw); ok && !strings.HasSuffix(u.Path, ".m3u8") {
			p.Files = []remoteFile{{URL: raw, Want: "video"}}
			return p, nil
		}
	}
	return p, errYtdlpRequired
}

func (w *Worker) streamable(ctx context.Context, l MediaLink, limit int64) (sourcePost, error) {
	var video struct {
		Title string
		Files map[string]struct {
			URL  string
			Size int64
		}
	}
	if err := w.getJSON(ctx, "https://api.streamable.com/videos/"+l.ItemID, &video); err != nil {
		return sourcePost{}, err
	}
	p := sourcePost{Title: video.Title}
	err := errors.New("Streamable clip is unavailable or expired")
	for _, key := range []string{"mp4", "original", "mp4-mobile"} {
		file := video.Files[key]
		if file.Size > limit {
			err = errDownloadLimit
			continue
		}
		if raw := absoluteURL(l.CanonicalURL, file.URL); raw != "" {
			p.Files = []remoteFile{{URL: raw, Filename: l.ItemID + ".mp4", Want: "video"}}
			return p, nil
		}
	}
	return p, err
}
