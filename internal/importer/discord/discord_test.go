package discord

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/user1303836/wzyrm/internal/importer"
)

type fakeClock struct {
	mu     sync.Mutex
	now    time.Time
	sleeps []time.Duration
}

func newFakeClock(t time.Time) *fakeClock {
	return &fakeClock{now: t}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Sleep(_ context.Context, d time.Duration) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sleeps = append(c.sleeps, d)
	c.now = c.now.Add(d)
	return nil
}

func (c *fakeClock) Sleeps() []time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]time.Duration, len(c.sleeps))
	copy(out, c.sleeps)
	return out
}

func makeSnowflake(ts time.Time, low22 uint32) string {
	sf := TimeToSnowflake(ts) | uint64(low22&0x3fffff)
	return FormatSnowflake(sf)
}

func TestSnowflakeMathAndInclusiveBounds(t *testing.T) {
	// Precision beyond float64 2^53-1 (9007199254740991)
	raw := "1345678901234567893"
	sf, err := ParseSnowflakeNumber(json.Number(raw))
	if err != nil {
		t.Fatalf("ParseSnowflakeNumber: %v", err)
	}
	if FormatSnowflake(sf) != raw {
		t.Fatalf("lost precision: got %s want %s", FormatSnowflake(sf), raw)
	}
	low := SnowflakeLow22(sf)
	ts := SnowflakeTime(sf)
	rebuilt := makeSnowflake(ts, low)
	if rebuilt != raw {
		t.Fatalf("roundtrip mismatch: got %s want %s", rebuilt, raw)
	}

	after := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	before := time.Date(2026, 3, 2, 12, 30, 0, 0, time.UTC)
	minID, maxID, err := DateBoundsToSnowflakes(after.Format(time.RFC3339), before.Format(time.RFC3339))
	if err != nil {
		t.Fatalf("DateBoundsToSnowflakes: %v", err)
	}

	atAfterMinLow := makeSnowflake(after, 0)
	atBeforeMaxLow := makeSnowflake(before, 0x3fffff)
	justBeforeAfter := makeSnowflake(after.Add(-time.Millisecond), 0x3fffff)
	justAfterBefore := makeSnowflake(before.Add(time.Millisecond), 0)

	if CompareSnowflakes(atAfterMinLow, minID) <= 0 {
		t.Fatalf("inclusive after boundary must be > min_id (%s <= %s)", atAfterMinLow, minID)
	}
	if CompareSnowflakes(justBeforeAfter, minID) > 0 {
		t.Fatalf("1ms before after boundary must be <= min_id")
	}
	if CompareSnowflakes(atBeforeMaxLow, maxID) >= 0 {
		t.Fatalf("inclusive before boundary with max low22 must be < max_id (%s >= %s)", atBeforeMaxLow, maxID)
	}
	if CompareSnowflakes(justAfterBefore, maxID) < 0 {
		t.Fatalf("1ms after before boundary must be >= max_id")
	}

	// Pre-Discord-epoch clamps min_id to 0
	if got := InclusiveAfterToMinID(time.Date(2014, 1, 1, 0, 0, 0, 0, time.UTC)); got != 0 {
		t.Fatalf("expected 0 clamp, got %d", got)
	}

	snap, err := SnapshotMaxID(raw)
	if err != nil {
		t.Fatalf("SnapshotMaxID: %v", err)
	}
	if snap != "1345678901234567894" {
		t.Fatalf("SnapshotMaxID = %s, want 1345678901234567894", snap)
	}
}

func TestBotProbeMessageContentIntentDisabledAndEnabled(t *testing.T) {
	var appFlags atomic.Int64
	appFlags.Store(0)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bot secret-bot-tok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/users/@me":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "9001", "username": "wzyrm-bot", "bot": true,
			})
		case "/applications/@me":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "8001", "name": "My wzyrm Importer", "flags": appFlags.Load(),
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	clk := newFakeClock(time.Date(2026, 3, 19, 12, 0, 0, 0, time.UTC))
	client := NewClient(ClientConfig{
		APIBaseURL: srv.URL,
		HTTPClient: srv.Client(),
		Now:        clk.Now,
		Limiter: NewRateLimiter(RateLimiterConfig{
			Mode:       importer.ModeAPIBot,
			Now:        clk.Now,
			Sleep:      clk.Sleep,
			RandInt63n: func(int64) int64 { return 0 },
		}),
	})
	api := NewAPIProvider(client)

	// Intent disabled -> typed *ErrMessageContentIntentDisabled
	_, err := api.Probe(context.Background(), importer.Credentials{
		Mode:  importer.ModeAPIBot,
		Token: "secret-bot-tok",
	})
	var intentErr *ErrMessageContentIntentDisabled
	if !errors.As(err, &intentErr) {
		t.Fatalf("expected *ErrMessageContentIntentDisabled, got %v", err)
	}
	if intentErr.ApplicationID != "8001" {
		t.Fatalf("ApplicationID = %q", intentErr.ApplicationID)
	}
	if !strings.Contains(intentErr.PortalURL, "/applications/8001/bot") {
		t.Fatalf("PortalURL = %q", intentErr.PortalURL)
	}
	if !strings.Contains(intentErr.InviteURL, "permissions=66560") {
		t.Fatalf("InviteURL = %q", intentErr.InviteURL)
	}
	if !strings.Contains(intentErr.InviteURLPrivateThreads, "permissions=17179935744") {
		t.Fatalf("InviteURLPrivateThreads = %q", intentErr.InviteURLPrivateThreads)
	}

	// Enable GATEWAY_MESSAGE_CONTENT_LIMITED (1<<19) -> succeeds
	appFlags.Store(FlagGatewayMessageContentLimited)
	res, err := api.Probe(context.Background(), importer.Credentials{
		Mode:  importer.ModeAPIBot,
		Token: "secret-bot-tok",
	})
	if err != nil {
		t.Fatalf("Probe with intent enabled failed: %v", err)
	}
	if res.MessageContentEnabled == nil || !*res.MessageContentEnabled {
		t.Fatalf("expected MessageContentEnabled=true")
	}
	if res.ApplicationID != "8001" || !strings.Contains(res.InviteURL, "permissions=66560") {
		t.Fatalf("unexpected ProbeResult: %+v", res)
	}
}

func TestSearchAPI202RetryMaxIDSlicingShortPageAndThreadExclusion(t *testing.T) {
	baseTS := time.Date(2026, 3, 20, 12, 0, 0, 0, time.UTC)
	// Build 3 pages of hits: 25 + 10 (short page < 25!) + 5 + 0, plus a child thread hit on page 1.
	var page1, page2, page3 [][]map[string]any
	for i := 0; i < 25; i++ {
		ts := baseTS.Add(-time.Duration(i) * time.Minute)
		id := makeSnowflake(ts, uint32(100-i))
		cid := "ch1"
		if i == 3 {
			// Child thread hit returned by Discord when querying parent ch1
			cid = "thread99"
		}
		page1 = append(page1, []map[string]any{{
			"id": id, "channel_id": cid, "guild_id": "g1", "hit": true,
			"content": "shader link https://shadertoy.com/view/" + strconv.Itoa(i),
			"timestamp": ts.Format(time.RFC3339),
			"author": map[string]any{"id": "u1", "username": "alice"},
		}})
	}
	for i := 25; i < 35; i++ { // 10 hits (<25, MUST NOT be treated as EOF!)
		ts := baseTS.Add(-time.Duration(i) * time.Minute)
		id := makeSnowflake(ts, uint32(100-i))
		page2 = append(page2, []map[string]any{{
			"id": id, "channel_id": "ch1", "guild_id": "g1", "hit": true,
			"content": "shader link https://shadertoy.com/view/" + strconv.Itoa(i),
			"timestamp": ts.Format(time.RFC3339),
			"author": map[string]any{"id": "u1", "username": "alice"},
		}})
	}
	for i := 35; i < 40; i++ {
		ts := baseTS.Add(-time.Duration(i) * time.Minute)
		id := makeSnowflake(ts, uint32(100-i))
		page3 = append(page3, []map[string]any{{
			"id": id, "channel_id": "ch1", "guild_id": "g1", "hit": true,
			"content": "shader link https://shadertoy.com/view/" + strconv.Itoa(i),
			"timestamp": ts.Format(time.RFC3339),
			"author": map[string]any{"id": "u1", "username": "alice"},
		}})
	}

	var calls atomic.Int32
	var seenQueries []url.Values
	var mu sync.Mutex

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/guilds/g1/messages/search" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		q := r.URL.Query()
		if q.Get("offset") != "" {
			t.Errorf("Search API must NEVER send offset; got %q", q.Get("offset"))
		}
		if q.Get("include_nsfw") != "true" || q.Get("sort_by") != "timestamp" || q.Get("sort_order") != "desc" {
			t.Errorf("missing required search params: %v", q)
		}
		mu.Lock()
		seenQueries = append(seenQueries, q)
		mu.Unlock()

		n := calls.Add(1)
		if n == 1 {
			// First call returns 202 Accepted indexing (code 110000, retry_after=1 -> must clamp to >=2s!)
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 110000, "retry_after": 1.0})
			return
		}
		maxID := q.Get("max_id")
		var hits [][]map[string]any
		switch {
		case maxID == "":
			hits = page1
		case maxID == page1[len(page1)-1][0]["id"]:
			hits = page2
		case maxID == page2[len(page2)-1][0]["id"]:
			hits = page3
		default:
			hits = [][]map[string]any{}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"total_results": 40,
			"messages":      hits,
			"threads": []map[string]any{
				{"id": "thread99", "parent_id": "ch1", "name": "child-thread", "type": 11},
			},
		})
	}))
	defer srv.Close()

	clk := newFakeClock(baseTS)
	rl := NewRateLimiter(RateLimiterConfig{
		Mode:       importer.ModeAPIBot,
		Now:        clk.Now,
		Sleep:      clk.Sleep,
		RandInt63n: func(int64) int64 { return 0 },
	})
	client := NewClient(ClientConfig{
		APIBaseURL: srv.URL,
		HTTPClient: srv.Client(),
		Limiter:    rl,
		Now:        clk.Now,
	})
	api := NewAPIProvider(client)
	creds := importer.Credentials{Mode: importer.ModeAPIBot, Token: "tok"}

	req := importer.PageRequest{
		Scope: importer.ScopeSpec{
			GuildID:        "g1",
			ChannelIDs:     []string{"ch1"},
			IncludeThreads: false, // Must strip thread99 locally!
		},
		Filters: importer.FilterSpec{
			Has: []string{"link"},
		},
		Limit: 25,
	}

	// Page 1: handles 202 retry (sleeping >= 2s), returns 24 items (1 child thread stripped)
	p1, err := api.FetchPage(context.Background(), creds, req)
	if err != nil {
		t.Fatalf("FetchPage 1: %v", err)
	}
	if p1.QueryEngine != importer.QueryEngineSearchAPI {
		t.Fatalf("QueryEngine = %s", p1.QueryEngine)
	}
	if len(p1.Items) != 24 {
		t.Fatalf("page 1 len = %d, want 24 (child thread filtered out)", len(p1.Items))
	}
	if !p1.HasMore || p1.NextCursor == "" {
		t.Fatalf("page 1 expected HasMore=true")
	}
	expectedSnap, _ := SnapshotMaxID(page1[0][0]["id"].(string))
	if p1.SnapshotMaxID != expectedSnap {
		t.Fatalf("SnapshotMaxID = %s, want %s", p1.SnapshotMaxID, expectedSnap)
	}
	sleeps := clk.Sleeps()
	if len(sleeps) == 0 || sleeps[0] < 2*time.Second {
		t.Fatalf("expected 202 sleep >= 2s, got %v", sleeps)
	}

	// Page 2: short page (10 hits < 25) MUST keep HasMore=true!
	req.Cursor = p1.NextCursor
	p2, err := api.FetchPage(context.Background(), creds, req)
	if err != nil {
		t.Fatalf("FetchPage 2: %v", err)
	}
	if len(p2.Items) != 10 {
		t.Fatalf("page 2 len = %d, want 10", len(p2.Items))
	}
	if !p2.HasMore {
		t.Fatalf("short page (<25) MUST NOT be treated as EOF!")
	}

	// Page 3: 5 hits, still HasMore=true until 0 hits returned
	req.Cursor = p2.NextCursor
	p3, err := api.FetchPage(context.Background(), creds, req)
	if err != nil {
		t.Fatalf("FetchPage 3: %v", err)
	}
	if len(p3.Items) != 5 || !p3.HasMore {
		t.Fatalf("page 3: len=%d hasMore=%v", len(p3.Items), p3.HasMore)
	}

	// Page 4: 0 hits -> EOF!
	req.Cursor = p3.NextCursor
	p4, err := api.FetchPage(context.Background(), creds, req)
	if err != nil {
		t.Fatalf("FetchPage 4: %v", err)
	}
	if len(p4.Items) != 0 || p4.HasMore {
		t.Fatalf("page 4 expected EOF (0 items, HasMore=false), got len=%d hasMore=%v", len(p4.Items), p4.HasMore)
	}
}

