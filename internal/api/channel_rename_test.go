package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/model"
)

func patchChannel(t *testing.T, h http.Handler, target, patch string, status int) model.Channel {
	t.Helper()
	rec := doReq(h, http.MethodPatch, "/api/v1/channels/"+target, strings.NewReader(patch), map[string]string{"X-Wzyrm-Client": "renaming-tab"})
	if rec.Code != status {
		t.Fatalf("PATCH %s %s returned %d: %s", target, patch, rec.Code, rec.Body.String())
	}
	var ch model.Channel
	if status == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &ch); err != nil {
			t.Fatal(err)
		}
	}
	return ch
}

func TestRenameChannelMovesViewAndInspectorLocation(t *testing.T) {
	s, d := newTestServer(t)
	h := s.Handler()
	data := []byte("studio bounce")
	item := uploadFileItem(t, h, "notes", "acid loop.wav", data, "draft")
	att := item.Attachments[0]
	before := s.store.ViewSymlinkPath("notes", att.BlobHash, "", att.Filename, item.CreatedAt)
	target, err := os.Readlink(before)
	if err != nil {
		t.Fatal(err)
	}
	patchChannel(t, h, "notes", `{"name":"audio"}`, 409)
	patchChannel(t, h, "notes", `{"name":"Notes"}`, 200)
	if link, err := os.Readlink(before); err != nil || link != target {
		t.Fatalf("unchanged slug disturbed mirror: %q, %v", link, err)
	}
	updated := patchChannel(t, h, "notes", `{"name":"random-files"}`, 200)
	if _, err := os.Lstat(filepath.Dir(before)); !os.IsNotExist(err) {
		t.Fatalf("old mirror remains: %v", err)
	}
	after := filepath.Join(s.store.ViewsDir, "random-files", filepath.Base(before))
	if link, err := os.Readlink(after); err != nil || link != target {
		t.Fatalf("moved symlink: %q, %v", link, err)
	}
	if got, err := os.ReadFile(after); err != nil || string(got) != string(data) {
		t.Fatalf("moved symlink contents: %q, %v", got, err)
	}
	if fresh, err := d.GetItem(t.Context(), item.ID); err != nil || fresh.ChannelID != updated.ID || fresh.ChannelSlug != updated.Slug {
		t.Fatalf("item after rename: %+v, %v", fresh, err)
	}
	rec := doReq(h, "GET", "/api/v1/attachments/"+att.ID+"/metadata", nil, nil)
	var result struct {
		Location struct {
			Kind string `json:"kind"`
			Path string `json:"local_path"`
		} `json:"location"`
	}
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &result) != nil || result.Location.Kind != "view" || result.Location.Path != after {
		t.Fatalf("Inspector metadata: %d %s", rec.Code, rec.Body)
	}
}

func TestRenameChannelUpdatesSlugAndEvent(t *testing.T) {
	s, d := newTestServer(t)
	ctx := t.Context()
	before, err := d.GetChannel(ctx, "notes")
	if err != nil {
		t.Fatal(err)
	}
	sub := s.bus.Subscribe([]string{before.ID}, 1)
	defer s.bus.Unsubscribe(sub)

	updated := patchChannel(t, s.Handler(), "notes", `{"name":"  Random / Files  "}`, 200)
	if updated.ID != before.ID || updated.Name != "Random / Files" || updated.Slug != "random-files" || updated.OldSlug != "notes" {
		t.Fatalf("rename response = %+v", updated)
	}
	if _, err := d.GetChannel(ctx, "notes"); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("old slug still resolves: %v", err)
	}
	if ch, err := d.GetChannel(ctx, "random-files"); err != nil || ch.ID != before.ID || ch.Name != updated.Name {
		t.Fatalf("new slug returned %+v, %v", ch, err)
	}

	replay, err := d.ListEventsSince(ctx, 0, before.ID, 10)
	if err != nil || len(replay) != 1 {
		t.Fatalf("replay = %+v, %v", replay, err)
	}
	select {
	case live := <-sub.C:
		if live.ClientID != "renaming-tab" || replay[0].ClientID != "" {
			t.Fatalf("unexpected client IDs: live %q, replay %q", live.ClientID, replay[0].ClientID)
		}
		for _, ev := range []model.Event{live, replay[0]} {
			data, err := json.Marshal(ev.Payload)
			var payload map[string]any
			if err != nil || json.Unmarshal(data, &payload) != nil || ev.Type != "channel.updated" ||
				ev.ChannelID != before.ID || payload["old_slug"] != "notes" || payload["slug"] != updated.Slug ||
				payload["name"] != updated.Name || payload["id"] != before.ID {
				t.Fatalf("unexpected event: %+v", ev)
			}
		}
	default:
		t.Fatal("missing live rename")
	}
}

