package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/user1303836/wzyrm/internal/model"
	"github.com/user1303836/wzyrm/internal/version"
)

const (
	mcpMaxWireBytes            = 64 * 1024   // 65,536 B max serialized JSON-RPC line for admitted compact/error replies (including trailing \n)
	mcpMaxCompactContentBytes  = 32 * 1024   // 32,768 B max TextContent string for compact / read_field results
	mcpMinWirePayloadFloor     = 256         // minimum bytes left for compact payload or error text after echoing id + envelope
	mcpMaxUpstreamCompactBytes = 1024 * 1024 // 1 MiB upstream HTTP body cap for compact / fields/read calls
)

type mcpCompactMatch struct {
	Scope        string `json:"scope"`
	Source       string `json:"source,omitempty"`
	Field        string `json:"field,omitempty"`
	ItemID       string `json:"item_id,omitempty"`
	ChildID      string `json:"child_id,omitempty"`
	LinkID       string `json:"link_id,omitempty"`
	AttachmentID string `json:"attachment_id,omitempty"`
	Label        string `json:"label,omitempty"`
	Snippet      string `json:"snippet,omitempty"`
	ByteStart    *int   `json:"byte_start,omitempty"`
	ByteEnd      *int   `json:"byte_end,omitempty"`
	FieldOctets  *int   `json:"field_octets,omitempty"`
	Readable     bool   `json:"readable,omitempty"`
	Unchecked    bool   `json:"unchecked,omitempty"`
	TimestampMs  *int64 `json:"timestamp_ms,omitempty"`
}

type mcpCompactAttachment struct {
	ID                  string   `json:"id"`
	ItemID              string   `json:"item_id,omitempty"`
	Kind                string   `json:"kind"`
	Filename            string   `json:"filename"`
	MimeType            string   `json:"mime_type,omitempty"`
	SizeBytes           int64    `json:"size_bytes,omitempty"`
	Width               *int     `json:"width,omitempty"`
	Height              *int     `json:"height,omitempty"`
	DurationMs          *int64   `json:"duration_ms,omitempty"`
	ContentURL          string   `json:"content_url,omitempty"`
	LocalPath           string   `json:"local_path,omitempty"`
	SourceOffline       bool     `json:"source_offline,omitempty"`
	ExtractedTextOctets int      `json:"extracted_text_octets,omitempty"`
	HasExtractedText    bool     `json:"has_extracted_text,omitempty"`
	WaveformOmitted     bool     `json:"waveform_omitted,omitempty"`
	Tags                []string `json:"tags,omitempty"`
}

type mcpCompactLink struct {
	ID                    string `json:"id"`
	ItemID                string `json:"item_id,omitempty"`
	URL                   string `json:"url"`
	CanonicalURL          string `json:"canonical_url,omitempty"`
	Domain                string `json:"domain,omitempty"`
	Title                 string `json:"title,omitempty"`
	DescriptionPreview    string `json:"description_preview,omitempty"`
	Status                string `json:"status,omitempty"`
	ArticleTextOctets     int    `json:"article_text_octets,omitempty"`
	ArticleMarkdownOctets int    `json:"article_markdown_octets,omitempty"`
	HasArticleText        bool   `json:"has_article_text,omitempty"`
	HasArticleMarkdown    bool   `json:"has_article_markdown,omitempty"`
}

type mcpCompactRef struct {
	SourceItemID      string `json:"source_item_id,omitempty"`
	TargetItemID      string `json:"target_item_id"`
	Relation          string `json:"relation,omitempty"`
	Position          int    `json:"position,omitempty"`
	TargetChannelSlug string `json:"target_channel_slug,omitempty"`
	TargetBodyPreview string `json:"target_body_preview,omitempty"`
}

type mcpCompactItem struct {
	ID                   string                 `json:"id"`
	Seq                  int64                  `json:"seq,omitempty"`
	ChannelID            string                 `json:"channel_id,omitempty"`
	ChannelSlug          string                 `json:"channel_slug,omitempty"`
	ThreadID             *string                `json:"thread_id,omitempty"`
	AuthorKind           string                 `json:"author_kind,omitempty"`
	AuthorName           string                 `json:"author_name,omitempty"`
	SourceDevice         string                 `json:"source_device,omitempty"`
	BodyPreview          string                 `json:"body_preview,omitempty"`
	BodyOctets           int                    `json:"body_octets,omitempty"`
	BodyTruncated        bool                   `json:"body_truncated,omitempty"`
	Pinned               bool                   `json:"pinned,omitempty"`
	CreatedAt            time.Time              `json:"created_at,omitempty"`
	UpdatedAt            time.Time              `json:"updated_at,omitempty"`
	ReplyThreadID        *string                `json:"reply_thread_id,omitempty"`
	ReplyCount           int                    `json:"reply_count,omitempty"`
	Tags                 []string               `json:"tags,omitempty"`
	Attachments          []mcpCompactAttachment `json:"attachments,omitempty"`
	Links                []mcpCompactLink       `json:"links,omitempty"`
	Refs                 []mcpCompactRef        `json:"refs,omitempty"`
	MatchedAttachmentIDs []string               `json:"matched_attachment_ids,omitempty"`
	Match                *mcpCompactMatch       `json:"match,omitempty"`
}

