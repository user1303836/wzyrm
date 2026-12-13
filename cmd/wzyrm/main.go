package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/user1303836/wzyrm/internal/model"
)

type multiFlag []string

func (m *multiFlag) String() string     { return strings.Join(*m, ",") }
func (m *multiFlag) Set(v string) error { *m = append(*m, v); return nil }

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	baseURL := envOr("WZYRM_URL", "http://127.0.0.1:7433")
	token := os.Getenv("WZYRM_TOKEN")
	device := os.Getenv("WZYRM_DEVICE")
	jsonOut := false

	// Parse leading global flags before subcommand
	args := os.Args[1:]
	for len(args) > 0 {
		switch {
		case args[0] == "--json":
			jsonOut = true
			args = args[1:]
		case args[0] == "--url" && len(args) > 1:
			baseURL = args[1]
			args = args[2:]
		case args[0] == "--token" && len(args) > 1:
			token = args[1]
			args = args[2:]
		case args[0] == "--device" && len(args) > 1:
			device = args[1]
			args = args[2:]
		default:
			goto dispatch
		}
	}

dispatch:
	if len(args) == 0 {
		printUsage()
		os.Exit(0)
	}

	client := NewClient(baseURL, token, device)
	cmd, rest := args[0], args[1:]

	var err error
	switch cmd {
	case "setup":
		err = cmdSetup(ctx, client, rest, jsonOut)
	case "doctor":
		err = cmdDoctor(ctx, client, rest, jsonOut)
	case "ls":
		err = cmdLS(ctx, client, rest, jsonOut)
	case "post":
		err = cmdPost(ctx, client, rest, jsonOut)
	case "search":
		err = cmdSearch(ctx, client, rest, jsonOut)
	case "get":
		err = cmdGet(ctx, client, rest, jsonOut)
	case "tag":
		err = cmdTag(ctx, client, rest, jsonOut)
	case "ref":
		err = cmdRef(ctx, client, rest, jsonOut)
	case "channel":
		err = cmdChannel(ctx, client, rest, jsonOut)
	case "thread":
		err = cmdThread(ctx, client, rest, jsonOut)
	case "watch":
		err = cmdWatch(ctx, client, rest)
	case "token":
		err = cmdToken(ctx, client, rest, jsonOut)
	case "export":
		err = cmdExport(ctx, client, rest)
	case "mcp":
		err = runMCPServer(ctx, client)
	case "help", "-h", "--help":
		printUsage()
		return
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", cmd)
		printUsage()
		os.Exit(1)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Print(`wzyrm — personal channel inbox & media locker CLI (the z is silent)

Usage:
  wzyrm [--json] [--url URL] [--token TOKEN] <command> [args]

Commands:
  setup [--enable-serve] [--install-ytdlp]  Guided setup (creates config, checks Tailscale, optionally installs yt-dlp)
  doctor                              Check data dir, storage permissions, hub reachability, ffmpeg & Tailscale
  ls [channel]                        List channels, or recent items in a channel
  post <#channel> [body] [flags]      Post text, links, uploaded/CoW/linked files, or refs
  search <query>                      Search across all channels (supports type:, in:, tag:, domain:, from:)
  get <item-id> [--download dir]      Fetch an item (and optionally download attachments)
  tag <item-id> +tag1 -tag2           Add or remove tags on an item
  ref <#channel> <id1> <id2>...       Create a live cross-channel reference collection
  channel <ls|create|rm>              Manage channels
  thread <ls|create>                  Manage standalone and reply threads
  watch [--channel slug] [--since N]  Stream real-time NDJSON events over WebSocket
  token <ls|create|revoke>            Manage scoped API tokens (for agents/Hermes/plugins)
  export <out-dir> [--channel slug]   Export channels to Obsidian-friendly Markdown + files
  mcp                                 Run stdio MCP server for external agents
`)
}

