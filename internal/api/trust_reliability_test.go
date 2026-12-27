package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"mime/multipart"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/model"
)

func TestTrustSingleAssetShareAndRecovery(t *testing.T) {
	s, d := newTestServer(t)
	h := s.Handler()
	ctx := t.Context()
	post := selectionFixture(t, h, "Private draft https://hidden.test/", "alpha.png", "bravo.jpg", "charlie.webp")
	att := post.Attachments[2]
	var links []model.Share
	for _, body := range []bool{false, true} {
		req, _ := json.Marshal(map[string]any{"item_ids": []string{post.ID}, "attachment_id": att.ID, "include_body": body})
		res := doReq(h, "POST", "/api/v1/shares", bytes.NewReader(req), nil)
		var sh model.Share
		if res.Code != 201 || json.Unmarshal(res.Body.Bytes(), &sh) != nil || sh.IncludeBody != body || sh.IncludePost || len(sh.ItemIDs) != 0 || !slices.Equal(sh.AttachmentIDs, []string{att.ID}) {
			t.Fatal(res.Code, res.Body.String())
		}
		links = append(links, sh)
		page := doReq(h, "GET", sh.URL, nil, nil).Body.String()
		if !strings.Contains(page, att.Filename) || strings.Contains(page, "Private draft") != body || strings.Contains(page, "hidden.test") != body || strings.Contains(page, "alpha.png") || strings.Contains(page, "bravo.jpg") {
			t.Fatal(page)
		}
		for _, sibling := range post.Attachments[:2] {
			if res := doReq(h, "GET", sh.URL+"/a/"+sibling.ID+"?download=1", nil, nil); res.Code != 404 {
				t.Fatal("sibling accessible", res.Code)
			}
		}
	}
	path := "/api/v1/attachments/" + att.ID
	mirror := s.store.ViewSymlinkPath(post.ChannelSlug, att.BlobHash, "", att.Filename, post.CreatedAt)
	_, linkErr := os.Lstat(mirror)
	if res := doReq(h, "DELETE", path, nil, nil); res.Code != 200 {
		t.Fatal(res.Code, res.Body.String())
	}
	for _, url := range []string{path + "/content", path + "/thumb", "/api/v1/blobs/" + att.BlobHash, links[0].URL + "/a/" + att.ID} {
		if res := doReq(h, "GET", url, nil, nil); res.Code != 404 {
			t.Fatal(url, res.Code)
		}
	}
	if res := doReq(h, "POST", "/api/v1/shares", strings.NewReader(fmt.Sprintf(`{"attachment_ids":[%q]}`, att.ID)), nil); res.Code != 404 {
		t.Fatal(res.Code)
	}
	for _, link := range links {
		page := doReq(h, "GET", link.URL, nil, nil).Body.String()
		if strings.Contains(page, "Private draft") || strings.Contains(page, att.Filename) {
			t.Fatal(page)
		}
	}
	if _, err := os.Lstat(mirror); linkErr == nil && !os.IsNotExist(err) {
		t.Fatal("removed file still mirrored")
	}
	if got, err := d.GetItem(ctx, post.ID); err != nil || len(got.Attachments) != 2 || got.Body != post.Body {
		t.Fatal(got, err)
	}
	res := doReq(h, "POST", path+"/restore", nil, nil)
	var restored model.Item
	if res.Code != 200 || json.Unmarshal(res.Body.Bytes(), &restored) != nil || len(restored.Attachments) != 3 || restored.Attachments[2].ID != att.ID {
		t.Fatal(res.Code, res.Body.String())
	}
	if _, err := os.Stat(mirror); linkErr == nil && err != nil {
		t.Fatal("missing restored mirror", err)
	}
	if res := doReq(h, "GET", links[0].URL+"/a/"+att.ID, nil, nil); res.Code != 200 || res.Body.String() != att.Filename {
		t.Fatal(res.Code, res.Body.String())
	}
}

