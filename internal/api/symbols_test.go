package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/user1303836/wzyrm/internal/model"
)

func decodeCategoriesEventPayload(t *testing.T, ev model.Event) []model.Category {
	t.Helper()
	raw, err := json.Marshal(ev.Payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	var cats []model.Category
	if err := json.Unmarshal(raw, &cats); err != nil {
		t.Fatalf("unmarshal categories payload %s: %v", raw, err)
	}
	return cats
}

func decodeChannelEventPayload(t *testing.T, ev model.Event) (model.Channel, map[string]any) {
	t.Helper()
	raw, err := json.Marshal(ev.Payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	var ch model.Channel
	if err := json.Unmarshal(raw, &ch); err != nil {
		t.Fatalf("unmarshal channel payload %s: %v", raw, err)
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		t.Fatalf("unmarshal channel map: %v", err)
	}
	return ch, obj
}

func TestCategorySymbolAndTintAPIAndWebSocket(t *testing.T) {
	s, _ := newTestServer(t)
	h := s.Handler()
	readEvent := eventReader(t, s, "")

	headers := map[string]string{"X-Wzyrm-Client": "tab-cat"}

	// Create category with trimmed icon & tint.
	rec := doReq(h, http.MethodPost, "/api/v1/categories", strings.NewReader(`{"name":"Studio","position":1,"icon":"  bookshelf  ","tint":"amber"}`), headers)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /categories: %d %s", rec.Code, rec.Body.String())
	}
	var created model.Category
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.Name != "Studio" || created.Icon != "bookshelf" || created.Tint != "amber" {
		t.Fatalf("unexpected created category: %+v", created)
	}
	ev := readEvent()
	if ev.Type != "categories.updated" || ev.ClientID != "tab-cat" {
		t.Fatalf("unexpected WS event after create: %+v", ev)
	}
	evCats := decodeCategoriesEventPayload(t, ev)
	if len(evCats) != 1 || evCats[0].ID != created.ID || evCats[0].Icon != "bookshelf" || evCats[0].Tint != "amber" {
		t.Fatalf("unexpected WS categories payload: %+v", evCats)
	}

	// PATCH {"icon":""} clears ONLY icon, keeps tint.
	rec = doReq(h, http.MethodPatch, "/api/v1/categories/"+created.ID, strings.NewReader(`{"icon":""}`), headers)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH clear icon: %d %s", rec.Code, rec.Body.String())
	}
	var rawObj map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &rawObj); err != nil {
		t.Fatal(err)
	}
	if _, hasIcon := rawObj["icon"]; hasIcon {
		t.Fatalf("expected omitted empty category icon, got %s", rec.Body.String())
	}
	if rawObj["tint"] != "amber" {
		t.Fatalf("expected preserved tint=amber, got %s", rec.Body.String())
	}
	ev = readEvent()
	if ev.Type != "categories.updated" {
		t.Fatalf("expected categories.updated, got %+v", ev)
	}
	evCats = decodeCategoriesEventPayload(t, ev)
	if len(evCats) != 1 || evCats[0].Icon != "" || evCats[0].Tint != "amber" {
		t.Fatalf("unexpected WS payload after clearing icon: %+v", evCats)
	}

	// PATCH {"icon":"  folder  "} sets icon while keeping tint.
	rec = doReq(h, http.MethodPatch, "/api/v1/categories/"+created.ID, strings.NewReader(`{"icon":"  folder  "}`), headers)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH set icon: %d %s", rec.Code, rec.Body.String())
	}
	_ = readEvent()

	// PATCH {"tint":""} clears ONLY tint, keeps icon.
	rec = doReq(h, http.MethodPatch, "/api/v1/categories/"+created.ID, strings.NewReader(`{"tint":""}`), headers)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH clear tint: %d %s", rec.Code, rec.Body.String())
	}
	rawObj = nil
	if err := json.Unmarshal(rec.Body.Bytes(), &rawObj); err != nil {
		t.Fatal(err)
	}
	if rawObj["icon"] != "folder" {
		t.Fatalf("expected preserved icon=folder, got %s", rec.Body.String())
	}
	if _, hasTint := rawObj["tint"]; hasTint {
		t.Fatalf("expected omitted empty category tint, got %s", rec.Body.String())
	}
	ev = readEvent()
	evCats = decodeCategoriesEventPayload(t, ev)
	if ev.Type != "categories.updated" || len(evCats) != 1 || evCats[0].Icon != "folder" || evCats[0].Tint != "" {
		t.Fatalf("unexpected WS payload after clearing tint: %+v %+v", ev, evCats)
	}

	// Verify GET /categories and GET /bootstrap agree.
	bootRec := doReq(h, http.MethodGet, "/api/v1/bootstrap", nil, nil)
	if bootRec.Code != http.StatusOK {
		t.Fatalf("GET /bootstrap: %d", bootRec.Code)
	}
	var boot struct {
		Categories []model.Category `json:"categories"`
	}
	if err := json.Unmarshal(bootRec.Body.Bytes(), &boot); err != nil {
		t.Fatal(err)
	}
	if len(boot.Categories) != 1 || boot.Categories[0].Icon != "folder" || boot.Categories[0].Tint != "" {
		t.Fatalf("bootstrap categories = %+v", boot.Categories)
	}

	// Reject invalid tint & icon on POST and PATCH.
	longIcon := strings.Repeat("x", 65)
	for _, body := range []string{
		`{"name":"BadTint","tint":"magenta"}`,
		`{"name":"BadTintCase","tint":"AMBER"}`,
		`{"name":"BadTintSpace","tint":" "}`,
		`{"name":"BadIconCtrl","icon":"bad\nicon"}`,
		`{"name":"BadIconLen","icon":"` + longIcon + `"}`,
	} {
		rec = doReq(h, http.MethodPost, "/api/v1/categories", strings.NewReader(body), nil)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("POST /categories %s: got %d, want 400", body, rec.Code)
		}
	}
	for _, body := range []string{
		`{"tint":"blue"}`,
		`{"tint":"ROSE"}`,
		`{"icon":"tab\ticon"}`,
		`{"icon":"` + longIcon + `"}`,
	} {
		rec = doReq(h, http.MethodPatch, "/api/v1/categories/"+created.ID, strings.NewReader(body), nil)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("PATCH /categories %s: got %d, want 400", body, rec.Code)
		}
	}

	// Missing category returns 404 even on empty patch.
	rec = doReq(h, http.MethodPatch, "/api/v1/categories/nonexistent", strings.NewReader(`{}`), nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("PATCH nonexistent category: %d, want 404", rec.Code)
	}

	// Delete category broadcasts categories.updated with empty list.
	rec = doReq(h, http.MethodDelete, "/api/v1/categories/"+created.ID, nil, headers)
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE /categories: %d %s", rec.Code, rec.Body.String())
	}
	ev = readEvent()
	if ev.Type != "categories.updated" || ev.ClientID != "tab-cat" {
		t.Fatalf("unexpected WS event after delete: %+v", ev)
	}
	evCats = decodeCategoriesEventPayload(t, ev)
	if len(evCats) != 0 {
		t.Fatalf("expected empty categories payload after delete, got %+v", evCats)
	}
}

