package api

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/importer"
	"github.com/user1303836/wzyrm/internal/importer/discord"
	"github.com/user1303836/wzyrm/internal/model"
)

type mockDiscordState struct {
	mu                   sync.Mutex
	intentFlags          int
	searchCalls          int
	historyCalls         int
	refreshCalls         int
	guilds               []map[string]any
	channelsByGuild      map[string][]map[string]any
	searchPages          [][]map[string]any // newest -> oldest pages
	searchByGuild        map[string][][]map[string]any
	searchThreadsByGuild map[string][]map[string]any
	searchPageSize       int
	historyByChannel     map[string][]map[string]any
	cdnAssets            map[string][]byte
	cdnContentTypes      map[string]string
	cdnHandlers          map[string]http.HandlerFunc
	cdnHits              int
	emptyRefresh         bool
	beforeHistoryReq     func(channelID, before string)
	beforeHistoryReqCtx  func(ctx context.Context, channelID, before string)
	failAuthOnHistory    func(channelID, before string) bool
}

func newMockDiscordServer(t *testing.T, st *mockDiscordState) *httptest.Server {
	t.Helper()
	var ts *httptest.Server
	ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/cdn/") {
			st.mu.Lock()
			st.cdnHits++
			custom := st.cdnHandlers[r.URL.Path]
			data, ok := st.cdnAssets[r.URL.Path]
			ct := st.cdnContentTypes[r.URL.Path]
			st.mu.Unlock()
			if custom != nil {
				custom(w, r)
				return
			}
			if !ok {
				http.NotFound(w, r)
				return
			}
			if ct == "" {
				ct = "application/octet-stream"
			}
			w.Header().Set("Content-Type", ct)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(data)
			return
		}

		auth := r.Header.Get("Authorization")
		if auth == "" || strings.Contains(auth, "bad-token") {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"message":"401: Unauthorized"}`))
			return
		}

		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v10/users/@me":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":          "900001",
				"username":    "wzyrm-importer-bot",
				"global_name": "wzyrm Importer",
				"bot":         strings.HasPrefix(auth, "Bot "),
			})

		case r.Method == http.MethodGet && r.URL.Path == "/api/v10/applications/@me":
			st.mu.Lock()
			flags := st.intentFlags
			st.mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":    "777000111222333444",
				"name":  "My wzyrm Bot",
				"flags": flags,
			})

		case r.Method == http.MethodGet && r.URL.Path == "/api/v10/users/@me/guilds":
			st.mu.Lock()
			gs := st.guilds
			st.mu.Unlock()
			if len(gs) == 0 {
				gs = []map[string]any{{"id": "1001", "name": "Studio Stash", "owner": true}}
			}
			_ = json.NewEncoder(w).Encode(gs)

		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v10/guilds/") && strings.HasSuffix(r.URL.Path, "/channels"):
			gid := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/v10/guilds/"), "/channels")
			st.mu.Lock()
			chs := st.channelsByGuild[gid]
			st.mu.Unlock()
			if len(chs) == 0 {
				chs = []map[string]any{
					{"id": "2001", "guild_id": gid, "name": "Creative", "type": 4, "position": 0},
					{"id": "3001", "guild_id": gid, "parent_id": "2001", "name": "inspo", "type": 0, "position": 1},
					{"id": "3002", "guild_id": gid, "parent_id": "2001", "name": "refs", "type": 0, "position": 2},
					{"id": "3003", "guild_id": gid, "parent_id": "2001", "name": "discord-empty", "type": 0, "position": 3},
				}
			}
			_ = json.NewEncoder(w).Encode(chs)

		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v10/guilds/") && strings.HasSuffix(r.URL.Path, "/threads/active"):
			_ = json.NewEncoder(w).Encode(map[string]any{"threads": []any{}})

		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/threads/archived/"):
			_ = json.NewEncoder(w).Encode(map[string]any{"threads": []any{}, "has_more": false})

		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v10/guilds/") && strings.HasSuffix(r.URL.Path, "/messages/search"):
			gid := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/v10/guilds/"), "/messages/search")
			st.mu.Lock()
			st.searchCalls++
			maxID := r.URL.Query().Get("max_id")
			pages := st.searchByGuild[gid]
			if len(pages) == 0 && gid == "1001" {
				pages = st.searchPages
			}
			var all []map[string]any
			for _, page := range pages {
				all = append(all, page...)
			}
			var hits []map[string]any
			for _, m := range all {
				id, _ := m["id"].(string)
				if maxID != "" && discord.CompareSnowflakes(id, maxID) >= 0 {
					continue
				}
				hits = append(hits, m)
			}
			total := len(all)
			pageSize := st.searchPageSize
			if pageSize <= 0 {
				pageSize = 3
			}
			if len(hits) > pageSize {
				hits = hits[:pageSize]
			}
			groups := make([][]map[string]any, 0, len(hits))
			for _, h := range hits {
				cp := make(map[string]any, len(h)+1)
				for k, v := range h {
					cp[k] = v
				}
				cp["hit"] = true
				groups = append(groups, []map[string]any{cp})
			}
			threads := st.searchThreadsByGuild[gid]
			if threads == nil {
				threads = []map[string]any{}
			}
			st.mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"total_results": total,
				"messages":      groups,
				"threads":       threads,
			})

		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/v10/channels/") && strings.HasSuffix(r.URL.Path, "/messages"):
			parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/v10/channels/"), "/")
			cid := parts[0]
			before := r.URL.Query().Get("before")
			st.mu.Lock()
			hook := st.beforeHistoryReq
			hookCtx := st.beforeHistoryReqCtx
			failAuth := st.failAuthOnHistory
			st.mu.Unlock()
			if hook != nil {
				hook(cid, before)
			}
			if hookCtx != nil {
				hookCtx(r.Context(), cid, before)
			}
			if failAuth != nil && failAuth(cid, before) {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"message":"401: Unauthorized"}`))
				return
			}

			st.mu.Lock()
			st.historyCalls++
			all := st.historyByChannel[cid]
			var out []map[string]any
			for _, m := range all {
				id, _ := m["id"].(string)
				if before != "" && discord.CompareSnowflakes(id, before) >= 0 {
					continue
				}
				out = append(out, m)
			}
			// Return at most 100 per call (standard Discord page limit).
			if len(out) > 100 {
				out = out[:100]
			}
			st.mu.Unlock()
			_ = json.NewEncoder(w).Encode(out)

		case r.Method == http.MethodPost && r.URL.Path == "/api/v10/attachments/refresh-urls":
			var body struct {
				AttachmentURLs []string `json:"attachment_urls"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			st.mu.Lock()
			st.refreshCalls++
			retEmpty := st.emptyRefresh
			st.mu.Unlock()

			if retEmpty {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"refreshed_urls": []any{},
				})
				return
			}

			futureEx := strconv.FormatInt(time.Now().Add(24*time.Hour).Unix(), 16)
			refreshed := make([]map[string]string, 0, len(body.AttachmentURLs))
			for _, orig := range body.AttachmentURLs {
				u, err := url.Parse(orig)
				if err != nil {
					continue
				}
				q := u.Query()
				q.Set("ex", futureEx)
				u.RawQuery = q.Encode()
				refreshed = append(refreshed, map[string]string{
					"original":  orig,
					"refreshed": u.String(),
				})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"refreshed_urls": refreshed,
			})

		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(ts.Close)
	return ts
}

func wireMockDiscordProvider(t *testing.T, srv *Server, mockTS *httptest.Server) {
	t.Helper()
	u, err := url.Parse(mockTS.URL)
	if err != nil {
		t.Fatal(err)
	}
	client := discord.NewClient(discord.ClientConfig{
		APIBaseURL:        mockTS.URL + "/api/v10",
		HTTPClient:        mockTS.Client(),
		CDNHTTPClient:     mockTS.Client(),
		AllowTestCDNHosts: []string{u.Host, u.Hostname()},
		LimiterFactory: func(mode string) *discord.RateLimiter {
			return discord.NewRateLimiter(discord.RateLimiterConfig{
				Mode:      mode,
				GlobalRPS: 1000,
			})
		},
	})
	srv.Importer().RegisterProvider(discord.NewProvider(client))
	srv.Importer().SetDiskSpaceGuard(0, nil)
	t.Cleanup(func() {
		srv.Importer().Shutdown(context.Background())
	})
}

func doJSONReq(h http.Handler, method, target string, body any, headers map[string]string) *httptest.ResponseRecorder {
	var r io.Reader
	hdrs := map[string]string{}
	for k, v := range headers {
		hdrs[k] = v
	}
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
		if _, ok := hdrs["Content-Type"]; !ok {
			hdrs["Content-Type"] = "application/json"
		}
	}
	return doReq(h, method, target, r, hdrs)
}

func waitBatchTerminal(t *testing.T, h http.Handler, batchID string) importer.BatchView {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		rec := doReq(h, http.MethodGet, "/api/v1/imports/batches/"+batchID, nil, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET batch %s: status=%d body=%s", batchID, rec.Code, rec.Body.String())
		}
		var b importer.BatchView
		if err := json.Unmarshal(rec.Body.Bytes(), &b); err != nil {
			t.Fatalf("decode batch: %v", err)
		}
		switch b.Status {
		case "completed", "partial", "failed", "cancelled", "rolled_back":
			return b
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for batch %s to finish", batchID)
	return importer.BatchView{}
}

func TestImportProvidersAuthScopeRelocationAndBotIntent(t *testing.T) {
	srv, database := newTestServer(t)
	st := &mockDiscordState{intentFlags: 0}
	mockTS := newMockDiscordServer(t, st)
	wireMockDiscordProvider(t, srv, mockTS)
	h := srv.Handler()

	// 1. Providers endpoint returns all 3 modes enabled + Cache-Control: no-store.
	rec := doReq(h, http.MethodGet, "/api/v1/imports/providers", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /providers: status=%d body=%s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("expected Cache-Control: no-store, got %q", got)
	}
	var provResp struct {
		Providers []importer.ProviderCapability `json:"providers"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &provResp); err != nil {
		t.Fatal(err)
	}
	if len(provResp.Providers) != 1 || provResp.Providers[0].ID != "discord" {
		t.Fatalf("unexpected providers: %+v", provResp.Providers)
	}
	modeEnabled := map[string]bool{}
	for _, m := range provResp.Providers[0].Modes {
		modeEnabled[m.ID] = m.Enabled
	}
	for _, want := range []string{importer.ModeArchiveJSON, importer.ModeAPIBot, importer.ModeAPIUser} {
		if !modeEnabled[want] {
			t.Fatalf("expected mode %q enabled, got %+v", want, modeEnabled)
		}
	}

	// 2. Non-admin scoped token is denied with 403 on all /api/v1/imports/* routes.
	rawTok, _, err := database.CreateAPIToken(t.Context(), "scoped-agent", []string{"channels:read", "items:write"}, "agent:test")
	if err != nil {
		t.Fatal(err)
	}
	rec = doReq(h, http.MethodGet, "/api/v1/imports/providers", nil, map[string]string{
		"Authorization": "Bearer " + rawTok,
	})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-admin token on /providers, got %d", rec.Code)
	}

	// 3. Bot connect with missing MESSAGE_CONTENT intent returns 422 + portal & invite links.
	rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/sessions", map[string]any{
		"provider": "discord",
		"mode":     "api_bot",
		"token":    "bot-secret-token-xyz",
	}, nil)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 for missing intent, got %d body=%s", rec.Code, rec.Body.String())
	}
	var intentErr map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &intentErr); err != nil {
		t.Fatal(err)
	}
	if intentErr["error"] != "message_content_intent_disabled" {
		t.Fatalf("unexpected 422 error code: %+v", intentErr)
	}
	if intentErr["application_id"] != "777000111222333444" ||
		!strings.Contains(fmt.Sprint(intentErr["developer_portal_url"]), "777000111222333444/bot") ||
		!strings.Contains(fmt.Sprint(intentErr["invite_url"]), "permissions=66560") {
		t.Fatalf("missing guided intent fields: %+v", intentErr)
	}

	// 4. Enable MESSAGE_CONTENT intent -> 200 OK with invite URL, sources work, token never hits disk.
	st.mu.Lock()
	st.intentFlags = discord.FlagGatewayMessageContent
	st.mu.Unlock()

	rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/sessions", map[string]any{
		"provider": "discord",
		"mode":     "api_bot",
		"token":    "bot-secret-token-xyz",
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for valid bot connect, got %d body=%s", rec.Code, rec.Body.String())
	}
	var sess importer.SessionInfo
	if err := json.Unmarshal(rec.Body.Bytes(), &sess); err != nil {
		t.Fatal(err)
	}
	if sess.SessionID == "" || sess.ApplicationID != "777000111222333444" ||
		!strings.Contains(sess.InviteURL, "permissions=66560") ||
		sess.MessageContentEnabled == nil || !*sess.MessageContentEnabled {
		t.Fatalf("unexpected session info: %+v", sess)
	}

	// Verify RAM-only guarantee: token string must NOT appear in SQLite DB file.
	dbBytes, err := os.ReadFile(srv.cfg.DBPath())
	if err == nil && bytes.Contains(dbBytes, []byte("bot-secret-token-xyz")) {
		t.Fatal("security violation: Discord token found in wzyrm.db on disk!")
	}

	// Sources discovery (root + guild containers).
	rec = doReq(h, http.MethodGet, "/api/v1/imports/sessions/"+sess.SessionID+"/sources", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /sources: status=%d body=%s", rec.Code, rec.Body.String())
	}
	var srcInfo importer.SourceInfo
	if err := json.Unmarshal(rec.Body.Bytes(), &srcInfo); err != nil {
		t.Fatal(err)
	}
	if len(srcInfo.Guilds) != 1 || srcInfo.Guilds[0].ID != "1001" {
		t.Fatalf("unexpected guilds: %+v", srcInfo.Guilds)
	}

	rec = doReq(h, http.MethodGet, "/api/v1/imports/sessions/"+sess.SessionID+"/sources?guild_id=1001&include_threads=1", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /sources?guild_id=1001: status=%d body=%s", rec.Code, rec.Body.String())
	}
	var tree importer.ContainerTree
	if err := json.Unmarshal(rec.Body.Bytes(), &tree); err != nil {
		t.Fatal(err)
	}
	if len(tree.Categories) != 1 || len(tree.Channels) != 3 {
		t.Fatalf("unexpected container tree: %+v", tree)
	}

	// DELETE session explicitly wipes RAM token.
	rec = doReq(h, http.MethodDelete, "/api/v1/imports/sessions/"+sess.SessionID, nil, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE session: expected 204, got %d", rec.Code)
	}
	rec = doReq(h, http.MethodGet, "/api/v1/imports/sessions/"+sess.SessionID+"/sources", nil, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 after session wipe, got %d", rec.Code)
	}

	// 5. Relocation blocks /api/v1/imports/* writes with 409 library_relocated.
	if err := database.SetRelocatedTo(t.Context(), "https://newhub.example"); err != nil {
		t.Fatal(err)
	}
	rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/sessions", map[string]any{
		"provider": "discord", "mode": "api_bot", "token": "bot-secret-token-xyz",
	}, nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 when relocated, got %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestImportSearchPreviewSelectionAuthorToggleRepliesAndFTS(t *testing.T) {
	srv, database := newTestServer(t)
	// Build 5 messages across 2 Search pages (pageSize=3 in mock):
	// m5 (newest, page 1): alice, shadertoy.com link + reply to m1 (oldest, page 2!)
	// m4 (page 1): spammer author (will be excluded by excluded_author_ids)
	// m3 (page 1): bob, explicit message ID excluded
	// m2 (page 2, unfetched in preview!): tenor.com link (will be excluded server-side by excluded_domains!)
	// m1 (page 2, unfetched in preview!): alice, shadertoy.com link + rich embed + reply to filtered-out m0!
	makeMsg := func(id, authorID, authorName string, bot bool, content, ts string, embeds []map[string]any, ref map[string]any) map[string]any {
		m := map[string]any{
			"id":         id,
			"channel_id": "3001",
			"content":    content,
			"timestamp":  ts,
			"author": map[string]any{
				"id":          authorID,
				"username":    strings.ToLower(authorName),
				"global_name": authorName,
				"bot":         bot,
			},
			"embeds": embeds,
		}
		if ref != nil {
			m["message_reference"] = ref
		}
		return m
	}

	t1 := time.Date(2025, 11, 1, 10, 0, 0, 0, time.UTC)
	id1 := discord.FormatSnowflake(discord.TimeToSnowflake(t1))
	id2 := discord.FormatSnowflake(discord.TimeToSnowflake(t1.Add(1 * time.Hour)))
	id3 := discord.FormatSnowflake(discord.TimeToSnowflake(t1.Add(2 * time.Hour)))
	id4 := discord.FormatSnowflake(discord.TimeToSnowflake(t1.Add(3 * time.Hour)))
	id5 := discord.FormatSnowflake(discord.TimeToSnowflake(t1.Add(4 * time.Hour)))
	id0 := discord.FormatSnowflake(discord.TimeToSnowflake(t1.Add(-1 * time.Hour)))

	st := &mockDiscordState{
		intentFlags: discord.FlagGatewayMessageContent,
		searchPages: [][]map[string]any{
			{
				makeMsg(id5, "u-alice", "Alice", false, "Follow-up caustics note https://shadertoy.com/view/caustics2", t1.Add(4*time.Hour).Format(time.RFC3339),
					[]map[string]any{{"url": "https://shadertoy.com/view/caustics2", "title": "Caustics Followup"}},
					map[string]any{"message_id": id1, "channel_id": "3001", "guild_id": "1001"}),
				makeMsg(id4, "u-spam", "MEE6", true, "Welcome link https://example.com/welcome", t1.Add(3*time.Hour).Format(time.RFC3339),
					[]map[string]any{{"url": "https://example.com/welcome", "title": "Welcome"}}, nil),
				makeMsg(id3, "u-bob", "Bob", false, "Skip this link https://example.com/skipme", t1.Add(2*time.Hour).Format(time.RFC3339),
					[]map[string]any{{"url": "https://example.com/skipme", "title": "Skip Me"}}, nil),
			},
			{
				makeMsg(id2, "u-carol", "Carol", false, "Funny gif https://tenor.com/view/cat-123", t1.Add(1*time.Hour).Format(time.RFC3339),
					[]map[string]any{{"url": "https://tenor.com/view/cat-123", "title": "Cat GIF"}}, nil),
				makeMsg(id1, "u-alice", "Alice", false, "Water caustics breakdown https://shadertoy.com/view/caustics1", t1.Format(time.RFC3339),
					[]map[string]any{{"url": "https://shadertoy.com/view/caustics1", "title": "Water Caustics Shader"}},
					map[string]any{"message_id": id0, "channel_id": "3001", "guild_id": "1001"}),
			},
		},
	}
	mockTS := newMockDiscordServer(t, st)
	wireMockDiscordProvider(t, srv, mockTS)
	h := srv.Handler()

	// Connect Bot session.
	rec := doJSONReq(h, http.MethodPost, "/api/v1/imports/sessions", map[string]any{
		"provider": "discord", "mode": "api_bot", "token": "bot-valid",
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("create session failed: %d %s", rec.Code, rec.Body.String())
	}
	var sess importer.SessionInfo
	_ = json.Unmarshal(rec.Body.Bytes(), &sess)

	// Create batch using UI field aliases (guild_ids, strategy, query, keep_threads, include_authors, include_replies).
	rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches", map[string]any{
		"provider":   "discord",
		"mode":       "api_bot",
		"session_id": sess.SessionID,
		"label":      "Studio Inspo",
		"scope": map[string]any{
			"guild_ids":       []string{"1001"},
			"channel_ids":     []string{"3001"},
			"include_threads": true,
		},
		"mapping": map[string]any{
			"strategy": "mirror",
		},
		"filters": map[string]any{
			"has": []string{"link"},
		},
		"options": map[string]any{
			"preserve_timestamps":  true,
			"keep_threads":         true,
			"download_attachments": true,
			"include_authors":      true,
			"include_replies":      true,
			"skip_duplicates":      true,
			"batch_tag":            "from-discord",
		},
	}, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create batch failed: %d %s", rec.Code, rec.Body.String())
	}
	var batch importer.BatchView
	_ = json.Unmarshal(rec.Body.Bytes(), &batch)

	// Lazy preview page 1 (only fetches first 3 hits — page 2 stays unfetched!).
	rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches/"+batch.ID+"/preview", map[string]any{
		"limit": 3,
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("preview failed: %d %s", rec.Code, rec.Body.String())
	}
	var page1 importer.PreviewPageResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &page1); err != nil {
		t.Fatal(err)
	}
	if page1.QueryEngine != importer.QueryEngineSearchAPI || !page1.HasMore || page1.NextCursor == nil ||
		page1.TotalResults == nil || *page1.TotalResults != 5 || !page1.TotalIsApproximate ||
		page1.SnapshotMaxID == "" || len(page1.Items) != 3 {
		t.Fatalf("unexpected preview page1: %+v", page1)
	}

	// Update selection: exclude id3, author u-spam, and domain tenor.com (which is on UNFETCHED page 2!).
	rec = doJSONReq(h, http.MethodPatch, "/api/v1/imports/batches/"+batch.ID+"/selection", map[string]any{
		"mode":                "exclude",
		"ids":                 []string{id3},
		"excluded_author_ids": []string{"u-spam"},
		"excluded_domains":    []string{"tenor.com"},
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("update selection failed: %d %s", rec.Code, rec.Body.String())
	}

	// PATCH batch mapping only -> selection_reset MUST be false!
	rec = doJSONReq(h, http.MethodPatch, "/api/v1/imports/batches/"+batch.ID, map[string]any{
		"mapping": map[string]any{"strategy": "mirror", "dm_category_name": "Discord DMs"},
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch mapping failed: %d %s", rec.Code, rec.Body.String())
	}
	var patchRes struct {
		Batch          importer.BatchView `json:"batch"`
		SelectionReset bool               `json:"selection_reset"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &patchRes)
	if patchRes.SelectionReset || len(patchRes.Batch.Selection.ExcludedDomains) != 1 {
		t.Fatalf("expected selection preserved on mapping change, got reset=%v sel=%+v", patchRes.SelectionReset, patchRes.Batch.Selection)
	}

	// Start commit (Mode A2: staged page 1 + streamed remainder page 2).
	rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches/"+batch.ID+"/start", map[string]any{
		"session_id": sess.SessionID,
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("start batch failed: %d %s", rec.Code, rec.Body.String())
	}

	done := waitBatchTerminal(t, h, batch.ID)
	if done.Status != "completed" {
		t.Fatalf("expected completed, got %s err=%v", done.Status, done.Error)
	}
	// Only id1 and id5 should be imported (id3 unchecked, id4 excluded author, id2 excluded domain on page 2!).
	if done.Stats.ImportedItems != 2 || done.Stats.SkippedExcluded != 3 {
		t.Fatalf("expected 2 imported + 3 excluded, got %+v", done.Stats)
	}
	// Ephemeral staging DB must be deleted on completion and RAM session wiped.
	if importer.StagingDBExists(srv.cfg.DataDir, batch.ID) {
		t.Fatal("staging DB was not removed after batch completion")
	}
	if srv.Importer().Sessions.Has(sess.SessionID) {
		t.Fatal("RAM session was not wiped after batch completion")
	}

	// Verify imported items in #inspo: timestamps, ULID order, source_device="", author_name, link_embeds.status='ready', reply links, FTS5!
	ch, err := database.GetChannel(t.Context(), "inspo")
	if err != nil {
		t.Fatalf("expected mirrored #inspo channel: %v", err)
	}
	items, err := database.ListItems(t.Context(), db.ListItemsFilter{ChannelID: ch.ID, Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 {
		t.Fatalf("expected 2 items in #inspo, got %d", len(items))
	}
	// ListItems returns newest-first; items[0] should be id5, items[1] should be id1!
	var item1, item5 *model.Item
	for i := range items {
		it := &items[i]
		if it.SourceDevice != "" {
			t.Fatalf("expected empty source_device, got %q", it.SourceDevice)
		}
		if it.ActorID != "import:discord" {
			t.Fatalf("expected actor_id import:discord, got %q", it.ActorID)
		}
		if it.AuthorName != "Alice" {
			t.Fatalf("expected AuthorName=Alice, got %q", it.AuthorName)
		}
		if len(it.Links) != 1 || it.Links[0].Status != "ready" {
			t.Fatalf("expected 1 link embed with status='ready', got %+v", it.Links)
		}
		hasTag := false
		for _, tg := range it.Tags {
			if tg.Name == "from-discord" {
				hasTag = true
				break
			}
		}
		if !hasTag {
			t.Fatalf("expected batch tag 'from-discord', got %+v", it.Tags)
		}
		if strings.Contains(it.Body, "caustics1") {
			item1 = it
		} else if strings.Contains(it.Body, "caustics2") {
			item5 = it
		}
	}
	if item1 == nil || item5 == nil {
		t.Fatalf("missing expected imported items: %+v", items)
	}
	if !(item1.ID < item5.ID) {
		t.Fatalf("expected historical ULID order item1.ID (%s) < item5.ID (%s)", item1.ID, item5.ID)
	}
	// Verify item5 has reply item_ref pointing to item1!
	full5, err := database.GetItem(t.Context(), item5.ID)
	if err != nil {
		t.Fatal(err)
	}
	foundReplyRef := false
	for _, ref := range full5.Refs {
		if ref.Relation == "reply" && ref.TargetItemID == item1.ID {
			foundReplyRef = true
		}
	}
	if !foundReplyRef {
		t.Fatalf("expected reply item_ref from item5 -> item1, got refs=%+v", full5.Refs)
	}
	// Verify item1 stores metadata_json.import.reply_to snapshot for filtered-out parent id0!
	impMeta, _ := item1.Metadata["import"].(map[string]any)
	replySnap, _ := impMeta["reply_to"].(map[string]any)
	if replySnap == nil || replySnap["message_id"] != id0 {
		t.Fatalf("expected reply_to snapshot for filtered parent %s, got %+v", id0, impMeta)
	}

	// Verify FTS5 search indexes imported body & link title immediately!
	rec = doReq(h, http.MethodGet, "/api/v1/search?q=caustics", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("search failed: %d", rec.Code)
	}
	var sRes struct {
		Results []model.Item `json:"results"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &sRes)
	if len(sRes.Results) != 2 {
		t.Fatalf("expected 2 FTS5 search hits for 'caustics', got %d", len(sRes.Results))
	}

	// Verify author_name toggle OFF omits AuthorName and sets author_kind="user" even for bots!
	rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/sessions", map[string]any{
		"provider": "discord", "mode": "api_bot", "token": "bot-valid-2",
	}, nil)
	var sess2 importer.SessionInfo
	_ = json.Unmarshal(rec.Body.Bytes(), &sess2)

	rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches", map[string]any{
		"provider":   "discord",
		"mode":       "api_bot",
		"session_id": sess2.SessionID,
		"scope":      map[string]any{"guild_id": "1001", "channel_ids": []string{"3001"}},
		"mapping":    map[string]any{"strategy": "single", "target_channel_slug": "general"},
		"filters":    map[string]any{"has": []string{"link"}},
		"options": map[string]any{
			"include_author_names": false,
			"skip_duplicates":      false,
		},
	}, nil)
	var batchNoAuth importer.BatchView
	_ = json.Unmarshal(rec.Body.Bytes(), &batchNoAuth)

	// Preview page 1 and test PATCH changing filters resets selection!
	rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches/"+batchNoAuth.ID+"/preview", map[string]any{"limit": 3}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("preview2 failed: %d", rec.Code)
	}
	_ = doJSONReq(h, http.MethodPatch, "/api/v1/imports/batches/"+batchNoAuth.ID+"/selection", map[string]any{
		"mode": "include", "ids": []string{id4},
	}, nil)
	rec = doJSONReq(h, http.MethodPatch, "/api/v1/imports/batches/"+batchNoAuth.ID, map[string]any{
		"filters": map[string]any{"has": []string{"link"}, "keyword": "Welcome"},
	}, nil)
	var patch2 struct {
		SelectionReset bool `json:"selection_reset"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &patch2)
	if !patch2.SelectionReset {
		t.Fatal("expected selection_reset=true when filters change")
	}

	// Re-preview & cherry-pick ONLY id4 (bot message) in `include` mode — zero extra Search API calls during commit!
	rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches/"+batchNoAuth.ID+"/preview", map[string]any{"limit": 3}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("re-preview failed: %d", rec.Code)
	}
	_ = doJSONReq(h, http.MethodPatch, "/api/v1/imports/batches/"+batchNoAuth.ID+"/selection", map[string]any{
		"mode": "include", "ids": []string{id4},
	}, nil)

	st.mu.Lock()
	callsBeforeCommit := st.searchCalls
	st.mu.Unlock()

	rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches/"+batchNoAuth.ID+"/start", map[string]any{
		"session_id": sess2.SessionID,
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("start include batch failed: %d %s", rec.Code, rec.Body.String())
	}
	done2 := waitBatchTerminal(t, h, batchNoAuth.ID)
	if done2.Status != "completed" || done2.Stats.ImportedItems != 1 {
		t.Fatalf("expected 1 cherry-picked item, got status=%s stats=%+v", done2.Status, done2.Stats)
	}
	st.mu.Lock()
	callsAfterCommit := st.searchCalls
	st.mu.Unlock()
	if callsAfterCommit != callsBeforeCommit {
		t.Fatalf("include mode must make ZERO extra Search API calls during commit: before=%d after=%d", callsBeforeCommit, callsAfterCommit)
	}

	genCh, _ := database.GetChannel(t.Context(), "general")
	genItems, _ := database.ListItems(t.Context(), db.ListItemsFilter{ChannelID: genCh.ID, Limit: 10})
	if len(genItems) != 1 || genItems[0].AuthorName != "" || genItems[0].AuthorKind != "user" {
		t.Fatalf("expected empty author_name and author_kind=user when include_author_names=false, got %+v", genItems)
	}
}

func buildImportTestZip(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		fw, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fw.Write(content); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestImportArchivesAllFormatsAndPreviewMediaProxy(t *testing.T) {
	srv, database := newTestServer(t)
	pngBytes := []byte("\x89PNG\r\n\x1a\nfake-png-payload-123456")
	refreshedBytes := []byte("\x89PNG\r\n\x1a\nrefreshed-cdn-image-999")
	st := &mockDiscordState{
		intentFlags: discord.FlagGatewayMessageContent,
		cdnAssets: map[string][]byte{
			"/cdn/attachments/1/2/recovered.png": refreshedBytes,
		},
		cdnContentTypes: map[string]string{
			"/cdn/attachments/1/2/recovered.png": "image/png",
		},
	}
	mockTS := newMockDiscordServer(t, st)
	wireMockDiscordProvider(t, srv, mockTS)
	h := srv.Handler()

	// Non-admin token for 403 proxy check.
	nonAdminTok, _, err := database.CreateAPIToken(t.Context(), "reader-only", []string{"channels:read"}, "agent:reader")
	if err != nil {
		t.Fatal(err)
	}

	// --- 1. DCE JSON + local --media via multipart upload (os.OpenRoot) + 200 local preview proxy ---
	dceJSON := `{
		"guild": {"id": "5001", "name": "Offline Vault"},
		"channel": {"id": "6001", "type": "GuildTextChat", "categoryId": "5501", "category": "Design", "name": "posters"},
		"messages": [{
			"id": "1300000000000000001",
			"type": "Default",
			"timestamp": "2025-10-10T12:00:00Z",
			"content": "Local poster drop",
			"author": {"id": "u1", "name": "alice", "nickname": "Alice"},
			"attachments": [{
				"id": "att1",
				"url": "posters_Files/poster.png",
				"fileName": "poster.png",
				"fileSizeBytes": 31
			}]
		}]
	}`
	var mpBuf bytes.Buffer
	mw := multipart.NewWriter(&mpBuf)
	addPart := func(field, filename string, data []byte) {
		hdr := make(textproto.MIMEHeader)
		hdr.Set("Content-Disposition", fmt.Sprintf(`form-data; name=%q; filename=%q`, field, filename))
		hdr.Set("Content-Type", "application/octet-stream")
		pw, err := mw.CreatePart(hdr)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = pw.Write(data)
	}
	addPart("files", "dce-export/posters.json", []byte(dceJSON))
	addPart("files", "dce-export/posters_Files/poster.png", pngBytes)
	_ = mw.Close()

	rec := doReq(h, http.MethodPost, "/api/v1/imports/archives", &mpBuf, map[string]string{
		"Content-Type": mw.FormDataContentType(),
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("DCE multipart upload failed: %d %s", rec.Code, rec.Body.String())
	}
	var dceSum importer.ArchiveSummary
	_ = json.Unmarshal(rec.Body.Bytes(), &dceSum)
	if dceSum.Format != discord.FormatDCEJSON || !dceSum.HasLocalMedia || dceSum.MessageCountEstimate != 1 {
		t.Fatalf("unexpected DCE summary: %+v", dceSum)
	}

	rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches", map[string]any{
		"provider":   "discord",
		"mode":       "archive_json",
		"archive_id": dceSum.ArchiveID,
		"scope":      map[string]any{"channel_ids": []string{"6001"}},
		"mapping":    map[string]any{"strategy": "mirror"},
	}, nil)
	var dceBatch importer.BatchView
	_ = json.Unmarshal(rec.Body.Bytes(), &dceBatch)

	rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches/"+dceBatch.ID+"/preview", nil, nil)
	var dcePrev importer.PreviewPageResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &dcePrev)
	if len(dcePrev.Items) != 1 || len(dcePrev.Items[0].Attachments) != 1 {
		t.Fatalf("unexpected DCE preview: %+v", dcePrev)
	}
	proxyURL := dcePrev.Items[0].Attachments[0].MediaProxyURL
	if dcePrev.Items[0].Attachments[0].MediaStatus != importer.MediaStatusLocal {
		t.Fatalf("expected local media_status, got %+v", dcePrev.Items[0].Attachments[0])
	}

	// Non-admin gets 403 on preview media proxy!
	rec = doReq(h, http.MethodGet, proxyURL, nil, map[string]string{"Authorization": "Bearer " + nonAdminTok})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 on proxy for non-admin, got %d", rec.Code)
	}

	// Owner gets 200 with exact local PNG bytes and strict security headers!
	rec = doReq(h, http.MethodGet, proxyURL, nil, nil)
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), pngBytes) {
		t.Fatalf("local preview proxy failed: status=%d len=%d", rec.Code, rec.Body.Len())
	}
	if rec.Header().Get("Cache-Control") != "private, max-age=300" ||
		rec.Header().Get("X-Content-Type-Options") != "nosniff" ||
		rec.Header().Get("Content-Security-Policy") != "sandbox" {
		t.Fatalf("missing security headers on proxy: %+v", rec.Header())
	}

	// Commit DCE batch and verify attachment stored in BlobStore.
	rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches/"+dceBatch.ID+"/start", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("start DCE failed: %d %s", rec.Code, rec.Body.String())
	}
	dceDone := waitBatchTerminal(t, h, dceBatch.ID)
	if dceDone.Status != "completed" || dceDone.Stats.ImportedItems != 1 || dceDone.Stats.ImportedAtts != 1 {
		t.Fatalf("unexpected DCE completion: %+v", dceDone)
	}

	// --- 2. Discrub ZIP via resumable chunked POST -> PATCH (X-Upload-Offset) -> POST /complete ---
	discrubJSON := `[{
		"id": "1300000000000000010",
		"channel_id": "6010",
		"content": "Discrub sample",
		"timestamp": "2025-10-11T12:00:00Z",
		"author": {"id": "u2", "username": "bob"},
		"attachments": [{"id": "da1", "filename": "clip.png", "url": "https://cdn.discordapp.com/attachments/1/2/clip.png", "content_type": "image/png", "size": 31}]
	}]`
	discrubZip := buildImportTestZip(t, map[string][]byte{
		"export/6010_page_1.json":              []byte(discrubJSON),
		"export/6010_media/clip.png":           pngBytes,
	})
	rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/archives", map[string]any{
		"filename":   "discrub.zip",
		"total_size": len(discrubZip),
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("init chunked archive failed: %d %s", rec.Code, rec.Body.String())
	}
	var chunkInit struct {
		ArchiveID string `json:"archive_id"`
		UploadURL string `json:"upload_url"`
		Offset    int64  `json:"offset"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &chunkInit)
	mid := len(discrubZip) / 2
	rec = doReq(h, http.MethodPatch, chunkInit.UploadURL, bytes.NewReader(discrubZip[:mid]), map[string]string{
		"X-Upload-Offset": "0",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("chunk 1 failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = doReq(h, http.MethodPatch, chunkInit.UploadURL, bytes.NewReader(discrubZip[mid:]), map[string]string{
		"X-Upload-Offset": strconv.Itoa(mid),
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("chunk 2 failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = doReq(h, http.MethodPost, chunkInit.UploadURL+"/complete", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("complete discrub zip failed: %d %s", rec.Code, rec.Body.String())
	}
	var discrubSum importer.ArchiveSummary
	_ = json.Unmarshal(rec.Body.Bytes(), &discrubSum)
	if discrubSum.Format != discord.FormatDiscrubZIP || !discrubSum.HasLocalMedia {
		t.Fatalf("unexpected discrub zip summary: %+v", discrubSum)
	}
	rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches", map[string]any{
		"provider": "discord", "mode": "archive_json", "archive_id": discrubSum.ArchiveID,
		"mapping": map[string]any{"strategy": "single", "target_channel_slug": "general"},
	}, nil)
	var discrubBatch importer.BatchView
	_ = json.Unmarshal(rec.Body.Bytes(), &discrubBatch)
	_ = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches/"+discrubBatch.ID+"/start", map[string]any{"skip_preview": true}, nil)
	discrubDone := waitBatchTerminal(t, h, discrubBatch.ID)
	if discrubDone.Status != "completed" || discrubDone.Stats.ImportedItems != 1 || discrubDone.Stats.ImportedAtts != 1 {
		t.Fatalf("discrub zip commit failed: %+v", discrubDone)
	}

	// --- 3. Discord Official Data Package ZIP via local_path (Tauri local-owner mode) ---
	pkgZipBytes := buildImportTestZip(t, map[string][]byte{
		"messages/index.json":           []byte(`{"c6020": "Direct Message with Sam"}`),
		"messages/c6020/channel.json":   []byte(`{"id": "6020", "type": "DM", "name": "Sam"}`),
		"messages/c6020/messages.json":  []byte(`[{"ID": 1300000000000000020, "Timestamp": "2025-10-12 10:00:00", "Contents": "Package note", "Attachments": ""}]`),
	})
	pkgPath := filepath.Join(t.TempDir(), "package.zip")
	if err := os.WriteFile(pkgPath, pkgZipBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	// Non-local-owner admin token is forbidden from registering local_path!
	adminTok, _, err := database.CreateAPIToken(t.Context(), "remote-admin", []string{"*"}, "admin:remote")
	if err != nil {
		t.Fatal(err)
	}
	rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/archives", map[string]any{
		"local_path": pkgPath,
	}, map[string]string{"Authorization": "Bearer " + adminTok})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-LocalOwner local_path, got %d", rec.Code)
	}

	// Loopback LocalOwner succeeds with zero-copy local_path!
	rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/archives", map[string]any{
		"local_path": pkgPath,
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("local_path data package failed: %d %s", rec.Code, rec.Body.String())
	}
	var pkgSum importer.ArchiveSummary
	_ = json.Unmarshal(rec.Body.Bytes(), &pkgSum)
	if pkgSum.Format != discord.FormatDiscordDataPackage || pkgSum.MessageCountEstimate != 1 {
		t.Fatalf("unexpected data package summary: %+v", pkgSum)
	}
	rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches", map[string]any{
		"provider": "discord", "mode": "archive_json", "archive_id": pkgSum.ArchiveID,
		"mapping": map[string]any{"strategy": "mirror"},
	}, nil)
	var pkgBatch importer.BatchView
	_ = json.Unmarshal(rec.Body.Bytes(), &pkgBatch)
	_ = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches/"+pkgBatch.ID+"/start", map[string]any{"skip_preview": true}, nil)
	pkgDone := waitBatchTerminal(t, h, pkgBatch.ID)
	if pkgDone.Status != "completed" || pkgDone.Stats.ImportedItems != 1 {
		t.Fatalf("data package commit failed: %+v", pkgDone)
	}
	// Verify LocalOnly archive file on disk was NOT deleted on batch finish!
	if _, err := os.Stat(pkgPath); err != nil {
		t.Fatalf("LocalOnly user archive file was unexpectedly deleted: %v", err)
	}

	// --- 4. second-skin JSON with expired ?ex= CDN URL: 410 offline -> attach Bot refresh session -> 200 proxy + commit ---
	expiredEx := strconv.FormatInt(time.Now().Add(-48*time.Hour).Unix(), 16)
	expiredURL := mockTS.URL + "/cdn/attachments/1/2/recovered.png?ex=" + expiredEx + "&is=1&hm=abc"
	secondSkinJSON := fmt.Sprintf(`[{
		"message_id": 1300000000000000030,
		"author": "alice",
		"content": "Expired CDN attachment recovery",
		"timestamp": "2025-10-13T12:00:00Z",
		"jump_url": "https://discord.com/channels/1001/3001/1300000000000000030",
		"attachments": [%q]
	}]`, expiredURL)

	var ssBuf bytes.Buffer
	ssMW := multipart.NewWriter(&ssBuf)
	fw, _ := ssMW.CreateFormFile("file", "second-skin.json")
	_, _ = fw.Write([]byte(secondSkinJSON))
	_ = ssMW.Close()

	rec = doReq(h, http.MethodPost, "/api/v1/imports/archives", &ssBuf, map[string]string{
		"Content-Type": ssMW.FormDataContentType(),
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("second-skin upload failed: %d %s", rec.Code, rec.Body.String())
	}
	var ssSum importer.ArchiveSummary
	_ = json.Unmarshal(rec.Body.Bytes(), &ssSum)
	if ssSum.Format != discord.FormatSecondSkin || ssSum.ExpiredAttachmentEstimate != 1 {
		t.Fatalf("unexpected second-skin summary: %+v", ssSum)
	}

	rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches", map[string]any{
		"provider": "discord", "mode": "archive_json", "archive_id": ssSum.ArchiveID,
		"mapping": map[string]any{"strategy": "single", "target_channel_slug": "general"},
	}, nil)
	var ssBatch importer.BatchView
	_ = json.Unmarshal(rec.Body.Bytes(), &ssBatch)

	rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches/"+ssBatch.ID+"/preview", nil, nil)
	var ssPrev importer.PreviewPageResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &ssPrev)
	if len(ssPrev.Items) != 1 || len(ssPrev.Items[0].Attachments) != 1 {
		t.Fatalf("unexpected second-skin preview: %+v", ssPrev)
	}
	ssProxyURL := ssPrev.Items[0].Attachments[0].MediaProxyURL

	// Without Bot refresh session, expired CDN attachment returns 410 Gone!
	rec = doReq(h, http.MethodGet, ssProxyURL, nil, nil)
	if rec.Code != http.StatusGone {
		t.Fatalf("expected 410 Gone for expired offline CDN URL, got %d body=%s", rec.Code, rec.Body.String())
	}

	// Attach optional Bot refresh_session_id -> proxy refreshes URL via POST /attachments/refresh-urls and returns 200!
	rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/sessions", map[string]any{
		"provider": "discord", "mode": "api_bot", "token": "refresh-bot-token",
	}, nil)
	var refreshSess importer.SessionInfo
	_ = json.Unmarshal(rec.Body.Bytes(), &refreshSess)

	rec = doJSONReq(h, http.MethodPatch, "/api/v1/imports/batches/"+ssBatch.ID, map[string]any{
		"refresh_session_id": refreshSess.SessionID,
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch refresh_session_id failed: %d %s", rec.Code, rec.Body.String())
	}

	rec = doReq(h, http.MethodGet, ssProxyURL, nil, nil)
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), refreshedBytes) {
		t.Fatalf("expected 200 with refreshed CDN bytes, got %d len=%d body=%s", rec.Code, rec.Body.Len(), rec.Body.String())
	}

	// Commit second-skin batch using refresh_session_id -> attachment downloaded cleanly!
	rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches/"+ssBatch.ID+"/start", map[string]any{
		"refresh_session_id": refreshSess.SessionID,
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("start second-skin failed: %d %s", rec.Code, rec.Body.String())
	}
	ssDone := waitBatchTerminal(t, h, ssBatch.ID)
	if ssDone.Status != "completed" || ssDone.Stats.ImportedItems != 1 || ssDone.Stats.ImportedAtts != 1 {
		t.Fatalf("expected completed second-skin batch with refreshed attachment, got %+v", ssDone)
	}
}