func TestUndoRestoresOnlyTheOriginalDeletion(t *testing.T) {
	s, _ := newTestServer(t)
	h := s.Handler()
	item := selectionFixture(t, h, "versioned", "one.txt", "two.txt")
	for _, path := range []string{"items/" + item.ID, "attachments/" + item.Attachments[0].ID} {
		remove := func() string {
			t.Helper()
			res := doReq(h, "DELETE", "/api/v1/"+path, nil, nil)
			var result struct {
				DeletedAt string `json:"deleted_at"`
			}
			if res.Code != 200 || json.Unmarshal(res.Body.Bytes(), &result) != nil || result.DeletedAt == "" {
				t.Fatalf("missing deletion version: %s", res.Body.String())
			}
			return result.DeletedAt
		}
		restore := func(version string, want int) {
			t.Helper()
			res := doReq(h, "POST", "/api/v1/"+path+"/restore?version="+version, nil, nil)
			if res.Code != want {
				t.Fatalf("%s restore got %d, want %d: %s", path, res.Code, want, res.Body.String())
			}
		}
		first := remove()
		restore(first, 200)
		second := remove()
		restore("", 400)
		restore(first, 409)
		restore(second, 200)
	}
}

func TestPurgeRequiresConfirmedTrashVersions(t *testing.T) {
	s, _ := newTestServer(t)
	h := s.Handler()
	request := func(method, path, body string, status int) []byte {
		t.Helper()
		res := doReq(h, method, "/api/v1/"+path, strings.NewReader(body), nil)
		if res.Code != status {
			t.Fatalf("%s %s got %d, want %d, %s", method, path, res.Code, status, res.Body.String())
		}
		return res.Body.Bytes()
	}
	type snapshot struct {
		Items   []db.TrashEntry `json:"items"`
		Version string          `json:"version"`
	}
	list := func() snapshot {
		t.Helper()
		var data snapshot
		if err := json.Unmarshal(request("GET", "trash", "", 200), &data); err != nil || data.Version == "" {
			t.Fatalf("missing trash version: %+v (%v)", data, err)
		}
		return data
	}
	a := selectionFixture(t, h, "first", "one.txt")
	b := selectionFixture(t, h, "later", "two.txt", "three.txt")
	request("DELETE", "items/"+a.ID, "", 200)
	first := list()
	request("DELETE", "attachments/"+b.Attachments[0].ID, "", 200)
	request("POST", "trash/empty?version="+first.Version, "", 409)
	both := list()
	if len(both.Items) != 2 {
		t.Fatalf("stale empty changed trash: %+v", both)
	}
	request("POST", "items/"+a.ID+"/restore", "", 200)
	request("PATCH", "items/"+a.ID, `{"body":"revised"}`, 200)
	request("DELETE", "items/"+a.ID, "", 200)
	request("DELETE", "trash/item/"+a.ID+"?version="+first.Items[0].DeletedAt.Format(time.RFC3339Nano), "", 409)
	request("POST", "trash/empty?version="+both.Version, "", 409)
	request("DELETE", "trash/item/"+a.ID+"?version=", "", 400)
	if data := list(); len(data.Items) != 2 || data.Items[0].Body != "revised" {
		t.Fatalf("lost revised copy: %+v", data)
	}
	request("DELETE", "trash/attachment/"+b.Attachments[0].ID+"?version="+both.Items[0].DeletedAt.Format(time.RFC3339Nano), "", 200)
	request("POST", "trash/empty?version="+list().Version, "", 200)
	if data := list(); len(data.Items) != 0 {
		t.Fatalf("confirmed purge did not empty trash: %+v", data)
	}
}