func TestRateLimit429Retry403Skip401HardStopAndUserPacing(t *testing.T) {
	baseTS := time.Date(2026, 3, 20, 12, 0, 0, 0, time.UTC)
	var rlHits atomic.Int32
	var ch403Hits atomic.Int32
	var ch401Hits atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/channels/ch429/messages":
			if rlHits.Add(1) == 1 {
				w.Header().Set("X-RateLimit-Bucket", "bucketA")
				w.Header().Set("X-RateLimit-Reset-After", "1.5")
				// Bogus wall-clock Reset far in the future — limiter MUST ignore X-RateLimit-Reset!
				w.Header().Set("X-RateLimit-Reset", "9999999999")
				w.Header().Set("Retry-After", "1.5")
				w.WriteHeader(http.StatusTooManyRequests)
				_ = json.NewEncoder(w).Encode(map[string]any{"retry_after": 1.5, "global": false})
				return
			}
			w.Header().Set("X-RateLimit-Bucket", "bucketA")
			w.Header().Set("X-RateLimit-Remaining", "4")
			w.Header().Set("X-RateLimit-Reset-After", "0.5")
			_ = json.NewEncoder(w).Encode([]map[string]any{{
				"id": makeSnowflake(baseTS, 1), "channel_id": "ch429", "content": "ok",
				"timestamp": baseTS.Format(time.RFC3339),
				"author":    map[string]any{"id": "u1", "username": "alice"},
			}})
		case "/channels/ch403/messages":
			ch403Hits.Add(1)
			w.WriteHeader(http.StatusForbidden)
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 50001, "message": "Missing Access"})
		case "/channels/ch401/messages":
			ch401Hits.Add(1)
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "message": "401: Unauthorized"})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	clk := newFakeClock(baseTS)
	rl := NewRateLimiter(RateLimiterConfig{
		Mode:       importer.ModeAPIBot,
		Now:        clk.Now,
		Sleep:      clk.Sleep,
		RandInt63n: func(int64) int64 { return 0 },
	})
	client := NewClient(ClientConfig{
		APIBaseURL: srv.URL,
		HTTPClient: srv.Client(),
		Limiter:    rl,
		Now:        clk.Now,
	})
	api := NewAPIProvider(client)
	creds := importer.Credentials{Mode: importer.ModeAPIBot, Token: "tok"}

	// Fetch across ch403 (skipped once, never hit again) and ch429 (retries after 1.5s, ignores bogus Reset!)
	res, err := api.FetchPage(context.Background(), creds, importer.PageRequest{
		Scope: importer.ScopeSpec{ChannelIDs: []string{"ch403", "ch429"}},
		Limit: 25,
	})
	if err != nil {
		t.Fatalf("FetchPage: %v", err)
	}
	if len(res.Items) != 1 || res.Items[0].Content != "ok" {
		t.Fatalf("unexpected items: %+v", res.Items)
	}
	if len(res.Warnings) == 0 {
		t.Fatal("expected warning for skipped 403 channel")
	}
	// Request ch403 again — permanently skipped without hitting server a second time!
	_, err = api.FetchPage(context.Background(), creds, importer.PageRequest{
		Scope: importer.ScopeSpec{ChannelIDs: []string{"ch403"}},
		Limit: 25,
	})
	if err != nil {
		t.Fatalf("second FetchPage on ch403: %v", err)
	}
	if ch403Hits.Load() != 1 {
		t.Fatalf("ch403 hit %d times, want 1 (permanently skipped)", ch403Hits.Load())
	}

	// Verify sleep respected 1.5s Reset-After (not 9999999999 wall-clock Reset!)
	for _, s := range clk.Sleeps() {
		if s > 5*time.Second {
			t.Fatalf("limiter used wall-clock Reset instead of Reset-After: slept %s", s)
		}
	}

	// 401 hard-stops immediately and blocks subsequent calls without hitting server!
	_, err = api.FetchPage(context.Background(), creds, importer.PageRequest{
		Scope: importer.ScopeSpec{ChannelIDs: []string{"ch401"}},
		Limit: 25,
	})
	if !errors.Is(err, importer.ErrAuthFailed) {
		t.Fatalf("expected ErrAuthFailed, got %v", err)
	}
	_, err = api.FetchPage(context.Background(), creds, importer.PageRequest{
		Scope: importer.ScopeSpec{ChannelIDs: []string{"ch429"}},
		Limit: 25,
	})
	if !errors.Is(err, importer.ErrAuthFailed) {
		t.Fatalf("expected hard-stopped ErrAuthFailed on follow-up call, got %v", err)
	}
	if ch401Hits.Load() != 1 {
		t.Fatalf("ch401 hits = %d, want 1", ch401Hits.Load())
	}

	// Test Cloudflare invalid-request brake & shared 429 exemption + api_user conservative pacing
	uClk := newFakeClock(baseTS)
	uRL := NewRateLimiter(RateLimiterConfig{
		Mode:         importer.ModeAPIUser,
		InvalidLimit: 2,
		Now:          uClk.Now,
		Sleep:        uClk.Sleep,
		RandInt63n:   func(int64) int64 { return 0 },
	})
	if err := uRL.Wait(context.Background(), "r1", "c1", false); err != nil {
		t.Fatal(err)
	}
	if err := uRL.Wait(context.Background(), "r1", "c1", true); err != nil {
		t.Fatal(err)
	}
	if err := uRL.Wait(context.Background(), "r1", "c1", false); err != nil {
		t.Fatal(err)
	}
	uSleeps := uClk.Sleeps()
	if len(uSleeps) != 2 || uSleeps[0] != 600*time.Millisecond || uSleeps[1] != 1500*time.Millisecond {
		t.Fatalf("unexpected api_user pacing sleeps: %v", uSleeps)
	}

	// Shared 429 must NOT count toward invalid-request brake
	sharedHdr := http.Header{"X-RateLimit-Scope": []string{"shared"}}
	uRL.ObserveResponse("r1", "c1", http.StatusTooManyRequests, sharedHdr, 0.1)
	if uRL.InvalidRequestCount() != 0 {
		t.Fatalf("shared 429 must not increment invalid count, got %d", uRL.InvalidRequestCount())
	}
	// Two non-shared 403/429 trip the brake
	uRL.ObserveResponse("r1", "c1", http.StatusForbidden, nil, 0)
	uRL.ObserveResponse("r1", "c1", http.StatusTooManyRequests, nil, 0.1)
	err = uRL.Wait(context.Background(), "r1", "c1", false)
	var brakeErr *importer.ErrInvalidRequestBrake
	if !errors.As(err, &brakeErr) {
		t.Fatalf("expected *ErrInvalidRequestBrake, got %v", err)
	}
}

func TestSearchFallbackToHistoryAndPreviewMaxScanPages(t *testing.T) {
	baseTS := time.Date(2026, 3, 20, 12, 0, 0, 0, time.UTC)
	var histPages atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/guilds/g1/messages/search":
			// Search forbidden -> must auto-fallback to History API
			w.WriteHeader(http.StatusForbidden)
			_ = json.NewEncoder(w).Encode(map[string]any{"message": "Search unavailable"})
		case "/channels/ch1/messages":
			if r.URL.Query().Get("before") != "" && r.URL.Query().Get("after") != "" {
				t.Error("History API must NEVER pass both before and after")
			}
			p := int(histPages.Add(1))
			// Emit 100 non-matching messages per page so max_scan_pages=5 triggers PartialScan!
			msgs := make([]map[string]any, 100)
			for i := 0; i < 100; i++ {
				idx := (p-1)*100 + i
				ts := baseTS.Add(-time.Duration(idx) * time.Second)
				msgs[i] = map[string]any{
					"id":        makeSnowflake(ts, uint32(i)),
					"channel_id": "ch1",
					"content":   "noise message",
					"timestamp": ts.Format(time.RFC3339),
					"author":    map[string]any{"id": "u1", "username": "alice"},
				}
			}
			_ = json.NewEncoder(w).Encode(msgs)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	clk := newFakeClock(baseTS)
	client := NewClient(ClientConfig{
		APIBaseURL: srv.URL,
		HTTPClient: srv.Client(),
		Now:        clk.Now,
		Limiter: NewRateLimiter(RateLimiterConfig{
			Mode:       importer.ModeAPIBot,
			Now:        clk.Now,
			Sleep:      clk.Sleep,
			RandInt63n: func(int64) int64 { return 0 },
		}),
	})
	api := NewAPIProvider(client)

	res, err := api.FetchPage(context.Background(), importer.Credentials{Mode: importer.ModeAPIBot, Token: "tok"}, importer.PageRequest{
		Scope:   importer.ScopeSpec{GuildID: "g1", ChannelIDs: []string{"ch1"}},
		Filters: importer.FilterSpec{Keyword: "needle"},
		Limit:   25,
	})
	if err != nil {
		t.Fatalf("FetchPage fallback: %v", err)
	}
	if res.QueryEngine != importer.QueryEngineHistoryAPI {
		t.Fatalf("QueryEngine = %s, want history_api", res.QueryEngine)
	}
	if !res.PartialScan || !res.HasMore || res.NextCursor == "" {
		t.Fatalf("expected PartialScan=true, HasMore=true after 500 scanned msgs; got %+v", res)
	}
	if res.ScannedCount != 500 || histPages.Load() != 5 {
		t.Fatalf("scanned=%d pages=%d, want 500/5", res.ScannedCount, histPages.Load())
	}
}

func TestCDNExpiryRefreshChunkingFallbackAndSSRFAllowlist(t *testing.T) {
	now := time.Date(2026, 3, 20, 12, 0, 0, 0, time.UTC)
	expiredHex := strconv.FormatInt(now.Add(-2*time.Hour).Unix(), 16)
	liveHex := strconv.FormatInt(now.Add(12*time.Hour).Unix(), 16)

	var refreshChunks []int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/attachments/refresh-urls":
			var body refreshURLsRequest
			_ = json.NewDecoder(r.Body).Decode(&body)
			refreshChunks = append(refreshChunks, len(body.AttachmentURLs))
			var out []map[string]string
			for _, u := range body.AttachmentURLs {
				if strings.Contains(u, "miss_fallback") {
					continue
				}
				out = append(out, map[string]string{
					"original":  u,
					"refreshed": strings.Replace(u, "ex="+expiredHex, "ex="+liveHex, 1),
				})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"refreshed_urls": out})
		case "/channels/c1/messages/m1":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "m1", "channel_id": "c1",
				"attachments": []map[string]any{{
					"id":       "a9",
					"filename": "miss_fallback.png",
					"url":      "https://cdn.discordapp.com/attachments/c1/a9/miss_fallback.png?ex=" + liveHex,
				}},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	clk := newFakeClock(now)
	client := NewClient(ClientConfig{
		APIBaseURL: srv.URL,
		HTTPClient: srv.Client(),
		Now:        clk.Now,
		Limiter: NewRateLimiter(RateLimiterConfig{
			Mode:       importer.ModeAPIBot,
			Now:        clk.Now,
			Sleep:      clk.Sleep,
			RandInt63n: func(int64) int64 { return 0 },
		}),
	})
	api := NewAPIProvider(client)
	creds := importer.Credentials{Mode: importer.ModeAPIBot, Token: "tok"}

	// Batch refresh 55 URLs -> chunks of 50 + 5
	urls := make([]string, 55)
	for i := range urls {
		urls[i] = fmt.Sprintf("https://cdn.discordapp.com/attachments/1/%d/f.png?ex=%s", i, expiredHex)
	}
	refreshed, err := api.RefreshCDNURLs(context.Background(), creds, urls)
	if err != nil {
		t.Fatalf("RefreshCDNURLs: %v", err)
	}
	if len(refreshed) != 55 {
		t.Fatalf("refreshed count = %d, want 55", len(refreshed))
	}
	if len(refreshChunks) != 2 || refreshChunks[0] != 50 || refreshChunks[1] != 5 {
		t.Fatalf("chunk sizes = %v, want [50 5]", refreshChunks)
	}

	// Single-message GET fallback when refresh-urls doesn't return the URL
	expURL := "https://cdn.discordapp.com/attachments/c1/a9/miss_fallback.png?ex=" + expiredHex
	ds, err := api.ResolveAttachment(context.Background(), creds,
		importer.NormalizedMessage{ID: "m1", ChannelID: "c1"},
		importer.NormalizedAttachment{ID: "a9", Filename: "miss_fallback.png", URL: expURL, BaseURL: StripCDNQuery(expURL), MediaStatus: importer.MediaStatusCDNExpired},
	)
	if err != nil {
		t.Fatalf("ResolveAttachment fallback: %v", err)
	}
	if !strings.Contains(ds.URL, "ex="+liveHex) {
		t.Fatalf("expected refreshed URL from GET fallback, got %s", ds.URL)
	}

	// Strict CDN allowlist rejects non-Discord and loopback hosts
	for _, bad := range []string{
		"https://evil.example.com/payload.png",
		"http://cdn.discordapp.com/attachments/1/2/a.png",
		"https://127.0.0.1/secret",
		"https://cdn.discordapp.com.evil.com/a.png",
	} {
		if IsAllowedCDNURL(bad) {
			t.Fatalf("expected %q to be disallowed", bad)
		}
	}
	if !IsAllowedCDNURL("https://media.discordapp.net/attachments/1/2/a.png?ex=" + liveHex) {
		t.Fatal("expected media.discordapp.net to be allowed")
	}
}

