package xdl

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"golang.org/x/net/html"

	"github.com/user1303836/wzyrm/internal/model"
)

type extractor func(*Worker, context.Context, MediaLink, int64) (sourcePost, error)

type sourcePost struct {
	Title, Creator, License, Detail string
	Text, Markdown                  string
	Incomplete                      string
	Files                           []remoteFile
}

func (p *sourcePost) add(raw string) {
	if raw != "" {
		p.Files = append(p.Files, remoteFile{URL: raw})
	}
}

func sourceLinkID(item *model.Item, link MediaLink) string {
	for _, l := range item.Links {
		if l.URL == link.OriginalURL {
			return l.ID
		}
	}
	return ""
}

func savedSourceAssets(item *model.Item, linkID string) map[string]bool {
	seen := map[string]bool{}
	for _, file := range item.Attachments {
		if linkID != "" && file.Metadata["source_link_id"] == linkID {
			if key, _ := file.Metadata["source_asset"].(string); key != "" {
				seen[key] = true
			}
		}
	}
	return seen
}

func (w *Worker) archiveSource(ctx context.Context, item *model.Item, link MediaLink, p sourcePost, err error, hashes map[string]bool, maxBytes int64) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	linkID := sourceLinkID(item, link)
	if linkID != "" && (p.Title != "" || p.Text != "") {
		u, _ := url.Parse(link.CanonicalURL)
		byline := join(" · ", p.Creator, p.Detail, p.License, p.Incomplete)
		embed := model.LinkEmbed{
			ID: linkID, CanonicalURL: link.CanonicalURL, Domain: strings.TrimPrefix(u.Hostname(), "www."),
			Title: buildConcisePreview(p.Title, 512), Description: buildConcisePreview(first(byline, p.Text), 420),
		}
		if p.Text != "" {
			embed.ArticleText = join("\n\n", byline, p.Text)
			embed.ArticleMarkdown = join("\n\n", byline, first(p.Markdown, p.Text))
		}
		ev, saveErr := w.db.SetArchivedLink(ctx, embed)
		if saveErr != nil {
			return saveErr
		}
		w.publishLinkEnriched(ctx, ev, item.ID)
	}
	if err == nil && len(p.Files) == 0 && p.Text == "" {
		err = errors.New("no public file was available")
	}
	if err == nil {
		seen := savedSourceAssets(item, linkID)
		var missing int
		for i, file := range p.Files {
			// A retry after a partial album must skip files already archived.
			key := fmt.Sprintf("%x", sha256.Sum256([]byte(file.URL)))
			if seen[key] {
				continue
			}
			seen[key] = true
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if file.Metadata == nil {
				file.Metadata = map[string]any{}
			}
			file.Metadata["source_platform"] = link.Platform
			file.Metadata["source_asset"] = key
			file.Metadata["source_position"] = i + 1
			for key, v := range map[string]string{"source_link_id": linkID, "source_title": p.Title, "source_creator": p.Creator, "source_license": p.License, "source_detail": p.Detail} {
				if v != "" && file.Metadata[key] == nil {
					file.Metadata[key] = buildConcisePreview(v, 512)
				}
			}
			_, err = w.downloadFile(ctx, item, file, hashes, maxBytes)
			for _, alternative := range file.Alternatives {
				if err == nil || !canRetrySource(err) {
					break
				}
				file.URL = alternative
				_, err = w.downloadFile(ctx, item, file, hashes, maxBytes)
			}
			if err != nil {
				var remote *fileHTTPError
				if len(p.Files) > 1 && (errors.Is(err, errInvalidFile) || errors.Is(err, errDownloadLimit) ||
					errors.Is(err, io.ErrUnexpectedEOF) || errors.As(err, &remote)) {
					missing++
					err = nil
					continue
				}
				if i > 0 || len(p.Files) > 1 {
					return fmt.Errorf("file %d of %d: %w", i+1, len(p.Files), err)
				}
				break
			}
		}
		if missing > 0 && err == nil {
			return fmt.Errorf("%d of %d files were unavailable or exceeded the limit", missing, len(p.Files))
		}
	}
	if err == nil && p.Incomplete != "" {
		return errors.New(p.Incomplete)
	}
	return err
}

