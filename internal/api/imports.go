package api

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/importer"
)

const (
	maxImportJSONBodyBytes int64 = 1 << 20  // 1 MiB
	maxPreviewProxyBytes   int64 = 64 << 20 // 64 MiB
)

func (s *Server) registerImports() {
	const base = "/api/v1/imports"

	adminRoute := func(method, route string, handler http.HandlerFunc) {
		s.mux.HandleFunc(method+" "+base+route, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			if _, ok := requireOwnerOrAdmin(w, r); !ok {
				return
			}
			if s.imports == nil {
				writeError(w, http.StatusServiceUnavailable, "importer unavailable")
				return
			}
			handler(w, r)
		})
	}

	adminRoute("GET", "/providers", s.handleListImportProviders)
	adminRoute("POST", "/sessions", s.handleCreateImportSession)
	adminRoute("DELETE", "/sessions/{sid}", s.handleDeleteImportSession)
	adminRoute("GET", "/sessions/{sid}/sources", s.handleListImportSources)

	adminRoute("POST", "/archives", s.handleCreateImportArchive)
	adminRoute("PATCH", "/archives/{aid}", s.handlePatchImportArchive)
	adminRoute("POST", "/archives/{aid}/complete", s.handleCompleteImportArchive)
	adminRoute("DELETE", "/archives/{aid}", s.handleDeleteImportArchive)

	adminRoute("POST", "/batches", s.handleCreateImportBatch)
	adminRoute("GET", "/batches", s.handleListImportBatches)
	adminRoute("GET", "/batches/{id}", s.handleGetImportBatch)
	adminRoute("PATCH", "/batches/{id}", s.handleUpdateImportBatch)
	adminRoute("DELETE", "/batches/{id}", s.handleDeleteImportBatch)

	adminRoute("POST", "/batches/{id}/preview", s.handlePreviewImportBatch)
	adminRoute("GET", "/batches/{id}/media/{att_ref}", s.handleImportPreviewMedia)
	adminRoute("PATCH", "/batches/{id}/selection", s.handleUpdateImportSelection)

	adminRoute("POST", "/batches/{id}/start", s.handleStartImportBatch)
	adminRoute("POST", "/batches/{id}/pause", s.handlePauseImportBatch)
	adminRoute("POST", "/batches/{id}/resume", s.handleResumeImportBatch)
	adminRoute("POST", "/batches/{id}/cancel", s.handleCancelImportBatch)
	adminRoute("POST", "/batches/{id}/rollback", s.handleRollbackImportBatch)
}

func decodeImportJSON(w http.ResponseWriter, r *http.Request, dst any, allowEmpty bool) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxImportJSONBodyBytes)
	dec := json.NewDecoder(r.Body)
	err := dec.Decode(dst)
	if errors.Is(err, io.EOF) && allowEmpty {
		return true
	}
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeError(w, http.StatusRequestEntityTooLarge, "request body too large")
			return false
		}
		writeError(w, http.StatusBadRequest, "invalid JSON payload")
		return false
	}
	if extra := dec.Decode(new(any)); extra != io.EOF {
		writeError(w, http.StatusBadRequest, "invalid JSON payload")
		return false
	}
	return true
}