func TestTrustScopedTrashAPI(t *testing.T) {
	s, d := newTestServer(t)
	h := s.Handler()
	ctx := t.Context()
	gen := selectionFixture(t, h, "lostpoem", "shared.dat", "unique.txt")
	twin := selectionFixture(t, h, "original", "shared.dat")
	other := selectionFixture(t, h, "keepthis", "scratch.png", "remove.png")
	file := other.Attachments[1]
	auth := func(scopes ...string) map[string]string {
		return map[string]string{"Authorization": "Bearer " + createTokenForTest(t, h, "limited", scopes)}
	}
	reader := auth("channels:read")
	notes := auth("channels:read", "items:write:notes")
	general := auth("channels:read", "items:write:general")
	request := func(method, path, body string, headers map[string]string, status int) []byte {
		t.Helper()
		res := doReq(h, method, "/api/v1/"+path, strings.NewReader(body), headers)
		if res.Code != status {
			t.Fatalf("%s %s got %d, want %d, %s", method, path, res.Code, status, res.Body.String())
		}
		return res.Body.Bytes()
	}
	request("GET", "trash", "", reader, 403)
	request("PATCH", "items/"+other.ID, `{"channel_slug":"notes"}`, nil, 200)
	request("DELETE", "attachments/"+file.ID, "", general, 403)
	request("DELETE", "attachments/"+file.ID, "", notes, 200)
	request("DELETE", "items/"+gen.ID, "", general, 200)
	request("POST", "items/"+gen.ID+"/restore", "", notes, 403)
	request("POST", "attachments/"+file.ID+"/restore", "", general, 403)
	request("DELETE", "trash/attachment/"+file.ID, "", general, 403)
	request("DELETE", "trash/item/"+gen.ID, "", notes, 403)
	request("POST", "trash/empty", "", general, 403)
	request("POST", "trash/empty", "", notes, 403)
	request("DELETE", "trash/item/"+twin.ID, "", nil, 404)
	request("DELETE", "trash/attachment/"+twin.Attachments[0].ID, "", nil, 404)
	request("DELETE", "trash/wrong/"+gen.ID, "", nil, 400)
	var entries struct {
		Items []db.TrashEntry `json:"items"`
		Total int             `json:"total_count"`
	}
	if err := json.Unmarshal(request("GET", "trash", "", nil, 200), &entries); err != nil || entries.Total != 2 || len(entries.Items) != 2 || entries.Items[0].ID != gen.ID || entries.Items[0].DeletedAt.IsZero() || entries.Items[1].Filename != file.Filename || entries.Items[1].ChannelSlug != "notes" {
		t.Fatal(entries, err)
	}
	if got := string(request("GET", "trash", "", notes, 200)); strings.Contains(got, gen.ID) || !strings.Contains(got, file.ID) {
		t.Fatal(got)
	}
	if got := string(request("GET", "trash?count_only=true", "", general, 200)); !strings.Contains(got, `"total_count":1`) || strings.Contains(got, gen.ID) {
		t.Fatal(got)
	}
	if hits, err := d.Search(ctx, db.ParseSearchQuery("lostpoem")); err != nil || len(hits) != 0 {
		t.Fatal(hits, err)
	}
	sub := s.bus.Subscribe(nil, 8)
	defer s.bus.Unsubscribe(sub)
	general["X-Wzyrm-Client"] = "restore-tab"
	request("POST", "items/"+gen.ID+"/restore", "", general, 200)
	request("POST", "attachments/"+file.ID+"/restore", "", notes, 200)
	if len(sub.C) != 2 {
		t.Fatal("missing restore events")
	}
	post, attachment := <-sub.C, <-sub.C
	if post.Type != "item.created" || !post.Restored || post.ClientID != "restore-tab" ||
		attachment.Type != "item.updated" || !attachment.Restored {
		t.Fatalf("incorrect live restore events: %+v, %+v", post, attachment)
	}
	if hits, err := d.Search(ctx, db.ParseSearchQuery("lostpoem")); err != nil || len(hits) != 1 {
		t.Fatal(hits, err)
	}
	request("DELETE", "attachments/"+file.ID, "", notes, 200)
	request("DELETE", "trash/attachment/"+file.ID, "", notes, 200)
	request("POST", "attachments/"+file.ID+"/restore", "", nil, 404)
	if _, err := s.store.Store.Stat(ctx, file.BlobHash); err == nil {
		t.Fatal("purged file still present")
	}
	request("DELETE", "items/"+gen.ID, "", general, 200)
	request("DELETE", "trash/item/"+gen.ID, "", general, 200)
	request("POST", "items/"+gen.ID+"/restore", "", nil, 404)
	if _, err := s.store.Store.Stat(ctx, gen.Attachments[1].BlobHash); err == nil {
		t.Fatal("purged item still present")
	}
	if _, err := s.store.Store.Stat(ctx, twin.Attachments[0].BlobHash); err != nil {
		t.Fatal("lost shared blob", err)
	}
	request("DELETE", "items/"+twin.ID, "", nil, 200)
	request("DELETE", "items/"+other.ID, "", nil, 200)
	request("POST", "trash/empty", "", nil, 200)
	if _, count, err := d.ListTrash(ctx, nil, false); err != nil || count != 0 {
		t.Fatal(count, err)
	}
	if _, err := s.store.Store.Stat(ctx, twin.Attachments[0].BlobHash); err == nil {
		t.Fatal("orphan survived empty")
	}
	request("POST", "trash/empty", "", nil, 200)
}

