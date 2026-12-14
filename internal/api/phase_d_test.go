package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/user1303836/wzyrm/internal/discovery"
	"github.com/user1303836/wzyrm/internal/model"
)

func TestNearbyDiscoveryAndDirectLANPairing(t *testing.T) {
	srv, _ := newTestServer(t)
	srv.discoveryScanFn = func(ctx context.Context, selfID string) []discovery.DiscoveredHub {
		return []discovery.DiscoveredHub{
			{
				Name:        "Home NAS",
				Host:        "home-nas.local",
				IP:          "192.168.1.50",
				Port:        7433,
				URL:         "http://192.168.1.50:7433",
				LibraryID:   "01JNASLIB0000000000000001",
				Role:        "nas",
				PairEnabled: true,
			},
		}
	}
	h := srv.Handler()
	sub := srv.bus.Subscribe(nil, 32)
	defer srv.bus.Unsubscribe(sub)

	// 1. GET /api/v1/discovery/nearby returns discovered hubs + desktop default lan_discovery_enabled=false.
	nearRec := doReq(h, http.MethodGet, "/api/v1/discovery/nearby", nil, nil)
	if nearRec.Code != http.StatusOK {
		t.Fatalf("GET /discovery/nearby = %d %s", nearRec.Code, nearRec.Body.String())
	}
	var nearResp struct {
		Hubs                []discovery.DiscoveredHub `json:"hubs"`
		LANDiscoveryEnabled bool                      `json:"lan_discovery_enabled"`
	}
	_ = json.Unmarshal(nearRec.Body.Bytes(), &nearResp)
	if len(nearResp.Hubs) != 1 || nearResp.Hubs[0].Role != "nas" || nearResp.LANDiscoveryEnabled {
		t.Fatalf("unexpected /discovery/nearby: %+v", nearResp)
	}

	// 2. Non-LAN caller blocked when lan_discovery_enabled=false!
	reqPayload, _ := json.Marshal(map[string]string{
		"device_name":     "Pixel 9",
		"device_kind":     "android",
		"device_platform": "Android 16",
	})
	if rec := doReqRemote(h, http.MethodPost, "/api/v1/pairing/nearby-request", "100.64.0.8:50001", reqPayload, map[string]string{"Content-Type": "application/json"}); rec.Code != http.StatusForbidden {
		t.Fatalf("non-LAN nearby-request with discovery off = %d, want 403", rec.Code)
	}

	// 3. Toggle LAN discovery ON via POST /api/v1/discovery/config.
	cfgBody, _ := json.Marshal(map[string]bool{"enabled": true})
	if rec := doReq(h, http.MethodPost, "/api/v1/discovery/config", bytes.NewReader(cfgBody), map[string]string{"Content-Type": "application/json"}); rec.Code != http.StatusOK {
		t.Fatalf("POST /discovery/config = %d %s", rec.Code, rec.Body.String())
	}

	// 4. Direct LAN pairing request -> 200 requested -> cannot claim before approval -> approve -> claim -> authenticates!
	nReq := doReqRemote(h, http.MethodPost, "/api/v1/pairing/nearby-request", "192.168.1.99:50002", reqPayload, map[string]string{"Content-Type": "application/json"})
	if nReq.Code != http.StatusOK {
		t.Fatalf("POST /pairing/nearby-request = %d %s", nReq.Code, nReq.Body.String())
	}
	var nResp struct {
		ID         string `json:"id"`
		PairToken  string `json:"pair_token"`
		VerifyCode string `json:"verify_code"`
		Status     string `json:"status"`
		LibraryID  string `json:"library_id"`
	}
	_ = json.Unmarshal(nReq.Body.Bytes(), &nResp)
	if nResp.ID == "" || nResp.PairToken == "" || nResp.VerifyCode == "" || nResp.Status != "requested" {
		t.Fatalf("unexpected nearby-request resp: %+v", nResp)
	}

	// Claim MUST fail before explicit owner approval!
	claimPayload, _ := json.Marshal(map[string]string{"id": nResp.ID, "pair_token": nResp.PairToken})
	if rec := doReqRemote(h, http.MethodPost, "/api/v1/pairing/claim", "192.168.1.99:50003", claimPayload, map[string]string{"Content-Type": "application/json"}); rec.Code != http.StatusConflict {
		t.Fatalf("claim before approval = %d, want 409", rec.Code)
	}

	// Owner approves -> phone claims -> Bearer works!
	if rec := doReq(h, http.MethodPost, "/api/v1/pairing/"+nResp.ID+"/approve", nil, nil); rec.Code != http.StatusOK {
		t.Fatalf("approve nearby pairing = %d %s", rec.Code, rec.Body.String())
	}
	claimRec := doReqRemote(h, http.MethodPost, "/api/v1/pairing/claim", "192.168.1.99:50004", claimPayload, map[string]string{"Content-Type": "application/json"})
	if claimRec.Code != http.StatusOK {
		t.Fatalf("claim after approval = %d %s", claimRec.Code, claimRec.Body.String())
	}
	var claimed struct {
		SessionToken string `json:"session_token"`
	}
	_ = json.Unmarshal(claimRec.Body.Bytes(), &claimed)
	if !strings.HasPrefix(claimed.SessionToken, "wzyrm_dev_") {
		t.Fatalf("expected wzyrm_dev_ token, got %q", claimed.SessionToken)
	}
	if rec := doReqRemote(h, http.MethodGet, "/api/v1/status", "192.168.1.99:50005", nil, map[string]string{
		"Authorization": "Bearer " + claimed.SessionToken,
	}); rec.Code != http.StatusOK {
		t.Fatalf("authenticated status with nearby paired token = %d", rec.Code)
	}

	sawReqEvent := false
	deadline := time.After(200 * time.Millisecond)
drain:
	for {
		select {
		case ev := <-sub.C:
			if ev.Type == "pairing.requested" {
				sawReqEvent = true
			}
		case <-deadline:
			break drain
		}
	}
	if !sawReqEvent {
		t.Fatal("expected pairing.requested WS event")
	}
}

