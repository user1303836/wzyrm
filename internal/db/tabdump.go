package db

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/user1303836/wzyrm/internal/model"
)

type TabDumpTabInput struct {
	URL        string `json:"url"`
	Title      string `json:"title,omitempty"`
	FaviconURL string `json:"favicon_url,omitempty"`
	Group      string `json:"group,omitempty"`
	Pinned     bool   `json:"pinned,omitempty"`
}

type CreateTabDumpInput struct {
	ChannelID    string
	Title        string
	ActorID      string
	SourceDevice string
	Browser      string
	Tabs         []TabDumpTabInput
}

type TabDumpChild struct {
	ItemID  string
	URL     string
	TabKind string
}

type TabDumpResult struct {
	Item        *model.Item
	Thread      *model.Thread
	ParentEvent *model.Event
	ThreadEvent *model.Event
	TabCount    int
	AppTabCount int
	Children    []TabDumpChild
}

var appTabHosts = map[string]bool{
	"mail.google.com":          true,
	"calendar.google.com":      true,
	"meet.google.com":          true,
	"drive.google.com":         true,
	"docs.google.com":          true,
	"sheets.google.com":        true,
	"slides.google.com":        true,
	"forms.google.com":         true,
	"contacts.google.com":      true,
	"keep.google.com":          true,
	"messages.google.com":      true,
	"voice.google.com":         true,
	"photos.google.com":        true,
	"chat.google.com":          true,
	"app.slack.com":            true,
	"figma.com":                true,
	"notion.so":                true,
	"notion.site":              true,
	"linear.app":               true,
	"web.whatsapp.com":         true,
	"web.telegram.org":         true,
	"outlook.live.com":         true,
	"outlook.office.com":       true,
	"outlook.office365.com":    true,
	"teams.microsoft.com":      true,
	"trello.com":               true,
	"asana.com":                true,
	"airtable.com":             true,
	"miro.com":                 true,
	"excalidraw.com":           true,
	"todoist.com":              true,
	"app.todoist.com":          true,
	"ticktick.com":             true,
	"mail.proton.me":           true,
	"calendar.proton.me":       true,
	"drive.proton.me":          true,
	"fastmail.com":             true,
	"app.fastmail.com":         true,
	"icloud.com":               true,
	"app.hey.com":              true,
	"mail.yahoo.com":           true,
	"console.aws.amazon.com":   true,
	"console.cloud.google.com": true,
	"portal.azure.com":         true,
	"dash.cloudflare.com":      true,
	"app.netlify.com":          true,
	"chatgpt.com":              true,
	"chat.openai.com":          true,
	"claude.ai":                true,
	"gemini.google.com":        true,
	"aistudio.google.com":      true,
	"localhost":                true,
	"127.0.0.1":                true,
	"::1":                      true,
}

func IsDumpableTabURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return false
	}
	return strings.TrimSpace(u.Hostname()) != ""
}

// ClassifyTabURL labels logged-in web apps / utility pages as "app" so they preserve browser
// titles without scraping sign-in walls; everything else is classified as "content".
func ClassifyTabURL(raw string) (kind string, domain string) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "content", ""
	}
	host := strings.ToLower(strings.TrimPrefix(u.Hostname(), "www."))
	p := strings.ToLower(strings.TrimRight(u.Path, "/"))

	if appTabHosts[host] ||
		strings.HasPrefix(host, "mail.") ||
		strings.HasPrefix(host, "calendar.") ||
		strings.HasPrefix(host, "accounts.") ||
		strings.HasPrefix(host, "auth.") ||
		strings.HasPrefix(host, "login.") ||
		strings.HasPrefix(host, "sso.") ||
		strings.HasSuffix(host, ".slack.com") {
		return "app", host
	}

	switch host {
	case "discord.com":
		if p == "" || p == "/app" || strings.HasPrefix(p, "/channels") {
			return "app", host
		}
	case "slack.com":
		if p == "" || strings.HasPrefix(p, "/client") {
			return "app", host
		}
	case "github.com":
		if p == "" || p == "/notifications" || p == "/dashboard" || p == "/pulls" || p == "/issues" || strings.HasPrefix(p, "/settings") {
			return "app", host
		}
	case "gitlab.com":
		if p == "" || strings.HasPrefix(p, "/dashboard") {
			return "app", host
		}
	case "x.com", "twitter.com":
		if p == "" || p == "/home" || p == "/notifications" || p == "/messages" || p == "/explore" {
			return "app", host
		}
	case "youtube.com":
		if p == "" || strings.HasPrefix(p, "/feed") {
			return "app", host
		}
	case "vercel.com", "supabase.com":
		if p == "" || strings.HasPrefix(p, "/dashboard") {
			return "app", host
		}
	}

	if p == "/login" || p == "/signin" || p == "/sign-in" || strings.HasPrefix(p, "/oauth") || strings.HasPrefix(p, "/sso/") {
		return "app", host
	}
	return "content", host
}