func TestRenameChannelRebuildsMissingMirror(t *testing.T) {
	s, _ := newTestServer(t)
	h := s.Handler()
	s.store.EnableViewsMirror = false
	item := uploadFileItem(t, h, "notes", "restored.txt", []byte("restored"), "")
	other := uploadFileItem(t, h, "audio", "other.txt", []byte("other"), "")
	patchChannel(t, h, other.ChannelID, `{"name":"recordings"}`, 200)
	s.store.EnableViewsMirror = true
	patchChannel(t, h, item.ChannelID, `{"name":"random-files"}`, 200)
	att := item.Attachments[0]
	path := s.store.ViewSymlinkPath("random-files", att.BlobHash, "", att.Filename, item.CreatedAt)
	if got, err := os.ReadFile(path); err != nil || string(got) != "restored" {
		t.Fatalf("mirror not rebuilt: %q, %v", got, err)
	}
	for _, slug := range []string{"notes", "audio", "recordings"} {
		if _, err := os.Lstat(filepath.Join(s.store.ViewsDir, slug)); !os.IsNotExist(err) {
			t.Errorf("unexpected %s mirror: %v", slug, err)
		}
	}
}

func TestRenameChannelDuringAttachmentUpload(t *testing.T) {
	s, _ := newTestServer(t)
	h := s.Handler()
	item := uploadFileItem(t, h, "notes", "before.txt", []byte("before"), "")
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	form := multipart.NewWriter(writer)
	headers := map[string]string{"Content-Type": form.FormDataContentType()}
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		defer reader.Close()
		done <- doReq(h, "POST", "/api/v1/items/"+item.ID+"/attachments", reader, headers)
	}()
	// The first pipe write completes after the handler has loaded the original item.
	file, err := form.CreateFormFile("file", "during.txt")
	if err != nil {
		t.Fatal(err)
	}
	patchChannel(t, h, item.ChannelID, `{"name":"random-files"}`, 200)
	if _, err := io.WriteString(file, "during"); err != nil {
		t.Fatal(err)
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	writer.Close()
	rec := <-done
	var att model.Attachment
	if rec.Code != 201 || json.Unmarshal(rec.Body.Bytes(), &att) != nil {
		t.Fatalf("upload after rename: %d %s", rec.Code, rec.Body)
	}
	link := s.store.ViewSymlinkPath("random-files", att.BlobHash, "", att.Filename, att.CreatedAt)
	if got, err := os.ReadFile(link); err != nil || string(got) != "during" {
		t.Fatalf("attachment missing after rename: %q, %v", got, err)
	}
	if _, err := os.Lstat(filepath.Join(s.store.ViewsDir, "notes")); !os.IsNotExist(err) {
		t.Fatalf("late upload recreated old directory: %v", err)
	}
}

func TestRenameChannelScopedWritesFollowID(t *testing.T) {
	s, _ := newTestServer(t)
	h := s.Handler()
	token := createTokenForTest(t, h, "writer", []string{"items:write:notes"})
	updated := patchChannel(t, h, "notes", `{"name":"random-files"}`, 200)
	if rec := doReq(h, "POST", "/api/v1/channels", strings.NewReader(`{"name":"notes"}`), nil); rec.Code != 201 {
		t.Fatal(rec.Code, rec.Body)
	}
	for target, want := range map[string]int{updated.ID: 201, "random-files": 201, "notes": 403} {
		rec := doReq(h, "POST", "/api/v1/channels/"+target+"/items", strings.NewReader(`{"body":"scoped drop"}`), map[string]string{"Authorization": "Bearer " + token})
		if rec.Code != want {
			t.Errorf("write to %q returned %d, want %d: %s", target, rec.Code, want, rec.Body)
		}
	}
}