type mcpCompactSearchResponse struct {
	Query          string           `json:"query"`
	Compact        bool             `json:"compact"`
	Mode           string           `json:"mode"`
	Results        []mcpCompactItem `json:"results"`
	ReturnedCount  int              `json:"returned_count"`
	TotalCount     int              `json:"total_count"`
	HasOlder       bool             `json:"has_older"`
	HasMore        bool             `json:"has_more"`
	HasNewer       bool             `json:"has_newer"`
	Truncated      bool             `json:"truncated"`
	Overflow       bool             `json:"overflow"`
	OverflowReason string           `json:"overflow_reason,omitempty"`
	Indexing       bool             `json:"indexing,omitempty"`
}

type mcpCompactListResponse struct {
	Mode           string           `json:"mode"`
	Compact        bool             `json:"compact"`
	Items          []mcpCompactItem `json:"items"`
	ReturnedCount  int              `json:"returned_count"`
	TotalCount     int              `json:"total_count"`
	HasOlder       bool             `json:"has_older"`
	HasNewer       bool             `json:"has_newer"`
	NextBeforeID   string           `json:"next_before_id,omitempty"`
	Truncated      bool             `json:"truncated"`
	Overflow       bool             `json:"overflow"`
	OverflowReason string           `json:"overflow_reason,omitempty"`
}

type mcpFieldReadResult struct {
	Field         string `json:"field"`
	ItemID        string `json:"item_id,omitempty"`
	ChildID       string `json:"child_id,omitempty"`
	LinkID        string `json:"link_id,omitempty"`
	AttachmentID  string `json:"attachment_id,omitempty"`
	ItemSeq       int64  `json:"item_seq,omitempty"`
	Status        string `json:"status"`
	Reason        string `json:"reason,omitempty"`
	OctetLength   int64  `json:"octet_length,omitempty"`
	FieldSHA256   string `json:"field_sha256,omitempty"`
	Offset        int    `json:"offset"`
	NextOffset    int    `json:"next_offset"`
	ReturnedBytes int    `json:"returned_bytes"`
	HasMore       bool   `json:"has_more"`
	Partial       bool   `json:"partial"`
	Text          string `json:"text,omitempty"`
}

type mcpFieldReadResponse struct {
	Partial       bool                 `json:"partial"`
	ScannedOctets int64                `json:"scanned_octets"`
	Results       []mcpFieldReadResult `json:"results"`
}

func encodeMCPLineBytes(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func encodeMCPCompactJSON(v any) (string, error) {
	b, err := encodeMCPLineBytes(v)
	if err != nil {
		return "", err
	}
	return string(bytes.TrimSuffix(b, []byte("\n"))), nil
}

func writeMCPLine(out io.Writer, v any) error {
	line, err := encodeMCPLineBytes(v)
	if err != nil {
		return err
	}
	_, err = out.Write(line)
	return err
}

func measureMCPMinEnvelopeBytes(reqID json.RawMessage) (int, error) {
	minResult := map[string]any{
		"jsonrpc": "2.0",
		"id":      reqID,
		"result": map[string]any{
			"content": []map[string]any{{"type": "text", "text": ""}},
		},
	}
	line, err := encodeMCPLineBytes(minResult)
	if err != nil {
		return 0, err
	}
	return len(line), nil
}

// runMCPServer implements a clean, zero-dependency stdio JSON-RPC 2.0 MCP server
// wrapping wzyrm's REST API so external agents (Claude Code, Antigravity, Cursor, Hermes)
// can navigate channels, search media/links/notes, tag items, and assemble cross-channel collections.
func runMCPServer(ctx context.Context, client *Client) error {
	return runMCPServerRW(ctx, client, os.Stdin, os.Stdout)
}

func runMCPServerRW(ctx context.Context, client *Client, in io.Reader, out io.Writer) error {
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var req struct {
			JSONRPC string          `json:"jsonrpc"`
			ID      json.RawMessage `json:"id"`
			Method  string          `json:"method"`
			Params  json.RawMessage `json:"params"`
		}
		decodeErr := json.Unmarshal([]byte(line), &req)
		id := bytes.TrimSpace(req.ID)
		validID := len(id) == 0 || id[0] == '"' || id[0] == '-' || (id[0] >= '0' && id[0] <= '9') || bytes.Equal(id, []byte("null"))
		if decodeErr != nil || req.JSONRPC != "2.0" || req.Method == "" || !validID {
			code, message := -32600, "invalid request"
			if decodeErr != nil && !json.Valid([]byte(line)) {
				code, message = -32700, "parse error"
			}
			var errID any = req.ID
			if !validID || decodeErr != nil {
				errID = nil
			}
			if err := writeMCPLine(out, map[string]any{
				"jsonrpc": "2.0", "id": errID,
				"error": map[string]any{"code": code, "message": message},
			}); err != nil {
				return err
			}
			continue
		}
		// JSON-RPC 2.0 notifications omit `id` (or use `notifications/*` with null id) and expect no response.
		if len(id) == 0 || (bytes.Equal(id, []byte("null")) && strings.HasPrefix(req.Method, "notifications/")) {
			continue
		}

		// Pre-measure actual serialized echoed request ID + minimum envelope (including trailing \n) before work.
		// Never truncate MCP 2024-11-05 request IDs on protocol errors.
		minEnvelopeBytes, measureErr := measureMCPMinEnvelopeBytes(req.ID)
		if measureErr != nil || minEnvelopeBytes+mcpMinWirePayloadFloor > mcpMaxWireBytes {
			if err := writeMCPLine(out, map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"error": map[string]any{
					"code":    -32600,
					"message": "request id exceeds wire frame budget",
				},
			}); err != nil {
				return err
			}
			continue
		}

		res, rpcErr := handleMCPMethodWithID(ctx, client, req.ID, req.Method, req.Params)
		resp := map[string]any{
			"jsonrpc": "2.0",
			"id":      req.ID,
		}
		if rpcErr != nil {
			resp["error"] = rpcErr
		} else {
			resp["result"] = res
		}
		if err := writeMCPLine(out, resp); err != nil {
			return err
		}
	}
	return scanner.Err()
}