func TestImportCommitsHistoryBeforeRateLimitRetry(t *testing.T) {
	srv, database := newTestServer(t)
	var secondHits atomic.Int32
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/channels/3001/messages":
			io.WriteString(w, `[{"id":"1350000000000000001","channel_id":"3001","content":"first"}]`)
		case "/channels/3002/messages":
			if secondHits.Add(1) == 1 {
				w.WriteHeader(http.StatusTooManyRequests)
				io.WriteString(w, `{"retry_after":0.1}`)
				return
			}
			io.WriteString(w, `[{"id":"1350000000000000002","channel_id":"3002","content":"second"}]`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer mock.Close()
	mgr := srv.Importer()
	defer mgr.Shutdown(context.Background())
	mgr.RegisterProvider(discord.NewProvider(discord.NewClient(discord.ClientConfig{
		APIBaseURL: mock.URL, HTTPClient: mock.Client(), MaxRateLimitSingleWait: time.Millisecond,
	})))
	sess := mgr.Sessions.Create("discord", importer.ModeAPIBot, "test", importer.ProbeResult{})
	batch, err := mgr.CreateBatch(t.Context(), importer.CreateBatchRequest{
		Mode: importer.ModeAPIBot, SessionID: sess.SessionID,
		Scope:   importer.BatchScope{ChannelIDs: []string{"3001", "3002"}},
		Mapping: importer.BatchMapping{Strategy: "single", TargetChannelSlug: "general"},
		Options: importer.DefaultBatchOptions(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.StartBatch(t.Context(), batch.ID, importer.StartBatchRequest{SkipPreview: true}); err != nil {
		t.Fatal(err)
	}
	done := waitBatchTerminal(t, srv.Handler(), batch.ID)
	ids, err := database.LookupImportedItemIDs(t.Context(), "discord", []string{"1350000000000000001", "1350000000000000002"})
	if err != nil || len(ids) != 2 || done.Status != "completed" || done.Stats.ImportedItems != 2 || secondHits.Load() != 2 {
		t.Fatalf("status=%s scanned=%d imported=%d ids=%v second channel requests=%d err=%v",
			done.Status, done.Stats.ScannedMessages, done.Stats.ImportedItems, ids, secondHits.Load(), err)
	}
}

func TestImportPauseSimulateRestartResumeZeroDuplicates(t *testing.T) {
	srv, database := newTestServer(t)

	// Build 120 messages in channel 3001 (2 Discord History API pages: 100 + 20).
	baseTime := time.Date(2025, 9, 1, 0, 0, 0, 0, time.UTC)
	msgs := make([]map[string]any, 0, 120)
	for i := 119; i >= 0; i-- {
		ts := baseTime.Add(time.Duration(i) * time.Minute)
		id := discord.FormatSnowflake(discord.TimeToSnowflake(ts) + uint64(i))
		msgs = append(msgs, map[string]any{
			"id":         id,
			"channel_id": "3001",
			"content":    fmt.Sprintf("history message #%03d", i),
			"timestamp":  ts.Format(time.RFC3339),
			"author":     map[string]any{"id": "u1", "username": "alice"},
		})
	}

	var hitSecondPage atomic.Bool
	secondPageStarted := make(chan struct{})
	releaseSecondPage := make(chan struct{})
	st := &mockDiscordState{
		intentFlags:      discord.FlagGatewayMessageContent,
		historyByChannel: map[string][]map[string]any{"3001": msgs},
		beforeHistoryReq: func(cid, before string) {
			if before != "" && hitSecondPage.CompareAndSwap(false, true) {
				close(secondPageStarted)
				<-releaseSecondPage
			}
		},
	}
	mockTS := newMockDiscordServer(t, st)
	wireMockDiscordProvider(t, srv, mockTS)
	h := srv.Handler()

	rec := doJSONReq(h, http.MethodPost, "/api/v1/imports/sessions", map[string]any{
		"provider": "discord", "mode": "api_bot", "token": "bot-before-restart",
	}, nil)
	var sess1 importer.SessionInfo
	_ = json.Unmarshal(rec.Body.Bytes(), &sess1)

	rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches", map[string]any{
		"provider":   "discord",
		"mode":       "api_bot",
		"session_id": sess1.SessionID,
		"scope":      map[string]any{"guild_id": "1001", "channel_ids": []string{"3001"}},
		"mapping":    map[string]any{"strategy": "single", "target_channel_slug": "general"},
	}, nil)
	var batch importer.BatchView
	_ = json.Unmarshal(rec.Body.Bytes(), &batch)

	rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches/"+batch.ID+"/start", map[string]any{
		"session_id":   sess1.SessionID,
		"skip_preview": true,
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("start failed: %d %s", rec.Code, rec.Body.String())
	}

	// Wait until page 1 (100 msgs) has committed and runner enters page 2.
	select {
	case <-secondPageStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for runner to reach page 2")
	}

	// Pause cleanly while page 2 is blocked, then release mock handler.
	close(releaseSecondPage)
	rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches/"+batch.ID+"/pause", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("pause failed: %d %s", rec.Code, rec.Body.String())
	}

	// Simulate an abrupt daemon restart:
	// 1. Force DB status back to "running" to exercise MarkInterruptedImportBatchesPaused.
	running := "running"
	if _, err := database.UpdateImportBatch(t.Context(), batch.ID, db.UpdateImportBatchInput{Status: &running}); err != nil {
		t.Fatal(err)
	}
	affected, err := database.MarkInterruptedImportBatchesPaused(t.Context())
	if err != nil || affected != 1 {
		t.Fatalf("MarkInterruptedImportBatchesPaused: affected=%d err=%v", affected, err)
	}
	// 2. Empty RAM SessionStore (simulating fresh hub memory).
	srv.Importer().Sessions.WipeAll()

	// Verify GET reports paused + needs_reauth=true, and resume without session returns 401!
	rec = doReq(h, http.MethodGet, "/api/v1/imports/batches/"+batch.ID, nil, nil)
	var pausedView importer.BatchView
	_ = json.Unmarshal(rec.Body.Bytes(), &pausedView)
	if pausedView.Status != "paused" || !pausedView.NeedsReauth {
		t.Fatalf("expected paused + needs_reauth=true after restart, got status=%s needs_reauth=%v", pausedView.Status, pausedView.NeedsReauth)
	}
	rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches/"+batch.ID+"/resume", nil, nil)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 session_required on resume without session, got %d", rec.Code)
	}

	// Re-authenticate with fresh Bot session and resume -> finishes with exact 120 items and ZERO duplicates!
	rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/sessions", map[string]any{
		"provider": "discord", "mode": "api_bot", "token": "bot-after-restart",
	}, nil)
	var sess2 importer.SessionInfo
	_ = json.Unmarshal(rec.Body.Bytes(), &sess2)

	rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches/"+batch.ID+"/resume", map[string]any{
		"session_id": sess2.SessionID,
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("resume failed: %d %s", rec.Code, rec.Body.String())
	}

	done := waitBatchTerminal(t, h, batch.ID)
	if done.Status != "completed" {
		t.Fatalf("expected completed after resume, got %s err=%v", done.Status, done.Error)
	}
	genCh, _ := database.GetChannel(t.Context(), "general")
	allItems, err := database.ListItems(t.Context(), db.ListItemsFilter{ChannelID: genCh.ID, Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	if len(allItems) != 120 {
		t.Fatalf("expected exact 120 unique items after pause/restart/resume, got %d (stats=%+v)", len(allItems), done.Stats)
	}
}

func TestImportRollbackPreservesNonEmptyDeletesEmptyAndGCsOrphansAndWSGating(t *testing.T) {
	srv, database := newTestServer(t)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)

	blobUnique := []byte("unique-orphan-blob-contents-111111")
	blobShared := []byte("shared-referenced-blob-contents-222")
	st := &mockDiscordState{
		intentFlags: discord.FlagGatewayMessageContent,
		cdnAssets: map[string][]byte{
			"/cdn/attachments/1/1/unique.bin": blobUnique,
			"/cdn/attachments/1/2/shared.bin": blobShared,
		},
	}
	mockTS := newMockDiscordServer(t, st)
	wireMockDiscordProvider(t, srv, mockTS)
	h := srv.Handler()

	// Subscribe 2 WebSocket clients: one owner (*) and one scoped (channels:read only).
	scopedTok, _, err := database.CreateAPIToken(t.Context(), "ws-scoped", []string{"channels:read"}, "agent:ws")
	if err != nil {
		t.Fatal(err)
	}
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/v1/events"
	ownerWS, _, err := websocket.Dial(t.Context(), wsURL, nil)
	if err != nil {
		t.Fatalf("dial owner WS: %v", err)
	}
	defer ownerWS.CloseNow()

	scopedWS, _, err := websocket.Dial(t.Context(), wsURL+"?token="+scopedTok, nil)
	if err != nil {
		t.Fatalf("dial scoped WS: %v", err)
	}
	defer scopedWS.CloseNow()

	ownerEvents := make(chan model.Event, 32)
	scopedEvents := make(chan model.Event, 32)
	readLoop := func(conn *websocket.Conn, ch chan model.Event) {
		for {
			var ev model.Event
			if err := wsjson.Read(t.Context(), conn, &ev); err != nil {
				return
			}
			ch <- ev
		}
	}
	go readLoop(ownerWS, ownerEvents)
	go readLoop(scopedWS, scopedEvents)

	// Prepare 2 newly-created Discord channels (#discord-empty -> deleted on rollback; #refs -> preserved because user posts a manual item)
	// plus pre-existing seeded #inspo (which must NOT be deleted even when emptied).
	futureEx := strconv.FormatInt(time.Now().Add(24*time.Hour).Unix(), 16)
	t1 := time.Date(2025, 10, 1, 10, 0, 0, 0, time.UTC)
	st.historyByChannel = map[string][]map[string]any{
		"3003": {{
			"id": "1310000000000000001", "channel_id": "3003", "content": "Only in discord-empty", "timestamp": t1.Format(time.RFC3339),
			"author": map[string]any{"id": "u1", "username": "alice"},
			"attachments": []map[string]any{{
				"id": "a1", "filename": "unique.bin", "size": len(blobUnique),
				"url": mockTS.URL + "/cdn/attachments/1/1/unique.bin?ex=" + futureEx,
			}},
		}},
		"3002": {{
			"id": "1310000000000000002", "channel_id": "3002", "content": "Imported in refs", "timestamp": t1.Add(time.Minute).Format(time.RFC3339),
			"author": map[string]any{"id": "u1", "username": "alice"},
			"attachments": []map[string]any{{
				"id": "a2", "filename": "shared.bin", "size": len(blobShared),
				"url": mockTS.URL + "/cdn/attachments/1/2/shared.bin?ex=" + futureEx,
			}},
		}},
		"3001": {{
			"id": "1310000000000000003", "channel_id": "3001", "content": "Imported in pre-existing inspo", "timestamp": t1.Add(2*time.Minute).Format(time.RFC3339),
			"author": map[string]any{"id": "u1", "username": "alice"},
		}},
	}

	rec := doJSONReq(h, http.MethodPost, "/api/v1/imports/sessions", map[string]any{
		"provider": "discord", "mode": "api_bot", "token": "bot-rb",
	}, nil)
	var sess importer.SessionInfo
	_ = json.Unmarshal(rec.Body.Bytes(), &sess)

	rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches", map[string]any{
		"provider":   "discord",
		"mode":       "api_bot",
		"session_id": sess.SessionID,
		"scope":      map[string]any{"guild_id": "1001", "channel_ids": []string{"3003", "3002", "3001"}},
		"mapping":    map[string]any{"strategy": "mirror"},
	}, nil)
	var batch importer.BatchView
	_ = json.Unmarshal(rec.Body.Bytes(), &batch)

	_ = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches/"+batch.ID+"/start", map[string]any{
		"session_id":   sess.SessionID,
		"skip_preview": true,
	}, nil)
	done := waitBatchTerminal(t, h, batch.ID)
	if done.Status != "completed" || done.Stats.ImportedItems != 3 || done.Stats.ImportedAtts != 2 {
		t.Fatalf("expected 3 items & 2 atts imported, got %+v", done)
	}

	emptyCh, err := database.GetChannel(t.Context(), "discord-empty")
	if err != nil {
		t.Fatal(err)
	}
	refsCh, err := database.GetChannel(t.Context(), "refs")
	if err != nil {
		t.Fatal(err)
	}
	emptyItems, _ := database.ListItems(t.Context(), db.ListItemsFilter{ChannelID: emptyCh.ID, Limit: 5})
	refsItems, _ := database.ListItems(t.Context(), db.ListItemsFilter{ChannelID: refsCh.ID, Limit: 5})
	uniqueHash := emptyItems[0].Attachments[0].BlobHash
	sharedHash := refsItems[0].Attachments[0].BlobHash

	// Post a manual user item into #refs referencing the SAME shared blob hash!
	if _, _, err := database.CreateItem(t.Context(), db.CreateItemInput{
		ChannelID: refsCh.ID,
		Body:      "Manual user post that must survive rollback",
		Attachments: []db.CreateAttachmentInput{{
			Kind:           "file",
			StorageMode:    "managed",
			StorageBackend: "local",
			BlobHash:       sharedHash,
			Filename:       "shared.bin",
			MimeType:       "application/octet-stream",
			SizeBytes:      int64(len(blobShared)),
		}},
	}); err != nil {
		t.Fatal(err)
	}

	// Execute rollback!
	rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches/"+batch.ID+"/rollback", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("rollback failed: %d %s", rec.Code, rec.Body.String())
	}
	var rbView importer.BatchView
	if err := json.Unmarshal(rec.Body.Bytes(), &rbView); err != nil {
		t.Fatal(err)
	}
	if rbView.Status != "rolled_back" || rbView.Rollback == nil || rbView.Rollback.DeletedItems != 3 {
		t.Fatalf("unexpected rollback view: %+v", rbView)
	}
	if !slices.Contains(rbView.Rollback.RemovedChannelIDs, emptyCh.ID) {
		t.Fatalf("expected empty batch-created #discord-empty removed, got %+v", rbView.Rollback.RemovedChannelIDs)
	}
	if len(rbView.Rollback.PreservedChannels) != 1 || rbView.Rollback.PreservedChannels[0].ID != refsCh.ID {
		t.Fatalf("expected non-empty #refs preserved, got %+v", rbView.Rollback.PreservedChannels)
	}

	// Verify #discord-empty is gone, pre-existing #inspo still exists, and #refs still holds the manual post!
	if _, err := database.GetChannel(t.Context(), "discord-empty"); err == nil {
		t.Fatal("expected #discord-empty deleted")
	}
	if _, err := database.GetChannel(t.Context(), "inspo"); err != nil {
		t.Fatalf("expected pre-existing #inspo preserved: %v", err)
	}
	remainingRefs, _ := database.ListItems(t.Context(), db.ListItemsFilter{ChannelID: refsCh.ID, Limit: 10})
	if len(remainingRefs) != 1 || !strings.Contains(remainingRefs[0].Body, "Manual user post") {
		t.Fatalf("expected manual post preserved in #refs, got %+v", remainingRefs)
	}

	// Verify unique orphan blob was deleted from BlobStore while shared blob remains intact!
	if _, err := srv.store.Store.Stat(t.Context(), uniqueHash); err == nil {
		t.Fatalf("expected unique orphan blob %s to be deleted from BlobStore", uniqueHash)
	}
	if _, err := srv.store.Store.Stat(t.Context(), sharedHash); err != nil {
		t.Fatalf("expected shared blob %s to remain in BlobStore: %v", sharedHash, err)
	}

	// Verify WS events: owner received import.batch_committed & import.rolled_back; scoped client received ZERO import.* events!
	seenOwner := map[string]bool{}
	timeout := time.After(2 * time.Second)
	for !(seenOwner["import.batch_committed"] && seenOwner["import.rolled_back"]) {
		select {
		case ev := <-ownerEvents:
			seenOwner[ev.Type] = true
		case <-timeout:
			t.Fatalf("owner WS missing expected import events; saw: %+v", seenOwner)
		}
	}
	// Drain any events delivered to scoped WS and verify NONE are import.* events.
	drainDeadline := time.After(150 * time.Millisecond)
	for {
		select {
		case ev := <-scopedEvents:
			if strings.HasPrefix(ev.Type, "import.") {
				t.Fatalf("security violation: non-admin WS received gated event %q", ev.Type)
			}
		case <-drainDeadline:
			return
		}
	}
}