func TestTrustArchiveAPI(t *testing.T) {
	s, d := newTestServer(t)
	h := s.Handler()
	first := selectionFixture(t, h, "old", "bounce.wav")
	ids := []string{first.ID}
	for i := range 200 {
		post, _, err := d.CreateItem(t.Context(), db.CreateItemInput{ChannelID: first.ChannelID, Body: fmt.Sprintf("note %d", i)})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, post.ID)
	}
	for _, path := range []string{"/api/v1/items?", "/api/v1/channels/general/items?"} {
		get := func(query string) db.ItemsPage {
			t.Helper()
			res := doReq(h, "GET", path+query, nil, nil)
			var p db.ItemsPage
			if res.Code != 200 || json.Unmarshal(res.Body.Bytes(), &p) != nil || p.ArchiveCount != 201 {
				t.Fatal(query, res.Code, res.Body.String())
			}
			return p
		}
		for _, query := range []string{"kind=audio", "page=1&type=audio"} {
			if p := get(query); p.TotalCount != 1 || len(p.Items) != 1 || p.Items[0].ID != first.ID || p.HasOlder || p.HasNewer {
				t.Fatal(query, p)
			}
		}
		if p := get("page=1&limit=10&before=" + ids[11]); p.TotalCount != 201 || !p.HasOlder || !p.HasNewer || p.Items[9].ID != ids[1] {
			t.Fatal(p)
		}
		if p := get("limit=5&after=" + ids[10]); p.TotalCount != 201 || p.Items[0].ID != ids[15] || p.Items[4].ID != ids[11] || !p.HasNewer || !p.HasOlder {
			t.Fatal(p)
		}
		if p := get("limit=5&around=" + ids[10]); p.Items[2].ID != ids[10] || p.Items[0].ID != ids[12] || p.Items[4].ID != ids[8] || !p.HasNewer || !p.HasOlder {
			t.Fatal(p)
		}
		legacy := doReq(h, "GET", path+"limit=1", nil, nil)
		var rows []model.Item
		if json.Unmarshal(legacy.Body.Bytes(), &rows) != nil || len(rows) != 1 || legacy.Header().Get("X-Total-Count") != "201" {
			t.Fatal(legacy.Body.String())
		}
	}
}

func TestImportedHistoryIgnoresOffsetWithItemCursor(t *testing.T) {
	s, d := newTestServer(t)
	ctx := t.Context()
	ch, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}
	batch, err := d.CreateImportBatch(ctx, db.CreateImportBatchInput{Provider: "discord", Mode: "archive_json", Status: "running"})
	if err != nil {
		t.Fatal(err)
	}
	base := time.Date(2023, 5, 20, 10, 0, 0, 0, time.UTC)
	var rows []db.ImportItemInput
	// All four ULIDs share a millisecond. The two middle timestamps also tie.
	for n, msg := range []struct {
		offset time.Duration
		bits   uint32
	}{{0, 4}, {1, 2}, {1, 3}, {2, 1}} {
		rows = append(rows, db.ImportItemInput{
			ExternalKey: fmt.Sprint(n), ChannelID: ch.ID, Body: fmt.Sprintf("archive %d", n),
			PreserveTimestamp: true, OriginalTimestamp: base.Add(msg.offset), TieBits: msg.bits,
		})
	}
	result, err := d.CommitImportChunk(ctx, batch.ID, "discord", rows, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	ids := result.ImportedIDs
	if len(ids) != len(rows) || ids[0] <= ids[3] {
		t.Fatalf("expected four discord IDs out of capture order, got %v", ids)
	}
	for _, path := range []string{"/api/v1/items?page=1&channel=general", "/api/v1/channels/general/items?page=1"} {
		for _, tc := range []struct {
			query string
			want  []string
		}{
			{"", []string{ids[3], ids[2]}},
			{"&before=" + ids[2], []string{ids[1], ids[0]}},
			{"&before_id=" + ids[2] + "&before=2025-01-01", []string{ids[1], ids[0]}},
			{"&after_id=" + ids[1], []string{ids[3], ids[2]}},
			{"&around=" + ids[1], []string{ids[2], ids[1]}},
		} {
			url := path + "&limit=2&offset=2&sort=oldest" + tc.query
			res := doReq(s.Handler(), "GET", url, nil, nil)
			var page db.ItemsPage
			if res.Code != 200 || json.Unmarshal(res.Body.Bytes(), &page) != nil || page.TotalCount != 4 {
				t.Fatal(url, res.Code, res.Body.String())
			}
			var got []string
			for _, it := range page.Items {
				got = append(got, it.ID)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("%s got %v, want %v", url, got, tc.want)
			}
		}
		if res := doReq(s.Handler(), "GET", path+"&before_id=missing", nil, nil); res.Code != 404 {
			t.Errorf("%s unknown cursor returned %d", path, res.Code)
		}
	}
}

