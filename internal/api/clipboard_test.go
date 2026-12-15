package api

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/user1303836/wzyrm/internal/model"
)

func takeClipboardEvent(t *testing.T, events <-chan model.Event, kind string) model.Event {
	t.Helper()
	select {
	case ev := <-events:
		if ev.Type != kind {
			t.Fatalf("got %s, want %s", ev.Type, kind)
		}
		return ev
	default:
		t.Fatal("missing event", kind)
		return model.Event{}
	}
}

func TestClipboardHandoffOnlyOnExplicitShare(t *testing.T) {
	s, d := newTestServer(t)
	h := s.Handler()
	ctx := t.Context()
	token, session, err := d.CreatePairingSession(ctx, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = d.RequestPairing(ctx, token, "Galaxy S25", "android", "Android 15"); err != nil {
		t.Fatal(err)
	}
	_, device, err := d.ApprovePairingSession(ctx, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, _, secret, err := d.ClaimPairingSession(ctx, session.ID, token)
	if err != nil {
		t.Fatal(err)
	}
	headers := map[string]string{"Authorization": "Bearer " + secret, "X-Wzyrm-Client": "phone-tab"}
	boot := doReq(h, "GET", "/api/v1/bootstrap", nil, headers)
	if boot.Code != 200 || !strings.Contains(boot.Body.String(), device.ID) || !strings.Contains(boot.Body.String(), "Galaxy S25") {
		t.Fatal("missing paired identity", boot.Code)
	}
	sub := s.bus.Subscribe(nil, 16)
	defer s.bus.Unsubscribe(sub)
	for _, tc := range []struct {
		body string
		flag any
		kind string
	}{
		{"a regular note", false, ""}, {"string isn't opt-in", "true", ""},
		{"https://example.org/listen", true, "link"}, {strings.Repeat("café ", 50), true, "text"},
	} {
		raw, _ := json.Marshal(map[string]any{"body": tc.body, "metadata": map[string]any{"send_to_clipboard": tc.flag}, "source_device": "fake"})
		rec := doReq(h, "POST", "/api/v1/channels/general/items", bytes.NewReader(raw), headers)
		if rec.Code != 201 {
			t.Fatal(rec.Code, rec.Body.String())
		}
		created := takeClipboardEvent(t, sub.C, "item.created")
		it := created.Payload.(*model.Item)
		if it.SourceDevice != device.Name || it.ActorID != "device:"+device.ID || created.ClientID != "phone-tab" || it.Metadata["send_to_clipboard"] != tc.flag {
			t.Fatal("identity or metadata mismatch", it)
		}
		if tc.kind == "" {
			select {
			case e := <-sub.C:
				t.Fatal("unexpected handoff", e)
			default:
			}
			continue
		}
		event := takeClipboardEvent(t, sub.C, "clipboard.handoff")
		p := event.Payload.(clipboardHandoff)
		if event.Seq != 0 || p.ItemID != it.ID || p.SourceDevice != device.Name || p.Kind != tc.kind || !p.Trusted || len([]rune(p.Preview)) > 120 || !strings.HasPrefix(tc.body, p.Preview) {
			t.Fatal(event, p)
		}
	}
	events, err := d.ListEventsSince(ctx, 0, "", 500)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range events {
		if e.Type == "clipboard.handoff" {
			t.Fatal("handoff was replayable")
		}
	}
	if _, err = d.RenameDevice(ctx, device.ID, "Renamed phone"); err != nil {
		t.Fatal(err)
	}
	own := doReq(h, "GET", "/api/v1/items?lens=recent&device=Other", nil, headers)
	var ownItems []model.Item
	if own.Code != 200 || json.Unmarshal(own.Body.Bytes(), &ownItems) != nil || len(ownItems) != 0 {
		t.Fatal("renamed device saw its own captures", own.Code, own.Body.String())
	}
	if _, err = d.RevokeDevice(ctx, device.ID); err != nil {
		t.Fatal(err)
	}
	if rec := doReq(h, "POST", "/api/v1/items/missing/clipboard", strings.NewReader("{}"), headers); rec.Code != 401 {
		t.Fatal(rec.Code)
	}
}

func TestClipboardSingleFileAndSourceTrust(t *testing.T) {
	s, d := newTestServer(t)
	h := s.Handler()
	sub := s.bus.Subscribe(nil, 16)
	defer s.bus.Unsubscribe(sub)
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	_ = w.WriteField("metadata", `{"send_to_clipboard":true}`)
	_ = w.WriteField("source_device", "Kitchen Mac")
	_ = w.WriteField("body", "private text")
	for _, name := range []string{"graph.png", "private.wav", "track.wav"} {
		part, _ := w.CreateFormFile("files", name)
		_, _ = part.Write([]byte(name))
	}
	w.Close()
	res := doReq(h, "POST", "/api/v1/channels/general/items", &body, map[string]string{"Content-Type": w.FormDataContentType()})
	if res.Code != 201 {
		t.Fatal(res.Code, res.Body.String())
	}
	created := takeClipboardEvent(t, sub.C, "item.created")
	item := created.Payload.(*model.Item)
	multi := takeClipboardEvent(t, sub.C, "clipboard.handoff").Payload.(clipboardHandoff)
	if len(multi.AttachmentIDs) != 3 || multi.Kind != "file" || !multi.Trusted || multi.AttachmentID != "" || strings.Contains(multi.Preview, "private") {
		t.Fatal(multi)
	}
	var id, other string
	for _, file := range item.Attachments {
		if file.Filename == "graph.png" {
			id = file.ID
		}
		if file.Filename == "track.wav" {
			other = file.ID
		}
	}
	url := "/api/v1/items/" + item.ID + "/clipboard"
	send := func(id string, headers map[string]string) int {
		raw, _ := json.Marshal(map[string]string{"attachment_id": id, "source_device": "Other desktop"})
		return doReq(h, "POST", url, bytes.NewReader(raw), headers).Code
	}
	if send("missing", nil) != 400 || send(id, nil) != http.StatusAccepted {
		t.Fatal("unexpected clipboard status")
	}
	event := takeClipboardEvent(t, sub.C, "clipboard.handoff")
	p := event.Payload.(clipboardHandoff)
	if p.SourceDevice != "Other desktop" || p.Kind != "image" || p.AttachmentID != id || len(p.AttachmentIDs) != 1 || p.AttachmentIDs[0] != id || p.Preview != "graph.png" || event.ItemID != item.ID {
		t.Fatal(p)
	}
	for _, invalid := range []string{
		`{"attachment_ids":[]}`, `{"attachment_ids":["` + id + `", "missing"]}`,
		`{"attachment_id":"` + id + `", "attachment_ids":["` + other + `"]}`,
	} {
		rec := doReq(h, "POST", url, strings.NewReader(invalid), map[string]string{"X-Device-Name": "Office"})
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("invalid selection got %d", rec.Code)
		}
	}
	if send(id, map[string]string{"X-Forwarded-For": "10.0.0.5"}) != http.StatusUnauthorized {
		t.Fatal("unpaired proxied request treated as local owner")
	}
	batch, _ := json.Marshal(map[string]any{"source_device": "Office", "attachment_ids": []string{id, other}})
	if rec := doReq(h, "POST", url, bytes.NewReader(batch), nil); rec.Code != http.StatusAccepted {
		t.Fatal(rec.Code, rec.Body.String())
	}
	subset := takeClipboardEvent(t, sub.C, "clipboard.handoff").Payload.(clipboardHandoff)
	if len(subset.AttachmentIDs) != 2 || subset.AttachmentID != "" ||
		!slices.Contains(subset.AttachmentIDs, id) || !slices.Contains(subset.AttachmentIDs, other) {
		t.Fatal(subset)
	}
	if latest, err := d.LatestSeq(t.Context()); err != nil || latest != created.Seq {
		t.Fatal("resend created a duplicate", latest, err)
	}
	raw, _, err := d.CreateAPIToken(t.Context(), "sender", []string{"channels:read", "items:write:general"}, "agent")
	if err != nil {
		t.Fatal(err)
	}
	headers := map[string]string{"Authorization": "Bearer " + raw}
	if send(id, headers) != 403 {
		t.Fatal("unpaired API token could send directly")
	}
	rec := doReq(h, "POST", "/api/v1/channels/general/items", strings.NewReader(`{"body":"untrusted","source_device":"Galaxy S25","metadata":{"send_to_clipboard":true}}`), headers)
	if rec.Code != 201 {
		t.Fatal(rec.Code)
	}
	takeClipboardEvent(t, sub.C, "item.created")
	if takeClipboardEvent(t, sub.C, "clipboard.handoff").Payload.(clipboardHandoff).Trusted {
		t.Fatal("unpaired token spoofed a trusted clipboard request")
	}
}

func TestRecentFromOtherDevicesFiltersBeforeLimit(t *testing.T) {
	s, _ := newTestServer(t)
	h := s.Handler()
	for _, name := range []string{"Galaxy S25", "Studio", "", " studio ", "STUDIO"} {
		raw, err := json.Marshal(map[string]string{"source_device": name, "body": "note"})
		if err != nil {
			t.Fatal(err)
		}
		rec := doReq(h, "POST", "/api/v1/channels/general/items", bytes.NewReader(raw), nil)
		if rec.Code != http.StatusCreated {
			t.Fatal(rec.Code, rec.Body.String())
		}
	}
	res := doReq(h, "GET", "/api/v1/items?lens=recent&limit=1", nil, map[string]string{"X-Device-Name": "Studio"})
	var items []model.Item
	if res.Code != http.StatusOK || json.Unmarshal(res.Body.Bytes(), &items) != nil || len(items) != 1 || items[0].SourceDevice != "Galaxy S25" {
		t.Fatal(res.Code, res.Body.String())
	}
}