func TestImportOversizedAttachmentPreservesExistingBlobAndLeavesNoSpool(t *testing.T) {
	srv, database := newTestServer(t)

	// Pre-populate a live referenced blob whose exact bytes match the maxBytes+1 prefix
	// of an oversized attachment stream. A buggy Store.Put+Store.Delete would destroy it!
	const maxBytes = 1 << 20 // 1 MiB
	prefixPayload := bytes.Repeat([]byte("A"), maxBytes+1)
	existingHash, existingSize, err := srv.store.Store.Put(t.Context(), bytes.NewReader(prefixPayload))
	if err != nil {
		t.Fatal(err)
	}
	genCh, err := database.GetChannel(t.Context(), "general")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := database.CreateItem(t.Context(), db.CreateItemInput{
		ChannelID: genCh.ID,
		Body:      "Pre-existing live blob owner",
		Attachments: []db.CreateAttachmentInput{{
			Kind:           "file",
			StorageMode:    "managed",
			StorageBackend: "local",
			BlobHash:       existingHash,
			Filename:       "existing.bin",
			MimeType:       "application/octet-stream",
			SizeBytes:      existingSize,
		}},
	}); err != nil {
		t.Fatal(err)
	}

	st := &mockDiscordState{
		intentFlags: discord.FlagGatewayMessageContent,
		cdnHandlers: map[string]http.HandlerFunc{
			"/cdn/attachments/1/1/huge.bin": func(w http.ResponseWriter, r *http.Request) {
				// Stream >1 MiB chunked with no Content-Length so only streaming enforcement catches it.
				w.Header().Set("Content-Type", "application/octet-stream")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write(prefixPayload)
				_, _ = w.Write(bytes.Repeat([]byte("B"), 4096))
			},
		},
	}
	mockTS := newMockDiscordServer(t, st)
	wireMockDiscordProvider(t, srv, mockTS)
	h := srv.Handler()

	futureEx := strconv.FormatInt(time.Now().Add(24*time.Hour).Unix(), 16)
	st.historyByChannel = map[string][]map[string]any{
		"3001": {{
			"id": "1330000000000000001", "channel_id": "3001", "content": "Has oversized chunked attachment",
			"timestamp": "2025-10-01T12:00:00Z", "author": map[string]any{"id": "u1", "username": "alice"},
			"attachments": []map[string]any{{
				"id": "att-big", "filename": "huge.bin", "size": 0, // unreported size
				"url": mockTS.URL + "/cdn/attachments/1/1/huge.bin?ex=" + futureEx,
			}},
		}},
	}

	rec := doJSONReq(h, http.MethodPost, "/api/v1/imports/sessions", map[string]any{
		"provider": "discord", "mode": "api_bot", "token": "bot-oversize",
	}, nil)
	var sess importer.SessionInfo
	_ = json.Unmarshal(rec.Body.Bytes(), &sess)

	rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches", map[string]any{
		"provider": "discord", "mode": "api_bot", "session_id": sess.SessionID,
		"scope":   map[string]any{"guild_id": "1001", "channel_ids": []string{"3001"}},
		"mapping": map[string]any{"strategy": "single", "target_channel_slug": "general"},
		"options": map[string]any{"max_attachment_mb": 1},
	}, nil)
	var batch importer.BatchView
	_ = json.Unmarshal(rec.Body.Bytes(), &batch)

	_ = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches/"+batch.ID+"/start", map[string]any{
		"session_id": sess.SessionID, "skip_preview": true,
	}, nil)
	done := waitBatchTerminal(t, h, batch.ID)
	if done.Status != "partial" || done.Stats.SkippedAtts != 1 || done.Stats.ImportedAtts != 0 {
		t.Fatalf("expected partial with 1 skipped oversized attachment, got %+v", done)
	}

	// Critical P0 invariant: the pre-existing live blob MUST still exist!
	if _, err := srv.store.Store.Stat(t.Context(), existingHash); err != nil {
		t.Fatalf("CRITICAL: oversized attachment download deleted pre-existing live blob %s: %v", existingHash, err)
	}
	// Verify no spool temp files leaked in TempDir.
	if entries, err := os.ReadDir(srv.store.TempDir); err == nil {
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), "import-att-") {
				t.Fatalf("leaked spool temp file in TempDir: %s", e.Name())
			}
		}
	}
}

