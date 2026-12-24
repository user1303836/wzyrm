package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"unicode/utf8"

	"github.com/user1303836/wzyrm/internal/api"
	"github.com/user1303836/wzyrm/internal/config"
	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/events"
	"github.com/user1303836/wzyrm/internal/media"
	"github.com/user1303836/wzyrm/internal/plugins"
	"github.com/user1303836/wzyrm/internal/storage"
	"github.com/user1303836/wzyrm/internal/unfurl"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func newMCPTestHub(t *testing.T) (*db.DB, *httptest.Server, *Client) {
	t.Helper()
	cfg := config.Default()
	cfg.SetDataDir(t.TempDir())
	cfg.Media.EnableProcessing, cfg.Media.EnableUnfurl = false, false
	cfg.Normalize()
	d, err := db.Open(cfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	store, err := storage.NewManager(cfg)
	if err != nil {
		t.Fatal(err)
	}
	bus := events.NewBus()
	hub := api.NewServer(cfg, d, store, bus, media.NewProcessor(cfg, d, store, bus),
		unfurl.NewWorker(false, d, store, bus), plugins.NewManager(cfg.PluginsDir(), bus), nil)
	srv := httptest.NewServer(hub.Handler())
	t.Cleanup(srv.Close)
	return d, srv, NewClient(srv.URL, "", "test")
}

func callMCPToolText(t *testing.T, client *Client, idJSON string, tool string, args map[string]any) (rawLine []byte, text string, isError bool) {
	t.Helper()
	reqBytes, err := encodeMCPLineBytes(map[string]any{
		"jsonrpc": "2.0",
		"id":      json.RawMessage(idJSON),
		"method":  "tools/call",
		"params": map[string]any{
			"name":      tool,
			"arguments": args,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := runMCPServerRW(t.Context(), client, bytes.NewReader(reqBytes), &out); err != nil {
		t.Fatal(err)
	}
	rawLine = out.Bytes()
	var env struct {
		Error  *struct{ Code int; Message string } `json:"error"`
		Result struct {
			IsError bool `json:"isError"`
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}
	if err := json.Unmarshal(rawLine, &env); err != nil {
		t.Fatalf("invalid JSON-RPC line: %v\n%s", err, string(rawLine))
	}
	if env.Error != nil {
		t.Fatalf("unexpected JSON-RPC error %+v", env.Error)
	}
	if len(env.Result.Content) != 1 {
		t.Fatalf("expected 1 content item, got %d", len(env.Result.Content))
	}
	return rawLine, env.Result.Content[0].Text, env.Result.IsError
}

func TestMCPRejectsInvalidToolArgumentsBeforeRequest(t *testing.T) {
	client := NewClient("https://fixture.test", "", "test")
	client.HTTP.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		t.Errorf("invalid arguments reached %s %s", req.Method, req.URL)
		return cliResponse(200, "{}")
	})
	for _, raw := range []string{
		`{"name":"search_items","arguments":{}}`,
		`{"name":"search_items","arguments":{"query":"ok","compact":"yes"}}`,
		`{"name":"get_channel_items","arguments":{"channel":42}}`,
		`{"name":"get_channel_items","arguments":{"limit":1.5}}`,
		`{"name":"read_field","arguments":{"field":"items.metadata_json","item_id":"x"}}`,
		`{"name":"read_field","arguments":{"field":"items.body","item_id":"x","offset":4}}`,
		`{"name":"post_item","arguments":{"channel":"notes","body":"hello","thread_id":9}}`,
		`{"name":"post_item","arguments":{"channel":"notes","body":"hello","ref_item_ids":"item"}}`,
		`{"name":"tag_item","arguments":{"item_id":"one","remove":["first",false]}}`,
	} {
		got, rpcErr := handleMCPMethod(t.Context(), client, "tools/call", json.RawMessage(raw))
		res, _ := got.(map[string]any)
		if rpcErr != nil || res["isError"] != true {
			t.Errorf("expected argument error for %s: %v, %v", raw, got, rpcErr)
		}
	}
}

func TestMCPEnvelopeAndExactIDs(t *testing.T) {
	client := NewClient("https://fixture.test", "", "test")
	calls := 0
	client.HTTP.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"id":"saved"}`))}, nil
	})
	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":9007199254740993,"method":"ping"}`,
		`{"jsonrpc":"2.0","id":"a-2","method":"tools/call","params":{"name":"post_item","arguments":{"channel":"general","body":"ok"}}}`,
		`{"jsonrpc":"1.0","id":3,"method":"tools/call","params":{"name":"post_item","arguments":{"channel":"general","body":"wrong version"}}}`,
		`{"jsonrpc":"2.0","id":{},"method":"tools/call","params":{"name":"post_item","arguments":{"channel":"general","body":"invalid id"}}}`,
		`{"jsonrpc":"2.0","id":4}`,
		`{"jsonrpc":"2.0","id":5,"method":true}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
	}, "\n")
	var out bytes.Buffer
	if err := runMCPServerRW(t.Context(), client, strings.NewReader(input), &out); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Errorf("made %d writes for one valid tool request", calls)
	}
	type response struct {
		ID     json.RawMessage    `json:"id"`
		Result json.RawMessage    `json:"result"`
		Error  struct{ Code int } `json:"error"`
	}
	var responses []response
	for _, line := range bytes.Split(bytes.TrimSpace(out.Bytes()), []byte("\n")) {
		responses = append(responses, response{})
		if err := json.Unmarshal(line, &responses[len(responses)-1]); err != nil {
			t.Fatal(err)
		}
	}
	if len(responses) != 6 || string(responses[0].ID) != "9007199254740993" ||
		string(responses[1].ID) != `"a-2"` || !bytes.Contains(responses[1].Result, []byte("saved")) {
		t.Errorf("invalid MCP responses:\n%s", out.String())
	}
	for _, resp := range responses[2:] {
		if resp.Error.Code != -32600 {
			t.Errorf("malformed request got %+v", resp)
		}
	}
}

func TestMCPStopsWhenOutputCloses(t *testing.T) {
	reader, writer := io.Pipe()
	defer writer.Close()
	reader.Close()
	for _, line := range []string{`{bad json`, `{"jsonrpc":"2.0","id":2,"method":"ping"}`} {
		if err := runMCPServerRW(t.Context(), nil, strings.NewReader(line), writer); !errors.Is(err, io.ErrClosedPipe) {
			t.Errorf("got %v for %q, want a closed pipe", err, line)
		}
	}
}

// Replay #213: two articles share byte-identical 200 KiB Markdown while ONLY article_text
// distinguishes "14 days" vs "90 days". Compact search + read_field must reach both exact clauses.
func TestMCPReplay213ArticleTextBehindIdenticalMarkdown(t *testing.T) {
	d, _, client := newMCPTestHub(t)
	ctx := t.Context()
	ch, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}

	sharedMD := "# Specification\n\n" + strings.Repeat("Identical formatted specification text. ", 5200)
	art14 := strings.Repeat("intro preamble ", 1200) + "qualification approval is valid for 14 days only."
	art90 := strings.Repeat("intro preamble ", 1200) + "qualification approval is valid for 90 days only."

	for _, tc := range []struct {
		url, title, art string
	}{
		{"https://example.com/spec-a", "Spec A", art14},
		{"https://example.com/spec-b", "Spec B", art90},
	} {
		it, _, err := d.CreateItem(ctx, db.CreateItemInput{ChannelID: ch.ID, Body: tc.title + " " + tc.url})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := d.UpdateLinkEmbedWithArticle(ctx, it.Links[0].ID, tc.url, "example.com", tc.title, "summary", "", "", sharedMD, tc.art, "ready"); err != nil {
			t.Fatal(err)
		}
	}

	searchLine, searchText, isErr := callMCPToolText(t, client, `"213-search"`, "search_items", map[string]any{
		"query":   "qualification approval",
		"compact": true,
	})
	if isErr {
		t.Fatalf("search_items error: %s", searchText)
	}
	if len(searchLine) > mcpMaxWireBytes || len(searchText) > mcpMaxCompactContentBytes {
		t.Fatalf("search_items exceeded compact caps: wire=%d content=%d", len(searchLine), len(searchText))
	}

	var sresp mcpCompactSearchResponse
	if err := json.Unmarshal([]byte(searchText), &sresp); err != nil {
		t.Fatal(err)
	}
	if len(sresp.Results) != 2 {
		t.Fatalf("expected 2 hits, got %d", len(sresp.Results))
	}

	saw14, saw90 := false, false
	for i, hit := range sresp.Results {
		if hit.Match == nil || hit.Match.Scope != "field_match" || hit.Match.Field != "link_embeds.article_text" || hit.Match.LinkID == "" {
			t.Fatalf("hit %d missing honest article_text field_match: %+v", i, hit.Match)
		}
		// Read from offset 0 then follow continuation with expected_field_sha256 until reaching the clause.
		var full strings.Builder
		var sha string
		offset := 0
		for steps := 0; steps < 8; steps++ {
			readLine, readText, rErr := callMCPToolText(t, client, fmt.Sprintf(`"213-read-%d-%d"`, i, steps), "read_field", map[string]any{
				"field":                 hit.Match.Field,
				"item_id":               hit.ID,
				"link_id":               hit.Match.LinkID,
				"offset":                offset,
				"max_bytes":             16384,
				"expected_field_sha256": sha,
			})
			if rErr {
				t.Fatalf("read_field error: %s", readText)
			}
			if len(readLine) > mcpMaxWireBytes || len(readText) > mcpMaxCompactContentBytes {
				t.Fatalf("read_field exceeded wire/content caps: wire=%d content=%d", len(readLine), len(readText))
			}
			var fr mcpFieldReadResult
			if err := json.Unmarshal([]byte(readText), &fr); err != nil {
				t.Fatal(err)
			}
			if fr.Status != "ok" {
				t.Fatalf("expected status ok, got %+v", fr)
			}
			sha = fr.FieldSHA256
			full.WriteString(fr.Text)
			offset = fr.NextOffset
			if !fr.HasMore {
				break
			}
		}
		if strings.Contains(full.String(), "14 days") {
			saw14 = true
		}
		if strings.Contains(full.String(), "90 days") {
			saw90 = true
		}
	}
	if !saw14 || !saw90 {
		t.Fatalf("expected both 14 days (%v) and 90 days (%v) via read_field", saw14, saw90)
	}
}

// Replay #214: 40 repeated large articles (200 KiB Markdown + 150 KiB article_text + 128-point audio waveform)
// produce >14 MB uncompacted, while compact MCP stays bounded strictly under 32 KiB content / 64 KiB wire.
func TestMCPReplay214Eliminates14MBStdoutBomb(t *testing.T) {
	d, srv, client := newMCPTestHub(t)
	ctx := t.Context()
	ch, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}

	largeMD := "# Deep Article\n\n" + strings.Repeat("Lorem ipsum dolor sit amet, consectetur adipiscing elit. ", 3650)
	largeText := "benchmarkneedle " + strings.Repeat("Plain extracted article prose for FTS indexing. ", 3300)
	wf := make([]float32, 128)
	for i := range wf {
		wf[i] = float32(i) / 128.0
	}

	for i := range 40 {
		u := fmt.Sprintf("https://example.com/article-%02d", i)
		it, _, err := d.CreateItem(ctx, db.CreateItemInput{
			ChannelID: ch.ID,
			Body:      fmt.Sprintf("Saved article %02d %s", i, u),
			Attachments: []db.CreateAttachmentInput{{
				Kind: "audio", StorageMode: "managed", StorageBackend: "local",
				Filename: fmt.Sprintf("take-%02d.wav", i), MimeType: "audio/wav", SizeBytes: 48000,
			}},
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := d.UpdateLinkEmbedWithArticle(ctx, it.Links[0].ID, u, "example.com", fmt.Sprintf("Article %02d", i), "desc", "", "", largeMD, largeText, "ready"); err != nil {
			t.Fatal(err)
		}
		if _, err := d.UpdateAttachmentMedia(ctx, it.Attachments[0].ID, nil, nil, nil, nil, "", wf); err != nil {
			t.Fatal(err)
		}
	}

	// Confirm the raw uncompacted hub endpoint really reproduces the >14 MB blast.
	rawResp, err := http.Get(srv.URL + "/api/v1/search?q=benchmarkneedle&limit=40")
	if err != nil {
		t.Fatal(err)
	}
	rawBytes, err := io.ReadAll(rawResp.Body)
	rawResp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if len(rawBytes) < 14_400_000 {
		t.Fatalf("fixture did not reproduce 14.4 MB uncompacted payload: got %d bytes", len(rawBytes))
	}

	// Compact MCP search_items(limit=40) must stay bounded strictly under 32 KiB content & 64 KiB wire.
	line, text, isErr := callMCPToolText(t, client, `"214-search"`, "search_items", map[string]any{
		"query": "benchmarkneedle",
		"limit": 40,
	})
	if isErr {
		t.Fatalf("compact search_items failed: %s", text)
	}
	if len(text) > mcpMaxCompactContentBytes {
		t.Fatalf("compact TextContent exceeded 32 KiB: %d bytes", len(text))
	}
	if len(line) > mcpMaxWireBytes {
		t.Fatalf("compact MCP wire line exceeded 64 KiB: %d bytes", len(line))
	}
	if len(rawBytes)/len(line) < 100 {
		t.Fatalf("expected massive reduction vs 14.4 MB blast: uncompacted=%d compact=%d", len(rawBytes), len(line))
	}
	var sresp mcpCompactSearchResponse
	if err := json.Unmarshal([]byte(text), &sresp); err != nil {
		t.Fatal(err)
	}
	if !sresp.Compact || sresp.TotalCount != 40 || sresp.ReturnedCount != len(sresp.Results) || len(sresp.Results) == 0 {
		t.Fatalf("unexpected compact search response: returned=%d total=%d truncated=%v", sresp.ReturnedCount, sresp.TotalCount, sresp.Truncated)
	}
	if sresp.ReturnedCount < 40 && (!sresp.Truncated || !sresp.Overflow) {
		t.Fatalf("expected truncated=true & overflow=true when byte budget trims rows: %+v", sresp)
	}
	if len(sresp.Results[0].Attachments) != 1 || !sresp.Results[0].Attachments[0].WaveformOmitted {
		t.Fatalf("expected waveform_omitted=true on compact audio attachment: %+v", sresp.Results[0].Attachments)
	}
	if len(sresp.Results[0].Links) != 1 || sresp.Results[0].Links[0].ArticleMarkdownOctets != len(largeMD) || sresp.Results[0].Links[0].ArticleTextOctets != len(largeText) {
		t.Fatalf("expected exact link octet lengths without inline blobs: %+v", sresp.Results[0].Links)
	}

	// Compact get_channel_items must label paging strictly mode:"live_walk" and stay bounded.
	listLine, listText, listErr := callMCPToolText(t, client, `"214-list"`, "get_channel_items", map[string]any{
		"channel": "general",
		"limit":   40,
	})
	if listErr || len(listLine) > mcpMaxWireBytes || len(listText) > mcpMaxCompactContentBytes {
		t.Fatalf("compact get_channel_items failed or exceeded bounds: err=%v wire=%d content=%d", listErr, len(listLine), len(listText))
	}
	var lresp mcpCompactListResponse
	if err := json.Unmarshal([]byte(listText), &lresp); err != nil {
		t.Fatal(err)
	}
	if lresp.Mode != "live_walk" || !lresp.Compact || len(lresp.Items) == 0 {
		t.Fatalf("expected mode:live_walk compact list, got %+v", lresp)
	}
}

// Replay #229/#247/#250 via MCP read_field: emoji/NUL octet_length, 4 MiB pre-load field_too_large,
// and 32 KiB of double-escaped quotes bounded strictly inside 32 KiB content / 64 KiB wire without stalling.
func TestMCPReplay229And250ReadFieldGuardsAndQuoteEscaping(t *testing.T) {
	d, _, client := newMCPTestHub(t)
	ctx := t.Context()
	ch, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}

	// 1. #229/#247: 4-byte emoji > 512 KiB and NUL-embedded > 512 KiB -> field_too_large pre-load.
	emojiItem, _, err := d.CreateItem(ctx, db.CreateItemInput{ChannelID: ch.ID, Body: strings.Repeat("🔥", 135000)})
	if err != nil {
		t.Fatal(err)
	}
	nulSmallItem, _, err := d.CreateItem(ctx, db.CreateItemInput{ChannelID: ch.ID, Body: "ok\x00hidden"})
	if err != nil {
		t.Fatal(err)
	}

	// 2. #250: >512 KiB (2 MiB) field -> field_too_large pre-load.
	oversizedItem, _, err := d.CreateItem(ctx, db.CreateItemInput{ChannelID: ch.ID, Body: strings.Repeat("x", 2*1024*1024)})
	if err != nil {
		t.Fatal(err)
	}

	// 3. #229 quote-escaping bomb: 40,000 `"` quotes double-escape to 160,000 bytes if unchecked.
	quotesBody := strings.Repeat(`"`, 40000)
	quotesItem, _, err := d.CreateItem(ctx, db.CreateItemInput{ChannelID: ch.ID, Body: quotesBody})
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		id, itemID, wantStatus string
		wantOctets             int64
	}{
		{`"emoji"`, emojiItem.ID, db.FieldStatusTooLarge, 540000},
		{`"nul"`, nulSmallItem.ID, db.FieldStatusBinaryOrInvalidUTF, 9},
		{`"250"`, oversizedItem.ID, db.FieldStatusTooLarge, 2 * 1024 * 1024},
	} {
		line, text, isErr := callMCPToolText(t, client, tc.id, "read_field", map[string]any{
			"field":   "items.body",
			"item_id": tc.itemID,
		})
		if isErr || len(line) > mcpMaxWireBytes {
			t.Fatalf("%s: err=%v wire=%d text=%s", tc.id, isErr, len(line), text)
		}
		var fr mcpFieldReadResult
		if err := json.Unmarshal([]byte(text), &fr); err != nil {
			t.Fatal(err)
		}
		if fr.Status != tc.wantStatus || fr.OctetLength != tc.wantOctets || fr.Text != "" {
			t.Fatalf("%s: got %+v, want status=%s octet_length=%d", tc.id, fr, tc.wantStatus, tc.wantOctets)
		}
	}

	// Walk all 40,000 quotes via read_field: every JSON-RPC wire line must stay <= 64 KiB and make strict progress.
	var rebuilt strings.Builder
	var sha string
	offset := 0
	for step := 0; step < 20; step++ {
		line, text, isErr := callMCPToolText(t, client, fmt.Sprintf(`"q-%d"`, step), "read_field", map[string]any{
			"field":                 "items.body",
			"item_id":               quotesItem.ID,
			"offset":                offset,
			"max_bytes":             65536,
			"expected_field_sha256": sha,
		})
		if isErr {
			t.Fatalf("quote step %d error: %s", step, text)
		}
		if len(text) > mcpMaxCompactContentBytes || len(line) > mcpMaxWireBytes {
			t.Fatalf("quote step %d exceeded bounds: content=%d wire=%d", step, len(text), len(line))
		}
		var fr mcpFieldReadResult
		if err := json.Unmarshal([]byte(text), &fr); err != nil {
			t.Fatal(err)
		}
		if fr.Status != "ok" || fr.NextOffset <= offset || !utf8.ValidString(fr.Text) {
			t.Fatalf("quote step %d stalled or invalid: %+v", step, fr)
		}
		sha = fr.FieldSHA256
		rebuilt.WriteString(fr.Text)
		offset = fr.NextOffset
		if !fr.HasMore {
			break
		}
	}
	if rebuilt.String() != quotesBody {
		t.Fatalf("rebuilt quotes len=%d, want %d", rebuilt.Len(), len(quotesBody))
	}
}

// Replay #261: 11,000-ampersand request ID, >64 KiB serialized IDs, and near-limit IDs.
// - Never HTML-escape `&` into 66,105 B on stdio.
// - Pre-measure serialized echoed ID + envelope before doing hub work.
// - Never truncate MCP 2024-11-05 request IDs on protocol errors.
// - Tighten compact TextContent automatically when a large admitted ID eats most of the 64 KiB wire budget.
func TestMCPReplay261HugeAmpersandRequestIDFraming(t *testing.T) {
	var hubCalls atomic.Int32
	client := NewClient("https://fixture.test", "", "test")
	client.HTTP.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		hubCalls.Add(1)
		if strings.HasPrefix(req.URL.Path, "/api/v1/items/") {
			return cliResponse(404, `{"error":"not found"}`)
		}
		// Return 30 compact items for search.
		items := make([]mcpCompactItem, 30)
		for i := range items {
			items[i] = mcpCompactItem{
				ID:          fmt.Sprintf("item-%02d", i),
				ChannelSlug: "general",
				BodyPreview: strings.Repeat("descriptor text ", 30),
			}
		}
		b, _ := json.Marshal(mcpCompactSearchResponse{
			Query:         "test",
			Compact:       true,
			Mode:          "ranked_top_k",
			Results:       items,
			ReturnedCount: len(items),
			TotalCount:    len(items),
		})
		return cliResponse(200, string(b))
	})

	// 1. Exact #261 fixture: 11,000 literal ampersands on a 14-byte get_item error.
	// Previously exploded to 66,105 B via HTML escaping; now stays ~11.1 KiB with exact ID preserved.
	id11k := `"` + strings.Repeat("&", 11000) + `"`
	req11k := fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"method":"tools/call","params":{"name":"get_item","arguments":{"id":"missing"}}}`, id11k)
	var out1 bytes.Buffer
	if err := runMCPServerRW(t.Context(), client, strings.NewReader(req11k+"\n"), &out1); err != nil {
		t.Fatal(err)
	}
	if out1.Len() > mcpMaxWireBytes {
		t.Fatalf("11k-ampersand error line blew past 64 KiB: got %d bytes", out1.Len())
	}
	var resp1 struct {
		ID     json.RawMessage `json:"id"`
		Result struct {
			IsError bool `json:"isError"`
		} `json:"result"`
	}
	if err := json.Unmarshal(out1.Bytes(), &resp1); err != nil {
		t.Fatal(err)
	}
	if string(resp1.ID) != id11k || !resp1.Result.IsError {
		t.Fatalf("11k-ampersand ID mutilated or missing error: idLen=%d isError=%v", len(resp1.ID), resp1.Result.IsError)
	}

	// 2. Oversized serialized IDs (> 64 KiB): both 11,000 `\u0026` (66,002 B) and 66,000 `&` (66,002 B).
	// Must fail BEFORE hitting the hub (zero extra hub calls) while echoing exact UNTRUNCATED MCP 2024-11-05 ID.
	callsBefore := hubCalls.Load()
	for _, bigID := range []string{
		`"` + strings.Repeat(`\u0026`, 11000) + `"`,
		`"` + strings.Repeat("&", 66000) + `"`,
	} {
		reqBig := fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"method":"tools/call","params":{"name":"search_items","arguments":{"query":"test"}}}`, bigID)
		var outBig bytes.Buffer
		if err := runMCPServerRW(t.Context(), client, strings.NewReader(reqBig+"\n"), &outBig); err != nil {
			t.Fatal(err)
		}
		var respBig struct {
			ID    json.RawMessage `json:"id"`
			Error *struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(outBig.Bytes(), &respBig); err != nil {
			t.Fatalf("invalid error JSON for big ID: %v", err)
		}
		if respBig.Error == nil || respBig.Error.Code != -32600 {
			t.Fatalf("expected -32600 protocol error for oversized ID, got %+v", respBig.Error)
		}
		if string(respBig.ID) != bigID {
			t.Fatalf("protocol error truncated/altered MCP 2024-11-05 request ID: got len %d, want len %d", len(respBig.ID), len(bigID))
		}
	}
	if hubCalls.Load() != callsBefore {
		t.Fatalf("oversized request IDs bypassed pre-measurement and triggered %d hub calls", hubCalls.Load()-callsBefore)
	}

	// 3. Large admitted ID (58,000 ampersands): fits under 64 KiB, so compact search_items must
	// automatically trim whole rows to keep the FINAL wire line (ID + escaping + \n) <= 64 KiB.
	id58k := `"` + strings.Repeat("&", 58000) + `"`
	line58k, text58k, isErr := callMCPToolText(t, client, id58k, "search_items", map[string]any{"query": "test"})
	if isErr {
		t.Fatalf("58k admitted search_items failed: %s", text58k)
	}
	if len(line58k) > mcpMaxWireBytes {
		t.Fatalf("58k admitted search_items exceeded 64 KiB wire ceiling: %d bytes", len(line58k))
	}
	var trimmed mcpCompactSearchResponse
	if err := json.Unmarshal([]byte(text58k), &trimmed); err != nil {
		t.Fatal(err)
	}
	if !trimmed.Truncated || trimmed.OverflowReason != "byte_budget" || trimmed.ReturnedCount >= 30 || trimmed.ReturnedCount == 0 {
		t.Fatalf("expected whole-row byte_budget trimming for 58k ID, got returned=%d truncated=%v reason=%q",
			trimmed.ReturnedCount, trimmed.Truncated, trimmed.OverflowReason)
	}
}