func handleMCPMethod(ctx context.Context, client *Client, method string, params json.RawMessage) (any, map[string]any) {
	return handleMCPMethodWithID(ctx, client, json.RawMessage("null"), method, params)
}

func handleMCPMethodWithID(ctx context.Context, client *Client, reqID json.RawMessage, method string, params json.RawMessage) (any, map[string]any) {
	switch method {
	case "initialize":
		return map[string]any{
			"protocolVersion": "2024-11-05",
			"capabilities": map[string]any{
				"tools": map[string]any{},
			},
			"serverInfo": map[string]any{
				"name":    "wzyrm",
				"version": version.Normalized(),
			},
		}, nil

	case "ping":
		return map[string]any{}, nil

	case "tools/list":
		return map[string]any{"tools": mcpToolDefinitions()}, nil

	case "tools/call":
		var call struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		if err := json.Unmarshal(params, &call); err != nil {
			return nil, map[string]any{"code": -32602, "message": "invalid params"}
		}
		out, err := invokeMCPTool(ctx, client, call.Name, call.Arguments)
		if err != nil {
			return boundedToolErrorResult(reqID, err.Error()), nil
		}
		return formatMCPToolResult(reqID, out), nil

	default:
		return nil, map[string]any{"code": -32601, "message": "method not found: " + method}
	}
}

func mcpToolResultEnvelope(reqID json.RawMessage, text string, isError bool) map[string]any {
	result := map[string]any{
		"content": []map[string]any{{"type": "text", "text": text}},
	}
	if isError {
		result["isError"] = true
	}
	return map[string]any{
		"jsonrpc": "2.0",
		"id":      reqID,
		"result":  result,
	}
}

func fitsMCPWireBudget(reqID json.RawMessage, text string, isError bool, maxContent, maxWire int) bool {
	if maxContent > 0 && len(text) > maxContent {
		return false
	}
	line, err := encodeMCPLineBytes(mcpToolResultEnvelope(reqID, text, isError))
	if err != nil {
		return false
	}
	return len(line) <= maxWire
}

