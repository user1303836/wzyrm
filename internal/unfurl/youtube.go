package unfurl

import (
	"encoding/json"
	"net/url"
	"strings"

	"golang.org/x/net/html"
)

func isYouTubeURL(u *url.URL) bool {
	if u == nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host == "youtube.com" || strings.HasSuffix(host, ".youtube.com") || host == "youtu.be"
}

type ytPlayerResponse struct {
	VideoDetails struct {
		VideoID          string `json:"videoId"`
		Title            string `json:"title"`
		Author           string `json:"author"`
		ShortDescription string `json:"shortDescription"`
		Thumbnail        struct {
			Thumbnails []struct {
				URL    string `json:"url"`
				Width  int    `json:"width"`
				Height int    `json:"height"`
			} `json:"thumbnails"`
		} `json:"thumbnail"`
	} `json:"videoDetails"`
}

func extractYouTubeDetails(doc *html.Node) (title, author, description, imageURL string) {
	if doc == nil {
		return "", "", "", ""
	}
	var rawJSON string
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if rawJSON != "" {
			return
		}
		if n.Type == html.ElementNode && strings.EqualFold(n.Data, "script") {
			var sb strings.Builder
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				if c.Type == html.TextNode {
					sb.WriteString(c.Data)
				}
			}
			script := sb.String()
			if idx := strings.Index(script, "ytInitialPlayerResponse"); idx >= 0 {
				if obj := extractJSONObjectAfter(script[idx:]); obj != "" {
					rawJSON = obj
					return
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)

	if rawJSON == "" {
		return "", "", "", ""
	}
	var parsed ytPlayerResponse
	if err := json.Unmarshal([]byte(rawJSON), &parsed); err != nil {
		return "", "", "", ""
	}
	vd := parsed.VideoDetails
	bestW := 0
	for _, th := range vd.Thumbnail.Thumbnails {
		if th.URL != "" && th.Width >= bestW {
			bestW = th.Width
			imageURL = th.URL
		}
	}
	return strings.TrimSpace(vd.Title), strings.TrimSpace(vd.Author), strings.TrimSpace(vd.ShortDescription), strings.TrimSpace(imageURL)
}

func extractJSONObjectAfter(s string) string {
	start := strings.IndexByte(s, '{')
	if start < 0 {
		return ""
	}
	depth := 0
	inStr := false
	escaped := false
	for i := start; i < len(s); i++ {
		b := s[i]
		if inStr {
			if escaped {
				escaped = false
				continue
			}
			if b == '\\' {
				escaped = true
			} else if b == '"' {
				inStr = false
			}
			continue
		}
		switch b {
		case '"':
			inStr = true
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return s[start : i+1]
			}
		}
	}
	return ""
}