func mapImportError(w http.ResponseWriter, err error) {
	if err == nil {
		return
	}
	var intentErr *importer.ErrMessageContentIntentDisabled
	if errors.As(err, &intentErr) {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{
			"error":                      "message_content_intent_disabled",
			"message":                    intentErr.Message,
			"application_id":             intentErr.ApplicationID,
			"developer_portal_url":       intentErr.PortalURL,
			"invite_url":                 intentErr.InviteURL,
			"invite_url_private_threads": intentErr.InviteURLPrivateThreads,
		})
		return
	}
	var rlErr *importer.ErrRateLimited
	if errors.As(err, &rlErr) {
		writeJSON(w, http.StatusTooManyRequests, map[string]any{
			"error":          "rate_limited",
			"message":        rlErr.Error(),
			"retry_after_ms": rlErr.RetryAfter.Milliseconds(),
		})
		return
	}
	var brakeErr *importer.ErrInvalidRequestBrake
	if errors.As(err, &brakeErr) {
		writeJSON(w, http.StatusTooManyRequests, map[string]any{
			"error":   "invalid_request_brake",
			"message": brakeErr.Error(),
		})
		return
	}
	switch {
	case errors.Is(err, importer.ErrSessionRequired):
		writeJSON(w, http.StatusUnauthorized, map[string]any{
			"error":        "session_required",
			"message":      "Active Discord session required — reconnect to continue.",
			"needs_reauth": true,
		})
	case errors.Is(err, importer.ErrAuthFailed):
		msg := err.Error()
		if msg == importer.ErrAuthFailed.Error() {
			msg = "Discord rejected that token. Double-check that you copied the full token and try again."
		}
		writeError(w, http.StatusUnauthorized, msg)
	case errors.Is(err, importer.ErrForbidden), errors.Is(err, importer.ErrUnsafePath), errors.Is(err, importer.ErrDisallowedHost):
		writeError(w, http.StatusForbidden, err.Error())
	case errors.Is(err, importer.ErrAttachmentExpired):
		writeError(w, http.StatusGone, err.Error())
	case errors.Is(err, importer.ErrNotFound), errors.Is(err, db.ErrNotFound):
		writeError(w, http.StatusNotFound, "not found")
	case errors.Is(err, importer.ErrBatchRunning), errors.Is(err, importer.ErrBatchNotActive),
		errors.Is(err, importer.ErrInvalidState), errors.Is(err, importer.ErrOffsetMismatch), errors.Is(err, db.ErrConflict):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, importer.ErrArchiveTooLarge):
		writeError(w, http.StatusRequestEntityTooLarge, err.Error())
	case errors.Is(err, importer.ErrDiskSpaceLow):
		writeError(w, http.StatusInsufficientStorage, err.Error())
	case errors.Is(err, db.ErrInvalidInput):
		writeError(w, http.StatusBadRequest, err.Error())
	default:
		writeError(w, http.StatusBadRequest, err.Error())
	}
}

func (s *Server) handleListImportProviders(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"providers":          s.imports.Capabilities(),
		"local_path_allowed": authFromCtx(r.Context()).LocalOwner,
	})
}

func (s *Server) handleCreateImportSession(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Provider string `json:"provider"`
		Mode     string `json:"mode"`
		Token    string `json:"token"`
	}
	if !decodeImportJSON(w, r, &req, false) {
		return
	}
	info, err := s.imports.CreateSession(r.Context(), req.Provider, req.Mode, req.Token)
	if err != nil {
		mapImportError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, info)
}

func (s *Server) handleDeleteImportSession(w http.ResponseWriter, r *http.Request) {
	s.imports.DeleteSession(r.PathValue("sid"))
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleListImportSources(w http.ResponseWriter, r *http.Request) {
	sid := r.PathValue("sid")
	guildID := strings.TrimSpace(r.URL.Query().Get("guild_id"))
	if guildID != "" {
		includeThreads := true
		if raw := strings.TrimSpace(r.URL.Query().Get("include_threads")); raw == "0" || strings.EqualFold(raw, "false") {
			includeThreads = false
		}
		tree, err := s.imports.ListGuildContainers(r.Context(), sid, guildID, includeThreads)
		if err != nil {
			mapImportError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, tree)
		return
	}

	sources, err := s.imports.ListSources(r.Context(), sid)
	if err != nil {
		mapImportError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, sources)
}

func (s *Server) handleCreateImportArchive(w http.ResponseWriter, r *http.Request) {
	ct := strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type")))
	if strings.HasPrefix(ct, "multipart/form-data") {
		r.Body = http.MaxBytesReader(w, r.Body, importer.MaxArchiveUploadBytes+(64<<20))
		mr, err := r.MultipartReader()
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid multipart archive upload")
			return
		}
		arc, err := s.imports.Archives.SaveMultipartReader(mr)
		if err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				writeError(w, http.StatusRequestEntityTooLarge, "archive upload exceeds size limit")
				return
			}
			mapImportError(w, err)
			return
		}
		p, ok := s.imports.Provider("discord")
		if !ok {
			writeError(w, http.StatusServiceUnavailable, "discord provider unavailable")
			return
		}
		ctx, cancel := s.imports.WithShutdownContext(r.Context())
		defer cancel()
		summary, err := s.imports.Archives.Complete(ctx, arc.ID, p)
		if err != nil {
			_ = s.imports.Archives.Delete(arc.ID)
			mapImportError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, summary)
		return
	}

	var req struct {
		Filename  string `json:"filename"`
		TotalSize int64  `json:"total_size"`
		LocalPath string `json:"local_path"`
		MediaDir  string `json:"media_dir"`
	}
	if !decodeImportJSON(w, r, &req, false) {
		return
	}

	if strings.TrimSpace(req.LocalPath) != "" {
		auth := authFromCtx(r.Context())
		if !auth.LocalOwner {
			writeError(w, http.StatusForbidden, "Reading archives by local file path is only available when connected directly to your local hub.")
			return
		}
		arc, err := s.imports.Archives.RegisterLocalPath(req.LocalPath, req.MediaDir)
		if err != nil {
			mapImportError(w, err)
			return
		}
		p, ok := s.imports.Provider("discord")
		if !ok {
			writeError(w, http.StatusServiceUnavailable, "discord provider unavailable")
			return
		}
		ctx, cancel := s.imports.WithShutdownContext(r.Context())
		defer cancel()
		summary, err := s.imports.Archives.Complete(ctx, arc.ID, p)
		if err != nil {
			_ = s.imports.Archives.Delete(arc.ID)
			mapImportError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, summary)
		return
	}

	if strings.TrimSpace(req.Filename) == "" {
		writeError(w, http.StatusBadRequest, "filename or local_path is required")
		return
	}
	arc, err := s.imports.Archives.InitChunked(req.Filename, req.TotalSize)
	if err != nil {
		mapImportError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"archive_id": arc.ID,
		"upload_url": "/api/v1/imports/archives/" + arc.ID,
		"offset":     arc.Offset,
	})
}

