package api

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http/httptest"
	"os"
	"path"
	"strings"
	"testing"
	"time"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/model"
	"github.com/user1303836/wzyrm/internal/storage"
)

type exportStore struct {
	storage.BlobStore
	opens int
}

func (s *exportStore) Open(ctx context.Context, hash string) (storage.ReadSeekCloser, int64, error) {
	s.opens++
	return s.BlobStore.Open(ctx, hash)
}

func TestWorkspaceRejectsDamagedManagedOriginals(t *testing.T) {
	srv, _ := newTestServer(t)
	item := selectionFixture(t, srv.Handler(), "recording", "song.wav")
	p, ok := srv.store.Store.LocalPath(item.Attachments[0].BlobHash)
	if !ok {
		t.Fatal("missing original")
	}
	write := func() error {
		z := zip.NewWriter(io.Discard)
		defer z.Close()
		return srv.writeWorkspace(httptest.NewRequest("POST", "/", nil), z, []model.Item{item}, "music", "Music", "today")
	}
	for _, data := range []string{"song", "bad!.wav"} {
		if err := os.WriteFile(p, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := write(); err == nil {
			t.Errorf("accepted damaged original %q", data)
		}
	}
	item.Attachments[0].StorageMode = "linked"
	item.Attachments[0].LinkedPath = p
	if err := write(); err != nil {
		t.Fatalf("linked content can change: %v", err)
	}
}

func TestExportBundle(t *testing.T) {
	srv, d := newTestServer(t)
	h := srv.Handler()
	ctx := t.Context()
	first := selectionFixture(t, h, "Study the spacing #type\nhttps://example.org/print", "image.png", "untouched.txt")
	second := selectionFixture(t, h, "Layout proofs", "image.png", "print (1) #1.pdf")
	ch, err := d.GetChannel(ctx, "notes")
	if err != nil {
		t.Fatal(err)
	}
	offline, _, err := d.CreateItem(ctx, db.CreateItemInput{ChannelID: ch.ID, Body: "Keep my note", Attachments: []db.CreateAttachmentInput{
		{Filename: `..\missing.wav`, StorageMode: "linked", LinkedPath: t.TempDir() + "/offline.wav", Kind: "audio"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	export := func(scopes []string, targets ...exportTarget) *httptest.ResponseRecorder {
		t.Helper()
		data, err := json.Marshal(map[string]any{"title": "../../Studio Desk", "targets": targets})
		if err != nil {
			t.Fatal(err)
		}
		return doReq(h, "POST", "/api/v1/export/bundle", bytes.NewReader(data), workspaceHeaders(t, d, scopes...))
	}
	store := &exportStore{BlobStore: srv.store.Store}
	srv.store.Store = store
	file := exportTarget{ItemID: first.ID, AttachmentID: first.Attachments[0].ID}
	post := exportTarget{ItemID: second.ID}
	note := exportTarget{ItemID: offline.ID}
	for _, scopes := range [][]string{{"items:read:general"}, {"channels:read:notes"}, {"channels:read", "items:read:general"}, {"items:write"}, {"attachments:read"}, {"channels:read"}} {
		if rec := export(scopes, file, post, note); rec.Code != 403 || bytes.Contains(rec.Body.Bytes(), []byte("PK")) {
			t.Fatalf("scopes %v returned %d", scopes, rec.Code)
		}
	}
	for _, target := range []exportTarget{{ItemID: first.ID, AttachmentID: second.Attachments[0].ID}, {ItemID: second.ID, AttachmentID: "missing"}} {
		if rec := export([]string{"items:read"}, file, post, target); rec.Code != 404 {
			t.Fatalf("mismatched pair: %d", rec.Code)
		}
	}
	if rec := export([]string{"items:read"}); rec.Code != 400 {
		t.Fatal(rec.Code)
	}
	if store.opens != 0 {
		t.Fatalf("%d blob reads before all targets were authorized and validated", store.opens)
	}
	if rec := export([]string{"channels:read", "attachments:read"}, file); rec.Code != 200 || store.opens != 1 {
		t.Fatal(rec.Code)
	}
	rec := export([]string{"items:read:general", "items:read:notes"}, file, post, file, note)
	if store.opens != 4 {
		t.Fatalf("got %d total reads, want one single file and three distinct bundle files", store.opens)
	}
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "application/zip" {
		t.Fatal(rec.Code, rec.Body)
	}
	z, err := zip.NewReader(bytes.NewReader(rec.Body.Bytes()), int64(rec.Body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	root := "studio-desk-" + time.Now().UTC().Format(time.DateOnly)
	if !strings.Contains(rec.Header().Get("Content-Disposition"), root+".zip") {
		t.Error(rec.Header())
	}
	files := make(map[string]string)
	for _, entry := range z.File {
		if !strings.HasPrefix(entry.Name, root+"/") || strings.Contains(entry.Name, "..") {
			t.Fatal(entry.Name)
		}
		if entry.FileInfo().IsDir() {
			continue
		}
		f, err := entry.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(f)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		files[strings.TrimPrefix(entry.Name, root+"/")] = string(data)
	}
	if len(files) != 4 || files["files/image.png"] != "image.png" || files["files/image-2.png"] != "image.png" || files["files/print (1) #1.pdf"] != "print (1) #1.pdf" {
		t.Fatal(files)
	}
	index := files["INDEX.md"]
	for _, s := range []string{"Studio Desk", "3 items · 3 files · 1 skipped", "#general", "#notes", "Study the spacing", "#type", "https://example.org/print", first.CreatedAt.UTC().Format(time.RFC3339), "![image.png](./files/image.png)", "![image-2.png](./files/image-2.png)", "[print (1) #1.pdf](./files/print%20%281%29%20%231.pdf)", "Keep my note", "Unavailable: missing.wav"} {
		if !strings.Contains(index, s) {
			t.Errorf("missing %q in %s", s, index)
		}
	}
	if strings.Contains(index, "untouched") || strings.Contains(index, "offline.wav") {
		t.Error(index)
	}
	if _, err := d.SoftDeleteItem(ctx, second.ID, "me"); err != nil {
		t.Fatal(err)
	}
	if rec := export([]string{"items:read"}, post); rec.Code != 404 {
		t.Fatal(rec.Code)
	}
}

func TestWorkspaceNames(t *testing.T) {
	prefix := strings.Repeat("字", 26)
	if workspaceSlug(prefix+" / 書") != prefix || workspaceSlug(prefix+" / café") != prefix+"-c" {
		t.Fatal("workspace name exceeded the UTF-8 byte limit")
	}
	used := map[string]bool{}
	for _, tc := range [][2]string{{"../image.png", "image.png"}, {`..\image-2.png`, "image-2.png"}, {"IMAGE.png", "IMAGE-3.png"}, {".", "attachment"}, {"..", "attachment-2"}, {"C:\\sub\\CON.txt", "_CON.txt"}, {".../a\x00:b?.txt", "a__b_.txt"}} {
		if got := nextWorkspaceName(used, tc[0]); got != tc[1] || path.Base(got) != got {
			t.Errorf("%q => %q", tc[0], got)
		}
	}
	if got := workspaceFilename(strings.Repeat("写", 100) + ".png"); len(got) > 200 || !strings.HasSuffix(got, ".png") {
		t.Fatal(got)
	}
}

func TestExportBundleStrictOccurrenceValidationAndExpiry(t *testing.T) {
	srv, d := newTestServer(t)
	h := srv.Handler()
	ctx := t.Context()

	first := selectionFixture(t, h, "Private note A https://secret.example/a", "a.wav")
	second := selectionFixture(t, h, "Private note B https://secret.example/b", "b.wav")
	past := time.Now().UTC().Add(-time.Second)
	ch, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}
	expiredItem, _, err := d.CreateItem(ctx, db.CreateItemInput{
		ChannelID: ch.ID,
		Body:      "expired-post",
		ExpiresAt: &past,
		Attachments: []db.CreateAttachmentInput{
			{Filename: "exp.wav", StorageMode: "managed", BlobHash: first.Attachments[0].BlobHash, SizeBytes: first.Attachments[0].SizeBytes, Kind: "audio"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	pinnedExpired, _, err := d.CreateItem(ctx, db.CreateItemInput{
		ChannelID: ch.ID,
		Body:      "pinned-post",
		ExpiresAt: &past,
		Attachments: []db.CreateAttachmentInput{
			{Filename: "pin.wav", StorageMode: "managed", BlobHash: first.Attachments[0].BlobHash, SizeBytes: first.Attachments[0].SizeBytes, Kind: "audio"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	pinTrue := true
	if _, _, err := d.UpdateItem(ctx, pinnedExpired.ID, db.UpdateItemInput{Pinned: &pinTrue}, "me"); err != nil {
		t.Fatal(err)
	}

	store := &exportStore{BlobStore: srv.store.Store}
	srv.store.Store = store

	// 1. Expired unpinned item is rejected before any blob open.
	body, _ := json.Marshal(map[string]any{
		"title":   "Check",
		"targets": []exportTarget{{ItemID: expiredItem.ID, AttachmentID: expiredItem.Attachments[0].ID}},
	})
	if rec := doReq(h, "POST", "/api/v1/export/bundle", bytes.NewReader(body), workspaceHeaders(t, d, "items:read")); rec.Code != 404 {
		t.Fatalf("expired unpinned export = %d, want 404", rec.Code)
	}
	if store.opens != 0 {
		t.Fatalf("opened %d blobs for expired target", store.opens)
	}

	// 2. Pinned item with past expires_at remains exportable.
	body, _ = json.Marshal(map[string]any{
		"title":   "Pinned",
		"targets": []exportTarget{{ItemID: pinnedExpired.ID, AttachmentID: pinnedExpired.Attachments[0].ID}},
	})
	if rec := doReq(h, "POST", "/api/v1/export/bundle", bytes.NewReader(body), workspaceHeaders(t, d, "items:read")); rec.Code != 200 {
		t.Fatalf("pinned expired export = %d, want 200", rec.Code)
	}

	// 3. Strict files-only order preserves [A, B, A] duplicates without leaking parent notes or INDEX.md.
	strictBody, _ := json.Marshal(map[string]any{
		"title":        "Exact Take",
		"strict_order": true,
		"targets": []exportTarget{
			{ItemID: first.ID, AttachmentID: first.Attachments[0].ID, ExpectedHash: first.Attachments[0].BlobHash},
			{ItemID: second.ID, AttachmentID: second.Attachments[0].ID, ExpectedHash: second.Attachments[0].BlobHash},
			{ItemID: first.ID, AttachmentID: first.Attachments[0].ID, ExpectedHash: first.Attachments[0].BlobHash},
		},
	})
	rec := doReq(h, "POST", "/api/v1/export/bundle", bytes.NewReader(strictBody), workspaceHeaders(t, d, "items:read"))
	if rec.Code != 200 {
		t.Fatalf("strict_order export = %d %s", rec.Code, rec.Body.String())
	}
	z, err := zip.NewReader(bytes.NewReader(rec.Body.Bytes()), int64(rec.Body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range z.File {
		names = append(names, path.Base(f.Name))
		if strings.Contains(f.Name, "INDEX.md") {
			t.Fatalf("strict files-only export unexpectedly included %s", f.Name)
		}
	}
	if want := []string{"01-a.wav", "02-b.wav", "03-a.wav"}; strings.Join(names, ",") != strings.Join(want, ",") {
		t.Fatalf("strict_order zip entries = %v, want %v", names, want)
	}

	// 4. Wrong expected hash fails closed before any blob open.
	opensBefore := store.opens
	badHashBody, _ := json.Marshal(map[string]any{
		"title":        "Bad Hash",
		"strict_order": true,
		"targets": []exportTarget{
			{ItemID: first.ID, AttachmentID: first.Attachments[0].ID, ExpectedHash: strings.Repeat("0", 64)},
		},
	})
	if rec := doReq(h, "POST", "/api/v1/export/bundle", bytes.NewReader(badHashBody), workspaceHeaders(t, d, "items:read")); rec.Code != 404 {
		t.Fatalf("mismatched hash = %d, want 404", rec.Code)
	}
	if store.opens != opensBefore {
		t.Fatalf("opened blobs on hash mismatch")
	}
}
