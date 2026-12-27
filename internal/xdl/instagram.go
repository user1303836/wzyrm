package xdl

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/net/html"
)

const instagramBase = "https://www.instagram.com"

var (
	instagramPostPath  = regexp.MustCompile(`^/(?:([a-zA-Z0-9_.]{1,30})/)?(p|reel|reels|tv)/([A-Za-z0-9_-]{1,64})(?:/embed(?:/captioned)?)?/?$`)
	instagramSharePath = regexp.MustCompile(`^/share/(?:p/|reel/|reels/)?([A-Za-z0-9_-]{1,64})/?$`)
	instagramUser      = regexp.MustCompile(`^[A-Za-z0-9_.]{1,30}$`)
)

func instagramFilenameUser(user string) string {
	if !instagramUser.MatchString(user) || strings.Trim(user, ".") != user || strings.Contains(user, "..") {
		return "ig"
	}
	return user
}

func parseInstagramURL(raw string, u *url.URL) (MediaLink, bool) {
	if u.User != nil || u.Port() != "" && u.Port() != "443" && u.Port() != "80" || strings.Contains(strings.ToLower(u.EscapedPath()), "%2f") {
		return MediaLink{}, false
	}
	if m := instagramSharePath.FindStringSubmatch(u.Path); m != nil {
		if m[1] == "p" || m[1] == "reel" || m[1] == "reels" {
			return MediaLink{}, false
		}
		canon := instagramBase + strings.TrimSuffix(u.Path, "/") + "/"
		return mediaLink("instagram", "short", m[1], raw, canon), true
	}
	m := instagramPostPath.FindStringSubmatch(u.Path)
	if m == nil {
		return MediaLink{}, false
	}
	user, kind, id := m[1], m[2], m[3]
	switch strings.ToLower(user) {
	case "share", "accounts", "explore", "stories", "login", "direct", "challenge", "reels", "reel", "p", "tv":
		return MediaLink{}, false
	}
	if strings.Contains(user, "..") || strings.Trim(user, ".") != user || (kind == "reels" && id == "audio") {
		return MediaLink{}, false
	}
	if kind == "reels" {
		kind = "reel"
	}
	return MediaLink{Platform: "instagram", Kind: kind, Key: "instagram:" + id, User: user, ItemID: id,
		OriginalURL: raw, CanonicalURL: instagramBase + "/" + kind + "/" + id + "/"}, true
}

var errInstagramUnavailable = errors.New("Instagram didn’t make this post available. It may be private, removed, or require sign-in.")

func (w *Worker) lookupInstagram(ctx context.Context, link *MediaLink) (instagramPost, error) {
	p, err := w.instagramPage(ctx, link, link.CanonicalURL)
	if link.Kind == "short" || errors.Is(err, errSourceLimited) || errors.Is(err, errBlockedURL) || ctx.Err() != nil {
		return p, err
	}
	if p.complete() || p.Expected > instagramMaxSlides {
		return p, nil
	}
	embed, embedErr := w.instagramPage(ctx, link, instagramBase+"/p/"+link.ItemID+"/embed/captioned/")
	if errors.Is(embedErr, errSourceLimited) || errors.Is(embedErr, errBlockedURL) ||
		p.Expected == 0 && errors.Is(embedErr, errInstagramUnavailable) || ctx.Err() != nil {
		return p, embedErr
	}
	if p.Expected == 0 && embed.Expected == 0 && err != nil {
		var status *fileHTTPError
		if errors.As(err, &status) {
			return p, errInstagramUnavailable
		}
		return p, err
	}
	if p.Preview.URL == "" && !p.Preview.Video {
		p.Preview = embed.Preview
	}
	if p.Expected == 0 && p.Preview.Video {
		p.Slides, p.Expected = []instagramSlide{p.Preview}, 1
	}
	// A single embedded photo can be a poster. A complete sidecar takes precedence.
	if len(p.Slides) == 1 && p.Slides[0].Video && len(embed.Slides) == 1 && !embed.Slides[0].Video {
		return p, nil
	}
	if embed.Expected > p.Expected || embed.Expected == p.Expected && (embed.complete() || len(embed.Slides) > len(p.Slides)) {
		embed.Name = first(embed.Name, p.Name)
		embed.Username = first(embed.Username, p.Username)
		embed.Caption = first(embed.Caption, p.Caption)
		return embed, nil
	}
	return p, nil
}

func (p instagramPost) complete() bool {
	return len(p.Slides) > 0 && p.Expected == len(p.Slides) &&
		!slices.ContainsFunc(p.Slides, func(s instagramSlide) bool { return s.URL == "" })
}

