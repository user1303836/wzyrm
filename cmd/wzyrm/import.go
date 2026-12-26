package main

import (
	"bufio"
	"bytes"
	"context"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/user1303836/wzyrm/internal/importer"
)

func cmdImport(ctx context.Context, c *Client, args []string, jsonOut bool) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: wzyrm import <discord|ls|status|pause|resume|cancel|rollback> [flags]")
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "discord":
		return cmdImportDiscord(ctx, c, rest, jsonOut)
	case "ls", "list":
		return cmdImportList(ctx, c, rest, jsonOut)
	case "status", "get":
		return cmdImportStatus(ctx, c, rest, jsonOut)
	case "pause":
		return cmdImportAction(ctx, c, "pause", rest, jsonOut)
	case "resume":
		return cmdImportResume(ctx, c, rest, jsonOut)
	case "cancel":
		return cmdImportAction(ctx, c, "cancel", rest, jsonOut)
	case "rollback", "undo":
		return cmdImportAction(ctx, c, "rollback", rest, jsonOut)
	default:
		return fmt.Errorf("unknown import subcommand %q (expected discord, ls, status, pause, resume, cancel, rollback)", sub)
	}
}

func rejectArgvTokens(args []string) error {
	for _, a := range args {
		name := a
		if eq := strings.IndexByte(name, '='); eq >= 0 {
			name = name[:eq]
		}
		switch name {
		case "--token", "-token", "--bot-token", "-bot-token", "--user-token", "-user-token",
			"--discord-token", "-discord-token", "--refresh-bot-token", "-refresh-bot-token":
			return fmt.Errorf("passing Discord tokens directly on the command line (%s) is disabled for security; use --bot-token-env, --user-token-env, --refresh-bot-token-env, or stdin flags", name)
		}
	}
	return nil
}

func readSecretFromEnvOrStdin(envName string, fromStdin bool, label string) (string, error) {
	if envName != "" && fromStdin {
		return "", fmt.Errorf("choose either env var or stdin for %s, not both", label)
	}
	if envName != "" {
		val := strings.TrimSpace(os.Getenv(envName))
		if val == "" {
			return "", fmt.Errorf("environment variable %s is empty or unset", envName)
		}
		return val, nil
	}
	if fromStdin {
		reader := bufio.NewReader(os.Stdin)
		line, err := reader.ReadString('\n')
		if err != nil && err != io.EOF {
			return "", fmt.Errorf("read %s from stdin: %w", label, err)
		}
		val := strings.TrimSpace(line)
		if val == "" {
			return "", fmt.Errorf("empty %s on stdin", label)
		}
		return val, nil
	}
	return "", nil
}

func uploadImportArchiveChunked(ctx context.Context, c *Client, filePath string) (*importer.ArchiveSummary, error) {
	st, err := os.Stat(filePath)
	if err != nil {
		return nil, err
	}
	if st.IsDir() {
		return nil, fmt.Errorf("%s is a directory; use --local-path for directories on the local hub", filePath)
	}
	if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", filePath)
	}
	f, err := os.Open(filePath)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var initRes struct {
		ArchiveID string `json:"archive_id"`
		UploadURL string `json:"upload_url"`
		Offset    int64  `json:"offset"`
	}
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/imports/archives", map[string]any{
		"filename":   filepath.Base(filePath),
		"total_size": st.Size(),
	}, &initRes); err != nil {
		return nil, err
	}

	route := initRes.UploadURL
	if route == "" {
		route = "/api/v1/imports/archives/" + url.PathEscape(initRes.ArchiveID)
	}
	const chunkSize = 4 * 1024 * 1024
	buf := make([]byte, chunkSize)
	offset := initRes.Offset
	for {
		n, rerr := f.Read(buf)
		if n > 0 {
			req, err := http.NewRequestWithContext(ctx, http.MethodPatch, c.BaseURL+route, bytes.NewReader(buf[:n]))
			if err != nil {
				return nil, err
			}
			req.Header.Set("Content-Type", "application/octet-stream")
			req.Header.Set("X-Upload-Offset", strconv.FormatInt(offset, 10))
			var patchRes struct {
				ArchiveID string `json:"archive_id"`
				Offset    int64  `json:"offset"`
			}
			if err := c.sendJSON(req, &patchRes); err != nil {
				return nil, err
			}
			offset = patchRes.Offset
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return nil, rerr
		}
	}

	var summary importer.ArchiveSummary
	if err := c.doJSON(ctx, http.MethodPost, route+"/complete", nil, &summary); err != nil {
		return nil, err
	}
	return &summary, nil
}

