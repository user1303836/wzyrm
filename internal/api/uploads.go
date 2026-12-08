package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/user1303836/wzyrm/internal/storage"
)

// --- Resumable Chunked Uploads (handles multi-GB files with constant low RAM) ---

func (s *Server) handleCreateUpload(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireScope(w, r, "items:write"); !ok {
		return
	}
	var req struct {
		Filename  string `json:"filename"`
		MimeType  string `json:"mime_type"`
		TotalSize int64  `json:"total_size"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Filename == "" {
		writeError(w, http.StatusBadRequest, "filename required")
		return
	}
	tmpFile, err := os.CreateTemp(s.store.TempDir, "upload-*")
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	tmpPath := tmpFile.Name()
	tmpFile.Close()

	_, normMime := storage.ClassifyAttachment(req.Filename, req.MimeType)
	sess, err := s.db.CreateUploadSession(r.Context(), req.Filename, normMime, req.TotalSize, tmpPath)
	if err != nil {
		_ = os.Remove(tmpPath)
		mapDBError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, sess)
}

func (s *Server) handleGetUpload(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireScope(w, r, "items:write"); !ok {
		return
	}
	sess, err := s.db.GetUploadSession(r.Context(), r.PathValue("id"))
	if err != nil {
		mapDBError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, sess)
}

func (s *Server) handleUploadChunk(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireScope(w, r, "items:write"); !ok {
		return
	}
	sess, err := s.db.GetUploadSession(r.Context(), r.PathValue("id"))
	if err != nil {
		mapDBError(w, err)
		return
	}
	if sess.Status != "open" {
		writeError(w, http.StatusConflict, "upload session already finalized")
		return
	}

	if offHeader := r.Header.Get("X-Upload-Offset"); offHeader != "" {
		off, err := strconv.ParseInt(offHeader, 10, 64)
		if err != nil || off != sess.ReceivedBytes {
			writeJSON(w, http.StatusConflict, map[string]any{
				"error":          "offset mismatch",
				"received_bytes": sess.ReceivedBytes,
			})
			return
		}
	}

	f, err := os.OpenFile(sess.TempPath, os.O_WRONLY, 0o644)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "temp upload missing")
		return
	}
	if _, err := f.Seek(sess.ReceivedBytes, io.SeekStart); err != nil {
		f.Close()
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	n, copyErr := io.Copy(f, r.Body)
	closeErr := f.Close()
	if copyErr != nil {
		writeError(w, http.StatusInternalServerError, "chunk write error: "+copyErr.Error())
		return
	}
	if closeErr != nil {
		writeError(w, http.StatusInternalServerError, closeErr.Error())
		return
	}

	newReceived := sess.ReceivedBytes + n
	if err := s.db.UpdateUploadProgress(r.Context(), sess.ID, newReceived); err != nil {
		mapDBError(w, err)
		return
	}
	sess.ReceivedBytes = newReceived
	writeJSON(w, http.StatusOK, sess)
}

func (s *Server) handleCompleteUpload(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireScope(w, r, "items:write"); !ok {
		return
	}
	sess, err := s.db.GetUploadSession(r.Context(), r.PathValue("id"))
	if err != nil {
		mapDBError(w, err)
		return
	}
	if sess.Status == "complete" {
		writeJSON(w, http.StatusOK, sess)
		return
	}

	var hash string
	var size int64
	if s.store.Store.BackendName() == "local" {
		hash, size, err = s.store.Local.CommitTempFile(sess.TempPath)
	} else {
		hash, size, _, err = s.store.Store.PutFromFile(r.Context(), sess.TempPath, false)
		_ = os.Remove(sess.TempPath)
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "finalize upload: "+err.Error())
		return
	}

	if err := s.db.CompleteUploadSession(r.Context(), sess.ID, hash, size); err != nil {
		mapDBError(w, err)
		return
	}
	sess.Status = "complete"
	sess.SHA256 = hash
	sess.ReceivedBytes = size
	writeJSON(w, http.StatusOK, sess)
}

// --- Media Streaming (HTTP Range Support) & Derived Assets ---

func (s *Server) handleServeAttachmentContent(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireScope(w, r, "attachments:read"); !ok {
		return
	}
	att, err := s.db.GetAttachment(r.Context(), r.PathValue("id"))
	if err != nil {
		mapDBError(w, err)
		return
	}

	rsc, _, err := s.store.OpenAttachment(r.Context(), att.StorageMode, att.BlobHash, att.LinkedPath)
	if err != nil {
		if errors.Is(err, storage.ErrSourceOffline) {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{
				"error":       "source_offline",
				"linked_path": att.LinkedPath,
			})
			return
		}
		writeError(w, http.StatusNotFound, "attachment content not found")
		return
	}
	defer rsc.Close()

	w.Header().Set("Content-Type", att.MimeType)
	if att.BlobHash != "" {
		w.Header().Set("ETag", `"`+att.BlobHash+`"`)
		w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	}
	if r.URL.Query().Get("download") == "1" {
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename=%q`, filepath.Base(att.Filename)))
	} else {
		w.Header().Set("Content-Disposition", fmt.Sprintf(`inline; filename=%q`, filepath.Base(att.Filename)))
	}

	// http.ServeContent handles HTTP Range (206 Partial Content), If-Range, Content-Length, and HEAD automatically!
	http.ServeContent(w, r, att.Filename, att.CreatedAt, rsc)
}

func (s *Server) handleServeAttachmentThumb(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireScope(w, r, "attachments:read"); !ok {
		return
	}
	att, err := s.db.GetAttachment(r.Context(), r.PathValue("id"))
	if err != nil || att.ThumbPath == "" {
		writeError(w, http.StatusNotFound, "thumbnail not ready")
		return
	}
	f, err := os.Open(att.ThumbPath)
	if err != nil {
		writeError(w, http.StatusNotFound, "thumbnail missing")
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	http.ServeContent(w, r, att.ID+".jpg", att.CreatedAt, f)
}

func (s *Server) handleUpdateAttachmentText(w http.ResponseWriter, r *http.Request) {
	auth, ok := requireScope(w, r, "items:write")
	if !ok {
		return
	}
	var req struct {
		ExtractedText string `json:"extracted_text"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	ev, err := s.db.UpdateAttachmentExtractedText(r.Context(), r.PathValue("id"), req.ExtractedText, auth.ActorID)
	if err != nil {
		mapDBError(w, err)
		return
	}
	s.bus.Publish(ev)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleServeBlob(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireScope(w, r, "attachments:read"); !ok {
		return
	}
	hash := r.PathValue("hash")
	rsc, _, err := s.store.Store.Open(r.Context(), hash)
	if err != nil {
		writeError(w, http.StatusNotFound, "blob not found")
		return
	}
	defer rsc.Close()

	// Sniff first 512 bytes for accurate Content-Type on cached OG images/favicons
	var buf [512]byte
	n, _ := rsc.Read(buf[:])
	_, _ = rsc.Seek(0, io.SeekStart)
	w.Header().Set("Content-Type", http.DetectContentType(buf[:n]))
	w.Header().Set("ETag", `"`+hash+`"`)
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	http.ServeContent(w, r, hash, time.Unix(0, 0), rsc)
}
