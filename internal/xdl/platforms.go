package xdl

import (
	"context"
	"fmt"
	"html"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/user1303836/wzyrm/internal/config"
	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/model"
)

const (
	PrefKeyAutoDownloadDirectFiles = "auto_download_direct_files"
	PrefKeyAutoDownloadMedia       = "auto_download_media"
	PrefKeyAutoDownloadXMedia      = "auto_download_x_media"
	PrefKeyMediaPlatforms          = "media_platforms"
	PrefKeyMaxDownloadMB           = "max_download_mb"
)

type PlatformSpec struct {
	ID          string
	Label       string
	NeedsYtdlp  bool
	HasFallback bool
	AudioOnly   bool
	extract     extractor
}

var SupportedPlatforms = []PlatformSpec{
	{ID: "x", Label: "X / Twitter", NeedsYtdlp: false, HasFallback: true},
	{ID: "youtube", Label: "YouTube", NeedsYtdlp: true, HasFallback: false},
	{ID: "instagram", Label: "Instagram", NeedsYtdlp: true, HasFallback: true},
	{ID: "tiktok", Label: "TikTok", NeedsYtdlp: true, HasFallback: false},
	{ID: "soundcloud", Label: "SoundCloud", NeedsYtdlp: true, HasFallback: false, AudioOnly: true},
	{ID: "bandcamp", Label: "Bandcamp", NeedsYtdlp: true, HasFallback: false, AudioOnly: true},
	{ID: "pinterest", Label: "Pinterest", NeedsYtdlp: false, HasFallback: true},
	{ID: "arena", Label: "Are.na"},
	{ID: "reddit", Label: "Reddit", NeedsYtdlp: true, HasFallback: true},
	{ID: "bluesky", Label: "Bluesky", NeedsYtdlp: false, HasFallback: true},
	{ID: "vimeo", Label: "Vimeo", NeedsYtdlp: true, HasFallback: false},
	{ID: "twitch", Label: "Twitch Clips", NeedsYtdlp: true, HasFallback: false},
	{ID: "kick", Label: "Kick", extract: (*Worker).kick, HasFallback: true},
	{ID: "arxiv", Label: "arXiv", extract: (*Worker).arxiv},
	{ID: "discord", Label: "Discord", extract: sharedFile},
	{ID: "imgur", Label: "Imgur", extract: (*Worker).imgur},
	{ID: "internet_archive", Label: "Internet Archive", extract: (*Worker).internetArchive, HasFallback: true},
	{ID: "streamable", Label: "Streamable", extract: (*Worker).streamable, HasFallback: true},
	{ID: "freesound", Label: "Freesound", extract: (*Worker).freesound},
	{ID: "apple_podcasts", Label: "Apple Podcasts", extract: (*Worker).applePodcasts},
	{ID: "cosmos", Label: "Cosmos", extract: (*Worker).cosmos},
	{ID: "behance", Label: "Behance", extract: (*Worker).behance},
	{ID: "artstation", Label: "ArtStation", extract: (*Worker).artstation},
	{ID: "flickr", Label: "Flickr", extract: (*Worker).flickr},
	{ID: "tumblr", Label: "Tumblr", extract: (*Worker).tumblr},
	{ID: "wikimedia", Label: "Wikimedia Commons", extract: (*Worker).wikimedia},
	{ID: "substack", Label: "Substack", extract: (*Worker).substack, HasFallback: true},
	{ID: "bandlab", Label: "BandLab", extract: (*Worker).bandlab, HasFallback: true, AudioOnly: true},
	{ID: "bilibili", Label: "Bilibili", NeedsYtdlp: true},
	{ID: "medal", Label: "Medal.tv", extract: (*Worker).medal, HasFallback: true},
	{ID: "facebook", Label: "Facebook", NeedsYtdlp: true},
	{ID: "mastodon", Label: "Mastodon", extract: (*Worker).mastodon},
	{ID: "gdrive", Label: "Google Drive", extract: sharedFile},
	{ID: "dropbox", Label: "Dropbox", extract: sharedFile},
	{ID: "openreview", Label: "OpenReview", extract: (*Worker).openReview},
	{ID: "huggingface_papers", Label: "Hugging Face Papers", extract: (*Worker).huggingFacePaper},
}

