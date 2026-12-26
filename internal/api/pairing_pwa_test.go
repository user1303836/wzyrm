package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestPhoneClaimCookieAuthenticatesHTTPSAndWSS(t *testing.T) {
	srv, database := newTestServer(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	token, session, err := database.CreatePairingSession(ctx, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := database.RequestPairing(ctx, token, "iPhone", "ios", "iOS Safari"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := database.ApprovePairingSession(ctx, session.ID); err != nil {
		t.Fatal(err)
	}

	handler := srv.Handler()
	hub := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.RemoteAddr = "100.64.0.5:50123"
		handler.ServeHTTP(w, r)
	}))
	defer hub.Close()
	client := hub.Client()
	client.Jar, err = cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]string{"id": session.ID, "pair_token": token})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, hub.URL+"/api/v1/pairing/claim", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", hub.URL)
	req.Header.Set("Content-Type", "application/json")
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK || res.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("claim returned %d, cache policy %q", res.StatusCode, res.Header.Get("Cache-Control"))
	}
	cookies := res.Cookies()
	if len(cookies) != 1 || cookies[0].Name != "wzyrm_session" || !cookies[0].Secure || !cookies[0].HttpOnly ||
		cookies[0].SameSite != http.SameSiteLaxMode || cookies[0].Path != "/" || cookies[0].Domain != "" || cookies[0].MaxAge <= 0 {
		t.Fatal("claim must set a persistent host-only Secure HttpOnly SameSite=Lax cookie at /")
	}

	var boot struct {
		DeviceID string `json:"device_id"`
	}
	req, err = http.NewRequestWithContext(ctx, http.MethodGet, hub.URL+"/api/v1/bootstrap", nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK || json.NewDecoder(res.Body).Decode(&boot) != nil || boot.DeviceID == "" {
		t.Fatalf("bootstrap did not identify the paired phone, status %d", res.StatusCode)
	}

	events := "wss" + strings.TrimPrefix(hub.URL, "https") + "/api/v1/events?since_seq=0"
	opts := &websocket.DialOptions{HTTPClient: client, HTTPHeader: http.Header{"Origin": {hub.URL}}}
	ws, _, err := websocket.Dial(ctx, events, opts)
	if err != nil {
		t.Fatal(err)
	}
	ws.CloseNow()
	if _, err := database.RevokeDevice(ctx, boot.DeviceID); err != nil {
		t.Fatal(err)
	}
	if ws, resp, err := websocket.Dial(ctx, events, opts); err == nil {
		ws.CloseNow()
		t.Fatal("revoked phone reconnected")
	} else if resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected a rejected device cookie, got %v", err)
	}
}

func TestAndroidSessionSurvivesHubRestartAndLookupOutage(t *testing.T) {
	const phone = "192.168.1.30:51000"
	dir := t.TempDir()
	srv, database := newTestServerAt(t, dir)
	ctx := t.Context()
	token, session, err := database.CreatePairingSession(ctx, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := database.RequestPairing(ctx, token, "Pixel", "android", "Android"); err != nil {
		t.Fatal(err)
	}
	_, device, err := database.ApprovePairingSession(ctx, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]string{"id": session.ID, "pair_token": token})
	claim := doReqRemote(srv.Handler(), http.MethodPost, "/api/v1/pairing/claim", phone, body, nil)
	cookies := claim.Result().Cookies()
	var result struct {
		Token string `json:"session_token"`
	}
	if claim.Code != http.StatusOK || json.Unmarshal(claim.Body.Bytes(), &result) != nil || result.Token == "" ||
		len(cookies) != 1 || cookies[0].Name != "wzyrm_session" || cookies[0].Value != result.Token ||
		cookies[0].MaxAge != 365*24*60*60 || cookies[0].Secure || !cookies[0].HttpOnly ||
		cookies[0].Path != "/" || cookies[0].Domain != "" || cookies[0].SameSite != http.SameSiteLaxMode {
		t.Fatal("LAN claim must issue the same persistent session for the WebView and the native client")
	}

	boot := func(headers map[string]string) *httptest.ResponseRecorder {
		return doReqRemote(srv.Handler(), http.MethodGet, "/api/v1/bootstrap", phone, nil, headers)
	}
	clients := []map[string]string{
		{"Cookie": "wzyrm_session=" + result.Token},
		{"Authorization": "Bearer " + result.Token},
	}
	if err := database.Close(); err != nil {
		t.Fatal(err)
	}
	for _, headers := range append(clients, map[string]string{"Authorization": "Bearer wzyrm_test"}) {
		rec := boot(headers)
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "auth_unavailable") ||
			rec.Header().Get("Cache-Control") != "no-store" ||
			len(rec.Result().Cookies()) != 0 {
			t.Errorf("failed lookup reported %d %s, want 503 with no cookie change", rec.Code, rec.Body)
		}
	}

	srv, database = newTestServerAt(t, dir)
	for _, headers := range clients {
		rec := boot(headers)
		var response struct {
			DeviceID string `json:"device_id"`
		}
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &response) != nil || response.DeviceID != device.ID {
			t.Errorf("bootstrap lost the paired identity after restart, status %d", rec.Code)
		}
	}
	if _, err := database.RevokeDevice(ctx, device.ID); err != nil {
		t.Fatal(err)
	}
	for _, headers := range clients {
		rec := boot(headers)
		if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), "invalid_device_session") {
			t.Errorf("revoked device returned %d, want 401 invalid_device_session", rec.Code)
		}
	}
}
