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
	if link, ok := creativeLink(raw, host, s, q); ok {
		return link, true
	}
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

func creativeLink(raw, host string, s []string, q url.Values) (MediaLink, bool) {
	n := len(s)
	switch {
	case host == "cosmos.so":
		if n == 2 && s[0] == "e" && sourceID.MatchString(s[1]) {
			return mediaLink("cosmos", "element", s[1], raw, "https://www.cosmos.so/e/"+s[1]), true
		}
		if (n == 2 || n == 3 && sourceID.MatchString(s[2])) && sourceID.MatchString(s[0]) && sourceID.MatchString(s[1]) {
			switch s[0] {
			case "search", "explore", "brand", "settings", "auth", "api", "help", "discover", "login":
				return MediaLink{}, false
			}
			id := strings.Join(s, "/")
			l := mediaLink("cosmos", "cluster", id, raw, "https://www.cosmos.so/"+id)
			l.User = s[0]
			return l, true
		}
	case host == "behance.net":
		if n >= 2 && s[0] == "gallery" && digitsOnlyRe.MatchString(s[1]) {
			canon := "https://www.behance.net/gallery/" + s[1]
			if n >= 3 {
				canon += "/" + url.PathEscape(s[2])
			}
			return mediaLink("behance", "project", s[1], raw, canon), true
		}
		if n == 3 && s[0] == "embed" && s[1] == "project" && digitsOnlyRe.MatchString(s[2]) {
			return mediaLink("behance", "project", s[2], raw, "https://www.behance.net/gallery/"+s[2]), true
		}
	case host == "artstation.com" || strings.HasSuffix(host, ".artstation.com"):
		if n >= 2 && (s[0] == "artwork" || s[0] == "projects") {
			if id := strings.TrimSuffix(s[1], ".json"); sourceID.MatchString(id) {
				return mediaLink("artstation", "project", id, raw, "https://www.artstation.com/artwork/"+id), true
			}
		}
	case host == "flickr.com" || host == "m.flickr.com":
		if n >= 3 && s[0] == "photos" && !strings.ContainsAny(s[1], ":?#\\") {
			base := "https://www.flickr.com/photos/" + url.PathEscape(s[1]) + "/"
			if digitsOnlyRe.MatchString(s[2]) {
				return mediaLink("flickr", "photo", s[2], raw, base+s[2]+"/"), true
			}
			if n >= 4 && (s[2] == "sets" || s[2] == "albums") && digitsOnlyRe.MatchString(s[3]) {
				return mediaLink("flickr", "album", s[3], raw, base+"albums/"+s[3]+"/"), true
			}
		}
	case host == "tumblr.com" || strings.HasSuffix(host, ".tumblr.com"):
		var user, id string
		switch {
		case host == "tumblr.com" && n >= 4 && s[0] == "blog" && s[1] == "view":
			user, id = s[2], s[3]
		case host == "tumblr.com" && n >= 2:
			user, id = s[0], s[1]
		case host != "tumblr.com" && n >= 2 && s[0] == "post":
			user, id = strings.TrimSuffix(host, ".tumblr.com"), s[1]
		}
		if sourceID.MatchString(user) && digitsOnlyRe.MatchString(id) {
			l := mediaLink("tumblr", "post", id, raw, "https://www.tumblr.com/"+user+"/"+id)
			l.User = user
			return l, true
		}
	case host == "commons.wikimedia.org" || host == "commons.m.wikimedia.org":
		var name string
		switch {
		case n >= 2 && s[0] == "wiki":
			name = strings.Join(s[1:], "/")
		case n == 2 && s[0] == "w" && s[1] == "index.php":
			name = q.Get("title")
		}
		if strings.HasPrefix(name, "Special:FilePath/") {
			name = "File:" + strings.TrimPrefix(name, "Special:FilePath/")
		}
		name = strings.ReplaceAll(name, " ", "_")
		if strings.HasPrefix(name, "File:") && len(name) > 5 && !strings.ContainsAny(name, "/|\\") {
			return mediaLink("wikimedia", "file", name, raw, "https://commons.wikimedia.org/wiki/"+url.PathEscape(name)), true
		}
	case strings.HasSuffix(host, ".substack.com"):
		if n == 2 && s[0] == "p" && sourceID.MatchString(s[1]) {
			l := mediaLink("substack", "post", s[1], raw, "https://"+host+"/p/"+s[1])
			l.Key += ":" + host
			return l, true
		}
	case host == "bandlab.com":
		var id, kind string
		if n == 2 && (s[0] == "post" || s[0] == "track" || s[0] == "revision") {
			id, kind = s[1], s[0]
			if rev := q.Get("revId"); rev != "" {
				id, kind = rev, "revision"
			}
		} else if n == 1 && s[0] == "embed" {
			id, kind = q.Get("id"), "revision"
		}
		if sourceID.MatchString(id) {
			canon := "https://www.bandlab.com/" + kind + "/" + id
			if key := q.Get("sharedKey"); key != "" {
				canon += "?sharedKey=" + url.QueryEscape(key)
			}
			return mediaLink("bandlab", kind, id, raw, canon), true
		}
	}
	return MediaLink{}, false
}