func TestArchiveDCEWithLocalMediaAndPathTraversalRejection(t *testing.T) {
	tmp := t.TempDir()
	mediaDir := filepath.Join(tmp, "general_Files")
	if err := os.MkdirAll(mediaDir, 0o755); err != nil {
		t.Fatal(err)
	}
	imgBytes := []byte("fake-png-content-12345")
	if err := os.WriteFile(filepath.Join(mediaDir, "photo.png"), imgBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	// Create an outside file + an escaping symlink inside general_Files/
	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("TOP-SECRET"), 0o644); err != nil {
		t.Fatal(err)
	}
	escapeLink := filepath.Join(mediaDir, "escape.png")
	if err := os.Symlink(outside, escapeLink); err != nil {
		t.Fatal(err)
	}

	dceJSON := `{
		"guild": {"id": "10", "name": "Studio"},
		"channel": {"id": "20", "type": "GuildTextChat", "categoryId": "30", "category": "Design", "name": "inspo"},
		"messages": [
			{
				"id": "1345678901234567890",
				"type": "Default",
				"timestamp": "2026-03-01T10:00:00Z",
				"isPinned": true,
				"content": "Safe local media with Windows path",
				"author": {"id": "u1", "name": "alice", "nickname": "Alice", "isBot": false},
				"attachments": [
					{"id": "a1", "url": "general_Files\\photo.png", "fileName": "photo.png", "fileSizeBytes": 22},
					{"id": "a2", "url": "../../etc/passwd", "fileName": "passwd", "fileSizeBytes": 100},
					{"id": "a3", "url": "general_Files/escape.png", "fileName": "escape.png", "fileSizeBytes": 10}
				],
				"embeds": [{"title": "Shadertoy", "url": "https://shadertoy.com/view/1"}],
				"stickers": [{"id": "s1", "name": "wave", "sourceUrl": "https://media.discordapp.net/stickers/s1.png"}],
				"reactions": [{"emoji": {"id": "", "name": "🔥"}, "count": 3}]
			}
		]
	}`
	exportPath := filepath.Join(tmp, "inspo.json")
	if err := os.WriteFile(exportPath, []byte(dceJSON), 0o644); err != nil {
		t.Fatal(err)
	}

	ap := NewArchiveProvider(NewClient(ClientConfig{}))
	creds := importer.Credentials{Mode: importer.ModeArchiveJSON, ArchivePath: exportPath}

	probe, err := ap.Probe(context.Background(), creds)
	if err != nil {
		t.Fatalf("Probe DCE: %v", err)
	}
	if probe.Format != FormatDCEJSON || !probe.HasLocalMedia || probe.MessageCountEstimate != 1 {
		t.Fatalf("unexpected DCE probe: %+v", probe)
	}
	if len(probe.Warnings) < 2 {
		t.Fatalf("expected warnings for traversal and escaping symlink, got %v", probe.Warnings)
	}

	page, err := ap.FetchPage(context.Background(), creds, importer.PageRequest{Limit: 25})
	if err != nil {
		t.Fatalf("FetchPage DCE: %v", err)
	}
	if len(page.Items) != 1 {
		t.Fatalf("expected 1 message, got %d", len(page.Items))
	}
	msg := page.Items[0]
	if !msg.Pinned || len(msg.Reactions) != 1 || len(msg.Stickers) != 1 || len(msg.Embeds) != 1 {
		t.Fatalf("DCE metadata missing: %+v", msg)
	}

	// Safe attachment resolves and streams cleanly via os.OpenRoot
	ds, err := ap.ResolveAttachment(context.Background(), creds, msg, msg.Attachments[0])
	if err != nil {
		t.Fatalf("ResolveAttachment safe: %v", err)
	}
	rc, _, _, err := ds.Open(context.Background())
	if err != nil {
		t.Fatalf("ds.Open safe: %v", err)
	}
	gotBytes, _ := io.ReadAll(rc)
	rc.Close()
	if !bytes.Equal(gotBytes, imgBytes) {
		t.Fatalf("read bytes = %q, want %q", gotBytes, imgBytes)
	}

	// Path traversal ../../etc/passwd MUST be rejected with ErrUnsafePath
	if _, err := ap.ResolveAttachment(context.Background(), creds, msg, msg.Attachments[1]); !errors.Is(err, importer.ErrUnsafePath) {
		t.Fatalf("expected ErrUnsafePath for ../../etc/passwd, got %v", err)
	}

	// Escaping symlink MUST be rejected with ErrUnsafePath via os.OpenRoot
	if _, err := ap.ResolveAttachment(context.Background(), creds, msg, msg.Attachments[2]); !errors.Is(err, importer.ErrUnsafePath) {
		t.Fatalf("expected ErrUnsafePath for escaping symlink, got %v", err)
	}
}

func TestArchivePageAttachmentRefreshIsBatchLocal(t *testing.T) {
	export := filepath.Join(t.TempDir(), "export.json")
	const original = "https://cdn.discordapp.com/attachments/55/123456/art.png?ex=1"
	data := `[{"id":"1345678901234567891","channel_id":"55","content":"art",
		"attachments":[{"id":"123456","filename":"art.png","url":"` + original + `"}]}]`
	if err := os.WriteFile(export, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	provider := NewArchiveProvider(nil)
	creds := importer.Credentials{Mode: importer.ModeArchiveJSON, ArchivePath: export}
	fetch := func() *importer.NormalizedAttachment {
		t.Helper()
		page, err := provider.FetchPage(t.Context(), creds, importer.PageRequest{})
		if err != nil || len(page.Items) != 1 || len(page.Items[0].Attachments) != 1 {
			t.Fatalf("archive page = %+v, err = %v", page, err)
		}
		return &page.Items[0].Attachments[0]
	}
	first := fetch()
	first.URL = "https://cdn.discordapp.com/attachments/55/123456/art.png?ex=ffffffff"
	first.MediaStatus = importer.MediaStatusCDNLive
	first.RefreshAttempted = true
	if next := fetch(); next.URL != original || next.MediaStatus != importer.MediaStatusCDNExpired || next.RefreshAttempted {
		t.Fatalf("second import inherited a previous batch's refresh: %+v", next)
	}
}

func TestArchiveDiscrubZipMediaSymlinkAndZipBombRejection(t *testing.T) {
	tmp := t.TempDir()
	zipPath := filepath.Join(tmp, "discrub_export.zip")

	f, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)

	writeZip := func(name string, mode os.FileMode, content []byte) {
		h := &zip.FileHeader{Name: name, Method: zip.Deflate}
		h.SetMode(mode)
		w, err := zw.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(content); err != nil {
			t.Fatal(err)
		}
	}

	page1 := `[{"id":"1345678901234567891","channel_id":"55","guild_id":"66","content":"pic + unmapped","timestamp":"2026-03-01T10:00:00Z","author":{"id":"u1","username":"alice"},"attachments":[{"id":"att1","filename":"art.png","url":"https://cdn.discordapp.com/attachments/55/att1/art.png"},{"id":"att2","filename":"missing.png","url":"https://cdn.discordapp.com/attachments/55/att2/missing.png"}]}]`
	writeZip("general_page_1.json", 0o644, []byte(page1))
	writeZip("general_media/0_art.png", 0o644, []byte("PNG-BYTES"))
	writeZip("general_media/symlink.png", os.ModeSymlink|0o777, []byte("/etc/passwd"))
	// Oversized file to trigger zip-bomb limit when MaxZipEntryBytes=1024
	writeZip("general_media/bomb_att3.bin", 0o644, bytes.Repeat([]byte("A"), 4096))
	page2 := `[{"id":"1345678901234567892","channel_id":"55","guild_id":"66","content":"bomb","timestamp":"2026-03-01T11:00:00Z","author":{"id":"u1","username":"alice"},"attachments":[{"id":"att3","filename":"bomb_att3.bin","url":"https://cdn.discordapp.com/attachments/55/att3/bomb_att3.bin"}]}]`
	writeZip("general_page_2.json", 0o644, []byte(page2))

	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	f.Close()

	ap := NewArchiveProvider(NewClient(ClientConfig{}))
	ap.MaxZipEntryBytes = 1024
	creds := importer.Credentials{Mode: importer.ModeArchiveJSON, ArchivePath: zipPath}

	probe, err := ap.Probe(context.Background(), creds)
	if err != nil {
		t.Fatalf("Probe Discrub ZIP: %v", err)
	}
	if probe.Format != FormatDiscrubZIP || probe.MessageCountEstimate != 2 || !probe.HasLocalMedia {
		t.Fatalf("unexpected Discrub probe: %+v", probe)
	}

	page, err := ap.FetchPage(context.Background(), creds, importer.PageRequest{Limit: 25})
	if err != nil {
		t.Fatalf("FetchPage Discrub: %v", err)
	}
	// Newest-first: page.Items[0] is att3 (bomb), page.Items[1] is att1 (matched) + att2 (unmapped)
	bombMsg := page.Items[0]
	artMsg := page.Items[1]

	// Matched ZIP media streams cleanly
	ds, err := ap.ResolveAttachment(context.Background(), creds, artMsg, artMsg.Attachments[0])
	if err != nil {
		t.Fatalf("ResolveAttachment zip art: %v", err)
	}
	rc, _, _, err := ds.Open(context.Background())
	if err != nil {
		t.Fatalf("ds.Open zip art: %v", err)
	}
	data, _ := io.ReadAll(rc)
	rc.Close()
	if string(data) != "PNG-BYTES" {
		t.Fatalf("zip media = %q, want PNG-BYTES", data)
	}

	// Unmapped attachment fell back to remote CDN URL
	if artMsg.Attachments[1].MediaStatus != importer.MediaStatusCDNLive || artMsg.Attachments[1].ZipEntryPath != "" {
		t.Fatalf("expected unmapped attachment fallback to CDN, got %+v", artMsg.Attachments[1])
	}

	// Oversized ZIP entry (zip bomb) MUST be rejected with ErrUnsafePath!
	bombDS, err := ap.ResolveAttachment(context.Background(), creds, bombMsg, bombMsg.Attachments[0])
	if err != nil {
		t.Fatalf("ResolveAttachment bomb metadata: %v", err)
	}
	if rc2, _, _, openErr := bombDS.Open(context.Background()); !errors.Is(openErr, importer.ErrUnsafePath) {
		if rc2 != nil {
			rc2.Close()
		}
		t.Fatalf("expected ErrUnsafePath for zip bomb, got %v", openErr)
	}
}

func TestArchiveDataPackageZipAndOptionalBotCDNRefresh(t *testing.T) {
	now := time.Date(2026, 3, 20, 12, 0, 0, 0, time.UTC)
	expiredHex := strconv.FormatInt(now.Add(-48*time.Hour).Unix(), 16)
	liveHex := strconv.FormatInt(now.Add(24*time.Hour).Unix(), 16)
	expiredURL := "https://cdn.discordapp.com/attachments/777/888/old.png?ex=" + expiredHex

	tmp := t.TempDir()
	zipPath := filepath.Join(tmp, "package.zip")
	f, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	add := func(name, content string) {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(content))
	}
	add("account/user.json", `{"id":"42","username":"me_user","global_name":"Me"}`)
	add("messages/index.json", `{"777":"general in Solo Server","888":"DM with bob"}`)
	add("messages/c777/channel.json", `{"id":"777","type":"GUILD_TEXT","name":"general","guild":{"id":"100","name":"Solo Server"}}`)
	add("messages/c777/messages.json", fmt.Sprintf(`[{"ID":1345678901234567895,"Timestamp":"2026-03-01 10:00:00","Contents":"hello from json","Attachments":"%s"}]`, expiredURL))
	add("messages/c888/channel.json", `{"id":"888","type":1,"recipients":["42","99"]}`)
	add("messages/c888/messages.csv", "ID,Timestamp,Contents,Attachments\n1345678901234567896,2026-03-02 11:00:00,'=SUM(1+2),\n")
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	f.Close()

	// Mock Bot token refresh endpoint
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/attachments/refresh-urls" && r.Header.Get("Authorization") == "Bot bot-refresh-tok" {
			var body refreshURLsRequest
			_ = json.NewDecoder(r.Body).Decode(&body)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"refreshed_urls": []map[string]string{{
					"original":  body.AttachmentURLs[0],
					"refreshed": strings.Replace(body.AttachmentURLs[0], "ex="+expiredHex, "ex="+liveHex, 1),
				}},
			})
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()

	clk := newFakeClock(now)
	client := NewClient(ClientConfig{
		APIBaseURL: srv.URL,
		HTTPClient: srv.Client(),
		Now:        clk.Now,
		Limiter: NewRateLimiter(RateLimiterConfig{
			Mode:       importer.ModeAPIBot,
			Now:        clk.Now,
			Sleep:      clk.Sleep,
			RandInt63n: func(int64) int64 { return 0 },
		}),
	})
	ap := NewArchiveProvider(client)
	creds := importer.Credentials{Mode: importer.ModeArchiveJSON, ArchivePath: zipPath}

	probe, err := ap.Probe(context.Background(), creds)
	if err != nil {
		t.Fatalf("Probe Data Package: %v", err)
	}
	if probe.Format != FormatDiscordDataPackage || probe.MessageCountEstimate != 2 || probe.ExpiredAttachmentEstimate != 1 {
		t.Fatalf("unexpected Data Package probe: %+v", probe)
	}
	hasSelfWarn := false
	for _, w := range probe.Warnings {
		if strings.Contains(strings.ToLower(w), "only messages sent by your own account") {
			hasSelfWarn = true
		}
	}
	if !hasSelfWarn {
		t.Fatalf("missing self-only warning in %v", probe.Warnings)
	}

	page, err := ap.FetchPage(context.Background(), creds, importer.PageRequest{Limit: 25})
	if err != nil {
		t.Fatalf("FetchPage Data Package: %v", err)
	}
	// CSV Excel escape '=SUM(1+2) stripped to =SUM(1+2)
	if page.Items[0].Content != "=SUM(1+2)" {
		t.Fatalf("CSV content = %q, want \"=SUM(1+2)\"", page.Items[0].Content)
	}
	jsonMsg := page.Items[1]
	if jsonMsg.ID != "1345678901234567895" {
		t.Fatalf("64-bit JSON ID lost precision: %q", jsonMsg.ID)
	}

	// Without RefreshToken -> ErrAttachmentExpired
	if _, err := ap.ResolveAttachment(context.Background(), creds, jsonMsg, jsonMsg.Attachments[0]); !errors.Is(err, importer.ErrAttachmentExpired) {
		t.Fatalf("expected ErrAttachmentExpired without RefreshToken, got %v", err)
	}
	// With RefreshToken -> refreshed cleanly via Bot token!
	creds.RefreshToken = "bot-refresh-tok"
	ds, err := ap.ResolveAttachment(context.Background(), creds, jsonMsg, jsonMsg.Attachments[0])
	if err != nil {
		t.Fatalf("ResolveAttachment with RefreshToken: %v", err)
	}
	if !strings.Contains(ds.URL, "ex="+liveHex) {
		t.Fatalf("expected refreshed URL, got %s", ds.URL)
	}
}