var platformByID = func() map[string]PlatformSpec {
	m := make(map[string]PlatformSpec, len(SupportedPlatforms))
	for _, p := range SupportedPlatforms {
		m[p.ID] = p
	}
	return m
}()

type MediaLink struct {
	Platform     string
	Kind         string
	Key          string
	User         string
	ItemID       string
	OriginalURL  string
	CanonicalURL string
}

type MediaSettings struct {
	AutoDownloadDirectFiles bool
	AutoDownloadMedia       bool
	AutoDownloadXMedia      bool
	Platforms               map[string]bool
	Supported               []model.PlatformInfo
	MaxDownloadMB           int64
}

func EffectiveSettings(ctx context.Context, database *db.DB, cfg *config.Config) MediaSettings {
	master, direct := true, true
	xCfgDefault := true
	var cfgPlatforms map[string]bool
	maxMB := int64(500)

	if cfg != nil {
		master = cfg.Media.AutoDownloadMedia
		direct = cfg.Media.AutoDownloadDirectFiles
		xCfgDefault = cfg.Media.AutoDownloadXMedia
		cfgPlatforms = cfg.Media.MediaPlatforms
		if cfg.Media.MaxDownloadMB > 0 {
			maxMB = cfg.Media.MaxDownloadMB
		}
	}

	platforms := make(map[string]bool, len(SupportedPlatforms))
	for _, spec := range SupportedPlatforms {
		enabled := true
		if cfgPlatforms != nil {
			if v, ok := cfgPlatforms[spec.ID]; ok {
				enabled = v
			}
		}
		if spec.ID == "x" && !xCfgDefault {
			if cfgPlatforms == nil {
				enabled = false
			} else if _, explicit := cfgPlatforms["x"]; !explicit {
				enabled = false
			}
		}
		platforms[spec.ID] = enabled
	}

	if database != nil {
		if prefs, err := database.GetUserPrefs(ctx); err == nil {
			if v, ok := prefs[PrefKeyAutoDownloadMedia].(bool); ok {
				master = v
			}
			if v, ok := prefs[PrefKeyAutoDownloadDirectFiles].(bool); ok {
				direct = v
			}
			explicitXInMap := false
			if rawMap, ok := prefs[PrefKeyMediaPlatforms].(map[string]any); ok {
				for id, rawVal := range rawMap {
					if b, isBool := rawVal.(bool); isBool {
						if _, valid := platformByID[id]; valid {
							platforms[id] = b
							if id == "x" {
								explicitXInMap = true
							}
						}
					}
				}
			}
			// Preserve Wave 1 user_prefs.auto_download_x_media toggle when media_platforms.x isn't set explicitly.
			if !explicitXInMap {
				if v, ok := prefs[PrefKeyAutoDownloadXMedia].(bool); ok {
					platforms["x"] = v
				}
			}
			if rawMax, ok := prefs[PrefKeyMaxDownloadMB].(float64); ok && rawMax >= 1 {
				maxMB = int64(rawMax)
			}
		}
	}

	supported := make([]model.PlatformInfo, 0, len(SupportedPlatforms))
	for _, spec := range SupportedPlatforms {
		supported = append(supported, model.PlatformInfo{
			ID:          spec.ID,
			Label:       spec.Label,
			Enabled:     platforms[spec.ID],
			NeedsYtdlp:  spec.NeedsYtdlp,
			HasFallback: spec.HasFallback,
		})
	}

	return MediaSettings{
		AutoDownloadMedia:       master,
		AutoDownloadDirectFiles: direct,
		AutoDownloadXMedia:      master && platforms["x"],
		Platforms:               platforms,
		Supported:               supported,
		MaxDownloadMB:           maxMB,
	}
}

func ExtractMediaURLs(body string) []MediaLink {
	return captureLinks(body, false)
}