func canRetrySource(err error) bool {
	return !errors.Is(err, errDownloadLimit) && !errors.Is(err, errBlockedURL) && !errors.Is(err, errSourceLimited) && !errors.Is(err, errPrivateSource)
}

var errPrivateSource = errors.New("this post requires access from the publisher")
var errSourceLimited = errors.New("source is rate limiting downloads. Please try again later")

func (w *Worker) fetch(ctx context.Context, raw string, headers http.Header, read func(io.Reader) error) error {
	ctx, cancel := context.WithTimeout(ctx, defaultHTTPAPITimeout)
	defer cancel()
	resp, err := w.request(ctx, http.MethodGet, raw, headers)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == 429 {
		return errSourceLimited
	}
	if resp.StatusCode != 200 {
		return fmt.Errorf("%s returned HTTP %d", resp.Request.URL.Hostname(), resp.StatusCode)
	}
	if err := read(io.LimitReader(resp.Body, 8<<20)); err != nil {
		return fmt.Errorf("could not read metadata from %s", resp.Request.URL.Hostname())
	}
	return nil
}

func (w *Worker) getJSON(ctx context.Context, raw string, dest any) error {
	return w.fetch(ctx, raw, http.Header{"Accept": {"application/json"}}, func(r io.Reader) error { return json.NewDecoder(r).Decode(dest) })
}

type webPage struct {
	doc  *html.Node
	meta map[string]string
}

func (w *Worker) page(ctx context.Context, raw string) (webPage, error) {
	p := webPage{meta: map[string]string{}}
	err := w.fetch(ctx, raw, nil, func(r io.Reader) error {
		var err error
		p, err = parseWebPage(r)
		return err
	})
	return p, err
}

func parseWebPage(r io.Reader) (webPage, error) {
	doc, err := html.Parse(r)
	p := webPage{doc: doc, meta: map[string]string{}}
	if err != nil {
		return p, err
	}
	for n := range p.doc.Descendants() {
		if n.Type != html.ElementNode {
			continue
		}
		switch n.Data {
		case "meta":
			key := strings.ToLower(first(attr(n, "property"), attr(n, "name"), attr(n, "itemprop")))
			if key != "" && p.meta[key] == "" {
				p.meta[key] = attr(n, "content")
			}
		case "title":
			if p.meta["title"] == "" {
				p.meta["title"] = nodeText(n)
			}
		}
	}
	return p, nil
}

func (p webPage) post() sourcePost {
	return sourcePost{Title: first(p.meta["og:title"], p.meta["twitter:title"], p.meta["title"]), Creator: p.meta["author"], Text: first(p.meta["og:description"], p.meta["twitter:description"], p.meta["description"])}
}

func attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return strings.TrimSpace(a.Val)
		}
	}
	return ""
}

func nodeText(n *html.Node) string {
	var text strings.Builder
	for child := range n.Descendants() {
		if child.Type == html.TextNode && child.Parent.Data != "script" && child.Parent.Data != "style" {
			text.WriteString(child.Data)
			text.WriteByte(' ')
		}
	}
	return strings.Join(strings.Fields(text.String()), " ")
}

func plainText(raw string) string {
	if !strings.ContainsAny(raw, "<&") {
		return strings.TrimSpace(raw)
	}
	doc, err := html.Parse(strings.NewReader(raw))
	if err != nil {
		return ""
	}
	return nodeText(doc)
}

func first(values ...string) string {
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return ""
}

func join(sep string, values ...string) string {
	var parts []string
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" {
			parts = append(parts, v)
		}
	}
	return strings.Join(parts, sep)
}

func absoluteURL(base, raw string) string {
	u, err := url.Parse(base)
	if err != nil || raw == "" {
		return ""
	}
	r, err := u.Parse(strings.TrimSpace(raw))
	if err != nil || checkPublicURL(r) != nil {
		return ""
	}
	return r.String()
}