func cmdLS(ctx context.Context, c *Client, args []string, jsonOut bool) error {
	fs := flag.NewFlagSet("ls", flag.ExitOnError)
	lens := fs.String("lens", "", "Global/channel lens: media|image|video|audio|link|file|pinned")
	limit := fs.Int("limit", 30, "Max items")
	jsonFlag := fs.Bool("json", jsonOut, "JSON output")
	_ = fs.Parse(args)

	if fs.NArg() == 0 && *lens == "" {
		var chs []model.Channel
		if err := c.doJSON(ctx, http.MethodGet, "/api/v1/channels", nil, &chs); err != nil {
			return err
		}
		if *jsonFlag {
			return printJSON(chs)
		}
		for _, ch := range chs {
			fmt.Printf("#%-18s (%d items)  [%s]\n", ch.Slug, ch.ItemCount, ch.Kind)
			for _, th := range ch.Threads {
				fmt.Printf("  └─ %-16s (%d)  id=%s\n", th.Title, th.ItemCount, th.ID)
			}
		}
		return nil
	}

	path := fmt.Sprintf("/api/v1/items?limit=%d", *limit)
	if fs.NArg() > 0 {
		ch := strings.TrimPrefix(fs.Arg(0), "#")
		path = fmt.Sprintf("/api/v1/channels/%s/items?limit=%d", url.PathEscape(ch), *limit)
	}
	if *lens != "" {
		path += "&lens=" + url.QueryEscape(*lens)
	}
	var items []model.Item
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &items); err != nil {
		return err
	}
	if *jsonFlag {
		return printJSON(items)
	}
	printItemsTable(items)
	return nil
}

func cmdPost(ctx context.Context, c *Client, args []string, jsonOut bool) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: wzyrm post <#channel> [body] [--file path] [--local path] [--link path] [--tag tag] [--thread id] [--ref id]")
	}
	chSlug := strings.TrimPrefix(args[0], "#")
	fs := flag.NewFlagSet("post", flag.ExitOnError)
	var files, locals, links, tags, refs multiFlag
	fs.Var(&files, "file", "Upload file via chunked stream (repeatable)")
	fs.Var(&locals, "local", "Ingest local hub file via CoW clone (repeatable)")
	fs.Var(&links, "link", "Reference huge external file without copying (repeatable)")
	fs.Var(&tags, "tag", "Attach tag (repeatable)")
	fs.Var(&refs, "ref", "Embed existing item ID as live reference (repeatable)")
	threadID := fs.String("thread", "", "Target thread ID")
	authorKind := fs.String("author-kind", "user", "Author kind: user|agent|plugin|webhook")
	authorName := fs.String("author-name", "", "Author name")
	pinned := fs.Bool("pin", false, "Pin item (exempt from channel TTL)")
	jsonFlag := fs.Bool("json", jsonOut, "JSON output")
	_ = fs.Parse(args[1:])

	body := strings.Join(fs.Args(), " ")
	if body == "-" || (body == "" && len(files) == 0 && len(locals) == 0 && len(links) == 0 && len(refs) == 0 && isStdinPiped()) {
		b, err := io.ReadAll(os.Stdin)
		if err != nil {
			return err
		}
		body = strings.TrimRight(string(b), "\r\n")
	}

	var uploadIDs []string
	for _, fp := range files {
		sess, err := c.UploadFileChunked(ctx, fp)
		if err != nil {
			return fmt.Errorf("upload %s: %w", fp, err)
		}
		uploadIDs = append(uploadIDs, sess.ID)
	}

	payload := map[string]any{
		"body":         body,
		"author_kind":  *authorKind,
		"author_name":  *authorName,
		"pinned":       *pinned,
		"tags":         []string(tags),
		"upload_ids":   uploadIDs,
		"local_paths":  []string(locals),
		"linked_paths": []string(links),
		"ref_item_ids": []string(refs),
	}
	if *threadID != "" {
		payload["thread_id"] = *threadID
	}

	var item model.Item
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/channels/"+url.PathEscape(chSlug)+"/items", payload, &item); err != nil {
		return err
	}
	if *jsonFlag {
		return printJSON(item)
	}
	fmt.Printf("posted %s -> #%s (%d attachments, %d links)\n", item.ID, item.ChannelSlug, len(item.Attachments), len(item.Links))
	return nil
}

func cmdSearch(ctx context.Context, c *Client, args []string, jsonOut bool) error {
	fs := flag.NewFlagSet("search", flag.ExitOnError)
	limit := fs.Int("limit", 40, "Max results")
	jsonFlag := fs.Bool("json", jsonOut, "JSON output")
	_ = fs.Parse(args)
	q := strings.Join(fs.Args(), " ")
	if strings.TrimSpace(q) == "" {
		return fmt.Errorf("search query required")
	}
	var res struct {
		Query   string       `json:"query"`
		Results []model.Item `json:"results"`
	}
	path := fmt.Sprintf("/api/v1/search?q=%s&limit=%d", url.QueryEscape(q), *limit)
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &res); err != nil {
		return err
	}
	if *jsonFlag {
		return printJSON(res.Results)
	}
	printItemsTable(res.Results)
	return nil
}