func TestTwoServerInPlaceNASHandoffAndSingleWriterRelocation(t *testing.T) {
	// Hub A: originating desktop hub
	hubA, dbA := newTestServer(t)
	hA := hubA.Handler()
	subA := hubA.bus.Subscribe(nil, 32)
	defer hubA.bus.Unsubscribe(subA)

	// Hub B: destination NAS hub running on real httptest.Server
	hubB, _ := newTestServer(t)
	hubB.cfg.Server.Role = "nas"
	tsB := httptest.NewServer(hubB.Handler())
	defer tsB.Close()

	// Seed Hub A with 2 attachments (blobA already on Hub B, blobB missing on Hub B) + 1 paired device.
	payloadA := []byte("already-on-nas-in-place-zero-bytes-retransfer")
	payloadB := []byte("missing-on-nas-needs-transfer-and-sha256-verify")
	itA := uploadFileItem(t, hA, "general", "existing.xrns", payloadA, "already on nas")
	itB := uploadFileItem(t, hA, "general", "missing.xrns", payloadB, "needs transfer")
	attA := itA.Attachments[0]
	attB := itB.Attachments[0]

	// Pre-populate Hub B with payloadA so in-place reuse is verified!
	if hPre, _, err := hubB.store.Store.Put(context.Background(), bytes.NewReader(payloadA)); err != nil || hPre != attA.BlobHash {
		t.Fatalf("pre-seed hubB blobA: hash=%q want=%q err=%v", hPre, attA.BlobHash, err)
	}

	// Pair a phone on Hub A so we verify paired device credentials carry over to Hub B!
	pt, sess, err := dbA.CreatePairingSession(context.Background(), 5*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := dbA.RequestPairing(context.Background(), pt, "Studio Phone", "ios", "iOS 18"); err != nil {
		t.Fatal(err)
	}
	_, _, devSecret, err := dbA.ApprovePairingSession(context.Background(), sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := dbA.ClaimPairingSession(context.Background(), sess.ID, pt); err != nil {
		t.Fatal(err)
	}
	origLibID, _ := dbA.LibraryID(context.Background())

	// Also verify Hub B's PUT /handoff/blobs/{hash} rejects SHA-256 mismatch with 400.
	badPutReq, _ := http.NewRequest(http.MethodPut, tsB.URL+"/api/v1/handoff/blobs/"+attB.BlobHash, bytes.NewReader([]byte("corrupted")))
	badPutResp, err := http.DefaultClient.Do(badPutReq)
	if err != nil {
		t.Fatal(err)
	}
	badPutResp.Body.Close()
	if badPutResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("corrupt PUT /handoff/blobs = %d, want 400", badPutResp.StatusCode)
	}

	// 1. Inspect from Hub A -> Hub B: must report 1 existing (in-place!) and 1 missing!
	inspBody, _ := json.Marshal(map[string]string{"target_url": tsB.URL})
	inspRec := doReq(hA, http.MethodPost, "/api/v1/handoff/inspect", bytes.NewReader(inspBody), map[string]string{"Content-Type": "application/json"})
	if inspRec.Code != http.StatusOK {
		t.Fatalf("POST /handoff/inspect = %d %s", inspRec.Code, inspRec.Body.String())
	}
	var insp struct {
		OK              bool   `json:"ok"`
		TargetRole      string `json:"target_role"`
		TotalBlobs      int64  `json:"total_blobs"`
		ExistingBlobs   int64  `json:"existing_blobs"`
		MissingBlobs    int64  `json:"missing_blobs"`
		BytesToTransfer int64  `json:"bytes_to_transfer"`
	}
	_ = json.Unmarshal(inspRec.Body.Bytes(), &insp)
	if !insp.OK || insp.TargetRole != "nas" || insp.TotalBlobs != 2 || insp.ExistingBlobs != 1 || insp.MissingBlobs != 1 || insp.BytesToTransfer != int64(len(payloadB)) {
		t.Fatalf("unexpected handoff inspect: %+v", insp)
	}

	// 2. Start handoff with retire_source=true.
	startBody, _ := json.Marshal(map[string]any{"target_url": tsB.URL, "retire_source": true})
	startRec := doReq(hA, http.MethodPost, "/api/v1/handoff/start", bytes.NewReader(startBody), map[string]string{"Content-Type": "application/json"})
	if startRec.Code != http.StatusAccepted {
		t.Fatalf("POST /handoff/start = %d %s", startRec.Code, startRec.Body.String())
	}

	var st HandoffState
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		sRec := doReq(hA, http.MethodGet, "/api/v1/handoff/status", nil, nil)
		_ = json.Unmarshal(sRec.Body.Bytes(), &st)
		if st.Phase == "completed" || st.Phase == "failed" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if st.Phase != "completed" || st.ExistingBlobs != 1 || st.BlobsTransferred != 1 || st.BytesTransferred != int64(len(payloadB)) || st.RelocatedTo != tsB.URL {
		t.Fatalf("unexpected completed handoff state: %+v", st)
	}

	// 3. Verify Hub B adopted exact library_id, serves BOTH attachments, AND honors paired device token!
	bHealthResp, err := http.Get(tsB.URL + "/api/v1/health")
	if err != nil {
		t.Fatal(err)
	}
	var bHealth map[string]any
	_ = json.NewDecoder(bHealthResp.Body).Decode(&bHealth)
	bHealthResp.Body.Close()
	if bHealth["library_id"] != origLibID || bHealth["server_role"] != "nas" {
		t.Fatalf("Hub B health after handoff: %+v", bHealth)
	}

	for _, tc := range []struct {
		id   string
		want string
	}{{attA.ID, string(payloadA)}, {attB.ID, string(payloadB)}} {
		req, _ := http.NewRequest(http.MethodGet, tsB.URL+"/api/v1/attachments/"+tc.id+"/content", nil)
		req.Header.Set("Authorization", "Bearer "+devSecret)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		buf := new(bytes.Buffer)
		_, _ = buf.ReadFrom(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK || buf.String() != tc.want {
			t.Fatalf("Hub B attachment %s with carried-over device token: status=%d body=%q", tc.id, resp.StatusCode, buf.String())
		}
	}

	// 4. Verify Hub A single-writer retirement guard:
	// Writes return 409 library_relocated, GET reads remain 200 OK, /status exposes relocated_to!
	writeBlocked := doReq(hA, http.MethodPost, "/api/v1/channels/general/items", bytes.NewBufferString(`{"body":"should fail"}`), map[string]string{"Content-Type": "application/json"})
	if writeBlocked.Code != http.StatusConflict || !strings.Contains(writeBlocked.Body.String(), "library_relocated") || !strings.Contains(writeBlocked.Body.String(), tsB.URL) {
		t.Fatalf("retired source write = %d %s, want 409 library_relocated", writeBlocked.Code, writeBlocked.Body.String())
	}
	if readOK := doReq(hA, http.MethodGet, "/api/v1/items", nil, nil); readOK.Code != http.StatusOK {
		t.Fatalf("retired source GET /items = %d, want 200", readOK.Code)
	}
	stRecA := doReq(hA, http.MethodGet, "/api/v1/status", nil, nil)
	var sysA model.SystemStatus
	_ = json.Unmarshal(stRecA.Body.Bytes(), &sysA)
	if sysA.Hub.RelocatedTo != tsB.URL {
		t.Fatalf("Hub A status.hub.relocated_to = %q, want %q", sysA.Hub.RelocatedTo, tsB.URL)
	}

	// 5. Inspect again -> 100% in-place reuse (2 existing, 0 missing, 0 bytes to transfer)!
	inspRec2 := doReq(hA, http.MethodPost, "/api/v1/handoff/inspect", bytes.NewReader(inspBody), map[string]string{"Content-Type": "application/json"})
	var insp2 struct {
		ExistingBlobs   int64 `json:"existing_blobs"`
		MissingBlobs    int64 `json:"missing_blobs"`
		BytesToTransfer int64 `json:"bytes_to_transfer"`
	}
	_ = json.Unmarshal(inspRec2.Body.Bytes(), &insp2)
	if insp2.ExistingBlobs != 2 || insp2.MissingBlobs != 0 || insp2.BytesToTransfer != 0 {
		t.Fatalf("expected 100%% in-place reuse on re-inspect, got %+v", insp2)
	}

	// 6. Unretire Hub A -> writes work again cleanly!
	if unretRec := doReq(hA, http.MethodPost, "/api/v1/handoff/unretire", nil, nil); unretRec.Code != http.StatusOK {
		t.Fatalf("POST /handoff/unretire = %d %s", unretRec.Code, unretRec.Body.String())
	}
	if writeOK := doReq(hA, http.MethodPost, "/api/v1/channels/general/items", bytes.NewBufferString(`{"body":"reactivated"}`), map[string]string{"Content-Type": "application/json"}); writeOK.Code != http.StatusCreated {
		t.Fatalf("post-unretire write = %d %s, want 201", writeOK.Code, writeOK.Body.String())
	}

	// Verify library.relocated WS event was broadcast on Hub A.
	sawRelocated := false
	waitEnd := time.After(200 * time.Millisecond)
drainA:
	for {
		select {
		case ev := <-subA.C:
			if ev.Type == "library.relocated" {
				sawRelocated = true
			}
		case <-waitEnd:
			break drainA
		}
	}
	if !sawRelocated {
		t.Fatal("expected library.relocated WS event on Hub A")
	}
}