func TestImportMultiGuildSnapshotMaxIDIsolation(t *testing.T) {
	srv, database := newTestServer(t)

	// Guild 1001 has ONLY old 2022 messages; Guild 1002 has fresh 2025 messages.
	// Guild 1001's snapshot_max_id MUST NOT bleed into Guild 1002 and drop 2025 messages!
	ts2022 := time.Date(2022, 3, 1, 12, 0, 0, 0, time.UTC)
	ts2025 := time.Date(2025, 11, 1, 12, 0, 0, 0, time.UTC)
	id2022 := discord.FormatSnowflake(discord.TimeToSnowflake(ts2022))
	id2025 := discord.FormatSnowflake(discord.TimeToSnowflake(ts2025))

	st := &mockDiscordState{
		guilds: []map[string]any{
			{"id": "1001", "name": "Old Guild", "owner": true},
			{"id": "1002", "name": "New Guild", "owner": true},
		},
		channelsByGuild: map[string][]map[string]any{
			"1001": {{"id": "3101", "guild_id": "1001", "name": "old-ch", "type": 0}},
			"1002": {{"id": "3201", "guild_id": "1002", "name": "new-ch", "type": 0}},
		},
		searchByGuild: map[string][][]map[string]any{
			"1001": {{{
				"id": id2022, "channel_id": "3101", "content": "Message from 2022 guild A",
				"timestamp": ts2022.Format(time.RFC3339), "author": map[string]any{"id": "u1", "username": "alice"},
			}}},
			"1002": {{{
				"id": id2025, "channel_id": "3201", "content": "Message from 2025 guild B",
				"timestamp": ts2025.Format(time.RFC3339), "author": map[string]any{"id": "u2", "username": "bob"},
			}}},
		},
	}
	mockTS := newMockDiscordServer(t, st)
	wireMockDiscordProvider(t, srv, mockTS)
	h := srv.Handler()

	rec := doJSONReq(h, http.MethodPost, "/api/v1/imports/sessions", map[string]any{
		"provider": "discord", "mode": "api_user", "token": "user-multiguild",
	}, nil)
	var sess importer.SessionInfo
	_ = json.Unmarshal(rec.Body.Bytes(), &sess)

	rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches", map[string]any{
		"provider": "discord", "mode": "api_user", "session_id": sess.SessionID,
		"scope":   map[string]any{"guild_ids": []string{"1001", "1002"}},
		"filters": map[string]any{"keyword": "Message"},
		"mapping": map[string]any{"strategy": "single", "target_channel_slug": "general"},
	}, nil)
	var batch importer.BatchView
	_ = json.Unmarshal(rec.Body.Bytes(), &batch)

	// Paginate preview across both guilds and confirm BOTH 2022 and 2025 messages appear.
	var previewIDs []string
	cursor := ""
	for i := 0; i < 5; i++ {
		rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches/"+batch.ID+"/preview", map[string]any{
			"cursor": cursor,
		}, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("preview page %d failed: %d %s", i, rec.Code, rec.Body.String())
		}
		var pv importer.PreviewPageResponse
		_ = json.Unmarshal(rec.Body.Bytes(), &pv)
		for _, it := range pv.Items {
			previewIDs = append(previewIDs, it.ID)
		}
		if !pv.HasMore || pv.NextCursor == nil || *pv.NextCursor == "" {
			break
		}
		cursor = *pv.NextCursor
	}
	if !slices.Contains(previewIDs, id2022) || !slices.Contains(previewIDs, id2025) {
		t.Fatalf("expected both 2022 (%s) and 2025 (%s) messages in multi-guild preview, got %v", id2022, id2025, previewIDs)
	}

	// Commit and verify both items exist in #general.
	_ = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches/"+batch.ID+"/start", map[string]any{
		"session_id": sess.SessionID,
	}, nil)
	done := waitBatchTerminal(t, h, batch.ID)
	if done.Status != "completed" || done.Stats.ImportedItems != 2 {
		t.Fatalf("expected 2 items committed across both guilds, got %+v", done)
	}
	genCh, _ := database.GetChannel(t.Context(), "general")
	items, _ := database.ListItems(t.Context(), db.ListItemsFilter{ChannelID: genCh.ID, Limit: 10})
	if len(items) != 2 {
		t.Fatalf("expected 2 items in #general, got %d", len(items))
	}
}