func boundedToolErrorResult(reqID json.RawMessage, msg string) map[string]any {
	if fitsMCPWireBudget(reqID, msg, true, mcpMaxCompactContentBytes, mcpMaxWireBytes) {
		return map[string]any{
			"isError": true,
			"content": []map[string]any{{"type": "text", "text": msg}},
		}
	}
	// Shrink error message cleanly on a UTF-8 boundary so admitted responses stay <= mcpMaxWireBytes.
	lo, hi := 0, len(msg)
	for lo < hi {
		mid := (lo + hi + 1) / 2
		cut := alignUTF8Floor(msg, mid)
		cand := msg[:cut] + "…"
		if fitsMCPWireBudget(reqID, cand, true, mcpMaxCompactContentBytes, mcpMaxWireBytes) {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	cut := alignUTF8Floor(msg, lo)
	text := msg[:cut]
	if cut < len(msg) && fitsMCPWireBudget(reqID, text+"…", true, mcpMaxCompactContentBytes, mcpMaxWireBytes) {
		text += "…"
	}
	return map[string]any{
		"isError": true,
		"content": []map[string]any{{"type": "text", "text": text}},
	}
}

func alignUTF8Floor(s string, idx int) int {
	if idx >= len(s) {
		return len(s)
	}
	if idx < 0 {
		return 0
	}
	for idx > 0 && !utf8.RuneStart(s[idx]) {
		idx--
	}
	return idx
}

func formatMCPToolResult(reqID json.RawMessage, out any) map[string]any {
	switch v := out.(type) {
	case *mcpCompactSearchResponse:
		return fitCompactSearchResult(reqID, v)
	case *mcpCompactListResponse:
		return fitCompactListResult(reqID, v)
	case *mcpFieldReadResult:
		return fitReadFieldResult(reqID, v)
	case *mcpCompactItem:
		text, err := encodeMCPCompactJSON(v)
		if err != nil {
			return boundedToolErrorResult(reqID, err.Error())
		}
		if !fitsMCPWireBudget(reqID, text, false, mcpMaxCompactContentBytes, mcpMaxWireBytes) {
			return boundedToolErrorResult(reqID, "compact item exceeds wire frame budget for request id")
		}
		return map[string]any{
			"content": []map[string]any{{"type": "text", "text": text}},
		}
	default:
		pretty, _ := json.MarshalIndent(out, "", "  ")
		return map[string]any{
			"content": []map[string]any{{"type": "text", "text": string(pretty)}},
		}
	}
}

func fitCompactSearchResult(reqID json.RawMessage, orig *mcpCompactSearchResponse) map[string]any {
	build := func(k int) (string, bool) {
		clone := *orig
		clone.Results = orig.Results[:k]
		clone.ReturnedCount = k
		if k < len(orig.Results) {
			clone.Truncated = true
			clone.Overflow = true
			clone.HasMore = true
			clone.HasOlder = true
			clone.OverflowReason = "byte_budget"
		}
		text, err := encodeMCPCompactJSON(clone)
		if err != nil {
			return "", false
		}
		return text, fitsMCPWireBudget(reqID, text, false, mcpMaxCompactContentBytes, mcpMaxWireBytes)
	}

	if text, ok := build(len(orig.Results)); ok {
		return map[string]any{"content": []map[string]any{{"type": "text", "text": text}}}
	}
	lo, hi := 0, len(orig.Results)
	var best string
	bestOK := false
	for lo <= hi {
		mid := (lo + hi) / 2
		if text, ok := build(mid); ok {
			best = text
			bestOK = true
			lo = mid + 1
		} else {
			hi = mid - 1
		}
	}
	if !bestOK {
		return boundedToolErrorResult(reqID, "search response exceeds wire frame budget")
	}
	return map[string]any{"content": []map[string]any{{"type": "text", "text": best}}}
}

func fitCompactListResult(reqID json.RawMessage, orig *mcpCompactListResponse) map[string]any {
	build := func(k int) (string, bool) {
		clone := *orig
		clone.Mode = "live_walk"
		clone.Compact = true
		clone.Items = orig.Items[:k]
		clone.ReturnedCount = k
		if k < len(orig.Items) {
			clone.HasOlder = true
			clone.Truncated = true
			clone.Overflow = true
			clone.OverflowReason = "byte_budget"
			if k > 0 {
				clone.NextBeforeID = clone.Items[k-1].ID
			} else {
				clone.NextBeforeID = ""
			}
		}
		text, err := encodeMCPCompactJSON(clone)
		if err != nil {
			return "", false
		}
		return text, fitsMCPWireBudget(reqID, text, false, mcpMaxCompactContentBytes, mcpMaxWireBytes)
	}

	if text, ok := build(len(orig.Items)); ok {
		return map[string]any{"content": []map[string]any{{"type": "text", "text": text}}}
	}
	lo, hi := 0, len(orig.Items)
	var best string
	bestOK := false
	for lo <= hi {
		mid := (lo + hi) / 2
		if text, ok := build(mid); ok {
			best = text
			bestOK = true
			lo = mid + 1
		} else {
			hi = mid - 1
		}
	}
	if !bestOK {
		return boundedToolErrorResult(reqID, "list response exceeds wire frame budget")
	}
	return map[string]any{"content": []map[string]any{{"type": "text", "text": best}}}
}

func fitReadFieldResult(reqID json.RawMessage, orig *mcpFieldReadResult) map[string]any {
	build := func(cutBytes int) (string, int, bool) {
		clone := *orig
		cut := alignUTF8Floor(orig.Text, cutBytes)
		if cut < len(orig.Text) {
			clone.Text = orig.Text[:cut]
			clone.ReturnedBytes = cut
			clone.NextOffset = orig.Offset + cut
			clone.HasMore = true
			clone.Partial = true
		}
		text, err := encodeMCPCompactJSON(clone)
		if err != nil {
			return "", 0, false
		}
		return text, cut, fitsMCPWireBudget(reqID, text, false, mcpMaxCompactContentBytes, mcpMaxWireBytes)
	}

	if text, _, ok := build(len(orig.Text)); ok {
		return map[string]any{"content": []map[string]any{{"type": "text", "text": text}}}
	}
	if len(orig.Text) == 0 {
		return boundedToolErrorResult(reqID, "read_field response exceeds wire frame budget")
	}

	lo, hi := 1, len(orig.Text)
	var best string
	bestCut := 0
	for lo <= hi {
		mid := (lo + hi) / 2
		text, cut, ok := build(mid)
		if ok && cut > 0 {
			best = text
			bestCut = cut
			lo = mid + 1
		} else if !ok {
			hi = mid - 1
		} else {
			// mid landed inside first multi-byte rune; advance past first rune.
			_, firstRuneLen := utf8.DecodeRuneInString(orig.Text)
			if firstRuneLen <= mid {
				lo = mid + 1
			} else {
				lo = firstRuneLen
			}
		}
	}
	// Never emit a zero-progress has_more: true loop if not even one UTF-8 scalar fits.
	if bestCut == 0 {
		return boundedToolErrorResult(reqID, "framing budget too small for forward progress on read_field")
	}
	return map[string]any{"content": []map[string]any{{"type": "text", "text": best}}}
}

func mcpToolDefinitions() []map[string]any {
	return []map[string]any{
		{
			"name":        "list_channels",
			"description": "List all channels and standalone threads in wzyrm.",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			"name":        "search_items",
			"description": "Search items across all wzyrm channels using full-text and structured filters (type:image,video,audio,link,file,note in:#channel tag:name domain:example.com from:device pinned:true after:YYYY-MM-DD). Defaults to compact whole-row descriptors omitting large text/waveforms; follow up with read_field for exact text.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query":   map[string]any{"type": "string", "description": "Structured/FTS query string"},
					"limit":   map[string]any{"type": "integer", "description": "Max results (default 20 compact, max 200)"},
					"sort":    map[string]any{"type": "string", "description": "Optional sort: relevance, newest, oldest"},
					"compact": map[string]any{"type": "boolean", "description": "Return bounded compact whole-row descriptors (default true)"},
				},
				"required": []string{"query"},
			},
		},
		{
			"name":        "get_channel_items",
			"description": "List posts and their attachments (filename and content_url) in a channel, thread or global lens. Compact mode (default true) returns a bounded mode:\"live_walk\" envelope.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"channel":       map[string]any{"type": "string", "description": "Channel slug or ID (omit for global view)"},
					"thread_id":     map[string]any{"type": "string", "description": "Optional thread ID"},
					"thread":        map[string]any{"type": "string", "description": "Standalone thread title in channel, case insensitive. Omit thread_id."},
					"include_paths": map[string]any{"type": "boolean", "description": "Include local_path for attachments on the hub computer. Use content_url from other devices."},
					"lens":          map[string]any{"type": "string", "description": "Optional lens: media, image, video, audio, link, file, pinned"},
					"limit":         map[string]any{"type": "integer"},
					"before_id":     map[string]any{"type": "string", "description": "Optional ULID cursor for live_walk paging to older posts"},
					"after_id":      map[string]any{"type": "string", "description": "Optional ULID cursor for live_walk paging to newer posts"},
					"compact":       map[string]any{"type": "boolean", "description": "Return bounded live_walk compact descriptors (default true)"},
				},
			},
		},
		{
			"name":        "read_field",
			"description": "Read an exact UTF-8 byte window from one of the 4 whitelisted text columns (items.body, link_embeds.article_text, link_embeds.article_markdown, attachments.extracted_text). Guarded pre-load by octet_length <= 512 KiB; requires expected_field_sha256 on continuations (offset > 0).",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"field":                 map[string]any{"type": "string", "description": "Whitelisted column: items.body, link_embeds.article_text, link_embeds.article_markdown, or attachments.extracted_text"},
					"item_id":               map[string]any{"type": "string", "description": "Item ID (required for items.body; optional parent check for link/attachment reads)"},
					"link_id":               map[string]any{"type": "string", "description": "Link embed ID (for link_embeds.article_text or link_embeds.article_markdown)"},
					"attachment_id":         map[string]any{"type": "string", "description": "Attachment ID (for attachments.extracted_text)"},
					"child_id":              map[string]any{"type": "string", "description": "Alias for link_id or attachment_id"},
					"offset":                map[string]any{"type": "integer", "description": "UTF-8 scalar byte offset (default 0)"},
					"max_bytes":             map[string]any{"type": "integer", "description": "Max UTF-8 bytes per slice (4..65536, default 16384)"},
					"expected_field_sha256": map[string]any{"type": "string", "description": "Expected full-field SHA-256 hex digest (required when offset > 0)"},
				},
				"required": []string{"field"},
			},
		},
		{
			"name":        "get_item",
			"description": "Fetch details of a single item including attachments, links, tags, and refs (set compact:true for bounded field sizes without dumping large text).",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id":      map[string]any{"type": "string"},
					"compact": map[string]any{"type": "boolean", "description": "Return compact descriptor with field octet lengths (default false)"},
				},
				"required": []string{"id"},
			},
		},
		{
			"name":        "post_item",
			"description": "Post a note, link, or cross-channel collection (via ref_item_ids) into a channel or thread.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"channel":      map[string]any{"type": "string", "description": "Target channel slug or ID"},
					"thread_id":    map[string]any{"type": "string"},
					"body":         map[string]any{"type": "string"},
					"tags":         map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"ref_item_ids": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Existing item IDs to embed as live cross-channel reference cards"},
					"author_name":  map[string]any{"type": "string", "description": "Agent display name"},
				},
				"required": []string{"channel"},
			},
		},
		{
			"name":        "tag_item",
			"description": "Add or remove tags on an existing item.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"item_id": map[string]any{"type": "string"},
					"add":     map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"remove":  map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				},
				"required": []string{"item_id"},
			},
		},
	}
}

