package main

import (
	"context"
	"encoding/json"
	"errors"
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
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"github.com/user1303836/wzyrm/internal/model"
	"github.com/user1303836/wzyrm/internal/version"
)

type multiFlag []string

func (m *multiFlag) String() string     { return strings.Join(*m, ",") }
func (m *multiFlag) Set(v string) error { *m = append(*m, v); return nil }

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	baseURL := os.Getenv("WZYRM_URL")
	token := os.Getenv("WZYRM_TOKEN")
	device := os.Getenv("WZYRM_DEVICE")
	jsonOut := false

	// Parse leading global flags before subcommand (supports both --flag val and --flag=val)
	args := os.Args[1:]
	for len(args) > 0 {
		a := args[0]
		switch {
		case a == "--json":
			jsonOut = true
			args = args[1:]
		case strings.HasPrefix(a, "--json="):
			v := strings.ToLower(strings.TrimPrefix(a, "--json="))
			jsonOut = v == "1" || v == "true" || v == "yes"
			args = args[1:]
		case a == "--url" && len(args) > 1:
			baseURL = args[1]
			args = args[2:]
		case strings.HasPrefix(a, "--url="):
			baseURL = strings.TrimPrefix(a, "--url=")
			args = args[1:]
		case a == "--token" && len(args) > 1:
			token = args[1]
			args = args[2:]
		case strings.HasPrefix(a, "--token="):
			token = strings.TrimPrefix(a, "--token=")
			args = args[1:]
		case a == "--device" && len(args) > 1:
			device = args[1]
			args = args[2:]
		case strings.HasPrefix(a, "--device="):
			device = strings.TrimPrefix(a, "--device=")
			args = args[1:]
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
	case "theme":
		err = cmdTheme(ctx, client, rest, jsonOut)
	case "export":
		err = cmdExport(ctx, client, rest)
	case "import":
		err = cmdImport(ctx, client, rest, jsonOut)
	case "mcp":
		err = runMCPServer(ctx, client)
	case "version", "--version", "-version", "-V":
		for _, a := range rest {
			if a == "--json" {
				jsonOut = true
			}
		}
		if jsonOut {
			err = printJSON(map[string]string{
				"version": version.Normalized(),
				"commit":  version.Commit,
				"date":    version.Date,
			})
		} else {
			fmt.Println(version.String("wzyrm"))
		}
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
	fmt.Print(`wzyrm — personal channel stash & media locker CLI (the z is silent)

Usage:
  wzyrm [--json] [--url URL] [--token TOKEN] <command> [args]

Commands:
  setup [--enable-serve] [--install-ytdlp]  Guided setup (creates config, checks Tailscale, optionally installs yt-dlp)
  doctor                              Check data dir, storage permissions, hub reachability, ffmpeg & Tailscale
  ls [channel] [--thread title-or-id] [--paths]  List channels, items or hub file paths
  post <#channel> [body] [flags]      Post text, links, uploaded/CoW/linked files, or refs
  search <query>                      Search across all channels (supports type:, in:, tag:, domain:, from:)
  get <item-id> [--download dir]      Fetch an item (and optionally download attachments)
  tag <item-id> +tag1 -tag2           Add or remove tags on an item
  ref <#channel> <id1> <id2>...       Create a live cross-channel reference collection
  channel <ls|create|merge|rm>        Manage channels
  thread <ls|create>                  Manage standalone and reply threads
  watch [--channel slug] [--since N]  Stream real-time NDJSON events over WebSocket
  token <ls|create|revoke>            Manage scoped API tokens (for agents/Hermes/plugins)
  theme <ls|get|validate|install|apply|reset|rm>  Manage and validate custom CSS themes
  export <out-dir> [--channel slug]   Export channels to Obsidian-friendly Markdown + files
  import <discord|ls|status|pause|resume|cancel|rollback>  Import from Discord archives or API
  mcp                                 Run stdio MCP server for external agents
  version                             Print CLI version
`)
}

// parseFlagsInterleaved allows flags and positional arguments in any order before `--`.
func parseFlagsInterleaved(fs *flag.FlagSet, args []string) error {
	type boolFlagger interface{ IsBoolFlag() bool }
	known := make(map[string]bool)
	isBool := make(map[string]bool)
	fs.VisitAll(func(f *flag.Flag) {
		known[f.Name] = true
		if bf, ok := f.Value.(boolFlagger); ok && bf.IsBoolFlag() {
			isBool[f.Name] = true
		}
	})

	var flagsPart, posPart []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			posPart = append(posPart, args[i+1:]...)
			break
		}
		if len(a) > 1 && a[0] == '-' {
			name := strings.TrimLeft(a, "-")
			hasEq := false
			if eq := strings.IndexByte(name, '='); eq >= 0 {
				name = name[:eq]
				hasEq = true
			}
			if known[name] || name == "h" || name == "help" || strings.HasPrefix(a, "--") {
				flagsPart = append(flagsPart, a)
				if !hasEq && known[name] && !isBool[name] && i+1 < len(args) {
					i++
					flagsPart = append(flagsPart, args[i])
				}
				continue
			}
		}
		posPart = append(posPart, a)
	}
	reordered := make([]string, 0, len(flagsPart)+len(posPart)+1)
	reordered = append(reordered, flagsPart...)
	if len(posPart) > 0 {
		reordered = append(reordered, "--")
		reordered = append(reordered, posPart...)
	}
	return fs.Parse(reordered)
}

