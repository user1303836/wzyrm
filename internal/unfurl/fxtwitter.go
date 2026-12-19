package unfurl

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/user1303836/wzyrm/internal/model"
)

const defaultFxAPIBase = "https://api.fxtwitter.com"

var (
	xStatusIDRe = regexp.MustCompile(`^[0-9]{5,25}$`)
	xHosts      = map[string]bool{
		"x.com":         true,
		"twitter.com":   true,
		"fxtwitter.com": true,
		"vxtwitter.com": true,
		"fixupx.com":    true,
	}
)

func parseXStatusURL(raw string) (user, id, canonicalURL string, ok bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return "", "", "", false
	}
	host := strings.ToLower(u.Hostname())
	host = strings.TrimPrefix(host, "www.")
	host = strings.TrimPrefix(host, "mobile.")
	host = strings.TrimPrefix(host, "m.")
	if !xHosts[host] {
		return "", "", "", false
	}

	segs := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(segs) < 3 {
		return "", "", "", false
	}
	switch {
	case len(segs) >= 4 && strings.EqualFold(segs[0], "i") && strings.EqualFold(segs[1], "web") &&
		(strings.EqualFold(segs[2], "status") || strings.EqualFold(segs[2], "statuses")):
		user = "i"
		id = segs[3]
	case strings.EqualFold(segs[1], "status") || strings.EqualFold(segs[1], "statuses"):
		user = segs[0]
		id = segs[2]
	default:
		return "", "", "", false
	}
	if user == "" || !xStatusIDRe.MatchString(id) {
		return "", "", "", false
	}
	return user, id, fmt.Sprintf("https://x.com/%s/status/%s", user, id), true
}

type fxAPIResp struct {
	Code    int      `json:"code"`
	Message string   `json:"message"`
	Tweet   *fxTweet `json:"tweet"`
}

type fxTweet struct {
	URL     string     `json:"url"`
	ID      string     `json:"id"`
	Text    string     `json:"text"`
	RawText *fxRawText `json:"raw_text"`
	Author  *fxAuthor  `json:"author"`
	Quote   *fxTweet   `json:"quote"`
	Article *fxArticle `json:"article"`
	Media   *fxMedia   `json:"media"`
}

type fxRawText struct {
	Text string `json:"text"`
}

type fxAuthor struct {
	Name       string `json:"name"`
	ScreenName string `json:"screen_name"`
	AvatarURL  string `json:"avatar_url"`
}

type fxArticle struct {
	Title       string `json:"title"`
	PreviewText string `json:"preview_text"`
	Content     *struct {
		Blocks []struct {
			Text string `json:"text"`
		} `json:"blocks"`
	} `json:"content"`
}

type fxMedia struct {
	All    []fxMediaItem `json:"all"`
	Photos []fxMediaItem `json:"photos"`
	Videos []fxMediaItem `json:"videos"`
}

type fxMediaItem struct {
	Type         string `json:"type"`
	URL          string `json:"url"`
	ThumbnailURL string `json:"thumbnail_url"`
}

type fxExtracted struct {
	Title           string
	Description     string
	ArticleText     string
	ArticleMarkdown string
	ImageURL        string
	AvatarURL       string
}

func formatFxAuthor(a *fxAuthor) string {
	if a == nil {
		return ""
	}
	name := strings.TrimSpace(a.Name)
	handle := strings.TrimPrefix(strings.TrimSpace(a.ScreenName), "@")
	switch {
	case name != "" && handle != "":
		return fmt.Sprintf("%s (@%s)", name, handle)
	case handle != "":
		return "@" + handle
	default:
		return name
	}
}

func fxPrimaryText(t *fxTweet) string {
	if t == nil {
		return ""
	}
	best := strings.TrimSpace(t.Text)
	if t.RawText != nil {
		if raw := strings.TrimSpace(t.RawText.Text); len([]rune(raw)) > len([]rune(best)) {
			best = raw
		}
	}
	return best
}

func fxArticleBody(a *fxArticle) string {
	if a == nil {
		return ""
	}
	var parts []string
	if title := strings.TrimSpace(a.Title); title != "" {
		parts = append(parts, title)
	}
	if a.Content != nil && len(a.Content.Blocks) > 0 {
		var blocks []string
		for _, blk := range a.Content.Blocks {
			if txt := strings.TrimSpace(blk.Text); txt != "" {
				blocks = append(blocks, txt)
			}
		}
		if len(blocks) > 0 {
			parts = append(parts, strings.Join(blocks, "\n\n"))
		}
	} else if prev := strings.TrimSpace(a.PreviewText); prev != "" {
		parts = append(parts, prev)
	}
	return strings.Join(parts, "\n\n")
}