func cmdGet(ctx context.Context, c *Client, args []string, jsonOut bool) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: wzyrm get <item-id> [--download dir]")
	}
	id := args[0]
	fs := flag.NewFlagSet("get", flag.ExitOnError)
	dlDir := fs.String("download", "", "Download attachments into directory")
	jsonFlag := fs.Bool("json", jsonOut, "JSON output")
	_ = fs.Parse(args[1:])

	var item model.Item
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/items/"+url.PathEscape(id), nil, &item); err != nil {
		return err
	}
	if *dlDir != "" {
		for _, att := range item.Attachments {
			p, err := c.DownloadAttachment(ctx, att, *dlDir)
			if err != nil {
				return err
			}
			if !*jsonFlag {
				fmt.Printf("downloaded %s\n", p)
			}
		}
	}
	if *jsonFlag {
		return printJSON(item)
	}
	printItemsTable([]model.Item{item})
	return nil
}

func cmdTag(ctx context.Context, c *Client, args []string, jsonOut bool) error {
	if len(args) < 2 {
		return fmt.Errorf("usage: wzyrm tag <item-id> +tag1 -tag2")
	}
	id := args[0]
	var add, rem []string
	for _, tok := range args[1:] {
		if strings.HasPrefix(tok, "-") {
			rem = append(rem, strings.TrimPrefix(tok, "-"))
		} else {
			add = append(add, strings.TrimPrefix(tok, "+"))
		}
	}
	var item model.Item
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/items/"+url.PathEscape(id)+"/tags", map[string]any{
		"add": add, "remove": rem,
	}, &item); err != nil {
		return err
	}
	if jsonOut {
		return printJSON(item)
	}
	fmt.Printf("updated tags on %s\n", item.ID)
	return nil
}

func cmdRef(ctx context.Context, c *Client, args []string, jsonOut bool) error {
	if len(args) < 2 {
		return fmt.Errorf("usage: wzyrm ref <#channel> [--note text] [--thread id] <item-id>...")
	}
	chSlug := strings.TrimPrefix(args[0], "#")
	fs := flag.NewFlagSet("ref", flag.ExitOnError)
	note := fs.String("note", "", "Optional header note")
	threadID := fs.String("thread", "", "Optional thread ID")
	jsonFlag := fs.Bool("json", jsonOut, "JSON output")
	_ = fs.Parse(args[1:])
	if fs.NArg() == 0 {
		return fmt.Errorf("at least one item ID required")
	}
	payload := map[string]any{
		"body":         *note,
		"ref_item_ids": fs.Args(),
	}
	if *threadID != "" {
		payload["thread_id"] = *threadID
	}
	var item model.Item
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/channels/"+url.PathEscape(chSlug)+"/items", payload, &item); err != nil {
		return err
	}
	if *jsonFlag {
		return printJSON(item)
	}
	fmt.Printf("created collection %s in #%s (%d refs)\n", item.ID, item.ChannelSlug, len(item.Refs))
	return nil
}

func cmdChannel(ctx context.Context, c *Client, args []string, jsonOut bool) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: wzyrm channel <ls|create|rm>")
	}
	switch args[0] {
	case "ls":
		return cmdLS(ctx, c, args[1:], jsonOut)
	case "create":
		if len(args) < 2 {
			return fmt.Errorf("usage: wzyrm channel create <name> [--icon x] [--view stream|grid]")
		}
		name := args[1]
		fs := flag.NewFlagSet("channel create", flag.ExitOnError)
		icon := fs.String("icon", "", "Channel icon/emoji")
		view := fs.String("view", "stream", "Default view: stream|grid")
		ttlSec := fs.Int64("ttl-sec", 0, "Optional default TTL in seconds")
		jsonFlag := fs.Bool("json", jsonOut, "JSON output")
		_ = fs.Parse(args[2:])
		payload := map[string]any{"name": name, "icon": *icon, "default_view": *view}
		if *ttlSec > 0 {
			payload["default_ttl_sec"] = *ttlSec
		}
		var ch model.Channel
		if err := c.doJSON(ctx, http.MethodPost, "/api/v1/channels", payload, &ch); err != nil {
			return err
		}
		if *jsonFlag {
			return printJSON(ch)
		}
		fmt.Printf("created #%s (id=%s)\n", ch.Slug, ch.ID)
		return nil
	case "rm":
		if len(args) < 2 {
			return fmt.Errorf("usage: wzyrm channel rm <slug-or-id>")
		}
		return c.doJSON(ctx, http.MethodDelete, "/api/v1/channels/"+url.PathEscape(strings.TrimPrefix(args[1], "#")), nil, nil)
	default:
		return fmt.Errorf("unknown channel subcommand %q", args[0])
	}
}

