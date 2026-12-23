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
	"time"

	"github.com/user1303836/wzyrm/internal/model"
	"github.com/user1303836/wzyrm/internal/themes"
)

func TestThemesTransportEscapedJSONMultipartAndETagCORS(t *testing.T) {
	srv, _ := newTestServer(t)
	h := srv.Handler()

	// 1. Quote-heavy CSS < 512 KiB whose JSON-escaped body exceeds the old 576 KiB envelope must succeed.
	quoteComment := "/* " + strings.Repeat(`"`, 300000) + " */\n:root { --accent: #205ea6; }\n"
	if len(quoteComment) >= themes.MaxCSSBytes {
		t.Fatalf("test fixture too large: %d", len(quoteComment))
	}
	jsonPayload, err := json.Marshal(map[string]any{
		"id":  "escaped-quotes",
		"css": quoteComment,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(jsonPayload) <= themes.MaxCSSBytes+65536 {
		t.Fatalf("expected JSON body > 576 KiB, got %d", len(jsonPayload))
	}
	saveRec := doReq(h, http.MethodPost, "/api/v1/themes", bytes.NewReader(jsonPayload), map[string]string{
		"Content-Type": "application/json",
	})
	if saveRec.Code != http.StatusCreated {
		t.Fatalf("escaped JSON theme save failed: %d %s", saveRec.Code, saveRec.Body.String())
	}
	var saved model.CustomTheme
	if err := json.Unmarshal(saveRec.Body.Bytes(), &saved); err != nil {
		t.Fatal(err)
	}
	if saved.Revision != themes.ContentRevision([]byte(quoteComment)) {
		t.Fatalf("unexpected revision: %+v", saved)
	}

	// 2. ETag + If-None-Match (exact, weak, list, wildcard, mismatch) + CORS headers.
	originHeaders := map[string]string{"Origin": "tauri://localhost"}
	cssRec := doReq(h, http.MethodGet, "/api/v1/themes/escaped-quotes.css", nil, originHeaders)
	if cssRec.Code != http.StatusOK {
		t.Fatalf("GET theme css: %d %s", cssRec.Code, cssRec.Body.String())
	}
	etag := cssRec.Header().Get("ETag")
	if etag != `"`+saved.Revision+`"` {
		t.Fatalf("ETag = %q, want %q", etag, `"`+saved.Revision+`"`)
	}
	if !strings.Contains(cssRec.Header().Get("Access-Control-Expose-Headers"), "ETag") {
		t.Fatalf("Access-Control-Expose-Headers missing ETag: %q", cssRec.Header().Get("Access-Control-Expose-Headers"))
	}
	if !strings.Contains(cssRec.Header().Get("Access-Control-Allow-Headers"), "If-None-Match") {
		t.Fatalf("Access-Control-Allow-Headers missing If-None-Match: %q", cssRec.Header().Get("Access-Control-Allow-Headers"))
	}

	for _, inm := range []string{etag, "W/" + etag, `"other", ` + etag, "*"} {
		rec := doReq(h, http.MethodGet, "/api/v1/themes/escaped-quotes.css", nil, map[string]string{
			"If-None-Match": inm,
		})
		if rec.Code != http.StatusNotModified || rec.Header().Get("ETag") != etag || rec.Body.Len() != 0 {
			t.Fatalf("If-None-Match %q: got %d etag=%q len=%d", inm, rec.Code, rec.Header().Get("ETag"), rec.Body.Len())
		}
	}
	missRec := doReq(h, http.MethodGet, "/api/v1/themes/escaped-quotes.css", nil, map[string]string{
		"If-None-Match": `"0000000000000000"`,
	})
	if missRec.Code != http.StatusOK || missRec.Body.Len() != len(quoteComment) {
		t.Fatalf("mismatched If-None-Match: got %d len=%d", missRec.Code, missRec.Body.Len())
	}

	// 3. Multipart upload works & enforces bounded cap.
	var mp bytes.Buffer
	mw := multipart.NewWriter(&mp)
	_ = mw.WriteField("replace", "false")
	fw, _ := mw.CreateFormFile("file", "warm-paper.css")
	_, _ = fw.Write([]byte("/* @wzyrm-theme\nname: Warm Paper\nappearance: light\nswatches: #f6f2e7, #275343\n*/\n:root { --accent: #275343; }\n"))
	_ = mw.Close()
	mpRec := doReq(h, http.MethodPost, "/api/v1/themes", &mp, map[string]string{
		"Content-Type": mw.FormDataContentType(),
	})
	if mpRec.Code != http.StatusCreated {
		t.Fatalf("multipart theme upload failed: %d %s", mpRec.Code, mpRec.Body.String())
	}

	// Oversized multipart body must return 413.
	var hugeMP bytes.Buffer
	hmw := multipart.NewWriter(&hugeMP)
	hfw, _ := hmw.CreateFormFile("file", "huge.css")
	_, _ = hfw.Write(bytes.Repeat([]byte("a"), themes.MaxCSSBytes+300*1024))
	_ = hmw.Close()
	hugeMPRec := doReq(h, http.MethodPost, "/api/v1/themes", &hugeMP, map[string]string{
		"Content-Type": hmw.FormDataContentType(),
	})
	if hugeMPRec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized multipart status = %d, want 413 (%s)", hugeMPRec.Code, hugeMPRec.Body.String())
	}
}

func TestThemesValidateEndpointAndConflicts(t *testing.T) {
	srv, _ := newTestServer(t)
	h := srv.Handler()

	// 1. Validate JSON (valid)
	valOK := doReq(h, http.MethodPost, "/api/v1/themes/validate",
		bytes.NewBufferString(`{"id":"paper","css":"/* @wzyrm-theme\nname: Paper\nappearance: light\nswatches: #fff, #111\n*/\n:root { --accent: #111; }\n"}`),
		map[string]string{"Content-Type": "application/json"})
	if valOK.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/themes/validate valid: %d %s", valOK.Code, valOK.Body.String())
	}
	var vr themes.ValidationResult
	if err := json.Unmarshal(valOK.Body.Bytes(), &vr); err != nil || !vr.Valid || vr.Slug != "paper" {
		t.Fatalf("unexpected validation result: %+v (%v)", vr, err)
	}

	// 2. Validate multipart (invalid escaped url + @IMPORT)
	var mp bytes.Buffer
	mw := multipart.NewWriter(&mp)
	fw, _ := mw.CreateFormFile("file", "bad.css")
	_, _ = fw.Write([]byte(`@IMPORT "https://evil.example/a.css"; :root { background: u\72l(https://evil.example/bg.png); }`))
	_ = mw.Close()
	valBad := doReq(h, http.MethodPost, "/api/v1/themes/validate", &mp, map[string]string{
		"Content-Type": mw.FormDataContentType(),
	})
	if valBad.Code != http.StatusOK {
		t.Fatalf("POST /api/v1/themes/validate invalid: %d %s", valBad.Code, valBad.Body.String())
	}
	var vrBad themes.ValidationResult
	if err := json.Unmarshal(valBad.Body.Bytes(), &vrBad); err != nil || vrBad.Valid || len(vrBad.Errors) < 2 {
		t.Fatalf("expected invalid result with >=2 errors, got %+v (%v)", vrBad, err)
	}

	// 3. POST /api/v1/themes rejects invalid CSS with 400 + structured diagnostics.
	saveBad := doReq(h, http.MethodPost, "/api/v1/themes",
		bytes.NewBufferString(`{"id":"evil","css":":root { background: u\\72l(https://evil.example/a.png); }"}`),
		map[string]string{"Content-Type": "application/json"})
	if saveBad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid CSS, got %d: %s", saveBad.Code, saveBad.Body.String())
	}
	var badResp struct {
		Error  string              `json:"error"`
		Errors []themes.Diagnostic `json:"errors"`
	}
	if err := json.Unmarshal(saveBad.Body.Bytes(), &badResp); err != nil || badResp.Error == "" || len(badResp.Errors) == 0 {
		t.Fatalf("expected structured diagnostics on 400: %s", saveBad.Body.String())
	}

	// 4. Replace=false and IfRevision conflict semantics -> 409 Conflict with existing metadata.
	v1Rec := doReq(h, http.MethodPost, "/api/v1/themes",
		bytes.NewBufferString(`{"id":"slate","css":":root { --accent: #111111; }","replace":false}`),
		map[string]string{"Content-Type": "application/json"})
	if v1Rec.Code != http.StatusCreated {
		t.Fatalf("initial save with replace=false: %d %s", v1Rec.Code, v1Rec.Body.String())
	}
	var v1 model.CustomTheme
	_ = json.Unmarshal(v1Rec.Body.Bytes(), &v1)

	dupRec := doReq(h, http.MethodPost, "/api/v1/themes",
		bytes.NewBufferString(`{"id":"slate","css":":root { --accent: #222222; }","replace":false}`),
		map[string]string{"Content-Type": "application/json"})
	if dupRec.Code != http.StatusConflict {
		t.Fatalf("duplicate with replace=false status = %d, want 409 (%s)", dupRec.Code, dupRec.Body.String())
	}
	var conflictBody struct {
		Error    string             `json:"error"`
		Reason   string             `json:"reason"`
		Existing *model.CustomTheme `json:"existing"`
	}
	if err := json.Unmarshal(dupRec.Body.Bytes(), &conflictBody); err != nil || conflictBody.Existing == nil || conflictBody.Existing.Revision != v1.Revision {
		t.Fatalf("expected 409 existing metadata, got %s", dupRec.Body.String())
	}

	wrongRev := doReq(h, http.MethodPost, "/api/v1/themes",
		bytes.NewBufferString(`{"id":"slate","css":":root { --accent: #222222; }","if_revision":"0000000000000000"}`),
		map[string]string{"Content-Type": "application/json"})
	if wrongRev.Code != http.StatusConflict {
		t.Fatalf("wrong if_revision status = %d, want 409 (%s)", wrongRev.Code, wrongRev.Body.String())
	}

	okRev := doReq(h, http.MethodPost, "/api/v1/themes",
		bytes.NewBufferString(`{"id":"slate","css":":root { --accent: #222222; }","if_revision":"`+v1.Revision+`"}`),
		map[string]string{"Content-Type": "application/json"})
	if okRev.Code != http.StatusCreated {
		t.Fatalf("matching if_revision status = %d, want 201 (%s)", okRev.Code, okRev.Body.String())
	}
}