func (s *Server) handlePatchImportArchive(w http.ResponseWriter, r *http.Request) {
	aid := r.PathValue("aid")
	rawOff := strings.TrimSpace(r.Header.Get("X-Upload-Offset"))
	if rawOff == "" {
		writeError(w, http.StatusBadRequest, "X-Upload-Offset header required")
		return
	}
	offset, err := strconv.ParseInt(rawOff, 10, 64)
	if err != nil || offset < 0 {
		writeError(w, http.StatusBadRequest, "invalid X-Upload-Offset")
		return
	}

	newOffset, err := s.imports.Archives.AppendChunk(aid, offset, r.Body, r.ContentLength)
	if err != nil {
		if errors.Is(err, importer.ErrOffsetMismatch) {
			writeJSON(w, http.StatusConflict, map[string]any{
				"error":      err.Error(),
				"archive_id": aid,
				"offset":     newOffset,
			})
			return
		}
		mapImportError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"archive_id": aid,
		"offset":     newOffset,
	})
}

func (s *Server) handleCompleteImportArchive(w http.ResponseWriter, r *http.Request) {
	aid := r.PathValue("aid")
	p, ok := s.imports.Provider("discord")
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "discord provider unavailable")
		return
	}
	ctx, cancel := s.imports.WithShutdownContext(r.Context())
	defer cancel()
	summary, err := s.imports.Archives.Complete(ctx, aid, p)
	if err != nil {
		mapImportError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, summary)
}

func (s *Server) handleDeleteImportArchive(w http.ResponseWriter, r *http.Request) {
	if err := s.imports.DeleteArchive(r.Context(), r.PathValue("aid")); err != nil {
		mapImportError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleCreateImportBatch(w http.ResponseWriter, r *http.Request) {
	var req importer.CreateBatchRequest
	req.Options = importer.DefaultBatchOptions()
	if !decodeImportJSON(w, r, &req, false) {
		return
	}
	batch, err := s.imports.CreateBatch(r.Context(), req)
	if err != nil {
		mapImportError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, batch)
}

func (s *Server) handleListImportBatches(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	list, err := s.imports.ListBatches(r.Context(), limit)
	if err != nil {
		mapImportError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"batches": list,
	})
}

func (s *Server) handleGetImportBatch(w http.ResponseWriter, r *http.Request) {
	batch, err := s.imports.GetBatch(r.Context(), r.PathValue("id"))
	if err != nil {
		mapImportError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, batch)
}

func (s *Server) handleUpdateImportBatch(w http.ResponseWriter, r *http.Request) {
	var req importer.UpdateBatchRequest
	if !decodeImportJSON(w, r, &req, false) {
		return
	}
	batch, selReset, err := s.imports.UpdateBatch(r.Context(), r.PathValue("id"), req)
	if err != nil {
		mapImportError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"batch":           batch,
		"selection_reset": selReset,
	})
}