func TestImportPreviewRejectedWhileRunningAndTerminalAndStagingClosed(t *testing.T) {
	srv, _ := newTestServer(t)

	entered := make(chan struct{})
	release := make(chan struct{})
	var blockedOnce atomic.Bool
	st := &mockDiscordState{
		intentFlags: discord.FlagGatewayMessageContent,
		historyByChannel: map[string][]map[string]any{
			"3001": {{
				"id": "1331000000000000001", "channel_id": "3001", "content": "Held open during preview race check",
				"timestamp": "2025-10-02T12:00:00Z", "author": map[string]any{"id": "u1", "username": "alice"},
			}},
		},
		beforeHistoryReq: func(cid, before string) {
			if blockedOnce.CompareAndSwap(false, true) {
				close(entered)
				<-release
			}
		},
	}
	mockTS := newMockDiscordServer(t, st)
	wireMockDiscordProvider(t, srv, mockTS)
	h := srv.Handler()

	rec := doJSONReq(h, http.MethodPost, "/api/v1/imports/sessions", map[string]any{
		"provider": "discord", "mode": "api_bot", "token": "bot-prevrace",
	}, nil)
	var sess importer.SessionInfo
	_ = json.Unmarshal(rec.Body.Bytes(), &sess)

	rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches", map[string]any{
		"provider": "discord", "mode": "api_bot", "session_id": sess.SessionID,
		"scope":   map[string]any{"guild_id": "1001", "channel_ids": []string{"3001"}},
		"mapping": map[string]any{"strategy": "single", "target_channel_slug": "general"},
	}, nil)
	var batch importer.BatchView
	_ = json.Unmarshal(rec.Body.Bytes(), &batch)

	_ = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches/"+batch.ID+"/start", map[string]any{
		"session_id": sess.SessionID, "skip_preview": true,
	}, nil)
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for batch run to enter provider")
	}

	// Preview on a running batch MUST return 409 Conflict!
	rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches/"+batch.ID+"/preview", nil, nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict for preview on running batch, got %d body=%s", rec.Code, rec.Body.String())
	}

	close(release)
	done := waitBatchTerminal(t, h, batch.ID)
	if done.Status != "completed" {
		t.Fatalf("expected completed, got %+v", done)
	}

	// Preview on a terminal completed batch MUST also return 409 Conflict!
	rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches/"+batch.ID+"/preview", nil, nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict for preview on completed batch, got %d body=%s", rec.Code, rec.Body.String())
	}
	if got := srv.Importer().OpenStagingCount(); got != 0 {
		t.Fatalf("expected 0 open staging handles after completion, got %d", got)
	}
}

func TestImportThreadStarterParentItemLinkingAndModeBThreads(t *testing.T) {
	srv, database := newTestServer(t)

	// 18-digit parent channel ("900000000000000001") sorts lexicographically AFTER 19-digit thread ID
	// ("1300000000000000010"). Put reply on Search page 1 and starter on Search page 2 to stress both
	// Mode B thread metadata persistence and cross-page LinkImportedThreadParents!
	parentChID := "900000000000000001"
	threadID := "1300000000000000010"
	replyID := "1300000000000000020"

	st := &mockDiscordState{
		searchPageSize: 1,
		channelsByGuild: map[string][]map[string]any{
			"1001": {{"id": parentChID, "guild_id": "1001", "name": "design-room", "type": 0}},
		},
		searchByGuild: map[string][][]map[string]any{
			"1001": {
				{{
					"id": replyID, "channel_id": threadID, "content": "Thread reply arriving on page 1",
					"timestamp": "2025-10-05T12:05:00Z", "author": map[string]any{"id": "u2", "username": "bob"},
				}},
				{{
					"id": threadID, "channel_id": parentChID, "content": "Thread starter arriving on page 2",
					"timestamp": "2025-10-05T12:00:00Z", "author": map[string]any{"id": "u1", "username": "alice"},
				}},
			},
		},
		searchThreadsByGuild: map[string][]map[string]any{
			"1001": {{
				"id": threadID, "parent_id": parentChID, "name": "Design critique", "type": 11,
			}},
		},
	}
	mockTS := newMockDiscordServer(t, st)
	wireMockDiscordProvider(t, srv, mockTS)
	h := srv.Handler()

	rec := doJSONReq(h, http.MethodPost, "/api/v1/imports/sessions", map[string]any{
		"provider": "discord", "mode": "api_user", "token": "user-threads",
	}, nil)
	var sess importer.SessionInfo
	_ = json.Unmarshal(rec.Body.Bytes(), &sess)

	rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches", map[string]any{
		"provider": "discord", "mode": "api_user", "session_id": sess.SessionID,
		"scope":   map[string]any{"guild_id": "1001", "include_threads": true},
		"filters": map[string]any{"keyword": "Thread"},
		"mapping": map[string]any{"strategy": "mirror"},
		"options": map[string]any{"preserve_threads": true},
	}, nil)
	var batch importer.BatchView
	_ = json.Unmarshal(rec.Body.Bytes(), &batch)

	// Mode B (skip_preview=true): zero preview calls, so thread metadata comes strictly from streaming page.Threads!
	_ = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches/"+batch.ID+"/start", map[string]any{
		"session_id": sess.SessionID, "skip_preview": true,
	}, nil)
	done := waitBatchTerminal(t, h, batch.ID)
	if done.Status != "completed" || done.Stats.ImportedItems != 2 {
		t.Fatalf("expected completed with 2 items, got %+v", done)
	}

	ch, err := database.GetChannel(t.Context(), "design-room")
	if err != nil {
		t.Fatalf("expected mirrored channel design-room: %v", err)
	}
	items, err := database.ListItems(t.Context(), db.ListItemsFilter{ChannelID: ch.ID, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	var starterID string
	for _, it := range items {
		if strings.Contains(it.Body, "Thread starter") {
			starterID = it.ID
		}
	}
	if starterID == "" {
		t.Fatalf("starter item not found in #design-room: %+v", items)
	}
	threads, err := database.ListThreads(t.Context(), ch.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(threads) != 1 {
		t.Fatalf("expected 1 thread in #design-room, got %+v", threads)
	}
	if threads[0].Title != "Design critique" {
		t.Fatalf("expected Mode B thread title 'Design critique', got %q", threads[0].Title)
	}
	if threads[0].ParentItemID == nil || *threads[0].ParentItemID != starterID {
		t.Fatalf("expected thread parent_item_id=%q, got %v", starterID, threads[0].ParentItemID)
	}
}

func TestImportSanitizesUntrustedSchemesAndPreservesStickers(t *testing.T) {
	srv, database := newTestServer(t)

	st := &mockDiscordState{
		intentFlags: discord.FlagGatewayMessageContent,
		historyByChannel: map[string][]map[string]any{
			"3001": {
				{
					"id": "1332000000000000002", "channel_id": "3001", "content": "",
					"timestamp": "2025-10-06T12:01:00Z", "author": map[string]any{"id": "u1", "username": "alice"},
					"sticker_items": []map[string]any{{"id": "st99", "name": "party-parrot", "format_type": 1}},
				},
				{
					"id": "1332000000000000001", "channel_id": "3001", "content": "Check links",
					"timestamp": "2025-10-06T12:00:00Z", "author": map[string]any{"id": "u1", "username": "alice"},
					"embeds": []map[string]any{
						{"url": "javascript:alert(1)", "title": "XSS Embed"},
						{"url": "data:text/html,<script>alert(1)</script>", "title": "Data Embed"},
						{"url": "https://safe.example.org/spec", "title": "Safe Spec"},
					},
				},
			},
		},
	}
	mockTS := newMockDiscordServer(t, st)
	wireMockDiscordProvider(t, srv, mockTS)
	h := srv.Handler()

	rec := doJSONReq(h, http.MethodPost, "/api/v1/imports/sessions", map[string]any{
		"provider": "discord", "mode": "api_bot", "token": "bot-san",
	}, nil)
	var sess importer.SessionInfo
	_ = json.Unmarshal(rec.Body.Bytes(), &sess)

	rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches", map[string]any{
		"provider": "discord", "mode": "api_bot", "session_id": sess.SessionID,
		"scope":   map[string]any{"guild_id": "1001", "channel_ids": []string{"3001"}},
		"mapping": map[string]any{"strategy": "single", "target_channel_slug": "general"},
	}, nil)
	var batch importer.BatchView
	_ = json.Unmarshal(rec.Body.Bytes(), &batch)

	rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches/"+batch.ID+"/preview", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("preview failed: %d %s", rec.Code, rec.Body.String())
	}
	var pv importer.PreviewPageResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &pv)
	if len(pv.Items) != 2 {
		t.Fatalf("expected 2 preview items, got %d", len(pv.Items))
	}
	var sawSticker, sawSafeEmbed bool
	for _, it := range pv.Items {
		for _, em := range it.Embeds {
			if strings.HasPrefix(strings.ToLower(em.URL), "javascript:") || strings.HasPrefix(strings.ToLower(em.URL), "data:") {
				t.Fatalf("untrusted embed URL leaked into preview: %+v", em)
			}
			if em.URL == "https://safe.example.org/spec" {
				sawSafeEmbed = true
			}
		}
		if len(it.Stickers) == 1 && it.Stickers[0].Name == "party-parrot" && strings.Contains(it.Excerpt, "party-parrot") {
			sawSticker = true
		}
	}
	if !sawSticker || !sawSafeEmbed {
		t.Fatalf("expected sticker and safe embed in preview, sawSticker=%v sawSafeEmbed=%v items=%+v", sawSticker, sawSafeEmbed, pv.Items)
	}

	_ = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches/"+batch.ID+"/start", map[string]any{
		"session_id": sess.SessionID,
	}, nil)
	done := waitBatchTerminal(t, h, batch.ID)
	if done.Status != "completed" || done.Stats.ImportedItems != 2 {
		t.Fatalf("expected completed with 2 items, got %+v", done)
	}

	genCh, _ := database.GetChannel(t.Context(), "general")
	items, _ := database.ListItems(t.Context(), db.ListItemsFilter{ChannelID: genCh.ID, Limit: 10})
	var committedSticker, committedSafeLink bool
	for _, it := range items {
		for _, lnk := range it.Links {
			if strings.HasPrefix(strings.ToLower(lnk.URL), "javascript:") || strings.HasPrefix(strings.ToLower(lnk.URL), "data:") {
				t.Fatalf("untrusted link_embed committed: %+v", lnk)
			}
			if lnk.URL == "https://safe.example.org/spec" {
				committedSafeLink = true
			}
		}
		if metaRaw, err := json.Marshal(it.Metadata); err == nil && strings.Contains(string(metaRaw), "party-parrot") {
			committedSticker = true
		}
	}
	if !committedSticker || !committedSafeLink {
		t.Fatalf("expected committed sticker and safe link_embed, sticker=%v safeLink=%v", committedSticker, committedSafeLink)
	}
}

func TestImportMidRun401SetsNeedsReauthAndWipesDeadSession(t *testing.T) {
	srv, database := newTestServer(t)

	baseTime := time.Date(2025, 9, 2, 0, 0, 0, 0, time.UTC)
	msgs := make([]map[string]any, 0, 120)
	for i := 119; i >= 0; i-- {
		ts := baseTime.Add(time.Duration(i) * time.Minute)
		id := discord.FormatSnowflake(discord.TimeToSnowflake(ts) + uint64(i))
		msgs = append(msgs, map[string]any{
			"id": id, "channel_id": "3001", "content": fmt.Sprintf("401-test msg #%03d", i),
			"timestamp": ts.Format(time.RFC3339), "author": map[string]any{"id": "u1", "username": "alice"},
		})
	}

	var failedOnce atomic.Bool
	st := &mockDiscordState{
		intentFlags:      discord.FlagGatewayMessageContent,
		historyByChannel: map[string][]map[string]any{"3001": msgs},
		failAuthOnHistory: func(cid, before string) bool {
			return before != "" && failedOnce.CompareAndSwap(false, true)
		},
	}
	mockTS := newMockDiscordServer(t, st)
	wireMockDiscordProvider(t, srv, mockTS)
	h := srv.Handler()

	rec := doJSONReq(h, http.MethodPost, "/api/v1/imports/sessions", map[string]any{
		"provider": "discord", "mode": "api_bot", "token": "bot-will-revoke",
	}, nil)
	var sess1 importer.SessionInfo
	_ = json.Unmarshal(rec.Body.Bytes(), &sess1)

	rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches", map[string]any{
		"provider": "discord", "mode": "api_bot", "session_id": sess1.SessionID,
		"scope":   map[string]any{"guild_id": "1001", "channel_ids": []string{"3001"}},
		"mapping": map[string]any{"strategy": "single", "target_channel_slug": "general"},
	}, nil)
	var batch importer.BatchView
	_ = json.Unmarshal(rec.Body.Bytes(), &batch)

	_ = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches/"+batch.ID+"/start", map[string]any{
		"session_id": sess1.SessionID, "skip_preview": true,
	}, nil)

	// Wait for batch to pause on mid-run 401.
	var paused importer.BatchView
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		rec = doReq(h, http.MethodGet, "/api/v1/imports/batches/"+batch.ID, nil, nil)
		_ = json.Unmarshal(rec.Body.Bytes(), &paused)
		if paused.Status == "paused" {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if paused.Status != "paused" || !paused.NeedsReauth {
		t.Fatalf("expected paused + needs_reauth=true after mid-run 401, got status=%s needs_reauth=%v err=%v", paused.Status, paused.NeedsReauth, paused.Error)
	}
	if srv.Importer().Sessions.Has(sess1.SessionID) {
		t.Fatal("expected dead RAM session wiped immediately on mid-run 401")
	}

	// Re-authenticate with fresh session and resume -> all 120 items commit cleanly with 0 duplicates!
	rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/sessions", map[string]any{
		"provider": "discord", "mode": "api_bot", "token": "bot-fresh-token",
	}, nil)
	var sess2 importer.SessionInfo
	_ = json.Unmarshal(rec.Body.Bytes(), &sess2)

	rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches/"+batch.ID+"/resume", map[string]any{
		"session_id": sess2.SessionID,
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("resume after 401 failed: %d %s", rec.Code, rec.Body.String())
	}
	done := waitBatchTerminal(t, h, batch.ID)
	if done.Status != "completed" {
		t.Fatalf("expected completed after 401 resume, got %+v", done)
	}
	genCh, _ := database.GetChannel(t.Context(), "general")
	items, _ := database.ListItems(t.Context(), db.ListItemsFilter{ChannelID: genCh.ID, Limit: 200})
	if len(items) != 120 {
		t.Fatalf("expected exact 120 items after 401 pause/resume, got %d", len(items))
	}
}

