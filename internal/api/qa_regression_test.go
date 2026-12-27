package api

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/user1303836/wzyrm/internal/model"
	"github.com/user1303836/wzyrm/internal/themes"
)

func createTokenForTest(t *testing.T, h http.Handler, name string, scopes []string) string {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"name": name, "scopes": scopes})
	rec := doReq(h, http.MethodPost, "/api/v1/tokens", bytes.NewReader(body), map[string]string{
		"Content-Type": "application/json",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create token %q: %d %s", name, rec.Code, rec.Body.String())
	}
	var out struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || out.Token == "" {
		t.Fatalf("decode token: %v %s", err, rec.Body.String())
	}
	return out.Token
}

func TestNoteEditRequiresExpectedBodyWhenProvided(t *testing.T) {
	srv, database := newTestServer(t)
	h := srv.Handler()
	headers := map[string]string{"Content-Type": "application/json"}
	created := doReq(h, http.MethodPost, "/api/v1/items", strings.NewReader(`{"channel_slug":"general","body":"original"}`), headers)
	var item model.Item
	if created.Code != http.StatusCreated || json.Unmarshal(created.Body.Bytes(), &item) != nil {
		t.Fatal(created.Code, created.Body.String())
	}
	patch := func(data string, status int) {
		t.Helper()
		rec := doReq(h, http.MethodPatch, "/api/v1/items/"+item.ID, strings.NewReader(data), headers)
		if rec.Code != status {
			t.Fatalf("PATCH %s got %d, want %d (%s)", data, rec.Code, status, rec.Body.String())
		}
	}
	patch(`{"body":"newer #kept","expected_body":"original"}`, http.StatusOK)
	patch(`{"body":"stale #lost","expected_body":"original","pinned":true}`, http.StatusConflict)
	patch(`{"body":"stale","expected_body":""}`, http.StatusConflict)
	patch(`{"expected_body":"newer #kept","pinned":true}`, http.StatusBadRequest)
	latest, err := database.GetItem(t.Context(), item.ID)
	if err != nil || latest.Body != "newer #kept" || latest.Pinned || len(latest.Tags) != 1 || latest.Tags[0].Name != "kept" {
		t.Fatalf("stale edit changed the post: %+v, %v", latest, err)
	}
	patch(`{"body":"unconditional"}`, http.StatusOK)
	patch(`{"body":"merged","expected_body":"unconditional"}`, http.StatusOK)
}

func TestShareTargetAndScopedTokenAuthorization(t *testing.T) {
	srv, _ := newTestServer(t)
	h := srv.Handler()

	readTok := createTokenForTest(t, h, "readonly", []string{"channels:read", "search:read", "attachments:read"})
	genTok := createTokenForTest(t, h, "gen-writer", []string{"channels:read", "items:write:general"})
	localTok := createTokenForTest(t, h, "local-writer", []string{"items:write:general", "storage:local"})

	// #3: Read-only token must be blocked from POST /share-target.
	makeShareForm := func(channel, text string) (*bytes.Buffer, string) {
		var buf bytes.Buffer
		w := multipart.NewWriter(&buf)
		_ = w.WriteField("channel", channel)
		_ = w.WriteField("text", text)
		_ = w.Close()
		return &buf, w.FormDataContentType()
	}

	b1, ct1 := makeShareForm("general", "unauthorized share")
	rec := doReq(h, http.MethodPost, "/share-target", b1, map[string]string{
		"Authorization": "Bearer " + readTok,
		"Content-Type":  ct1,
	})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("read-only /share-target status = %d, want 403 (%s)", rec.Code, rec.Body.String())
	}

	b2, ct2 := makeShareForm("general", "authorized share")
	rec = doReq(h, http.MethodPost, "/share-target", b2, map[string]string{
		"Authorization": "Bearer " + genTok,
		"Content-Type":  ct2,
	})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("scoped /share-target status = %d, want 303 (%s)", rec.Code, rec.Body.String())
	}

	// #4c: Channel-scoped token can perform chunked upload and attach to its own channel, not another channel.
	upRec := doReq(h, http.MethodPost, "/api/v1/uploads",
		bytes.NewBufferString(`{"filename":"hello.txt","mime_type":"text/plain","total_size":5}`),
		map[string]string{"Authorization": "Bearer " + genTok, "Content-Type": "application/json"})
	if upRec.Code != http.StatusCreated {
		t.Fatalf("channel-scoped create upload = %d, want 201 (%s)", upRec.Code, upRec.Body.String())
	}
	var sess model.UploadSession
	_ = json.Unmarshal(upRec.Body.Bytes(), &sess)

	chRec := doReq(h, http.MethodPatch, "/api/v1/uploads/"+sess.ID, bytes.NewBufferString("hello"), map[string]string{
		"Authorization":   "Bearer " + genTok,
		"X-Upload-Offset": "0",
	})
	if chRec.Code != http.StatusOK {
		t.Fatalf("channel-scoped upload chunk = %d, want 200 (%s)", chRec.Code, chRec.Body.String())
	}
	compRec := doReq(h, http.MethodPost, "/api/v1/uploads/"+sess.ID+"/complete", nil, map[string]string{
		"Authorization": "Bearer " + genTok,
	})
	if compRec.Code != http.StatusOK {
		t.Fatalf("channel-scoped upload complete = %d, want 200 (%s)", compRec.Code, compRec.Body.String())
	}

	// Read-only token still cannot create upload sessions.
	if roUp := doReq(h, http.MethodPost, "/api/v1/uploads",
		bytes.NewBufferString(`{"filename":"nope.txt","total_size":1}`),
		map[string]string{"Authorization": "Bearer " + readTok, "Content-Type": "application/json"}); roUp.Code != http.StatusForbidden {
		t.Fatalf("read-only upload create = %d, want 403", roUp.Code)
	}

	// Attach upload to #general -> 201
	itemBody, _ := json.Marshal(map[string]any{"body": "in general", "upload_ids": []string{sess.ID}})
	postGen := doReq(h, http.MethodPost, "/api/v1/channels/general/items", bytes.NewReader(itemBody), map[string]string{
		"Authorization": "Bearer " + genTok,
		"Content-Type":  "application/json",
	})
	if postGen.Code != http.StatusCreated {
		t.Fatalf("post to general = %d, want 201 (%s)", postGen.Code, postGen.Body.String())
	}
	var genItem model.Item
	_ = json.Unmarshal(postGen.Body.Bytes(), &genItem)

	// #4a: Moving item to #notes with items:write:general token must return 403.
	moveRec := doReq(h, http.MethodPatch, "/api/v1/items/"+genItem.ID,
		bytes.NewBufferString(`{"channel_slug":"notes"}`),
		map[string]string{"Authorization": "Bearer " + genTok, "Content-Type": "application/json"})
	if moveRec.Code != http.StatusForbidden {
		t.Fatalf("cross-channel move status = %d, want 403 (%s)", moveRec.Code, moveRec.Body.String())
	}

	// #4b: Host file read via local_paths/linked_paths blocked without storage:local scope.
	secretFile := filepath.Join(t.TempDir(), "host-secret.txt")
	_ = os.WriteFile(secretFile, []byte("secret"), 0o600)
	localPayload, _ := json.Marshal(map[string]any{"local_paths": []string{secretFile}})
	if rec := doReq(h, http.MethodPost, "/api/v1/channels/general/items", bytes.NewReader(localPayload), map[string]string{
		"Authorization": "Bearer " + genTok,
		"Content-Type":  "application/json",
	}); rec.Code != http.StatusForbidden {
		t.Fatalf("local_paths without storage:local = %d, want 403 (%s)", rec.Code, rec.Body.String())
	}
	linkedPayload, _ := json.Marshal(map[string]any{"linked_paths": []string{secretFile}})
	if rec := doReq(h, http.MethodPost, "/api/v1/channels/general/items", bytes.NewReader(linkedPayload), map[string]string{
		"Authorization": "Bearer " + genTok,
		"Content-Type":  "application/json",
	}); rec.Code != http.StatusForbidden {
		t.Fatalf("linked_paths without storage:local = %d, want 403 (%s)", rec.Code, rec.Body.String())
	}
	if rec := doReq(h, http.MethodPost, "/api/v1/channels/general/items", bytes.NewReader(localPayload), map[string]string{
		"Authorization": "Bearer " + localTok,
		"Content-Type":  "application/json",
	}); rec.Code != http.StatusCreated {
		t.Fatalf("local_paths with storage:local = %d, want 201 (%s)", rec.Code, rec.Body.String())
	}
}

