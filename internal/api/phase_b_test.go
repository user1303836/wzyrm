package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/user1303836/wzyrm/internal/model"
)

func doReqRemote(h http.Handler, method, path, remoteAddr string, body []byte, headers map[string]string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	var rBody *bytes.Reader
	if body != nil {
		rBody = bytes.NewReader(body)
	} else {
		rBody = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, rBody)
	req.RemoteAddr = remoteAddr
	if !req.URL.IsAbs() {
		req.Host = "127.0.0.1:7433"
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestQRPairingLifecycleAuthEnforcementAndRevocation(t *testing.T) {
	srv, _ := newTestServer(t)
	srv.SetTailscaleProbe(func(ctx context.Context) model.TailscaleStatus {
		return model.TailscaleStatus{
			Mode:        "serve",
			Installed:   true,
			Connected:   true,
			DNSName:     "studio.tail99.ts.net",
			ServeActive: true,
			ServeURL:    "https://studio.tail99.ts.net",
		}
	})
	h := srv.Handler()
	srv.pairingTransport = serveHealth(t, h, "https://studio.tail99.ts.net")

	sub := srv.bus.Subscribe(nil, 32)
	defer srv.bus.Unsubscribe(sub)

	readOnlyTok := createTokenForTest(t, h, "ro", []string{"channels:read"})

	// Scoped token blocked from creating pairing session.
	if rec := doReq(h, http.MethodPost, "/api/v1/pairing", nil, map[string]string{
		"Authorization": "Bearer " + readOnlyTok,
	}); rec.Code != http.StatusForbidden {
		t.Fatalf("read-only POST /pairing = %d, want 403", rec.Code)
	}

	// 1. Owner creates pairing session -> pair_url uses verified ServeURL.
	createRec := doReq(h, http.MethodPost, "/api/v1/pairing", nil, nil)
	if createRec.Code != http.StatusCreated {
		t.Fatalf("POST /pairing = %d %s", createRec.Code, createRec.Body.String())
	}
	var created struct {
		ID         string `json:"id"`
		PairToken  string `json:"pair_token"`
		VerifyCode string `json:"verify_code"`
		PairURL    string `json:"pair_url"`
		ExpiresAt  string `json:"expires_at"`
	}
	_ = json.Unmarshal(createRec.Body.Bytes(), &created)
	if created.ID == "" || created.PairToken == "" || created.VerifyCode == "" || !strings.HasPrefix(created.PairURL, "https://studio.tail99.ts.net/pair?p=") {
		t.Fatalf("unexpected created pairing: %+v", created)
	}

	// 2. Unauthenticated remote phone calls POST /api/v1/pairing/request.
	reqBody, _ := json.Marshal(map[string]string{
		"pair_token":      created.PairToken,
		"device_name":     "iPhone 16 Pro",
		"device_kind":     "ios",
		"device_platform": "iOS 18",
	})
	reqRec := doReqRemote(h, http.MethodPost, "/api/v1/pairing/request", "100.64.0.5:50001", reqBody, map[string]string{
		"Content-Type": "application/json",
	})
	if reqRec.Code != http.StatusOK {
		t.Fatalf("POST /pairing/request = %d %s", reqRec.Code, reqRec.Body.String())
	}
	var reqResp struct {
		ID         string `json:"id"`
		VerifyCode string `json:"verify_code"`
		Status     string `json:"status"`
		LibraryID  string `json:"library_id"`
		HubName    string `json:"hub_name"`
	}
	_ = json.Unmarshal(reqRec.Body.Bytes(), &reqResp)
	if reqResp.ID != created.ID || reqResp.VerifyCode != created.VerifyCode || reqResp.Status != "requested" || reqResp.LibraryID == "" || reqResp.HubName == "" {
		t.Fatalf("unexpected /pairing/request response: %+v", reqResp)
	}

	// 3. Phone polls with wrong token -> 404; right token -> status="requested".
	if badPoll := doReqRemote(h, http.MethodGet, "/api/v1/pairing/poll?id="+created.ID+"&pair_token=bad", "100.64.0.5:50001", nil, nil); badPoll.Code != http.StatusNotFound {
		t.Fatalf("poll wrong token = %d, want 404", badPoll.Code)
	}
	pollRec := doReqRemote(h, http.MethodGet, "/api/v1/pairing/poll?id="+created.ID+"&pair_token="+created.PairToken, "100.64.0.5:50001", nil, nil)
	if pollRec.Code != http.StatusOK || !strings.Contains(pollRec.Body.String(), `"requested"`) {
		t.Fatalf("poll valid token = %d %s", pollRec.Code, pollRec.Body.String())
	}

	checkState := func(status, state string) {
		t.Helper()
		for _, path := range []string{"/api/v1/pairing/" + created.ID, "/api/v1/pairing/poll?id=" + created.ID + "&pair_token=" + created.PairToken} {
			rec := doReq(h, http.MethodGet, path, nil, nil)
			var got struct{ Status, State string }
			if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &got) != nil || got.Status != status || got.State != state {
				t.Fatalf("expected %s/%s, got %+v", status, state, got)
			}
		}
	}
	checkState("requested", "waiting")

	// 4. Approval alone must not broadcast a connection.
	appRec := doReq(h, http.MethodPost, "/api/v1/pairing/"+created.ID+"/approve", nil, nil)
	if appRec.Code != http.StatusOK {
		t.Fatalf("POST /pairing/{id}/approve = %d %s", appRec.Code, appRec.Body.String())
	}

	checkState("approved", "approved")
	if !strings.Contains(appRec.Body.String(), `"state":"approved"`) || strings.Contains(appRec.Body.String(), "session_token") {
		t.Fatal("unexpected approval response")
	}
	for _, step := range []struct{ kind, state string }{{"pairing.requested", "waiting"}, {"pairing.approved", "approved"}} {
		select {
		case ev := <-sub.C:
			if ev.Type != step.kind || ev.Payload.(map[string]any)["state"] != step.state {
				t.Fatalf("unexpected pairing event %s", ev.Type)
			}
		default:
			t.Fatal("missing event", step.kind)
		}
	}
	if len(sub.C) != 0 {
		t.Fatal("approval emitted additional events before claim")
	}

	// 5. Phone claims pairing over HTTPS proxy -> gets HttpOnly Secure SameSite=Lax cookie + session_token.
	claimBody, _ := json.Marshal(map[string]string{
		"id":         created.ID,
		"pair_token": created.PairToken,
	})
	claimRec := doReqRemote(h, http.MethodPost, "/api/v1/pairing/claim", "100.64.0.5:50001", claimBody, map[string]string{
		"Content-Type":      "application/json",
		"X-Forwarded-Proto": "https",
	})
	if claimRec.Code != http.StatusOK {
		t.Fatalf("POST /pairing/claim = %d %s", claimRec.Code, claimRec.Body.String())
	}
	var claimed struct {
		Device       model.Device `json:"device"`
		SessionToken string       `json:"session_token"`
		LibraryID    string       `json:"library_id"`
	}
	_ = json.Unmarshal(claimRec.Body.Bytes(), &claimed)
	if claimed.Device.ID == "" || !strings.HasPrefix(claimed.SessionToken, "wzyrm_dev_") || claimed.LibraryID != reqResp.LibraryID {
		t.Fatalf("unexpected claim response: %+v", claimed)
	}
	cookies := claimRec.Result().Cookies()
	var sessCookie *http.Cookie
	for _, c := range cookies {
		if c.Name == "wzyrm_session" {
			sessCookie = c
		}
	}
	if sessCookie == nil || sessCookie.Value != claimed.SessionToken || !sessCookie.HttpOnly || !sessCookie.Secure || sessCookie.SameSite != http.SameSiteLaxMode || sessCookie.Path != "/" {
		t.Fatalf("unexpected wzyrm_session cookie: %+v", sessCookie)
	}

	checkState("claimed", "connected")
	if !strings.Contains(claimRec.Body.String(), `"state":"connected"`) {
		t.Fatal("missing connected state on successful claim")
	}
	// Double-claim must fail (409).
	if dupClaim := doReqRemote(h, http.MethodPost, "/api/v1/pairing/claim", "100.64.0.5:50001", claimBody, map[string]string{"Content-Type": "application/json"}); dupClaim.Code != http.StatusConflict {
		t.Fatalf("duplicate claim = %d, want 409", dupClaim.Code)
	}

	// 6. Verify require_device_pairing enforcement:
	// Unauthenticated remote tailnet IP -> 401 pairing_required
	unauthRemote := doReqRemote(h, http.MethodGet, "/api/v1/status", "100.64.0.9:50002", nil, nil)
	if unauthRemote.Code != http.StatusUnauthorized || !strings.Contains(unauthRemote.Body.String(), "pairing_required") {
		t.Fatalf("unauth remote = %d %s, want 401 pairing_required", unauthRemote.Code, unauthRemote.Body.String())
	}
	// Tailscale Serve proxied request without device cookie -> 401 pairing_required
	unauthServe := doReqRemote(h, http.MethodGet, "/api/v1/status", "127.0.0.1:50003", nil, map[string]string{
		"Tailscale-User-Login": "alice@example.com",
	})
	if unauthServe.Code != http.StatusUnauthorized || !strings.Contains(unauthServe.Body.String(), "pairing_required") {
		t.Fatalf("unauth tailscale serve = %d %s, want 401 pairing_required", unauthServe.Code, unauthServe.Body.String())
	}
	// Pure local loopback without Tailscale proxy header -> still 200 OK!
	if localRec := doReqRemote(h, http.MethodGet, "/api/v1/status", "127.0.0.1:50004", nil, nil); localRec.Code != http.StatusOK {
		t.Fatalf("local loopback = %d, want 200", localRec.Code)
	}

	// 7. Cookie auth & Bearer auth from remote IP both succeed!
	if rec := doReqRemote(h, http.MethodGet, "/api/v1/status", "100.64.0.5:50005", nil, nil, sessCookie); rec.Code != http.StatusOK {
		t.Fatalf("remote cookie auth = %d %s, want 200", rec.Code, rec.Body.String())
	}
	if rec := doReqRemote(h, http.MethodGet, "/api/v1/status", "100.64.0.5:50006", nil, map[string]string{
		"Authorization": "Bearer " + claimed.SessionToken,
	}); rec.Code != http.StatusOK {
		t.Fatalf("remote bearer auth = %d %s, want 200", rec.Code, rec.Body.String())
	}

	// 8. List devices, rename device, revoke device.
	listRec := doReq(h, http.MethodGet, "/api/v1/devices", nil, nil)
	if listRec.Code != http.StatusOK {
		t.Fatalf("GET /devices = %d", listRec.Code)
	}
	var listResp struct {
		Devices              []model.Device `json:"devices"`
		RequireDevicePairing bool           `json:"require_device_pairing"`
	}
	_ = json.Unmarshal(listRec.Body.Bytes(), &listResp)
	if len(listResp.Devices) != 1 || !listResp.RequireDevicePairing || listResp.Devices[0].ID != claimed.Device.ID {
		t.Fatalf("unexpected GET /devices: %+v", listResp)
	}

	renBody, _ := json.Marshal(map[string]string{"name": "Main iPhone"})
	renRec := doReq(h, http.MethodPatch, "/api/v1/devices/"+claimed.Device.ID, bytes.NewReader(renBody), map[string]string{"Content-Type": "application/json"})
	if renRec.Code != http.StatusOK || !strings.Contains(renRec.Body.String(), "Main iPhone") {
		t.Fatalf("PATCH /devices/{id} = %d %s", renRec.Code, renRec.Body.String())
	}

	revRec := doReq(h, http.MethodDelete, "/api/v1/devices/"+claimed.Device.ID, nil, nil)
	if revRec.Code != http.StatusOK {
		t.Fatalf("DELETE /devices/{id} = %d %s", revRec.Code, revRec.Body.String())
	}

	// 9. Revoked device credential MUST return 401 IMMEDIATELY — even from loopback, never falling back!
	if rec := doReqRemote(h, http.MethodGet, "/api/v1/status", "127.0.0.1:50007", nil, map[string]string{
		"Authorization": "Bearer " + claimed.SessionToken,
	}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("revoked bearer on loopback = %d, want 401", rec.Code)
	}
	if rec := doReqRemote(h, http.MethodGet, "/api/v1/status", "127.0.0.1:50008", nil, nil, sessCookie); rec.Code != http.StatusUnauthorized {
		t.Fatalf("revoked cookie on loopback = %d, want 401", rec.Code)
	}

	for _, want := range []string{"device.paired", "device.revoked"} {
		select {
		case ev := <-sub.C:
			if ev.Type != want {
				t.Fatalf("expected %s, got %s", want, ev.Type)
			}
			if ev.Type == "device.paired" {
				payload := ev.Payload.(map[string]any)
				if payload["state"] != "connected" || payload["pairing_id"] != created.ID || payload["device"].(*model.Device).ID != claimed.Device.ID {
					t.Fatal("invalid device.paired event")
				}
			}
		default:
			t.Fatal("missing event", want)
		}
	}
}

func TestTailscaleControlEndpointsAndConsentURL(t *testing.T) {
	srv, database := newTestServer(t)
	h := srv.Handler()

	readOnlyTok := createTokenForTest(t, h, "ro", []string{"channels:read"})
	if rec := doReq(h, http.MethodPost, "/api/v1/tailscale/enable-serve", nil, map[string]string{
		"Authorization": "Bearer " + readOnlyTok,
	}); rec.Code != http.StatusForbidden {
		t.Fatalf("read-only enable-serve = %d, want 403", rec.Code)
	}

	// 1. enable-serve returning a Tailscale HTTPS admin consent URL
	srv.tsEnableServeFn = func(ctx context.Context, listenAddr string) (string, error) {
		return "Serve is not enabled on your tailnet. Visit https://login.tailscale.com/f/serve?node=nABC123.", errors.New("exit status 1")
	}
	srv.SetTailscaleProbe(func(ctx context.Context) model.TailscaleStatus {
		return model.TailscaleStatus{Mode: "serve", Installed: true, Connected: true, DNSName: "hub.tail.ts.net"}
	})
	enRec := doReq(h, http.MethodPost, "/api/v1/tailscale/enable-serve", nil, nil)
	if enRec.Code != http.StatusOK {
		t.Fatalf("POST /tailscale/enable-serve = %d %s", enRec.Code, enRec.Body.String())
	}
	var enResp struct {
		OK         bool                  `json:"ok"`
		ConsentURL string                `json:"consent_url"`
		Status     model.TailscaleStatus `json:"status"`
	}
	_ = json.Unmarshal(enRec.Body.Bytes(), &enResp)
	if enResp.OK || enResp.ConsentURL != "https://login.tailscale.com/f/serve?node=nABC123" || enResp.Status.ServeURL != "" {
		t.Fatalf("unexpected consent enable-serve resp: %+v", enResp)
	}

	// 2. disable-serve
	disabledCalled := false
	srv.tsDisableServeFn = func(ctx context.Context) (string, error) {
		disabledCalled = true
		return "serve disabled", nil
	}
	disRec := doReq(h, http.MethodPost, "/api/v1/tailscale/disable-serve", nil, nil)
	if disRec.Code != http.StatusOK || !disabledCalled {
		t.Fatalf("POST /tailscale/disable-serve = %d called=%v", disRec.Code, disabledCalled)
	}

	// 3. tsnet start -> persists tailscale.embedded_enabled=true and surfaces auth_url
	srv.tsStartEmbeddedFn = func(ctx context.Context) error { return nil }
	srv.SetTailscaleProbe(func(ctx context.Context) model.TailscaleStatus {
		return model.TailscaleStatus{
			Mode:           "tsnet",
			Installed:      true,
			EmbeddedActive: true,
			AuthURL:        "https://login.tailscale.com/a/abc123def",
		}
	})
	startRec := doReq(h, http.MethodPost, "/api/v1/tailscale/tsnet/start", nil, nil)
	if startRec.Code != http.StatusOK {
		t.Fatalf("POST /tailscale/tsnet/start = %d %s", startRec.Code, startRec.Body.String())
	}
	var startResp struct {
		OK     bool                  `json:"ok"`
		Status model.TailscaleStatus `json:"status"`
	}
	_ = json.Unmarshal(startRec.Body.Bytes(), &startResp)
	if !startResp.OK || !startResp.Status.EmbeddedActive || startResp.Status.AuthURL != "https://login.tailscale.com/a/abc123def" {
		t.Fatalf("unexpected tsnet start resp: %+v", startResp)
	}
	if !database.GetPrefBool(context.Background(), "tailscale.embedded_enabled") {
		t.Fatal("expected tailscale.embedded_enabled=true in user_prefs")
	}

	// 4. tsnet stop -> persists tailscale.embedded_enabled=false
	stoppedCalled := false
	srv.tsStopEmbeddedFn = func() error {
		stoppedCalled = true
		return nil
	}
	stopRec := doReq(h, http.MethodPost, "/api/v1/tailscale/tsnet/stop", nil, nil)
	if stopRec.Code != http.StatusOK || !stoppedCalled {
		t.Fatalf("POST /tailscale/tsnet/stop = %d called=%v", stopRec.Code, stoppedCalled)
	}
	if database.GetPrefBool(context.Background(), "tailscale.embedded_enabled") {
		t.Fatal("expected tailscale.embedded_enabled=false after stop")
	}
}