func TestImportChunkedArchiveSizeOverflowReturns413AndPreservesOffset(t *testing.T) {
	srv, _ := newTestServer(t)
	srv.Importer().SetDiskSpaceGuard(0, nil)
	t.Cleanup(func() { srv.Importer().Shutdown(context.Background()) })
	h := srv.Handler()

	rec := doJSONReq(h, http.MethodPost, "/api/v1/imports/archives", map[string]any{
		"filename":   "bounded.json",
		"total_size": 50,
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("init chunked failed: %d %s", rec.Code, rec.Body.String())
	}
	var initResp struct {
		ArchiveID string `json:"archive_id"`
		UploadURL string `json:"upload_url"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &initResp)

	// Upload 20 bytes -> 200 OK, offset=20.
	rec = doReq(h, http.MethodPatch, initResp.UploadURL, bytes.NewReader(bytes.Repeat([]byte("a"), 20)), map[string]string{
		"X-Upload-Offset": "0",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("first chunk failed: %d %s", rec.Code, rec.Body.String())
	}

	// Attempt to upload 100 bytes (> remaining 30) -> 413 Request Entity Too Large!
	rec = doReq(h, http.MethodPatch, initResp.UploadURL, bytes.NewReader(bytes.Repeat([]byte("b"), 100)), map[string]string{
		"X-Upload-Offset": "20",
	})
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 on chunked upload exceeding total_size, got %d body=%s", rec.Code, rec.Body.String())
	}

	// Complete while incomplete (offset=20 < total_size=50) -> 409 Conflict!
	rec = doReq(h, http.MethodPost, initResp.UploadURL+"/complete", nil, nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 on incomplete archive /complete, got %d body=%s", rec.Code, rec.Body.String())
	}

	// Offset must still be 20, so uploading the exact remaining 30 bytes succeeds!
	rec = doReq(h, http.MethodPatch, initResp.UploadURL, bytes.NewReader(bytes.Repeat([]byte("c"), 30)), map[string]string{
		"X-Upload-Offset": "20",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("expected valid remaining 30 bytes at offset 20 to succeed, got %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestImportRoutingRulesCSVHashAliasesViewsMirrorRollbackAndXDLWarning(t *testing.T) {
	srv, database := newTestServer(t)
	srv.store.EnableViewsMirror = true
	if err := os.MkdirAll(srv.store.ViewsDir, 0o700); err != nil {
		t.Fatal(err)
	}

	pngBytes := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR-routed-art")
	st := &mockDiscordState{
		intentFlags: discord.FlagGatewayMessageContent,
		cdnAssets: map[string][]byte{
			"/cdn/attachments/1/1/art.png": pngBytes,
		},
		cdnContentTypes: map[string]string{
			"/cdn/attachments/1/1/art.png": "image/png",
		},
	}
	mockTS := newMockDiscordServer(t, st)
	wireMockDiscordProvider(t, srv, mockTS)
	h := srv.Handler()

	// Create destination channel #routed-art and CSV/#-prefixed/kind-alias routing rule.
	rec := doJSONReq(h, http.MethodPost, "/api/v1/channels", map[string]any{
		"name": "Routed Art", "slug": "routed-art",
	}, nil)
	if rec.Code != http.StatusCreated && rec.Code != http.StatusOK {
		t.Fatalf("create #routed-art failed: %d %s", rec.Code, rec.Body.String())
	}
	if _, _, err := database.CreateRoutingRule(t.Context(), db.CreateRoutingRuleInput{
		Name:              "Route Inspo Images",
		Priority:          1,
		MatchChannel:      "#inspo, #refs",
		MatchKind:         "img, doc",
		MatchExt:          ".png, .webp",
		ActionChannelSlug: "#routed-art",
		ActionAddTags:     []string{"routed-tag"},
	}, "owner"); err != nil {
		t.Fatal(err)
	}

	futureEx := strconv.FormatInt(time.Now().Add(24*time.Hour).Unix(), 16)
	st.historyByChannel = map[string][]map[string]any{
		"3001": {{
			"id": "1341000000000000001", "channel_id": "3001",
			"content":   "Routed artwork https://example.org/spec",
			"timestamp": "2025-10-15T12:00:00Z",
			"author":    map[string]any{"id": "u1", "username": "alice"},
			"attachments": []map[string]any{{
				"id": "a-route-1", "filename": "art.png", "content_type": "image/png", "size": len(pngBytes),
				"url": mockTS.URL + "/cdn/attachments/1/1/art.png?ex=" + futureEx,
			}},
		}},
	}

	rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/sessions", map[string]any{
		"provider": "discord", "mode": "api_bot", "token": "bot-route",
	}, nil)
	var sess importer.SessionInfo
	_ = json.Unmarshal(rec.Body.Bytes(), &sess)

	rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches", map[string]any{
		"provider": "discord", "mode": "api_bot", "session_id": sess.SessionID,
		"scope":   map[string]any{"guild_id": "1001", "channel_ids": []string{"3001"}},
		"mapping": map[string]any{"strategy": "mirror"},
		"options": map[string]any{
			"apply_routing_rules":   true,
			"download_linked_media": true,
			"batch_tag":             "discord-2026",
		},
	}, nil)
	var batch importer.BatchView
	_ = json.Unmarshal(rec.Body.Bytes(), &batch)

	_ = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches/"+batch.ID+"/start", map[string]any{
		"session_id": sess.SessionID, "skip_preview": true,
	}, nil)
	done := waitBatchTerminal(t, h, batch.ID)
	if done.Status != "completed" || done.Stats.ImportedItems != 1 || done.Stats.ImportedAtts != 1 {
		t.Fatalf("expected completed routed import, got %+v", done)
	}

	// Verify DownloadLinkedMedia emitted an actionable warning when xdl is unavailable/disabled.
	sawXDLWarn := false
	for _, w := range done.Warnings {
		if strings.Contains(w, "Linked media download skipped") {
			sawXDLWarn = true
			break
		}
	}
	if !sawXDLWarn {
		t.Fatalf("expected warning when download_linked_media=true without enabled xdl, got warnings=%v", done.Warnings)
	}

	// Item must be in #routed-art (not #inspo) with both batch_tag and rule tag.
	routedCh, err := database.GetChannel(t.Context(), "routed-art")
	if err != nil {
		t.Fatal(err)
	}
	inspoCh, err := database.GetChannel(t.Context(), "inspo")
	if err != nil {
		t.Fatal(err)
	}
	routedItems, _ := database.ListItems(t.Context(), db.ListItemsFilter{ChannelID: routedCh.ID, Limit: 10})
	inspoItems, _ := database.ListItems(t.Context(), db.ListItemsFilter{ChannelID: inspoCh.ID, Limit: 10})
	if len(routedItems) != 1 || len(inspoItems) != 0 {
		t.Fatalf("expected 1 item in #routed-art and 0 in #inspo, got routed=%d inspo=%d", len(routedItems), len(inspoItems))
	}
	var gotTags []string
	for _, tg := range routedItems[0].Tags {
		gotTags = append(gotTags, tg.Name)
	}
	if !slices.Contains(gotTags, "routed-tag") || !slices.Contains(gotTags, "discord-2026") {
		t.Fatalf("expected routed-tag and discord-2026 tags, got %v", gotTags)
	}

	// views/ symlink MUST be in views/routed-art/ and NOT in views/inspo/!
	routedLinks, _ := os.ReadDir(filepath.Join(srv.store.ViewsDir, "routed-art"))
	inspoLinks, _ := os.ReadDir(filepath.Join(srv.store.ViewsDir, "inspo"))
	if (srv.store.ViewsEnabled() && len(routedLinks) != 1) || len(inspoLinks) != 0 {
		t.Fatalf("expected 1 view symlink in views/routed-art and 0 in views/inspo, got routed=%d inspo=%d", len(routedLinks), len(inspoLinks))
	}
	blobHash := routedItems[0].Attachments[0].BlobHash

	// Rollback must remove the routed item, orphan blob, and broken view symlink cleanly!
	rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches/"+batch.ID+"/rollback", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("rollback routed batch failed: %d %s", rec.Code, rec.Body.String())
	}
	routedAfter, _ := database.ListItems(t.Context(), db.ListItemsFilter{ChannelID: routedCh.ID, Limit: 10})
	if len(routedAfter) != 0 {
		t.Fatalf("expected 0 items in #routed-art after rollback, got %d", len(routedAfter))
	}
	if _, err := srv.store.Store.Stat(t.Context(), blobHash); err == nil {
		t.Fatalf("expected orphan blob %s deleted after rollback", blobHash)
	}
	routedLinksAfter, _ := os.ReadDir(filepath.Join(srv.store.ViewsDir, "routed-art"))
	if len(routedLinksAfter) != 0 {
		t.Fatalf("expected views/routed-art symlinks pruned after rollback, got %d", len(routedLinksAfter))
	}
}

func TestImportDuplicateFilenamesVoiceMessageDurationWaveformAndForwarded(t *testing.T) {
	srv, database := newTestServer(t)

	img1 := []byte("\x89PNG\r\n\x1a\n-duplicate-image-1")
	img2 := []byte("\x89PNG\r\n\x1a\n-duplicate-image-2")
	img3 := []byte("\x89PNG\r\n\x1a\n-duplicate-image-3")
	oggBytes := []byte("OggS\x00\x02voice-note-payload")

	st := &mockDiscordState{
		intentFlags: discord.FlagGatewayMessageContent,
		cdnAssets: map[string][]byte{
			"/cdn/attachments/1/1/image.png":         img1,
			"/cdn/attachments/1/2/image.png":         img2,
			"/cdn/attachments/1/3/image.png":         img3,
			"/cdn/attachments/1/4/voice-message.ogg": oggBytes,
		},
		cdnContentTypes: map[string]string{
			"/cdn/attachments/1/1/image.png":         "image/png",
			"/cdn/attachments/1/2/image.png":         "image/png",
			"/cdn/attachments/1/3/image.png":         "image/png",
			"/cdn/attachments/1/4/voice-message.ogg": "audio/ogg",
		},
	}
	mockTS := newMockDiscordServer(t, st)
	wireMockDiscordProvider(t, srv, mockTS)
	h := srv.Handler()

	futureEx := strconv.FormatInt(time.Now().Add(24*time.Hour).Unix(), 16)
	waveB64 := base64.StdEncoding.EncodeToString([]byte{0, 128, 255})
	st.historyByChannel = map[string][]map[string]any{
		"3001": {
			{
				"id": "1342000000000000003", "channel_id": "3001", "content": "",
				"timestamp": "2025-10-16T12:02:00Z", "author": map[string]any{"id": "u1", "username": "alice"},
				"message_snapshots": []map[string]any{{
					"message": map[string]any{
						"content":   "Forwarded studio spec",
						"timestamp": "2025-10-15T09:00:00Z",
					},
				}},
			},
			{
				"id": "1342000000000000002", "channel_id": "3001", "content": "",
				"flags":     1 << 13,
				"timestamp": "2025-10-16T12:01:00Z", "author": map[string]any{"id": "u1", "username": "alice"},
				"attachments": []map[string]any{{
					"id": "v1", "filename": "voice-message.ogg", "content_type": "audio/ogg",
					"size": len(oggBytes), "duration_secs": 4.5, "waveform": waveB64,
					"url": mockTS.URL + "/cdn/attachments/1/4/voice-message.ogg?ex=" + futureEx,
				}},
			},
			{
				"id": "1342000000000000001", "channel_id": "3001", "content": "Three identical filenames",
				"timestamp": "2025-10-16T12:00:00Z", "author": map[string]any{"id": "u1", "username": "alice"},
				"attachments": []map[string]any{
					{"id": "dup", "filename": "image.png", "content_type": "image/png", "size": len(img1), "url": mockTS.URL + "/cdn/attachments/1/1/image.png?ex=" + futureEx},
					{"id": "dup", "filename": "image.png", "content_type": "image/png", "size": len(img2), "url": mockTS.URL + "/cdn/attachments/1/2/image.png?ex=" + futureEx},
					{"id": "dup", "filename": "image.png", "content_type": "image/png", "size": len(img3), "url": mockTS.URL + "/cdn/attachments/1/3/image.png?ex=" + futureEx},
				},
			},
		},
	}

	rec := doJSONReq(h, http.MethodPost, "/api/v1/imports/sessions", map[string]any{
		"provider": "discord", "mode": "api_bot", "token": "bot-messy",
	}, nil)
	var sess importer.SessionInfo
	_ = json.Unmarshal(rec.Body.Bytes(), &sess)

	rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches", map[string]any{
		"provider": "discord", "mode": "api_bot", "session_id": sess.SessionID,
		"scope":   map[string]any{"guild_id": "1001", "channel_ids": []string{"3001"}},
		"mapping": map[string]any{"strategy": "single", "target_channel_slug": "general"},
	}, nil)
	var batch importer.BatchView
	_ = json.Unmarshal(rec.Body.Bytes(), &batch)

	// Preview: all 3 duplicate-named image.png attachments must have distinct proxy URLs serving distinct bytes!
	rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches/"+batch.ID+"/preview", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("preview failed: %d %s", rec.Code, rec.Body.String())
	}
	var pv importer.PreviewPageResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &pv)
	if len(pv.Items) != 3 {
		t.Fatalf("expected 3 preview items, got %d", len(pv.Items))
	}
	var dupItem *importer.PreviewMessageView
	for i := range pv.Items {
		if pv.Items[i].ID == "1342000000000000001" {
			dupItem = &pv.Items[i]
		}
	}
	if dupItem == nil || len(dupItem.Attachments) != 3 {
		t.Fatalf("expected 3 attachments on duplicate-filename message, got %+v", dupItem)
	}
	wantPayloads := [][]byte{img1, img2, img3}
	seenProxy := map[string]bool{}
	for i, att := range dupItem.Attachments {
		if seenProxy[att.MediaProxyURL] {
			t.Fatalf("duplicate media_proxy_url %q", att.MediaProxyURL)
		}
		seenProxy[att.MediaProxyURL] = true
		pRec := doReq(h, http.MethodGet, att.MediaProxyURL, nil, nil)
		if pRec.Code != http.StatusOK || !bytes.Equal(pRec.Body.Bytes(), wantPayloads[i]) {
			t.Fatalf("proxy %d (%s): status=%d got=%q want=%q", i, att.MediaProxyURL, pRec.Code, pRec.Body.Bytes(), wantPayloads[i])
		}
	}

	// Commit and verify all 3 messages & attachments in SQLite!
	_ = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches/"+batch.ID+"/start", map[string]any{
		"session_id": sess.SessionID,
	}, nil)
	done := waitBatchTerminal(t, h, batch.ID)
	if done.Status != "completed" || done.Stats.ImportedItems != 3 || done.Stats.ImportedAtts != 4 {
		t.Fatalf("expected 3 items & 4 attachments committed, got %+v", done)
	}

	genCh, _ := database.GetChannel(t.Context(), "general")
	items, _ := database.ListItems(t.Context(), db.ListItemsFilter{ChannelID: genCh.ID, Limit: 10})
	if len(items) != 3 {
		t.Fatalf("expected 3 committed items in #general, got %d", len(items))
	}
	var checkedDup, checkedVoice, checkedFwd bool
	for _, it := range items {
		impMeta, _ := it.Metadata["import"].(map[string]any)
		msgID, _ := impMeta["message_id"].(string)
		switch msgID {
		case "1342000000000000001":
			hashes := map[string]bool{}
			for _, a := range it.Attachments {
				hashes[a.BlobHash] = true
			}
			if len(it.Attachments) != 3 || len(hashes) != 3 {
				t.Fatalf("expected 3 distinct committed image.png blobs, got %+v", it.Attachments)
			}
			checkedDup = true
		case "1342000000000000002":
			if vm, _ := impMeta["voice_message"].(bool); !vm {
				t.Fatalf("expected voice_message=true in import metadata, got %+v", impMeta)
			}
			if len(it.Attachments) != 1 || it.Attachments[0].Kind != "audio" {
				t.Fatalf("expected 1 audio attachment on voice message, got %+v", it.Attachments)
			}
			att := it.Attachments[0]
			if att.DurationMs == nil || *att.DurationMs != 4500 {
				t.Fatalf("expected voice duration_ms=4500, got %v", att.DurationMs)
			}
			if len(att.Waveform) != 3 || att.Waveform[0] != 0 || att.Waveform[2] < 0.99 {
				t.Fatalf("expected 3-sample normalized waveform, got %v", att.Waveform)
			}
			checkedVoice = true
		case "1342000000000000003":
			if fwd, _ := impMeta["forwarded"].(bool); !fwd {
				t.Fatalf("expected forwarded=true in import metadata, got %+v", impMeta)
			}
			if !strings.Contains(it.Body, "Forwarded studio spec") {
				t.Fatalf("expected forwarded snapshot content in body, got %q", it.Body)
			}
			checkedFwd = true
		}
	}
	if !checkedDup || !checkedVoice || !checkedFwd {
		t.Fatalf("missing assertions: dup=%v voice=%v fwd=%v", checkedDup, checkedVoice, checkedFwd)
	}
}

func TestImportRollbackSharedBlobPrunesZombieViewsSymlink(t *testing.T) {
	srv, database := newTestServer(t)
	srv.store.EnableViewsMirror = true
	if err := os.MkdirAll(srv.store.ViewsDir, 0o700); err != nil {
		t.Fatal(err)
	}

	sharedPNG := []byte("\x89PNG\r\n\x1a\n-shared-blob-zombie-symlink-test")
	st := &mockDiscordState{
		intentFlags: discord.FlagGatewayMessageContent,
		cdnAssets: map[string][]byte{
			"/cdn/attachments/1/1/shared.png": sharedPNG,
		},
		cdnContentTypes: map[string]string{
			"/cdn/attachments/1/1/shared.png": "image/png",
		},
	}
	mockTS := newMockDiscordServer(t, st)
	wireMockDiscordProvider(t, srv, mockTS)
	h := srv.Handler()

	// Create surviving #keep-shared and #user-notes channels.
	for _, ch := range []map[string]any{
		{"name": "Keep Shared", "slug": "keep-shared"},
		{"name": "User Notes", "slug": "user-notes"},
	} {
		rec := doJSONReq(h, http.MethodPost, "/api/v1/channels", ch, nil)
		if rec.Code != http.StatusCreated && rec.Code != http.StatusOK {
			t.Fatalf("create channel %v failed: %d %s", ch, rec.Code, rec.Body.String())
		}
	}

	futureEx := strconv.FormatInt(time.Now().Add(24*time.Hour).Unix(), 16)
	st.historyByChannel = map[string][]map[string]any{
		"3001": {{
			"id": "1345000000000000001", "channel_id": "3001", "content": "Batch Keep shared asset",
			"timestamp": "2025-04-01T12:00:00Z", "author": map[string]any{"id": "u1", "username": "alice"},
			"attachments": []map[string]any{{
				"id": "a-keep", "filename": "shared.png", "content_type": "image/png", "size": len(sharedPNG),
				"url": mockTS.URL + "/cdn/attachments/1/1/shared.png?ex=" + futureEx,
			}},
		}},
		"3003": {{
			"id": "1345000000000000002", "channel_id": "3003", "content": "Batch 2 duplicate shared asset",
			"timestamp": "2025-04-01T12:05:00Z", "author": map[string]any{"id": "u1", "username": "alice"},
			"attachments": []map[string]any{{
				"id": "a-b2", "filename": "shared.png", "content_type": "image/png", "size": len(sharedPNG),
				"url": mockTS.URL + "/cdn/attachments/1/1/shared.png?ex=" + futureEx,
			}},
		}},
	}

	rec := doJSONReq(h, http.MethodPost, "/api/v1/imports/sessions", map[string]any{
		"provider": "discord", "mode": "api_bot", "token": "bot-zombie",
	}, nil)
	var sess importer.SessionInfo
	_ = json.Unmarshal(rec.Body.Bytes(), &sess)

	// 1. Batch Keep imports shared.png into #keep-shared (will NOT be rolled back).
	rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches", map[string]any{
		"provider": "discord", "mode": "api_bot", "session_id": sess.SessionID,
		"scope":   map[string]any{"guild_id": "1001", "channel_ids": []string{"3001"}},
		"mapping": map[string]any{"strategy": "single", "target_channel_slug": "keep-shared"},
	}, nil)
	var batchKeep importer.BatchView
	_ = json.Unmarshal(rec.Body.Bytes(), &batchKeep)
	_ = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches/"+batchKeep.ID+"/start", map[string]any{
		"session_id": sess.SessionID, "skip_preview": true,
	}, nil)
	if done := waitBatchTerminal(t, h, batchKeep.ID); done.Status != "completed" || done.Stats.ImportedAtts != 1 {
		t.Fatalf("batchKeep failed: %+v", done)
	}

	// 2. Batch 2 imports identical shared.png into #discord-empty (mirror).
	rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/sessions", map[string]any{
		"provider": "discord", "mode": "api_bot", "token": "bot-zombie-2",
	}, nil)
	var sess2 importer.SessionInfo
	_ = json.Unmarshal(rec.Body.Bytes(), &sess2)
	rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches", map[string]any{
		"provider": "discord", "mode": "api_bot", "session_id": sess2.SessionID,
		"scope":   map[string]any{"guild_id": "1001", "channel_ids": []string{"3003"}},
		"mapping": map[string]any{"strategy": "mirror"},
	}, nil)
	var batch2 importer.BatchView
	_ = json.Unmarshal(rec.Body.Bytes(), &batch2)
	_ = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches/"+batch2.ID+"/start", map[string]any{
		"session_id": sess2.SessionID, "skip_preview": true,
	}, nil)
	if done := waitBatchTerminal(t, h, batch2.ID); done.Status != "completed" || done.Stats.ImportedAtts != 1 {
		t.Fatalf("batch2 failed: %+v", done)
	}

	// 3. Merge #discord-empty + #user-notes -> #combined-solo!
	emptyCh, err := database.GetChannel(t.Context(), "discord-empty")
	if err != nil {
		t.Fatal(err)
	}
	notesCh, err := database.GetChannel(t.Context(), "user-notes")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := database.CreateItem(t.Context(), db.CreateItemInput{
		ChannelID: notesCh.ID,
		Body:      "Manual user note",
	}); err != nil {
		t.Fatal(err)
	}
	rec = doJSONReq(h, http.MethodPost, "/api/v1/channels/merge", map[string]any{
		"source_channel_ids": []string{emptyCh.ID, notesCh.ID},
		"name":               "Combined Solo",
		"slug":               "combined-solo",
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("merge channels failed: %d %s", rec.Code, rec.Body.String())
	}

	beforeCombined, _ := os.ReadDir(filepath.Join(srv.store.ViewsDir, "combined-solo"))
	beforeKeep, _ := os.ReadDir(filepath.Join(srv.store.ViewsDir, "keep-shared"))
	if srv.store.ViewsEnabled() && (len(beforeCombined) != 1 || len(beforeKeep) != 1) {
		t.Fatalf("expected 1 view symlink in both combined-solo and keep-shared before rollback, got combined=%d keep=%d", len(beforeCombined), len(beforeKeep))
	}

	keepCh, _ := database.GetChannel(t.Context(), "keep-shared")
	keepItems, _ := database.ListItems(t.Context(), db.ListItemsFilter{ChannelID: keepCh.ID, Limit: 5})
	sharedHash := keepItems[0].Attachments[0].BlobHash

	// 4. Rollback Batch 2 -> zombie symlink in views/combined-solo/ MUST be pruned,
	//    while views/keep-shared/ symlink and the shared blob remain intact!
	rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches/"+batch2.ID+"/rollback", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("rollback batch2 failed: %d %s", rec.Code, rec.Body.String())
	}

	afterCombined, _ := os.ReadDir(filepath.Join(srv.store.ViewsDir, "combined-solo"))
	afterKeep, _ := os.ReadDir(filepath.Join(srv.store.ViewsDir, "keep-shared"))
	if len(afterCombined) != 0 {
		t.Fatalf("zombie symlink survived in views/combined-solo after rollback: %+v", afterCombined)
	}
	if srv.store.ViewsEnabled() && len(afterKeep) != 1 {
		t.Fatalf("surviving views/keep-shared symlink was unexpectedly removed: got %d", len(afterKeep))
	}
	if _, err := srv.store.Store.Stat(t.Context(), sharedHash); err != nil {
		t.Fatalf("shared blob %s was unexpectedly deleted: %v", sharedHash, err)
	}
}

func TestImportWave5ShutdownCancelsInFlightPreviewFast(t *testing.T) {
	srv, _ := newTestServer(t)

	entered := make(chan struct{})
	st := &mockDiscordState{
		intentFlags: discord.FlagGatewayMessageContent,
		beforeHistoryReqCtx: func(ctx context.Context, cid, before string) {
			close(entered)
			select {
			case <-ctx.Done():
			case <-time.After(15 * time.Second):
			}
		},
	}
	mockTS := newMockDiscordServer(t, st)
	wireMockDiscordProvider(t, srv, mockTS)
	h := srv.Handler()

	rec := doJSONReq(h, http.MethodPost, "/api/v1/imports/sessions", map[string]any{
		"provider": "discord", "mode": "api_bot", "token": "bot-shut",
	}, nil)
	var sess importer.SessionInfo
	_ = json.Unmarshal(rec.Body.Bytes(), &sess)

	rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches", map[string]any{
		"provider": "discord", "mode": "api_bot", "session_id": sess.SessionID,
		"scope":   map[string]any{"guild_id": "1001", "channel_ids": []string{"3001"}},
		"mapping": map[string]any{"strategy": "single", "target_channel_slug": "general"},
	}, nil)
	var batch importer.BatchView
	_ = json.Unmarshal(rec.Body.Bytes(), &batch)

	prevDone := make(chan int, 1)
	go func() {
		r := doJSONReq(h, http.MethodPost, "/api/v1/imports/batches/"+batch.ID+"/preview", nil, nil)
		prevDone <- r.Code
	}()

	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for preview request to reach mock Discord")
	}

	start := time.Now()
	shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	srv.Importer().Shutdown(shutCtx)
	elapsed := time.Since(start)
	if elapsed > 2*time.Second {
		t.Fatalf("Shutdown hung for %v waiting on in-flight preview (expected <2s)", elapsed)
	}
	select {
	case <-prevDone:
	case <-time.After(2 * time.Second):
		t.Fatal("in-flight preview goroutine did not exit promptly after Shutdown")
	}
}

func TestImportWave5RichEmbedsPollsAndSearchableText(t *testing.T) {
	srv, database := newTestServer(t)

	st := &mockDiscordState{
		intentFlags: discord.FlagGatewayMessageContent,
		historyByChannel: map[string][]map[string]any{
			"3001": {
				{
					"id": "1350000000000000002", "channel_id": "3001", "content": "",
					"timestamp": "2025-11-10T12:01:00Z", "author": map[string]any{"id": "u1", "username": "alice"},
					"poll": map[string]any{
						"question": map[string]any{"text": "Where should we go for team lunch?"},
						"answers": []map[string]any{
							{"answer_id": 1, "poll_media": map[string]any{"text": "Ramen", "emoji": map[string]any{"name": "🍜"}}},
							{"answer_id": 2, "poll_media": map[string]any{"text": "Tacos", "emoji": map[string]any{"name": "🌮"}}},
						},
						"results": map[string]any{
							"is_finalized": true,
							"answer_counts": []map[string]any{
								{"id": 1, "count": 7},
								{"id": 2, "count": 3},
							},
						},
					},
				},
				{
					"id": "1350000000000000001", "channel_id": "3001", "content": "",
					"timestamp": "2025-11-10T12:00:00Z", "author": map[string]any{"id": "u-bot", "username": "linear", "bot": true},
					"embeds": []map[string]any{{
						"type":        "rich",
						"title":       "ENG-402: Fix production deadlock",
						"description": "Priority escalated by oncall",
						"author":      map[string]any{"name": "Linear Alerts"},
						"fields": []map[string]any{
							{"name": "Status", "value": "In Progress", "inline": true},
							{"name": "Assignee", "value": "Bob Smith", "inline": true},
						},
						"footer": map[string]any{"text": "Linear · Project Atlas"},
						"image":  map[string]any{"url": "https://safe.example/eng402.png"},
					}},
				},
			},
		},
	}
	mockTS := newMockDiscordServer(t, st)
	wireMockDiscordProvider(t, srv, mockTS)
	h := srv.Handler()

	rec := doJSONReq(h, http.MethodPost, "/api/v1/imports/sessions", map[string]any{
		"provider": "discord", "mode": "api_bot", "token": "bot-rich",
	}, nil)
	var sess importer.SessionInfo
	_ = json.Unmarshal(rec.Body.Bytes(), &sess)

	rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches", map[string]any{
		"provider": "discord", "mode": "api_bot", "session_id": sess.SessionID,
		"scope":   map[string]any{"guild_id": "1001", "channel_ids": []string{"3001"}},
		"mapping": map[string]any{"strategy": "single", "target_channel_slug": "general"},
	}, nil)
	var batch importer.BatchView
	_ = json.Unmarshal(rec.Body.Bytes(), &batch)

	// Preview must expose non-empty excerpts, embed fields/footer/image_url, and poll.
	rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches/"+batch.ID+"/preview", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("preview failed: %d %s", rec.Code, rec.Body.String())
	}
	var pv importer.PreviewPageResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &pv)
	if len(pv.Items) != 2 {
		t.Fatalf("expected 2 preview items, got %d", len(pv.Items))
	}
	var prevEmbedOK, prevPollOK bool
	for _, it := range pv.Items {
		if it.ID == "1350000000000000001" {
			if strings.Contains(it.Excerpt, "ENG-402") && len(it.Embeds) == 1 && len(it.Embeds[0].Fields) == 2 && it.Embeds[0].Footer == "Linear · Project Atlas" && it.Embeds[0].ImageURL == "https://safe.example/eng402.png" {
				prevEmbedOK = true
			}
		}
		if it.ID == "1350000000000000002" {
			if strings.Contains(it.Excerpt, "team lunch") && it.Poll != nil && it.Poll.Question == "Where should we go for team lunch?" && len(it.Poll.Answers) == 2 {
				prevPollOK = true
			}
		}
	}
	if !prevEmbedOK || !prevPollOK {
		t.Fatalf("preview missing rich embed or poll: embedOK=%v pollOK=%v items=%+v", prevEmbedOK, prevPollOK, pv.Items)
	}

	// Commit and verify non-empty rendered Body + metadata + FTS5 search hits!
	_ = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches/"+batch.ID+"/start", map[string]any{
		"session_id": sess.SessionID,
	}, nil)
	done := waitBatchTerminal(t, h, batch.ID)
	if done.Status != "completed" || done.Stats.ImportedItems != 2 {
		t.Fatalf("expected 2 items committed, got %+v", done)
	}

	genCh, _ := database.GetChannel(t.Context(), "general")
	items, _ := database.ListItems(t.Context(), db.ListItemsFilter{ChannelID: genCh.ID, Limit: 10})
	var bodyEmbedOK, bodyPollOK bool
	for _, it := range items {
		if strings.Contains(it.Body, "ENG-402") && strings.Contains(it.Body, "Bob Smith") && strings.Contains(it.Body, "Project Atlas") {
			bodyEmbedOK = true
		}
		if strings.Contains(it.Body, "team lunch") && strings.Contains(it.Body, "Ramen") && strings.Contains(it.Body, "7 votes") {
			bodyPollOK = true
		}
	}
	if !bodyEmbedOK || !bodyPollOK {
		t.Fatalf("expected rendered markdown for rich embed and poll, embedOK=%v pollOK=%v items=%+v", bodyEmbedOK, bodyPollOK, items)
	}

	for _, q := range []string{"ENG-402", "Ramen"} {
		sRec := doReq(h, http.MethodGet, "/api/v1/search?q="+url.QueryEscape(q), nil, nil)
		if sRec.Code != http.StatusOK || !strings.Contains(sRec.Body.String(), q) {
			t.Fatalf("search %q failed: status=%d body=%s", q, sRec.Code, sRec.Body.String())
		}
	}
}

func TestImportWave5ExpiredRefreshShortCircuitAndWarningsOverflowCount(t *testing.T) {
	srv, _ := newTestServer(t)

	const totalExpired = 250
	baseTime := time.Date(2025, 8, 1, 0, 0, 0, 0, time.UTC)
	msgs := make([]map[string]any, 0, totalExpired)
	st := &mockDiscordState{
		intentFlags:  discord.FlagGatewayMessageContent,
		emptyRefresh: true,
	}
	mockTS := newMockDiscordServer(t, st)
	wireMockDiscordProvider(t, srv, mockTS)
	h := srv.Handler()

	expiredEx := strconv.FormatInt(time.Now().Add(-72*time.Hour).Unix(), 16)
	for i := totalExpired - 1; i >= 0; i-- {
		ts := baseTime.Add(time.Duration(i) * time.Minute)
		id := discord.FormatSnowflake(discord.TimeToSnowflake(ts) + uint64(i))
		msgs = append(msgs, map[string]any{
			"id": id, "channel_id": "3001", "content": fmt.Sprintf("expired msg %d", i),
			"timestamp": ts.Format(time.RFC3339), "author": map[string]any{"id": "u1", "username": "alice"},
			"attachments": []map[string]any{{
				"id": fmt.Sprintf("exp-%d", i), "filename": fmt.Sprintf("old-%d.png", i), "size": 100,
				"url": fmt.Sprintf("%s/cdn/attachments/1/%d/old.png?ex=%s&is=1&hm=x", mockTS.URL, i, expiredEx),
			}},
		})
	}
	st.mu.Lock()
	st.historyByChannel = map[string][]map[string]any{"3001": msgs}
	st.mu.Unlock()

	rec := doJSONReq(h, http.MethodPost, "/api/v1/imports/sessions", map[string]any{
		"provider": "discord", "mode": "api_bot", "token": "bot-exp250",
	}, nil)
	var sess importer.SessionInfo
	_ = json.Unmarshal(rec.Body.Bytes(), &sess)

	rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches", map[string]any{
		"provider": "discord", "mode": "api_bot", "session_id": sess.SessionID,
		"scope":   map[string]any{"guild_id": "1001", "channel_ids": []string{"3001"}},
		"mapping": map[string]any{"strategy": "single", "target_channel_slug": "general"},
	}, nil)
	var batch importer.BatchView
	_ = json.Unmarshal(rec.Body.Bytes(), &batch)

	_ = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches/"+batch.ID+"/start", map[string]any{
		"session_id": sess.SessionID, "skip_preview": true,
	}, nil)
	done := waitBatchTerminal(t, h, batch.ID)

	if done.Status != "partial" || done.Stats.SkippedAtts != totalExpired || done.Stats.FailedAtts != 0 {
		t.Fatalf("expected partial with skipped=%d failed=0, got status=%s skipped=%d failed=%d", totalExpired, done.Status, done.Stats.SkippedAtts, done.Stats.FailedAtts)
	}
	if done.WarningsCount != totalExpired || done.Stats.WarningsCount != totalExpired {
		t.Fatalf("expected exact warnings_count=%d, got top=%d stats=%d", totalExpired, done.WarningsCount, done.Stats.WarningsCount)
	}
	if len(done.Warnings) != 201 || !strings.Contains(done.Warnings[200], "50 more warnings") {
		t.Fatalf("expected 200 stored + overflow summary, got len=%d last=%q", len(done.Warnings), done.Warnings[len(done.Warnings)-1])
	}
	if len(done.Stats.Warnings) != 0 {
		t.Fatalf("expected stats.warnings not to duplicate top-level warnings, got len=%d", len(done.Stats.Warnings))
	}

	st.mu.Lock()
	refreshCalls := st.refreshCalls
	cdnHits := st.cdnHits
	st.mu.Unlock()
	if refreshCalls > 20 || cdnHits != 0 {
		t.Fatalf("expected batch-only refresh calls (<=20) and 0 CDN hits, got refreshCalls=%d cdnHits=%d", refreshCalls, cdnHits)
	}
}

func TestImportWave5SecurityGuardsCursorOptionsSelectionProxyArchiveRefAndAuthCopy(t *testing.T) {
	srv, _ := newTestServer(t)

	htmlPayload := []byte("<html><body><script>alert(1)</script></body></html>")
	st := &mockDiscordState{
		intentFlags: discord.FlagGatewayMessageContent,
		guilds: []map[string]any{
			{"id": "1001", "name": "G1", "owner": true},
			{"id": "1002", "name": "G2", "owner": true},
		},
		cdnAssets:       map[string][]byte{"/cdn/attachments/1/1/page.html": htmlPayload},
		cdnContentTypes: map[string]string{"/cdn/attachments/1/1/page.html": "text/html; charset=utf-8"},
	}
	mockTS := newMockDiscordServer(t, st)
	wireMockDiscordProvider(t, srv, mockTS)
	h := srv.Handler()

	// 1. 401 session auth error returns friendly copy instead of raw "authentication failed".
	rec := doJSONReq(h, http.MethodPost, "/api/v1/imports/sessions", map[string]any{
		"provider": "discord", "mode": "api_bot", "token": "bad-token",
	}, nil)
	if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), "Discord rejected that token") {
		t.Fatalf("expected friendly 401 message, got %d %s", rec.Code, rec.Body.String())
	}

	// 2. Oversized JSON request body (>1 MiB) returns 413.
	hugeBody := `{"provider":"discord","mode":"api_bot","token":"` + strings.Repeat("a", (1<<20)+128) + `"}`
	rec = doReq(h, http.MethodPost, "/api/v1/imports/sessions", strings.NewReader(hugeBody), map[string]string{
		"Content-Type": "application/json",
	})
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 for >1 MiB JSON body, got %d %s", rec.Code, rec.Body.String())
	}

	rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/sessions", map[string]any{
		"provider": "discord", "mode": "api_bot", "token": "bot-sec",
	}, nil)
	var sess importer.SessionInfo
	_ = json.Unmarshal(rec.Body.Bytes(), &sess)

	// 3. Negative TargetIdx cursor on multi-guild batch returns 400 (zero panic!).
	rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches", map[string]any{
		"provider": "discord", "mode": "api_bot", "session_id": sess.SessionID,
		"scope":   map[string]any{"guild_ids": []string{"1001", "1002"}},
		"mapping": map[string]any{"strategy": "single", "target_channel_slug": "general"},
		"options": map[string]any{"exhaustive_scan": true, "preserve_timestamps": false},
	}, nil)
	var batch importer.BatchView
	_ = json.Unmarshal(rec.Body.Bytes(), &batch)

	negCursor := "mc1:" + base64.RawURLEncoding.EncodeToString([]byte(`{"ti":-1}`))
	rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches/"+batch.ID+"/preview", map[string]any{
		"cursor": negCursor,
	}, nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for negative multi-target cursor, got %d %s", rec.Code, rec.Body.String())
	}

	// 4. PATCH partial options preserves exhaustive_scan=true & preserve_timestamps=false without resetting selection!
	rec = doJSONReq(h, http.MethodPatch, "/api/v1/imports/batches/"+batch.ID, map[string]any{
		"options": map[string]any{"batch_tag": "w5-keep"},
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("partial options PATCH failed: %d %s", rec.Code, rec.Body.String())
	}
	var patchResp struct {
		Batch          importer.BatchView `json:"batch"`
		SelectionReset bool               `json:"selection_reset"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &patchResp)
	if patchResp.SelectionReset || !patchResp.Batch.Options.ExhaustiveScan || patchResp.Batch.Options.PreserveTimestamps || patchResp.Batch.Options.BatchTag != "w5-keep" {
		t.Fatalf("partial options clobbered existing fields: %+v", patchResp)
	}

	// 5. PATCH /selection exceeding MaxSelectionDomains returns 400.
	manyDomains := make([]string, importer.MaxSelectionDomains+1)
	for i := range manyDomains {
		manyDomains[i] = fmt.Sprintf("d%d.example.com", i)
	}
	rec = doJSONReq(h, http.MethodPatch, "/api/v1/imports/batches/"+batch.ID+"/selection", map[string]any{
		"mode":             "exclude",
		"excluded_domains": manyDomains,
	}, nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for oversized excluded_domains, got %d %s", rec.Code, rec.Body.String())
	}

	// 6. Preview proxy serves text/html with Content-Disposition: attachment + sandbox CSP + nosniff.
	futureEx := strconv.FormatInt(time.Now().Add(24*time.Hour).Unix(), 16)
	st.mu.Lock()
	st.historyByChannel = map[string][]map[string]any{
		"3001": {{
			"id": "1351000000000000001", "channel_id": "3001", "content": "HTML attachment",
			"timestamp": "2025-11-11T12:00:00Z", "author": map[string]any{"id": "u1", "username": "alice"},
			"attachments": []map[string]any{{
				"id": "a-html", "filename": "page.html", "content_type": "text/html", "size": len(htmlPayload),
				"url": mockTS.URL + "/cdn/attachments/1/1/page.html?ex=" + futureEx,
			}},
		}},
	}
	st.mu.Unlock()
	rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches", map[string]any{
		"provider": "discord", "mode": "api_bot", "session_id": sess.SessionID,
		"scope":   map[string]any{"guild_id": "1001", "channel_ids": []string{"3001"}},
		"mapping": map[string]any{"strategy": "single", "target_channel_slug": "general"},
	}, nil)
	var htmlBatch importer.BatchView
	_ = json.Unmarshal(rec.Body.Bytes(), &htmlBatch)

	rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches/"+htmlBatch.ID+"/preview", nil, nil)
	var htmlPrev importer.PreviewPageResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &htmlPrev)
	pRec := doReq(h, http.MethodGet, htmlPrev.Items[0].Attachments[0].MediaProxyURL, nil, nil)
	if pRec.Code != http.StatusOK || !strings.HasPrefix(pRec.Header().Get("Content-Disposition"), "attachment") || pRec.Header().Get("Content-Security-Policy") != "sandbox" {
		t.Fatalf("expected attachment Content-Disposition + sandbox CSP for text/html, got status=%d disp=%q csp=%q",
			pRec.Code, pRec.Header().Get("Content-Disposition"), pRec.Header().Get("Content-Security-Policy"))
	}

	// Commit htmlBatch, then verify PATCH /batches/{id} and PATCH /selection on completed batch return 409!
	_ = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches/"+htmlBatch.ID+"/start", map[string]any{
		"session_id": sess.SessionID,
	}, nil)
	if done := waitBatchTerminal(t, h, htmlBatch.ID); done.Status != "completed" {
		t.Fatalf("htmlBatch failed: %+v", done)
	}
	rec = doJSONReq(h, http.MethodPatch, "/api/v1/imports/batches/"+htmlBatch.ID, map[string]any{"label": "nope"}, nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 updating completed batch, got %d %s", rec.Code, rec.Body.String())
	}
	rec = doJSONReq(h, http.MethodPatch, "/api/v1/imports/batches/"+htmlBatch.ID+"/selection", map[string]any{"mode": "exclude"}, nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 updating selection on completed batch, got %d %s", rec.Code, rec.Body.String())
	}

	// 7. DELETE /archives/{aid} refused with 409 while referenced by a draft batch, then succeeds after draft deleted.
	dceJSON := `{"guild":{"id":"8001","name":"Ref"},"channel":{"id":"8002","type":"GuildTextChat","name":"c"},"messages":[{"id":"1352000000000000001","type":"Default","timestamp":"2025-11-12T12:00:00Z","content":"hi","author":{"id":"u1","name":"a"}}]}`
	var mp bytes.Buffer
	mw := multipart.NewWriter(&mp)
	fw, _ := mw.CreateFormFile("file", "ref.json")
	_, _ = fw.Write([]byte(dceJSON))
	_ = mw.Close()
	rec = doReq(h, http.MethodPost, "/api/v1/imports/archives", &mp, map[string]string{"Content-Type": mw.FormDataContentType()})
	var arcSum importer.ArchiveSummary
	_ = json.Unmarshal(rec.Body.Bytes(), &arcSum)

	rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches", map[string]any{
		"provider": "discord", "mode": "archive_json", "archive_id": arcSum.ArchiveID,
		"mapping": map[string]any{"strategy": "single", "target_channel_slug": "general"},
	}, nil)
	var arcBatch1 importer.BatchView
	_ = json.Unmarshal(rec.Body.Bytes(), &arcBatch1)

	rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches", map[string]any{
		"provider": "discord", "mode": "archive_json", "archive_id": arcSum.ArchiveID,
		"mapping": map[string]any{"strategy": "single", "target_channel_slug": "general"},
	}, nil)
	var arcBatch2 importer.BatchView
	_ = json.Unmarshal(rec.Body.Bytes(), &arcBatch2)

	rec = doReq(h, http.MethodDelete, "/api/v1/imports/archives/"+arcSum.ArchiveID, nil, nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 deleting archive referenced by draft batches, got %d %s", rec.Code, rec.Body.String())
	}
	// Deleting batch 1 must NOT delete the shared archive while batch 2 still references it!
	rec = doReq(h, http.MethodDelete, "/api/v1/imports/batches/"+arcBatch1.ID, nil, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete arcBatch1 failed: %d", rec.Code)
	}
	if _, ok := srv.Importer().Archives.Get(arcSum.ArchiveID); !ok {
		t.Fatal("shared archive deleted prematurely while arcBatch2 still references it")
	}
	rec = doReq(h, http.MethodDelete, "/api/v1/imports/batches/"+arcBatch2.ID, nil, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete arcBatch2 failed: %d", rec.Code)
	}
}