func TestDNSRebindingHostCheck(t *testing.T) {
	srv, database := newTestServer(t)
	srv.cfg.Server.BaseURL = "https://stash.example.com"
	srv.SetTailscaleProbe(func(context.Context) model.TailscaleStatus {
		return model.TailscaleStatus{Connected: true, DNSName: "studio.tail99.ts.net"}
	})
	srv.resolver = func(*http.Request) (string, bool) { return "peer@example.com", true }
	h := srv.Handler()
	token, _, err := database.CreateAPIToken(t.Context(), "proxy", []string{"*"}, "")
	if err != nil {
		t.Fatal(err)
	}

	const loopback, tailnet = "127.0.0.1:55555", "100.64.1.9:55555"
	do := func(method, host, remote string, headers map[string]string) int {
		t.Helper()
		req := httptest.NewRequest(method, "/api/v1/items", strings.NewReader(`{"channel_slug":"general","body":"x"}`))
		req.Host, req.RemoteAddr = host, remote
		if method == http.MethodPost {
			req.Header.Set("Origin", "http://"+host)
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}

	for _, host := range []string{
		"rebind.example:7433", "rebind.example.:7433", "localhost.rebind.example:7433", "127.0.0.1.rebind.example:7433",
		"studio.tail99.ts.net.rebind.example", "studio.other.ts.net", "wzyrm.other.ts.net", "stash.example.com.evil.test", "",
	} {
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			for name, headers := range map[string]map[string]string{
				"direct":       nil,
				"forged login": {"Tailscale-User-Login": "forged"},
				"forwarded":    {"X-Forwarded-Host": "studio.tail99.ts.net"},
				"forged proxy": {"X-Forwarded-Host": "127.0.0.1:7433", "X-Forwarded-For": "127.0.0.1", "Tailscale-User-Login": "forged"},
			} {
				for _, remote := range []string{loopback, tailnet} {
					if code := do(method, host, remote, headers); code != http.StatusUnauthorized && code != http.StatusForbidden {
						t.Errorf("%s %s from %s with Host %q = %d, want 401 or 403", name, method, remote, host, code)
					}
				}
			}
		}
		if code := do(http.MethodGet, host, loopback, map[string]string{"Authorization": "Bearer " + token}); code != http.StatusOK {
			t.Errorf("token with Host %q = %d, want 200", host, code)
		}
	}

	for _, host := range []string{
		"localhost", "localhost.", "localhost:7433", "LOCALHOST:7433", "127.0.0.1", "127.0.0.1:7433",
		"[::1]", "[::1]:7433", "[fd7a:115c:a1e0::1]:443", "192.168.1.4:7433", "stash.example.com", "Stash.Example.com.:443",
		"studio.tail99.ts.net", "studio.tail99.ts.net.", "studio", "STUDIO.:443",
	} {
		if code := do(http.MethodGet, host, loopback, nil); code != http.StatusOK {
			t.Errorf("local GET with Host %q = %d, want 200", host, code)
		}
		if code := do(http.MethodGet, host, loopback, map[string]string{"Tailscale-User-Login": "peer@example.com"}); code != http.StatusOK {
			t.Errorf("Serve GET with Host %q = %d, want 200", host, code)
		}
	}
	for _, host := range []string{"100.64.1.1", "studio.tail99.ts.net", "studio"} {
		if code := do(http.MethodGet, host, tailnet, nil); code != http.StatusOK {
			t.Errorf("tailnet GET with Host %q = %d, want 200", host, code)
		}
	}

	for _, remote := range []string{loopback, tailnet} {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			r.RemoteAddr = remote
			h.ServeHTTP(w, r)
		}))
		defer ts.Close()
		headers := http.Header{"Origin": {"http://rebind.example:7433"}}
		checkEventsUpgrade(t, ts, "rebind.example:7433", headers, 401)
		headers.Set("Tailscale-User-Login", "peer@example.com")
		headers.Set("X-Forwarded-Host", "studio.tail99.ts.net")
		checkEventsUpgrade(t, ts, "rebind.example:7433", headers, 401)
		headers.Set("Origin", "https://studio.tail99.ts.net")
		checkEventsUpgrade(t, ts, "studio.tail99.ts.net", headers, 101)
	}
}