func TestArchiveSecondSkinAllFourVariantsAndPrecision(t *testing.T) {
	now := time.Date(2026, 3, 20, 12, 0, 0, 0, time.UTC)
	expiredHex := strconv.FormatInt(now.Add(-24*time.Hour).Unix(), 16)
	ap := NewArchiveProvider(NewClient(ClientConfig{Now: func() time.Time { return now }}))

	// 1. full-list with unquoted 64-bit message_id (> 2^53), Python Embed repr, MessageReference repr, jump_url
	fullList := fmt.Sprintf(`[
		{
			"message_id": 1345678901234567893,
			"author": "alice",
			"author_id": 987654321012345679,
			"content": "check this out",
			"timestamp": "2026-03-01T10:00:00Z",
			"jump_url": "https://discord.com/channels/111111111111111111/222222222222222222/1345678901234567893",
			"attachments": ["https://cdn.discordapp.com/attachments/222/333/clip.mp4?ex=%s"],
			"embeds": ["<discord.embeds.Embed object at 0x7f1234abcd00>"],
			"reference": "<MessageReference message_id=1345678901234567800 channel_id=222222222222222222 guild_id=111111111111111111>"
		}
	]`, expiredHex)

	fullMap := `{
		"1345678901234567897": {
			"message_id": 1345678901234567897,
			"author": "bob",
			"content": "from full-map",
			"jump_url": "https://discord.com/channels/@me/555555555555555555/1345678901234567897"
		}
	}`
	simpleList := `[{"author": "carol", "content": "simple list entry", "timestamp": "2026-03-02T09:00:00Z"}]`
	simpleMap := `{"1345678901234567899": "simple map text"}`

	tmp := t.TempDir()

	// Verify full-list deeply
	p1 := filepath.Join(tmp, "full_list.json")
	_ = os.WriteFile(p1, []byte(fullList), 0o644)
	probe, err := ap.Probe(context.Background(), importer.Credentials{Mode: importer.ModeArchiveJSON, ArchivePath: p1})
	if err != nil {
		t.Fatalf("Probe second-skin full-list: %v", err)
	}
	if probe.Format != FormatSecondSkin || probe.ExpiredAttachmentEstimate != 1 {
		t.Fatalf("unexpected second-skin probe: %+v", probe)
	}
	if len(probe.Warnings) < 2 {
		t.Fatalf("expected warnings for lost embeds and expired URLs, got %v", probe.Warnings)
	}
	page, err := ap.FetchPage(context.Background(), importer.Credentials{Mode: importer.ModeArchiveJSON, ArchivePath: p1}, importer.PageRequest{Limit: 10})
	if err != nil {
		t.Fatalf("FetchPage second-skin: %v", err)
	}
	m := page.Items[0]
	if m.ID != "1345678901234567893" || m.Author.ID != "987654321012345679" {
		t.Fatalf("64-bit IDs corrupted: msg=%q author=%q", m.ID, m.Author.ID)
	}
	if m.GuildID != "111111111111111111" || m.ChannelID != "222222222222222222" {
		t.Fatalf("jump_url extraction failed: guild=%q chan=%q", m.GuildID, m.ChannelID)
	}
	if len(m.Embeds) != 0 {
		t.Fatalf("Python repr embed should be ignored, got %+v", m.Embeds)
	}
	if m.ReplyTo == nil || m.ReplyTo.MessageID != "1345678901234567800" || m.ReplyTo.ChannelID != "222222222222222222" {
		t.Fatalf("MessageReference parse failed: %+v", m.ReplyTo)
	}

	// Verify full-map, list (objects AND plain string arrays), map variants
	plainStringList := `["first plain string message", "second plain string message"]`
	for name, body := range map[string]string{
		"full_map.json":          fullMap,
		"simple_list.json":       simpleList,
		"simple_map.json":        simpleMap,
		"plain_string_list.json": plainStringList,
	} {
		fp := filepath.Join(tmp, name)
		_ = os.WriteFile(fp, []byte(body), 0o644)
		pr, err := ap.Probe(context.Background(), importer.Credentials{Mode: importer.ModeArchiveJSON, ArchivePath: fp})
		if err != nil {
			t.Fatalf("Probe %s: %v", name, err)
		}
		wantCount := 1
		if name == "plain_string_list.json" {
			wantCount = 2
		}
		if pr.Format != FormatSecondSkin || pr.MessageCountEstimate != wantCount {
			t.Fatalf("Probe %s unexpected: %+v", name, pr)
		}
	}
}