func TestDeleteChannelDoesNotTransferGrantsToReplacement(t *testing.T) {
	s, d := newTestServer(t)
	h := s.Handler()
	token := createTokenForTest(t, h, "writer", []string{"items:write:notes", "channels:read:notes", "items:read:notes", "items:write:general"})
	only := createTokenForTest(t, h, "notes only", []string{"items:write:notes"})
	updated := patchChannel(t, h, "notes", `{"name":"drafts"}`, 200)
	if rec := doReq(h, "DELETE", "/api/v1/channels/"+updated.ID, nil, nil); rec.Code != 200 {
		t.Fatal(rec.Code, rec.Body)
	}
	if rec := doReq(h, "POST", "/api/v1/channels", strings.NewReader(`{"name":"drafts"}`), nil); rec.Code != 201 {
		t.Fatal(rec.Code, rec.Body)
	}
	for target, want := range map[string]int{"drafts": 403, "general": 201} {
		rec := doReq(h, "POST", "/api/v1/channels/"+target+"/items", strings.NewReader(`{"body":"scoped drop"}`), map[string]string{"Authorization": "Bearer " + token})
		if rec.Code != want {
			t.Errorf("write to %q returned %d, want %d", target, rec.Code, want)
		}
	}
	if tok, err := d.AuthenticateToken(t.Context(), token); err != nil || len(tok.Scopes) != 1 || tok.Scopes[0] != "items:write:general" {
		t.Error("channel-specific grants survived deletion", err)
	}
	rec := doReq(h, "POST", "/api/v1/channels/drafts/items", strings.NewReader(`{"body":"old token"}`), map[string]string{"Authorization": "Bearer " + only})
	if rec.Code != 403 && rec.Code != 401 {
		t.Errorf("token with no remaining permissions can write: %d", rec.Code)
	}
}

func TestRenameChannelConcurrentConflict(t *testing.T) {
	s, d := newTestServer(t)
	h := s.Handler()
	first := uploadFileItem(t, h, "notes", "first.txt", []byte("first"), "")
	second := uploadFileItem(t, h, "audio", "second.txt", []byte("second"), "")
	codes := make(chan int, 2)
	for _, id := range []string{first.ChannelID, second.ChannelID} {
		go func() {
			rec := doReq(h, "PATCH", "/api/v1/channels/"+id, strings.NewReader(`{"name":"New Home"}`), nil)
			codes <- rec.Code
		}()
	}
	a, b := <-codes, <-codes
	if !((a == 200 && b == 409) || (a == 409 && b == 200)) {
		t.Fatalf("concurrent renames returned %d and %d", a, b)
	}
	winner, err := d.GetChannel(t.Context(), "new-home")
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range []model.Item{first, second} {
		expected := item.ChannelSlug
		if item.ChannelID == winner.ID {
			expected = "new-home"
		}
		fresh, err := d.GetItem(t.Context(), item.ID)
		if err != nil || fresh.ChannelSlug != expected {
			t.Fatalf("channel after concurrent rename: %+v, %v", fresh, err)
		}
		att := item.Attachments[0]
		link := s.store.ViewSymlinkPath(expected, att.BlobHash, "", att.Filename, item.CreatedAt)
		if data, err := os.ReadFile(link); err != nil || string(data)+".txt" != att.Filename {
			t.Fatalf("misplaced file %s: %q, %v", link, data, err)
		}
	}
}

func TestRenameChannelConflictsAndScratchpad(t *testing.T) {
	s, d := newTestServer(t)
	h := s.Handler()
	ctx := t.Context()
	before, err := d.GetChannel(ctx, "_")
	if err != nil {
		t.Fatal(err)
	}
	for _, patch := range []string{`{"name":"Audio"}`, `{"slug":"#Audio"}`} {
		rec := doReq(h, "PATCH", "/api/v1/channels/notes", strings.NewReader(patch), nil)
		if rec.Code != 409 || !strings.Contains(rec.Body.String(), "audio") {
			t.Errorf("expected helpful conflict for %s, got %d %s", patch, rec.Code, rec.Body)
		}
	}
	patchChannel(t, h, "notes", `{"name":"  "}`, 400)
	patchChannel(t, h, "notes", `{"name":"Other","slug":"../other"}`, 400)
	patchChannel(t, h, "notes", `{"name":"_"}`, 409)
	patchChannel(t, h, "_", `{"name":"not-a-scratchpad"}`, 400)
	patchChannel(t, h, before.ID, `{"slug":"different"}`, 400)
	if ch, err := d.GetChannel(ctx, "_"); err != nil || ch.ID != before.ID || ch.Kind != "scratchpad" || ch.Name != before.Name {
		t.Fatalf("scratchpad changed: %+v, %v", ch, err)
	}
	if ch, err := d.GetChannel(ctx, "notes"); err != nil || ch.Name != "notes" {
		t.Fatalf("failed rename changed channel: %+v, %v", ch, err)
	}
	if seq, err := d.LatestSeq(ctx); err != nil || seq != 0 {
		t.Fatalf("rejected renames advanced event log: %d, %v", seq, err)
	}
	display := patchChannel(t, h, "notes", `{"name":"NOTES"}`, 200)
	if display.Name != "NOTES" || display.Slug != "notes" || display.OldSlug != "" {
		t.Fatalf("display-only rename = %+v", display)
	}
	patchChannel(t, h, "_", `{"default_ttl_sec":7200}`, 200)
}

