package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/model"
)

type tabDumpStats struct {
	Total    int `json:"total"`
	Unfiled  int `json:"unfiled"`
	Archived int `json:"archived"`
	Pending  int `json:"pending"`
	AppTabs  int `json:"app_tabs"`
	Domains  int `json:"domains"`
}

func (s *Server) handleCreateTabDump(w http.ResponseWriter, r *http.Request) {
	channelID, slug, err := s.db.ResolveChannel(r.Context(), r.PathValue("id"))
	if err != nil {
		mapDBError(w, err)
		return
	}
	auth, ok := requireScope(w, r, "items:write:"+slug)
	if !ok {
		return
	}

	const maxTabDumpBody = 4 << 20
	rawBody, err := io.ReadAll(io.LimitReader(r.Body, maxTabDumpBody+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "failed to read request body")
		return
	}
	if len(rawBody) > maxTabDumpBody {
		writeError(w, http.StatusRequestEntityTooLarge, "tab dump payload too large")
		return
	}

	var req struct {
		Title        string               `json:"title"`
		SourceDevice string               `json:"source_device"`
		Browser      string               `json:"browser"`
		Tabs         []db.TabDumpTabInput `json:"tabs"`
	}
	if err := json.Unmarshal(rawBody, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if len(req.Tabs) == 0 {
		writeError(w, http.StatusBadRequest, "tabs array is required")
		return
	}

	sourceDevice := auth.sourceName(req.SourceDevice)
	if sourceDevice == "" {
		sourceDevice = strings.TrimSpace(r.Header.Get("X-Device-Name"))
	}
	if sourceDevice == "" {
		sourceDevice = strings.TrimSpace(req.Browser)
	}
	if sourceDevice == "" {
		sourceDevice = "browser"
	}

	res, err := s.db.CreateTabDump(r.Context(), db.CreateTabDumpInput{
		ChannelID:    channelID,
		Title:        req.Title,
		ActorID:      auth.ActorID,
		TokenID:      auth.TokenID,
		Scopes:       auth.Scopes,
		SourceDevice: sourceDevice,
		Browser:      req.Browser,
		Tabs:         req.Tabs,
	})
	if err != nil {
		mapDBError(w, err)
		return
	}

	res.ParentEvent.ClientID = r.Header.Get("X-Wzyrm-Client")
	s.bus.Publish(res.ParentEvent)
	s.bus.Publish(res.ThreadEvent)

	hasContent := false
	for _, child := range res.Children {
		if child.TabKind != "content" {
			continue
		}
		hasContent = true
		if s.xdl != nil && child.URL != "" {
			s.xdl.Enqueue(child.ItemID)
		}
		if s.autotag != nil {
			s.autotag.Enqueue(child.ItemID)
		}
	}
	if hasContent && s.unfurl != nil {
		s.unfurl.Trigger()
	}

	writeJSON(w, http.StatusCreated, map[string]any{
		"item":          res.Item,
		"thread":        res.Thread,
		"tab_count":     res.TabCount,
		"app_tab_count": res.AppTabCount,
	})
}

func resolveTabDumpThreadID(item *model.Item) string {
	if item == nil {
		return ""
	}
	if item.ReplyThreadID != nil && *item.ReplyThreadID != "" {
		return *item.ReplyThreadID
	}
	if tid, ok := item.Metadata["thread_id"].(string); ok {
		return strings.TrimSpace(tid)
	}
	return ""
}

func (s *Server) handleGetTabDump(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireScope(w, r, "channels:read"); !ok {
		return
	}

	item, err := s.db.GetItem(r.Context(), r.PathValue("itemId"))
	if err != nil {
		mapDBError(w, err)
		return
	}
	threadID := resolveTabDumpThreadID(item)
	if threadID == "" {
		writeError(w, http.StatusNotFound, "tab dump thread not found")
		return
	}

	thread, err := s.db.GetThread(r.Context(), threadID)
	if err != nil {
		mapDBError(w, err)
		return
	}
	tabs, err := s.db.ListAllThreadItems(r.Context(), threadID)
	if err != nil {
		mapDBError(w, err)
		return
	}
	s.markLinkedStatus(tabs)

	stats := computeTabDumpStats(item, tabs)
	writeJSON(w, http.StatusOK, map[string]any{
		"item":   item,
		"thread": thread,
		"tabs":   tabs,
		"stats":  stats,
	})
}

func computeTabDumpStats(parent *model.Item, tabs []model.Item) tabDumpStats {
	st := tabDumpStats{
		Unfiled: len(tabs),
	}
	if parent != nil {
		switch v := parent.Metadata["total_tabs"].(type) {
		case float64:
			st.Total = int(v)
		case int:
			st.Total = v
		}
	}
	if st.Total < st.Unfiled {
		st.Total = st.Unfiled
	}

	domainSet := make(map[string]struct{})
	for _, it := range tabs {
		if kind, _ := it.Metadata["tab_kind"].(string); kind == "app" {
			st.AppTabs++
		}
		isPending := false
		isReady := false
		for _, l := range it.Links {
			if l.Domain != "" {
				domainSet[strings.ToLower(l.Domain)] = struct{}{}
			}
			switch l.Status {
			case "pending":
				isPending = true
			case "ready":
				isReady = true
			}
		}
		if isPending {
			st.Pending++
		} else if isReady || len(it.Attachments) > 0 {
			st.Archived++
		}
	}
	st.Domains = len(domainSet)
	return st
}

func (s *Server) handleAutoExtractTabDump(w http.ResponseWriter, r *http.Request) {
	item, err := s.db.GetItem(r.Context(), r.PathValue("itemId"))
	if err != nil {
		mapDBError(w, err)
		return
	}
	auth, ok := requireScope(w, r, "items:write:"+item.ChannelSlug)
	if !ok {
		return
	}

	threadID := resolveTabDumpThreadID(item)
	if threadID == "" {
		writeError(w, http.StatusNotFound, "tab dump thread not found")
		return
	}

	tabs, err := s.db.ListAllThreadItems(r.Context(), threadID)
	if err != nil {
		mapDBError(w, err)
		return
	}
	channels, err := s.db.ListChannels(r.Context())
	if err != nil {
		mapDBError(w, err)
		return
	}
	chBySlug := make(map[string]model.Channel, len(channels))
	for _, ch := range channels {
		chBySlug[strings.ToLower(ch.Slug)] = ch
	}

	type extractPlan struct {
		tab      model.Item
		targetCh model.Channel
		addTags  []string
	}

	var plans []extractPlan
	for _, tab := range tabs {
		targetSlug, ruleTags, err := s.db.EvaluateRoutingRulesForItem(r.Context(), &tab)
		if err != nil {
			mapDBError(w, err)
			return
		}

		fromRule := targetSlug != ""
		if targetSlug == "" {
			// Smart channel-name fallback: match an existing item tag to a non-default channel slug.
			for _, tg := range tab.Tags {
				cand := strings.ToLower(strings.TrimSpace(tg.Name))
				if cand == "" || cand == "_" || cand == strings.ToLower(item.ChannelSlug) {
					continue
				}
				if _, exists := chBySlug[cand]; exists {
					targetSlug = cand
					break
				}
			}
		}

		if targetSlug == "" {
			continue
		}
		cleanTarget := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(targetSlug), "#"))
		targetCh, exists := chBySlug[cleanTarget]
		if !exists {
			continue
		}
		if !fromRule && targetCh.ID == item.ChannelID {
			continue
		}
		if !db.TokenHasScope(auth.Scopes, "items:write:"+targetCh.Slug) {
			writeError(w, http.StatusForbidden, "missing required scope: items:write:"+targetCh.Slug)
			return
		}
		plans = append(plans, extractPlan{
			tab:      tab,
			targetCh: targetCh,
			addTags:  ruleTags,
		})
	}

	movedIDs := make([]string, 0, len(plans))
	for _, pl := range plans {
		targetID := pl.targetCh.ID
		_, events, err := s.db.UpdateItem(r.Context(), pl.tab.ID, db.UpdateItemInput{
			TokenID:     auth.TokenID,
			Scopes:      auth.Scopes,
			ChannelID:   &targetID,
			ClearThread: true,
		}, auth.ActorID)
		if err != nil {
			mapDBError(w, err)
			return
		}
		s.publishItemChanges(r.Context(), pl.tab.ChannelSlug, events...)

		if len(pl.addTags) > 0 {
			if _, tagEv, err := s.db.ModifyItemTags(r.Context(), pl.tab.ID, pl.addTags, nil, "rule", auth.ActorID, auth.Scopes...); err == nil && tagEv != nil {
				s.bus.Publish(tagEv)
			}
		}
		movedIDs = append(movedIDs, pl.tab.ID)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"moved":     len(movedIDs),
		"remaining": len(tabs) - len(movedIDs),
		"moved_ids": movedIDs,
	})
}

