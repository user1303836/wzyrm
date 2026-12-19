package xdl

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

type cosmosMedia struct {
	URL   string
	Mux   struct{ MP4URL string }
	Video struct{ URL string }
}

type cosmosCluster struct {
	ID                json.Number
	Name, Description string
	NumberOfElements  int
	IsPrivate         bool
	Owner             struct{ FullName, Username string }
	SubCluster        *cosmosCluster
}

type cosmosElement struct {
	ID                   json.Number
	ContentAccessibility string
	Media                cosmosMedia
	MultipleMedia        []cosmosMedia
	Source               struct {
		Author struct{ Username, FullName string }
	}
}

type cosmosPage struct {
	Items []struct{ Element cosmosElement }
	Meta  struct {
		NextPageCursor string
		Count          int
	}
}

func (p *sourcePost) addElement(e cosmosElement) {
	if e.ContentAccessibility != "" && e.ContentAccessibility != "ACCESSIBLE" {
		return
	}
	creator := first(e.Source.Author.Username, e.Source.Author.FullName)
	media := append([]cosmosMedia{e.Media}, e.MultipleMedia...)
	position := 0
	for i, m := range media {
		raw := first(m.Mux.MP4URL, m.URL, m.Video.URL)
		if raw == "" || (i > 0 && raw == e.Media.URL) {
			continue
		}
		f := remoteFile{URL: raw, Filename: "Cosmos " + e.ID.String()}
		position++
		if position > 1 {
			f.Filename += fmt.Sprintf("-%d", position)
		}
		if creator != "" {
			f.Metadata = map[string]any{"source_creator": creator}
		}
		p.Files = append(p.Files, f)
	}
}

func (w *Worker) cosmos(ctx context.Context, l MediaLink, _ int64) (sourcePost, error) {
	page, err := w.page(ctx, l.CanonicalURL)
	if err != nil {
		return sourcePost{}, err
	}
	p := page.post()
	if l.Kind == "element" {
		for n := range page.doc.Descendants() {
			if n.Data != "script" || attr(n, "type") != "application/ld+json" || n.FirstChild == nil {
				continue
			}
			var e struct {
				Name, ContentURL, Description string
				Creator                       struct{ Name string }
			}
			if json.Unmarshal([]byte(n.FirstChild.Data), &e) != nil || e.ContentURL == "" {
				continue
			}
			p.Title, p.Text, p.Creator = first(e.Name, p.Title), first(e.Description, p.Text), e.Creator.Name
			p.add(e.ContentURL)
		}
		if len(p.Files) == 0 {
			p.add(first(page.meta["og:video"], page.meta["og:image"]))
		}
		if len(p.Files) == 0 {
			return p, errors.New("Cosmos element is unavailable")
		}
		if len(p.Files) == 1 {
			p.Files[0].Filename = "Cosmos " + l.ItemID
		}
		return p, nil
	}
	var cluster cosmosCluster
	var data cosmosPage
	for n := range page.doc.Descendants() {
		if n.Data != "script" || n.FirstChild == nil {
			continue
		}
		script := n.FirstChild.Data
		if cluster.ID == "" {
			decodeAfter(script, `"cluster":`, &cluster)
		}
		if len(data.Items) == 0 {
			decodeAfter(script, `"clusterConnections":`, &data)
		}
	}
	if cluster.SubCluster != nil && strings.Count(l.ItemID, "/") == 2 {
		cluster = *cluster.SubCluster
	}
	if cluster.IsPrivate || len(data.Items) == 0 {
		return sourcePost{}, errors.New("Cosmos shared no public elements")
	}
	p.Title = first(cluster.Name, p.Title)
	p.Text = cluster.Description
	p.Creator = first(cluster.Owner.FullName, cluster.Owner.Username, l.User)
	total := max(data.Meta.Count, cluster.NumberOfElements)
	count := 0
	seen := map[string]bool{}
	for {
		for _, item := range data.Items {
			p.addElement(item.Element)
			count++
		}
		cursor := data.Meta.NextPageCursor
		if cursor == "" || seen[cursor] || cluster.ID == "" || count >= total && total > 0 {
			break
		}
		seen[cursor] = true
		data, err = w.moreCosmos(ctx, cluster.ID, cursor)
		if err != nil || len(data.Items) == 0 {
			break
		}
	}
	if total > count || err != nil {
		p.Incomplete = fmt.Sprintf("Only %d of %d elements were available", count, total)
	}
	if len(p.Files) == 0 {
		return p, errors.New("no public media in this Cosmos collection")
	}
	return p, nil
}

const cosmosQuery = `query GetClusterElements($clusterId:ClusterId!,$pageCursor:String){
  clusterConnections(clusterId:$clusterId,meta:{pageSize:32,pageCursor:$pageCursor}){
    items{element{id contentAccessibility source{author{username fullName}}
      ... on MediaElementTile{media{...asset} multipleMedia{...asset}}
      ... on WebsiteElementTile{media{...asset}} ... on ProductElementTile{media{...asset}}}}
    meta{nextPageCursor count}
  }
}
fragment asset on Media{url ... on Video{mux{mp4Url(quality:LOW)}}}`

func (w *Worker) moreCosmos(ctx context.Context, id json.Number, cursor string) (cosmosPage, error) {
	ctx, cancel := context.WithTimeout(ctx, defaultHTTPAPITimeout)
	defer cancel()
	body, err := json.Marshal(map[string]any{"query": cosmosQuery, "variables": map[string]any{"clusterId": id, "pageCursor": cursor}})
	if err != nil {
		return cosmosPage{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.cosmos.so/graphql", bytes.NewReader(body))
	if err != nil {
		return cosmosPage{}, err
	}
	resp, err := w.doPublic(req, http.Header{"Content-Type": {"application/json"}})
	if err != nil {
		return cosmosPage{}, err
	}
	defer resp.Body.Close()
	var response struct {
		Data struct{ ClusterConnections cosmosPage }
	}
	if resp.StatusCode != 200 {
		return cosmosPage{}, errors.New("Cosmos collection is incomplete")
	}
	err = json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&response)
	return response.Data.ClusterConnections, err
}

func decodeAfter(script, key string, dest any) bool {
	_, raw, ok := strings.Cut(script, key)
	return ok && json.NewDecoder(strings.NewReader(raw)).Decode(dest) == nil
}
