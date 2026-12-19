package xdl

import (
	"net/url"
	"path"
	"regexp"
	"strings"
)

var (
	sourceID  = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,180}$`)
	archiveID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,99}$`)
	arxivID   = regexp.MustCompile(`^(?:[0-9]{4}\.[0-9]{4,5}|[a-zA-Z][a-zA-Z.-]+/[0-9]{7})(?:v[1-9][0-9]*)?$`)
	imgurID   = regexp.MustCompile(`^[A-Za-z0-9]{5,12}$`)
)

func mediaLink(platform, kind, id, raw, canon string) MediaLink {
	return MediaLink{Platform: platform, Kind: kind, ItemID: id, Key: platform + ":" + kind + ":" + id, OriginalURL: raw, CanonicalURL: canon}
}

func parseSourceURL(raw string, u *url.URL) (MediaLink, bool) {
	if checkPublicURL(u) != nil || u.Port() != "" && u.Port() != "443" && u.Port() != "80" || strings.Contains(strings.ToLower(u.EscapedPath()), "%2f") {
		return MediaLink{}, false
	}
	host := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
	s := strings.Split(strings.Trim(u.Path, "/"), "/")
	n := len(s)
	for _, part := range s {
		if part == "." || part == ".." || part == "" {
			return MediaLink{}, false
		}
	}
	q := u.Query()
	switch host {
	case "kick.com":
		if !sourceID.MatchString(s[0]) {
			break
		}
		clip := q.Get("clip")
		if n == 3 && s[1] == "clips" {
			clip = s[2]
		}
		if n == 2 && s[0] == "clips" {
			clip = s[1]
		}
		if sourceID.MatchString(clip) {
			canon := "https://kick.com/" + s[0] + "/clips/" + clip
			if s[0] == "clips" {
				canon = "https://kick.com/clips/" + clip
			}
			l := mediaLink("kick", "clip", clip, raw, canon)
			l.User = s[0]
			return l, true
		}
		if n == 3 && s[1] == "videos" || n == 2 && s[0] == "video" {
			if id := s[n-1]; sourceID.MatchString(id) {
				return mediaLink("kick", "vod", id, raw, "https://kick.com/"+strings.Join(s, "/")), true
			}
		}
	case "arxiv.org", "export.arxiv.org":
		if n >= 2 && (s[0] == "abs" || s[0] == "pdf" || s[0] == "html") {
			id := strings.TrimSuffix(strings.Join(s[1:], "/"), ".pdf")
			if arxivID.MatchString(id) {
				return mediaLink("arxiv", "paper", id, raw, "https://arxiv.org/abs/"+id), true
			}
		}
	case "cdn.discordapp.com", "media.discordapp.net":
		if n == 4 && s[0] == "attachments" && digitsOnlyRe.MatchString(s[1]) && digitsOnlyRe.MatchString(s[2]) {
			u.Fragment = ""
			return mediaLink("discord", "attachment", s[2], raw, u.String()), true
		}
	case "imgur.com", "i.imgur.com", "m.imgur.com":
		kind := "image"
		switch {
		case n == 1:
			if s[0] == "gallery" || s[0] == "upload" || s[0] == "search" || s[0] == "signin" || s[0] == "register" {
				return MediaLink{}, false
			}
		case n == 2 && (s[0] == "a" || s[0] == "gallery"):
			kind = s[0]
		case n == 3 && (s[0] == "t" || s[0] == "r" || s[0] == "topic"):
			kind = "gallery"
		default:
			return MediaLink{}, false
		}
		basename := s[n-1]
		ext := path.Ext(basename)
		id := strings.TrimSuffix(basename, ext)
		id = id[strings.LastIndex(id, "-")+1:]
		if !imgurID.MatchString(id) {
			break
		}
		canon := "https://imgur.com/" + id
		if kind != "image" {
			canon = "https://imgur.com/" + kind + "/" + id
		}
		if ext != "" && n == 1 {
			if ext == ".gifv" {
				ext = ".mp4"
			}
			if fileTypes[strings.ToLower(ext)] == "" {
				break
			}
			kind = "file"
			canon = "https://i.imgur.com/" + id + ext
		}
		return mediaLink("imgur", kind, id, raw, canon), true
	case "archive.org":
		if n >= 2 && (s[0] == "details" || s[0] == "embed" || s[0] == "download") && archiveID.MatchString(s[1]) {
			if n > 2 && s[0] == "download" {
				return mediaLink("internet_archive", "file", strings.Join(s[1:], "/"), raw, u.String()), true
			}
			return mediaLink("internet_archive", "item", s[1], raw, "https://archive.org/details/"+s[1]), true
		}
	case "streamable.com":
		id := s[0]
		if n >= 2 && (s[0] == "e" || s[0] == "s" || s[0] == "o") {
			id = s[1]
		} else if n != 1 {
			break
		}
		if sourceID.MatchString(id) && id != "login" && id != "signup" && id != "pricing" && id != "upload" {
			return mediaLink("streamable", "clip", id, raw, "https://streamable.com/"+id), true
		}
	case "freesound.org":
		if n >= 4 && s[0] == "people" && s[2] == "sounds" && digitsOnlyRe.MatchString(s[3]) {
			l := mediaLink("freesound", "sound", s[3], raw, "https://freesound.org/people/"+url.PathEscape(s[1])+"/sounds/"+s[3]+"/")
			l.User = s[1]
			return l, true
		}
		if n == 2 && s[0] == "s" && digitsOnlyRe.MatchString(s[1]) {
			return mediaLink("freesound", "sound", s[1], raw, "https://freesound.org/s/"+s[1]+"/"), true
		}
	case "podcasts.apple.com", "itunes.apple.com":
		episode := q.Get("i")
		show, ok := strings.CutPrefix(s[n-1], "id")
		if ok && digitsOnlyRe.MatchString(show) && digitsOnlyRe.MatchString(episode) && (s[0] == "podcast" || n >= 3 && s[1] == "podcast") {
			l := mediaLink("apple_podcasts", "episode", episode, raw, "https://podcasts.apple.com/podcast/id"+show+"?i="+episode)
			l.User = show
			return l, true
		}
	}
	return MediaLink{}, false
}
