package xdl

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/user1303836/wzyrm/internal/model"
)

type ytdlpInfoJSON struct {
	Title         string `json:"title"`
	FullTitle     string `json:"fulltitle"`
	Description   string `json:"description"`
	Uploader      string `json:"uploader"`
	UploaderID    string `json:"uploader_id"`
	Channel       string `json:"channel"`
	WebpageURL    string `json:"webpage_url"`
	PlaylistCount int    `json:"playlist_count"`
	Entries       int    `json:"n_entries"`
}

func readYtdlpInfoJSON(tmpDir string, names []string) *ytdlpInfoJSON {
	for _, name := range names {
		if !strings.HasSuffix(strings.ToLower(name), ".info.json") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(tmpDir, name))
		if err != nil || len(raw) == 0 {
			continue
		}
		var info ytdlpInfoJSON
		if err := json.Unmarshal(raw, &info); err != nil {
			continue
		}
		if strings.TrimSpace(info.Description) != "" || strings.TrimSpace(info.FullTitle) != "" || strings.TrimSpace(info.Title) != "" {
			return &info
		}
	}
	return nil
}

func extractInfoJSONMetadata(info *ytdlpInfoJSON) (title, preview, articleText, articleMD string) {
	if info == nil {
		return "", "", "", ""
	}
	descRaw := strings.TrimSpace(info.Description)
	fullTitle := strings.TrimSpace(info.FullTitle)
	if fullTitle == "" {
		fullTitle = strings.TrimSpace(info.Title)
	}
	uploader := strings.TrimSpace(info.Uploader)
	if uploader == "" {
		uploader = strings.TrimSpace(info.Channel)
	}
	uploaderID := strings.TrimPrefix(strings.TrimSpace(info.UploaderID), "@")

	authorTitle := ""
	switch {
	case uploader != "" && uploaderID != "" && !strings.EqualFold(uploader, uploaderID):
		authorTitle = fmt.Sprintf("%s (@%s)", uploader, uploaderID)
	case uploader != "":
		authorTitle = uploader
	case uploaderID != "":
		authorTitle = "@" + uploaderID
	}

	titlePrefix := strings.TrimRight(strings.TrimSuffix(fullTitle, "..."), "… ")
	if descRaw != "" && titlePrefix != "" && strings.HasPrefix(descRaw, titlePrefix) && authorTitle != "" {
		title = authorTitle
	} else if fullTitle != "" {
		title = fullTitle
	} else {
		title = authorTitle
	}

	if descRaw != "" {
		articleText = descRaw
		articleMD = descRaw
	} else if fullTitle != "" {
		articleText = fullTitle
		articleMD = fullTitle
	}

	if articleText != "" {
		preview = buildConcisePreview(articleText, 240)
	}
	return title, preview, articleText, articleMD
}

func buildConcisePreview(raw string, maxRunes int) string {
	collapsed := strings.Join(strings.Fields(raw), " ")
	r := []rune(collapsed)
	if len(r) <= maxRunes {
		return collapsed
	}
	return strings.TrimRight(string(r[:maxRunes-1]), " ") + "…"
}

func findMatchingLink(links []model.LinkEmbed, link MediaLink) *model.LinkEmbed {
	for i := range links {
		l := &links[i]
		if l.URL == link.OriginalURL || l.URL == link.CanonicalURL {
			return l
		}
		if link.ItemID != "" && strings.Contains(l.URL, link.ItemID) {
			return l
		}
	}
	if len(links) == 1 {
		return &links[0]
	}
	return nil
}

func (w *Worker) enrichLinkFromInfoJSON(ctx context.Context, itemID string, link MediaLink, info *ytdlpInfoJSON) {
	if w == nil || w.db == nil || info == nil || itemID == "" {
		return
	}
	title, preview, articleText, articleMD := extractInfoJSONMetadata(info)
	if title == "" && articleText == "" {
		return
	}

	fresh, err := w.db.GetItem(ctx, itemID)
	if err != nil || fresh == nil || len(fresh.Links) == 0 {
		return
	}
	target := findMatchingLink(fresh.Links, link)
	if target == nil {
		return
	}

	existingLen := len([]rune(strings.TrimSpace(target.ArticleText)))
	newLen := len([]rune(strings.TrimSpace(articleText)))

	writeArticleText := ""
	writeArticleMD := ""
	writeDesc := ""
	writeTitle := ""

	if newLen > existingLen {
		writeArticleText = articleText
		writeArticleMD = articleMD
		if preview != "" {
			writeDesc = preview
		}
	}
	// Anonymous Bilibili pages can return a challenge title even when the video is public.
	if title != "" && (strings.TrimSpace(target.Title) == "" || link.Platform == "bilibili") {
		writeTitle = title
	}
	if strings.TrimSpace(target.Description) == "" && writeDesc == "" && preview != "" {
		writeDesc = preview
	}

	if writeArticleText == "" && writeTitle == "" && writeDesc == "" {
		return
	}

	canon := target.CanonicalURL
	if canon == "" {
		canon = link.CanonicalURL
	}
	ev, err := w.db.UpdateLinkEmbedWithArticle(
		ctx, target.ID, canon, target.Domain,
		writeTitle, writeDesc, target.ImageBlobHash, target.FaviconHash,
		writeArticleMD, writeArticleText, "ready",
	)
	if err != nil {
		return
	}
	w.publishLinkEnriched(ctx, ev, itemID)
}

func (w *Worker) publishLinkEnriched(ctx context.Context, linkEv *model.Event, itemID string) {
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
			ActorID:   "system:xdl",
			Timestamp: time.Now().UTC(),
			Payload:   fresh,
		})
	}
}
