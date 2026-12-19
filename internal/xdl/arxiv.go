package xdl

import (
	"context"
	"encoding/xml"
	"io"
	"net/url"
	"slices"
	"strings"
	"time"
)

func arxivPDF(id string) remoteFile {
	base := "https://arxiv.org/pdf/" + id
	return remoteFile{URL: base + ".pdf", Filename: strings.ReplaceAll(id, "/", "-") + ".pdf", Want: "application/pdf", Alternatives: []string{base}}
}

func (w *Worker) arxiv(ctx context.Context, l MediaLink, _ int64) (sourcePost, error) {
	var feed struct {
		Entries []struct {
			ID       string   `xml:"id"`
			Title    string   `xml:"title"`
			Summary  string   `xml:"summary"`
			Authors  []string `xml:"author>name"`
			Subjects []struct {
				Term string `xml:"term,attr"`
			} `xml:"category"`
		} `xml:"entry"`
	}
	endpoint := "https://export.arxiv.org/api/query?id_list=" + url.QueryEscape(l.ItemID)
	// The export API requests a three-second interval. Use the public
	// abstract page when another capture has just used this worker's slot.
	w.arxivMu.Lock()
	query := time.Since(w.lastArxivQuery) >= 3*time.Second
	if query {
		w.lastArxivQuery = time.Now()
	}
	w.arxivMu.Unlock()
	var err error
	if query {
		err = w.fetch(ctx, endpoint, nil, func(r io.Reader) error { return xml.NewDecoder(r).Decode(&feed) })
	}
	id := l.ItemID
	var subjects []string
	var p sourcePost
	if err == nil && len(feed.Entries) > 0 {
		e := feed.Entries[0]
		_, actual, _ := strings.Cut(e.ID, "/abs/")
		if actual == id || arxivID.MatchString(actual) && strings.HasPrefix(actual, id+"v") && digitsOnlyRe.MatchString(actual[len(id)+1:]) {
			id = actual
			p.Title = singleLine(e.Title)
			p.Creator = join(", ", e.Authors...)
			p.Text = singleLine(e.Summary)
			for _, s := range e.Subjects {
				subjects = append(subjects, s.Term)
			}
		}
	}
	if p.Title == "" && ctx.Err() == nil {
		if page, err := w.page(ctx, l.CanonicalURL); err == nil {
			p.Title = page.meta["citation_title"]
			p.Text = singleLine(first(page.meta["citation_abstract"], page.meta["og:description"]))
			var authors, byline []string
			for n := range page.doc.Descendants() {
				if n.Data == "meta" && attr(n, "name") == "citation_author" {
					authors = append(authors, attr(n, "content"))
				}
				classes := strings.Fields(attr(n, "class"))
				if n.Data == "a" && n.Parent != nil && attr(n.Parent, "class") == "authors" {
					byline = append(byline, nodeText(n))
				}
				if n.Data == "strong" && n.Parent != nil && attr(n.Parent, "class") == "submission-history" {
					if version := strings.Trim(nodeText(n), "[]"); strings.HasPrefix(version, "v") && arxivID.MatchString(id+version) {
						id += version
					}
				}
				if slices.Contains(classes, "subjects") {
					subjects = append(subjects, nodeText(n))
				}
			}
			p.Creator = first(join(", ", byline...), join(", ", authors...))
		}
	}
	p.Detail = join(" · ", "arXiv "+id, join(", ", subjects...))
	p.Title = first(p.Title, "arXiv "+id)
	p.Files = []remoteFile{arxivPDF(id)}
	return p, nil
}

func singleLine(s string) string { return strings.Join(strings.Fields(s), " ") }