func cmdThread(ctx context.Context, c *Client, args []string, jsonOut bool) error {
	if len(args) < 2 {
		return fmt.Errorf("usage: wzyrm thread <ls|create> <#channel> [title]")
	}
	sub := args[0]
	ch := strings.TrimPrefix(args[1], "#")
	switch sub {
	case "ls":
		var ths []model.Thread
		if err := c.doJSON(ctx, http.MethodGet, "/api/v1/channels/"+url.PathEscape(ch)+"/threads", nil, &ths); err != nil {
			return err
		}
		if jsonOut {
			return printJSON(ths)
		}
		for _, th := range ths {
			fmt.Printf("%s  %s (%d items)\n", th.ID, th.Title, th.ItemCount)
		}
		return nil
	case "create":
		if len(args) < 3 {
			return fmt.Errorf("usage: wzyrm thread create <#channel> <title> [--icon x] [--parent item-id]")
		}
		title := args[2]
		fs := flag.NewFlagSet("thread create", flag.ExitOnError)
		icon := fs.String("icon", "", "Thread icon")
		parent := fs.String("parent", "", "Parent item ID (creates reply thread)")
		jsonFlag := fs.Bool("json", jsonOut, "JSON output")
		_ = fs.Parse(args[3:])
		payload := map[string]any{"title": title, "icon": *icon}
		if *parent != "" {
			payload["parent_item_id"] = *parent
		}
		var th model.Thread
		if err := c.doJSON(ctx, http.MethodPost, "/api/v1/channels/"+url.PathEscape(ch)+"/threads", payload, &th); err != nil {
			return err
		}
		if *jsonFlag {
			return printJSON(th)
		}
		fmt.Printf("created thread %q (id=%s)\n", th.Title, th.ID)
		return nil
	default:
		return fmt.Errorf("unknown thread subcommand %q", sub)
	}
}

func cmdWatch(ctx context.Context, c *Client, args []string) error {
	fs := flag.NewFlagSet("watch", flag.ExitOnError)
	ch := fs.String("channel", "", "Optional channel slug filter")
	since := fs.Int64("since", 0, "Replay events after seq")
	_ = fs.Parse(args)
	return c.WatchEvents(ctx, *ch, *since, func(raw []byte) {
		fmt.Println(string(raw))
	})
}

func cmdToken(ctx context.Context, c *Client, args []string, jsonOut bool) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: wzyrm token <ls|create|revoke>")
	}
	switch args[0] {
	case "ls":
		var toks []model.APIToken
		if err := c.doJSON(ctx, http.MethodGet, "/api/v1/tokens", nil, &toks); err != nil {
			return err
		}
		if jsonOut {
			return printJSON(toks)
		}
		for _, t := range toks {
			status := "active"
			if t.RevokedAt != nil {
				status = "revoked"
			}
			fmt.Printf("%s  %-16s %s...  [%s]  scopes=%s\n", t.ID, t.Name, t.Prefix, status, strings.Join(t.Scopes, ","))
		}
		return nil
	case "create":
		if len(args) < 2 {
			return fmt.Errorf("usage: wzyrm token create <name> [--scopes s1,s2]")
		}
		name := args[1]
		fs := flag.NewFlagSet("token create", flag.ExitOnError)
		scopesStr := fs.String("scopes", "*", "Comma-separated scopes")
		jsonFlag := fs.Bool("json", jsonOut, "JSON output")
		_ = fs.Parse(args[2:])
		var scopes []string
		for _, s := range strings.Split(*scopesStr, ",") {
			if st := strings.TrimSpace(s); st != "" {
				scopes = append(scopes, st)
			}
		}
		var res map[string]any
		if err := c.doJSON(ctx, http.MethodPost, "/api/v1/tokens", map[string]any{
			"name": name, "scopes": scopes,
		}, &res); err != nil {
			return err
		}
		if *jsonFlag {
			return printJSON(res)
		}
		fmt.Printf("token: %s\n", res["token"])
		return nil
	case "revoke":
		if len(args) < 2 {
			return fmt.Errorf("usage: wzyrm token revoke <id>")
		}
		return c.doJSON(ctx, http.MethodDelete, "/api/v1/tokens/"+url.PathEscape(args[1]), nil, nil)
	default:
		return fmt.Errorf("unknown token subcommand %q", args[0])
	}
}