func TestImportWave5DeletedChannelMidRunFailsCleanlyWithoutFKCrash(t *testing.T) {
	srv, database := newTestServer(t)

	rec := doJSONReq(srv.Handler(), http.MethodPost, "/api/v1/channels", map[string]any{
		"name": "Disappearing", "slug": "disappearing",
	}, nil)
	if rec.Code != http.StatusCreated && rec.Code != http.StatusOK {
		t.Fatalf("create #disappearing failed: %d %s", rec.Code, rec.Body.String())
	}
	disCh, err := database.GetChannel(t.Context(), "disappearing")
	if err != nil {
		t.Fatal(err)
	}

	baseTime := time.Date(2025, 9, 5, 0, 0, 0, 0, time.UTC)
	msgs := make([]map[string]any, 0, 120)
	for i := 119; i >= 0; i-- {
		ts := baseTime.Add(time.Duration(i) * time.Minute)
		id := discord.FormatSnowflake(discord.TimeToSnowflake(ts) + uint64(i))
		msgs = append(msgs, map[string]any{
			"id": id, "channel_id": "3001", "content": fmt.Sprintf("del-ch msg %d", i),
			"timestamp": ts.Format(time.RFC3339), "author": map[string]any{"id": "u1", "username": "alice"},
		})
	}

	var deletedOnce atomic.Bool
	st := &mockDiscordState{
		intentFlags:      discord.FlagGatewayMessageContent,
		historyByChannel: map[string][]map[string]any{"3001": msgs},
		beforeHistoryReq: func(cid, before string) {
			if before != "" && deletedOnce.CompareAndSwap(false, true) {
				_, _ = database.DeleteChannel(context.Background(), disCh.ID, "owner")
			}
		},
	}
	mockTS := newMockDiscordServer(t, st)
	wireMockDiscordProvider(t, srv, mockTS)
	h := srv.Handler()

	rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/sessions", map[string]any{
		"provider": "discord", "mode": "api_bot", "token": "bot-delch",
	}, nil)
	var sess importer.SessionInfo
	_ = json.Unmarshal(rec.Body.Bytes(), &sess)

	rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches", map[string]any{
		"provider": "discord", "mode": "api_bot", "session_id": sess.SessionID,
		"scope":   map[string]any{"guild_id": "1001", "channel_ids": []string{"3001"}},
		"mapping": map[string]any{"strategy": "single", "target_channel_slug": "disappearing"},
	}, nil)
	var batch importer.BatchView
	_ = json.Unmarshal(rec.Body.Bytes(), &batch)

	_ = doJSONReq(h, http.MethodPost, "/api/v1/imports/batches/"+batch.ID+"/start", map[string]any{
		"session_id": sess.SessionID, "skip_preview": true,
	}, nil)
	done := waitBatchTerminal(t, h, batch.ID)
	if done.Status != "failed" || done.Error == nil {
		t.Fatalf("expected failed batch after target channel deleted mid-run, got %+v", done)
	}
	if strings.Contains(*done.Error, "FOREIGN KEY") {
		t.Fatalf("expected clean not-found error instead of raw SQLite FK error, got %q", *done.Error)
	}
}

