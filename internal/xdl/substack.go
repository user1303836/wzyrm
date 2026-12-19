package xdl

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"

	"golang.org/x/net/html"

	"github.com/user1303836/wzyrm/internal/unfurl"
)

func (w *Worker) substack(ctx context.Context, l MediaLink, _ int64) (sourcePost, error) {
	u, _ := url.Parse(l.CanonicalURL)
	base := "https://" + u.Host
	var data struct {
		Title, Description, Audience string
		Body                         string `json:"body_html"`
		Podcast                      string `json:"podcast_url"`
		VideoID                      string `json:"video_upload_id"`
		VideoUpload                  struct{ ID string }
		PublishedBylines             []struct{ Name string }
	}
	if err := w.getJSON(ctx, base+"/api/v1/posts/"+l.ItemID, &data); err != nil {
		return sourcePost{}, err
	}
	p := sourcePost{Title: data.Title}
	for _, author := range data.PublishedBylines {
		p.Creator = join(", ", p.Creator, author.Name)
	}
	if data.Audience != "" && data.Audience != "everyone" && data.Audience != "public" {
		return p, errors.New("Substack requires access to this post")
	}
	p.Markdown, p.Text = unfurl.ExtractArticle(strings.NewReader("<article>"+data.Body+"</article>"), u)
	p.Text = first(p.Text, plainText(data.Body), plainText(data.Description))
	if data.Podcast != "" {
		p.Files = append(p.Files, remoteFile{URL: data.Podcast, Filename: p.Title, Want: "audio"})
	}
	video := func(id string) {
		if sourceID.MatchString(id) {
			p.Files = append(p.Files, remoteFile{URL: base + "/api/v1/video/upload/" + id + "/src?type=mp4", Filename: p.Title, Want: "video"})
		}
	}
	video(first(data.VideoID, data.VideoUpload.ID))
	doc, _ := html.Parse(strings.NewReader(data.Body))
	if doc != nil {
		for n := range doc.Descendants() {
			if n.Data == "video" || n.Data == "audio" || n.Data == "source" && (n.Parent.Data == "audio" || n.Parent.Data == "video") {
				p.add(absoluteURL(l.CanonicalURL, attr(n, "src")))
			}
			if strings.Contains(attr(n, "class"), "video") && attr(n, "data-attrs") != "" {
				var attrs struct {
					VideoUploadID string `json:"videoUploadId"`
					ID            string
				}
				if json.Unmarshal([]byte(attr(n, "data-attrs")), &attrs) == nil {
					video(first(attrs.VideoUploadID, attrs.ID))
				}
			}
		}
	}
	return p, nil
}