func resolveThread(ctx context.Context, c *Client, channel, name string) (string, error) {
	if channel == "" || strings.TrimSpace(name) == "" {
		return "", fmt.Errorf("specify a channel and a thread name or ID")
	}
	var threads []model.Thread
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/channels/"+url.PathEscape(channel)+"/threads", nil, &threads); err != nil {
		return "", err
	}
	var matches []string
	for _, thread := range threads {
		if thread.ID == name {
			return name, nil
		}
		if thread.ParentItemID == nil && strings.EqualFold(thread.Title, strings.TrimSpace(name)) {
			matches = append(matches, thread.ID)
		}
	}
	if len(matches) > 1 {
		return "", fmt.Errorf("multiple threads named %q in #%s, specify a thread ID: %s", name, channel, strings.Join(matches, ", "))
	}
	if len(matches) == 0 {
		return "", fmt.Errorf("thread %q not found in #%s", name, channel)
	}
	return matches[0], nil
}

func cmdLS(ctx context.Context, c *Client, args []string, jsonOut bool) error {
	fs := flag.NewFlagSet("ls", flag.ContinueOnError)
	lens := fs.String("lens", "", "Global/channel lens: media|image|video|audio|link|file|pinned")
	thread := fs.String("thread", "", "Standalone thread title or thread ID")
	paths := fs.Bool("paths", false, "Show hub paths (content URLs for remote files)")
	limit := fs.Int("limit", 30, "Max items")
	jsonFlag := fs.Bool("json", jsonOut, "JSON output")
	if err := parseFlagsInterleaved(fs, args); err != nil {
		return err
	}

	if *thread != "" && fs.NArg() == 0 {
		return fmt.Errorf("usage: wzyrm ls <#channel> --thread <title-or-id>")
	}
	if fs.NArg() == 0 && *lens == "" {
		if *paths {
			return fmt.Errorf("specify a channel or lens with --paths")
		}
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
		if *thread != "" {
			id, err := resolveThread(ctx, c, ch, *thread)
			if err != nil {
				return err
			}
			path += "&thread_id=" + url.QueryEscape(id)
		}
	}
	if *lens != "" {
		path += "&lens=" + url.QueryEscape(*lens)
	}
	if *paths {
		path += "&include_paths=true"
	}
	var items []model.Item
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &items); err != nil {
		return err
	}
	if *jsonFlag {
		return printJSON(items)
	}
	if *paths {
		for _, it := range items {
			for _, file := range it.Attachments {
				if file.LocalPath != "" {
					fmt.Println(file.LocalPath)
				} else {
					fmt.Println(file.ContentURL)
				}
			}
		}
		return nil
	}
	printItemsTable(items)
	return nil
}

