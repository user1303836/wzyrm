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

	"github.com/user1303836/wzyrm/internal/model"
	"github.com/user1303836/wzyrm/internal/version"
)

// runMCPServer implements a clean, zero-dependency stdio JSON-RPC 2.0 MCP server
// wrapping wzyrm's REST API so external agents (Claude Code, Antigravity, Cursor, Hermes)
// can navigate channels, search media/links/notes, tag items, and assemble cross-channel collections.
func runMCPServer(ctx context.Context, client *Client) error {
	return runMCPServerRW(ctx, client, os.Stdin, os.Stdout)
}

func runMCPServerRW(ctx context.Context, client *Client, in io.Reader, out io.Writer) error {
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	enc := json.NewEncoder(out)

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
			if !validID || decodeErr != nil {
				req.ID = nil
			}
			if err := enc.Encode(map[string]any{
				"jsonrpc": "2.0", "id": req.ID,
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

		res, rpcErr := handleMCPMethod(ctx, client, req.Method, req.Params)
		resp := map[string]any{
			"jsonrpc": "2.0",
			"id":      req.ID,
		}
		if rpcErr != nil {
			resp["error"] = rpcErr
		} else {
			resp["result"] = res
		}
		if err := enc.Encode(resp); err != nil {
			return err
		}
	}
	return scanner.Err()
}

func handleMCPMethod(ctx context.Context, client *Client, method string, params json.RawMessage) (any, map[string]any) {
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
			return map[string]any{
				"isError": true,
				"content": []map[string]any{{"type": "text", "text": err.Error()}},
			}, nil
		}
		pretty, _ := json.MarshalIndent(out, "", "  ")
		return map[string]any{
			"content": []map[string]any{{"type": "text", "text": string(pretty)}},
		}, nil

	default:
		return nil, map[string]any{"code": -32601, "message": "method not found: " + method}
	}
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
			"description": "Search items across all wzyrm channels using full-text and structured filters (type:image,video,audio,link,file,note in:#channel tag:name domain:example.com from:device pinned:true after:YYYY-MM-DD).",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query": map[string]any{"type": "string", "description": "Structured/FTS query string"},
					"limit": map[string]any{"type": "integer", "description": "Max results (default 40)"},
				},
				"required": []string{"query"},
			},
		},
		{
			"name":        "get_channel_items",
			"description": "List posts and their attachments (filename and content_url) in a channel, thread or global lens.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"channel":       map[string]any{"type": "string", "description": "Channel slug or ID (omit for global view)"},
					"thread_id":     map[string]any{"type": "string", "description": "Optional thread ID"},
					"thread":        map[string]any{"type": "string", "description": "Standalone thread title in channel, case insensitive. Omit thread_id."},
					"include_paths": map[string]any{"type": "boolean", "description": "Include local_path for attachments on the hub computer. Use content_url from other devices."},
					"lens":          map[string]any{"type": "string", "description": "Optional lens: media, image, video, audio, link, file, pinned"},
					"limit":         map[string]any{"type": "integer"},
				},
			},
		},
		{
			"name":        "get_item",
			"description": "Fetch full hydrated details of a single item including attachments, links, tags, and refs.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id": map[string]any{"type": "string"},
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
		limit := 40
		if v, ok := args["limit"].(float64); ok && v > 0 {
			limit = int(v)
		}
		var res map[string]any
		path := fmt.Sprintf("/api/v1/search?q=%s&limit=%d", url.QueryEscape(q), limit)
		return res, client.doJSON(ctx, http.MethodGet, path, nil, &res)

	case "get_channel_items":
		ch := strings.TrimPrefix(strArg("channel"), "#")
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
		if v, ok := args["limit"].(float64); ok && v > 0 {
			vals.Set("limit", fmt.Sprintf("%d", int(v)))
		}
		path := "/api/v1/items"
		if ch != "" {
			path = "/api/v1/channels/" + url.PathEscape(ch) + "/items"
		}
		if enc := vals.Encode(); enc != "" {
			path += "?" + enc
		}
		var items []model.Item
		err := client.doJSON(ctx, http.MethodGet, path, nil, &items)
		return items, err

	case "get_item":
		id := strings.TrimSpace(strArg("id"))
		if id == "" {
			return nil, fmt.Errorf("id is required")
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
