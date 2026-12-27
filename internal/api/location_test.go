package api

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/model"
)

func TestAttachmentLocationResolutionAnd404(t *testing.T) {
	srv, database := newTestServer(t)
	h := srv.Handler()

	readTok := createTokenForTest(t, h, "ch-read", []string{"channels:read"})
	noReadTok := createTokenForTest(t, h, "write-only", []string{"items:write:general"})

	type locResp struct {
		AttachmentID string `json:"attachment_id"`
		Filename     string `json:"filename"`
		LocalPath    string `json:"local_path"`
		ExistsOnHub  bool   `json:"exists_on_hub"`
		Kind         string `json:"kind"`
	}
	getLoc := func(attID, tok string) (*locResp, int) {
		hdrs := map[string]string{}
		if tok != "" {
			hdrs["Authorization"] = "Bearer " + tok
		}
		rec := doReq(h, http.MethodGet, "/api/v1/attachments/"+attID+"/location", nil, hdrs)
		var out locResp
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return &out, rec.Code
	}

	// 1. Linked file on disk -> kind="linked"
	extFile := filepath.Join(t.TempDir(), "master_bounce.wav")
	if err := os.WriteFile(extFile, []byte("RIFFdata"), 0o644); err != nil {
		t.Fatal(err)
	}
	linkBody, _ := json.Marshal(map[string]any{"linked_paths": []string{extFile}})
	rec := doReq(h, http.MethodPost, "/api/v1/channels/general/items", bytes.NewReader(linkBody), map[string]string{
		"Content-Type": "application/json",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("post linked item: %d %s", rec.Code, rec.Body.String())
	}
	var linkedItem model.Item
	_ = json.Unmarshal(rec.Body.Bytes(), &linkedItem)
	linkedAtt := linkedItem.Attachments[0]

	loc, code := getLoc(linkedAtt.ID, readTok)
	if code != http.StatusOK || loc.Kind != "linked" || !loc.ExistsOnHub || loc.LocalPath != extFile || loc.AttachmentID != linkedAtt.ID {
		t.Fatalf("linked location: code=%d resp=%+v", code, loc)
	}
	// Unauthorized write-only token must get 403.
	if _, fcode := getLoc(linkedAtt.ID, noReadTok); fcode != http.StatusForbidden {
		t.Fatalf("expected 403 for token lacking read scope, got %d", fcode)
	}

	// 2. Managed upload with views mirror enabled -> kind="view"
	var mp bytes.Buffer
	mw := multipart.NewWriter(&mp)
	fw, _ := mw.CreateFormFile("files", "poster.png")
	_, _ = fw.Write([]byte("fake-png-bytes"))
	_ = mw.Close()
	upRec := doReq(h, http.MethodPost, "/api/v1/channels/general/items", &mp, map[string]string{
		"Content-Type": mw.FormDataContentType(),
	})
	if upRec.Code != http.StatusCreated {
		t.Fatalf("upload managed item: %d %s", upRec.Code, upRec.Body.String())
	}
	var managedItem model.Item
	_ = json.Unmarshal(upRec.Body.Bytes(), &managedItem)
	managedAtt := managedItem.Attachments[0]

	if srv.store.ViewsEnabled() {
		loc, code = getLoc(managedAtt.ID, "")
		if code != http.StatusOK || loc.Kind != "view" || !loc.ExistsOnHub || !strings.Contains(loc.LocalPath, string(filepath.Separator)+"views"+string(filepath.Separator)) {
			t.Fatalf("view location: code=%d resp=%+v", code, loc)
		}
		if err := os.Remove(loc.LocalPath); err != nil {
			t.Fatal(err)
		}
	}

	// 3. Missing or unavailable mirror -> falls back cleanly to kind="blob"
	loc, code = getLoc(managedAtt.ID, "")
	if code != http.StatusOK || loc.Kind != "blob" || !loc.ExistsOnHub || !strings.Contains(loc.LocalPath, managedAtt.BlobHash) {
		t.Fatalf("blob fallback location: code=%d resp=%+v", code, loc)
	}

	// 4. Remote/missing blob -> kind="remote", exists_on_hub=false
	ch, _ := database.GetChannel(context.Background(), "general")
	remoteItem, _, err := database.CreateItem(context.Background(), db.CreateItemInput{
		ChannelID: ch.ID,
		Attachments: []db.CreateAttachmentInput{
			{
				Kind:           "file",
				StorageMode:    "managed",
				StorageBackend: "s3",
				BlobHash:       strings.Repeat("f", 64),
				Filename:       "remote.bin",
				MimeType:       "application/octet-stream",
				SizeBytes:      10,
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	loc, code = getLoc(remoteItem.Attachments[0].ID, "")
	if code != http.StatusOK || loc.Kind != "remote" || loc.ExistsOnHub || loc.LocalPath != "" {
		t.Fatalf("remote location: code=%d resp=%+v", code, loc)
	}

	// 5. Missing ID and soft-deleted attachment -> 404
	if _, mcode := getLoc("does-not-exist", ""); mcode != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown attachment, got %d", mcode)
	}
	_ = doReq(h, http.MethodDelete, "/api/v1/items/"+managedItem.ID, nil, nil)
	if _, dcode := getLoc(managedAtt.ID, ""); dcode != http.StatusNotFound {
		t.Fatalf("expected 404 for soft-deleted attachment, got %d", dcode)
	}
}