func TestBotThreadDiscoveryFallbackDeduplicationAndUserDMSearch(t *testing.T) {
	baseTS := time.Date(2026, 3, 20, 12, 0, 0, 0, time.UTC)
	var sawAudioAsSound atomic.Bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		switch r.URL.Path {
		case "/guilds/g1/channels":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"id": "cat1", "name": "Projects", "type": 4, "position": 0},
				{"id": "ch1", "guild_id": "g1", "parent_id": "cat1", "name": "audio", "type": 0, "position": 1},
			})
		case "/guilds/g1/threads/active":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"threads": []map[string]any{
					{"id": "t1", "parent_id": "ch1", "guild_id": "g1", "name": "active-thread", "type": 11},
				},
			})
		case "/channels/ch1/threads/archived/public":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"threads": []map[string]any{
					// Duplicate of t1 (must be deduplicated!) + new t2
					{"id": "t1", "parent_id": "ch1", "guild_id": "g1", "name": "active-thread", "type": 11},
					{"id": "t2", "parent_id": "ch1", "guild_id": "g1", "name": "pub-archived", "type": 11, "thread_metadata": map[string]any{"archived": true}},
				},
				"has_more": false,
			})
		case "/channels/ch1/threads/archived/private":
			// 403 -> must fall back to /users/@me/threads/archived/private
			w.WriteHeader(http.StatusForbidden)
			_ = json.NewEncoder(w).Encode(map[string]any{"message": "Missing MANAGE_THREADS"})
		case "/channels/ch1/users/@me/threads/archived/private":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"threads": []map[string]any{
					{"id": "t3", "parent_id": "ch1", "guild_id": "g1", "name": "joined-private", "type": 12, "thread_metadata": map[string]any{"archived": true}},
				},
				"has_more": false,
			})
		case "/users/@me":
			if auth != "raw-user-token" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "u42", "username": "human", "global_name": "Human"})
		case "/users/@me/guilds":
			_ = json.NewEncoder(w).Encode([]map[string]any{})
		case "/users/@me/channels":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"id": "dm1", "type": 1, "recipients": []map[string]any{{"id": "u2", "username": "bob", "global_name": "Bob"}}},
			})
		case "/channels/dm1/messages/search":
			if r.URL.Query().Get("has") == "sound" {
				sawAudioAsSound.Store(true)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"total_results": 1,
				"messages": [][]map[string]any{{
					{
						"id": makeSnowflake(baseTS, 5), "channel_id": "dm1", "hit": true,
						"content": "stem bounce", "timestamp": baseTS.Format(time.RFC3339),
						"author":      map[string]any{"id": "u2", "username": "bob"},
						"attachments": []map[string]any{{"id": "a1", "filename": "loop.wav", "content_type": "audio/wav", "url": "https://cdn.discordapp.com/attachments/dm1/a1/loop.wav"}},
					},
				}},
			})
		case "/channels/ch1/messages":
			_ = json.NewEncoder(w).Encode([]map[string]any{{
				"id": makeSnowflake(baseTS, 9), "channel_id": "ch1", "guild_id": "g1",
				"content": "https://wzyrm.com", "timestamp": baseTS.Format(time.RFC3339),
				"author":    map[string]any{"id": "u1", "username": "alice"},
				"reactions": []map[string]any{{"count": 4, "emoji": map[string]any{"name": "🔥"}}},
			}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	clk := newFakeClock(baseTS)
	rlFactory := func(mode string) *RateLimiter {
		return NewRateLimiter(RateLimiterConfig{
			Mode:       mode,
			Now:        clk.Now,
			Sleep:      clk.Sleep,
			RandInt63n: func(int64) int64 { return 0 },
		})
	}
	client := NewClient(ClientConfig{
		APIBaseURL:     srv.URL,
		HTTPClient:     srv.Client(),
		LimiterFactory: rlFactory,
		Now:            clk.Now,
	})
	provider := NewProvider(client)

	// 1. Bot thread discovery with deduplication + private archived 403 fallback
	botCreds := importer.Credentials{Mode: importer.ModeAPIBot, Token: "bot-tok"}
	tree, err := provider.ListGuildContainers(context.Background(), botCreds, "g1", true)
	if err != nil {
		t.Fatalf("ListGuildContainers: %v", err)
	}
	if len(tree.Categories) != 1 || len(tree.Channels) != 1 || len(tree.Channels[0].Threads) != 3 {
		t.Fatalf("expected 1 cat, 1 chan, 3 deduplicated threads; got %+v", tree)
	}

	// 2. ExhaustiveScan forces History API and preserves reactions
	exRes, err := provider.FetchPage(context.Background(), botCreds, importer.PageRequest{
		Scope:   importer.ScopeSpec{GuildID: "g1", ChannelIDs: []string{"ch1"}},
		Filters: importer.FilterSpec{Has: []string{"link"}},
		Options: importer.ImportOptions{ExhaustiveScan: true},
	})
	if err != nil {
		t.Fatalf("ExhaustiveScan FetchPage: %v", err)
	}
	if exRes.QueryEngine != importer.QueryEngineHistoryAPI || len(exRes.Items) != 1 || len(exRes.Items[0].Reactions) != 1 {
		t.Fatalf("ExhaustiveScan unexpected result: %+v", exRes)
	}

	// 3. api_user Probe + ListSources (DMs) + DM Search API (has:audio -> has=sound)
	userCreds := importer.Credentials{Mode: importer.ModeAPIUser, Token: "raw-user-token"}
	uProbe, err := provider.Probe(context.Background(), userCreds)
	if err != nil {
		t.Fatalf("User Probe: %v", err)
	}
	if uProbe.Account == nil || uProbe.Account.Username != "human" {
		t.Fatalf("unexpected user probe: %+v", uProbe)
	}
	src, err := provider.ListSources(context.Background(), userCreds)
	if err != nil || len(src.DMs) != 1 || src.DMs[0].Name != "Bob" {
		t.Fatalf("ListSources DMs failed: err=%v dms=%+v", err, src.DMs)
	}
	dmRes, err := provider.FetchPage(context.Background(), userCreds, importer.PageRequest{
		Scope:   importer.ScopeSpec{DMChannelIDs: []string{"dm1"}},
		Filters: importer.FilterSpec{Has: []string{"audio"}},
	})
	if err != nil {
		t.Fatalf("DM Search FetchPage: %v", err)
	}
	if dmRes.QueryEngine != importer.QueryEngineSearchAPI || len(dmRes.Items) != 1 || !sawAudioAsSound.Load() {
		t.Fatalf("DM Search unexpected: engine=%s len=%d sawSound=%v", dmRes.QueryEngine, len(dmRes.Items), sawAudioAsSound.Load())
	}

	// 4. Capabilities check matches frozen contract (all 3 modes enabled)
	caps := provider.Capabilities()
	if caps.ID != "discord" || len(caps.Modes) != 3 {
		t.Fatalf("unexpected capabilities: %+v", caps)
	}
	for _, m := range caps.Modes {
		if !m.Enabled {
			t.Fatalf("mode %s should be enabled", m.ID)
		}
	}
}

func TestSnowflakeOverflowClampingAndInvertedRange(t *testing.T) {
	farFuture := time.Date(2200, 1, 1, 0, 0, 0, 0, time.UTC)
	if got := TimeToSnowflake(farFuture); got != math.MaxUint64 {
		t.Fatalf("TimeToSnowflake(2200) = %d, want math.MaxUint64", got)
	}
	if got := InclusiveBeforeToMaxID(farFuture); got != math.MaxUint64 {
		t.Fatalf("InclusiveBeforeToMaxID(2200) = %d, want math.MaxUint64", got)
	}
	if _, _, err := DateBoundsToSnowflakes("2026-05-01T00:00:00Z", "2026-04-01T00:00:00Z"); err == nil {
		t.Fatal("expected DateBoundsToSnowflakes to reject inverted range")
	}
}

func TestSSRFDialerStaysActiveWhenExtraHostsSetAndTokenControlCharsRejected(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	// extraHosts contains a DIFFERENT host -> loopback 127.0.0.1 MUST still be blocked by safeDialContext!
	clientBlocked := NewSSRFHTTPClient(false, []string{"other-test-host.invalid"})
	if resp, err := clientBlocked.Get(srv.URL); err == nil {
		resp.Body.Close()
		t.Fatal("expected SSRF dialer to block loopback when loopback is not in extraHosts")
	} else if !errors.Is(err, importer.ErrDisallowedHost) {
		t.Fatalf("expected ErrDisallowedHost, got %v", err)
	}

	// Token with CR/LF/control chars must be rejected before making any HTTP call.
	apiClient := NewClient(ClientConfig{APIBaseURL: srv.URL, HTTPClient: srv.Client()})
	for _, badTok := range []string{"abc\r\nX-Injected: 1", "abc\ndef", "abc\x00def"} {
		if _, err := apiClient.Probe(context.Background(), importer.ModeAPIBot, badTok); !errors.Is(err, importer.ErrAuthFailed) {
			t.Fatalf("expected ErrAuthFailed for control-char token %q, got %v", badTok, err)
		}
	}
}

func TestRateLimiterNamespacedForbiddenAndProbeRecovery(t *testing.T) {
	baseTS := time.Date(2026, 3, 20, 12, 0, 0, 0, time.UTC)
	var authOK atomic.Bool
	authOK.Store(true)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !authOK.Load() {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/users/@me":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "b1", "username": "bot", "bot": true})
		case "/applications/@me":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "a1", "flags": FlagGatewayMessageContent})
		case "/guilds/g1/channels":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"id": "ch1", "guild_id": "g1", "name": "general", "type": 0},
			})
		case "/guilds/g1/threads/active":
			_ = json.NewEncoder(w).Encode(map[string]any{"threads": []any{}})
		case "/channels/ch1/threads/archived/public":
			// 403 on threads MUST NOT block reading messages in ch1!
			w.WriteHeader(http.StatusForbidden)
			_ = json.NewEncoder(w).Encode(map[string]any{"message": "Missing thread perm"})
		case "/channels/ch1/messages":
			_ = json.NewEncoder(w).Encode([]map[string]any{{
				"id": makeSnowflake(baseTS, 1), "channel_id": "ch1", "content": "readable!",
				"timestamp": baseTS.Format(time.RFC3339),
				"author":    map[string]any{"id": "u1", "username": "alice"},
			}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	clk := newFakeClock(baseTS)
	client := NewClient(ClientConfig{
		APIBaseURL: srv.URL,
		HTTPClient: srv.Client(),
		Now:        clk.Now,
		LimiterFactory: func(mode string) *RateLimiter {
			return NewRateLimiter(RateLimiterConfig{
				Mode:       mode,
				Now:        clk.Now,
				Sleep:      clk.Sleep,
				RandInt63n: func(int64) int64 { return 0 },
			})
		},
	})
	api := NewAPIProvider(client)
	creds := importer.Credentials{Mode: importer.ModeAPIBot, Token: "bot-token"}

	// 1. Thread listing hits 403 on ch1 -> marks "threads:ch1" only
	if _, err := api.ListGuildContainers(context.Background(), creds, "g1", true); err != nil {
		t.Fatalf("ListGuildContainers: %v", err)
	}
	// History read on ch1 MUST still succeed!
	res, err := api.FetchPage(context.Background(), creds, importer.PageRequest{
		Scope: importer.ScopeSpec{ChannelIDs: []string{"ch1"}},
	})
	if err != nil {
		t.Fatalf("FetchPage after thread 403: %v", err)
	}
	if len(res.Items) != 1 || res.Items[0].Content != "readable!" {
		t.Fatalf("thread 403 poisoned message reading: %+v", res.Items)
	}

	// 2. 401 hard-stops FetchPage, then fixing auth & calling Probe recovers cleanly!
	authOK.Store(false)
	if _, err := api.FetchPage(context.Background(), creds, importer.PageRequest{
		Scope: importer.ScopeSpec{ChannelIDs: []string{"ch1"}},
	}); !errors.Is(err, importer.ErrAuthFailed) {
		t.Fatalf("expected ErrAuthFailed, got %v", err)
	}
	rl := client.LimiterFor(creds.Mode, creds.Token)
	invalidBefore := rl.InvalidRequestCount()
	authOK.Store(true)
	if _, err := api.Probe(context.Background(), creds); err != nil {
		t.Fatalf("Probe recovery failed: %v", err)
	}
	if rl.InvalidRequestCount() < invalidBefore {
		t.Fatal("Probe must preserve invalidReqs rolling window for Cloudflare brake")
	}
	res2, err := api.FetchPage(context.Background(), creds, importer.PageRequest{
		Scope: importer.ScopeSpec{ChannelIDs: []string{"ch1"}},
	})
	if err != nil || len(res2.Items) != 1 {
		t.Fatalf("FetchPage after Probe recovery failed: err=%v len=%d", err, len(res2.Items))
	}
}

func TestForumChannelSkippedAndParentWithExplicitThreadIDsAndPage2Threads(t *testing.T) {
	baseTS := time.Date(2026, 3, 20, 12, 0, 0, 0, time.UTC)
	var forumDirectHit atomic.Bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/guilds/g1/channels":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"id": "ch_text", "guild_id": "g1", "name": "general", "type": 0, "position": 0},
				{"id": "ch_forum", "guild_id": "g1", "name": "ideas", "type": 15, "position": 1},
			})
		case "/guilds/g1/threads/active":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"threads": []map[string]any{
					{"id": "t_text_child", "parent_id": "ch_text", "guild_id": "g1", "name": "subthread", "type": 11},
					{"id": "t_forum_post", "parent_id": "ch_forum", "guild_id": "g1", "name": "post-1", "type": 11},
					{"id": "t_explicit", "parent_id": "ch_forum", "guild_id": "g1", "name": "explicit-post", "type": 11},
				},
			})
		case "/channels/ch_text/threads/archived/public",
			"/channels/ch_text/threads/archived/private",
			"/channels/ch_forum/threads/archived/public",
			"/channels/ch_forum/threads/archived/private":
			_ = json.NewEncoder(w).Encode(map[string]any{"threads": []any{}, "has_more": false})
		case "/channels/ch_forum/messages":
			forumDirectHit.Store(true)
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 50024, "message": "Cannot execute action on this channel type"})
		case "/channels/ch_direct_400/messages":
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]any{"code": 50024, "message": "Cannot execute action on this channel type"})
		case "/channels/ch_text/messages":
			_ = json.NewEncoder(w).Encode([]map[string]any{{
				"id": makeSnowflake(baseTS, 10), "channel_id": "ch_text", "content": "text-msg",
				"timestamp": baseTS.Format(time.RFC3339), "author": map[string]any{"id": "u1", "username": "alice"},
			}})
		case "/channels/t_text_child/messages":
			_ = json.NewEncoder(w).Encode([]map[string]any{{
				"id": makeSnowflake(baseTS.Add(-time.Minute), 11), "channel_id": "t_text_child", "content": "child-thread-msg",
				"timestamp": baseTS.Add(-time.Minute).Format(time.RFC3339), "author": map[string]any{"id": "u1", "username": "alice"},
			}})
		case "/channels/t_forum_post/messages":
			_ = json.NewEncoder(w).Encode([]map[string]any{{
				"id": makeSnowflake(baseTS.Add(-2*time.Minute), 12), "channel_id": "t_forum_post", "content": "forum-post-msg",
				"timestamp": baseTS.Add(-2 * time.Minute).Format(time.RFC3339), "author": map[string]any{"id": "u1", "username": "alice"},
			}})
		case "/channels/t_explicit/messages":
			_ = json.NewEncoder(w).Encode([]map[string]any{{
				"id": makeSnowflake(baseTS.Add(-3*time.Minute), 13), "channel_id": "t_explicit", "content": "explicit-thread-msg",
				"timestamp": baseTS.Add(-3 * time.Minute).Format(time.RFC3339), "author": map[string]any{"id": "u1", "username": "alice"},
			}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	clk := newFakeClock(baseTS)
	client := NewClient(ClientConfig{
		APIBaseURL: srv.URL,
		HTTPClient: srv.Client(),
		Now:        clk.Now,
		Limiter: NewRateLimiter(RateLimiterConfig{
			Mode:       importer.ModeAPIBot,
			Now:        clk.Now,
			Sleep:      clk.Sleep,
			RandInt63n: func(int64) int64 { return 0 },
		}),
	})
	api := NewAPIProvider(client)
	creds := importer.Credentials{Mode: importer.ModeAPIBot, Token: "tok"}

	// Case 1: Forum + text parent + explicit thread_ids + include_threads=true, paginated with limit=1
	// Verifies: (a) forum container never hit directly, (b) ch_text child thread discovered despite explicit thread_ids,
	// (c) Page 2+ retains res.Threads & ThreadID/ParentChannelID metadata!
	req := importer.PageRequest{
		Scope: importer.ScopeSpec{
			GuildID:        "g1",
			ChannelIDs:     []string{"ch_text", "ch_forum"},
			ThreadIDs:      []string{"t_explicit"},
			IncludeThreads: true,
		},
		Limit: 1,
	}
	var all []importer.NormalizedMessage
	var page2Threads map[string]importer.ThreadInfo
	for pageNum := 1; pageNum <= 10; pageNum++ {
		res, err := api.FetchPage(context.Background(), creds, req)
		if err != nil {
			t.Fatalf("FetchPage %d: %v", pageNum, err)
		}
		if pageNum == 2 {
			page2Threads = res.Threads
		}
		all = append(all, res.Items...)
		if !res.HasMore {
			break
		}
		req.Cursor = res.NextCursor
	}
	if forumDirectHit.Load() {
		t.Fatal("History API must NOT request /channels/{forum_id}/messages directly")
	}
	if len(all) != 4 {
		t.Fatalf("expected all 4 messages (text + child thread + forum post + explicit thread), got %d: %+v", len(all), all)
	}
	if len(page2Threads) < 3 {
		t.Fatalf("Page 2 lost res.Threads metadata: %+v", page2Threads)
	}
	foundChildWithMeta := false
	for _, m := range all {
		if m.Content == "child-thread-msg" && m.ThreadID == "t_text_child" && m.ParentChannelID == "ch_text" {
			foundChildWithMeta = true
		}
	}
	if !foundChildWithMeta {
		t.Fatalf("child-thread-msg missing thread metadata across pages: %+v", all)
	}

	// Case 2: Direct 400 (code 50024) on non-messageable channel is skipped gracefully with warning
	res400, err := api.FetchPage(context.Background(), creds, importer.PageRequest{
		Scope: importer.ScopeSpec{ChannelIDs: []string{"ch_direct_400", "ch_text"}},
	})
	if err != nil {
		t.Fatalf("direct 400 channel should be skipped, not fail: %v", err)
	}
	if len(res400.Items) != 1 || len(res400.Warnings) == 0 {
		t.Fatalf("expected 1 item + skip warning, got items=%d warnings=%v", len(res400.Items), res400.Warnings)
	}
}

func TestGuildWideSearchExcludesThreadsAndDeduplicatesHits(t *testing.T) {
	baseTS := time.Date(2026, 3, 20, 12, 0, 0, 0, time.UTC)
	id1 := makeSnowflake(baseTS, 1)
	id2 := makeSnowflake(baseTS.Add(-time.Minute), 2)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"total_results": 3,
			"messages": [][]map[string]any{
				{{"id": id1, "channel_id": "ch1", "guild_id": "g1", "hit": true, "content": "https://wzyrm.com", "timestamp": baseTS.Format(time.RFC3339), "author": map[string]any{"id": "u1", "username": "alice"}}},
				// Duplicate of id1
				{{"id": id1, "channel_id": "ch1", "guild_id": "g1", "hit": true, "content": "https://wzyrm.com", "timestamp": baseTS.Format(time.RFC3339), "author": map[string]any{"id": "u1", "username": "alice"}}},
				// Thread hit when IncludeThreads=false and guild-wide scope (no explicit channel_ids)
				{{"id": id2, "channel_id": "t99", "guild_id": "g1", "hit": true, "content": "https://wzyrm.com/t", "timestamp": baseTS.Add(-time.Minute).Format(time.RFC3339), "author": map[string]any{"id": "u1", "username": "alice"}}},
			},
			"threads": []map[string]any{
				{"id": "t99", "parent_id": "ch1", "name": "thread-99", "type": 11},
			},
		})
	}))
	defer srv.Close()

	clk := newFakeClock(baseTS)
	client := NewClient(ClientConfig{
		APIBaseURL: srv.URL,
		HTTPClient: srv.Client(),
		Now:        clk.Now,
		Limiter:    NewRateLimiter(RateLimiterConfig{Mode: importer.ModeAPIBot, Now: clk.Now, Sleep: clk.Sleep, RandInt63n: func(int64) int64 { return 0 }}),
	})
	api := NewAPIProvider(client)

	res, err := api.FetchPage(context.Background(), importer.Credentials{Mode: importer.ModeAPIBot, Token: "tok"}, importer.PageRequest{
		Scope:   importer.ScopeSpec{GuildID: "g1", IncludeThreads: false},
		Filters: importer.FilterSpec{Has: []string{"link"}},
	})
	if err != nil {
		t.Fatalf("FetchPage: %v", err)
	}
	if len(res.Items) != 1 || res.Items[0].ID != id1 {
		t.Fatalf("expected 1 deduplicated non-thread item, got %+v", res.Items)
	}
}