func cmdExport(ctx context.Context, c *Client, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: wzyrm export <output-dir> [--channel slug]")
	}
	outDir := args[0]
	fs := flag.NewFlagSet("export", flag.ExitOnError)
	onlyChannel := fs.String("channel", "", "Export a single channel slug")
	_ = fs.Parse(args[1:])

	var chs []model.Channel
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/channels", nil, &chs); err != nil {
		return err
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}

	for _, ch := range chs {
		if *onlyChannel != "" && ch.Slug != strings.TrimPrefix(*onlyChannel, "#") {
			continue
		}
		var items []model.Item
		if err := c.doJSON(ctx, http.MethodGet, fmt.Sprintf("/api/v1/channels/%s/items?include_threads=true&limit=200", url.PathEscape(ch.Slug)), nil, &items); err != nil {
			return err
		}
		chDir := filepath.Join(outDir, ch.Slug)
		attDir := filepath.Join(chDir, "attachments")
		_ = os.MkdirAll(chDir, 0o755)

		var md strings.Builder
		md.WriteString(fmt.Sprintf("# #%s\n\n", ch.Name))
		for i := len(items) - 1; i >= 0; i-- {
			it := items[i]
			md.WriteString(fmt.Sprintf("## %s", it.CreatedAt.Format("2006-01-02 15:04")))
			if it.AuthorKind != "user" {
				md.WriteString(fmt.Sprintf(" (%s)", it.AuthorName))
			}
			md.WriteString("\n\n")
			if it.Body != "" {
				md.WriteString(it.Body + "\n\n")
			}
			for _, att := range it.Attachments {
				if _, err := c.DownloadAttachment(ctx, att, attDir); err == nil {
					md.WriteString(fmt.Sprintf("- ![[attachments/%s]]\n", filepath.Base(att.Filename)))
				}
			}
			if len(it.Tags) > 0 {
				var ts []string
				for _, t := range it.Tags {
					ts = append(ts, "#"+t.Name)
				}
				md.WriteString("\nTags: " + strings.Join(ts, " ") + "\n")
			}
			md.WriteString("\n---\n\n")
		}
		if err := os.WriteFile(filepath.Join(chDir, ch.Slug+".md"), []byte(md.String()), 0o644); err != nil {
			return err
		}
		fmt.Printf("exported #%s (%d items) -> %s\n", ch.Slug, len(items), chDir)
	}
	return nil
}

func printItemsTable(items []model.Item) {
	for _, it := range items {
		ts := it.CreatedAt.Local().Format("2006-01-02 15:04")
		preview := strings.ReplaceAll(strings.TrimSpace(it.Body), "\n", " ")
		if len(preview) > 84 {
			preview = preview[:81] + "..."
		}
		extras := ""
		if len(it.Attachments) > 0 {
			extras += fmt.Sprintf(" [%d files]", len(it.Attachments))
		}
		if len(it.Links) > 0 {
			extras += fmt.Sprintf(" [%d links]", len(it.Links))
		}
		if len(it.Refs) > 0 {
			extras += fmt.Sprintf(" [%d refs]", len(it.Refs))
		}
		fmt.Printf("%s  %-12s  #%-12s  %s%s\n", it.ID, ts, it.ChannelSlug, preview, extras)
	}
}

func printJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func isStdinPiped() bool {
	st, err := os.Stdin.Stat()
	if err != nil {
		return false
	}
	return (st.Mode() & os.ModeCharDevice) == 0
}