func validateMCPArguments(name string, args map[string]any) error {
	for _, def := range mcpToolDefinitions() {
		if def["name"] != name {
			continue
		}
		schema := def["inputSchema"].(map[string]any)
		required, _ := schema["required"].([]string)
		for _, key := range required {
			if _, ok := args[key]; !ok {
				return fmt.Errorf("%s is required", key)
			}
		}
		for key, prop := range schema["properties"].(map[string]any) {
			value, present := args[key]
			if !present {
				continue
			}
			switch prop.(map[string]any)["type"] {
			case "string":
				if _, ok := value.(string); !ok {
					return fmt.Errorf("%s must be a string", key)
				}
			case "integer":
				if v, ok := value.(float64); !ok || v != float64(int(v)) {
					return fmt.Errorf("%s must be an integer", key)
				}
			case "boolean":
				if _, ok := value.(bool); !ok {
					return fmt.Errorf("%s must be a boolean", key)
				}
			case "array":
				values, ok := value.([]any)
				if !ok {
					return fmt.Errorf("%s must be an array of strings", key)
				}
				for _, v := range values {
					if _, ok := v.(string); !ok {
						return fmt.Errorf("%s must contain only strings", key)
					}
				}
			}
		}
		return nil
	}
	return fmt.Errorf("unknown tool %q", name)
}

