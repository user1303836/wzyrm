package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/user1303836/wzyrm/internal/model"
)

func TestShelfReferencePostAndTextExport(t *testing.T) {
	srv, _ := newTestServer(t)
	h := srv.Handler()
	post := func(path, body, token string, status int, dst any) {
		t.Helper()
		headers := map[string]string{"Content-Type": "application/json"}
		if token != "" {
			headers["Authorization"] = "Bearer " + token
		}
		rec := doReq(h, http.MethodPost, path, bytes.NewBufferString(body), headers)
		if rec.Code != status {
			t.Fatalf("%s returned %d, want %d: %s", path, rec.Code, status, rec.Body.String())
		}
		if dst != nil {
			if err := json.Unmarshal(rec.Body.Bytes(), dst); err != nil {
				t.Fatal(err)
			}
		}
	}
	var note, other, collection model.Item
	post("/api/v1/items", `{"channel_slug":"general","body":"Original note\nwith two lines"}`, "", 201, &note)
	post("/api/v1/channels/audio/items", `{"channel_slug":"general","body":"Audio idea"}`, "", 201, &other)
	if other.ChannelSlug != "audio" {
		t.Fatal("the path must take precedence over the JSON destination")
	}
	var auth struct {
		Token string `json:"token"`
	}
	post("/api/v1/tokens", `{"name":"shelf","scopes":["items:write:notes"]}`, "", 201, &auth)
	post("/api/v1/items", `{"channel_slug":"general","body":"out of scope"}`, auth.Token, 403, nil)
	post("/api/v1/items", `{"body":"no channel"}`, auth.Token, 400, nil)
	post("/api/v1/items", `{"channel_slug":"notes","ref_item_ids":["`+other.ID+`","`+note.ID+`"],"metadata":{"kind":"shelf_collection"}}`, auth.Token, 201, &collection)
	if len(collection.Attachments) != 0 || len(collection.Refs) != 2 || collection.Refs[0].TargetItemID != other.ID ||
		collection.Refs[1].Target == nil || collection.Refs[1].Target.Body != note.Body || collection.Metadata["kind"] != "shelf_collection" {
		t.Fatalf("wrong collection: %+v", collection)
	}
	path := "/api/v1/items/" + note.ID + "/text"
	denied := doReq(h, http.MethodGet, path, nil, map[string]string{"Authorization": "Bearer " + auth.Token})
	if denied.Code != http.StatusForbidden {
		t.Fatalf("write-only text export: %d", denied.Code)
	}
	text := doReq(h, http.MethodGet, path, nil, nil)
	if text.Code != 200 || text.Body.String() != note.Body || text.Header().Get("Content-Type") != "text/plain; charset=utf-8" {
		t.Fatalf("text export %d: %q", text.Code, text.Body.String())
	}
	if rec := doReq(h, http.MethodGet, "/api/v1/items/missing/text", nil, nil); rec.Code != 404 {
		t.Fatalf("missing text: %d", rec.Code)
	}
}
