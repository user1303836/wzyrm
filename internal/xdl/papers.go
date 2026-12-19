package xdl

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"path"
	"slices"
	"strings"
)

type openReviewNote struct {
	ID, Invitation       string
	Invitations, Readers []string
	Content              map[string]any
	Details              struct{ DirectReplies []openReviewNote }
}

// API v2 wraps each field in a value object. API v1 returns plain values.
func (n openReviewNote) field(key string) string {
	value := n.Content[key]
	if obj, ok := value.(map[string]any); ok {
		value = obj["value"]
	}
	switch v := value.(type) {
	case string:
		return singleLine(v)
	case []any:
		var values []string
		for _, part := range v {
			if s, ok := part.(string); ok {
				values = append(values, singleLine(s))
			}
		}
		return join(", ", values...)
	case float64:
		return fmt.Sprint(v)
	}
	return ""
}

func (n openReviewNote) post() sourcePost {
	var decision string
	var reviews []string
	for _, r := range n.Details.DirectReplies {
		if len(r.Readers) > 0 && !slices.Contains(r.Readers, "everyone") {
			continue
		}
		for _, inv := range append(r.Invitations, r.Invitation) {
			switch strings.ToLower(path.Base(inv)) {
			case "official_review", "review":
				score := first(r.field("rating"), r.field("recommendation"), r.field("overall"))
				summary := first(r.field("summary"), r.field("summary_of_the_paper"), r.field("review"), r.field("title"))
				reviews = append(reviews, join(" · ", fmt.Sprintf("Review %d", len(reviews)+1), score, buildConcisePreview(summary, 200)))
			case "decision":
				decision = r.field("decision")
			default:
				continue
			}
			break
		}
	}
	venue := first(n.field("venue"), n.field("venueid"))
	detail := join(" · ", venue, first(decision, n.field("status")))
	abstract := n.field("abstract")
	if len(reviews) > 0 {
		abstract = join("\n\n", abstract, "Public reviews", strings.Join(reviews, "\n\n"))
	}
	return sourcePost{Title: n.field("title"), Creator: n.field("authors"), Text: abstract, Detail: detail}
}

func (w *Worker) openReview(ctx context.Context, l MediaLink, _ int64) (sourcePost, error) {
	var p sourcePost
	for _, host := range []string{"api2.openreview.net", "api.openreview.net"} {
		var data struct{ Notes []openReviewNote }
		err := w.getJSON(ctx, "https://"+host+"/notes?id="+l.ItemID+"&details=directReplies", &data)
		if err != nil && !canRetrySource(err) {
			return p, err
		}
		for _, note := range data.Notes {
			if note.ID == l.ItemID && (len(note.Readers) == 0 || slices.Contains(note.Readers, "everyone")) {
				p = note.post()
				break
			}
		}
		if p.Title != "" {
			break
		}
	}
	if p.Title == "" {
		if page, err := w.page(ctx, l.CanonicalURL); err == nil && page.meta["citation_title"] != "" {
			var authors []string
			for n := range page.doc.Descendants() {
				if n.Data == "meta" && attr(n, "name") == "citation_author" {
					authors = append(authors, attr(n, "content"))
				}
			}
			p.Title = singleLine(page.meta["citation_title"])
			p.Creator = join(", ", authors...)
			p.Text = singleLine(first(page.meta["citation_abstract"], page.meta["description"], page.meta["og:description"]))
			p.Detail = page.meta["citation_conference_title"]
		}
	}
	if p.Title != "" {
		p.Detail = first(p.Detail, "OpenReview "+l.ItemID)
	}
	p.Files = []remoteFile{{URL: "https://openreview.net/pdf?id=" + l.ItemID, Filename: l.ItemID + ".pdf", Want: "application/pdf"}}
	return p, nil
}

type paperLink struct{ ID string }

func (w *Worker) huggingFacePaper(ctx context.Context, l MediaLink, _ int64) (sourcePost, error) {
	id, _, _ := strings.Cut(l.ItemID, "v")
	var paper struct {
		ID, Title, Summary, GitHubRepo, ProjectPage string
		Authors                                     []struct{ Name string }
		Upvotes                                     *int
		LinkedModels, LinkedDatasets, LinkedSpaces  []paperLink
	}
	err := w.getJSON(ctx, "https://huggingface.co/api/papers/"+id, &paper)
	if errors.Is(err, errSourceLimited) {
		return sourcePost{}, err
	}
	if err != nil || paper.ID != id || paper.Title == "" {
		return w.arxiv(ctx, mediaLink("arxiv", "paper", l.ItemID, l.OriginalURL, "https://arxiv.org/abs/"+l.ItemID), 0)
	}
	var authors []string
	for _, author := range paper.Authors {
		authors = append(authors, singleLine(author.Name))
	}
	p := sourcePost{Title: singleLine(paper.Title), Creator: join(", ", authors...), Detail: "arXiv " + l.ItemID, Text: singleLine(paper.Summary), Files: []remoteFile{arxivPDF(l.ItemID)}}
	if paper.Upvotes != nil {
		votes := fmt.Sprintf("%d upvotes", *paper.Upvotes)
		if *paper.Upvotes == 1 {
			votes = "1 upvote"
		}
		p.Detail = join(" · ", p.Detail, votes)
	}
	links := []string{"https://arxiv.org/abs/" + l.ItemID}
	for _, raw := range []string{paper.ProjectPage, paper.GitHubRepo} {
		if u, err := url.Parse(raw); err == nil && checkPublicURL(u) == nil && u.Scheme == "https" {
			links = append(links, u.String())
		}
	}
	for _, group := range []struct {
		base  string
		items []paperLink
	}{
		{"", paper.LinkedModels}, {"datasets/", paper.LinkedDatasets}, {"spaces/", paper.LinkedSpaces},
	} {
		if len(group.items) == 0 {
			continue
		}
		owner, repo, _ := strings.Cut(group.items[0].ID, "/")
		if sourceID.MatchString(owner) && archiveID.MatchString(repo) {
			links = append(links, "https://huggingface.co/"+group.base+group.items[0].ID)
		}
	}
	p.Text = join("\n\n", p.Text, "Related links", strings.Join(links, "\n"))
	return p, nil
}