func TestArchiveSecurityDataPkgDirOpenRootSecondSkinSanitizationAndCacheBounds(t *testing.T) {
	// 1. parseDataPackageDir rejects escaping symlinks via os.OpenRoot
	pkgRoot := t.TempDir()
	msgDir := filepath.Join(pkgRoot, "messages")
	chanDir := filepath.Join(msgDir, "c777")
	if err := os.MkdirAll(chanDir, 0o755); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "secret.json")
	_ = os.WriteFile(outside, []byte(`[{"ID":"1","Timestamp":"2026-03-01 10:00:00","Contents":"LEAKED","Attachments":""}]`), 0o644)
	_ = os.WriteFile(filepath.Join(msgDir, "index.json"), []byte(`{"777":"general"}`), 0o644)
	_ = os.WriteFile(filepath.Join(chanDir, "channel.json"), []byte(`{"id":"777","type":0,"name":"general"}`), 0o644)
	if err := os.Symlink(outside, filepath.Join(chanDir, "messages.json")); err != nil {
		t.Fatal(err)
	}

	ap := NewArchiveProvider(NewClient(ClientConfig{}))
	ap.MaxCacheEntries = 2
	probe, err := ap.Probe(context.Background(), importer.Credentials{Mode: importer.ModeArchiveJSON, ArchivePath: pkgRoot})
	if err != nil {
		t.Fatalf("Probe data package dir: %v", err)
	}
	if probe.MessageCountEstimate != 0 {
		t.Fatalf("escaping symlink in data package dir leaked %d message(s)", probe.MessageCountEstimate)
	}

	// 2. second-skin folder with 2 files lacking IDs -> unique synthetic IDs + javascript: URLs stripped
	ssDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(ssDir, "a.json"), []byte(`[{"author":"alice","content":"one","jump_url":"javascript:alert(1)","embeds":[{"url":"javascript:evil()","title":"bad"}]}]`), 0o644)
	_ = os.WriteFile(filepath.Join(ssDir, "b.json"), []byte(`[{"author":"bob","content":"two","timestamp":"2026-03-02T00:00:00Z"}]`), 0o644)
	ssPage, err := ap.FetchPage(context.Background(), importer.Credentials{Mode: importer.ModeArchiveJSON, ArchivePath: ssDir}, importer.PageRequest{Limit: 10})
	if err != nil {
		t.Fatalf("FetchPage second-skin dir: %v", err)
	}
	if len(ssPage.Items) != 2 {
		t.Fatalf("expected 2 non-colliding synthetic items across folder files, got %d", len(ssPage.Items))
	}
	if ssPage.Items[0].ID == ssPage.Items[1].ID {
		t.Fatalf("synthetic IDs collided: %q", ssPage.Items[0].ID)
	}
	for _, it := range ssPage.Items {
		if strings.HasPrefix(strings.ToLower(it.JumpURL), "javascript:") {
			t.Fatalf("unsafe javascript jump_url survived: %q", it.JumpURL)
		}
		for _, e := range it.Embeds {
			if strings.HasPrefix(strings.ToLower(e.URL), "javascript:") {
				t.Fatalf("unsafe javascript embed url survived: %q", e.URL)
			}
		}
	}

	// 3. DCE category-name-only linkage + Discrub short-ID ("0") non-false-match + ArchiveProvider bounded cache
	cacheDir := t.TempDir()
	for i := 0; i < 4; i++ {
		p := filepath.Join(cacheDir, fmt.Sprintf("dce_%d.json", i))
		body := fmt.Sprintf(`{"guild":{"id":"1","name":"G"},"channel":{"id":"c%d","type":"GuildTextChat","category":"Design","name":"ch%d"},"messages":[{"id":"","content":"hi %d","author":{"id":"u1","name":"a"}}]}`, i, i, i)
		_ = os.WriteFile(p, []byte(body), 0o644)
		res, err := ap.Probe(context.Background(), importer.Credentials{Mode: importer.ModeArchiveJSON, ArchivePath: p})
		if err != nil {
			t.Fatalf("Probe dce_%d: %v", i, err)
		}
		if len(res.Channels) != 1 || res.Channels[0].CategoryID != "cat-Design" {
			t.Fatalf("expected CategoryID=cat-Design, got %+v", res.Channels)
		}
	}
	ap.mu.Lock()
	cacheLen := len(ap.cache)
	ap.mu.Unlock()
	if cacheLen > 2 {
		t.Fatalf("ArchiveProvider cache exceeded MaxCacheEntries=2: got %d", cacheLen)
	}
	ap.ClearCache()

	// Fallback attachment ID "0" must NOT falsely match "media/0_unrelated.png"
	matched := matchDiscrubZipMedia(
		importer.NormalizedAttachment{ID: "0", Filename: "target.png"},
		[]zipMediaEntry{{entryName: "media/0_unrelated.png", baseLower: "0_unrelated.png"}},
	)
	if matched != "" {
		t.Fatalf("short fallback ID \"0\" falsely matched %q", matched)
	}
}

