package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/model"
	"github.com/user1303836/wzyrm/internal/storage"
	"github.com/user1303836/wzyrm/internal/themes"
)

func (s *Server) handleListViews(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireScope(w, r, "channels:read"); !ok {
		return
	}
	views, err := s.db.ListSavedViews(r.Context())
	if err != nil {
		mapDBError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, views)
}

func (s *Server) handleCreateView(w http.ResponseWriter, r *http.Request) {
	auth, ok := requireAnyScope(w, r, "prefs:write", "channels:write")
	if !ok {
		return
	}
	var req struct {
		Name      string                `json:"name"`
		Icon      string                `json:"icon"`
		Query     string                `json:"query"`
		ViewState *model.SavedViewState `json:"view_state"`
		Position  *int                  `json:"position"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	v, ev, err := s.db.CreateSavedView(r.Context(), db.CreateSavedViewInput{
		Name:      req.Name,
		Icon:      req.Icon,
		Query:     req.Query,
		ViewState: req.ViewState,
		Position:  req.Position,
	}, auth.ActorID)
	if err != nil {
		if strings.Contains(err.Error(), "required") {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		mapDBError(w, err)
		return
	}
	s.bus.Publish(ev)
	writeJSON(w, http.StatusCreated, v)
}

func (s *Server) handleUpdateView(w http.ResponseWriter, r *http.Request) {
	auth, ok := requireAnyScope(w, r, "prefs:write", "channels:write")
	if !ok {
		return
	}
	var req struct {
		Name      *string               `json:"name"`
		Icon      *string               `json:"icon"`
		Query     *string               `json:"query"`
		ViewState *model.SavedViewState `json:"view_state"`
		Position  *int                  `json:"position"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	v, ev, err := s.db.UpdateSavedView(r.Context(), r.PathValue("id"), db.UpdateSavedViewInput{
		Name:      req.Name,
		Icon:      req.Icon,
		Query:     req.Query,
		ViewState: req.ViewState,
		Position:  req.Position,
	}, auth.ActorID)
	if err != nil {
		if strings.Contains(err.Error(), "cannot be empty") {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		mapDBError(w, err)
		return
	}
	s.bus.Publish(ev)
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) handleDeleteView(w http.ResponseWriter, r *http.Request) {
	s.deleteView(w, r, false)
}

func (s *Server) handleDeleteCurrentView(w http.ResponseWriter, r *http.Request) {
	s.deleteView(w, r, true)
}

func (s *Server) deleteView(w http.ResponseWriter, r *http.Request, conditional bool) {
	auth, ok := requireAnyScope(w, r, "prefs:write", "channels:write")
	if !ok {
		return
	}
	var expected *model.SavedView
	if conditional {
		expected = &model.SavedView{}
		if err := json.NewDecoder(r.Body).Decode(expected); err != nil || expected.ID != r.PathValue("id") {
			writeError(w, http.StatusBadRequest, "invalid saved view snapshot")
			return
		}
	}
	ev, err := s.db.DeleteSavedViewIfCurrent(r.Context(), r.PathValue("id"), auth.ActorID, expected)
	if err != nil {
		mapDBError(w, err)
		return
	}
	s.bus.Publish(ev)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleListRules(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireScope(w, r, "channels:read"); !ok {
		return
	}
	rules, err := s.db.ListRoutingRules(r.Context())
	if err != nil {
		mapDBError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rules)
}

func (s *Server) handleCreateRule(w http.ResponseWriter, r *http.Request) {
	auth, ok := requireAnyScope(w, r, "prefs:write", "channels:write")
	if !ok {
		return
	}
	var req struct {
		Name              string   `json:"name"`
		Enabled           *bool    `json:"enabled"`
		Priority          int      `json:"priority"`
		MatchChannel      string   `json:"match_channel"`
		MatchDomain       string   `json:"match_domain"`
		MatchKind         string   `json:"match_kind"`
		MatchExt          string   `json:"match_ext"`
		MatchContains     string   `json:"match_contains"`
		ActionChannelSlug string   `json:"action_channel_slug"`
		ActionAddTags     []string `json:"action_add_tags"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	rule, ev, err := s.db.CreateRoutingRule(r.Context(), db.CreateRoutingRuleInput{
		Name:              req.Name,
		Enabled:           req.Enabled,
		Priority:          req.Priority,
		MatchChannel:      req.MatchChannel,
		MatchDomain:       req.MatchDomain,
		MatchKind:         req.MatchKind,
		MatchExt:          req.MatchExt,
		MatchContains:     req.MatchContains,
		ActionChannelSlug: req.ActionChannelSlug,
		ActionAddTags:     req.ActionAddTags,
	}, auth.ActorID)
	if err != nil {
		if strings.Contains(err.Error(), "required") {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		mapDBError(w, err)
		return
	}
	s.bus.Publish(ev)
	writeJSON(w, http.StatusCreated, rule)
}

func (s *Server) handleUpdateRule(w http.ResponseWriter, r *http.Request) {
	auth, ok := requireAnyScope(w, r, "prefs:write", "channels:write")
	if !ok {
		return
	}
	var req struct {
		Name              *string  `json:"name"`
		Enabled           *bool    `json:"enabled"`
		Priority          *int     `json:"priority"`
		MatchChannel      *string  `json:"match_channel"`
		MatchDomain       *string  `json:"match_domain"`
		MatchKind         *string  `json:"match_kind"`
		MatchExt          *string  `json:"match_ext"`
		MatchContains     *string  `json:"match_contains"`
		ActionChannelSlug *string  `json:"action_channel_slug"`
		ActionAddTags     []string `json:"action_add_tags"`
	}
	rawBytes, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil || json.Unmarshal(rawBytes, &req) != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	var rawMap map[string]json.RawMessage
	_ = json.Unmarshal(rawBytes, &rawMap)
	_, setTags := rawMap["action_add_tags"]

	rule, ev, err := s.db.UpdateRoutingRule(r.Context(), r.PathValue("id"), db.UpdateRoutingRuleInput{
		Name:              req.Name,
		Enabled:           req.Enabled,
		Priority:          req.Priority,
		MatchChannel:      req.MatchChannel,
		MatchDomain:       req.MatchDomain,
		MatchKind:         req.MatchKind,
		MatchExt:          req.MatchExt,
		MatchContains:     req.MatchContains,
		ActionChannelSlug: req.ActionChannelSlug,
		ActionAddTags:     req.ActionAddTags,
		SetActionAddTags:  setTags,
	}, auth.ActorID)
	if err != nil {
		if strings.Contains(err.Error(), "cannot be empty") {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		mapDBError(w, err)
		return
	}
	s.bus.Publish(ev)
	writeJSON(w, http.StatusOK, rule)
}

func (s *Server) handleDeleteRule(w http.ResponseWriter, r *http.Request) {
	auth, ok := requireAnyScope(w, r, "prefs:write", "channels:write")
	if !ok {
		return
	}
	ev, err := s.db.DeleteRoutingRule(r.Context(), r.PathValue("id"), auth.ActorID)
	if err != nil {
		mapDBError(w, err)
		return
	}
	s.bus.Publish(ev)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleListThemes(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireScope(w, r, "channels:read"); !ok {
		return
	}
	list, err := s.themes.List()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

const (
	maxThemeJSONBytes              = 2*themes.MaxCSSBytes + 65536
	maxThemeMultipartBytes         = themes.MaxCSSBytes + 256*1024
	maxThemeValidateMultipartBytes = 2*themes.MaxCSSBytes + 256*1024
)

type themeUploadPayload struct {
	id         string
	css        string
	replace    *bool
	ifRevision string
}

func etagMatches(headerVal, rev string) bool {
	if strings.TrimSpace(headerVal) == "" || rev == "" {
		return false
	}
	want := `"` + rev + `"`
	for _, part := range strings.Split(headerVal, ",") {
		tag := strings.TrimSpace(part)
		if tag == "*" {
			return true
		}
		tag = strings.TrimPrefix(tag, "W/")
		if tag == want {
			return true
		}
	}
	return false
}

func parseThemeUploadPayload(w http.ResponseWriter, r *http.Request, maxJSON, maxMultipart int64, allowOversizedCSS bool) (themeUploadPayload, int, string) {
	var out themeUploadPayload
	ct := r.Header.Get("Content-Type")
	if strings.HasPrefix(ct, "multipart/form-data") {
		r.Body = http.MaxBytesReader(w, r.Body, maxMultipart)
		if err := r.ParseMultipartForm(themes.MaxCSSBytes + 64*1024); err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				return out, http.StatusRequestEntityTooLarge, themes.ErrTooLarge.Error()
			}
			return out, http.StatusBadRequest, "invalid multipart form"
		}
		if r.MultipartForm != nil {
			defer r.MultipartForm.RemoveAll()
		}
		out.id = strings.TrimSpace(r.FormValue("id"))
		if repStr := strings.TrimSpace(r.FormValue("replace")); repStr != "" {
			b, err := strconv.ParseBool(repStr)
			if err != nil {
				return out, http.StatusBadRequest, "invalid replace value"
			}
			out.replace = &b
		}
		out.ifRevision = strings.TrimSpace(r.FormValue("if_revision"))

		f, fh, err := r.FormFile("file")
		if err != nil {
			return out, http.StatusBadRequest, "missing file field"
		}
		defer f.Close()
		readLimit := int64(themes.MaxCSSBytes + 1)
		if allowOversizedCSS {
			readLimit = maxMultipart
		}
		raw, err := io.ReadAll(io.LimitReader(f, readLimit))
		if err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				return out, http.StatusRequestEntityTooLarge, themes.ErrTooLarge.Error()
			}
			return out, http.StatusBadRequest, "failed to read file"
		}
		out.css = string(raw)
		if out.id == "" && fh != nil {
			out.id = strings.TrimSuffix(filepath.Base(fh.Filename), ".css")
		}
	} else {
		rawBody, err := io.ReadAll(io.LimitReader(r.Body, maxJSON+1))
		if err != nil {
			return out, http.StatusBadRequest, "failed to read request body"
		}
		if int64(len(rawBody)) > maxJSON {
			return out, http.StatusRequestEntityTooLarge, themes.ErrTooLarge.Error()
		}
		var req struct {
			ID         string `json:"id"`
			CSS        string `json:"css"`
			Replace    *bool  `json:"replace"`
			IfRevision string `json:"if_revision"`
		}
		if err := json.Unmarshal(rawBody, &req); err != nil {
			return out, http.StatusBadRequest, "invalid JSON"
		}
		out.id = strings.TrimSpace(req.ID)
		out.css = req.CSS
		out.replace = req.Replace
		out.ifRevision = strings.TrimSpace(req.IfRevision)
	}

	if out.replace == nil {
		if repStr := strings.TrimSpace(r.URL.Query().Get("replace")); repStr != "" {
			b, err := strconv.ParseBool(repStr)
			if err != nil {
				return out, http.StatusBadRequest, "invalid replace query parameter"
			}
			out.replace = &b
		}
	}
	if out.ifRevision == "" {
		if qRev := strings.TrimSpace(r.URL.Query().Get("if_revision")); qRev != "" {
			out.ifRevision = qRev
		} else if ifMatch := strings.TrimSpace(r.Header.Get("If-Match")); ifMatch != "" && ifMatch != "*" {
			out.ifRevision = strings.Trim(strings.TrimPrefix(ifMatch, "W/"), "\"")
		}
	}
	return out, 0, ""
}

func (s *Server) handleGetThemeCSS(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireScope(w, r, "channels:read"); !ok {
		return
	}
	file := r.PathValue("file")
	if !strings.HasSuffix(file, ".css") {
		writeError(w, http.StatusNotFound, "theme not found")
		return
	}
	id := strings.TrimSuffix(file, ".css")
	raw, meta, err := s.themes.Read(id)
	if err != nil {
		switch {
		case errors.Is(err, themes.ErrNotFound), errors.Is(err, themes.ErrInvalidSlug), errors.Is(err, themes.ErrUnsafeFile):
			writeError(w, http.StatusNotFound, "theme not found")
		case errors.Is(err, themes.ErrTooLarge):
			writeError(w, http.StatusRequestEntityTooLarge, err.Error())
		case errors.Is(err, themes.ErrInvalidUTF8), errors.Is(err, themes.ErrEmptyCSS):
			writeError(w, http.StatusUnprocessableEntity, err.Error())
		default:
			writeError(w, http.StatusInternalServerError, err.Error())
		}
		return
	}

	etag := `"` + meta.Revision + `"`
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if etagMatches(r.Header.Get("If-None-Match"), meta.Revision) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "text/css; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
}

func (s *Server) handleValidateTheme(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireAnyScope(w, r, "channels:read", "themes:write", "prefs:write"); !ok {
		return
	}
	payload, errStatus, errMsg := parseThemeUploadPayload(w, r, maxThemeJSONBytes, maxThemeValidateMultipartBytes, true)
	if errStatus != 0 {
		writeError(w, errStatus, errMsg)
		return
	}
	res := themes.Validate(payload.id, payload.css)
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleSaveTheme(w http.ResponseWriter, r *http.Request) {
	auth, ok := requireAnyScope(w, r, "themes:write", "prefs:write")
	if !ok {
		return
	}

	payload, errStatus, errMsg := parseThemeUploadPayload(w, r, maxThemeJSONBytes, maxThemeMultipartBytes, false)
	if errStatus != 0 {
		writeError(w, errStatus, errMsg)
		return
	}

	if len(payload.css) > themes.MaxCSSBytes {
		val := themes.Validate(payload.id, payload.css)
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]any{
			"error":      themes.ErrTooLarge.Error(),
			"validation": val,
			"errors":     val.Errors,
			"warnings":   val.Warnings,
		})
		return
	}

	val := themes.Validate(payload.id, payload.css)
	if !val.Valid {
		msg := "invalid theme CSS"
		if len(val.Errors) > 0 {
			msg = val.Errors[0].Message
		}
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error":      msg,
			"validation": val,
			"errors":     val.Errors,
			"warnings":   val.Warnings,
		})
		return
	}

	saved, err := s.themes.SaveWithOptions(payload.id, payload.css, themes.SaveOptions{
		Replace:    payload.replace,
		IfRevision: payload.ifRevision,
	})
	if err != nil {
		var conflictErr *themes.ConflictError
		if errors.As(err, &conflictErr) {
			resp := map[string]any{
				"error":  conflictErr.Error(),
				"reason": conflictErr.Reason,
			}
			if conflictErr.Existing != nil {
				resp["existing"] = conflictErr.Existing
			}
			writeJSON(w, http.StatusConflict, resp)
			return
		}
		if errors.Is(err, themes.ErrInvalidSlug) || errors.Is(err, themes.ErrEmptyCSS) || errors.Is(err, themes.ErrInvalidUTF8) || errors.Is(err, themes.ErrUnsafeFile) {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if errors.Is(err, themes.ErrTooLarge) {
			writeError(w, http.StatusRequestEntityTooLarge, err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	if all, listErr := s.themes.List(); listErr == nil {
		s.recordThemesPublished(all)
		if ev, err := s.db.AppendEvent(r.Context(), "themes.updated", auth.ActorID, all); err == nil {
			s.bus.Publish(ev)
		}
	}
	writeJSON(w, http.StatusCreated, saved)
}

func (s *Server) handleDeleteTheme(w http.ResponseWriter, r *http.Request) {
	auth, ok := requireAnyScope(w, r, "themes:write", "prefs:write")
	if !ok {
		return
	}
	id := strings.TrimSuffix(r.PathValue("id"), ".css")
	if err := s.themes.Delete(id); err != nil {
		if errors.Is(err, themes.ErrNotFound) || errors.Is(err, themes.ErrInvalidSlug) || errors.Is(err, themes.ErrUnsafeFile) {
			writeError(w, http.StatusNotFound, "theme not found")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if all, listErr := s.themes.List(); listErr == nil {
		s.recordThemesPublished(all)
		if ev, err := s.db.AppendEvent(r.Context(), "themes.updated", auth.ActorID, all); err == nil {
			s.bus.Publish(ev)
		}
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleInstallYtdlp(w http.ResponseWriter, r *http.Request) {
	auth, ok := requireAnyScope(w, r, "channels:write", "prefs:write")
	if !ok {
		return
	}

	var req struct {
		RetryItemID string `json:"retry_item_id"`
	}
	if r.Body != nil {
		b, _ := io.ReadAll(io.LimitReader(r.Body, 64*1024))
		if len(strings.TrimSpace(string(b))) > 0 {
			if err := json.Unmarshal(b, &req); err != nil {
				writeError(w, http.StatusBadRequest, "invalid JSON")
				return
			}
		}
	}

	publishStatus := func() {
		if s.bus != nil {
			s.bus.Publish(&model.Event{
				Seq:       0,
				Type:      "status.updated",
				ActorID:   auth.ActorID,
				Timestamp: time.Now().UTC(),
				Payload:   s.buildSystemStatus(r.Context(), false),
			})
		}
	}

	st, err := s.tools.InstallOrUpdate(r.Context())
	publishStatus()
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"ok":    false,
			"error": err.Error(),
		})
		return
	}

	retryID := strings.TrimSpace(req.RetryItemID)
	if retryID != "" && s.xdl != nil {
		if item, err := s.db.GetItem(r.Context(), retryID); err == nil {
			s.xdl.EnqueueItem(item)
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":        true,
		"installed": st.Installed,
		"managed":   st.Managed,
		"version":   st.Version,
		"path":      st.Path,
	})
}

func (s *Server) handleRetryItemMedia(w http.ResponseWriter, r *http.Request) {
	itemID := r.PathValue("id")
	item, err := s.db.GetItem(r.Context(), itemID)
	if err != nil {
		mapDBError(w, err)
		return
	}
	if _, ok := requireScope(w, r, "items:write:"+item.ChannelSlug); !ok {
		return
	}
	if s.xdl != nil {
		s.xdl.EnqueueItem(item)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"item_id": item.ID,
	})
}

func (s *Server) shareBaseURL() string {
	for _, raw := range []string{s.cfg.Server.ShareBaseURL, s.cfg.Server.BaseURL} {
		base := strings.TrimSuffix(strings.TrimRight(strings.TrimSpace(raw), "/"), "/s")
		if origin, ok := pairingOrigin(base); ok {
			return origin.String()
		}
	}
	return ""
}

func (s *Server) hubNetworkStatus() model.HubNetworkStatus {
	return model.HubNetworkStatus{
		ServerRole:     s.cfg.Server.Role,
		Listen:         s.cfg.Server.Listen,
		ShareBaseURL:   s.shareBaseURL(),
		LANURL:         s.localLANURL(),
		ShareSnapshots: true,
	}
}

func (s *Server) handleListShares(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireScope(w, r, "channels:read"); !ok {
		return
	}
	shares, err := s.db.ListShares(r.Context())
	if err != nil {
		mapDBError(w, err)
		return
	}
	base := s.shareBaseURL()
	for i := range shares {
		shares[i].URL = base + shares[i].URL
	}
	writeJSON(w, http.StatusOK, shares)
}

func (s *Server) handleCreateShare(w http.ResponseWriter, r *http.Request) {
	auth, ok := requireAnyScope(w, r, "shares:write", "channels:write")
	if !ok {
		return
	}
	var req struct {
		db.ShareSelection
		AttachmentID string `json:"attachment_id"`
		TTLSec       *int64 `json:"ttl_sec"`
		Title        string `json:"title"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if req.AttachmentID != "" {
		req.AttachmentIDs = append(req.AttachmentIDs, req.AttachmentID)
	}
	if len(req.ItemIDs)+len(req.AttachmentIDs) == 0 {
		writeError(w, http.StatusBadRequest, "item_ids or attachment_ids required")
		return
	}

	ttlSec := int64(86400)
	if req.TTLSec != nil {
		ttlSec = *req.TTLSec
		if ttlSec < 60 {
			ttlSec = 60
		}
		if ttlSec > 30*86400 {
			ttlSec = 30 * 86400
		}
	}

	sh, err := s.db.CreateSelectionShare(r.Context(), req.ShareSelection, req.Title, auth.ActorID, time.Duration(ttlSec)*time.Second)
	if errors.Is(err, storage.ErrSourceOffline) || errors.Is(err, storage.ErrBlobNotFound) {
		writeError(w, http.StatusUnprocessableEntity, "A linked file changed or is unavailable. Reconnect the drive or save the file again before sharing.")
		return
	}
	if err != nil {
		mapDBError(w, err)
		return
	}
	sh.URL = s.shareBaseURL() + sh.URL
	writeJSON(w, http.StatusCreated, sh)
}

func (s *Server) handleRevokeShare(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireAnyScope(w, r, "shares:write", "channels:write"); !ok {
		return
	}
	if err := s.db.RevokeShare(r.Context(), r.PathValue("id")); err != nil {
		mapDBError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) resolveActiveShare(w http.ResponseWriter, r *http.Request) (*model.Share, bool) {
	token := strings.TrimSpace(r.PathValue("token"))
	if token == "" {
		writeShareStatusHTML(w, http.StatusNotFound, "Share link not found")
		return nil, false
	}
	sh, err := s.db.GetShareByToken(r.Context(), token)
	if err != nil {
		writeShareStatusHTML(w, http.StatusNotFound, "Share link not found")
		return nil, false
	}
	if sh.RevokedAt != nil || time.Now().UTC().After(sh.ExpiresAt) {
		writeShareStatusHTML(w, http.StatusGone, "This share link has expired or been revoked.")
		return nil, false
	}
	return sh, true
}

func (s *Server) handlePublicSharePage(w http.ResponseWriter, r *http.Request) {
	sh, ok := s.resolveActiveShare(w, r)
	if !ok {
		return
	}

	type shareAttachmentVM struct {
		ID          string
		Kind        string
		Filename    string
		SizeLabel   string
		ViewURL     string
		DownloadURL string
	}
	type shareLinkVM struct {
		URL         string
		Domain      string
		Title       string
		Description string
	}
	type shareItemVM struct {
		Body        string
		CreatedAt   string
		Attachments []shareAttachmentVM
		Links       []shareLinkVM
	}
	type sharePageVM struct {
		Title     string
		ExpiresAt string
		Items     []shareItemVM
	}

	vm := sharePageVM{
		Title:     sh.Title,
		ExpiresAt: sh.ExpiresAt.UTC().Format("Jan 2, 2006 15:04 UTC"),
	}
	if vm.Title == "" {
		vm.Title = "Shared from wzyrm"
	}

	render := func(it *model.SharedItem) {
		ivm := shareItemVM{
			Body:      it.Body,
			CreatedAt: it.CreatedAt.UTC().Format("Jan 2, 2006 · 15:04 UTC"),
		}
		for _, att := range it.Attachments {
			base := "/s/" + url.PathEscape(sh.Token) + "/a/" + url.PathEscape(att.ID)
			view := base
			if model.IsAIFF(att.Kind, att.MimeType) {
				view += "?preview=1"
			}
			ivm.Attachments = append(ivm.Attachments, shareAttachmentVM{
				ID:          att.ID,
				Kind:        att.Kind,
				Filename:    att.Filename,
				SizeLabel:   formatShareBytes(att.SizeBytes),
				ViewURL:     view,
				DownloadURL: base + "?download=1",
			})
		}
		for _, l := range it.Links {
			if !isSafeHTTPURL(l.URL) {
				continue
			}
			title := l.Title
			if title == "" {
				title = l.URL
			}
			ivm.Links = append(ivm.Links, shareLinkVM{
				URL:         l.URL,
				Domain:      l.Domain,
				Title:       title,
				Description: l.Description,
			})
		}
		vm.Items = append(vm.Items, ivm)
	}
	items, err := s.db.SharedItems(r.Context(), sh)
	if err != nil {
		writeShareStatusHTML(w, http.StatusInternalServerError, "Could not load shared files.")
		return
	}
	if len(items) == 0 {
		writeShareStatusHTML(w, http.StatusNotFound, "Shared content is no longer available.")
		return
	}
	for i := range items {
		render(&items[i])
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_ = sharePageTemplate.Execute(w, vm)
}

func (s *Server) handlePublicShareAttachment(w http.ResponseWriter, r *http.Request) {
	sh, ok := s.resolveActiveShare(w, r)
	if !ok {
		return
	}

	att, err := s.db.SharedAttachment(r.Context(), sh, r.PathValue("attID"))
	if err != nil {
		http.NotFound(w, r)
		return
	}

	var rsc storage.ReadSeekCloser
	size := att.SizeBytes
	if !sh.Live && att.StorageMode == "linked" {
		rsc, err = storage.OpenLinkedSnapshot(r.Context(), att.LinkedPath, att.SizeBytes, att.BlobHash)
	} else {
		rsc, size, err = s.store.OpenAttachment(r.Context(), att.StorageMode, att.BlobHash, att.LinkedPath)
	}
	if err != nil {
		if errors.Is(err, storage.ErrSourceOffline) {
			http.Error(w, "attachment source offline", http.StatusServiceUnavailable)
			return
		}
		http.NotFound(w, r)
		return
	}
	defer rsc.Close()
	// Fetching a remote original or verifying a linked file can outlast the grant.
	active, ok := s.resolveActiveShare(w, r)
	if !ok {
		return
	}
	if _, err := s.db.SharedAttachment(r.Context(), active, att.ID); err != nil {
		http.NotFound(w, r)
		return
	}

	query := r.URL.Query()
	download := query.Get("download") == "1"
	body, name, mime, _ := attachmentContent(att, rsc, size, !download && query.Get("preview") == "1")
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	setAttachmentSecurityHeaders(w, mime, name, download)
	modified := att.CreatedAt
	if sh.Live && att.StorageMode == "linked" {
		modified = time.Time{}
	}
	http.ServeContent(w, r, name, modified, body)
}

func writeShareStatusHTML(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow")
	w.WriteHeader(code)
	_ = shareErrorTemplate.Execute(w, struct {
		Code    int
		Message string
	}{Code: code, Message: msg})
}

func isSafeHTTPURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	return err == nil && (u.Scheme == "http" || u.Scheme == "https")
}

func formatShareBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for v := n / unit; v >= unit; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGTPE"[exp])
}

const shareHead = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="referrer" content="no-referrer">
<link rel="icon" type="image/png" sizes="32x32" href="/favicon-32.png">
<link rel="icon" type="image/svg+xml" href="/icon.svg">
<link rel="apple-touch-icon" sizes="180x180" href="/apple-touch-icon.png">
`

var shareErrorTemplate = template.Must(template.New("share_err").Parse(shareHead + `
<title>{{.Code}} · wzyrm</title>
<style>
*{box-sizing:border-box}
body{margin:0;background:#f4f4f6;color:#18181b;font:14px/1.6 -apple-system,BlinkMacSystemFont,"Inter",sans-serif;display:grid;grid-template-columns:minmax(0,1fr);place-items:center;min-height:100vh;padding:24px;overflow-wrap:anywhere}
.box{background:#fff;border:1px solid #dfdfe6;border-radius:10px;padding:24px 28px;max-width:420px;width:100%}
h1{margin:0 0 8px;font-size:16px;font-weight:600}
p{margin:0;color:#52525b}
</style></head><body><div class="box"><h1>{{.Code}}</h1><p>{{.Message}}</p></div></body></html>`))

var sharePageTemplate = template.Must(template.New("share_page").Parse(shareHead + `
<title>{{.Title}} · wzyrm</title>
<style>
*{box-sizing:border-box}
body{margin:0;background:#f4f4f6;color:#18181b;font:14px/1.6 -apple-system,BlinkMacSystemFont,"Inter",sans-serif;-webkit-font-smoothing:antialiased}
.wrap{max-width:720px;margin:0 auto;padding:32px 20px 56px}
header{display:flex;flex-wrap:wrap;justify-content:space-between;align-items:center;gap:4px 12px;margin-bottom:20px;padding-bottom:14px;border-bottom:1px solid #eaeaef}
header h1{display:flex;align-items:center;gap:8px;margin:0;font-size:17px;font-weight:600;letter-spacing:-0.01em;overflow-wrap:anywhere}
header img{flex:none}
header .exp{font-size:12px;color:#666670}
.card{background:#fff;border:1px solid #dfdfe6;border-radius:10px;padding:18px 20px;margin-bottom:14px}
.meta{font-size:12px;color:#666670;margin-bottom:10px}
.body{white-space:pre-wrap;word-break:break-word;margin:0 0 12px}
.media{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(100%,220px),1fr));gap:10px;margin-top:10px}
.att{border:1px solid #eaeaef;border-radius:8px;overflow:hidden;background:#fafafa}
.att img,.att video{display:block;width:100%;max-height:420px;object-fit:contain;background:#f2f2f5}
.att audio{width:100%;display:block;padding:10px}
.att-foot{display:flex;justify-content:space-between;align-items:center;gap:8px;padding:8px 10px;font-size:12px;border-top:1px solid #eaeaef;background:#fff}
.att-name{min-width:0;overflow-wrap:anywhere;color:#18181b;font-weight:500}
.att-dl{color:#2b4bf2;text-decoration:none;white-space:nowrap;font-weight:500}
.att-dl:hover{text-decoration:underline}
.link{display:block;overflow-wrap:anywhere;border:1px solid #eaeaef;border-radius:8px;padding:10px 12px;margin-top:10px;text-decoration:none;color:inherit;background:#fafafa}
.link:hover{border-color:#ccccd6;background:#f2f2f5}
.link-dom{font-size:11px;color:#666670;margin-bottom:2px}
.link-title{font-weight:500;color:#18181b}
.link-desc{font-size:12.5px;color:#52525b;margin-top:4px}
footer{margin-top:28px;text-align:center;font-size:12px;color:#666670}
</style></head><body>
<div class="wrap">
<header><h1><img src="/icon.svg" width="24" height="24" alt="">{{.Title}}</h1><span class="exp">Read-only · Expires {{.ExpiresAt}}</span></header>
{{range .Items}}
<article class="card">
  <div class="meta">{{.CreatedAt}}</div>
  {{if .Body}}<div class="body">{{.Body}}</div>{{end}}
  {{if .Attachments}}
  <div class="media">
    {{range .Attachments}}
    <div class="att">
      {{if eq .Kind "image"}}<a href="{{.ViewURL}}" target="_blank" rel="noopener"><img src="{{.ViewURL}}" alt="{{.Filename}}"></a>
      {{else if eq .Kind "video"}}<video controls playsinline preload="metadata" src="{{.ViewURL}}"></video>
      {{else if eq .Kind "audio"}}<audio controls preload="metadata" aria-label="{{.Filename}}" src="{{.ViewURL}}"></audio>
      {{end}}
      <div class="att-foot"><span class="att-name" title="{{.Filename}}">{{.Filename}} · {{.SizeLabel}}</span><a class="att-dl" aria-label="Download {{.Filename}}" href="{{.DownloadURL}}">Download</a></div>
    </div>
    {{end}}
  </div>
  {{end}}
  {{range .Links}}
  <a class="link" href="{{.URL}}" target="_blank" rel="noopener noreferrer">
    <div class="link-dom">{{.Domain}}</div>
    <div class="link-title">{{.Title}}</div>
    {{if .Description}}<div class="link-desc">{{.Description}}</div>{{end}}
  </a>
  {{end}}
</article>
{{end}}
<footer>Shared via wzyrm</footer>
</div></body></html>`))
