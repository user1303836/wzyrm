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