func isMCPWhitelistedField(field string) bool {
	switch field {
	case "items.body", "link_embeds.article_text", "link_embeds.article_markdown", "attachments.extracted_text":
		return true
	default:
		return false
	}
}

func mcpBoolArg(args map[string]any, key string, defaultVal bool) bool {
	if v, ok := args[key].(bool); ok {
		return v
	}
	return defaultVal
}

func invokeMCPTool(ctx context.Context, client *Client, name string, args map[string]any) (any, error) {
	if err := validateMCPArguments(name, args); err != nil {
		return nil, err
	}
	strArg := func(k string) string {
		if v, ok := args[k].(string); ok {
			return v
		}
		return ""
	}
	intArg := func(k string) (int, bool) {
		if v, ok := args[k].(float64); ok {
			return int(v), true
		}
		return 0, false
	}
	strSliceArg := func(k string) []string {
		raw, ok := args[k].([]any)
		if !ok {
			return nil
		}
		out := make([]string, 0, len(raw))
		for _, v := range raw {
			if s, ok := v.(string); ok && s != "" {
				out = append(out, s)
			}
		}
		return out
	}

	switch name {
	case "list_channels":
		var chs []model.Channel
		err := client.doJSON(ctx, http.MethodGet, "/api/v1/channels", nil, &chs)
		return chs, err

	case "search_items":
		q := strArg("query")
		compact := mcpBoolArg(args, "compact", true)
		limit := 40
		if compact {
			limit = 20
		}
		if v, ok := intArg("limit"); ok && v > 0 {
			limit = min(v, 200)
		}
		vals := url.Values{}
		vals.Set("q", q)
		vals.Set("limit", fmt.Sprintf("%d", limit))
		if sort := strings.TrimSpace(strArg("sort")); sort != "" {
			vals.Set("sort", sort)
		}
		if !compact {
			var res map[string]any
			path := "/api/v1/search?" + vals.Encode()
			return res, client.doJSON(ctx, http.MethodGet, path, nil, &res)
		}
		vals.Set("compact", "1")
		path := "/api/v1/search?" + vals.Encode()
		var raw json.RawMessage
		if err := client.doJSONLimit(ctx, http.MethodGet, path, nil, &raw, mcpMaxUpstreamCompactBytes); err != nil {
			return nil, err
		}
		return decodeCompactSearchResponse(q, raw)

	case "get_channel_items":
		ch := strings.TrimPrefix(strArg("channel"), "#")
		compact := mcpBoolArg(args, "compact", true)
		vals := url.Values{}
		if thread := strArg("thread"); thread != "" {
			if strArg("thread_id") != "" {
				return nil, fmt.Errorf("specify thread or thread_id, not both")
			}
			id, err := resolveThread(ctx, client, ch, thread)
			if err != nil {
				return nil, err
			}
			vals.Set("thread_id", id)
		} else if tid := strArg("thread_id"); tid != "" {
			vals.Set("thread_id", tid)
		}
		if include, _ := args["include_paths"].(bool); include {
			vals.Set("include_paths", "true")
		}
		if lens := strArg("lens"); lens != "" {
			vals.Set("lens", lens)
		}
		if beforeID := strings.TrimSpace(strArg("before_id")); beforeID != "" {
			vals.Set("before_id", beforeID)
		}
		if afterID := strings.TrimSpace(strArg("after_id")); afterID != "" {
			vals.Set("after_id", afterID)
		}
		if v, ok := intArg("limit"); ok && v > 0 {
			vals.Set("limit", fmt.Sprintf("%d", min(v, 200)))
		} else if compact {
			vals.Set("limit", "20")
		}
		path := "/api/v1/items"
		if ch != "" {
			path = "/api/v1/channels/" + url.PathEscape(ch) + "/items"
		}
		if !compact {
			if enc := vals.Encode(); enc != "" {
				path += "?" + enc
			}
			var items []model.Item
			err := client.doJSON(ctx, http.MethodGet, path, nil, &items)
			return items, err
		}
		vals.Set("compact", "1")
		path += "?" + vals.Encode()
		var raw json.RawMessage
		if err := client.doJSONLimit(ctx, http.MethodGet, path, nil, &raw, mcpMaxUpstreamCompactBytes); err != nil {
			return nil, err
		}
		return decodeCompactListResponse(raw)

	case "read_field":
		field := strings.TrimSpace(strArg("field"))
		if !isMCPWhitelistedField(field) {
			return nil, fmt.Errorf("invalid_field: %q must be one of items.body, link_embeds.article_text, link_embeds.article_markdown, attachments.extracted_text", field)
		}
		itemID := strings.TrimSpace(strArg("item_id"))
		linkID := strings.TrimSpace(strArg("link_id"))
		attID := strings.TrimSpace(strArg("attachment_id"))
		childID := strings.TrimSpace(strArg("child_id"))
		offset, _ := intArg("offset")
		maxBytes, _ := intArg("max_bytes")
		expectedSHA := strings.TrimSpace(strArg("expected_field_sha256"))
		if offset < 0 {
			return nil, fmt.Errorf("offset must be >= 0")
		}
		if maxBytes < 0 || (maxBytes > 0 && maxBytes < utf8.UTFMax) {
			return nil, fmt.Errorf("max_bytes must be 0 or >= %d", utf8.UTFMax)
		}
		if offset > 0 && expectedSHA == "" {
			return nil, fmt.Errorf("expected_field_sha256 is required when offset > 0")
		}
		switch field {
		case "items.body":
			if itemID == "" {
				return nil, fmt.Errorf("item_id is required for items.body")
			}
		case "link_embeds.article_text", "link_embeds.article_markdown":
			if linkID == "" && childID == "" {
				return nil, fmt.Errorf("link_id or child_id is required for %s", field)
			}
		case "attachments.extracted_text":
			if attID == "" && childID == "" {
				return nil, fmt.Errorf("attachment_id or child_id is required for %s", field)
			}
		}

		reqPayload := map[string]any{
			"requests": []map[string]any{{
				"field":                 field,
				"item_id":               itemID,
				"link_id":               linkID,
				"attachment_id":         attID,
				"child_id":              childID,
				"offset":                offset,
				"max_bytes":             maxBytes,
				"expected_field_sha256": expectedSHA,
			}},
		}
		var resp mcpFieldReadResponse
		if err := client.doJSONLimit(ctx, http.MethodPost, "/api/v1/fields/read", reqPayload, &resp, mcpMaxUpstreamCompactBytes); err != nil {
			return nil, err
		}
		if len(resp.Results) == 0 {
			return nil, fmt.Errorf("empty fields/read response")
		}
		result := resp.Results[0]
		return &result, nil

	case "get_item":
		id := strings.TrimSpace(strArg("id"))
		if id == "" {
			return nil, fmt.Errorf("id is required")
		}
		if mcpBoolArg(args, "compact", false) {
			var raw json.RawMessage
			if err := client.doJSONLimit(ctx, http.MethodGet, "/api/v1/items/"+url.PathEscape(id)+"?compact=1", nil, &raw, mcpMaxUpstreamCompactBytes); err != nil {
				return nil, err
			}
			var probe struct {
				BodyOctets int    `json:"body_octets"`
				Body       string `json:"body"`
			}
			_ = json.Unmarshal(raw, &probe)
			if probe.Body != "" && probe.BodyOctets == 0 {
				var legacy model.Item
				if err := json.Unmarshal(raw, &legacy); err != nil {
					return nil, err
				}
				ci := compactItemFromModel(legacy)
				return &ci, nil
			}
			var ci mcpCompactItem
			if err := json.Unmarshal(raw, &ci); err != nil {
				return nil, err
			}
			return &ci, nil
		}
		var item model.Item
		return item, client.doJSON(ctx, http.MethodGet, "/api/v1/items/"+url.PathEscape(id), nil, &item)

	case "post_item":
		ch := strings.TrimPrefix(strArg("channel"), "#")
		if ch == "" {
			return nil, fmt.Errorf("channel is required")
		}
		authorName := strArg("author_name")
		if authorName == "" {
			authorName = "mcp-agent"
		}
		payload := map[string]any{
			"body":         strArg("body"),
			"author_kind":  "agent",
			"author_name":  authorName,
			"tags":         strSliceArg("tags"),
			"ref_item_ids": strSliceArg("ref_item_ids"),
		}
		if tid := strArg("thread_id"); tid != "" {
			payload["thread_id"] = tid
		}
		var item model.Item
		return item, client.doJSON(ctx, http.MethodPost, "/api/v1/channels/"+url.PathEscape(ch)+"/items", payload, &item)

	case "tag_item":
		id := strings.TrimSpace(strArg("item_id"))
		if id == "" {
			return nil, fmt.Errorf("item_id is required")
		}
		var item model.Item
		return item, client.doJSON(ctx, http.MethodPost, "/api/v1/items/"+url.PathEscape(id)+"/tags", map[string]any{
			"add":    strSliceArg("add"),
			"remove": strSliceArg("remove"),
			"source": "plugin",
		}, &item)

	default:
		return nil, fmt.Errorf("unknown tool %q", name)
	}
}