func cmdPost(ctx context.Context, c *Client, args []string, jsonOut bool) error {
	fs := flag.NewFlagSet("post", flag.ContinueOnError)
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
	if err := parseFlagsInterleaved(fs, args); err != nil {
		return err
	}
	pos := fs.Args()
	if len(pos) == 0 {
		return fmt.Errorf("usage: wzyrm post <#channel> [body] [--file path] [--local path] [--link path] [--tag tag] [--thread id] [--ref id]")
	}
	chSlug := strings.TrimPrefix(pos[0], "#")
	body := strings.Join(pos[1:], " ")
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
	fs := flag.NewFlagSet("search", flag.ContinueOnError)
	limit := fs.Int("limit", 40, "Max results")
	jsonFlag := fs.Bool("json", jsonOut, "JSON output")
	if err := parseFlagsInterleaved(fs, args); err != nil {
		return err
	}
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
	fs := flag.NewFlagSet("get", flag.ContinueOnError)
	dlDir := fs.String("download", "", "Download attachments into directory")
	jsonFlag := fs.Bool("json", jsonOut, "JSON output")
	if err := parseFlagsInterleaved(fs, args); err != nil {
		return err
	}
	if fs.NArg() == 0 {
		return fmt.Errorf("usage: wzyrm get <item-id> [--download dir]")
	}
	id := fs.Arg(0)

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
	var pos []string
	for _, a := range args {
		if a == "--json" {
			jsonOut = true
			continue
		}
		pos = append(pos, a)
	}
	if len(pos) < 2 {
		return fmt.Errorf("usage: wzyrm tag <item-id> +tag1 -tag2")
	}
	id := pos[0]
	var add, rem []string
	for _, tok := range pos[1:] {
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
	fs := flag.NewFlagSet("ref", flag.ContinueOnError)
	note := fs.String("note", "", "Optional header note")
	threadID := fs.String("thread", "", "Optional thread ID")
	jsonFlag := fs.Bool("json", jsonOut, "JSON output")
	if err := parseFlagsInterleaved(fs, args); err != nil {
		return err
	}
	pos := fs.Args()
	if len(pos) < 2 {
		return fmt.Errorf("usage: wzyrm ref <#channel> [--note text] [--thread id] <item-id>...")
	}
	chSlug := strings.TrimPrefix(pos[0], "#")
	payload := map[string]any{
		"body":         *note,
		"ref_item_ids": pos[1:],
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
		return fmt.Errorf("usage: wzyrm channel <ls|create|merge|rm>")
	}
	switch args[0] {
	case "ls":
		return cmdLS(ctx, c, args[1:], jsonOut)
	case "create":
		fs := flag.NewFlagSet("channel create", flag.ContinueOnError)
		icon := fs.String("icon", "", "Channel icon/emoji")
		view := fs.String("view", "stream", "Default view: stream|grid")
		ttlSec := fs.Int64("ttl-sec", 0, "Optional default TTL in seconds")
		jsonFlag := fs.Bool("json", jsonOut, "JSON output")
		if err := parseFlagsInterleaved(fs, args[1:]); err != nil {
			return err
		}
		if fs.NArg() == 0 {
			return fmt.Errorf("usage: wzyrm channel create <name> [--icon x] [--view stream|grid]")
		}
		name := fs.Arg(0)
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
	case "merge":
		fs := flag.NewFlagSet("channel merge", flag.ContinueOnError)
		into := fs.String("into", "", "Target merged channel name (required unless --dry-run)")
		slug := fs.String("slug", "", "Optional explicit target channel slug")
		icon := fs.String("icon", "", "Optional target channel icon")
		dryRun := fs.Bool("dry-run", false, "Preview counts and validation without modifying channels")
		jsonFlag := fs.Bool("json", jsonOut, "JSON output")
		if err := parseFlagsInterleaved(fs, args[1:]); err != nil {
			return err
		}
		if fs.NArg() < 2 {
			return fmt.Errorf("usage: wzyrm channel merge <src1> <src2> [...] --into <name> [--dry-run] [--json]")
		}
		sources := make([]string, 0, fs.NArg())
		for _, arg := range fs.Args() {
			sources = append(sources, strings.TrimPrefix(strings.TrimSpace(arg), "#"))
		}
		payload := map[string]any{
			"source_channel_ids": sources,
			"name":               strings.TrimSpace(*into),
			"dry_run":            *dryRun,
		}
		if *slug != "" {
			payload["slug"] = *slug
		}
		if *icon != "" {
			payload["icon"] = *icon
		}
		if *dryRun {
			var preview model.MergeChannelsPreview
			if err := c.doJSON(ctx, http.MethodPost, "/api/v1/channels/merge/preview", payload, &preview); err != nil {
				return err
			}
			if *jsonFlag {
				return printJSON(preview)
			}
			fmt.Printf("preview: %d channels -> #%s (%d items, %d threads, %d pinned, %d deleted)\n",
				len(preview.Sources), preview.TargetSlug, preview.Counts.TotalLiveItems,
				preview.Counts.Threads+preview.Counts.ArchivedThreads, preview.Counts.PinnedItems, preview.Counts.DeletedItems)
			if preview.NameError != "" {
				fmt.Printf("validation error: %s\n", preview.NameError)
			}
			return nil
		}
		if strings.TrimSpace(*into) == "" && strings.TrimSpace(*slug) == "" {
			return fmt.Errorf("--into <name> is required")
		}
		var res model.MergeChannelsResult
		if err := c.doJSON(ctx, http.MethodPost, "/api/v1/channels/merge", payload, &res); err != nil {
			return err
		}
		if *jsonFlag {
			return printJSON(res)
		}
		fmt.Printf("merged %d channels -> #%s (id=%s, %d items, %d threads)\n",
			len(res.SourceIDs), res.TargetChannel.Slug, res.TargetChannel.ID,
			res.Counts.TotalLiveItems, res.Counts.Threads+res.Counts.ArchivedThreads)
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
		fs := flag.NewFlagSet("thread create", flag.ContinueOnError)
		icon := fs.String("icon", "", "Thread icon")
		parent := fs.String("parent", "", "Parent item ID (creates reply thread)")
		jsonFlag := fs.Bool("json", jsonOut, "JSON output")
		if err := parseFlagsInterleaved(fs, args[2:]); err != nil {
			return err
		}
		if fs.NArg() == 0 {
			return fmt.Errorf("usage: wzyrm thread create <#channel> <title> [--icon x] [--parent item-id]")
		}
		title := fs.Arg(0)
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
	fs := flag.NewFlagSet("watch", flag.ContinueOnError)
	ch := fs.String("channel", "", "Optional channel slug filter")
	since := fs.Int64("since", -1, "Replay events after seq (0 replays all retained events)")
	if err := parseFlagsInterleaved(fs, args); err != nil {
		return err
	}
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
		fs := flag.NewFlagSet("token create", flag.ContinueOnError)
		scopesStr := fs.String("scopes", "*", "Comma-separated scopes")
		jsonFlag := fs.Bool("json", jsonOut, "JSON output")
		if err := parseFlagsInterleaved(fs, args[1:]); err != nil {
			return err
		}
		if fs.NArg() == 0 {
			return fmt.Errorf("usage: wzyrm token create <name> [--scopes s1,s2]")
		}
		name := fs.Arg(0)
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
	fs := flag.NewFlagSet("export", flag.ContinueOnError)
	onlyChannel := fs.String("channel", "", "Export a single channel slug")
	if err := parseFlagsInterleaved(fs, args); err != nil {
		return err
	}
	if fs.NArg() == 0 {
		return fmt.Errorf("usage: wzyrm export <output-dir> [--channel slug]")
	}
	outDir := fs.Arg(0)

	var chs []model.Channel
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/channels", nil, &chs); err != nil {
		return err
	}

	wantSlug := strings.TrimPrefix(strings.TrimSpace(*onlyChannel), "#")
	var selected []model.Channel
	for _, ch := range chs {
		if wantSlug != "" && ch.Slug != wantSlug {
			continue
		}
		selected = append(selected, ch)
	}
	if wantSlug != "" && len(selected) == 0 {
		var resolved model.Channel
		if err := c.doJSON(ctx, http.MethodGet, "/api/v1/channels/"+url.PathEscape(wantSlug), nil, &resolved); err != nil || resolved.ID == "" {
			return fmt.Errorf("channel %q not found", wantSlug)
		}
		selected = append(selected, resolved)
	}

	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}

	var failures []error
	for _, ch := range selected {
		items, err := fetchAllChannelItems(ctx, c, ch.Slug)
		if err != nil {
			return err
		}
		safeSlug := sanitizeExportSegment(ch.Slug)
		chDir := filepath.Join(outDir, safeSlug)
		attDir := filepath.Join(chDir, "attachments")
		index := filepath.Join(chDir, safeSlug+".md")
		for _, target := range []string{chDir, attDir, index} {
			info, err := os.Lstat(target)
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return err
			}
			if target == index && !info.Mode().IsRegular() || target != index && !info.IsDir() {
				return fmt.Errorf("unexpected file or link at export path %s", target)
			}
		}
		if err := os.MkdirAll(chDir, 0o755); err != nil {
			return err
		}

		usedNames := make(map[string]bool)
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
				uniqueName := uniqueExportFilename(att.Filename, att.ID, usedNames)
				if _, err := c.DownloadAttachmentAs(ctx, att, attDir, uniqueName); err == nil {
					md.WriteString(fmt.Sprintf("- ![[attachments/%s]]\n", uniqueName))
				} else {
					if ctx.Err() != nil {
						return ctx.Err()
					}
					failures = append(failures, fmt.Errorf("export #%s/%s: %w", ch.Slug, uniqueName, err))
					fmt.Fprintf(&md, "- Could not export %s\n", uniqueName)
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
		if err := writeExportIndex(index, md.String()); err != nil {
			return err
		}
		fmt.Printf("exported #%s (%d items) -> %s\n", ch.Slug, len(items), chDir)
	}
	return errors.Join(failures...)
}