func (s *Server) handleDeleteImportBatch(w http.ResponseWriter, r *http.Request) {
	if err := s.imports.DeleteBatch(r.Context(), r.PathValue("id")); err != nil {
		mapImportError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handlePreviewImportBatch(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Cursor string `json:"cursor"`
		Limit  int    `json:"limit"`
	}
	if !decodeImportJSON(w, r, &req, true) {
		return
	}
	page, err := s.imports.PreviewBatch(r.Context(), r.PathValue("id"), req.Cursor, req.Limit)
	if err != nil {
		mapImportError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (s *Server) handleImportPreviewMedia(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := s.imports.WithShutdownContext(r.Context())
	defer cancel()
	batchID := r.PathValue("id")
	attRef := r.PathValue("att_ref")
	src, err := s.imports.ResolvePreviewMedia(ctx, batchID, attRef)
	if err != nil {
		mapImportError(w, err)
		return
	}
	if src.Open == nil {
		writeError(w, http.StatusNotFound, "attachment media unavailable")
		return
	}
	rc, size, ct, err := src.Open(ctx)
	if err != nil {
		mapImportError(w, err)
		return
	}
	defer rc.Close()

	if size > maxPreviewProxyBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "attachment exceeds preview media size limit")
		return
	}

	rawCT := strings.TrimSpace(ct)
	if rawCT == "" {
		rawCT = strings.TrimSpace(src.ContentType)
	}
	contentType := "application/octet-stream"
	if rawCT != "" {
		if mt, _, perr := mime.ParseMediaType(rawCT); perr == nil && mt != "" {
			contentType = mt
		}
	}

	w.Header().Set("Cache-Control", "private, max-age=300")
	setAttachmentSecurityHeaders(w, contentType, src.Filename, false)
	w.Header().Set("Content-Type", contentType)
	if size > 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	}
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, io.LimitReader(rc, maxPreviewProxyBytes))
}

func (s *Server) handleUpdateImportSelection(w http.ResponseWriter, r *http.Request) {
	var sel importer.SelectionSpec
	if !decodeImportJSON(w, r, &sel, false) {
		return
	}
	batch, err := s.imports.UpdateSelection(r.Context(), r.PathValue("id"), sel)
	if err != nil {
		mapImportError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"batch":     batch,
		"selection": batch.Selection,
	})
}

func (s *Server) handleStartImportBatch(w http.ResponseWriter, r *http.Request) {
	var req importer.StartBatchRequest
	if !decodeImportJSON(w, r, &req, true) {
		return
	}
	batch, err := s.imports.StartBatch(r.Context(), r.PathValue("id"), req)
	if err != nil {
		mapImportError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, batch)
}

func (s *Server) handlePauseImportBatch(w http.ResponseWriter, r *http.Request) {
	batch, err := s.imports.PauseBatch(r.Context(), r.PathValue("id"))
	if err != nil {
		mapImportError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, batch)
}

func (s *Server) handleResumeImportBatch(w http.ResponseWriter, r *http.Request) {
	var req importer.ResumeBatchRequest
	if !decodeImportJSON(w, r, &req, true) {
		return
	}
	batch, err := s.imports.ResumeBatch(r.Context(), r.PathValue("id"), req)
	if err != nil {
		mapImportError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, batch)
}

func (s *Server) handleCancelImportBatch(w http.ResponseWriter, r *http.Request) {
	batch, err := s.imports.CancelBatch(r.Context(), r.PathValue("id"))
	if err != nil {
		mapImportError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, batch)
}

func (s *Server) handleRollbackImportBatch(w http.ResponseWriter, r *http.Request) {
	auth := authFromCtx(r.Context())
	batch, err := s.imports.RollbackBatch(r.Context(), r.PathValue("id"), auth.ActorID)
	if err != nil {
		mapImportError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, batch)
}