func decodeCompactSearchResponse(query string, raw json.RawMessage) (*mcpCompactSearchResponse, error) {
	var probe struct {
		Compact bool `json:"compact"`
	}
	if err := json.Unmarshal(raw, &probe); err != nil {
		return nil, err
	}
	if probe.Compact {
		var resp mcpCompactSearchResponse
		if err := json.Unmarshal(raw, &resp); err != nil {
			return nil, err
		}
		if resp.Results == nil {
			resp.Results = []mcpCompactItem{}
		}
		return &resp, nil
	}
	// Legacy hub fallback: project full model.Item results into bounded compact descriptors client-side.
	var legacy struct {
		Query      string       `json:"query"`
		Results    []model.Item `json:"results"`
		TotalCount int          `json:"total_count"`
		HasOlder   bool         `json:"has_older"`
		HasMore    bool         `json:"has_more"`
		HasNewer   bool         `json:"has_newer"`
		Indexing   bool         `json:"indexing"`
	}
	if err := json.Unmarshal(raw, &legacy); err != nil {
		return nil, err
	}
	items := make([]mcpCompactItem, 0, len(legacy.Results))
	for _, it := range legacy.Results {
		items = append(items, compactItemFromModel(it))
	}
	more := legacy.HasMore || legacy.HasOlder || legacy.TotalCount > len(items)
	resp := &mcpCompactSearchResponse{
		Query:         query,
		Compact:       true,
		Mode:          "ranked_top_k",
		Results:       items,
		ReturnedCount: len(items),
		TotalCount:    legacy.TotalCount,
		HasOlder:      more,
		HasMore:       more,
		HasNewer:      legacy.HasNewer,
		Truncated:     more,
		Overflow:      more,
		Indexing:      legacy.Indexing,
	}
	if more {
		resp.OverflowReason = "result_limit"
	}
	return resp, nil
}