func registerLocalImportArchive(ctx context.Context, c *Client, localPath, mediaDir string) (*importer.ArchiveSummary, error) {
	absPath, err := filepath.Abs(localPath)
	if err != nil {
		return nil, err
	}
	payload := map[string]any{"local_path": absPath}
	if strings.TrimSpace(mediaDir) != "" {
		absMedia, err := filepath.Abs(mediaDir)
		if err != nil {
			return nil, err
		}
		payload["media_dir"] = absMedia
	}
	var summary importer.ArchiveSummary
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/imports/archives", payload, &summary); err != nil {
		return nil, err
	}
	return &summary, nil
}

func createDiscordSessionCLI(ctx context.Context, c *Client, mode, token string) (*importer.SessionInfo, error) {
	var sess importer.SessionInfo
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/imports/sessions", map[string]any{
		"provider": "discord",
		"mode":     mode,
		"token":    token,
	}, &sess); err != nil {
		return nil, err
	}
	return &sess, nil
}

func cmdImportDiscord(ctx context.Context, c *Client, args []string, jsonOut bool) error {
	if err := rejectArgvTokens(args); err != nil {
		return err
	}
	fs := flag.NewFlagSet("import discord", flag.ContinueOnError)
	archiveFile := fs.String("file", "", "Archive file to upload (.json or .zip)")
	localPath := fs.String("local-path", "", "Local archive file or folder path on the local hub (zero-copy)")
	mediaDir := fs.String("media-dir", "", "Optional companion media directory for --local-path")
	botTokenEnv := fs.String("bot-token-env", "", "Environment variable holding a Discord Bot token")
	botTokenStdin := fs.Bool("bot-token-stdin", false, "Read Discord Bot token from stdin")
	userTokenEnv := fs.String("user-token-env", "", "Environment variable holding a Discord User token (ToS risk)")
	userTokenStdin := fs.Bool("user-token-stdin", false, "Read Discord User token from stdin (ToS risk)")
	refreshBotEnv := fs.String("refresh-bot-token-env", "", "Optional Bot token env var for refreshing expired archive CDN URLs")
	refreshBotStdin := fs.Bool("refresh-bot-token-stdin", false, "Read optional Bot token from stdin for archive CDN refresh")

	guildID := fs.String("guild", "", "Discord server/guild ID")
	var channels, threads, dms, hasKinds, authors, mentions, domains multiFlag
	fs.Var(&channels, "channel", "Discord channel ID (repeatable)")
	fs.Var(&threads, "thread", "Discord thread ID (repeatable)")
	fs.Var(&dms, "dm", "Discord DM channel ID (repeatable)")
	into := fs.String("into", "", "Import everything into a single existing wzyrm channel slug or ID")
	category := fs.String("category", "", "Target category name when mirroring")
	label := fs.String("label", "", "Batch label")

	afterTS := fs.String("after", "", "Include messages on/after date or RFC3339 timestamp")
	beforeTS := fs.String("before", "", "Include messages on/before date or RFC3339 timestamp")
	fs.Var(&hasKinds, "has", "Content filter: link|image|video|audio|file|embed|sticker|pinned (repeatable)")
	hasMatch := fs.String("has-match", "any", "Match any or all --has filters: any|all")
	fs.Var(&authors, "author", "Filter by author ID (repeatable)")
	fs.Var(&mentions, "mention", "Filter by mentioned user ID (repeatable)")
	excludeBots := fs.Bool("exclude-bots", false, "Exclude bot/webhook messages")
	keyword := fs.String("keyword", "", "Keyword filter")
	fs.Var(&domains, "domain", "Filter by link domain (repeatable)")

	noTimestamps := fs.Bool("no-timestamps", false, "Do not preserve original Discord timestamps")
	noThreads := fs.Bool("no-threads", false, "Do not preserve Discord threads")
	noAttachments := fs.Bool("no-attachments", false, "Do not download attachments")
	noAuthors := fs.Bool("no-authors", false, "Omit author names (clean solo stash mode)")
	noReplies := fs.Bool("no-replies", false, "Omit reply links and reply context")
	noSkipDuplicates := fs.Bool("no-skip-duplicates", false, "Re-import already imported messages")
	exhaustive := fs.Bool("exhaustive", false, "Use exhaustive Channel History scan (slower, pulls reactions)")
	maxAttMB := fs.Int("max-attachment-mb", 0, "Max attachment size in MB (0 = default 256 MB)")
	unfurlLinks := fs.Bool("unfurl-links", false, "Archive linked web pages after import (slow)")
	dlLinkedMedia := fs.Bool("download-linked-media", false, "Download linked media via yt-dlp after import")
	applyRules := fs.Bool("apply-routing-rules", false, "Apply wzyrm auto-routing rules")
	batchTag := fs.String("tag", "", "Add a tag to every imported item")
	dryRun := fs.Bool("dry-run", false, "Preview matching messages without importing any items")
	wait := fs.Bool("wait", true, "Wait for batch completion")
	jsonFlag := fs.Bool("json", jsonOut, "JSON output")

	if err := parseFlagsInterleaved(fs, args); err != nil {
		return err
	}

	if *archiveFile != "" && *localPath != "" {
		return fmt.Errorf("specify only one of --file or --local-path")
	}
	hasArchive := *archiveFile != "" || *localPath != ""
	hasBot := *botTokenEnv != "" || *botTokenStdin
	hasUser := *userTokenEnv != "" || *userTokenStdin
	sourcesChosen := 0
	if hasArchive {
		sourcesChosen++
	}
	if hasBot {
		sourcesChosen++
	}
	if hasUser {
		sourcesChosen++
	}
	if sourcesChosen != 1 {
		return fmt.Errorf("specify exactly one source: --file / --local-path, --bot-token-env / --bot-token-stdin, or --user-token-env / --user-token-stdin")
	}

	var mode, archiveID, sessionID, refreshSessionID, createdBatchID string
	startedOK := false
	defer func() {
		if startedOK || *dryRun {
			return
		}
		if createdBatchID != "" {
			_ = c.doJSON(ctx, http.MethodDelete, "/api/v1/imports/batches/"+url.PathEscape(createdBatchID), nil, nil)
		} else if archiveID != "" {
			_ = c.doJSON(ctx, http.MethodDelete, "/api/v1/imports/archives/"+url.PathEscape(archiveID), nil, nil)
		}
		if sessionID != "" {
			_ = c.doJSON(ctx, http.MethodDelete, "/api/v1/imports/sessions/"+url.PathEscape(sessionID), nil, nil)
		}
		if refreshSessionID != "" {
			_ = c.doJSON(ctx, http.MethodDelete, "/api/v1/imports/sessions/"+url.PathEscape(refreshSessionID), nil, nil)
		}
	}()
	switch {
	case hasArchive:
		mode = importer.ModeArchiveJSON
		var summary *importer.ArchiveSummary
		var err error
		if *localPath != "" {
			summary, err = registerLocalImportArchive(ctx, c, *localPath, *mediaDir)
		} else {
			summary, err = uploadImportArchiveChunked(ctx, c, *archiveFile)
		}
		if err != nil {
			return err
		}
		archiveID = summary.ArchiveID
		if *refreshBotEnv != "" || *refreshBotStdin {
			rtok, err := readSecretFromEnvOrStdin(*refreshBotEnv, *refreshBotStdin, "refresh bot token")
			if err != nil {
				return err
			}
			rsess, err := createDiscordSessionCLI(ctx, c, importer.ModeAPIBot, rtok)
			if err != nil {
				return err
			}
			refreshSessionID = rsess.SessionID
		}

	case hasBot:
		mode = importer.ModeAPIBot
		tok, err := readSecretFromEnvOrStdin(*botTokenEnv, *botTokenStdin, "bot token")
		if err != nil {
			return err
		}
		sess, err := createDiscordSessionCLI(ctx, c, importer.ModeAPIBot, tok)
		if err != nil {
			return err
		}
		sessionID = sess.SessionID

	case hasUser:
		mode = importer.ModeAPIUser
		tok, err := readSecretFromEnvOrStdin(*userTokenEnv, *userTokenStdin, "user token")
		if err != nil {
			return err
		}
		sess, err := createDiscordSessionCLI(ctx, c, importer.ModeAPIUser, tok)
		if err != nil {
			return err
		}
		sessionID = sess.SessionID
	}

	scope := importer.BatchScope{
		GuildID:        strings.TrimSpace(*guildID),
		ChannelIDs:     []string(channels),
		ThreadIDs:      []string(threads),
		DMIDs:          []string(dms),
		IncludeThreads: !*noThreads,
	}
	scope.Normalize()

	mapping := importer.BatchMapping{
		Strategy:           "mirror",
		TargetCategoryName: strings.TrimSpace(*category),
	}
	if slug := strings.TrimPrefix(strings.TrimSpace(*into), "#"); slug != "" {
		mapping.Strategy = "single"
		mapping.TargetChannelSlug = slug
		mapping.TargetChannelID = slug
	}
	mapping.Normalize()

	filters := importer.BatchFilters{
		AfterTS:     *afterTS,
		BeforeTS:    *beforeTS,
		Has:         []string(hasKinds),
		HasMatch:    *hasMatch,
		AuthorIDs:   []string(authors),
		MentionIDs:  []string(mentions),
		ExcludeBots: *excludeBots,
		Keyword:     *keyword,
		Domains:     []string(domains),
	}
	filters.Normalize()

	opts := importer.BatchOptions{
		PreserveTimestamps:  !*noTimestamps,
		PreserveThreads:     !*noThreads,
		DownloadAttachments: !*noAttachments,
		IncludeAuthorNames:  !*noAuthors,
		IncludeReplyContext: !*noReplies,
		SkipDuplicates:      !*noSkipDuplicates,
		ExhaustiveScan:      *exhaustive,
		MaxAttachmentMB:     *maxAttMB,
		UnfurlLinks:         *unfurlLinks,
		DownloadLinkedMedia: *dlLinkedMedia,
		ApplyRoutingRules:   *applyRules,
		BatchTag:            strings.TrimSpace(*batchTag),
	}

	var created importer.BatchView
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/imports/batches", importer.CreateBatchRequest{
		Provider:         "discord",
		Mode:             mode,
		SessionID:        sessionID,
		RefreshSessionID: refreshSessionID,
		ArchiveID:        archiveID,
		Label:            *label,
		Scope:            scope,
		Mapping:          mapping,
		Filters:          filters,
		Options:          opts,
	}, &created); err != nil {
		return err
	}
	createdBatchID = created.ID

	if *dryRun {
		var preview importer.PreviewPageResponse
		prevErr := c.doJSON(ctx, http.MethodPost, "/api/v1/imports/batches/"+url.PathEscape(created.ID)+"/preview", map[string]any{
			"limit": 25,
		}, &preview)
		_ = c.doJSON(ctx, http.MethodDelete, "/api/v1/imports/batches/"+url.PathEscape(created.ID), nil, nil)
		if sessionID != "" {
			_ = c.doJSON(ctx, http.MethodDelete, "/api/v1/imports/sessions/"+url.PathEscape(sessionID), nil, nil)
		}
		if refreshSessionID != "" {
			_ = c.doJSON(ctx, http.MethodDelete, "/api/v1/imports/sessions/"+url.PathEscape(refreshSessionID), nil, nil)
		}
		if prevErr != nil {
			return prevErr
		}
		if *jsonFlag {
			return printJSON(map[string]any{
				"dry_run": true,
				"batch":   created,
				"preview": preview,
			})
		}
		totalLabel := fmt.Sprintf("%d matched so far", preview.MatchedCount)
		if preview.TotalResults != nil {
			prefix := ""
			if preview.TotalIsApproximate {
				prefix = "~"
			}
			totalLabel = fmt.Sprintf("%s%d matches", prefix, *preview.TotalResults)
		}
		fmt.Printf("dry-run (%s): %s (scanned %d, previewed %d, engine=%s; 0 items committed)\n",
			created.Mode, totalLabel, preview.ScannedCount, len(preview.Items), preview.QueryEngine)
		return nil
	}

	var started importer.BatchView
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/imports/batches/"+url.PathEscape(created.ID)+"/start", importer.StartBatchRequest{
		SessionID:        sessionID,
		RefreshSessionID: refreshSessionID,
		SkipPreview:      true,
	}, &started); err != nil {
		return err
	}
	startedOK = true

	finalBatch := &started
	if *wait {
		var err error
		finalBatch, err = waitForImportBatch(ctx, c, started.ID, !*jsonFlag)
		if err != nil {
			return err
		}
	}

	if *jsonFlag {
		if err := printJSON(finalBatch); err != nil {
			return err
		}
	} else {
		printImportBatchSummary(finalBatch)
	}
	if *wait {
		switch finalBatch.Status {
		case "failed", "paused", "cancelled":
			msg := "import batch " + finalBatch.Status
			if finalBatch.Error != nil && *finalBatch.Error != "" {
				msg = *finalBatch.Error
			}
			return fmt.Errorf("import batch %s %s: %s", finalBatch.ID, finalBatch.Status, msg)
		}
	}
	return nil
}

