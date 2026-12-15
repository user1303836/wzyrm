package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/model"
)

func TestLargeLibraryRetrieval(t *testing.T) {
	s, database := newTestServer(t)
	h := s.Handler()
	ch, err := database.GetChannel(t.Context(), "general")
	if err != nil {
		t.Fatal(err)
	}
	var archive, sample string
	for n := 105; n > 0; n-- {
		doc := db.CreateAttachmentInput{Kind: "file", Filename: fmt.Sprintf("notes%d.txt", n), SizeBytes: int64(999 + n)}
		if n%2 == 0 {
			doc.Filename = fmt.Sprintf("table%d.csv", n)
		}
		audio := db.CreateAttachmentInput{Kind: "audio", Filename: fmt.Sprintf("snare%d_90bpm_Am.wav", n), SizeBytes: 32}
		in := db.CreateItemInput{ChannelID: ch.ID, Attachments: []db.CreateAttachmentInput{doc, audio}}
		if n <= 60 {
			in.Body = "retrievaltest"
			in.Tags = []string{"pick"}
		}
		switch n {
		case 101:
			in.Attachments = []db.CreateAttachmentInput{{Kind: "file", Filename: "Archive.ZIP", SizeBytes: 1 << 30}}
		case 102:
			in.Attachments = []db.CreateAttachmentInput{{Kind: "audio", Filename: "marimba_128bpm.wav", SizeBytes: 1024}}
		}
		post, _, err := database.CreateItem(t.Context(), in)
		if err != nil {
			t.Fatal(err)
		}
		if n == 101 {
			archive = post.Attachments[0].ID
		}
		if n == 102 {
			sample = post.Attachments[0].ID
		}
	}
	get := func(path string) db.FilePage {
		t.Helper()
		rec := doReq(h, http.MethodGet, "/api/v1/"+path, nil, nil)
		var page db.FilePage
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &page) != nil {
			t.Fatalf("%s: %d %s", path, rec.Code, rec.Body.String())
		}
		return page
	}
	files := get("files?sort=size_desc&limit=5")
	if len(files.Rows) != 5 || files.Rows[0].AttachmentID != archive || !files.HasMore ||
		files.TotalCount != 208 || files.TotalFiles != 208 || files.Extensions["zip"] != 1 || files.Extensions["wav"] != 104 {
		t.Fatalf("first page %v, facets %v, total %d", files.Rows, files.Extensions, files.TotalCount)
	}
	for _, params := range []string{"ext=.zIp", "filename=archi", "kind=file&sort=name_asc&limit=1"} {
		page := get("files?" + params)
		if len(page.Rows) != 1 || page.Rows[0].AttachmentID != archive || len(page.Items) != 1 ||
			page.Items[0].Attachments[0].SizeBytes != 1<<30 {
			t.Fatalf("%s: %v", params, page)
		}
	}
	for _, params := range []string{"q=marimba", "bpm_min=125&bpm_max=130", "q=RIMBA+%23general&bpm_min=128&bpm_max=128"} {
		page := get("audio?limit=1&" + params)
		if len(page.Rows) != 1 || page.Rows[0].AttachmentID != sample || page.Rows[0].BPM != 128 ||
			page.TotalCount != 1 || page.Channels["general"] != 1 || page.HasMore {
			t.Fatalf("%s: %v", params, page)
		}
	}
	if page := get("audio?limit=10"); page.TotalCount != 104 || page.Keys["Am"] != 103 || !page.HasMore {
		t.Fatalf("audio totals %d %v", page.TotalCount, page.Keys)
	}
	for _, path := range []string{"files?kind=image", "audio?kind=note", "audio?kind=file", "audio?kind=image&bpm_min=80", "audio?channel=other"} {
		if page := get(path); page.TotalCount != 0 || page.HasMore || page.Rows == nil || page.Items == nil {
			t.Fatalf("%s: %+v", path, page)
		}
	}
	for _, q := range []string{"retrievaltest", "retrievaltest+type:audio+in:general", "retrievaltest+ext:txt,csv", "retrievaltest+tag:pick+type:file,audio"} {
		seen := map[string]bool{}
		for _, offset := range []int{0, 40} {
			rec := doReq(h, "GET", fmt.Sprintf("/api/v1/search?q=%s&limit=40&offset=%d", q, offset), nil, nil)
			var page struct {
				Results []model.Item `json:"results"`
				Total   int          `json:"total_count"`
				Older   bool         `json:"has_older"`
				More    bool         `json:"has_more"`
			}
			if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &page) != nil || page.Total != 60 ||
				len(page.Results) != min(40, 60-offset) || page.Older != (offset == 0) || page.More != page.Older {
				t.Fatalf("%s offset %d: HTTP %d, total %d, got %d, older %t", q, offset, rec.Code, page.Total, len(page.Results), page.Older)
			}
			for _, item := range page.Results {
				if seen[item.ID] {
					t.Fatalf("%s repeated post %s", q, item.ID)
				}
				seen[item.ID] = true
			}
		}
	}
}