func (s *Server) handleBatchItems(w http.ResponseWriter, r *http.Request) {
	auth, ok := requireAnyItemWriteScope(w, r)
	if !ok {
		return
	}
	var req struct {
		ItemIDs       []string         `json:"item_ids"`
		AttachmentIDs []string         `json:"attachment_ids"`
		Action        string           `json:"action"`
		ExpectedSeqs  map[string]int64 `json:"expected_seqs"`
		ChannelSlug   string           `json:"channel_slug"`
		ChannelID     string           `json:"channel_id"`
		ClearThread   bool             `json:"clear_thread"`
		AddTags       []string         `json:"add_tags"`
		RemoveTags    []string         `json:"remove_tags"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}

	action := strings.ToLower(strings.TrimSpace(req.Action))
	switch action {
	case "move", "tag", "delete", "delete_if_current":
	default:
		writeError(w, http.StatusBadRequest, "action must be move, tag, delete, or delete_if_current")
		return
	}

	targets, field := req.ItemIDs, "item_ids"
	if req.AttachmentIDs != nil {
		if action != "tag" {
			writeError(w, http.StatusBadRequest, "attachment_ids requires the tag action")
			return
		}
		targets, field = req.AttachmentIDs, "attachment_ids"
	}
	seen := make(map[string]struct{}, len(targets))
	ids := make([]string, 0, len(targets))
	for _, raw := range targets {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	if len(ids) == 0 || len(ids) > 500 {
		writeError(w, http.StatusBadRequest, field+" must contain between 1 and 500 IDs")
		return
	}

	var targetCh *model.Channel
	if action == "move" {
		targetRef := strings.TrimSpace(req.ChannelID)
		if targetRef == "" {
			targetRef = strings.TrimSpace(req.ChannelSlug)
		}
		if targetRef == "" {
			writeError(w, http.StatusBadRequest, "channel_slug or channel_id required for move")
			return
		}
		ch, err := s.db.GetChannel(r.Context(), targetRef)
		if err != nil {
			mapDBError(w, err)
			return
		}
		if _, ok := requireScope(w, r, "items:write:"+ch.Slug); !ok {
			return
		}
		targetCh = ch
	}
	if action == "tag" && len(req.AddTags) == 0 && len(req.RemoveTags) == 0 {
		writeError(w, http.StatusBadRequest, "add_tags or remove_tags required for tag action")
		return
	}
	if req.AttachmentIDs != nil {
		items, events, err := s.db.BatchModifyAttachmentTags(r.Context(), ids, req.AddTags, req.RemoveTags, "manual", auth.ActorID, auth.Scopes...)
		if err != nil {
			mapDBError(w, err)
			return
		}
		for i := range events {
			s.bus.Publish(&events[i])
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "affected": len(ids), "affected_items": len(items)})
		return
	}

	if action == "delete_if_current" {
		for _, id := range ids {
			if req.ExpectedSeqs[id] <= 0 || len(req.ExpectedSeqs) != len(ids) {
				writeError(w, http.StatusBadRequest, "expected_seqs must contain one revision per item")
				return
			}
		}
	}

	// Verify per-channel write scope on every target item before mutating any row.
	items := make([]*model.Item, 0, len(ids))
	for _, id := range ids {
		it, err := s.db.GetItem(r.Context(), id)
		if err != nil {
			if errors.Is(err, db.ErrNotFound) {
				continue
			}
			mapDBError(w, err)
			return
		}
		if _, ok := requireScope(w, r, "items:write:"+it.ChannelSlug); !ok {
			return
		}
		items = append(items, it)
	}

	if action == "delete_if_current" {
		events, err := s.db.SoftDeleteItemsIfCurrent(r.Context(), ids, req.ExpectedSeqs, auth.ActorID, auth.Scopes...)
		if err != nil {
			mapDBError(w, err)
			return
		}
		s.publishItemChanges(r.Context(), "", events...)
		versions := make(map[string]time.Time, len(events))
		for _, event := range events {
			versions[event.ItemID] = event.Timestamp
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "affected": len(events), "deletion_versions": versions})
		return
	}

	affected := 0
	for _, it := range items {
		switch action {
		case "move":
			targetID := targetCh.ID
			_, events, err := s.db.UpdateItem(r.Context(), it.ID, db.UpdateItemInput{
				TokenID:     auth.TokenID,
				Scopes:      auth.Scopes,
				ChannelID:   &targetID,
				ClearThread: req.ClearThread,
			}, auth.ActorID)
			if err != nil {
				mapDBError(w, err)
				return
			}
			s.publishItemChanges(r.Context(), it.ChannelSlug, events...)
			affected++
		case "tag":
			_, ev, err := s.db.ModifyItemTags(r.Context(), it.ID, req.AddTags, req.RemoveTags, "manual", auth.ActorID, auth.Scopes...)
			if err != nil {
				mapDBError(w, err)
				return
			}
			s.bus.Publish(ev)
			affected++
		case "delete":
			ev, err := s.db.SoftDeleteItem(r.Context(), it.ID, auth.ActorID, auth.Scopes...)
			if err != nil {
				mapDBError(w, err)
				return
			}
			s.publishItemChanges(r.Context(), "", ev)
			affected++
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"affected": affected,
	})
}