func TestTrustCaptureRulesAndKeep(t *testing.T) {
	s, d := newTestServer(t)
	h := s.Handler()
	ctx := t.Context()
	post := func(method, path, body string, auth map[string]string, code int) model.Item {
		t.Helper()
		r := doReq(h, method, "/api/v1/"+path, strings.NewReader(body), auth)
		var item model.Item
		if r.Code != code || json.Unmarshal(r.Body.Bytes(), &item) != nil {
			t.Fatal(r.Code, r.Body.String())
		}
		return item
	}
	limited := map[string]string{"Authorization": "Bearer " + createTokenForTest(t, h, "capture", []string{"items:write:general"})}
	it := post("POST", "channels/_/items", `{"body":"keep"}`, nil, 201)
	if it.ExpiresAt == nil {
		t.Fatal(it)
	}
	post("PATCH", "items/"+it.ID, `{"clear_expiry":true}`, limited, 403)
	kept := post("PATCH", "items/"+it.ID, `{"clear_expiry":true}`, nil, 200)
	if kept.Pinned || kept.ExpiresAt != nil || kept.ChannelSlug != "_" {
		t.Fatal(kept)
	}
	undo, _ := json.Marshal(map[string]any{"expires_at": it.ExpiresAt})
	if back := post("PATCH", "items/"+it.ID, string(undo), nil, 200); back.ExpiresAt == nil || !back.ExpiresAt.Equal(*it.ExpiresAt) {
		t.Fatal(back)
	}
	moved := post("PATCH", "items/"+it.ID, `{"channel_slug":"general"}`, nil, 200)
	if moved.ExpiresAt != nil || moved.ChannelSlug != "general" {
		t.Fatal(moved)
	}
	if _, _, err := d.CreateRoutingRule(ctx, db.CreateRoutingRuleInput{Name: "Music", MatchContains: "demo", ActionChannelSlug: "audio", ActionAddTags: []string{"tune", "mine"}}, "me"); err != nil {
		t.Fatal(err)
	}
	post("POST", "channels/general/items", `{"body":"demo"}`, limited, 403)
	var form bytes.Buffer
	writer := multipart.NewWriter(&form)
	_ = writer.WriteField("text", "demo")
	_ = writer.Close()
	limited["Content-Type"] = writer.FormDataContentType()
	if res := doReq(h, "POST", "/share-target", &form, limited); res.Code != 403 {
		t.Fatalf("share target allowed a scoped capture to be routed out of bounds: %d", res.Code)
	}
	routed := post("POST", "channels/general/items", `{"body":"demo #mine"}`, nil, 201)
	if routed.RoutingApplied == nil || routed.RoutingApplied.RuleName != "Music" || routed.RoutingApplied.OriginalChannelSlug != "general" || !slices.Equal(routed.RoutingApplied.AddedTags, []string{"tune"}) {
		t.Fatal(routed)
	}
	back := post("PATCH", "items/"+routed.ID, `{"channel_slug":"general","remove_rule_tags":["tune","mine"]}`, nil, 200)
	if back.ChannelSlug != "general" || len(back.Tags) != 1 || back.Tags[0].Name != "mine" {
		t.Fatal(back)
	}
	if _, _, err := d.Restore(ctx, "item", routed.ID, "me"); !errors.Is(err, db.ErrNotFound) {
		t.Fatal(err)
	}
}

func TestTrustLostResponseRetry(t *testing.T) {
	s, d := newTestServer(t)
	h := s.Handler()
	save := func(text string, status int) model.Item {
		t.Helper()
		resp := doReq(h, "POST", "/api/v1/channels/general/items", strings.NewReader(fmt.Sprintf(
			`{"body":%q,"capture_id":"one-capture"}`, text)), nil)
		var item model.Item
		if resp.Code != status || json.Unmarshal(resp.Body.Bytes(), &item) != nil {
			t.Fatal(resp.Code, resp.Body.String())
		}
		return item
	}
	created := save("Exactly once", 201)
	if saved := save("Exactly once", 200); saved.ID != created.ID || saved.Seq != created.Seq {
		t.Fatal(created, saved)
	}
	save("New work", 409)
	p, err := d.ListItemsPage(t.Context(), db.ListItemsFilter{})
	if err != nil || p.TotalCount != 1 {
		t.Fatal(err, p)
	}
}