func TestThemesScopesAndBootstrapError(t *testing.T) {
	srv, _ := newTestServer(t)
	h := srv.Handler()

	// Mint tokens with different scopes.
	tokChannelsWrite := createTokenForTest(t, h, "chan-writer", []string{"channels:read", "channels:write"})
	tokThemesWrite := createTokenForTest(t, h, "theme-writer", []string{"channels:read", "themes:write"})
	tokPrefsWrite := createTokenForTest(t, h, "prefs-writer", []string{"channels:read", "prefs:write"})
	tokReadOnly := createTokenForTest(t, h, "reader", []string{"channels:read"})

	authHdr := func(tok string) map[string]string {
		return map[string]string{"Authorization": "Bearer " + tok, "Content-Type": "application/json"}
	}
	validBody := `{"id":"scoped","css":":root { --accent: #205ea6; }"}`

	// Read-only token can validate, cannot save.
	if rec := doReq(h, http.MethodPost, "/api/v1/themes/validate", bytes.NewBufferString(validBody), authHdr(tokReadOnly)); rec.Code != http.StatusOK {
		t.Fatalf("channels:read validate = %d, want 200", rec.Code)
	}
	if rec := doReq(h, http.MethodPost, "/api/v1/themes", bytes.NewBufferString(validBody), authHdr(tokReadOnly)); rec.Code != http.StatusForbidden {
		t.Fatalf("channels:read save = %d, want 403", rec.Code)
	}

	// Ordinary channels:write token CANNOT save themes or change prefs.theme, CAN still update non-theme prefs.
	if rec := doReq(h, http.MethodPost, "/api/v1/themes", bytes.NewBufferString(validBody), authHdr(tokChannelsWrite)); rec.Code != http.StatusForbidden {
		t.Fatalf("channels:write save theme = %d, want 403", rec.Code)
	}
	if rec := doReq(h, http.MethodPut, "/api/v1/prefs", bytes.NewBufferString(`{"theme":"custom:scoped"}`), authHdr(tokChannelsWrite)); rec.Code != http.StatusForbidden {
		t.Fatalf("channels:write PUT prefs theme = %d, want 403", rec.Code)
	}
	if rec := doReq(h, http.MethodPut, "/api/v1/prefs", bytes.NewBufferString(`{"onboarding_complete":true}`), authHdr(tokChannelsWrite)); rec.Code != http.StatusOK {
		t.Fatalf("channels:write PUT non-theme prefs = %d, want 200", rec.Code)
	}

	// Dedicated themes:write token CAN save, apply prefs.theme, and delete; CANNOT edit unrelated prefs.
	if rec := doReq(h, http.MethodPost, "/api/v1/themes", bytes.NewBufferString(validBody), authHdr(tokThemesWrite)); rec.Code != http.StatusCreated {
		t.Fatalf("themes:write save = %d, want 201 (%s)", rec.Code, rec.Body.String())
	}
	if rec := doReq(h, http.MethodPut, "/api/v1/prefs", bytes.NewBufferString(`{"theme":"custom:scoped"}`), authHdr(tokThemesWrite)); rec.Code != http.StatusOK {
		t.Fatalf("themes:write PUT prefs theme = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}
	if rec := doReq(h, http.MethodPut, "/api/v1/prefs", bytes.NewBufferString(`{"onboarding_complete":false}`), authHdr(tokThemesWrite)); rec.Code != http.StatusForbidden {
		t.Fatalf("themes:write PUT non-theme prefs = %d, want 403", rec.Code)
	}
	if rec := doReq(h, http.MethodDelete, "/api/v1/themes/scoped", nil, authHdr(tokThemesWrite)); rec.Code != http.StatusOK {
		t.Fatalf("themes:write delete = %d, want 200 (%s)", rec.Code, rec.Body.String())
	}

	// Backwards-compatible prefs:write token still works for themes and prefs.
	if rec := doReq(h, http.MethodPost, "/api/v1/themes", bytes.NewBufferString(validBody), authHdr(tokPrefsWrite)); rec.Code != http.StatusCreated {
		t.Fatalf("prefs:write save = %d, want 201 (%s)", rec.Code, rec.Body.String())
	}
	if rec := doReq(h, http.MethodDelete, "/api/v1/themes/scoped", nil, authHdr(tokPrefsWrite)); rec.Code != http.StatusOK {
		t.Fatalf("prefs:write delete = %d, want 200", rec.Code)
	}

	// Bootstrap must NOT return custom_themes: [] when themes.List() fails!
	// Replace themes dir with a regular file to trigger ENOTDIR read failure.
	themesPath := srv.cfg.ThemesDir()
	_ = os.RemoveAll(themesPath)
	if err := os.WriteFile(themesPath, []byte("not-a-directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	bootRec := doReq(h, http.MethodGet, "/api/v1/bootstrap", nil, nil)
	if bootRec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/bootstrap = %d: %s", bootRec.Code, bootRec.Body.String())
	}
	var rawBoot map[string]any
	if err := json.Unmarshal(bootRec.Body.Bytes(), &rawBoot); err != nil {
		t.Fatal(err)
	}
	if _, hasKey := rawBoot["custom_themes"]; hasKey {
		t.Fatalf("bootstrap must omit custom_themes on themes.List() error, got %v", rawBoot["custom_themes"])
	}
	if errFlag, _ := rawBoot["custom_themes_error"].(bool); !errFlag {
		t.Fatalf("expected custom_themes_error=true on bootstrap read error, got %v", rawBoot["custom_themes_error"])
	}
}

func TestServerThemeWatcherPublishesAndSuppressesAPIDuplicates(t *testing.T) {
	srv, _ := newTestServer(t)
	h := srv.Handler()

	ctx, cancel := context.WithCancel(t.Context())
	defer func() {
		cancel()
		srv.WaitThemeWatcher()
	}()
	srv.StartThemeWatcherWithOptions(ctx, themes.WatcherOptions{
		PollInterval: 20 * time.Millisecond,
		Debounce:     40 * time.Millisecond,
	})

	sub := srv.bus.Subscribe(nil, 16)
	defer srv.bus.Unsubscribe(sub)

	// 1. Direct external file write triggers themes.updated from system:themes-watcher.
	if err := os.MkdirAll(srv.cfg.ThemesDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	extCSS := ":root { --accent: #275343; }\n"
	if err := os.WriteFile(filepath.Join(srv.cfg.ThemesDir(), "external.css"), []byte(extCSS), 0o644); err != nil {
		t.Fatal(err)
	}

	var gotEvent *model.Event
	deadline := time.After(2 * time.Second)
	for gotEvent == nil {
		select {
		case ev := <-sub.C:
			if ev.Type == "themes.updated" {
				e := ev
				gotEvent = &e
			}
		case <-deadline:
			t.Fatal("timed out waiting for watcher themes.updated event")
		}
	}
	if gotEvent.ActorID != "system:themes-watcher" {
		t.Fatalf("expected actor system:themes-watcher, got %q", gotEvent.ActorID)
	}

	// 2. API save emits exactly one themes.updated event (watcher suppresses duplicate).
	rec := doReq(h, http.MethodPost, "/api/v1/themes",
		bytes.NewBufferString(`{"id":"via-api","css":":root { --accent: #334455; }"}`),
		map[string]string{"Content-Type": "application/json"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("API save failed: %d %s", rec.Code, rec.Body.String())
	}

	apiEvents := 0
	watchDeadline := time.After(180 * time.Millisecond)
	for {
		select {
		case ev := <-sub.C:
			if ev.Type == "themes.updated" {
				apiEvents++
			}
		case <-watchDeadline:
			goto done
		}
	}
done:
	if apiEvents != 1 {
		t.Fatalf("expected exactly 1 themes.updated event for API save (no watcher duplicate), got %d", apiEvents)
	}
}