func cmdImportList(ctx context.Context, c *Client, args []string, jsonOut bool) error {
	fs := flag.NewFlagSet("import ls", flag.ContinueOnError)
	limit := fs.Int("limit", 50, "Max batches")
	jsonFlag := fs.Bool("json", jsonOut, "JSON output")
	if err := parseFlagsInterleaved(fs, args); err != nil {
		return err
	}
	var res struct {
		Batches []importer.BatchView `json:"batches"`
	}
	if err := c.doJSON(ctx, http.MethodGet, fmt.Sprintf("/api/v1/imports/batches?limit=%d", *limit), nil, &res); err != nil {
		return err
	}
	if *jsonFlag {
		return printJSON(res.Batches)
	}
	if len(res.Batches) == 0 {
		fmt.Println("no import batches")
		return nil
	}
	for i := range res.Batches {
		b := &res.Batches[i]
		fmt.Printf("%s  %-11s  %-12s  %5d items  %4d files  %s\n",
			b.ID, b.Status, b.Mode, b.Stats.ImportedItems, b.Stats.ImportedAtts, b.Label)
	}
	return nil
}

func cmdImportStatus(ctx context.Context, c *Client, args []string, jsonOut bool) error {
	fs := flag.NewFlagSet("import status", flag.ContinueOnError)
	jsonFlag := fs.Bool("json", jsonOut, "JSON output")
	if err := parseFlagsInterleaved(fs, args); err != nil {
		return err
	}
	if fs.NArg() == 0 {
		return fmt.Errorf("usage: wzyrm import status <batch-id>")
	}
	var batch importer.BatchView
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/imports/batches/"+url.PathEscape(fs.Arg(0)), nil, &batch); err != nil {
		return err
	}
	if *jsonFlag {
		return printJSON(batch)
	}
	printImportBatchSummary(&batch)
	return nil
}