func TestChannelSymbolAndTintAPIAndWebSocket(t *testing.T) {
	s, _ := newTestServer(t)
	h := s.Handler()
	readEvent := eventReader(t, s, "")

	headers := map[string]string{"X-Wzyrm-Client": "tab-ch"}

	// Create channel with no icon/tint -> icon defaults to "" (NOT "#"), tint omitted.
	rec := doReq(h, http.MethodPost, "/api/v1/channels", strings.NewReader(`{"name":"Field Notes"}`), headers)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /channels default: %d %s", rec.Code, rec.Body.String())
	}
	var defaultMap map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &defaultMap); err != nil {
		t.Fatal(err)
	}
	if defaultMap["icon"] != "" {
		t.Fatalf("expected default icon \"\", got %#v (%s)", defaultMap["icon"], rec.Body.String())
	}
	if _, hasTint := defaultMap["tint"]; hasTint {
		t.Fatalf("expected omitted empty channel tint, got %s", rec.Body.String())
	}
	ev := readEvent()
	if ev.Type != "channel.created" || ev.Seq <= 0 || ev.ClientID != "tab-ch" {
		t.Fatalf("unexpected WS event for default channel: %+v", ev)
	}

	// Create channel with trimmed icon & tint.
	rec = doReq(h, http.MethodPost, "/api/v1/channels", strings.NewReader(`{"name":"Synth Lab","icon":"  waveform  ","tint":"teal"}`), headers)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /channels styled: %d %s", rec.Code, rec.Body.String())
	}
	var styled model.Channel
	if err := json.Unmarshal(rec.Body.Bytes(), &styled); err != nil {
		t.Fatal(err)
	}
	if styled.Icon != "waveform" || styled.Tint != "teal" {
		t.Fatalf("unexpected styled channel: %+v", styled)
	}
	ev = readEvent()
	evCh, _ := decodeChannelEventPayload(t, ev)
	if ev.Type != "channel.created" || ev.Seq <= 0 || evCh.Icon != "waveform" || evCh.Tint != "teal" {
		t.Fatalf("unexpected WS channel.created: %+v %+v", ev, evCh)
	}

	// PATCH {"icon":""} clears ONLY icon, preserves tint="teal".
	rec = doReq(h, http.MethodPatch, "/api/v1/channels/"+styled.ID, strings.NewReader(`{"icon":""}`), headers)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH clear channel icon: %d %s", rec.Code, rec.Body.String())
	}
	var chObj map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &chObj); err != nil {
		t.Fatal(err)
	}
	if chObj["icon"] != "" || chObj["tint"] != "teal" {
		t.Fatalf("expected icon=\"\" and tint=\"teal\", got %s", rec.Body.String())
	}
	ev = readEvent()
	evCh, evMap := decodeChannelEventPayload(t, ev)
	if ev.Type != "channel.updated" || ev.Seq <= 0 || ev.ClientID != "tab-ch" || evCh.Icon != "" || evCh.Tint != "teal" || evMap["icon"] != "" {
		t.Fatalf("unexpected WS channel.updated after clear icon: %+v %+v", ev, evCh)
	}

	// PATCH {"icon":"  compass  "} then {"tint":""} clears ONLY tint, preserves icon="compass".
	rec = doReq(h, http.MethodPatch, "/api/v1/channels/"+styled.ID, strings.NewReader(`{"icon":"  compass  "}`), headers)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH set channel icon: %d %s", rec.Code, rec.Body.String())
	}
	_ = readEvent()

	rec = doReq(h, http.MethodPatch, "/api/v1/channels/"+styled.ID, strings.NewReader(`{"tint":""}`), headers)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH clear channel tint: %d %s", rec.Code, rec.Body.String())
	}
	chObj = nil
	if err := json.Unmarshal(rec.Body.Bytes(), &chObj); err != nil {
		t.Fatal(err)
	}
	if chObj["icon"] != "compass" {
		t.Fatalf("expected preserved icon=compass, got %s", rec.Body.String())
	}
	if _, hasTint := chObj["tint"]; hasTint {
		t.Fatalf("expected omitted tint after clearing, got %s", rec.Body.String())
	}
	ev = readEvent()
	evCh, evMap = decodeChannelEventPayload(t, ev)
	if ev.Type != "channel.updated" || evCh.Icon != "compass" || evCh.Tint != "" {
		t.Fatalf("unexpected WS channel.updated after clear tint: %+v %+v", ev, evCh)
	}
	if _, hasTint := evMap["tint"]; hasTint {
		t.Fatalf("expected omitted tint in WS payload, got %+v", evMap)
	}

	// Verify GET /channels/{id} and GET /bootstrap agree.
	getRec := doReq(h, http.MethodGet, "/api/v1/channels/"+styled.ID, nil, nil)
	if getRec.Code != http.StatusOK {
		t.Fatalf("GET /channels/{id}: %d", getRec.Code)
	}
	var fetched model.Channel
	if err := json.Unmarshal(getRec.Body.Bytes(), &fetched); err != nil {
		t.Fatal(err)
	}
	if fetched.Icon != "compass" || fetched.Tint != "" {
		t.Fatalf("GET /channels/{id} = %+v", fetched)
	}

	// Reject invalid tint & icon on POST and PATCH.
	longIcon := strings.Repeat("z", 65)
	for _, body := range []string{
		`{"name":"Bad1","tint":"orange"}`,
		`{"name":"Bad2","tint":"SKY"}`,
		`{"name":"Bad3","tint":" "}`,
		`{"name":"Bad4","icon":"bad\nicon"}`,
		`{"name":"Bad5","icon":"` + longIcon + `"}`,
	} {
		rec = doReq(h, http.MethodPost, "/api/v1/channels", strings.NewReader(body), nil)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("POST /channels %s: got %d, want 400", body, rec.Code)
		}
	}
	for _, body := range []string{
		`{"tint":"chartreuse"}`,
		`{"tint":"SAGE"}`,
		`{"icon":"null\x00byte"}`,
		`{"icon":"` + longIcon + `"}`,
	} {
		rec = doReq(h, http.MethodPatch, "/api/v1/channels/"+styled.ID, strings.NewReader(body), nil)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("PATCH /channels %s: got %d, want 400", body, rec.Code)
		}
	}

	// Channel merge endpoint supports optional tint & preserves/inherits cleanly.
	rec = doReq(h, http.MethodPatch, "/api/v1/channels/"+styled.ID, strings.NewReader(`{"tint":"sky"}`), headers)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH restore sky tint: %d", rec.Code)
	}
	_ = readEvent()

	defaultID, _ := defaultMap["id"].(string)
	badMerge := `{"source_channel_ids":["` + styled.ID + `","` + defaultID + `"],"name":"Combined","tint":"nope"}`
	rec = doReq(h, http.MethodPost, "/api/v1/channels/merge", strings.NewReader(badMerge), nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("POST /channels/merge invalid tint: %d %s", rec.Code, rec.Body.String())
	}

	mergeBody := `{"source_channel_ids":["` + styled.ID + `","` + defaultID + `"],"name":"Combined","tint":"rose"}`
	rec = doReq(h, http.MethodPost, "/api/v1/channels/merge", strings.NewReader(mergeBody), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /channels/merge: %d %s", rec.Code, rec.Body.String())
	}
	var merged model.MergeChannelsResult
	if err := json.Unmarshal(rec.Body.Bytes(), &merged); err != nil {
		t.Fatal(err)
	}
	if merged.TargetChannel.Icon != "compass" || merged.TargetChannel.Tint != "rose" {
		t.Fatalf("merged target channel = %+v", merged.TargetChannel)
	}
}
