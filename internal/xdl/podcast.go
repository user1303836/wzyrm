package xdl

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"strings"
)

type podcastEpisode struct {
	TrackID                                                                                 json.Number
	TrackName, CollectionName, EpisodeGUID, EpisodeURL, Description, FeedURL, ArtworkURL600 string
}

type podcastFeed struct {
	Channel struct {
		Title string `xml:"title"`
		Items []struct {
			Title       string `xml:"title"`
			GUID        string `xml:"guid"`
			Description string `xml:"description"`
			Enclosure   struct {
				URL string `xml:"url,attr"`
			} `xml:"enclosure"`
			Image struct {
				Href string `xml:"href,attr"`
			} `xml:"image"`
		} `xml:"item"`
	} `xml:"channel"`
}

func (w *Worker) applePodcasts(ctx context.Context, l MediaLink, _ int64) (sourcePost, error) {
	var results struct{ Results []podcastEpisode }
	api := "https://itunes.apple.com/lookup?id=" + l.User + "&media=podcast&entity=podcastEpisode&limit=200"
	err := w.getJSON(ctx, api, &results)
	var episode podcastEpisode
	var feedURL, artwork string
	for _, r := range results.Results {
		feedURL = first(feedURL, r.FeedURL)
		if r.TrackID.String() == l.User {
			artwork = r.ArtworkURL600
		}
		if r.TrackID.String() == l.ItemID {
			episode = r
		}
	}
	if episode.TrackName == "" {
		// Older episodes can fall outside the lookup window. Match the RSS
		// item using the episode page, never the first enclosure in the show.
		if page, pageErr := w.page(ctx, l.OriginalURL); pageErr == nil {
			episode.TrackName = strings.Split(page.meta["og:title"], " - ")[0]
			episode.EpisodeURL = page.meta["og:audio"]
			episode.ArtworkURL600 = page.meta["og:image"]
			episode.Description = page.meta["og:description"]
		}
	}
	if feedURL != "" {
		var feed podcastFeed
		if feedErr := w.fetch(ctx, feedURL, nil, func(r io.Reader) error { return xml.NewDecoder(r).Decode(&feed) }); feedErr == nil {
			episode.CollectionName = first(episode.CollectionName, feed.Channel.Title)
			match, titleMatches := -1, 0
			title := singleLine(episode.TrackName)
			for i, item := range feed.Channel.Items {
				if episode.EpisodeGUID != "" && item.GUID == episode.EpisodeGUID {
					match = i
					break
				}
				if title != "" && strings.EqualFold(singleLine(item.Title), title) {
					titleMatches++
					match = -1
					if titleMatches == 1 && (item.GUID == "" || episode.EpisodeGUID == "") {
						match = i
					}
				}
			}
			if match >= 0 {
				item := feed.Channel.Items[match]
				episode.EpisodeURL = first(item.Enclosure.URL, episode.EpisodeURL)
				episode.ArtworkURL600 = first(item.Image.Href, episode.ArtworkURL600)
				episode.TrackName = first(item.Title, episode.TrackName)
				episode.Description = first(item.Description, episode.Description)
			}
		}
	}
	if episode.EpisodeURL == "" {
		if err != nil {
			return sourcePost{}, err
		}
		return sourcePost{}, errors.New("this episode has no public audio enclosure")
	}
	p := sourcePost{Title: episode.TrackName, Creator: episode.CollectionName, Text: plainText(episode.Description)}
	p.Files = []remoteFile{{URL: episode.EpisodeURL, Filename: p.Title, Want: "audio"}}
	if cover := first(episode.ArtworkURL600, artwork); cover != "" {
		p.Files = append(p.Files, remoteFile{URL: cover, Filename: first(p.Title, "Episode") + " artwork", Want: "image"})
	}
	return p, nil
}