func TestRenameChannelReconfirmMismatchedName(t *testing.T) {
	s, d := newTestServer(t)
	h := s.Handler()
	original := patchChannel(t, h, "notes", `{"name":"random-files","slug":" #NOTES "}`, 200)
	other := patchChannel(t, h, original.ID, `{"icon":"new"}`, 200)
	if other.Slug != "notes" || other.Name != "random-files" || other.OldSlug != "" {
		t.Fatalf("unrelated update changed identity: %+v", other)
	}
	fixed := patchChannel(t, h, "notes", `{"name":"random-files"}`, 200)
	if fixed.ID != original.ID || fixed.OldSlug != "notes" || fixed.Slug != "random-files" || fixed.Name != "random-files" {
		t.Fatalf("re-confirming name did not reconcile slug: %+v", fixed)
	}
	if stored, err := d.GetChannel(t.Context(), original.ID); err != nil || stored.Slug != fixed.Slug || stored.OldSlug != "" {
		t.Fatalf("stored channel: %+v, %v", stored, err)
	}
	explicit := patchChannel(t, h, original.ID, `{"slug":" #New_Slug "}`, 200)
	if explicit.Slug != "new_slug" || explicit.Name != "New_Slug" || explicit.OldSlug != fixed.Slug {
		t.Fatalf("slug-only rename: %+v", explicit)
	}
}

func TestRenameChannelRollsBackViewAndReferences(t *testing.T) {
	s, d := newTestServer(t)
	h := s.Handler()
	ctx := t.Context()
	item := uploadFileItem(t, h, "notes", "take.txt", []byte("take one"), "")
	att := item.Attachments[0]
	oldPath := s.store.ViewSymlinkPath("notes", att.BlobHash, "", att.Filename, item.CreatedAt)
	if _, _, err := d.CreateRoutingRule(ctx, db.CreateRoutingRuleInput{Name: "notes", MatchChannel: "notes", ActionChannelSlug: "notes"}, "me"); err != nil {
		t.Fatal(err)
	}
	seq, err := d.LatestSeq(ctx)
	if err != nil {
		t.Fatal(err)
	}
	sub := s.bus.Subscribe(nil, 2)
	defer s.bus.Unsubscribe(sub)
	check := func() {
		t.Helper()
		if ch, err := d.GetChannel(ctx, item.ChannelID); err != nil || ch.Name != "notes" || ch.Slug != "notes" {
			t.Fatalf("partial rename: %+v, %v", ch, err)
		}
		if rules, err := d.ListRoutingRules(ctx); err != nil || len(rules) != 1 || rules[0].MatchChannel != "notes" || rules[0].ActionChannelSlug != "notes" {
			t.Fatalf("partial rule update: %+v, %v", rules, err)
		}
		if latest, err := d.LatestSeq(ctx); err != nil || latest != seq || len(sub.C) != 0 {
			t.Fatalf("failed rename emitted event: %d, %v", latest, err)
		}
		if got, err := os.ReadFile(oldPath); err != nil || string(got) != "take one" {
			t.Fatalf("lost original view: %q, %v", got, err)
		}
	}

	dest := filepath.Join(s.store.ViewsDir, "occupied")
	if err := os.Mkdir(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	keep := filepath.Join(dest, "keep.txt")
	if err := os.WriteFile(keep, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	patchChannel(t, h, "notes", `{"name":"occupied"}`, 409)
	if got, err := os.ReadFile(keep); err != nil || string(got) != "keep" {
		t.Fatalf("overwrote existing contents: %q, %v", got, err)
	}
	check()

	// Force SQLite commit to fail after the filesystem rename succeeds.
	interrupted, cancel := context.WithCancel(ctx)
	defer cancel()
	name := "interrupted"
	_, _, err = d.UpdateChannel(interrupted, item.ChannelID, db.UpdateChannelInput{
		Name: &name,
		RenameViews: func(from, to string, files db.ChannelViewFiles) (func() error, error) {
			undo, err := s.renameChannelViews(from, to, files)
			cancel()
			return undo, err
		},
	}, "me")
	if err == nil {
		t.Fatal("cancelled transaction committed")
	}
	if _, err := os.Lstat(filepath.Join(s.store.ViewsDir, name)); !os.IsNotExist(err) {
		t.Fatalf("uncommitted view remains: %v", err)
	}
	check()
}