func TestLiveAPIChannelMentionsResolveInSearchAndHistory(t *testing.T) {
	baseTS := time.Date(2026, 3, 20, 12, 0, 0, 0, time.UTC)
	msgBody := "Ask <@700000000000000002> in <#3000000000000000005> and see https://wzyrm.com"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/guilds/g1/channels":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"id": "3000000000000000001", "guild_id": "g1", "name": "inspo", "type": 0},
				{"id": "3000000000000000005", "guild_id": "g1", "name": "shaders", "type": 0},
			})
		case "/guilds/g1/messages/search":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"total_results": 1,
				"messages": [][]map[string]any{{
					{
						"id": makeSnowflake(baseTS, 1), "channel_id": "3000000000000000001", "guild_id": "g1", "hit": true,
						"content": msgBody, "timestamp": baseTS.Format(time.RFC3339),
						"author":   map[string]any{"id": "700000000000000001", "username": "alice"},
						"mentions": []map[string]any{{"id": "700000000000000002", "username": "maya", "global_name": "Maya Chen"}},
					},
				}},
			})
		case "/channels/3000000000000000001/messages":
			_ = json.NewEncoder(w).Encode([]map[string]any{{
				"id": makeSnowflake(baseTS, 2), "channel_id": "3000000000000000001", "guild_id": "g1",
				"content": msgBody, "timestamp": baseTS.Format(time.RFC3339),
				"author":   map[string]any{"id": "700000000000000001", "username": "alice"},
				"mentions": []map[string]any{{"id": "700000000000000002", "username": "maya", "global_name": "Maya Chen"}},
			}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	clk := newFakeClock(baseTS)
	client := NewClient(ClientConfig{
		APIBaseURL: srv.URL,
		HTTPClient: srv.Client(),
		Now:        clk.Now,
		Limiter:    NewRateLimiter(RateLimiterConfig{Mode: importer.ModeAPIBot, Now: clk.Now, Sleep: clk.Sleep, RandInt63n: func(int64) int64 { return 0 }}),
	})
	api := NewAPIProvider(client)
	creds := importer.Credentials{Mode: importer.ModeAPIBot, Token: "tok"}

	// Search API path resolves <#3000000000000000005> -> #shaders and ChannelName -> inspo
	sRes, err := api.FetchPage(context.Background(), creds, importer.PageRequest{
		Scope:   importer.ScopeSpec{GuildID: "g1", ChannelIDs: []string{"3000000000000000001"}},
		Filters: importer.FilterSpec{Has: []string{"link"}},
	})
	if err != nil || len(sRes.Items) != 1 {
		t.Fatalf("Search FetchPage failed: err=%v len=%d", err, len(sRes.Items))
	}
	wantContent := "Ask @Maya Chen in #shaders and see https://wzyrm.com"
	if sRes.Items[0].Content != wantContent || sRes.Items[0].ChannelName != "inspo" {
		t.Fatalf("Search resolution mismatch: content=%q channel=%q", sRes.Items[0].Content, sRes.Items[0].ChannelName)
	}

	// History API path resolves <#3000000000000000005> -> #shaders and ChannelName -> inspo
	hRes, err := api.FetchPage(context.Background(), creds, importer.PageRequest{
		Scope: importer.ScopeSpec{GuildID: "g1", ChannelIDs: []string{"3000000000000000001"}},
	})
	if err != nil || len(hRes.Items) != 1 {
		t.Fatalf("History FetchPage failed: err=%v len=%d", err, len(hRes.Items))
	}
	if hRes.Items[0].Content != wantContent || hRes.Items[0].ChannelName != "inspo" {
		t.Fatalf("History resolution mismatch: content=%q channel=%q", hRes.Items[0].Content, hRes.Items[0].ChannelName)
	}
}

func TestEmptySystemMessagesFilteredAcrossSearchHistoryDCEAndDiscrub(t *testing.T) {
	baseTS := time.Date(2026, 3, 20, 12, 0, 0, 0, time.UTC)

	apiMsgs := []map[string]any{
		{"id": makeSnowflake(baseTS, 1), "channel_id": "ch1", "guild_id": "g1", "type": 6, "content": "", "timestamp": baseTS.Format(time.RFC3339), "author": map[string]any{"id": "u1", "username": "alice"}},
		{"id": makeSnowflake(baseTS.Add(-time.Second), 2), "channel_id": "ch1", "guild_id": "g1", "type": 7, "content": "", "timestamp": baseTS.Add(-time.Second).Format(time.RFC3339), "author": map[string]any{"id": "u1", "username": "alice"}},
		{"id": makeSnowflake(baseTS.Add(-2*time.Second), 3), "channel_id": "ch1", "guild_id": "g1", "type": 8, "content": "", "timestamp": baseTS.Add(-2 * time.Second).Format(time.RFC3339), "author": map[string]any{"id": "u1", "username": "alice"}},
		{"id": makeSnowflake(baseTS.Add(-3*time.Second), 4), "channel_id": "ch1", "guild_id": "g1", "type": 18, "content": "", "timestamp": baseTS.Add(-3 * time.Second).Format(time.RFC3339), "author": map[string]any{"id": "u1", "username": "alice"}},
		{"id": makeSnowflake(baseTS.Add(-4*time.Second), 5), "channel_id": "ch1", "guild_id": "g1", "type": 21, "content": "", "timestamp": baseTS.Add(-4 * time.Second).Format(time.RFC3339), "author": map[string]any{"id": "u1", "username": "alice"}},
		// Forwarded message (type 0, empty top-level content, content in message_snapshots) MUST survive!
		{
			"id": makeSnowflake(baseTS.Add(-5*time.Second), 6), "channel_id": "ch1", "guild_id": "g1", "type": 0, "flags": 1 << 14, "content": "",
			"timestamp": baseTS.Add(-5 * time.Second).Format(time.RFC3339), "author": map[string]any{"id": "u1", "username": "alice"},
			"message_snapshots": []map[string]any{{"message": map[string]any{"content": "forwarded https://wzyrm.com"}}},
		},
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/channels/ch1/messages":
			_ = json.NewEncoder(w).Encode(apiMsgs)
		case "/guilds/g1/messages/search":
			hits := make([][]map[string]any, 0, len(apiMsgs))
			for _, m := range apiMsgs {
				cp := make(map[string]any, len(m)+1)
				for k, v := range m {
					cp[k] = v
				}
				cp["hit"] = true
				hits = append(hits, []map[string]any{cp})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"total_results": len(hits), "messages": hits})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	clk := newFakeClock(baseTS)
	client := NewClient(ClientConfig{
		APIBaseURL: srv.URL,
		HTTPClient: srv.Client(),
		Now:        clk.Now,
		Limiter:    NewRateLimiter(RateLimiterConfig{Mode: importer.ModeAPIBot, Now: clk.Now, Sleep: clk.Sleep, RandInt63n: func(int64) int64 { return 0 }}),
	})
	api := NewAPIProvider(client)
	creds := importer.Credentials{Mode: importer.ModeAPIBot, Token: "tok"}

	hRes, err := api.FetchPage(context.Background(), creds, importer.PageRequest{
		Scope: importer.ScopeSpec{GuildID: "g1", ChannelIDs: []string{"ch1"}},
	})
	if err != nil {
		t.Fatalf("History FetchPage: %v", err)
	}
	if len(hRes.Items) != 1 || !hRes.Items[0].Forwarded || hRes.Items[0].Content != "forwarded https://wzyrm.com" {
		t.Fatalf("History should drop 5 empty system msgs and keep 1 forwarded msg, got %+v", hRes.Items)
	}

	sRes, err := api.FetchPage(context.Background(), creds, importer.PageRequest{
		Scope:   importer.ScopeSpec{GuildID: "g1", ChannelIDs: []string{"ch1"}},
		Filters: importer.FilterSpec{Has: []string{"link"}},
	})
	if err != nil {
		t.Fatalf("Search FetchPage: %v", err)
	}
	if len(sRes.Items) != 1 || !sRes.Items[0].Forwarded {
		t.Fatalf("Search should drop empty system msgs and keep 1 forwarded msg, got %+v", sRes.Items)
	}

	// DCE JSON with string system types + Discrub JSON
	tmp := t.TempDir()
	dcePath := filepath.Join(tmp, "dce_sys.json")
	dceBody := `{
		"guild": {"id": "1", "name": "G"},
		"channel": {"id": "2", "type": "GuildTextChat", "name": "general"},
		"messages": [
			{"id": "10", "type": "ChannelPinnedMessage", "content": "", "author": {"id": "u1", "name": "a"}},
			{"id": "11", "type": "GuildMemberJoin", "content": "", "author": {"id": "u1", "name": "a"}},
			{"id": "12", "type": "ThreadCreated", "content": "", "author": {"id": "u1", "name": "a"}},
			{"id": "13", "type": "ThreadStarterMessage", "content": "", "author": {"id": "u1", "name": "a"}},
			{"id": "14", "type": "Default", "content": "real post", "author": {"id": "u1", "name": "a"}}
		]
	}`
	_ = os.WriteFile(dcePath, []byte(dceBody), 0o644)
	discrubPath := filepath.Join(tmp, "discrub_sys.json")
	discrubBytes, _ := json.Marshal(apiMsgs)
	_ = os.WriteFile(discrubPath, discrubBytes, 0o644)

	ap := NewArchiveProvider(client)
	dceProbe, err := ap.Probe(context.Background(), importer.Credentials{Mode: importer.ModeArchiveJSON, ArchivePath: dcePath})
	if err != nil || len(dceProbe.Channels) != 1 || dceProbe.Channels[0].MessageCount != 1 {
		t.Fatalf("DCE ChannelInfo.MessageCount should exclude skipped system msgs: err=%v channels=%+v", err, dceProbe.Channels)
	}
	dceRes, err := ap.FetchPage(context.Background(), importer.Credentials{Mode: importer.ModeArchiveJSON, ArchivePath: dcePath}, importer.PageRequest{Limit: 10})
	if err != nil || len(dceRes.Items) != 1 || dceRes.Items[0].Content != "real post" {
		t.Fatalf("DCE system filter failed: err=%v items=%+v", err, dceRes.Items)
	}
	discrubRes, err := ap.FetchPage(context.Background(), importer.Credentials{Mode: importer.ModeArchiveJSON, ArchivePath: discrubPath}, importer.PageRequest{Limit: 10})
	if err != nil || len(discrubRes.Items) != 1 || !discrubRes.Items[0].Forwarded {
		t.Fatalf("Discrub system filter failed: err=%v items=%+v", err, discrubRes.Items)
	}
}

func TestVoiceMessageDurationWaveformDCENestedSnapshotsAndDuplicateAttachmentRefs(t *testing.T) {
	now := time.Date(2026, 3, 20, 12, 0, 0, 0, time.UTC)
	wfB64 := base64.StdEncoding.EncodeToString([]byte{0, 128, 255})

	// 1. Live Discord Voice Message + 3x duplicate image.png (with repeated attachment IDs)
	rm := rawMessage{
		ID:        "1345678901234567900",
		ChannelID: "ch1",
		GuildID:   "g1",
		Flags:     1 << 13, // IS_VOICE_MESSAGE
		Timestamp: now.Format(time.RFC3339),
		Author:    rawUser{ID: "u1", Username: "alice"},
		Attachments: []rawAttachment{
			{ID: "v1", Filename: "voice-message.ogg", ContentType: "audio/ogg", DurationSecs: 4.25, Waveform: wfB64, URL: "https://cdn.discordapp.com/attachments/ch1/v1/voice-message.ogg"},
			{ID: "dup", Filename: "image.png", ContentType: "image/png", URL: "https://cdn.discordapp.com/attachments/ch1/dup/image.png"},
			{ID: "dup", Filename: "image.png", ContentType: "image/png", URL: "https://cdn.discordapp.com/attachments/ch1/dup2/image.png"},
			{ID: "dup", Filename: "image.png", ContentType: "image/png", URL: "https://cdn.discordapp.com/attachments/ch1/dup3/image.png"},
		},
	}
	nm := rm.toNormalized("g1", importer.ResolveMaps{}, now)
	if len(nm.Attachments) != 4 {
		t.Fatalf("expected 4 attachments, got %d", len(nm.Attachments))
	}
	vAtt := nm.Attachments[0]
	if vAtt.DurationMs != 4250 || len(vAtt.Waveform) != 3 || vAtt.Waveform[0] != 0 || vAtt.Waveform[2] != 1 {
		t.Fatalf("voice metadata wrong: dur=%d wf=%v", vAtt.DurationMs, vAtt.Waveform)
	}
	if !(importer.FilterSpec{Has: []string{"audio"}}).Matches(nm) {
		t.Fatal("voice message must match has:audio")
	}
	refs := make(map[string]struct{})
	for _, a := range nm.Attachments {
		if _, dup := refs[a.Ref]; dup {
			t.Fatalf("duplicate attachment ref %q in %+v", a.Ref, nm.Attachments)
		}
		refs[a.Ref] = struct{}{}
	}

	// 2. DCE nested messageSnapshots ({message: {content, attachments, embeds, stickers}}) + duplicate refs
	tmp := t.TempDir()
	dcePath := filepath.Join(tmp, "dce_nested_snap.json")
	dceJSON := fmt.Sprintf(`{
		"guild": {"id": "1", "name": "G"},
		"channel": {"id": "2", "type": "GuildTextChat", "name": "general"},
		"messages": [{
			"id": "500",
			"type": "Default",
			"timestamp": "2026-03-20T12:00:00Z",
			"content": "",
			"author": {"id": "u1", "name": "alice"},
			"reference": {"type": "Forward", "messageId": "499", "channelId": "2", "guildId": "1"},
			"attachments": [
				{"id": "same", "url": "https://cdn.discordapp.com/attachments/2/1/image.png", "fileName": "image.png"},
				{"id": "same", "url": "https://cdn.discordapp.com/attachments/2/2/image.png", "fileName": "image.png"}
			],
			"messageSnapshots": [{
				"message": {
					"content": "nested forwarded note",
					"attachments": [
						{"id": "same", "url": "https://cdn.discordapp.com/attachments/2/3/image.png", "fileName": "image.png", "durationSecs": 2.5, "waveform": "%s"}
					],
					"embeds": [{"title": "Nested Embed", "url": "https://wzyrm.com"}],
					"stickers": [{"id": "st1", "name": "hello", "sourceUrl": "https://media.discordapp.net/stickers/st1.png"}]
				}
			}]
		}]
	}`, wfB64)
	_ = os.WriteFile(dcePath, []byte(dceJSON), 0o644)

	ap := NewArchiveProvider(NewClient(ClientConfig{Now: func() time.Time { return now }}))
	res, err := ap.FetchPage(context.Background(), importer.Credentials{Mode: importer.ModeArchiveJSON, ArchivePath: dcePath}, importer.PageRequest{Limit: 10})
	if err != nil || len(res.Items) != 1 {
		t.Fatalf("DCE nested snapshot FetchPage failed: err=%v len=%d", err, len(res.Items))
	}
	got := res.Items[0]
	if !got.Forwarded || got.ReplyTo != nil || got.Content != "nested forwarded note" || len(got.Attachments) != 3 || len(got.Embeds) != 1 || len(got.Stickers) != 1 {
		t.Fatalf("DCE nested snapshot missing fields or set ReplyTo on forward: %+v", got)
	}
	if got.Attachments[2].DurationMs != 2500 || len(got.Attachments[2].Waveform) != 3 {
		t.Fatalf("DCE snapshot voice fields wrong: %+v", got.Attachments[2])
	}
	dceRefs := make(map[string]struct{})
	for _, a := range got.Attachments {
		if _, dup := dceRefs[a.Ref]; dup {
			t.Fatalf("DCE duplicate attachment ref %q", a.Ref)
		}
		dceRefs[a.Ref] = struct{}{}
	}
}

func TestSanitizeLocalRelPathRejectsNULAndControlBytes(t *testing.T) {
	for _, bad := range []string{
		"media/pic\x00.png",
		"\x00evil.png",
		"media/pic\n.png",
		"media/pic\r.png",
		"media/pic\x7f.png",
	} {
		if _, err := sanitizeLocalRelPath(bad); !errors.Is(err, importer.ErrUnsafePath) {
			t.Fatalf("sanitizeLocalRelPath(%q): got err=%v, want ErrUnsafePath", bad, err)
		}
	}
	if clean, err := sanitizeLocalRelPath(`media\ok_file.png`); err != nil || clean != "media/ok_file.png" {
		t.Fatalf("valid path rejected: clean=%q err=%v", clean, err)
	}
}

func TestRichEmbedFieldsFooterPollsAndCallSummaries(t *testing.T) {
	now := time.Date(2026, 3, 20, 12, 0, 0, 0, time.UTC)
	ended := now.Add(12*time.Minute + 30*time.Second).Format(time.RFC3339)

	// 1. Live REST API: rich embed with fields+footer (no URL), Discord poll, and type=3 Call summary
	rawJSON := `[
		{
			"id": "1345678901234567910", "channel_id": "ch1", "guild_id": "g1", "type": 0, "content": "",
			"timestamp": "2026-03-20T12:00:00Z", "author": {"id": "w1", "username": "Linear Alerts", "bot": true},
			"embeds": [{
				"type": "rich", "title": "ENG-402: Fix production deadlock", "description": "Priority escalated",
				"author": {"name": "Linear Alerts"},
				"fields": [{"name": "Status", "value": "In Progress", "inline": true}, {"name": "Assignee", "value": "Bob Smith"}],
				"footer": {"text": "Linear · Project Atlas"},
				"image": {"url": "https://cdn.discordapp.com/attachments/1/2/chart.png"}
			}]
		},
		{
			"id": "1345678901234567911", "channel_id": "ch1", "guild_id": "g1", "type": 0, "content": "",
			"timestamp": "2026-03-20T12:01:00Z", "author": {"id": "u1", "username": "alice"},
			"poll": {
				"question": {"text": "Where should we go for team lunch?"},
				"answers": [
					{"answer_id": 1, "poll_media": {"text": "Ramen", "emoji": {"name": "🍜"}}},
					{"answer_id": 2, "poll_media": {"text": "Tacos"}}
				],
				"allow_multiselect": true,
				"results": {"is_finalized": true, "answer_counts": [{"id": 1, "count": 7}, {"id": 2, "count": 3}]}
			}
		},
		{
			"id": "1345678901234567912", "channel_id": "dm1", "type": 3, "content": "",
			"timestamp": "2026-03-20T12:00:00Z", "author": {"id": "u1", "username": "alice"},
			"call": {"participants": ["u1", "u2"], "ended_timestamp": "` + ended + `"}
		}
	]`

	var msgs []rawMessage
	if err := json.Unmarshal([]byte(rawJSON), &msgs); err != nil {
		t.Fatalf("unmarshal raw messages: %v", err)
	}
	em := msgs[0].toNormalized("g1", importer.ResolveMaps{}, now)
	if len(em.Embeds) != 1 || len(em.Embeds[0].Fields) != 2 || em.Embeds[0].Footer != "Linear · Project Atlas" {
		t.Fatalf("rich embed fields/footer lost: %+v", em.Embeds)
	}
	pm := msgs[1].toNormalized("g1", importer.ResolveMaps{}, now)
	if pm.Poll == nil || pm.Poll.Question != "Where should we go for team lunch?" || len(pm.Poll.Answers) != 2 || pm.Poll.TotalVotes != 10 || !pm.Poll.Finalized || pm.Poll.Answers[0].Votes != 7 {
		t.Fatalf("poll not parsed cleanly: %+v", pm.Poll)
	}
	if isEmptySystemMessage(pm.MessageType, pm.Content, len(pm.Attachments), len(pm.Embeds), len(pm.Stickers), pm.Poll != nil) {
		t.Fatal("poll message must not be treated as empty system message")
	}
	cm := msgs[2].toNormalized("", importer.ResolveMaps{}, now)
	if cm.Content != "Started a call (12m30s · 2 participants)" {
		t.Fatalf("call summary = %q", cm.Content)
	}
	if isEmptySystemMessage(cm.MessageType, cm.Content, len(cm.Attachments), len(cm.Embeds), len(cm.Stickers), cm.Poll != nil) {
		t.Fatal("call summary message must not be dropped")
	}

	// 2. DCE JSON with embed fields/footer + camelCase poll
	tmp := t.TempDir()
	dcePath := filepath.Join(tmp, "dce_rich_poll.json")
	dceJSON := `{
		"guild": {"id": "1", "name": "G"},
		"channel": {"id": "2", "type": "GuildTextChat", "name": "alerts"},
		"messages": [{
			"id": "600", "type": "Default", "timestamp": "2026-03-20T12:00:00Z", "content": "",
			"author": {"id": "w1", "name": "Linear", "isBot": true},
			"embeds": [{
				"title": "ENG-402", "description": "Deadlock",
				"fields": [{"name": "Status", "value": "Open", "isInline": true}],
				"footer": {"text": "Linear Footer"}
			}],
			"poll": {
				"question": {"text": "Lunch?"},
				"answers": [{"answerId": 1, "pollMedia": {"text": "Sushi", "emoji": {"name": "🍣"}}}],
				"results": {"isFinalized": true, "answerCounts": [{"id": 1, "count": 4}]}
			}
		}]
	}`
	_ = os.WriteFile(dcePath, []byte(dceJSON), 0o644)
	ap := NewArchiveProvider(NewClient(ClientConfig{Now: func() time.Time { return now }}))
	res, err := ap.FetchPage(context.Background(), importer.Credentials{Mode: importer.ModeArchiveJSON, ArchivePath: dcePath}, importer.PageRequest{Limit: 10})
	if err != nil || len(res.Items) != 1 {
		t.Fatalf("DCE FetchPage failed: err=%v len=%d", err, len(res.Items))
	}
	got := res.Items[0]
	if len(got.Embeds) != 1 || len(got.Embeds[0].Fields) != 1 || !got.Embeds[0].Fields[0].Inline || got.Embeds[0].Footer != "Linear Footer" {
		t.Fatalf("DCE embed fields/footer mismatch: %+v", got.Embeds)
	}
	if got.Poll == nil || got.Poll.Question != "Lunch?" || len(got.Poll.Answers) != 1 || got.Poll.Answers[0].Votes != 4 {
		t.Fatalf("DCE poll mismatch: %+v", got.Poll)
	}
}

func TestRefreshSingleAttachmentNoAmplificationAndSnapshotFallback(t *testing.T) {
	now := time.Date(2026, 3, 20, 12, 0, 0, 0, time.UTC)
	expiredHex := strconv.FormatInt(now.Add(-2*time.Hour).Unix(), 16)
	liveHex := strconv.FormatInt(now.Add(12*time.Hour).Unix(), 16)

	var refreshCalls, getMsgCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/attachments/refresh-urls":
			refreshCalls.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{"refreshed_urls": []any{}})
		case "/channels/c1/messages/m_still_exp":
			getMsgCalls.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "m_still_exp", "channel_id": "c1",
				"attachments": []map[string]any{{
					"id": "a1", "filename": "dead.png",
					"url": "https://cdn.discordapp.com/attachments/c1/a1/dead.png?ex=" + expiredHex,
				}},
			})
		case "/channels/c1/messages/m_snap":
			getMsgCalls.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "m_snap", "channel_id": "c1",
				"message_snapshots": []map[string]any{{
					"message": map[string]any{
						"attachments": []map[string]any{{
							"id": "a2", "filename": "fwd.png",
							"url": "https://cdn.discordapp.com/attachments/c1/a2/fwd.png?ex=" + liveHex,
						}},
					},
				}},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	clk := newFakeClock(now)
	client := NewClient(ClientConfig{
		APIBaseURL: srv.URL,
		HTTPClient: srv.Client(),
		Now:        clk.Now,
		Limiter:    NewRateLimiter(RateLimiterConfig{Mode: importer.ModeAPIBot, Now: clk.Now, Sleep: clk.Sleep, RandInt63n: func(int64) int64 { return 0 }}),
	})
	api := NewAPIProvider(client)
	creds := importer.Credentials{Mode: importer.ModeAPIBot, Token: "tok"}

	// 1. RefreshAttempted=true MUST short-circuit with 0 HTTP calls!
	expURL := "https://cdn.discordapp.com/attachments/c1/a1/dead.png?ex=" + expiredHex
	if _, err := api.ResolveAttachment(context.Background(), creds,
		importer.NormalizedMessage{ID: "m_still_exp", ChannelID: "c1"},
		importer.NormalizedAttachment{ID: "a1", Filename: "dead.png", URL: expURL, MediaStatus: importer.MediaStatusCDNExpired, RefreshAttempted: true},
	); !errors.Is(err, importer.ErrAttachmentExpired) {
		t.Fatalf("expected ErrAttachmentExpired, got %v", err)
	}
	if refreshCalls.Load() != 0 || getMsgCalls.Load() != 0 {
		t.Fatalf("RefreshAttempted=true made %d refresh + %d getMsg calls, want 0/0", refreshCalls.Load(), getMsgCalls.Load())
	}

	// 2. GetMessage returning still-expired URL MUST return ErrAttachmentExpired (never return expired URL!)
	if _, err := api.ResolveAttachment(context.Background(), creds,
		importer.NormalizedMessage{ID: "m_still_exp", ChannelID: "c1"},
		importer.NormalizedAttachment{ID: "a1", Filename: "dead.png", URL: expURL, MediaStatus: importer.MediaStatusCDNExpired},
	); !errors.Is(err, importer.ErrAttachmentExpired) {
		t.Fatalf("expected ErrAttachmentExpired when GetMessage returns expired URL, got %v", err)
	}

	// 3. GetMessage fallback finds refreshed URL inside forwarded message_snapshots!
	fwdExpURL := "https://cdn.discordapp.com/attachments/c1/a2/fwd.png?ex=" + expiredHex
	ds, err := api.ResolveAttachment(context.Background(), creds,
		importer.NormalizedMessage{ID: "m_snap", ChannelID: "c1"},
		importer.NormalizedAttachment{ID: "a2", Filename: "fwd.png", URL: fwdExpURL, MediaStatus: importer.MediaStatusCDNExpired},
	)
	if err != nil || !strings.Contains(ds.URL, "ex="+liveHex) {
		t.Fatalf("expected refreshed snapshot URL, got err=%v url=%q", err, ds.URL)
	}
}