func TestCORSAllowlistAndWebSocketOriginCheck(t *testing.T) {
	srv, _ := newTestServer(t)
	h := srv.Handler()

	// Untrusted Origin on GET must not reflect ACAO/ACAC.
	evilGet := doReq(h, http.MethodGet, "/api/v1/items", nil, map[string]string{
		"Origin": "https://evil.example",
	})
	if acao := evilGet.Header().Get("Access-Control-Allow-Origin"); acao != "" {
		t.Fatalf("untrusted origin reflected ACAO: %q", acao)
	}
	if acac := evilGet.Header().Get("Access-Control-Allow-Credentials"); acac != "" {
		t.Fatalf("untrusted origin reflected ACAC: %q", acac)
	}

	// Untrusted Origin on OPTIONS or POST must be rejected 403 with no ACAO.
	for _, method := range []string{http.MethodOptions, http.MethodPost} {
		rec := doReq(h, method, "/api/v1/channels/_/items", bytes.NewBufferString(`{"body":"csrf"}`), map[string]string{
			"Origin":       "https://evil.example",
			"Content-Type": "application/json",
		})
		if rec.Code != http.StatusForbidden {
			t.Fatalf("untrusted %s status = %d, want 403", method, rec.Code)
		}
		if rec.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Fatalf("untrusted %s set ACAO", method)
		}
	}

	// Origin-less API GETs must still send Vary: Origin so immutable media
	// responses cached in no-cors mode cannot poison later CORS requests.
	noOrigin := doReq(h, http.MethodGet, "/api/v1/items", nil, nil)
	if !strings.Contains(strings.Join(noOrigin.Header().Values("Vary"), ","), "Origin") {
		t.Fatalf("origin-less API GET missing Vary: Origin (got %v)", noOrigin.Header().Values("Vary"))
	}

	// Trusted origins receive proper CORS headers.
	origins := []string{
		"tauri://localhost", "http://tauri.localhost", "https://tauri.localhost", "http://localhost:5173",
		"http://127.0.0.1:7433", "http://[::1]:5173", "chrome-extension://abcdefghijklmnop",
	}
	for _, origin := range origins {
		rec := doReq(h, http.MethodGet, "/api/v1/items", nil, map[string]string{"Origin": origin})
		if rec.Header().Get("Access-Control-Allow-Origin") != origin {
			t.Fatalf("trusted origin %q got ACAO=%q", origin, rec.Header().Get("Access-Control-Allow-Origin"))
		}
	}

	// WebSocket CSWSH check against live httptest server.
	ts := httptest.NewServer(h)
	defer ts.Close()
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/v1/events"

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	_, resp, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{"https://evil.example"}},
	})
	if err == nil {
		t.Fatalf("expected WS dial with untrusted Origin to fail")
	}
	if resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 on untrusted WS Origin, got resp=%v err=%v", resp, err)
	}

	for _, origin := range origins {
		checkEventsUpgrade(t, ts, "127.0.0.1:7433", http.Header{"Origin": {origin}}, 101)
	}
}

