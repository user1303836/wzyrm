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

func TestAPIFieldsReadContractAuthAndGuards(t *testing.T) {
	srv, database := newTestServer(t)
	h := srv.Handler()
	ctx := t.Context()

	general, err := database.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}
	secret, _, err := database.CreateChannel(ctx, db.CreateChannelInput{Name: "Secret", Slug: "secret"}, "owner")
	if err != nil {
		t.Fatal(err)
	}

	// #213 fixture: identical 200 KiB Markdown on two links; only article_text distinguishes "14 days" vs "90 days".
	sharedMD := "# Retention Policy\n\n" + strings.Repeat("Standard boilerplate paragraph for readers. ", 4600)
	if len(sharedMD) < 200*1024 {
		sharedMD += strings.Repeat("x", 200*1024-len(sharedMD))
	}
	art14 := strings.Repeat("background context ", 1000) + "retention approval expires in 14 days for lab testing."
	art90 := strings.Repeat("background context ", 1000) + "retention approval expires in 90 days for lab testing."

	it14, _, err := database.CreateItem(ctx, db.CreateItemInput{
		ChannelID: general.ID,
		Body:      "Policy A https://example.com/policy-a",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := database.UpdateLinkEmbedWithArticle(ctx, it14.Links[0].ID, "https://example.com/policy-a", "example.com", "Policy A", "desc", "", "", sharedMD, art14, "ready"); err != nil {
		t.Fatal(err)
	}

	it90, _, err := database.CreateItem(ctx, db.CreateItemInput{
		ChannelID: general.ID,
		Body:      "Policy B https://example.com/policy-b",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := database.UpdateLinkEmbedWithArticle(ctx, it90.Links[0].ID, "https://example.com/policy-b", "example.com", "Policy B", "desc", "", "", sharedMD, art90, "ready"); err != nil {
		t.Fatal(err)
	}

	secItem, _, err := database.CreateItem(ctx, db.CreateItemInput{
		ChannelID: secret.ID,
		Body:      "secret 🔥 payload",
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. search:read alone MUST be rejected with 403 on POST /api/v1/fields/read (#227).
	searchRaw, _, err := database.CreateAPIToken(ctx, "search-only", []string{"search:read"}, "agent:search")
	if err != nil {
		t.Fatal(err)
	}
	rec := doReq(h, http.MethodPost, "/api/v1/fields/read",
		bytes.NewBufferString(fmt.Sprintf(`{"field":"items.body","item_id":%q}`, it14.ID)),
		map[string]string{"Content-Type": "application/json", "Authorization": "Bearer " + searchRaw})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for search:read-only token, got %d: %s", rec.Code, rec.Body.String())
	}

	// 2. Non-whitelisted column returns 400 invalid_field.
	rec = doReq(h, http.MethodPost, "/api/v1/fields/read",
		bytes.NewBufferString(fmt.Sprintf(`{"field":"items.metadata_json","item_id":%q}`, it14.ID)),
		map[string]string{"Content-Type": "application/json"})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invalid_field") {
		t.Fatalf("expected 400 invalid_field, got %d: %s", rec.Code, rec.Body.String())
	}

	// 3. Partial read returns ALWAYS HTTP 200 + "partial": true (never HTTP 206).
	genRaw, _, err := database.CreateAPIToken(ctx, "gen-read", []string{"items:read:general"}, "agent:gen")
	if err != nil {
		t.Fatal(err)
	}
	rec = doReq(h, http.MethodPost, "/api/v1/fields/read",
		bytes.NewBufferString(fmt.Sprintf(`{"requests":[{"field":"link_embeds.article_text","item_id":%q,"link_id":%q,"offset":0,"max_bytes":1024},{"field":"items.body","item_id":%q}]}`, it14.ID, it14.Links[0].ID, secItem.ID)),
		map[string]string{"Content-Type": "application/json", "Authorization": "Bearer " + genRaw})
	if rec.Code != http.StatusOK {
		t.Fatalf("expected HTTP 200 (never 206), got %d: %s", rec.Code, rec.Body.String())
	}
	var first db.FieldReadResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &first); err != nil {
		t.Fatal(err)
	}
	if !first.Partial || len(first.Results) != 2 {
		t.Fatalf("expected partial=true and 2 results, got %+v", first)
	}
	if !first.Results[0].Partial || !first.Results[0].HasMore || first.Results[0].FieldSHA256 == "" {
		t.Fatalf("expected partial article_text slice with sha256, got %+v", first.Results[0])
	}
	if first.Results[1].Status != db.FieldStatusUnavailable || first.Results[1].OctetLength != 0 {
		t.Fatalf("expected opaque unavailable for secret channel, got %+v", first.Results[1])
	}

	// 4. Continuation byte offset returns HTTP 400 invalid_utf8_offset.
	emojiItem, _, err := database.CreateItem(ctx, db.CreateItemInput{ChannelID: general.ID, Body: "🔥ok"})
	if err != nil {
		t.Fatal(err)
	}
	rec = doReq(h, http.MethodPost, "/api/v1/fields/read",
		bytes.NewBufferString(fmt.Sprintf(`{"field":"items.body","item_id":%q}`, emojiItem.ID)),
		map[string]string{"Content-Type": "application/json"})
	if rec.Code != http.StatusOK {
		t.Fatalf("initial emoji read: %d %s", rec.Code, rec.Body.String())
	}
	var emojiFirst db.FieldReadResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &emojiFirst)

	rec = doReq(h, http.MethodPost, "/api/v1/fields/read",
		bytes.NewBufferString(fmt.Sprintf(`{"field":"items.body","item_id":%q,"offset":1,"max_bytes":8,"expected_field_sha256":%q}`, emojiItem.ID, emojiFirst.Results[0].FieldSHA256)),
		map[string]string{"Content-Type": "application/json"})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invalid_utf8_offset") {
		t.Fatalf("expected 400 invalid_utf8_offset, got %d: %s", rec.Code, rec.Body.String())
	}

	// 5. Compact search #213: finds both articles via article_text, omits 200 KiB Markdown, and gives exact verified byte ranges to read "14 days" vs "90 days".
	srec := doReq(h, http.MethodGet, "/api/v1/search?q=retention+approval&compact=1", nil, nil)
	if srec.Code != http.StatusOK {
		t.Fatalf("compact search: %d %s", srec.Code, srec.Body.String())
	}
	if srec.Body.Len() > 8*1024 {
		t.Fatalf("expected compact search well below 8 KiB, got %d bytes", srec.Body.Len())
	}
	var sresp struct {
		Compact bool          `json:"compact"`
		Results []CompactItem `json:"results"`
	}
	if err := json.Unmarshal(srec.Body.Bytes(), &sresp); err != nil {
		t.Fatal(err)
	}
	if !sresp.Compact || len(sresp.Results) != 2 {
		t.Fatalf("expected 2 compact search hits, got %+v", sresp)
	}
	found14, found90 := false, false
	for _, r := range sresp.Results {
		if r.Match == nil || r.Match.Scope != "field_match" || r.Match.Field != db.FieldLinkEmbedsArticleText || r.Match.ByteStart == nil || !r.Match.Readable {
			t.Fatalf("expected verified field_match on link_embeds.article_text, got %+v", r.Match)
		}
		if len(r.Links) != 1 || r.Links[0].ArticleMarkdownOctets != len(sharedMD) || !r.Links[0].HasArticleText {
			t.Fatalf("expected compact link octet lengths, got %+v", r.Links)
		}
		// Read from verified offset using fields/read (first read offset 0 to get sha256, or read tail).
		frec := doReq(h, http.MethodPost, "/api/v1/fields/read",
			bytes.NewBufferString(fmt.Sprintf(`{"field":"link_embeds.article_text","item_id":%q,"link_id":%q,"offset":0,"max_bytes":65536}`, r.ID, r.Match.LinkID)),
			map[string]string{"Content-Type": "application/json"})
		if frec.Code != http.StatusOK {
			t.Fatalf("fields/read: %d %s", frec.Code, frec.Body.String())
		}
		var fr db.FieldReadResponse
		_ = json.Unmarshal(frec.Body.Bytes(), &fr)
		txt := fr.Results[0].Text
		if strings.Contains(txt, "14 days") {
			found14 = true
		}
		if strings.Contains(txt, "90 days") {
			found90 = true
		}
	}
	if !found14 || !found90 {
		t.Fatalf("failed to recover both 14 days (%v) and 90 days (%v) from article_text", found14, found90)
	}
}

func TestAPICompactAttributionStatesAndLiveWalk(t *testing.T) {
	srv, database := newTestServer(t)
	h := srv.Handler()
	ctx := t.Context()

	ch, err := database.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}

	// 1. partial_passage: both terms in one field, separated by >112 runes.
	farBody := "alpha " + strings.Repeat("filler ", 200) + "omega"
	farItem, _, err := database.CreateItem(ctx, db.CreateItemInput{ChannelID: ch.ID, Body: farBody})
	if err != nil {
		t.Fatal(err)
	}

	// 2. post_match_only: cross-attachment split ("delay" in att A, "gate" in att B).
	crossItem, _, err := database.CreateItem(ctx, db.CreateItemInput{
		ChannelID: ch.ID,
		Body:      "audio take",
		Attachments: []db.CreateAttachmentInput{
			{Kind: "image", StorageMode: "managed", StorageBackend: "local", Filename: "a.png", MimeType: "image/png", SizeBytes: 10},
			{Kind: "image", StorageMode: "managed", StorageBackend: "local", Filename: "b.png", MimeType: "image/png", SizeBytes: 10},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := database.UpdateAttachmentExtractedText(ctx, crossItem.Attachments[0].ID, "delay knob", "owner"); err != nil {
		t.Fatal(err)
	}
	if _, err := database.UpdateAttachmentExtractedText(ctx, crossItem.Attachments[1].ID, "gate threshold", "owner"); err != nil {
		t.Fatal(err)
	}

	// Check partial_passage
	rec := doReq(h, http.MethodGet, "/api/v1/search?q=alpha+omega&compact=1", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("search partial_passage: %d %s", rec.Code, rec.Body.String())
	}
	var partialResp struct {
		Results []CompactItem `json:"results"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &partialResp)
	if len(partialResp.Results) != 1 || partialResp.Results[0].ID != farItem.ID {
		t.Fatalf("unexpected partial_passage results: %+v", partialResp.Results)
	}
	if m := partialResp.Results[0].Match; m == nil || m.Scope != "partial_passage" || m.Field != db.FieldItemsBody || m.ByteStart == nil {
		t.Fatalf("expected partial_passage on items.body with verified byte range, got %+v", m)
	}

	// Check post_match_only (cross-attachment hit must NOT fabricate a single child_id or byte range)
	rec = doReq(h, http.MethodGet, "/api/v1/search?q=delay+gate&compact=1", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("search post_match_only: %d %s", rec.Code, rec.Body.String())
	}
	var crossResp struct {
		Results []CompactItem `json:"results"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &crossResp)
	if len(crossResp.Results) != 1 || crossResp.Results[0].ID != crossItem.ID {
		t.Fatalf("unexpected cross results: %+v", crossResp.Results)
	}
	if m := crossResp.Results[0].Match; m == nil || m.Scope != "post_match_only" || m.ChildID != "" || m.ByteStart != nil {
		t.Fatalf("expected honest post_match_only with no fake child/offset, got %+v", m)
	}

	// Check ?compact=1 on list endpoint labels chronological paging strictly mode:"live_walk" and leaves default array callers intact.
	defRec := doReq(h, http.MethodGet, "/api/v1/channels/general/items?limit=1", nil, nil)
	if defRec.Code != http.StatusOK {
		t.Fatalf("default list: %d", defRec.Code)
	}
	var bare []model.Item
	if err := json.Unmarshal(defRec.Body.Bytes(), &bare); err != nil || len(bare) != 1 {
		t.Fatalf("default list must remain bare []model.Item array: err=%v body=%s", err, defRec.Body.String())
	}

	compRec := doReq(h, http.MethodGet, "/api/v1/channels/general/items?limit=1&compact=1", nil, nil)
	if compRec.Code != http.StatusOK {
		t.Fatalf("compact list: %d %s", compRec.Code, compRec.Body.String())
	}
	var walk struct {
		Mode          string        `json:"mode"`
		Compact       bool          `json:"compact"`
		Items         []CompactItem `json:"items"`
		ReturnedCount int           `json:"returned_count"`
		TotalCount    int           `json:"total_count"`
		HasOlder      bool          `json:"has_older"`
		Truncated     bool          `json:"truncated"`
		NextBeforeID  string        `json:"next_before_id"`
	}
	if err := json.Unmarshal(compRec.Body.Bytes(), &walk); err != nil {
		t.Fatal(err)
	}
	if walk.Mode != "live_walk" || !walk.Compact || len(walk.Items) != 1 || !walk.HasOlder || !walk.Truncated || walk.NextBeforeID != walk.Items[0].ID {
		t.Fatalf("unexpected live_walk compact list: %+v", walk)
	}
}