func (w *Worker) instagramPage(ctx context.Context, link *MediaLink, raw string) (instagramPost, error) {
	ctx, cancel := context.WithTimeout(ctx, defaultHTTPAPITimeout)
	defer cancel()
	resp, err := w.request(ctx, http.MethodGet, raw, http.Header{
		"User-Agent": {"Mozilla/5.0 (compatible; wzyrm/0.4)"},
		"Accept":     {"text/html,application/xhtml+xml,application/json"},
	})
	if err != nil {
		return instagramPost{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests {
		return instagramPost{}, errSourceLimited
	}
	if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusUnauthorized {
		return instagramPost{}, errInstagramUnavailable
	}
	if resp.StatusCode != http.StatusOK {
		return instagramPost{}, &fileHTTPError{resp.StatusCode}
	}
	if resp.Request != nil && resp.Request.URL != nil {
		target, ok := ParseMediaURL(resp.Request.URL.String())
		if !ok || target.Platform != "instagram" || target.Kind == "short" || link.Kind != "short" && link.ItemID != target.ItemID {
			return instagramPost{}, errInstagramUnavailable
		}
		if link.Kind == "short" {
			target.OriginalURL = link.OriginalURL
			*link = target
		}
	}
	const maxMetadata = 8 << 20
	limit := &io.LimitedReader{R: resp.Body, N: maxMetadata + 1}
	reader := bufio.NewReader(limit)
	header, _ := reader.Peek(64)
	var post instagramPost
	if responseType(resp) == "application/json" || strings.HasPrefix(strings.TrimSpace(string(header)), "{") {
		b, err := io.ReadAll(reader)
		if err != nil {
			return post, err
		}
		post = readInstagramJSON(string(b), link.ItemID)
	} else {
		page, err := parseWebPage(reader)
		if err != nil {
			return post, err
		}
		post, err = readInstagramPage(page, link.ItemID)
		if err != nil {
			return post, err
		}
	}
	if limit.N == 0 || post.Restricted {
		return instagramPost{}, errInstagramUnavailable
	}
	return post, nil
}

func readInstagramPage(page webPage, id string) (instagramPost, error) {
	for _, raw := range []string{page.meta["title"], page.meta["og:title"]} {
		title := strings.ToLower(raw)
		if strings.HasPrefix(title, "login") || strings.HasPrefix(title, "log in") || strings.HasPrefix(title, "sign in") || strings.HasPrefix(title, "instagram • login") {
			return instagramPost{}, errInstagramUnavailable
		}
	}
	var p instagramPost
	var kind, user, caption string
	var image instagramSlide
	for n := range page.doc.Descendants() {
		if n.Type != html.ElementNode {
			continue
		}
		switch n.Data {
		case "script":
			if n.FirstChild != nil {
				raw := n.FirstChild.Data
				if strings.Contains(raw, "media") || strings.Contains(raw, "display_url") ||
					strings.Contains(raw, "image_versions2") || strings.Contains(raw, "video_url") {
					data := readInstagramJSON(raw, id)
					if data.Restricted {
						return instagramPost{}, errInstagramUnavailable
					}
					if data.Expected > p.Expected || data.Expected == p.Expected && data.complete() {
						p = data
					}
				}
			}
		case "form":
			if strings.Contains(attr(n, "action"), "/accounts/login") {
				return instagramPost{}, errInstagramUnavailable
			}
		case "input":
			if attr(n, "type") == "password" {
				return instagramPost{}, errInstagramUnavailable
			}
		case "div":
			switch attr(n, "class") {
			case "EmbedBrokenMedia":
				return instagramPost{}, errInstagramUnavailable
			case "Embed":
				kind = attr(n, "data-media-type")
				if permalink := attr(n, "data-permalink"); permalink != "" {
					if ref, ok := ParseMediaURL(permalink); !ok || ref.Platform != "instagram" || ref.ItemID != id {
						return instagramPost{}, errInstagramUnavailable
					}
				}
			case "Caption":
				var b strings.Builder
				for c := range n.Descendants() {
					if c.Type == html.ElementNode && attr(c, "class") == "CaptionComments" {
						break
					}
					if c.Type == html.TextNode {
						b.WriteString(c.Data)
					} else if c.Data == "br" {
						b.WriteByte('\n')
					}
				}
				caption = b.String()
			}
		case "a":
			if attr(n, "class") == "CaptionUsername" {
				user = nodeText(n)
			}
		case "img":
			if attr(n, "class") == "EmbeddedMediaImage" {
				image.URL = attr(n, "src")
				for entry := range strings.SplitSeq(attr(n, "srcset"), ",") {
					if fields := strings.Fields(entry); len(fields) == 2 && strings.HasSuffix(fields[1], "w") {
						width, _ := strconv.Atoi(strings.TrimSuffix(fields[1], "w"))
						if width > image.Width {
							image.URL, image.Width = fields[0], width
						}
					}
				}
			}
		}
	}
	if raw := page.meta["og:url"]; raw != "" {
		link, ok := ParseMediaURL(raw)
		if !ok || link.Platform != "instagram" || link.ItemID != id {
			return instagramPost{}, errInstagramUnavailable
		}
		user = first(user, link.User)
	}
	p.Username = first(p.Username, user, page.meta["author"])
	p.Caption = first(p.Caption, strings.TrimPrefix(caption, user), page.meta["og:description"], page.meta["description"])
	video := first(page.meta["og:video:secure_url"], page.meta["og:video:url"], page.meta["og:video"])
	if p.Expected > 0 {
		if p.Expected == 1 && len(p.Slides) == 1 && p.Slides[0].Video && p.Slides[0].URL == "" {
			p.Slides[0].URL = video
		}
		return p, nil
	}
	p.Title = first(page.meta["og:title"], page.meta["twitter:title"])
	switch {
	case kind == "GraphSidecar":
		p.Expected = 2
	case kind == "GraphVideo":
		p.Slides = []instagramSlide{{Video: true, URL: video}}
		p.Expected = 1
	case kind == "GraphImage" && image.URL != "":
		p.Slides = []instagramSlide{image}
		p.Expected = 1
	case video != "" || strings.HasPrefix(page.meta["og:type"], "video"):
		p.Preview = instagramSlide{Video: true, URL: video}
	default:
		p.Preview.URL = first(page.meta["og:image:secure_url"], page.meta["og:image"], page.meta["twitter:image"])
	}
	return p, nil
}