func cmdImportResume(ctx context.Context, c *Client, args []string, jsonOut bool) error {
	if err := rejectArgvTokens(args); err != nil {
		return err
	}
	fs := flag.NewFlagSet("import resume", flag.ContinueOnError)
	botTokenEnv := fs.String("bot-token-env", "", "Environment variable holding a Discord Bot token")
	botTokenStdin := fs.Bool("bot-token-stdin", false, "Read Discord Bot token from stdin")
	userTokenEnv := fs.String("user-token-env", "", "Environment variable holding a Discord User token")
	userTokenStdin := fs.Bool("user-token-stdin", false, "Read Discord User token from stdin")
	refreshBotEnv := fs.String("refresh-bot-token-env", "", "Optional Bot token env var for archive CDN refresh")
	refreshBotStdin := fs.Bool("refresh-bot-token-stdin", false, "Read optional Bot token from stdin for archive CDN refresh")
	wait := fs.Bool("wait", true, "Wait for batch completion")
	jsonFlag := fs.Bool("json", jsonOut, "JSON output")
	if err := parseFlagsInterleaved(fs, args); err != nil {
		return err
	}
	if fs.NArg() == 0 {
		return fmt.Errorf("usage: wzyrm import resume <batch-id> [--bot-token-env VAR | --user-token-env VAR]")
	}
	batchID := fs.Arg(0)

	hasBot := *botTokenEnv != "" || *botTokenStdin
	hasUser := *userTokenEnv != "" || *userTokenStdin
	if hasBot && hasUser {
		return fmt.Errorf("specify at most one of --bot-token-* or --user-token-*")
	}
	stdinCount := 0
	if *botTokenStdin {
		stdinCount++
	}
	if *userTokenStdin {
		stdinCount++
	}
	if *refreshBotStdin {
		stdinCount++
	}
	if stdinCount > 1 {
		return fmt.Errorf("only one *-stdin token flag may be specified at a time")
	}

	var req importer.ResumeBatchRequest
	resumedOK := false
	defer func() {
		if resumedOK {
			return
		}
		if req.SessionID != "" {
			_ = c.doJSON(ctx, http.MethodDelete, "/api/v1/imports/sessions/"+url.PathEscape(req.SessionID), nil, nil)
		}
		if req.RefreshSessionID != "" {
			_ = c.doJSON(ctx, http.MethodDelete, "/api/v1/imports/sessions/"+url.PathEscape(req.RefreshSessionID), nil, nil)
		}
	}()
	if hasBot {
		tok, err := readSecretFromEnvOrStdin(*botTokenEnv, *botTokenStdin, "bot token")
		if err != nil {
			return err
		}
		sess, err := createDiscordSessionCLI(ctx, c, importer.ModeAPIBot, tok)
		if err != nil {
			return err
		}
		req.SessionID = sess.SessionID
	} else if hasUser {
		tok, err := readSecretFromEnvOrStdin(*userTokenEnv, *userTokenStdin, "user token")
		if err != nil {
			return err
		}
		sess, err := createDiscordSessionCLI(ctx, c, importer.ModeAPIUser, tok)
		if err != nil {
			return err
		}
		req.SessionID = sess.SessionID
	}
	if *refreshBotEnv != "" || *refreshBotStdin {
		rtok, err := readSecretFromEnvOrStdin(*refreshBotEnv, *refreshBotStdin, "refresh bot token")
		if err != nil {
			return err
		}
		rsess, err := createDiscordSessionCLI(ctx, c, importer.ModeAPIBot, rtok)
		if err != nil {
			return err
		}
		req.RefreshSessionID = rsess.SessionID
	}

	var resumed importer.BatchView
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/imports/batches/"+url.PathEscape(batchID)+"/resume", req, &resumed); err != nil {
		return err
	}
	resumedOK = true
	finalBatch := &resumed
	if *wait {
		var err error
		finalBatch, err = waitForImportBatch(ctx, c, batchID, !*jsonFlag)
		if err != nil {
			return err
		}
	}
	if *jsonFlag {
		if err := printJSON(finalBatch); err != nil {
			return err
		}
	} else {
		printImportBatchSummary(finalBatch)
	}
	if *wait {
		switch finalBatch.Status {
		case "failed", "paused", "cancelled":
			msg := "import batch " + finalBatch.Status
			if finalBatch.Error != nil && *finalBatch.Error != "" {
				msg = *finalBatch.Error
			}
			return fmt.Errorf("import batch %s %s: %s", finalBatch.ID, finalBatch.Status, msg)
		}
	}
	return nil
}

