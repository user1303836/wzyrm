package xdl

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/model"
)

func (s instagramSlide) assetKey(post string, position int) string {
	// CDN signatures, resolutions and even the selected downloader can change on retry.
	id := first(s.Code, strconv.Itoa(position))
	return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("instagram:%s:%t:%s", post, s.Video, id))))
}

func (w *Worker) archiveInstagram(ctx context.Context, bin string, item *model.Item, link MediaLink, hashes map[string]bool, maxBytes int64, ensure func(bool) (string, error)) error {
	p, err := w.lookupInstagram(ctx, &link)
	if err != nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if p.Expected > instagramMaxSlides {
		return fmt.Errorf("Instagram returned more than %d slides", instagramMaxSlides)
	}
	linkID := sourceLinkID(item, link)
	seen := savedSourceAssets(item, linkID)
	reel := link.Kind == "reel" || link.Kind == "tv"
	if reel && p.Expected == 1 && len(p.Slides) == 1 && !p.Slides[0].Video {
		p.Slides, p.Expected = nil, 0
	}
	var indexes []string
	requiresTool := false
	for i, s := range p.Slides {
		if s.URL != "" {
			if u, err := url.Parse(s.URL); err != nil || checkPublicURL(u) != nil {
				return errBlockedURL
			}
		}
		if s.Video && !seen[s.assetKey(link.ItemID, i+1)] {
			indexes = append(indexes, strconv.Itoa(i+1))
			requiresTool = requiresTool || s.URL == ""
		}
	}
	unknown := p.Expected == 0
	var videoErr error
	if bin == "" && (requiresTool || unknown && reel) {
		videoErr = errYtdlpRequired
		if ensure != nil {
			bin, videoErr = ensure(false)
			if bin == "" {
				videoErr = wrapSetupErr(videoErr)
			}
		}
	}
	if bin != "" && (unknown || len(indexes) > 0) {
		dir, err := os.MkdirTemp(w.store.TempDir, "xdl-ig-*")
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		videoErr = w.runInstagramVideos(ctx, bin, link, dir, maxBytes, indexes)
		if err := p.collectVideos(dir, maxBytes); err != nil {
			videoErr = err
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if unknown {
		if err := p.fallback(link, reel, videoErr); err != nil {
			return err
		}
	}
	p.Username = strings.TrimPrefix(first(p.Username, link.User), "@")
	author := p.author()
	title := buildConcisePreview(first(join(" · ", author, p.Title), "Instagram"), 512)
	var cover string
	var firstError error
	for i, s := range p.Slides {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		key := s.assetKey(link.ItemID, i+1)
		if seen[key] || s.URL != "" && seen[s.URL] {
			continue
		}
		name := fmt.Sprintf("ig_%s_%s_%d", instagramFilenameUser(p.Username), link.ItemID, i+1)
		meta := map[string]any{"source_platform": "instagram", "source_link_id": linkID, "source_position": i + 1,
			"source_asset": key, "source_title": title, "source_creator": author}
		att, err := w.saveInstagramSlide(ctx, item, s, name, meta, hashes, maxBytes, videoErr)
		if err != nil {
			if firstError == nil {
				firstError = fmt.Errorf("Instagram slide %d of %d: %w", i+1, p.Expected, err)
			}
			if !canRetrySource(err) && !errors.Is(err, errDownloadLimit) {
				break
			}
			continue
		}
		seen[key], seen[s.URL] = true, true
		if i == 0 && !s.Video && att != nil {
			cover = att.BlobHash
		}
	}
	if linkID != "" && (cover != "" || p.Caption != "" || title != "Instagram" || len(seen) > 0) {
		ev, err := w.db.UpdateLinkEmbedWithArticle(ctx, linkID, link.CanonicalURL, "instagram.com", title,
			buildConcisePreview(p.Caption, 420), cover, "", p.Caption, p.Caption, "ready")
		if err != nil {
			return err
		}
		w.publishLinkEnriched(ctx, ev, item.ID)
	}
	if firstError != nil {
		return firstError
	}
	if p.Expected > len(p.Slides) || unknown && videoErr != nil && len(p.Slides) != 0 && p.Slides[0].Video {
		return errors.New("Instagram didn’t provide all slides. Try again later.")
	}
	return nil
}

func (p *instagramPost) fallback(link MediaLink, reel bool, videoErr error) error {
	if len(p.Slides) == 0 {
		if reel || isYtdlpSizeLimitError(videoErr) {
			return instagramVideoError(videoErr)
		}
		var issue string
		if videoErr != nil {
			issue = strings.ToLower(videoErr.Error())
		}
		switch {
		case strings.Contains(issue, "error 429"), strings.Contains(issue, "http 429"), strings.Contains(issue, "rate limit"):
			return errSourceLimited
		case strings.Contains(issue, "login"), strings.Contains(issue, "log in"), strings.Contains(issue, "private"), strings.Contains(issue, "sign in"):
			return errInstagramUnavailable
		}
		if p.Preview.URL == "" {
			return errInstagramUnavailable
		}
		p.Expected = max(p.Expected, 1)
		p.Preview.Code = "preview"
		p.Slides = []instagramSlide{p.Preview}
		if strings.Contains(issue, "no video formats found") {
			p.Expected = max(p.Expected, 2)
		}
	}
	if u, err := url.Parse(link.OriginalURL); err == nil {
		index, _ := strconv.Atoi(u.Query().Get("img_index"))
		if index > 1 && index <= instagramMaxSlides {
			p.Expected = max(p.Expected, index)
		}
	}
	return nil
}

func (p instagramPost) author() string {
	author := p.Name
	if p.Username != "" {
		author = "@" + p.Username
		if p.Name != "" && !strings.EqualFold(p.Name, p.Username) {
			author = fmt.Sprintf("%s (%s)", p.Name, author)
		}
	}
	return buildConcisePreview(author, 256)
}

func (w *Worker) saveInstagramSlide(ctx context.Context, item *model.Item, s instagramSlide, name string, meta map[string]any,
	hashes map[string]bool, maxBytes int64, videoErr error) (*model.Attachment, error) {
	if s.Path != "" {
		return w.attachMediaFile(ctx, item, s.Path, db.CreateAttachmentInput{
			Kind: "video", Filename: name + s.Ext, MimeType: fileTypes[s.Ext], Metadata: meta,
		}, hashes)
	}
	if s.URL == "" {
		if s.Video {
			return nil, instagramVideoError(videoErr)
		}
		return nil, errInstagramUnavailable
	}
	kind := "image"
	timeout := defaultMediaDLTimeout
	if s.Video {
		kind = "video"
		timeout = defaultVideoDLTimeout
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.URL, nil)
	if err != nil {
		return nil, errBlockedURL
	}
	resp, err := w.doPublicWithin(req, http.Header{"Referer": {instagramBase + "/"}}, timeout)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	resp.Header.Del("Content-Disposition")
	return w.attachFile(ctx, item, remoteFile{URL: s.URL, Filename: name, Want: kind, Width: s.Width, Height: s.Height, Metadata: meta}, resp, hashes, maxBytes, nil)
}