func TestArchivePageWarningsNotDuplicatedAndCapped(t *testing.T) {
	tmp := t.TempDir()
	// Build DCE JSON with 220 missing local files across 3 messages -> warnings capped at 200 + summary
	var msgs []map[string]any
	for m := 0; m < 3; m++ {
		var atts []map[string]any
		for a := 0; a < 80; a++ {
			atts = append(atts, map[string]any{
				"id":       fmt.Sprintf("%d%03d", m+1, a),
				"url":      fmt.Sprintf("missing_dir/file_%d_%d.png", m, a),
				"fileName": fmt.Sprintf("file_%d_%d.png", m, a),
			})
		}
		msgs = append(msgs, map[string]any{
			"id":          fmt.Sprintf("13456789012345679%02d", m),
			"type":        "Default",
			"timestamp":   fmt.Sprintf("2026-03-0%dT10:00:00Z", m+1),
			"content":     "msg",
			"author":      map[string]any{"id": "u1", "name": "alice"},
			"attachments": atts,
		})
	}
	payload, _ := json.Marshal(map[string]any{
		"guild":    map[string]any{"id": "1", "name": "G"},
		"channel":  map[string]any{"id": "2", "type": "GuildTextChat", "name": "general"},
		"messages": msgs,
	})
	p := filepath.Join(tmp, "many_warns.json")
	_ = os.WriteFile(p, payload, 0o644)

	ap := NewArchiveProvider(NewClient(ClientConfig{}))
	creds := importer.Credentials{Mode: importer.ModeArchiveJSON, ArchivePath: p}

	p1, err := ap.FetchPage(context.Background(), creds, importer.PageRequest{Limit: 1})
	if err != nil {
		t.Fatalf("FetchPage 1: %v", err)
	}
	if len(p1.Warnings) != maxArchiveWarnings+1 {
		t.Fatalf("page 1 warnings = %d, want %d (200 + summary)", len(p1.Warnings), maxArchiveWarnings+1)
	}
	if !strings.Contains(p1.Warnings[len(p1.Warnings)-1], "40 additional archive warning") {
		t.Fatalf("missing overflow summary: %q", p1.Warnings[len(p1.Warnings)-1])
	}

	// Page 2 MUST NOT duplicate pa.Warnings!
	p2, err := ap.FetchPage(context.Background(), creds, importer.PageRequest{Limit: 1, Cursor: p1.NextCursor})
	if err != nil {
		t.Fatalf("FetchPage 2: %v", err)
	}
	if len(p2.Warnings) != 0 {
		t.Fatalf("page 2 duplicated %d warnings, want 0", len(p2.Warnings))
	}
}

func TestNegativeChannelIdxRejectedCrossOriginRedirectBlockedAndSpecialIPsBlocked(t *testing.T) {
	// 1. P0 regression: negative ChannelIdx cursor must return error, NEVER panic!
	badCur := encodeAPICursor(apiCursor{
		Engine:     importer.QueryEngineHistoryAPI,
		ChannelIdx: -1,
		Channels:   []string{"123"},
	})
	api := NewAPIProvider(NewClient(ClientConfig{}))
	if _, err := api.FetchPage(context.Background(), importer.Credentials{Mode: importer.ModeAPIBot, Token: "tok"}, importer.PageRequest{
		Cursor: badCur,
	}); err == nil {
		t.Fatal("expected error for negative ChannelIdx cursor")
	}

	// 2. Cross-origin redirect blocked on authenticated API client
	targetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Errorf("Authorization header leaked on cross-origin redirect!")
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer targetSrv.Close()
	redirSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, targetSrv.URL+"/steal", http.StatusFound)
	}))
	defer redirSrv.Close()

	ru, _ := url.Parse(redirSrv.URL)
	tu, _ := url.Parse(targetSrv.URL)
	ssrfClient := NewSSRFHTTPClient(false, []string{ru.Host, tu.Host})
	req, _ := http.NewRequest(http.MethodGet, redirSrv.URL+"/users/@me", nil)
	req.Header.Set("Authorization", "Bot super-secret")
	if resp, err := ssrfClient.Do(req); err == nil {
		resp.Body.Close()
		t.Fatal("expected cross-origin redirect on API client to be blocked")
	} else if !errors.Is(err, importer.ErrDisallowedHost) {
		t.Fatalf("expected ErrDisallowedHost, got %v", err)
	}

	// 3. Special RFC6890 / IPv6 ranges blocked by isBlockedIP
	for _, ipStr := range []string{
		"100.64.0.1", "0.0.0.1", "192.0.0.1", "198.18.0.1", "240.0.0.1",
		"64:ff9b::1", "64:ff9b:1::1", "::ffff:0:1.2.3.4", "2002::1", "2001::1", "fec0::1",
		"::ffff:127.0.0.1",
	} {
		ip := net.ParseIP(ipStr)
		if !isBlockedIP(ip) {
			t.Fatalf("expected %s to be blocked by isBlockedIP", ipStr)
		}
	}
}

func TestArchiveDoSLimitsZipEntryCountAndCumulativeBudget(t *testing.T) {
	tmp := t.TempDir()

	// 1. ZIP entry-count bomb rejected
	countZip := filepath.Join(tmp, "many_entries.zip")
	f, _ := os.Create(countZip)
	zw := zip.NewWriter(f)
	for i := 0; i < 10; i++ {
		w, _ := zw.Create(fmt.Sprintf("p%d.json", i))
		_, _ = w.Write([]byte(`[]`))
	}
	_ = zw.Close()
	_ = f.Close()

	ap := NewArchiveProvider(NewClient(ClientConfig{}))
	ap.MaxZipEntries = 5
	if _, err := ap.Probe(context.Background(), importer.Credentials{Mode: importer.ModeArchiveJSON, ArchivePath: countZip}); !errors.Is(err, importer.ErrUnsafePath) {
		t.Fatalf("expected ErrUnsafePath for ZIP entry count limit, got %v", err)
	}

	// 2. Cumulative ZIP parse budget rejected
	budgetZip := filepath.Join(tmp, "budget.zip")
	f2, _ := os.Create(budgetZip)
	zw2 := zip.NewWriter(f2)
	row := `[{"id":"1345678901234567891","channel_id":"55","guild_id":"66","content":"` + strings.Repeat("x", 250) + `","timestamp":"2026-03-01T10:00:00Z","author":{"id":"u1","username":"a"}}]`
	for i := 0; i < 3; i++ {
		w, _ := zw2.Create(fmt.Sprintf("ch_page_%d.json", i+1))
		_, _ = w.Write([]byte(row))
	}
	_ = zw2.Close()
	_ = f2.Close()

	ap2 := NewArchiveProvider(NewClient(ClientConfig{}))
	ap2.MaxTotalParseBytes = 500
	if _, err := ap2.Probe(context.Background(), importer.Credentials{Mode: importer.ModeArchiveJSON, ArchivePath: budgetZip}); !errors.Is(err, importer.ErrUnsafePath) {
		t.Fatalf("expected ErrUnsafePath for cumulative ZIP parse budget, got %v", err)
	}

	// 3. Provider implements importer.ArchiveEvictor
	prov := NewProvider(NewClient(ClientConfig{}))
	var ev importer.ArchiveEvictor = prov
	ev.EvictArchive(countZip)

	// 4. User-facing error copy on empty and non-Discord JSON files
	emptyPath := filepath.Join(tmp, "empty.json")
	_ = os.WriteFile(emptyPath, nil, 0o644)
	if _, err := ap2.Probe(context.Background(), importer.Credentials{Mode: importer.ModeArchiveJSON, ArchivePath: emptyPath}); err == nil || !strings.HasPrefix(err.Error(), "This file is empty.") {
		t.Fatalf("expected user-friendly empty-file message, got %v", err)
	}
	badJSONPath := filepath.Join(tmp, "not_discord.json")
	_ = os.WriteFile(badJSONPath, []byte(`{"hello":"world"}`), 0o644)
	if _, err := ap2.Probe(context.Background(), importer.Credentials{Mode: importer.ModeArchiveJSON, ArchivePath: badJSONPath}); err == nil || !strings.Contains(err.Error(), "DiscordChatExporter JSON") {
		t.Fatalf("expected user-friendly unsupported-export message, got %v", err)
	}
}