func writeExportIndex(path, markdown string) error {
	mode := os.FileMode(0o600)
	if old, err := os.Lstat(path); err == nil {
		mode = old.Mode().Perm()
		if !old.Mode().IsRegular() || mode&0o222 == 0 {
			return fmt.Errorf("cannot replace export index %s: %w", path, os.ErrPermission)
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".wzyrm-index-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.WriteString(markdown); err == nil {
		err = f.Chmod(mode)
	}
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func fetchAllChannelItems(ctx context.Context, c *Client, slug string) ([]model.Item, error) {
	const pageSize = 200
	var all []model.Item
	var before string
	for {
		path := fmt.Sprintf("/api/v1/channels/%s/items?include_threads=true&limit=%d", url.PathEscape(slug), pageSize)
		if before != "" {
			path += "&before=" + url.QueryEscape(before)
		}
		var page []model.Item
		if err := c.doJSON(ctx, http.MethodGet, path, nil, &page); err != nil {
			return nil, err
		}
		if page == nil {
			return nil, fmt.Errorf("export #%s: expected an item list", slug)
		}
		if len(page) == 0 {
			break
		}
		if before != "" && page[0].ID >= before {
			return nil, fmt.Errorf("export #%s: hub did not advance past %s", slug, before)
		}
		all = append(all, page...)
		if len(page) < pageSize {
			break
		}
		nextBefore := page[len(page)-1].ID
		if nextBefore == "" || before != "" && nextBefore >= before {
			return nil, fmt.Errorf("export #%s: invalid page cursor", slug)
		}
		before = nextBefore
	}
	return all, nil
}

func sanitizeExportSegment(slug string) string {
	s := filepath.Base(strings.TrimSpace(slug))
	if s == "" || s == "." || s == ".." || s == string(filepath.Separator) || strings.ContainsAny(s, "/\\") {
		return "channel"
	}
	return s
}

func uniqueExportFilename(origName, attID string, used map[string]bool) string {
	base := strings.TrimSpace(origName[strings.LastIndexAny(origName, `/\`)+1:])
	if base == "" || base == "." || base == ".." {
		base = "attachment"
	}
	ext := filepath.Ext(base)
	if len(ext) > 33 || ext == base {
		ext = ""
	}
	stem := strings.TrimSuffix(base, ext)
	reserve := func(suffix string) string {
		n := 255 - len(ext) - len(suffix)
		head := stem
		if len(head) > n {
			for !utf8.RuneStart(head[n]) {
				n--
			}
			head = strings.TrimRight(head[:n], " .")
			if head == "" {
				head = "attachment"
			}
		}
		name := head + suffix + ext
		// APFS can resolve canonically equivalent spellings to the same file.
		key := norm.NFC.String(strings.ToLower(name))
		if used[key] {
			return ""
		}
		used[key] = true
		return name
	}
	if name := reserve(""); name != "" {
		return name
	}
	shortID := attID[:min(len(attID), 8)]
	if shortID != "" && utf8.ValidString(shortID) && !strings.ContainsAny(shortID, `/\`) {
		if name := reserve("_" + shortID); name != "" {
			return name
		}
	}
	for n := 2; ; n++ {
		if name := reserve(fmt.Sprintf("_%d", n)); name != "" {
			return name
		}
	}
}

func itemTablePreview(body string) string {
	preview := strings.ReplaceAll(strings.TrimSpace(body), "\n", " ")
	if len(preview) <= 84 {
		return preview
	}
	end := 81
	for end > 0 && !utf8.RuneStart(preview[end]) {
		end--
	}
	return preview[:end] + "..."
}

func printItemsTable(items []model.Item) {
	for _, it := range items {
		ts := it.CreatedAt.Local().Format("2006-01-02 15:04")
		preview := itemTablePreview(it.Body)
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