func extractFxTweet(t *fxTweet) fxExtracted {
	if t == nil {
		return fxExtracted{}
	}
	title := formatFxAuthor(t.Author)
	if title == "" {
		title = "X"
	}

	mainText := fxPrimaryText(t)
	var textSections []string
	var mdSections []string

	if mainText != "" {
		textSections = append(textSections, mainText)
		mdSections = append(mdSections, mainText)
	}

	if art := fxArticleBody(t.Article); art != "" && !strings.Contains(mainText, art) {
		textSections = append(textSections, art)
		if t.Article != nil && strings.TrimSpace(t.Article.Title) != "" {
			mdSections = append(mdSections, "## "+strings.TrimSpace(t.Article.Title)+"\n\n"+strings.TrimPrefix(art, strings.TrimSpace(t.Article.Title)))
		} else {
			mdSections = append(mdSections, art)
		}
	}

	if t.Quote != nil {
		qText := fxPrimaryText(t.Quote)
		if qArt := fxArticleBody(t.Quote.Article); qArt != "" && qText == "" {
			qText = qArt
		}
		if qText != "" {
			qAuthor := formatFxAuthor(t.Quote.Author)
			if qAuthor != "" {
				textSections = append(textSections, fmt.Sprintf("Quoted %s:\n%s", qAuthor, qText))
			} else {
				textSections = append(textSections, "Quoted:\n"+qText)
			}
			var qLines []string
			if qAuthor != "" {
				qLines = append(qLines, "> **"+qAuthor+"**")
			}
			for _, ln := range strings.Split(qText, "\n") {
				qLines = append(qLines, "> "+ln)
			}
			mdSections = append(mdSections, strings.Join(qLines, "\n"))
		}
	}

	fullText := strings.TrimSpace(strings.Join(textSections, "\n\n"))
	fullMD := strings.TrimSpace(strings.Join(mdSections, "\n\n"))

	previewBase := mainText
	if previewBase == "" {
		previewBase = fullText
	}
	desc := buildConcisePreview(previewBase, 240)

	var imgURL string
	if t.Media != nil {
		pick := func(items []fxMediaItem) string {
			for _, m := range items {
				if u := strings.TrimSpace(m.ThumbnailURL); u != "" {
					return u
				}
				if (strings.EqualFold(m.Type, "photo") || strings.EqualFold(m.Type, "image") || m.Type == "") && strings.TrimSpace(m.URL) != "" {
					return strings.TrimSpace(m.URL)
				}
			}
			return ""
		}
		imgURL = pick(t.Media.Photos)
		if imgURL == "" {
			imgURL = pick(t.Media.Videos)
		}
		if imgURL == "" {
			imgURL = pick(t.Media.All)
		}
	}

	var avatarURL string
	if t.Author != nil {
		avatarURL = strings.TrimSpace(t.Author.AvatarURL)
	}

	return fxExtracted{
		Title:           title,
		Description:     desc,
		ArticleText:     fullText,
		ArticleMarkdown: fullMD,
		ImageURL:        imgURL,
		AvatarURL:       avatarURL,
	}
}

func buildConcisePreview(raw string, maxRunes int) string {
	collapsed := strings.Join(strings.Fields(raw), " ")
	r := []rune(collapsed)
	if len(r) <= maxRunes {
		return collapsed
	}
	return strings.TrimRight(string(r[:maxRunes-1]), " ") + "…"
}

func (w *Worker) processXStatusLink(ctx context.Context, l model.LinkEmbed, user, id, canonicalURL string) bool {
	base := strings.TrimRight(w.fxAPIBase, "/")
	if base == "" {
		base = defaultFxAPIBase
	}
	endpoint := fmt.Sprintf("%s/%s/status/%s", base, url.PathEscape(user), url.PathEscape(id))

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return false
	}
	req.Header.Set("User-Agent", "wzyrm/0.1 (+https://github.com/user1303836/wzyrm)")
	req.Header.Set("Accept", "application/json")

	resp, err := w.client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return false
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
	if err != nil {
		return false
	}
	var parsed fxAPIResp
	if err := json.Unmarshal(raw, &parsed); err != nil || parsed.Tweet == nil {
		return false
	}

	ext := extractFxTweet(parsed.Tweet)
	if ext.Title == "" && ext.ArticleText == "" && ext.Description == "" {
		return false
	}

	defer w.store.BeginIngest()()
	var imgHash, favHash string
	if ext.ImageURL != "" {
		imgHash = w.cacheRemoteImage(ctx, ext.ImageURL, 4*1024*1024)
	}
	if ext.AvatarURL != "" {
		favHash = w.cacheRemoteImage(ctx, ext.AvatarURL, 512*1024)
	}
	media := w.cacheArticleImages(ctx, ext.ArticleMarkdown)

	ev, err := w.db.MergeLinkEmbed(ctx, model.LinkEmbed{
		ID:              l.ID,
		CanonicalURL:    canonicalURL,
		Domain:          "x.com",
		Title:           ext.Title,
		Description:     ext.Description,
		ImageBlobHash:   imgHash,
		FaviconHash:     favHash,
		ArticleMarkdown: ext.ArticleMarkdown,
		ArticleText:     ext.ArticleText,
		Media:           media,
		MediaHydrated:   true,
		Status:          "ready",
	})
	if err != nil {
		return false
	}
	w.publishLinkReadyAndUpdated(ctx, ev, l.ItemID)
	return true
}

func (w *Worker) publishLinkReadyAndUpdated(ctx context.Context, linkEv *model.Event, itemID string) {
	if w.bus == nil {
		return
	}
	if linkEv != nil {
		w.bus.Publish(linkEv)
	}
	if itemID == "" {
		return
	}
	if fresh, err := w.db.GetItem(ctx, itemID); err == nil && fresh != nil {
		w.bus.Publish(&model.Event{
			Seq:       0,
			Type:      "item.updated",
			ChannelID: fresh.ChannelID,
			ThreadID:  fresh.ThreadID,
			ItemID:    fresh.ID,
			ActorID:   "system:unfurl",
			Timestamp: time.Now().UTC(),
			Payload:   fresh,
		})
	}
}
