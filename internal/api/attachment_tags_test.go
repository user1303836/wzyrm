package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/model"
)

func TestAttachmentTagSelectionAPI(t *testing.T) {
	s, d := newTestServer(t)
	h := s.Handler()
	post := selectionFixture(t, h, "Series", "1.jpg", "2.jpg", "3.jpg", "4.jpg", "5.jpg", "6.jpg", "7.jpg", "8.jpg", "9.jpg")
	f := post.Attachments
	ids := []string{f[0].ID, f[3].ID, f[8].ID}
	token := createTokenForTest(t, h, "tagger", []string{"items:write:general"})
	headers := map[string]string{"Authorization": "Bearer " + token}
	sub := s.bus.Subscribe(nil, 8)
	defer s.bus.Unsubscribe(sub)
	change := func(path, payload string) {
		t.Helper()
		rec := doReq(h, http.MethodPost, path, strings.NewReader(payload), headers)
		if rec.Code != 200 {
			t.Fatal(rec.Code, rec.Body.String())
		}
		if strings.HasSuffix(path, "/batch") {
			var res struct {
				OK       bool
				Affected int
				Items    int `json:"affected_items"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil || !res.OK || res.Affected != 3 || res.Items != 1 {
				t.Fatal(err, res)
			}
		} else {
			var parent model.Item
			if err := json.Unmarshal(rec.Body.Bytes(), &parent); err != nil || parent.ID != post.ID || len(parent.Tags) != 0 ||
				len(parent.Attachments[0].Tags) != 1 || parent.Attachments[0].Tags[0].Name != "only" || parent.Attachments[0].Tags[0].Source != "plugin" {
				t.Fatal(err, parent)
			}
		}
		if len(sub.C) != 1 {
			t.Fatalf("got %d events for one post", len(sub.C))
		}
		ev := <-sub.C
		if ev.Type != "item.updated" || ev.ItemID != post.ID || ev.ChannelID != post.ChannelID {
			t.Fatal(ev)
		}
	}
	change("/api/v1/items/batch", fmt.Sprintf(`{"action":"tag","attachment_ids":[%q,%q,%q,%q],"item_ids":[%q],"add_tags":["#pick"]}`, ids[0], ids[1], ids[2], ids[0], post.ID))
	for _, path := range []string{"/api/v1/items?tag=pick", "/api/v1/channels/general/items?tag=%23PICK"} {
		rec := doReq(h, "GET", path, nil, nil)
		var posts []model.Item
		if err := json.Unmarshal(rec.Body.Bytes(), &posts); err != nil || len(posts) != 1 || !slices.Equal(posts[0].MatchedAttachmentIDs, ids) ||
			len(posts[0].Attachments) != 9 || len(posts[0].Tags) != 0 {
			t.Fatal(path, err, rec.Body.String())
		}
		for _, file := range posts[0].Attachments {
			if (len(file.Tags) > 0) != slices.Contains(ids, file.ID) {
				t.Fatal(file)
			}
		}
	}
	change("/api/v1/attachments/"+ids[0]+"/tags", `{"add":["only"],"remove":["pick"],"source":"plugin"}`)
	hits, err := d.Search(t.Context(), db.ParseSearchQuery("#pick"))
	if err != nil || len(hits) != 1 || !slices.Equal(hits[0].MatchedAttachmentIDs, ids[1:]) {
		t.Fatal(hits, err)
	}
}

func TestAttachmentTagBatchScopesAndValidation(t *testing.T) {
	ctx := t.Context()
	s, d := newTestServer(t)
	h := s.Handler()
	a := selectionFixture(t, h, "", "a.png", "b.png")
	ch, err := d.GetChannel(ctx, "notes")
	if err != nil {
		t.Fatal(err)
	}
	b, _, err := d.CreateItem(ctx, db.CreateItemInput{ChannelID: ch.ID, Attachments: []db.CreateAttachmentInput{{Kind: "audio", Filename: "mix.wav"}}})
	if err != nil {
		t.Fatal(err)
	}
	general := createTokenForTest(t, h, "general", []string{"items:write:general"})
	read := createTokenForTest(t, h, "read", []string{"channels:read"})
	sub := s.bus.Subscribe(nil, 8)
	defer s.bus.Unsubscribe(sub)
	batch := "/api/v1/items/batch"
	first, other := a.Attachments[0].ID, b.Attachments[0].ID
	one := "/api/v1/attachments/" + other + "/tags"
	post := func(path, token string, payload any, code int) []byte {
		t.Helper()
		data, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		headers := map[string]string{}
		if token != "" {
			headers["Authorization"] = "Bearer " + token
		}
		res := doReq(h, "POST", path, bytes.NewReader(data), headers)
		if res.Code != code {
			t.Fatalf("want %d, got %d: %s", code, res.Code, res.Body.String())
		}
		return res.Body.Bytes()
	}
	tag := func(ids ...string) map[string]any {
		return map[string]any{"action": "tag", "attachment_ids": ids, "add_tags": []string{"sample"}}
	}
	mixed := tag(first, other, a.Attachments[1].ID)
	seq, _ := d.LatestSeq(ctx)
	post(batch, general, mixed, 403)
	post(batch, read, tag(first), 403)
	post(one, general, map[string]any{"add": []string{"bad"}}, 403)
	post(one, read, map[string]any{"add": []string{"bad"}}, 403)
	post("/api/v1/attachments/missing/tags", general, map[string]any{"add": []string{"bad"}}, 404)
	post(batch, general, tag(first, "missing"), 404)
	post(batch, general, tag(" "), 400)
	post(batch, general, map[string]any{"action": "tag", "attachment_ids": []string{}, "item_ids": []string{a.ID}, "add_tags": []string{"bad"}}, 400)
	post(batch, general, map[string]any{"action": "tag", "attachment_ids": []string{first}}, 400)
	for _, action := range []string{"move", "delete"} {
		post(batch, general, map[string]any{"action": action, "attachment_ids": []string{first}, "item_ids": []string{a.ID}, "channel_slug": "general"}, 400)
	}
	tooMany := make([]string, 501)
	for i := range tooMany {
		tooMany[i] = fmt.Sprint(i)
	}
	post(batch, "", tag(tooMany...), 400)
	if last, err := d.LatestSeq(ctx); err != nil || last != seq || len(sub.C) != 0 {
		t.Fatal("partial write", last, seq, err)
	}
	if tags, err := d.ListTags(ctx); err != nil || len(tags) != 0 {
		t.Fatal(tags, err)
	}
	res := post(batch, "", mixed, 200)
	var counts map[string]any
	if json.Unmarshal(res, &counts) != nil || counts["affected"] != float64(3) || counts["affected_items"] != float64(2) || len(sub.C) != 2 {
		t.Fatal(string(res), len(sub.C))
	}
	e1, e2 := <-sub.C, <-sub.C
	if e1.ItemID == e2.ItemID || e1.Type != "item.updated" || e2.Type != "item.updated" || e2.Seq != e1.Seq+1 {
		t.Fatal(e1, e2)
	}
	if tags, err := d.ListTags(ctx); err != nil || len(tags) != 1 || tags[0].Count != 2 {
		t.Fatal(tags, err)
	}
	post(batch, "", map[string]any{"action": "tag", "attachment_ids": []string{first, other}, "remove_tags": []string{"sample"}}, 200)
	if tags, err := d.ListTags(ctx); err != nil || len(tags) != 1 || tags[0].Count != 1 {
		t.Fatal(tags, err)
	}
}

func TestAttachmentTagBatchLimitCountsUniqueFiles(t *testing.T) {
	s, d := newTestServer(t)
	ctx := t.Context()
	channelID, _, err := d.ResolveChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}
	files := make([]db.CreateAttachmentInput, 501)
	for i := range files {
		files[i] = db.CreateAttachmentInput{Kind: "image", Filename: fmt.Sprintf("%03d.png", i)}
	}
	item, _, err := d.CreateItem(ctx, db.CreateItemInput{ChannelID: channelID, Attachments: files})
	if err != nil {
		t.Fatal(err)
	}
	ids := make([]string, 500)
	for i := range ids {
		ids[i] = item.Attachments[i].ID
	}
	body, err := json.Marshal(map[string]any{
		"action": "tag", "attachment_ids": append(ids, ids[0]), "add_tags": []string{"contact-sheet"},
	})
	if err != nil {
		t.Fatal(err)
	}
	rec := doReq(s.Handler(), http.MethodPost, "/api/v1/items/batch", bytes.NewReader(body), nil)
	if rec.Code != http.StatusOK {
		t.Fatal(rec.Code, rec.Body.String())
	}
	hits, err := d.ListItems(ctx, db.ListItemsFilter{Tag: "contact-sheet"})
	if err != nil || len(hits) != 1 || !slices.Equal(hits[0].MatchedAttachmentIDs, ids) {
		t.Fatalf("expected exactly the first 500 files, got %d posts, error %v", len(hits), err)
	}
}