func cmdImportAction(ctx context.Context, c *Client, action string, args []string, jsonOut bool) error {
	fs := flag.NewFlagSet("import "+action, flag.ContinueOnError)
	jsonFlag := fs.Bool("json", jsonOut, "JSON output")
	if err := parseFlagsInterleaved(fs, args); err != nil {
		return err
	}
	if fs.NArg() == 0 {
		return fmt.Errorf("usage: wzyrm import %s <batch-id>", action)
	}
	batchID := fs.Arg(0)
	var batch importer.BatchView
	if err := c.doJSON(ctx, http.MethodPost, "/api/v1/imports/batches/"+url.PathEscape(batchID)+"/"+action, nil, &batch); err != nil {
		return err
	}
	if *jsonFlag {
		return printJSON(batch)
	}
	printImportBatchSummary(&batch)
	return nil
}

func waitForImportBatch(ctx context.Context, c *Client, batchID string, showProgress bool) (*importer.BatchView, error) {
	ticker := time.NewTicker(400 * time.Millisecond)
	defer ticker.Stop()
	lastItems := -1
	for {
		var b importer.BatchView
		if err := c.doJSON(ctx, http.MethodGet, "/api/v1/imports/batches/"+url.PathEscape(batchID), nil, &b); err != nil {
			return nil, err
		}
		if showProgress && b.Stats.ImportedItems != lastItems {
			lastItems = b.Stats.ImportedItems
			fmt.Fprintf(os.Stderr, "\rimport %s: %s (%d items, %d files)...", b.ID, b.Status, b.Stats.ImportedItems, b.Stats.ImportedAtts)
		}
		switch b.Status {
		case "completed", "partial", "paused", "failed", "cancelled", "rolled_back":
			if showProgress {
				fmt.Fprintln(os.Stderr)
			}
			return &b, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-ticker.C:
		}
	}
}

func printImportBatchSummary(b *importer.BatchView) {
	fmt.Printf("batch %s  status=%s  mode=%s  label=%q\n", b.ID, b.Status, b.Mode, b.Label)
	fmt.Printf("  imported=%d  skipped_dup=%d  skipped_excluded=%d  attachments=%d (skipped=%d failed=%d, %d bytes)\n",
		b.Stats.ImportedItems, b.Stats.SkippedDuplicates, b.Stats.SkippedExcluded,
		b.Stats.ImportedAtts, b.Stats.SkippedAtts, b.Stats.FailedAtts, b.Stats.ImportedBytes)
	if b.Error != nil && *b.Error != "" {
		fmt.Printf("  error=%s\n", *b.Error)
	}
	if b.Rollback != nil {
		fmt.Printf("  rollback: deleted_items=%d removed_channels=%d preserved_channels=%d orphan_blobs=%d\n",
			b.Rollback.DeletedItems, len(b.Rollback.RemovedChannelIDs), len(b.Rollback.PreservedChannels), len(b.Rollback.OrphanBlobHashes))
	}
}