func TestImportProvidersLocalPathAllowedFlagAndFriendly403(t *testing.T) {
	srv, database := newTestServer(t)
	srv.Importer().SetDiskSpaceGuard(0, nil)
	t.Cleanup(func() { srv.Importer().Shutdown(context.Background()) })
	h := srv.Handler()

	// 1. Direct loopback local-owner request reports local_path_allowed: true.
	rec := doReq(h, http.MethodGet, "/api/v1/imports/providers", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("local-owner GET /providers: %d %s", rec.Code, rec.Body.String())
	}
	var localResp struct {
		LocalPathAllowed bool `json:"local_path_allowed"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &localResp); err != nil {
		t.Fatal(err)
	}
	if !localResp.LocalPathAllowed {
		t.Fatalf("expected local_path_allowed=true for direct loopback local-owner, got body=%s", rec.Body.String())
	}

	// 2. Admin (*) Bearer-token request reports local_path_allowed: false and returns friendly 403 on local_path.
	adminTok, _, err := database.CreateAPIToken(t.Context(), "w6-remote-admin", []string{"*"}, "admin:remote")
	if err != nil {
		t.Fatal(err)
	}
	authHdr := map[string]string{"Authorization": "Bearer " + adminTok}
	rec = doReq(h, http.MethodGet, "/api/v1/imports/providers", nil, authHdr)
	if rec.Code != http.StatusOK {
		t.Fatalf("bearer GET /providers: %d %s", rec.Code, rec.Body.String())
	}
	var bearerResp struct {
		LocalPathAllowed bool `json:"local_path_allowed"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &bearerResp); err != nil {
		t.Fatal(err)
	}
	if bearerResp.LocalPathAllowed {
		t.Fatalf("expected local_path_allowed=false for Bearer-token request, got body=%s", rec.Body.String())
	}

	// 3. Proxied loopback request (X-Forwarded-For) with admin Bearer token also reports false and friendly 403.
	proxiedHdr := map[string]string{
		"Authorization":   "Bearer " + adminTok,
		"X-Forwarded-For": "203.0.113.10",
	}
	rec = doReq(h, http.MethodGet, "/api/v1/imports/providers", nil, proxiedHdr)
	if rec.Code != http.StatusOK {
		t.Fatalf("proxied GET /providers: %d %s", rec.Code, rec.Body.String())
	}
	var proxiedResp struct {
		LocalPathAllowed bool `json:"local_path_allowed"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &proxiedResp); err != nil {
		t.Fatal(err)
	}
	if proxiedResp.LocalPathAllowed {
		t.Fatalf("expected local_path_allowed=false for proxied request, got body=%s", rec.Body.String())
	}

	rec = doJSONReq(h, http.MethodPost, "/api/v1/imports/archives", map[string]any{
		"local_path": "/tmp/any.json",
	}, authHdr)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for Bearer local_path, got %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "Reading archives by local file path is only available when connected directly to your local hub.") {
		t.Fatalf("expected friendly 403 message, got %s", rec.Body.String())
	}
}