func TestLibraryReadScopesAndAudioEstimates(t *testing.T) {
	s, d := newTestServer(t)
	h := s.Handler()
	auth := func(name, scope string) map[string]string {
		return map[string]string{"Authorization": "Bearer " + createTokenForTest(t, h, name, []string{scope})}
	}
	general := auth("reader", "items:read:general")
	writer := auth("writer", "items:write:general")
	var sample string
	for _, slug := range []string{"general", "notes"} {
		ch, err := d.GetChannel(t.Context(), slug)
		if err != nil {
			t.Fatal(err)
		}
		files := []db.CreateAttachmentInput{{Kind: "audio", Filename: "open.wav"}}
		if slug == "notes" {
			files = []db.CreateAttachmentInput{{Kind: "audio", Filename: "secret_87_Fm.flac"}, {Kind: "file", Filename: "private.zip"}}
		}
		post, _, err := d.CreateItem(t.Context(), db.CreateItemInput{ChannelID: ch.ID, Body: "sample", Attachments: files})
		if err != nil {
			t.Fatal(err)
		}
		if slug == "general" {
			sample = post.Attachments[0].ID
		}
	}
	for _, path := range []string{"files?q=sample", "audio?q=sample"} {
		if rec := doReq(h, "GET", "/api/v1/"+path, nil, writer); rec.Code != 403 {
			t.Fatalf("%s: %d", path, rec.Code)
		}
		rec := doReq(h, "GET", "/api/v1/"+path, nil, general)
		var page db.FilePage
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &page) != nil || page.TotalCount != 1 ||
			page.TotalFiles != 1 || len(page.Rows) != 1 || page.Rows[0].AttachmentID != sample || len(page.Items) != 1 ||
			len(page.Keys) != 0 || page.Channels["notes"] != 0 || page.Extensions["zip"] != 0 || page.Extensions["flac"] != 0 {
			t.Fatalf("%s: %d %s", path, rec.Code, rec.Body)
		}
	}
	body, _ := json.Marshal(map[string]db.MusicInfo{sample: {BPM: 127.5, Key: "F♯ minor"}})
	const url = "/api/v1/audio?key=F%23m&channel=general&bpm_min=127.5&bpm_max=128"
	rec := doReq(h, "POST", url, bytes.NewReader(body), general)
	var page db.FilePage
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &page) != nil || page.TotalCount != 1 ||
		len(page.Rows) != 1 || page.Rows[0].BPM != 127.5 || page.Keys["F#m"] != 1 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	rec = doReq(h, "GET", url, nil, general)
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &page) != nil || page.TotalCount != 0 || len(page.Rows) != 0 {
		t.Fatalf("unexpected persistent estimate: %d %s", rec.Code, rec.Body)
	}
}

func TestLibraryInvalidParameters(t *testing.T) {
	s, _ := newTestServer(t)
	h := s.Handler()
	for _, path := range []string{
		"files?limit=0", "files?limit=201", "files?offset=-1", "files?after=bad", "files?date=nonsense",
		"files?sort=path_desc", "files?sort=size_other", "files?kind=bad", "audio?bpm_min=NaN", "audio?bpm_max=-1", "audio?key=h",
	} {
		if rec := doReq(h, "GET", "/api/v1/"+path, nil, nil); rec.Code != 400 {
			t.Errorf("%s: %d %s", path, rec.Code, rec.Body)
		}
	}
	if rec := doReq(h, "POST", "/api/v1/audio", strings.NewReader("bad"), nil); rec.Code != 400 {
		t.Fatal(rec.Code, rec.Body)
	}
}