func captureLinks(body string, direct bool) []MediaLink {
	urls := db.ExtractURLs(body)
	if len(urls) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(urls))
	var out []MediaLink
	for _, raw := range urls {
		ml, ok := ParseMediaURL(raw)
		if !ok && direct {
			ml, ok = directLink(raw)
		}
		if !ok {
			continue
		}
		if _, dup := seen[ml.Key]; dup {
			continue
		}
		seen[ml.Key] = struct{}{}
		out = append(out, ml)
	}
	return out
}

var (
	digitsOnlyRe = regexp.MustCompile(`^[0-9]+$`)
	vttTagRe     = regexp.MustCompile(`<[^>]+>`)
	vttTimeRe    = regexp.MustCompile(`^(?:(\d{1,6}):)?(\d{1,2}):([0-5]\d)[.,](\d{3})\s*-->`)
)

func ParseMediaURL(raw string) (MediaLink, bool) {
	if tw, ok := ParseTweetURL(raw); ok {
		return MediaLink{
			Platform:     "x",
			Key:          "x:" + tw.TweetID,
			User:         tw.User,
			ItemID:       tw.TweetID,
			OriginalURL:  tw.OriginalURL,
			CanonicalURL: tw.CanonicalURL,
		}, true
	}

	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return MediaLink{}, false
	}
	host := strings.ToLower(u.Hostname())
	if host == "are.na" || host == "www.are.na" {
		return parseArenaURL(raw, u)
	}
	cleanHost := strings.TrimPrefix(host, "www.")
	cleanHost = strings.TrimPrefix(cleanHost, "m.")
	cleanHost = strings.TrimPrefix(cleanHost, "mobile.")

	segs := splitPathSegs(u.Path)

	switch {
	case cleanHost == "youtu.be" && len(segs) >= 1:
		id := segs[0]
		return MediaLink{Platform: "youtube", Key: "youtube:" + id, ItemID: id, OriginalURL: raw, CanonicalURL: "https://www.youtube.com/watch?v=" + id}, true

	case cleanHost == "youtube.com" || cleanHost == "music.youtube.com":
		if len(segs) >= 1 && segs[0] == "watch" {
			if id := strings.TrimSpace(u.Query().Get("v")); id != "" {
				return MediaLink{Platform: "youtube", Key: "youtube:" + id, ItemID: id, OriginalURL: raw, CanonicalURL: "https://www.youtube.com/watch?v=" + id}, true
			}
		}
		if len(segs) >= 2 && (segs[0] == "shorts" || segs[0] == "live" || segs[0] == "embed") {
			id := segs[1]
			return MediaLink{Platform: "youtube", Key: "youtube:" + id, ItemID: id, OriginalURL: raw, CanonicalURL: "https://www.youtube.com/watch?v=" + id}, true
		}

	case cleanHost == "instagram.com":
		if len(segs) >= 2 && (segs[0] == "p" || segs[0] == "reel" || segs[0] == "reels" || segs[0] == "tv") {
			id := segs[1]
			return MediaLink{Platform: "instagram", Key: "instagram:" + id, ItemID: id, OriginalURL: raw, CanonicalURL: fmt.Sprintf("https://www.instagram.com/%s/%s/", segs[0], id)}, true
		}

	case cleanHost == "tiktok.com" || cleanHost == "vm.tiktok.com" || cleanHost == "vt.tiktok.com":
		if (cleanHost == "vm.tiktok.com" || cleanHost == "vt.tiktok.com") && len(segs) >= 1 {
			id := segs[0]
			return MediaLink{Platform: "tiktok", Key: "tiktok:" + id, ItemID: id, OriginalURL: raw, CanonicalURL: raw}, true
		}
		if len(segs) >= 3 && (segs[1] == "video" || segs[1] == "photo") {
			id := segs[2]
			return MediaLink{Platform: "tiktok", Key: "tiktok:" + id, User: strings.TrimPrefix(segs[0], "@"), ItemID: id, OriginalURL: raw, CanonicalURL: raw}, true
		}

	case cleanHost == "soundcloud.com" || cleanHost == "on.soundcloud.com":
		if cleanHost == "on.soundcloud.com" && len(segs) >= 1 {
			return MediaLink{Platform: "soundcloud", Key: "soundcloud:" + segs[0], ItemID: segs[0], OriginalURL: raw, CanonicalURL: raw}, true
		}
		if len(segs) >= 2 && segs[0] != "discover" && segs[0] != "search" && segs[0] != "feed" && segs[1] != "sets" {
			key := segs[0] + "/" + segs[1]
			canon := "https://soundcloud.com/" + key
			if len(segs) >= 3 && strings.HasPrefix(segs[2], "s-") {
				canon += "/" + segs[2]
			}
			return MediaLink{Platform: "soundcloud", Key: "soundcloud:" + key, User: segs[0], ItemID: segs[1], OriginalURL: raw, CanonicalURL: canon}, true
		}

	case strings.HasSuffix(cleanHost, ".bandcamp.com"):
		if len(segs) >= 2 && (segs[0] == "track" || segs[0] == "album") {
			artist := strings.TrimSuffix(cleanHost, ".bandcamp.com")
			key := artist + "/" + segs[0] + "/" + segs[1]
			return MediaLink{Platform: "bandcamp", Key: "bandcamp:" + key, User: artist, ItemID: segs[1], OriginalURL: raw, CanonicalURL: fmt.Sprintf("https://%s/%s/%s", cleanHost, segs[0], segs[1])}, true
		}

	case cleanHost == "pin.it" && len(segs) >= 1:
		return MediaLink{Platform: "pinterest", Key: "pinterest:" + segs[0], ItemID: segs[0], OriginalURL: raw, CanonicalURL: raw}, true

	case cleanHost == "pinterest.com" || strings.HasPrefix(cleanHost, "pinterest."):
		if len(segs) >= 2 && segs[0] == "pin" {
			return MediaLink{Platform: "pinterest", Key: "pinterest:" + segs[1], ItemID: segs[1], OriginalURL: raw, CanonicalURL: "https://www.pinterest.com/pin/" + segs[1] + "/"}, true
		}

	case cleanHost == "reddit.com" || cleanHost == "old.reddit.com" || cleanHost == "np.reddit.com":
		if len(segs) >= 4 && segs[0] == "r" && segs[2] == "comments" {
			id := segs[3]
			return MediaLink{Platform: "reddit", Key: "reddit:" + id, User: segs[1], ItemID: id, OriginalURL: raw, CanonicalURL: fmt.Sprintf("https://www.reddit.com/r/%s/comments/%s", segs[1], id)}, true
		}
	case cleanHost == "redd.it" && len(segs) >= 1:
		return MediaLink{Platform: "reddit", Key: "reddit:" + segs[0], ItemID: segs[0], OriginalURL: raw, CanonicalURL: "https://www.reddit.com/comments/" + segs[0]}, true
	case cleanHost == "v.redd.it" && len(segs) >= 1:
		return MediaLink{Platform: "reddit", Key: "reddit:" + segs[0], ItemID: segs[0], OriginalURL: raw, CanonicalURL: raw}, true

	case cleanHost == "bsky.app":
		if len(segs) >= 4 && segs[0] == "profile" && segs[2] == "post" {
			return MediaLink{Platform: "bluesky", Key: "bluesky:" + segs[1] + ":" + segs[3], User: segs[1], ItemID: segs[3], OriginalURL: raw, CanonicalURL: fmt.Sprintf("https://bsky.app/profile/%s/post/%s", segs[1], segs[3])}, true
		}

	case cleanHost == "vimeo.com" && len(segs) >= 1 && digitsOnlyRe.MatchString(segs[0]):
		return MediaLink{Platform: "vimeo", Key: "vimeo:" + segs[0], ItemID: segs[0], OriginalURL: raw, CanonicalURL: "https://vimeo.com/" + segs[0]}, true
	case cleanHost == "player.vimeo.com" && len(segs) >= 2 && segs[0] == "video" && digitsOnlyRe.MatchString(segs[1]):
		return MediaLink{Platform: "vimeo", Key: "vimeo:" + segs[1], ItemID: segs[1], OriginalURL: raw, CanonicalURL: "https://vimeo.com/" + segs[1]}, true

	case cleanHost == "clips.twitch.tv" && len(segs) >= 1:
		return MediaLink{Platform: "twitch", Key: "twitch:" + segs[0], ItemID: segs[0], OriginalURL: raw, CanonicalURL: raw}, true
	case cleanHost == "twitch.tv":
		if len(segs) >= 3 && segs[1] == "clip" {
			return MediaLink{Platform: "twitch", Key: "twitch:" + segs[2], User: segs[0], ItemID: segs[2], OriginalURL: raw, CanonicalURL: raw}, true
		}
		if len(segs) >= 2 && segs[0] == "videos" && digitsOnlyRe.MatchString(segs[1]) {
			return MediaLink{Platform: "twitch", Key: "twitch:" + segs[1], ItemID: segs[1], OriginalURL: raw, CanonicalURL: raw}, true
		}
	}

	return parseSourceURL(raw, u)
}