func TestShareDeletedItemBlockAndSecurityHeaders(t *testing.T) {
	srv, _ := newTestServer(t)
	h := srv.Handler()

	// Upload an SVG attachment.
	var mp bytes.Buffer
	mw := multipart.NewWriter(&mp)
	_ = mw.WriteField("body", "svg test")
	fw, _ := mw.CreateFormFile("files", "xss.svg")
	_, _ = fw.Write([]byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`))
	_ = mw.Close()

	postRec := doReq(h, http.MethodPost, "/api/v1/channels/general/items", &mp, map[string]string{
		"Content-Type": mw.FormDataContentType(),
	})
	if postRec.Code != http.StatusCreated {
		t.Fatalf("post svg: %d %s", postRec.Code, postRec.Body.String())
	}
	var item model.Item
	_ = json.Unmarshal(postRec.Body.Bytes(), &item)
	att := item.Attachments[0]

	// Direct attachment content must set nosniff, sandbox CSP, and attachment disposition for SVG.
	attRec := doReq(h, http.MethodGet, "/api/v1/attachments/"+att.ID+"/content", nil, nil)
	if attRec.Code != http.StatusOK {
		t.Fatalf("get attachment content: %d", attRec.Code)
	}
	if attRec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("missing nosniff on attachment content")
	}
	if !strings.Contains(attRec.Header().Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("missing sandbox CSP on attachment content: %q", attRec.Header().Get("Content-Security-Policy"))
	}
	if !strings.HasPrefix(attRec.Header().Get("Content-Disposition"), "attachment;") {
		t.Fatalf("expected attachment disposition for SVG, got %q", attRec.Header().Get("Content-Disposition"))
	}

	// Blob endpoint also sets nosniff.
	blobRec := doReq(h, http.MethodGet, "/api/v1/blobs/"+att.BlobHash, nil, nil)
	if blobRec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("missing nosniff on /api/v1/blobs/{hash}")
	}

	// Create public share for the item.
	shBody, _ := json.Marshal(map[string]any{"item_ids": []string{item.ID}, "title": "SVG Share"})
	shRec := doReq(h, http.MethodPost, "/api/v1/shares", bytes.NewReader(shBody), map[string]string{
		"Content-Type": "application/json",
	})
	if shRec.Code != http.StatusCreated {
		t.Fatalf("create share: %d %s", shRec.Code, shRec.Body.String())
	}
	var sh model.Share
	_ = json.Unmarshal(shRec.Body.Bytes(), &sh)

	pubAtt := doReq(h, http.MethodGet, "/s/"+sh.Token+"/a/"+att.ID, nil, nil)
	if pubAtt.Code != http.StatusOK {
		t.Fatalf("public share attachment: %d", pubAtt.Code)
	}
	if pubAtt.Header().Get("X-Content-Type-Options") != "nosniff" ||
		!strings.Contains(pubAtt.Header().Get("Content-Security-Policy"), "sandbox") ||
		!strings.HasPrefix(pubAtt.Header().Get("Content-Disposition"), "attachment;") {
		t.Fatalf("missing security headers on /s/{token}/a/{attID}: %v", pubAtt.Header())
	}

	// #6a: Soft-deleting shared item must immediately make /s/{token}/a/{attID} return 404.
	delRec := doReq(h, http.MethodDelete, "/api/v1/items/"+item.ID, nil, nil)
	if delRec.Code != http.StatusNoContent && delRec.Code != http.StatusOK {
		t.Fatalf("delete item: %d", delRec.Code)
	}
	afterDel := doReq(h, http.MethodGet, "/s/"+sh.Token+"/a/"+att.ID, nil, nil)
	if afterDel.Code != http.StatusNotFound {
		t.Fatalf("expected 404 on deleted shared item attachment, got %d", afterDel.Code)
	}
}

func TestChunkedUploadConcurrencySerialized(t *testing.T) {
	srv, _ := newTestServer(t)
	h := srv.Handler()

	createRec := doReq(h, http.MethodPost, "/api/v1/uploads",
		bytes.NewBufferString(`{"filename":"race.bin","total_size":10}`),
		map[string]string{"Content-Type": "application/json"})
	if createRec.Code != http.StatusCreated {
		t.Fatalf("create upload: %d", createRec.Code)
	}
	var sess model.UploadSession
	_ = json.Unmarshal(createRec.Body.Bytes(), &sess)

	// 4 concurrent PATCH at offset 0 -> exactly 1 succeeds (200), 3 conflict (409).
	var wg sync.WaitGroup
	patchCodes := make([]int, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			rec := doReq(h, http.MethodPatch, "/api/v1/uploads/"+sess.ID,
				bytes.NewBufferString("0123456789"),
				map[string]string{"X-Upload-Offset": "0"})
			patchCodes[idx] = rec.Code
		}(i)
	}
	wg.Wait()

	okCount, conflictCount := 0, 0
	for _, c := range patchCodes {
		switch c {
		case http.StatusOK:
			okCount++
		case http.StatusConflict:
			conflictCount++
		default:
			t.Fatalf("unexpected concurrent PATCH status %d (all=%v)", c, patchCodes)
		}
	}
	if okCount != 1 || conflictCount != 3 {
		t.Fatalf("concurrent PATCH codes = %v, want 1x200 and 3x409", patchCodes)
	}

	// 4 concurrent POST /complete -> all return 200, zero 500s.
	compCodes := make([]int, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			rec := doReq(h, http.MethodPost, "/api/v1/uploads/"+sess.ID+"/complete", nil, nil)
			compCodes[idx] = rec.Code
		}(i)
	}
	wg.Wait()
	for _, c := range compCodes {
		if c != http.StatusOK {
			t.Fatalf("concurrent complete codes = %v, want all 200", compCodes)
		}
	}
}

func TestAPIValidationErrorsNotFoundCatchAllAndTheme413(t *testing.T) {
	srv, _ := newTestServer(t)
	h := srv.Handler()

	// #11a: Malformed channel slug -> 400
	badSlug := doReq(h, http.MethodPost, "/api/v1/channels",
		bytes.NewBufferString(`{"name":"Weird","slug":"../bad/slug"}`),
		map[string]string{"Content-Type": "application/json"})
	if badSlug.Code != http.StatusBadRequest {
		t.Fatalf("bad slug status = %d, want 400 (%s)", badSlug.Code, badSlug.Body.String())
	}

	// #11b: Bad FKs -> 400 (never 500)
	badCat := doReq(h, http.MethodPost, "/api/v1/channels",
		bytes.NewBufferString(`{"name":"Orphan","category_id":"nonexistent-cat"}`),
		map[string]string{"Content-Type": "application/json"})
	if badCat.Code != http.StatusBadRequest {
		t.Fatalf("bad category_id status = %d, want 400 (%s)", badCat.Code, badCat.Body.String())
	}

	badRef := doReq(h, http.MethodPost, "/api/v1/channels/general/items",
		bytes.NewBufferString(`{"body":"bad ref","ref_item_ids":["no-such-item"]}`),
		map[string]string{"Content-Type": "application/json"})
	if badRef.Code != http.StatusBadRequest {
		t.Fatalf("bad ref_item_ids status = %d, want 400 (%s)", badRef.Code, badRef.Body.String())
	}

	// Create valid item then PATCH with nonexistent channel_slug -> 404 (not silent 200!)
	postRec := doReq(h, http.MethodPost, "/api/v1/channels/general/items",
		bytes.NewBufferString(`{"body":"hello"}`),
		map[string]string{"Content-Type": "application/json"})
	var item model.Item
	_ = json.Unmarshal(postRec.Body.Bytes(), &item)

	badMove := doReq(h, http.MethodPatch, "/api/v1/items/"+item.ID,
		bytes.NewBufferString(`{"channel_slug":"does-not-exist"}`),
		map[string]string{"Content-Type": "application/json"})
	if badMove.Code != http.StatusNotFound {
		t.Fatalf("PATCH nonexistent channel_slug status = %d, want 404 (%s)", badMove.Code, badMove.Body.String())
	}

	// #11c: Unknown /api/* route returns 404 JSON, never SPA HTML 200.
	unknownAPI := doReq(h, http.MethodGet, "/api/v1/does-not-exist", nil, nil)
	if unknownAPI.Code != http.StatusNotFound || !strings.Contains(unknownAPI.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("unknown /api/* got %d CT=%q body=%q", unknownAPI.Code, unknownAPI.Header().Get("Content-Type"), unknownAPI.Body.String())
	}

	// #11e: Theme JSON > 576 KB returns 413 (not 400), and theme CSS GET includes nosniff.
	hugeCSS := ":root { --x: '" + strings.Repeat("a", themes.MaxCSSBytes+100000) + "'; }"
	hugeBody, _ := json.Marshal(map[string]string{"id": "huge-theme", "css": hugeCSS})
	hugeRec := doReq(h, http.MethodPost, "/api/v1/themes", bytes.NewReader(hugeBody), map[string]string{
		"Content-Type": "application/json",
	})
	if hugeRec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized theme JSON status = %d, want 413 (%s)", hugeRec.Code, hugeRec.Body.String())
	}

	okTheme := doReq(h, http.MethodPost, "/api/v1/themes",
		bytes.NewBufferString(`{"id":"neat","css":":root{--accent:#123456;}"}`),
		map[string]string{"Content-Type": "application/json"})
	if okTheme.Code != http.StatusCreated {
		t.Fatalf("valid theme save: %d %s", okTheme.Code, okTheme.Body.String())
	}
	cssRec := doReq(h, http.MethodGet, "/api/v1/themes/neat.css", nil, nil)
	if cssRec.Code != http.StatusOK || cssRec.Header().Get("X-Content-Type-Options") != "nosniff" || cssRec.Header().Get("ETag") == "" {
		t.Fatalf("theme css headers: code=%d nosniff=%q etag=%q", cssRec.Code, cssRec.Header().Get("X-Content-Type-Options"), cssRec.Header().Get("ETag"))
	}
	notMod := doReq(h, http.MethodGet, "/api/v1/themes/neat.css", nil, map[string]string{
		"If-None-Match": cssRec.Header().Get("ETag"),
	})
	if notMod.Code != http.StatusNotModified || notMod.Body.Len() != 0 {
		t.Fatalf("expected 304 Not Modified on matching ETag, got %d (%d bytes)", notMod.Code, notMod.Body.Len())
	}
}

func TestAudioSliceValidationAndErrors(t *testing.T) {
	srv, _ := newTestServer(t)
	if !srv.media.HasFFmpeg() {
		t.Skip("ffmpeg/ffprobe not installed")
	}
	h := srv.Handler()
	tmp := t.TempDir()

	// Generate a 1s valid WAV and a silent 1s MP4 (no audio stream) with ffmpeg.
	wavPath := filepath.Join(tmp, "tone.wav")
	if out, err := exec.Command(srv.media.FFmpegPath(), "-y", "-f", "lavfi", "-i", "sine=frequency=440:duration=1", wavPath).CombinedOutput(); err != nil {
		t.Fatalf("gen wav: %v %s", err, string(out))
	}
	silentMP4 := filepath.Join(tmp, "silent.mp4")
	if out, err := exec.Command(srv.media.FFmpegPath(), "-y", "-f", "lavfi", "-i", "color=c=black:s=64x64:d=1", "-an", silentMP4).CombinedOutput(); err != nil {
		t.Fatalf("gen silent mp4: %v %s", err, string(out))
	}
	corruptWAV := filepath.Join(tmp, "corrupt.wav")
	_ = os.WriteFile(corruptWAV, []byte("not-a-valid-wav-file"), 0o644)

	uploadFile := func(path string) model.Attachment {
		t.Helper()
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var mp bytes.Buffer
		mw := multipart.NewWriter(&mp)
		fw, _ := mw.CreateFormFile("files", filepath.Base(path))
		_, _ = fw.Write(raw)
		_ = mw.Close()
		rec := doReq(h, http.MethodPost, "/api/v1/channels/audio/items", &mp, map[string]string{
			"Content-Type": mw.FormDataContentType(),
		})
		if rec.Code != http.StatusCreated {
			t.Fatalf("upload %s: %d %s", path, rec.Code, rec.Body.String())
		}
		var it model.Item
		_ = json.Unmarshal(rec.Body.Bytes(), &it)
		return it.Attachments[0]
	}

	wavAtt := uploadFile(wavPath)
	mp4Att := uploadFile(silentMP4)
	corruptAtt := uploadFile(corruptWAV)

	// Valid range -> 200
	if rec := doReq(h, http.MethodGet, fmt.Sprintf("/api/v1/attachments/%s/slice?start_ms=100&end_ms=500", wavAtt.ID), nil, nil); rec.Code != http.StatusOK || rec.Body.Len() < 100 {
		t.Fatalf("valid wav slice: code=%d bytes=%d body=%q", rec.Code, rec.Body.Len(), rec.Body.String())
	}
	// Out-of-bounds range on 1s WAV -> 400 (not 200 empty WAV)
	if rec := doReq(h, http.MethodGet, fmt.Sprintf("/api/v1/attachments/%s/slice?start_ms=5000&end_ms=6000", wavAtt.ID), nil, nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("out-of-bounds wav slice: code=%d, want 400 (%s)", rec.Code, rec.Body.String())
	}
	// Silent MP4 (no audio stream) -> 422
	if rec := doReq(h, http.MethodGet, fmt.Sprintf("/api/v1/attachments/%s/slice?start_ms=0&end_ms=500", mp4Att.ID), nil, nil); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("silent mp4 slice: code=%d, want 422 (%s)", rec.Code, rec.Body.String())
	}
	// Corrupt WAV -> 422
	if rec := doReq(h, http.MethodGet, fmt.Sprintf("/api/v1/attachments/%s/slice?start_ms=0&end_ms=500", corruptAtt.ID), nil, nil); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("corrupt wav slice: code=%d, want 422 (%s)", rec.Code, rec.Body.String())
	}
}

func TestRevokeClosesExistingEventStreams(t *testing.T) {
	srv, d := newTestServer(t)
	h := srv.Handler()
	ts := httptest.NewServer(h)
	defer ts.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	pair, session, err := d.CreatePairingSession(ctx, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = d.RequestPairing(ctx, pair, "Phone", "android", "Android"); err != nil {
		t.Fatal(err)
	}
	_, dev, err := d.ApprovePairingSession(ctx, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, _, secret, err := d.ClaimPairingSession(ctx, session.ID, pair)
	if err != nil {
		t.Fatal(err)
	}
	token, meta, err := d.CreateAPIToken(ctx, "watch", []string{"channels:read"}, "test")
	if err != nil {
		t.Fatal(err)
	}
	first := selectionFixture(t, h, "before revocation")
	connect := func(header http.Header) *websocket.Conn {
		t.Helper()
		conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http")+"/api/v1/events?since_seq=0", &websocket.DialOptions{HTTPHeader: header})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { conn.CloseNow() })
		if _, data, err := conn.Read(ctx); err != nil || !bytes.Contains(data, []byte(first.ID)) {
			t.Fatalf("missing initial event %s: %v", data, err)
		}
		return conn
	}
	phone := connect(http.Header{"Cookie": {"wzyrm_session=" + secret}})
	watch := connect(http.Header{"Authorization": {"Bearer " + token}})
	owner := connect(nil)
	for _, path := range []string{"devices/" + dev.ID, "tokens/" + meta.ID} {
		if rec := doReq(h, "DELETE", "/api/v1/"+path, nil, nil); rec.Code != 200 {
			t.Fatal(path, rec.Code, rec.Body.String())
		}
	}
	after := selectionFixture(t, h, "after revocation")
	for name, conn := range map[string]*websocket.Conn{"phone": phone, "watch": watch, "owner": owner} {
		for {
			_, data, err := conn.Read(ctx)
			if err != nil {
				if name == "owner" || ctx.Err() != nil {
					t.Errorf("%s unexpected read failure: %v", name, err)
				}
				break
			}
			if bytes.Contains(data, []byte(after.ID)) {
				if name != "owner" {
					t.Errorf("revoked %s received a later save", name)
				}
				break
			}
		}
	}
}

func TestCategoryRenameRefusesBlankSidebarLabels(t *testing.T) {
	s, d := newTestServer(t)
	h := s.Handler()
	cat, err := d.CreateCategory(t.Context(), "Production", 1)
	if err != nil {
		t.Fatal(err)
	}
	rec := doReq(h, "PATCH", "/api/v1/categories/"+cat.ID, strings.NewReader(`{"name":"   "}`), nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("blank category name accepted: %d", rec.Code)
	}
	cats, err := d.ListCategories(t.Context())
	if err != nil || len(cats) != 1 || cats[0].Name != "Production" {
		t.Fatal(cats, err)
	}
}

func TestUploadSizeChecksKeepSessionResumable(t *testing.T) {
	s, d := newTestServer(t)
	h := s.Handler()
	create := func(size int) string {
		t.Helper()
		req := fmt.Sprintf(`{"filename":"mix.wav","total_size":%d}`, size)
		rec := doReq(h, "POST", "/api/v1/uploads", strings.NewReader(req), nil)
		var session model.UploadSession
		if rec.Code != 201 || json.Unmarshal(rec.Body.Bytes(), &session) != nil {
			t.Fatal(rec.Code, rec.Body.String())
		}
		return session.ID
	}
	chunk := func(id, data string, offset int, expected int) {
		t.Helper()
		rec := doReq(h, "PATCH", "/api/v1/uploads/"+id, strings.NewReader(data), map[string]string{"X-Upload-Offset": fmt.Sprint(offset)})
		if rec.Code != expected {
			t.Errorf("chunk %q: status %d, want %d", data, rec.Code, expected)
		}
	}
	finish := func(id string, want int) {
		t.Helper()
		rec := doReq(h, "POST", "/api/v1/uploads/"+id+"/complete", nil, nil)
		if rec.Code != want {
			t.Errorf("complete: status %d, want %d", rec.Code, want)
		}
	}
	short := create(6)
	chunk(short, "abc", 0, 200)
	finish(short, 409)
	chunk(short, "def", 3, 200)
	finish(short, 200)
	long := create(6)
	chunk(long, "abc", 0, 200)
	chunk(long, "defg", 3, 413)
	sess, err := d.GetUploadSession(t.Context(), long)
	if err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(sess.TempPath); err != nil || string(b) != "abc" || sess.ReceivedBytes != 3 {
		t.Fatalf("wrong resumption point: %q %d %v", b, sess.ReceivedBytes, err)
	}
	chunk(long, "def", 3, 200)
	finish(long, 200)
	unknown := create(0)
	chunk(unknown, "unknown byte count", 0, 200)
	finish(unknown, 200)
}

func TestResumedUploadOnlyUsesAcknowledgedBytes(t *testing.T) {
	s, d := newTestServer(t)
	h := s.Handler()
	for _, tc := range []struct {
		name, onDisk, retry, want string
	}{
		{"short retry after interrupted chunk", "abcunfinished", "d", "abcd"},
		{"complete after interrupted chunk", "abcunfinished", "", "abc"},
		{"missing acknowledged bytes before retry", "a", "d", ""},
		{"missing acknowledged bytes before complete", "a", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tmp := filepath.Join(t.TempDir(), "upload")
			if err := os.WriteFile(tmp, []byte(tc.onDisk), 0600); err != nil {
				t.Fatal(err)
			}
			sess, err := d.CreateUploadSession(t.Context(), "recording.wav", "audio/wav", 0, tmp)
			if err != nil {
				t.Fatal(err)
			}
			if err := d.UpdateUploadProgress(t.Context(), sess.ID, 3); err != nil {
				t.Fatal(err)
			}
			path := "/api/v1/uploads/" + sess.ID
			if tc.retry != "" {
				rec := doReq(h, "PATCH", path, strings.NewReader(tc.retry), map[string]string{"X-Upload-Offset": "3"})
				if tc.want == "" && rec.Code == http.StatusConflict {
					return
				}
				if rec.Code != http.StatusOK || tc.want == "" {
					t.Fatalf("unexpected retry response: %d %s", rec.Code, rec.Body)
				}
			}
			rec := doReq(h, "POST", path+"/complete", nil, nil)
			if tc.want == "" && rec.Code == http.StatusConflict {
				return
			}
			if rec.Code != http.StatusOK || tc.want == "" || json.Unmarshal(rec.Body.Bytes(), sess) != nil {
				t.Fatalf("unexpected completion: %d %s", rec.Code, rec.Body)
			}
			p, _ := s.store.Store.LocalPath(sess.SHA256)
			if got, err := os.ReadFile(p); err != nil || string(got) != tc.want {
				t.Fatalf("saved %q, want %q: %v", got, tc.want, err)
			}
		})
	}
}

func TestUploadCompletionRetriesAfterDatabaseFailure(t *testing.T) {
	s, d := newTestServer(t)
	h := s.Handler()
	conn, err := sql.Open("sqlite", s.cfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	rec := doReq(h, "POST", "/api/v1/uploads", strings.NewReader(`{"filename":"take.wav"}`), nil)
	var session model.UploadSession
	if rec.Code != 201 || json.Unmarshal(rec.Body.Bytes(), &session) != nil {
		t.Fatal(rec.Code, rec.Body)
	}
	path := "/api/v1/uploads/" + session.ID
	if rec := doReq(h, "PATCH", path, strings.NewReader("first"), nil); rec.Code != 200 {
		t.Fatal(rec.Code, rec.Body)
	}
	before, err := d.GetUploadSession(t.Context(), session.ID)
	if err != nil {
		t.Fatal(err)
	}
	hash, _, err := s.store.Store.Put(t.Context(), strings.NewReader("first"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(`CREATE TRIGGER reject_complete BEFORE UPDATE OF status ON upload_sessions
		BEGIN SELECT RAISE(ABORT,'cannot finalize'); END`); err != nil {
		t.Fatal(err)
	}
	if rec := doReq(h, "POST", path+"/complete", nil, nil); rec.Code < 400 {
		t.Fatal("reported success despite failed database write")
	}
	if _, err := conn.Exec("DROP TRIGGER reject_complete"); err != nil {
		t.Fatal(err)
	}
	if rec := doReq(h, "PATCH", path, strings.NewReader(" more"), map[string]string{"X-Upload-Offset": "5"}); rec.Code != 200 {
		t.Fatalf("resume after failed finalization: %d %s", rec.Code, rec.Body)
	}
	rec = doReq(h, "POST", path+"/complete", nil, nil)
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &session) != nil || session.ReceivedBytes != 10 {
		t.Fatal(rec.Code, rec.Body)
	}
	for key, want := range map[string]string{hash: "first", session.SHA256: "first more"} {
		p, _ := s.store.Store.LocalPath(key)
		if got, err := os.ReadFile(p); err != nil || string(got) != want {
			t.Fatalf("wrong blob after resume: %q, want %q: %v", got, want, err)
		}
	}
	if _, err := os.Stat(before.TempPath); !os.IsNotExist(err) {
		t.Fatal("completed upload left staging file", err)
	}
}

type disconnectAfterMove struct {
	context.Context
	path   string
	cancel context.CancelFunc
}

func (c disconnectAfterMove) Done() <-chan struct{} {
	if _, err := os.Stat(c.path); os.IsNotExist(err) {
		c.cancel()
	}
	return c.Context.Done()
}

func TestUploadCompletionIsRetryableAfterDisconnect(t *testing.T) {
	s, d := newTestServer(t)
	h := s.Handler()
	tmp := filepath.Join(t.TempDir(), "upload")
	if err := os.WriteFile(tmp, []byte("abcd"), 0600); err != nil {
		t.Fatal(err)
	}
	sess, err := d.CreateUploadSession(t.Context(), "take.wav", "audio/wav", 4, tmp)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.UpdateUploadProgress(t.Context(), sess.ID, 4); err != nil {
		t.Fatal(err)
	}
	path := "/api/v1/uploads/" + sess.ID + "/complete"
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	req := httptest.NewRequestWithContext(disconnectAfterMove{ctx, tmp, cancel}, "POST", path, nil)
	req.RemoteAddr = "127.0.0.1:55555"
	req.Host = "localhost"
	h.ServeHTTP(httptest.NewRecorder(), req)
	if _, err := os.Stat(tmp); !os.IsNotExist(err) {
		t.Fatal("first upload attempt did not consume the staging file")
	}
	retry := doReq(h, "POST", path, nil, nil)
	if retry.Code != http.StatusOK || json.Unmarshal(retry.Body.Bytes(), sess) != nil || sess.Status != "complete" || sess.SHA256 == "" {
		t.Fatalf("completion retry failed: %d %s", retry.Code, retry.Body)
	}
}

func TestConditionalUndoPreservesNewerMovesAndEdits(t *testing.T) {
	srv, database := newTestServer(t)
	h := srv.Handler()
	request := func(method, path, body string, status int) model.Item {
		t.Helper()
		res := doReq(h, method, "/api/v1/items"+path, strings.NewReader(body), map[string]string{"Content-Type": "application/json"})
		if res.Code != status {
			t.Fatalf("%s %s got %d, want %d: %s", method, path, res.Code, status, res.Body.String())
		}
		var item model.Item
		if err := json.Unmarshal(res.Body.Bytes(), &item); err != nil {
			t.Fatal(err)
		}
		return item
	}
	a := request("POST", "", `{"channel_slug":"general","body":"first copy"}`, 201)
	b := request("POST", "", `{"channel_slug":"general","body":"second copy"}`, 201)
	moved := request("PATCH", "/"+a.ID, `{"channel_slug":"notes"}`, 200)
	path := fmt.Sprintf("/%s/at/%d", a.ID, moved.Seq)
	request("PATCH", "/"+a.ID+"/at/0", `{"channel_slug":"general"}`, 400)
	latest := request("PATCH", "/"+a.ID, `{"channel_slug":"inspo"}`, 200)
	request("PATCH", path, `{"channel_slug":"general"}`, 409)
	if got, err := database.GetItem(t.Context(), a.ID); err != nil || got.ChannelSlug != "inspo" {
		t.Fatalf("stale move changed item: %+v, %v", got, err)
	}
	restored := request("PATCH", fmt.Sprintf("/%s/at/%d", a.ID, latest.Seq), `{"channel_slug":"general"}`, 200)
	edited := request("PATCH", "/"+b.ID, `{"body":"edited elsewhere"}`, 200)
	batch := func(seq int64) string {
		return fmt.Sprintf(`{"action":"delete_if_current","item_ids":[%q,%q],"expected_seqs":{%q:%d,%q:%d}}`, a.ID, b.ID, a.ID, restored.Seq, b.ID, seq)
	}
	request("POST", "/batch", batch(0), 400)
	request("POST", "/batch", batch(b.Seq), 409)
	for _, want := range []model.Item{restored, edited} {
		if got, err := database.GetItem(t.Context(), want.ID); err != nil || got.Body != want.Body || got.Seq != want.Seq {
			t.Fatalf("partial or stale undo: %+v, %v", got, err)
		}
	}
	res := doReq(h, "POST", "/api/v1/items/batch", strings.NewReader(batch(edited.Seq)), map[string]string{"Content-Type": "application/json"})
	var removed struct {
		Versions map[string]string `json:"deletion_versions"`
	}
	if res.Code != 200 || json.Unmarshal(res.Body.Bytes(), &removed) != nil || len(removed.Versions) != 2 {
		t.Fatalf("missing deletion versions: %d %s", res.Code, res.Body.String())
	}
	request("POST", "/batch", batch(edited.Seq), 409)
	for _, id := range []string{a.ID, b.ID} {
		if removed.Versions[id] == "" {
			t.Fatalf("missing deletion version for %s", id)
		}
		request("POST", "/"+id+"/restore?version="+removed.Versions[id], "", 200)
	}
}
