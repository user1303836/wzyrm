package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/model"
)

func TestGlobalItemsHonorsMCPThreadFilter(t *testing.T) {
	s, d := newTestServer(t)
	ch, err := d.GetChannel(t.Context(), "general")
	if err != nil {
		t.Fatal(err)
	}
	dump, err := d.CreateTabDump(t.Context(), db.CreateTabDumpInput{
		ChannelID: ch.ID,
		Tabs:      []db.TabDumpTabInput{{URL: "https://example.test/thread"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/api/v1/items", "/api/v1/channels/general/items"} {
		for id, want := range map[string]int{dump.Thread.ID: 1, "missing": 0} {
			rec := doReq(s.Handler(), http.MethodGet, path+"?thread_id="+id, nil, nil)
			var items []model.Item
			if err := json.Unmarshal(rec.Body.Bytes(), &items); err != nil {
				t.Fatal(err)
			}
			if len(items) != want || want == 1 && items[0].ID != dump.Children[0].ItemID {
				t.Errorf("%s thread=%s got %d items, want %d", path, id, len(items), want)
			}
		}
	}
}

func TestTabDump50TabsAppClassificationAutoExtractAndBatch(t *testing.T) {
	srv, _ := newTestServer(t)
	h := srv.Handler()

	// Build 50 valid unique tabs (6 app tabs + 44 content tabs) plus internal URLs and duplicates.
	tabs := []db.TabDumpTabInput{
		// Internal URLs to filter out
		{URL: "chrome://settings", Title: "Settings"},
		{URL: "about:blank", Title: "Blank"},
		{URL: "edge://history", Title: "History"},
		{URL: "brave://flags", Title: "Flags"},
		{URL: "safari-resource://reader", Title: "Reader"},
		// App / utility tabs (should skip unfurl scrape with status="ready" and browser title)
		{URL: "https://mail.google.com/mail/u/0/#inbox", Title: "Inbox (3) — Gmail", Pinned: true},
		{URL: "https://calendar.google.com/calendar/u/0/r", Title: "Google Calendar"},
		{URL: "https://app.slack.com/client/T123/C456", Title: "Slack — #general"},
		{URL: "https://discord.com/channels/111/222", Title: "Discord"},
		{URL: "https://figma.com/file/abc123/Design", Title: "Design — Figma"},
		{URL: "https://github.com/", Title: "GitHub"},
		// Duplicate URL (must be deduplicated)
		{URL: "https://mail.google.com/mail/u/0/#inbox", Title: "Duplicate Gmail"},
		// Content tabs including a GitHub repo (NOT app tab!)
		{URL: "https://github.com/user1303836/wzyrm", Title: "wzyrm repo", Group: "Dev"},
	}
	for i := 1; i <= 43; i++ {
		tabs = append(tabs, db.TabDumpTabInput{
			URL:   fmt.Sprintf("https://example-%d.org/article/%d", (i%10)+1, i),
			Title: fmt.Sprintf("Article %d", i),
		})
	}

	reqBody, _ := json.Marshal(map[string]any{
		"title":         "12/13/2026 Tab Dump",
		"source_device": "macbook",
		"browser":       "Brave Browser",
		"tabs":          tabs,
	})

	start := time.Now()
	rec := doReq(h, http.MethodPost, "/api/v1/channels/general/tab-dumps", bytes.NewReader(reqBody), map[string]string{
		"Content-Type": "application/json",
	})
	elapsed := time.Since(start)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create tab dump: status=%d body=%s", rec.Code, rec.Body.String())
	}
	if elapsed > 2*time.Second {
		t.Fatalf("50-tab dump took too long: %v", elapsed)
	}

	var createResp struct {
		Item        model.Item   `json:"item"`
		Thread      model.Thread `json:"thread"`
		TabCount    int          `json:"tab_count"`
		AppTabCount int          `json:"app_tab_count"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &createResp); err != nil {
		t.Fatalf("decode create resp: %v", err)
	}
	if createResp.TabCount != 50 {
		t.Fatalf("tab_count = %d, want 50", createResp.TabCount)
	}
	if createResp.AppTabCount != 6 {
		t.Fatalf("app_tab_count = %d, want 6", createResp.AppTabCount)
	}
	if createResp.Item.Metadata["kind"] != "tab_dump" || createResp.Item.ReplyThreadID == nil || *createResp.Item.ReplyThreadID != createResp.Thread.ID {
		t.Fatalf("unexpected parent item metadata/reply_thread_id: %+v", createResp.Item)
	}

	// Verify GET /api/v1/channels/general/items?type=tab_dump, /api/v1/items?type=tab_dump, and /api/v1/search?q=type:tab_dump
	for _, path := range []string{
		"/api/v1/channels/general/items?type=tab_dump",
		"/api/v1/items?type=tab_dump",
		"/api/v1/channels/general/items?type=dumps",
	} {
		fRec := doReq(h, http.MethodGet, path, nil, nil)
		if fRec.Code != http.StatusOK {
			t.Fatalf("GET %s: %d %s", path, fRec.Code, fRec.Body.String())
		}
		var list []model.Item
		_ = json.Unmarshal(fRec.Body.Bytes(), &list)
		if len(list) != 1 || list[0].ID != createResp.Item.ID {
			t.Fatalf("GET %s returned %d items, want [%s]", path, len(list), createResp.Item.ID)
		}
	}
	sRec := doReq(h, http.MethodGet, "/api/v1/search?q=type:tab_dump", nil, nil)
	if sRec.Code != http.StatusOK {
		t.Fatalf("search type:tab_dump: %d %s", sRec.Code, sRec.Body.String())
	}
	var sOut struct {
		Results []model.Item `json:"results"`
	}
	_ = json.Unmarshal(sRec.Body.Bytes(), &sOut)
	if len(sOut.Results) != 1 || sOut.Results[0].ID != createResp.Item.ID {
		t.Fatalf("search type:tab_dump returned %d items, want [%s]", len(sOut.Results), createResp.Item.ID)
	}

	// GET /api/v1/tab-dumps/{itemId}
	getRec := doReq(h, http.MethodGet, "/api/v1/tab-dumps/"+createResp.Item.ID, nil, nil)
	if getRec.Code != http.StatusOK {
		t.Fatalf("get tab dump: %d %s", getRec.Code, getRec.Body.String())
	}
	var dumpResp struct {
		Item   model.Item   `json:"item"`
		Thread model.Thread `json:"thread"`
		Tabs   []model.Item `json:"tabs"`
		Stats  tabDumpStats `json:"stats"`
	}
	if err := json.Unmarshal(getRec.Body.Bytes(), &dumpResp); err != nil {
		t.Fatalf("decode get tab dump: %v", err)
	}
	if len(dumpResp.Tabs) != 50 {
		t.Fatalf("expected 50 tabs, got %d", len(dumpResp.Tabs))
	}
	if dumpResp.Stats.Total != 50 || dumpResp.Stats.Unfiled != 50 || dumpResp.Stats.AppTabs != 6 || dumpResp.Stats.Archived != 6 || dumpResp.Stats.Pending != 44 {
		t.Fatalf("unexpected stats: %+v", dumpResp.Stats)
	}

	// Verify Gmail app tab has status="ready" and browser title preserved (never queued for scraping),
	// while github.com/user1303836/wzyrm is classified as "content" with status="pending".
	var gmailTab, ghRepoTab, extraTab *model.Item
	for i := range dumpResp.Tabs {
		u := dumpResp.Tabs[i].Body
		switch u {
		case "https://mail.google.com/mail/u/0/#inbox":
			gmailTab = &dumpResp.Tabs[i]
		case "https://github.com/user1303836/wzyrm":
			ghRepoTab = &dumpResp.Tabs[i]
		case "https://example-2.org/article/1":
			extraTab = &dumpResp.Tabs[i]
		}
	}
	if gmailTab == nil || gmailTab.Metadata["tab_kind"] != "app" || len(gmailTab.Links) != 1 || gmailTab.Links[0].Status != "ready" || gmailTab.Links[0].Title != "Inbox (3) — Gmail" {
		t.Fatalf("unexpected gmail app tab: %+v", gmailTab)
	}
	if ghRepoTab == nil || ghRepoTab.Metadata["tab_kind"] != "content" || len(ghRepoTab.Links) != 1 || ghRepoTab.Links[0].Status != "pending" {
		t.Fatalf("unexpected github repo content tab: %+v", ghRepoTab)
	}

	// Create a routing rule for github.com -> #notes + tag #oss, and tag one tab with #audio for smart fallback.
	ruleRec := doReq(h, http.MethodPost, "/api/v1/rules",
		bytes.NewBufferString(`{"name":"GitHub to Notes","enabled":true,"match_domain":"github.com","action_channel_slug":"notes","action_add_tags":["oss"]}`),
		map[string]string{"Content-Type": "application/json"})
	if ruleRec.Code != http.StatusCreated {
		t.Fatalf("create rule: %d %s", ruleRec.Code, ruleRec.Body.String())
	}
	tagRec := doReq(h, http.MethodPost, "/api/v1/items/"+extraTab.ID+"/tags",
		bytes.NewBufferString(`{"add":["audio"]}`),
		map[string]string{"Content-Type": "application/json"})
	if tagRec.Code != http.StatusOK {
		t.Fatalf("tag extra tab: %d %s", tagRec.Code, tagRec.Body.String())
	}

	// POST /api/v1/tab-dumps/{itemId}/auto-extract
	extRec := doReq(h, http.MethodPost, "/api/v1/tab-dumps/"+createResp.Item.ID+"/auto-extract", nil, nil)
	if extRec.Code != http.StatusOK {
		t.Fatalf("auto-extract: %d %s", extRec.Code, extRec.Body.String())
	}
	var extResp struct {
		Moved     int      `json:"moved"`
		Remaining int      `json:"remaining"`
		MovedIDs  []string `json:"moved_ids"`
	}
	_ = json.Unmarshal(extRec.Body.Bytes(), &extResp)
	// Moves 2 github.com items (github.com/ + github.com/user1303836/wzyrm) via rule + 1 #audio-tagged tab via fallback = 3.
	if extResp.Moved != 3 || extResp.Remaining != 47 || len(extResp.MovedIDs) != 3 {
		t.Fatalf("unexpected auto-extract resp: %+v", extResp)
	}

	// Verify moved GitHub repo item now lives in #notes with clear_thread and #oss tag.
	movedGH := doReq(h, http.MethodGet, "/api/v1/items/"+ghRepoTab.ID, nil, nil)
	var reloadedGH model.Item
	_ = json.Unmarshal(movedGH.Body.Bytes(), &reloadedGH)
	if reloadedGH.ChannelSlug != "notes" || reloadedGH.ThreadID != nil {
		t.Fatalf("expected moved github tab in #notes top-level, got slug=%q thread=%v", reloadedGH.ChannelSlug, reloadedGH.ThreadID)
	}
	hasOSS := false
	for _, tg := range reloadedGH.Tags {
		if tg.Name == "oss" {
			hasOSS = true
		}
	}
	if !hasOSS {
		t.Fatalf("expected rule tag #oss on extracted github tab, got %+v", reloadedGH.Tags)
	}
}

func TestBatchItemsActionsAndStrictScopeEnforcement(t *testing.T) {
	srv, _ := newTestServer(t)
	h := srv.Handler()

	post := func(ch, body string) model.Item {
		rec := doReq(h, http.MethodPost, "/api/v1/channels/"+ch+"/items",
			bytes.NewBufferString(fmt.Sprintf(`{"body":%q}`, body)),
			map[string]string{"Content-Type": "application/json"})
		if rec.Code != http.StatusCreated {
			t.Fatalf("post %s: %d %s", ch, rec.Code, rec.Body.String())
		}
		var it model.Item
		_ = json.Unmarshal(rec.Body.Bytes(), &it)
		return it
	}

	g1 := post("general", "gen 1")
	g2 := post("general", "gen 2")
	n1 := post("notes", "note 1")

	readTok := createTokenForTest(t, h, "ro", []string{"channels:read"})
	genTok := createTokenForTest(t, h, "gen-only", []string{"channels:read", "items:write:general"})

	// 1. Read-only token rejected on batch.
	if rec := doReq(h, http.MethodPost, "/api/v1/items/batch",
		bytes.NewBufferString(fmt.Sprintf(`{"item_ids":[%q],"action":"delete"}`, g1.ID)),
		map[string]string{"Authorization": "Bearer " + readTok, "Content-Type": "application/json"}); rec.Code != http.StatusForbidden {
		t.Fatalf("read-only batch delete = %d, want 403", rec.Code)
	}

	// 2. items:write:general cannot batch-move to #notes -> 403.
	if rec := doReq(h, http.MethodPost, "/api/v1/items/batch",
		bytes.NewBufferString(fmt.Sprintf(`{"item_ids":[%q],"action":"move","channel_slug":"notes"}`, g1.ID)),
		map[string]string{"Authorization": "Bearer " + genTok, "Content-Type": "application/json"}); rec.Code != http.StatusForbidden {
		t.Fatalf("unauthorized batch move = %d, want 403", rec.Code)
	}

	// 3. items:write:general cannot batch-delete mixed [g1, n1] -> 403 AND g1 remains intact (atomic pre-check!).
	if rec := doReq(h, http.MethodPost, "/api/v1/items/batch",
		bytes.NewBufferString(fmt.Sprintf(`{"item_ids":[%q,%q],"action":"delete"}`, g1.ID, n1.ID)),
		map[string]string{"Authorization": "Bearer " + genTok, "Content-Type": "application/json"}); rec.Code != http.StatusForbidden {
		t.Fatalf("mixed-channel batch delete = %d, want 403", rec.Code)
	}
	if check := doReq(h, http.MethodGet, "/api/v1/items/"+g1.ID, nil, nil); check.Code != http.StatusOK {
		t.Fatalf("g1 should not have been deleted after failed scope check, got %d", check.Code)
	}

	// 4. Owner batch tag, move, and delete succeed cleanly.
	tagRec := doReq(h, http.MethodPost, "/api/v1/items/batch",
		bytes.NewBufferString(fmt.Sprintf(`{"item_ids":[%q,%q],"action":"tag","add_tags":["batch-ok"]}`, g1.ID, g2.ID)),
		map[string]string{"Content-Type": "application/json"})
	if tagRec.Code != http.StatusOK {
		t.Fatalf("batch tag: %d %s", tagRec.Code, tagRec.Body.String())
	}

	moveRec := doReq(h, http.MethodPost, "/api/v1/items/batch",
		bytes.NewBufferString(fmt.Sprintf(`{"item_ids":[%q,%q],"action":"move","channel_slug":"notes","clear_thread":true}`, g1.ID, g2.ID)),
		map[string]string{"Content-Type": "application/json"})
	if moveRec.Code != http.StatusOK {
		t.Fatalf("batch move: %d %s", moveRec.Code, moveRec.Body.String())
	}
	var moveOut struct {
		OK       bool `json:"ok"`
		Affected int  `json:"affected"`
	}
	_ = json.Unmarshal(moveRec.Body.Bytes(), &moveOut)
	if !moveOut.OK || moveOut.Affected != 2 {
		t.Fatalf("unexpected batch move response: %+v", moveOut)
	}

	delRec := doReq(h, http.MethodPost, "/api/v1/items/batch",
		bytes.NewBufferString(fmt.Sprintf(`{"item_ids":[%q],"action":"delete"}`, g2.ID)),
		map[string]string{"Content-Type": "application/json"})
	if delRec.Code != http.StatusOK {
		t.Fatalf("batch delete: %d %s", delRec.Code, delRec.Body.String())
	}
	if check := doReq(h, http.MethodGet, "/api/v1/items/"+g2.ID, nil, nil); check.Code != http.StatusNotFound {
		t.Fatalf("expected g2 deleted (404), got %d", check.Code)
	}
}