func (d *DB) CreateTabDump(ctx context.Context, in CreateTabDumpInput) (*TabDumpResult, error) {
	type preparedTab struct {
		url        string
		title      string
		faviconURL string
		group      string
		pinned     bool
		kind       string
		domain     string
	}

	seenURL := make(map[string]struct{}, len(in.Tabs))
	domainSet := make(map[string]struct{})
	prepared := make([]preparedTab, 0, len(in.Tabs))
	appCount := 0

	for _, raw := range in.Tabs {
		cleanURL := strings.TrimSpace(raw.URL)
		if !IsDumpableTabURL(cleanURL) {
			continue
		}
		if _, dup := seenURL[cleanURL]; dup {
			continue
		}
		seenURL[cleanURL] = struct{}{}

		kind, dom := ClassifyTabURL(cleanURL)
		if kind == "app" {
			appCount++
		}
		if dom != "" {
			domainSet[dom] = struct{}{}
		}
		fav := strings.TrimSpace(raw.FaviconURL)
		if fav != "" && !IsDumpableTabURL(fav) {
			fav = ""
		}
		prepared = append(prepared, preparedTab{
			url:        cleanURL,
			title:      strings.TrimSpace(raw.Title),
			faviconURL: fav,
			group:      strings.TrimSpace(raw.Group),
			pinned:     raw.Pinned,
			kind:       kind,
			domain:     dom,
		})
	}
	if len(prepared) == 0 {
		return nil, fmt.Errorf("%w: at least one valid http(s) tab URL is required", ErrInvalidInput)
	}

	d.writeMu.Lock()
	defer d.writeMu.Unlock()

	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var chID, chSlug string
	err = tx.QueryRowContext(ctx, `SELECT id, slug FROM channels WHERE id = ? OR slug = ?`, in.ChannelID, in.ChannelID).Scan(&chID, &chSlug)
	if err != nil {
		return nil, ErrNotFound
	}

	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339Nano)
	createdLabel := now.Local().Format("01/02/2006")
	title := strings.TrimSpace(in.Title)
	if title == "" {
		title = createdLabel + " Tab Dump"
	}

	parentItemID := d.NewID()
	threadID := d.NewID()

	parentMeta := map[string]any{
		"kind":          "tab_dump",
		"thread_id":     threadID,
		"browser":       strings.TrimSpace(in.Browser),
		"total_tabs":    len(prepared),
		"app_tabs":      appCount,
		"domains_count": len(domainSet),
		"created_label": createdLabel,
	}
	parentMetaBytes, _ := json.Marshal(parentMeta)

	parentSeq, err := d.nextSeqTx(ctx, tx)
	if err != nil {
		return nil, err
	}

	_, err = tx.ExecContext(ctx, `
		INSERT INTO items (id, seq, channel_id, thread_id, author_kind, author_name, actor_id, source_device,
		                   body, pinned, pinned_at, pinned_by, expires_at, metadata_json, created_at, updated_at)
		VALUES (?, ?, ?, NULL, 'user', '', ?, ?, ?, 0, NULL, '', NULL, ?, ?, ?)
	`, parentItemID, parentSeq, chID, in.ActorID, in.SourceDevice, title, string(parentMetaBytes), nowStr, nowStr)
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO items_fts (item_id, body, filenames, extracted_text, link_text, tags) VALUES (?, ?, '', '', '', '')`,
		parentItemID, title); err != nil {
		return nil, err
	}

	thread := &model.Thread{
		ID:             threadID,
		ChannelID:      chID,
		ParentItemID:   &parentItemID,
		Title:          title,
		CreatedAt:      now,
		LastActivityAt: now,
		ItemCount:      len(prepared),
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO threads (id, channel_id, parent_item_id, title, icon, archived, created_at, last_activity_at)
		VALUES (?, ?, ?, ?, '', 0, ?, ?)
	`, thread.ID, thread.ChannelID, parentItemID, thread.Title, nowStr, nowStr)
	if err != nil {
		return nil, err
	}

	children := make([]TabDumpChild, 0, len(prepared))
	for _, tab := range prepared {
		childID := d.NewID()
		childSeq, err := d.nextSeqTx(ctx, tx)
		if err != nil {
			return nil, err
		}

		childMeta := map[string]any{
			"tab_kind": tab.kind,
			"tab_url":  tab.url,
		}
		if tab.title != "" {
			childMeta["tab_title"] = tab.title
		}
		if tab.group != "" {
			childMeta["tab_group"] = tab.group
		}
		if tab.faviconURL != "" {
			childMeta["favicon_url"] = tab.faviconURL
		}
		if tab.pinned {
			childMeta["pinned"] = true
		}
		childMetaBytes, _ := json.Marshal(childMeta)

		_, err = tx.ExecContext(ctx, `
			INSERT INTO items (id, seq, channel_id, thread_id, author_kind, author_name, actor_id, source_device,
			                   body, pinned, pinned_at, pinned_by, expires_at, metadata_json, created_at, updated_at)
			VALUES (?, ?, ?, ?, 'user', '', ?, ?, ?, 0, NULL, '', NULL, ?, ?, ?)
		`, childID, childSeq, chID, threadID, in.ActorID, in.SourceDevice, tab.url, string(childMetaBytes), nowStr, nowStr)
		if err != nil {
			return nil, err
		}

		embedStatus := "pending"
		embedTitle := tab.title
		if tab.kind == "app" {
			embedStatus = "ready"
			if embedTitle == "" {
				embedTitle = tab.domain
			}
		}

		_, err = tx.ExecContext(ctx, `
			INSERT INTO link_embeds (id, item_id, url, canonical_url, domain, title, description, status, created_at)
			VALUES (?, ?, ?, ?, ?, ?, '', ?, ?)
		`, d.NewID(), childID, tab.url, tab.url, tab.domain, embedTitle, embedStatus, nowStr)
		if err != nil {
			return nil, err
		}

		linkText := strings.TrimSpace(strings.Join([]string{tab.url, tab.domain, embedTitle}, " "))
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO items_fts (item_id, body, filenames, extracted_text, link_text, tags) VALUES (?, ?, '', '', ?, '')`,
			childID, tab.url, linkText); err != nil {
			return nil, err
		}

		children = append(children, TabDumpChild{
			ItemID:  childID,
			URL:     tab.url,
			TabKind: tab.kind,
		})
	}

	parentItem, err := d.getItemQ(ctx, tx, parentItemID)
	if err != nil {
		return nil, err
	}

	parentEv := &model.Event{
		Type:      "item.created",
		ChannelID: chID,
		ItemID:    parentItemID,
		ActorID:   in.ActorID,
		Timestamp: now,
		Payload:   parentItem,
	}
	if err := d.appendEventTx(ctx, tx, parentEv); err != nil {
		return nil, err
	}

	threadEv := &model.Event{
		Type:      "thread.created",
		ChannelID: chID,
		ThreadID:  &threadID,
		ActorID:   in.ActorID,
		Timestamp: now,
		Payload:   thread,
	}
	if err := d.appendEventTx(ctx, tx, threadEv); err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}

	return &TabDumpResult{
		Item:        parentItem,
		Thread:      thread,
		ParentEvent: parentEv,
		ThreadEvent: threadEv,
		TabCount:    len(prepared),
		AppTabCount: appCount,
		Children:    children,
	}, nil
}

// ListAllThreadItems returns every active hydrated item in a thread in chronological order.
func (d *DB) ListAllThreadItems(ctx context.Context, threadID string) ([]model.Item, error) {
	return d.queryAndHydrateItems(ctx, `
		SELECT `+itemSelectColumns+`
		FROM items i
		JOIN channels c ON c.id = i.channel_id
		WHERE i.thread_id = ? AND i.deleted_at IS NULL
		ORDER BY i.id ASC
		LIMIT 2000
	`, []any{threadID}, true)
}

// EvaluateRoutingRulesForItem evaluates active routing rules against an existing hydrated item.
func (d *DB) EvaluateRoutingRulesForItem(ctx context.Context, item *model.Item) (targetChannelSlug string, addTags []string, err error) {
	if item == nil {
		return "", nil, nil
	}
	rules, err := d.ListRoutingRules(ctx)
	if err != nil || len(rules) == 0 {
		return "", nil, err
	}

	domainSet := make(map[string]struct{})
	var domains []string
	addDomain := func(dom string) {
		dom = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(dom)), "www.")
		if dom == "" {
			return
		}
		if _, ok := domainSet[dom]; !ok {
			domainSet[dom] = struct{}{}
			domains = append(domains, dom)
		}
	}
	for _, l := range item.Links {
		addDomain(l.Domain)
		if u, err := url.Parse(l.URL); err == nil {
			addDomain(u.Hostname())
		}
	}
	for _, raw := range ExtractURLs(item.Body) {
		if u, err := url.Parse(raw); err == nil {
			addDomain(u.Hostname())
		}
	}

	kinds := make(map[string]bool)
	exts := make(map[string]bool)
	lowerFilenames := make([]string, 0, len(item.Attachments))
	for _, att := range item.Attachments {
		if att.Kind != "" {
			kinds[strings.ToLower(att.Kind)] = true
		}
		if ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(att.Filename)), "."); ext != "" {
			exts[ext] = true
		}
		if att.Filename != "" {
			lowerFilenames = append(lowerFilenames, strings.ToLower(att.Filename))
		}
	}
	if len(domains) > 0 {
		kinds["link"] = true
	}
	if strings.TrimSpace(item.Body) != "" && len(item.Attachments) == 0 {
		kinds["note"] = true
	}

	var textParts []string
	textParts = append(textParts, item.Body)
	for _, l := range item.Links {
		if l.Title != "" {
			textParts = append(textParts, l.Title)
		}
		if l.Description != "" {
			textParts = append(textParts, l.Description)
		}
	}
	if title, _ := item.Metadata["tab_title"].(string); title != "" {
		textParts = append(textParts, title)
	}
	lowerText := strings.ToLower(strings.Join(textParts, " "))
	lowerSrcSlug := strings.ToLower(item.ChannelSlug)
	seenTags := make(map[string]struct{})

	for _, rule := range rules {
		if !rule.Enabled {
			continue
		}
		if !ruleMatches(rule, lowerSrcSlug, domains, kinds, exts, lowerText, lowerFilenames) {
			continue
		}
		if targetChannelSlug == "" && rule.ActionChannelSlug != "" {
			targetChannelSlug = rule.ActionChannelSlug
		}
		for _, t := range rule.ActionAddTags {
			if _, ok := seenTags[t]; !ok {
				seenTags[t] = struct{}{}
				addTags = append(addTags, t)
			}
		}
	}
	return targetChannelSlug, addTags, nil
}