func decodeCompactListResponse(raw json.RawMessage) (*mcpCompactListResponse, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) > 0 && trimmed[0] == '[' {
		var legacy []model.Item
		if err := json.Unmarshal(trimmed, &legacy); err != nil {
			return nil, err
		}
		items := make([]mcpCompactItem, 0, len(legacy))
		for _, it := range legacy {
			items = append(items, compactItemFromModel(it))
		}
		return &mcpCompactListResponse{
			Mode:          "live_walk",
			Compact:       true,
			Items:         items,
			ReturnedCount: len(items),
			TotalCount:    len(items),
		}, nil
	}
	var resp mcpCompactListResponse
	if err := json.Unmarshal(trimmed, &resp); err != nil {
		return nil, err
	}
	if resp.Mode == "" {
		resp.Mode = "live_walk"
	}
	resp.Compact = true
	if resp.Items == nil {
		resp.Items = []mcpCompactItem{}
	}
	return &resp, nil
}

func compactItemFromModel(it model.Item) mcpCompactItem {
	bodyPreview, bodyTrunc := trimUTF8Bytes(it.Body, 280)
	ci := mcpCompactItem{
		ID:                   it.ID,
		Seq:                  it.Seq,
		ChannelID:            it.ChannelID,
		ChannelSlug:          it.ChannelSlug,
		ThreadID:             it.ThreadID,
		AuthorKind:           it.AuthorKind,
		AuthorName:           it.AuthorName,
		SourceDevice:         it.SourceDevice,
		BodyPreview:          bodyPreview,
		BodyOctets:           len(it.Body),
		BodyTruncated:        bodyTrunc,
		Pinned:               it.Pinned,
		CreatedAt:            it.CreatedAt,
		UpdatedAt:            it.UpdatedAt,
		ReplyThreadID:        it.ReplyThreadID,
		ReplyCount:           it.ReplyCount,
		MatchedAttachmentIDs: it.MatchedAttachmentIDs,
	}
	for _, tg := range it.Tags {
		ci.Tags = append(ci.Tags, tg.Name)
	}
	for _, att := range it.Attachments {
		ca := mcpCompactAttachment{
			ID:                  att.ID,
			ItemID:              att.ItemID,
			Kind:                att.Kind,
			Filename:            att.Filename,
			MimeType:            att.MimeType,
			SizeBytes:           att.SizeBytes,
			Width:               att.Width,
			Height:              att.Height,
			DurationMs:          att.DurationMs,
			ContentURL:          att.ContentURL,
			LocalPath:           att.LocalPath,
			SourceOffline:       att.SourceOffline,
			ExtractedTextOctets: len(att.ExtractedText),
			HasExtractedText:    len(att.ExtractedText) > 0,
			WaveformOmitted:     len(att.Waveform) > 0,
		}
		for _, tg := range att.Tags {
			ca.Tags = append(ca.Tags, tg.Name)
		}
		ci.Attachments = append(ci.Attachments, ca)
	}
	for _, lk := range it.Links {
		title, _ := trimUTF8Bytes(lk.Title, 200)
		desc, _ := trimUTF8Bytes(lk.Description, 200)
		ci.Links = append(ci.Links, mcpCompactLink{
			ID:                    lk.ID,
			ItemID:                lk.ItemID,
			URL:                   lk.URL,
			CanonicalURL:          lk.CanonicalURL,
			Domain:                lk.Domain,
			Title:                 title,
			DescriptionPreview:    desc,
			Status:                lk.Status,
			ArticleTextOctets:     len(lk.ArticleText),
			ArticleMarkdownOctets: len(lk.ArticleMarkdown),
			HasArticleText:        len(lk.ArticleText) > 0,
			HasArticleMarkdown:    len(lk.ArticleMarkdown) > 0,
		})
	}
	for _, ref := range it.Refs {
		cr := mcpCompactRef{
			SourceItemID: ref.SourceItemID,
			TargetItemID: ref.TargetItemID,
			Relation:     ref.Relation,
			Position:     ref.Position,
		}
		if ref.Target != nil {
			cr.TargetChannelSlug = ref.Target.ChannelSlug
			cr.TargetBodyPreview, _ = trimUTF8Bytes(ref.Target.Body, 160)
		}
		ci.Refs = append(ci.Refs, cr)
	}
	if it.MatchContext != nil {
		snippet, _ := trimUTF8Bytes(it.MatchContext.Snippet, 320)
		// Legacy hub did not verify full-field attribution; report honestly as post_match_only.
		ci.Match = &mcpCompactMatch{
			Scope:     "post_match_only",
			Source:    it.MatchContext.Source,
			ItemID:    it.ID,
			Label:     it.MatchContext.Label,
			Snippet:   snippet,
			Unchecked: true,
		}
	}
	return ci
}

func trimUTF8Bytes(s string, maxBytes int) (string, bool) {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s, false
	}
	cut := alignUTF8Floor(s, maxBytes)
	return s[:cut], true
}