func splitPathSegs(p string) []string {
	trimmed := strings.Trim(p, "/")
	if trimmed == "" {
		return nil
	}
	parts := strings.Split(trimmed, "/")
	out := make([]string, 0, len(parts))
	for _, s := range parts {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

func ParseSubtitleText(raw string) string {
	text, _ := ParseSubtitles(raw)
	return text
}

func ParseSubtitles(raw string) (string, []model.TranscriptCue) {
	const maxCaptionBytes = 120 * 1024
	lines := strings.Split(strings.ReplaceAll(strings.TrimPrefix(raw, "\ufeff"), "\r\n", "\n"), "\n")
	var text strings.Builder
	var cues []model.TranscriptCue
	var prev string
	var skip, timed bool
	var start int64
	for i, line := range lines {
		t := strings.TrimSpace(line)
		if t == "" {
			skip, timed = false, false
			continue
		}
		if skip {
			continue
		}
		if m := vttTimeRe.FindStringSubmatch(t); m != nil {
			h, _ := strconv.ParseInt(m[1], 10, 64)
			minute, _ := strconv.ParseInt(m[2], 10, 64)
			sec, _ := strconv.ParseInt(m[3], 10, 64)
			ms, _ := strconv.ParseInt(m[4], 10, 64)
			start = ((h*60+minute)*60+sec)*1000 + ms
			timed = true
			continue
		}
		if !timed {
			upper := strings.ToUpper(t)
			skip = upper == "STYLE" || upper == "REGION" || upper == "NOTE" || strings.HasPrefix(upper, "NOTE ")
			if skip || strings.HasPrefix(upper, "WEBVTT") || strings.HasPrefix(upper, "KIND:") ||
				strings.HasPrefix(upper, "LANGUAGE:") || (i+1 < len(lines) && vttTimeRe.MatchString(strings.TrimSpace(lines[i+1]))) {
				continue
			}
		}
		cleaned := strings.Join(strings.Fields(html.UnescapeString(vttTagRe.ReplaceAllString(t, ""))), " ")
		if cleaned == "" || cleaned == prev {
			continue
		}
		// Keep rolling captions aligned with the first cue that introduced each word.
		part := strings.TrimPrefix(cleaned, prev+" ")
		prev = cleaned
		space := maxCaptionBytes - text.Len()
		if text.Len() > 0 {
			space--
		}
		if space <= 0 {
			break
		}
		if len(part) > space {
			part = part[:space]
			for len(part) > 0 && !utf8.ValidString(part) {
				part = part[:len(part)-1]
			}
			if part == "" {
				break
			}
		}
		if text.Len() > 0 {
			text.WriteByte(' ')
		}
		text.WriteString(part)
		if timed {
			if n := len(cues); n > 0 && cues[n-1].StartMs == start {
				cues[n-1].Text += " " + part
			} else {
				cues = append(cues, model.TranscriptCue{StartMs: start, Text: part})
			}
		}
	}
	return text.String(), cues
}
