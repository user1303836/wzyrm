package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/media"
	"github.com/user1303836/wzyrm/internal/model"
	"github.com/user1303836/wzyrm/internal/storage"
	"github.com/user1303836/wzyrm/internal/unfurl"
)

func isActiveContentType(mimeType, filename string) bool {
	mt := strings.ToLower(strings.TrimSpace(strings.Split(mimeType, ";")[0]))
	switch mt {
	case "text/html", "application/xhtml+xml", "image/svg+xml",
		"application/javascript", "text/javascript", "application/ecmascript",
		"text/xml", "application/xml":
		return true
	}
	switch strings.ToLower(filepath.Ext(filename)) {
	case ".html", ".htm", ".xhtml", ".svg", ".svgz", ".js", ".mjs", ".xml":
		return true
	}
	return false
}

func setAttachmentSecurityHeaders(w http.ResponseWriter, mimeType, filename string, forceDownload bool) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox")
	disp := "inline"
	if forceDownload || isActiveContentType(mimeType, filename) {
		disp = "attachment"
	}
	if filename != "" {
		w.Header().Set("Content-Disposition", mime.FormatMediaType(disp, map[string]string{"filename": filepath.Base(filename)}))
	} else if disp == "attachment" {
		w.Header().Set("Content-Disposition", "attachment")
	}
}

// --- Resumable Chunked Uploads (handles multi-GB files with constant low RAM) ---

func (s *Server) handleCreateUpload(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireAnyItemWriteScope(w, r); !ok {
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
		writeStorageError(w, err)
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
	if _, ok := requireAnyItemWriteScope(w, r); !ok {
		return
	}
	sess, err := s.db.GetUploadSession(r.Context(), r.PathValue("id"))
	if err != nil {
		mapDBError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, sess)
}

// An interrupted chunk can leave bytes on disk beyond the last committed offset.
func reconcileUploadFile(w http.ResponseWriter, sess *model.UploadSession) bool {
	info, err := os.Stat(sess.TempPath)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "temp upload missing")
		return false
	}
	if info.Size() < sess.ReceivedBytes {
		writeError(w, http.StatusConflict, "Previously uploaded bytes are missing. Restart the upload.")
		return false
	}
	if info.Size() > sess.ReceivedBytes {
		if err := os.Truncate(sess.TempPath, sess.ReceivedBytes); err != nil {
			writeError(w, http.StatusInternalServerError, "could not discard interrupted chunk")
			return false
		}
	}
	return true
}

func (s *Server) handleUploadChunk(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireAnyItemWriteScope(w, r); !ok {
		return
	}
	uploadID := r.PathValue("id")
	unlock := s.lockUpload(uploadID)
	defer unlock()

	sess, err := s.db.GetUploadSession(r.Context(), uploadID)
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

	if !reconcileUploadFile(w, sess) {
		return
	}
	f, err := os.OpenFile(sess.TempPath, os.O_WRONLY, 0o644)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "temp upload missing")
		return
	}
	if _, err := f.Seek(sess.ReceivedBytes, io.SeekStart); err != nil {
		f.Close()
		writeStorageError(w, err)
		return
	}
	body := r.Body
	if sess.TotalSize > 0 {
		body = http.MaxBytesReader(w, r.Body, sess.TotalSize-sess.ReceivedBytes)
	}
	n, copyErr := io.Copy(f, body)
	closeErr := f.Close()
	if copyErr != nil {
		_ = os.Truncate(sess.TempPath, sess.ReceivedBytes)
		var tooLarge *http.MaxBytesError
		if errors.As(copyErr, &tooLarge) {
			writeError(w, http.StatusRequestEntityTooLarge, "chunk exceeds declared upload size")
			return
		}
		writeStorageError(w, copyErr)
		return
	}
	if closeErr != nil {
		_ = os.Truncate(sess.TempPath, sess.ReceivedBytes)
		writeStorageError(w, closeErr)
		return
	}

	newReceived := sess.ReceivedBytes + n
	if err := s.db.UpdateUploadProgress(r.Context(), sess.ID, newReceived); err != nil {
		_ = os.Truncate(sess.TempPath, sess.ReceivedBytes)
		mapDBError(w, err)
		return
	}
	sess.ReceivedBytes = newReceived
	writeJSON(w, http.StatusOK, sess)
}

func (s *Server) handleCompleteUpload(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireAnyItemWriteScope(w, r); !ok {
		return
	}
	uploadID := r.PathValue("id")
	unlock := s.lockUpload(uploadID)
	defer unlock()

	sess, err := s.db.GetUploadSession(r.Context(), uploadID)
	if err != nil {
		mapDBError(w, err)
		return
	}
	if sess.Status == "complete" {
		writeJSON(w, http.StatusOK, sess)
		return
	}
	// Android content providers can report an unknown length as zero.
	if sess.TotalSize > 0 && sess.ReceivedBytes != sess.TotalSize {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": "incomplete upload", "received_bytes": sess.ReceivedBytes, "total_size": sess.TotalSize,
		})
		return
	}

	if !reconcileUploadFile(w, sess) {
		return
	}
	defer s.store.BeginIngest()()
	// Clients choose the channel only when posting the completed upload IDs.
	// Leave the verified bytes staged if any destination can be a linked folder.
	stage, err := s.db.HasChannelFolders(r.Context())
	if err != nil {
		mapDBError(w, err)
		return
	}
	var hash string
	size := sess.ReceivedBytes
	finish := s.db.CompleteUploadSession
	if stage {
		finish = s.db.StageUploadSession
		hash, err = storage.HashLinkedFile(r.Context(), sess.TempPath, size)
	} else {
		hash, size, err = s.store.CommitTempFile(r.Context(), sess.TempPath)
	}
	if err != nil {
		writeStorageError(w, err)
		return
	}

	// A disconnect must not strand a session whose staging file has been consumed.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 15*time.Second)
	defer cancel()
	if err := finish(ctx, sess.ID, hash, size); err != nil {
		if restoreErr := s.store.RestageUpload(sess.TempPath, hash); restoreErr != nil {
			writeError(w, http.StatusInternalServerError, "Could not recover the temporary file. Restart the upload.")
			return
		}
		mapDBError(w, err)
		return
	}
	sess.Status = "complete"
	sess.SHA256 = hash
	sess.ReceivedBytes = size
	if !stage {
		s.notifyStorageIfSpooled(r.Context(), authFromCtx(r.Context()).ActorID)
	}
	writeJSON(w, http.StatusOK, sess)
}

// --- Media Streaming (HTTP Range Support) & Derived Assets ---

func (s *Server) handleServeAttachmentContent(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireScope(w, r, "attachments:read"); !ok {
		return
	}
	att, err := s.db.AttachmentForServing(r.Context(), r.PathValue("id"))
	if err != nil {
		mapDBError(w, err)
		return
	}

	s.serveFile(w, r, att, false)
}

func (s *Server) handleServeAttachmentPreview(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireScope(w, r, "attachments:read"); !ok {
		return
	}
	att, err := s.db.AttachmentForServing(r.Context(), r.PathValue("id"))
	if err != nil {
		mapDBError(w, err)
		return
	}
	if att.Kind == "audio" && att.PreviewURL != "" {
		s.serveFile(w, r, att, true)
		return
	}
	if att.Kind != "image" {
		writeError(w, http.StatusNotFound, "not an image")
		return
	}
	var path string
	if s.media != nil && r.URL.Query().Get("download") != "1" {
		path, err = s.media.DisplayPreview(r.Context(), att)
		if err != nil {
			if errors.Is(err, context.Canceled) || s.attachmentOffline(w, err) {
				return
			}
			if errors.Is(err, storage.ErrBlobNotFound) || os.IsNotExist(err) {
				writeError(w, http.StatusNotFound, "attachment content not found")
			} else {
				writeError(w, http.StatusUnprocessableEntity, "could not generate preview")
			}
			return
		}
	}
	if path == "" {
		w.Header().Set("Content-Location", att.ContentURL)
		w.Header().Set("Access-Control-Expose-Headers", "Content-Location")
		s.serveFile(w, r, att, false)
		return
	}
	if att.StorageMode == "linked" {
		defer os.Remove(path)
	}
	f, err := os.Open(path)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "preview unavailable")
		return
	}
	defer f.Close()
	ext := filepath.Ext(path)
	mime := "image/jpeg"
	if ext == ".png" {
		mime = "image/png"
	}
	w.Header().Set("Content-Type", mime)
	setAttachmentSecurityHeaders(w, mime, att.ID+ext, false)
	if att.StorageMode == "linked" {
		w.Header().Set("Cache-Control", "private, no-store")
	} else {
		w.Header().Set("ETag", `"`+att.BlobHash+"-"+media.DisplayVersion+`"`)
		w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	}
	http.ServeContent(w, r, att.ID+ext, time.Time{}, f)
}

func (s *Server) attachmentOffline(w http.ResponseWriter, err error) bool {
	switch {
	case errors.Is(err, storage.ErrSourceOffline):
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{
			"error":   "source_offline",
			"message": "The original is unavailable. Reconnect the drive or check the file on the hub.",
		})
	case errors.Is(err, storage.ErrVolumeOffline):
		vol := s.store.VolumeStatus(false)
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{
			"error":          "storage_offline",
			"volume_label":   vol.VolumeLabel,
			"offline_reason": vol.OfflineReason,
		})
	default:
		return false
	}
	return true
}

func attachmentContent(att *model.Attachment, src io.ReadSeeker, size int64, preview bool) (body io.ReadSeeker, name, mime, tag string) {
	if reader, ok := src.(io.ReaderAt); ok && preview && model.IsAIFF(att.Kind, att.MimeType) {
		if wav, err := media.AIFFPreview(reader, size); err == nil {
			return wav, strings.TrimSuffix(att.Filename, filepath.Ext(att.Filename)) + ".wav", "audio/wav", att.BlobHash + "-wav-v1"
		}
	}
	return src, att.Filename, att.MimeType, att.BlobHash
}

func (s *Server) serveFile(w http.ResponseWriter, r *http.Request, att *model.Attachment, audioPreview bool) {
	rsc, size, err := s.store.OpenAttachment(r.Context(), att.StorageMode, att.BlobHash, att.LinkedPath)
	if err != nil {
		if !s.attachmentOffline(w, err) {
			writeError(w, http.StatusNotFound, "attachment content not found")
		}
		return
	}
	defer rsc.Close()

	download := r.URL.Query().Get("download") == "1"
	body, name, mime, tag := attachmentContent(att, rsc, size, audioPreview && !download)
	w.Header().Set("Content-Type", mime)
	modified := att.CreatedAt
	if att.StorageMode == "linked" {
		// External editors can rewrite a linked file within one HTTP timestamp tick.
		modified = time.Time{}
		w.Header().Set("Cache-Control", "private, no-store")
	} else if att.BlobHash != "" {
		w.Header().Set("ETag", `"`+tag+`"`)
		w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	}
	if download {
		// The bytes are immutable, but a later download can have a new name.
		w.Header().Set("Cache-Control", "private, no-store")
	}
	setAttachmentSecurityHeaders(w, mime, name, download)

	// http.ServeContent handles HTTP Range (206 Partial Content), If-Range, Content-Length, and HEAD automatically!
	http.ServeContent(w, r, name, modified, body)
}

func (s *Server) handleServeAttachmentThumb(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireScope(w, r, "attachments:read"); !ok {
		return
	}
	att, err := s.db.AttachmentForServing(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, "thumbnail not ready")
		return
	}
	f, err := os.Open(att.ThumbPath)
	if err != nil && s.media != nil && att.SupportsDisplayPreview() {
		path, genErr := s.media.EnsureImageThumb(r.Context(), att)
		if genErr != nil && s.attachmentOffline(w, genErr) {
			return
		}
		if genErr == nil && path != "" {
			f, err = os.Open(path)
		}
	}
	if err != nil {
		writeError(w, http.StatusNotFound, "thumbnail missing")
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	if st, err := f.Stat(); err == nil {
		w.Header().Set("ETag", fmt.Sprintf(`W/"thumb-%x-%x"`, st.Size(), st.ModTime().UnixNano()))
	}
	http.ServeContent(w, r, att.ID+".jpg", att.CreatedAt, f)
}

func (s *Server) handleServeAttachmentSprite(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireScope(w, r, "attachments:read"); !ok {
		return
	}
	att, err := s.db.AttachmentForServing(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusNotFound, "sprite not ready")
		return
	}

	spritePath := att.SpritePath
	serve := func(path string) bool {
		f, err := os.Open(path)
		if err != nil {
			return false
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil || st.Size() <= 0 {
			return false
		}
		w.Header().Set("Content-Type", "image/jpeg")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
		w.Header().Set("ETag", fmt.Sprintf(`W/"sprite-%x-%x"`, st.Size(), st.ModTime().UnixNano()))
		http.ServeContent(w, r, att.ID+media.SpriteFilenameSuffix, att.CreatedAt, f)
		return true
	}
	if strings.HasSuffix(spritePath, media.SpriteFilenameSuffix) && serve(spritePath) {
		return
	}
	if att.Kind == "video" && s.media != nil && s.media.HasFFmpeg() {
		if sp, _, genErr := s.media.EnsureVideoSprite(r.Context(), att); genErr == nil && sp != "" {
			spritePath = sp
		}
	}
	if spritePath == "" {
		writeError(w, http.StatusNotFound, "sprite not ready")
	} else if !serve(spritePath) {
		writeError(w, http.StatusNotFound, "sprite missing")
	}
}

func (s *Server) attachmentPath(ctx context.Context, att *model.Attachment, item *model.Item) (string, string) {
	localPath := ""
	kind := "remote"

	if att.StorageMode == "linked" {
		if s.store.CheckLinkedOriginal(att.LinkedPath, att.BlobHash) {
			return att.LinkedPath, "linked"
		}
		return "", "remote"
	}

	if localPath == "" && s.store.ViewsEnabled() {
		if item == nil {
			item, _ = s.db.GetItem(ctx, att.ItemID)
		}
		if item != nil {
			path := s.store.FindViewSymlink(storage.ViewAttachmentInfo{
				ID: att.ID, ChannelSlug: item.ChannelSlug, StorageMode: att.StorageMode, BlobHash: att.BlobHash,
				LinkedPath: att.LinkedPath, Filename: att.Filename, CreatedAt: item.CreatedAt, AttachedAt: att.CreatedAt,
			})
			if st, err := os.Stat(path); err == nil && !st.IsDir() {
				localPath = path
				kind = "view"
			}
		}
	}

	if localPath == "" && att.BlobHash != "" {
		if lp, ok := s.store.Store.LocalPath(att.BlobHash); ok {
			localPath = lp
			kind = "blob"
		}
	}

	return localPath, kind
}

func (s *Server) resolveAttachmentLocation(ctx context.Context, att *model.Attachment) map[string]any {
	localPath, kind := s.attachmentPath(ctx, att, nil)
	return map[string]any{
		"attachment_id": att.ID,
		"filename":      att.Filename,
		"local_path":    localPath,
		"exists_on_hub": localPath != "",
		"kind":          kind,
	}
}

func (s *Server) handleAttachmentLocation(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireAnyScope(w, r, "attachments:read", "channels:read"); !ok {
		return
	}
	att, err := s.db.GetAttachment(r.Context(), r.PathValue("id"))
	if err != nil {
		mapDBError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.resolveAttachmentLocation(r.Context(), att))
}

func (s *Server) handleAttachmentMetadata(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireAnyScope(w, r, "attachments:read", "channels:read"); !ok {
		return
	}
	att, err := s.db.GetAttachment(r.Context(), r.PathValue("id"))
	if err != nil {
		mapDBError(w, err)
		return
	}

	refresh := r.URL.Query().Get("refresh") == "1" || strings.EqualFold(r.URL.Query().Get("refresh"), "true")
	needsExtract := refresh || len(att.Metadata) == 0 || att.Metadata["friendly_type"] == nil
	if needsExtract {
		meta, upd := s.media.ExtractAttachmentMetadata(r.Context(), att)
		if err := s.db.SaveAttachmentMetadata(r.Context(), att.ID, upd); err == nil {
			if refreshed, getErr := s.db.GetAttachment(r.Context(), att.ID); getErr == nil {
				att = refreshed
			} else {
				att.Metadata = meta
			}
		} else {
			att.Metadata = meta
		}
	}

	meta := att.Metadata
	if meta == nil {
		meta = map[string]any{}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"attachment": att,
		"metadata":   meta,
		"location":   s.resolveAttachmentLocation(r.Context(), att),
	})
}

const maxExtIconBytes = 64 * 1024

var extIconNameRe = regexp.MustCompile(`^[a-z0-9]{1,16}$`)

func parseExtIconName(raw string) (string, bool) {
	ext := strings.ToLower(strings.TrimSpace(raw))
	if !extIconNameRe.MatchString(ext) {
		return "", false
	}
	return ext, true
}

func (s *Server) extIconPath(ext string) string {
	return filepath.Join(s.cfg.DataDir, "cache", "ext_icons", ext+".png")
}

func (s *Server) handleGetExtIcon(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireAnyScope(w, r, "attachments:read", "channels:read"); !ok {
		return
	}
	ext, ok := parseExtIconName(r.PathValue("ext"))
	if !ok {
		writeError(w, http.StatusBadRequest, "extension must match ^[a-z0-9]{1,16}$")
		return
	}
	f, err := os.Open(s.extIconPath(ext))
	if err != nil {
		if os.IsNotExist(err) {
			writeError(w, http.StatusNotFound, "icon not cached")
			return
		}
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer f.Close()

	modTime := time.Unix(0, 0)
	if info, err := f.Stat(); err == nil {
		modTime = info.ModTime()
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "public, max-age=604800")
	http.ServeContent(w, r, ext+".png", modTime, f)
}

func (s *Server) handlePutExtIcon(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireAnyScope(w, r, "items:write", "prefs:write", "channels:write"); !ok {
		return
	}
	ext, ok := parseExtIconName(r.PathValue("ext"))
	if !ok {
		writeError(w, http.StatusBadRequest, "extension must match ^[a-z0-9]{1,16}$")
		return
	}
	if ct := strings.ToLower(strings.TrimSpace(strings.Split(r.Header.Get("Content-Type"), ";")[0])); ct != "" && ct != "image/png" && ct != "application/octet-stream" {
		writeError(w, http.StatusBadRequest, "image/png required")
		return
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, maxExtIconBytes+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "failed to read body")
		return
	}
	if len(data) > maxExtIconBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "icon exceeds 64KB limit")
		return
	}
	dim, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || dim.Width > 512 || dim.Height > 512 {
		writeError(w, http.StatusBadRequest, "PNG icon up to 512 by 512 pixels required")
		return
	}
	if _, err := png.Decode(bytes.NewReader(data)); err != nil {
		writeError(w, http.StatusBadRequest, "valid PNG image required")
		return
	}

	dstPath := s.extIconPath(ext)
	s.extIconMu.Lock()
	defer s.extIconMu.Unlock()
	// Older desktops uploaded the generic document for unregistered extensions.
	if existing, err := os.ReadFile(dstPath); err == nil &&
		(r.Header.Get("X-Wzyrm-Icon-Source") != "registered" || bytes.Equal(data, existing)) {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	dir := filepath.Dir(dstPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	tmp, err := os.CreateTemp(dir, ext+"-*.png.tmp")
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		_ = os.Remove(tmpPath)
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	_ = os.Chmod(tmpPath, 0o644)
	if err := os.Rename(tmpPath, dstPath); err != nil {
		_ = os.Remove(tmpPath)
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleSliceAttachment(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireScope(w, r, "attachments:read"); !ok {
		return
	}
	att, err := s.db.GetAttachment(r.Context(), r.PathValue("id"))
	if err != nil {
		mapDBError(w, err)
		return
	}
	video := strings.HasSuffix(r.Pattern, "/video-slice")
	if video && att.Kind != "video" {
		writeError(w, http.StatusBadRequest, "clip export requires a video attachment")
		return
	}
	if att.Kind != "audio" && att.Kind != "video" {
		writeError(w, http.StatusBadRequest, "slice export requires an audio or video attachment")
		return
	}

	startMs, err1 := strconv.ParseInt(r.URL.Query().Get("start_ms"), 10, 64)
	endMs, err2 := strconv.ParseInt(r.URL.Query().Get("end_ms"), 10, 64)
	if err1 != nil || err2 != nil || startMs < 0 || endMs <= startMs {
		writeError(w, http.StatusBadRequest, "valid start_ms and end_ms query parameters required (end_ms > start_ms >= 0)")
		return
	}
	if att.DurationMs != nil && *att.DurationMs > 0 && (startMs >= *att.DurationMs || video && endMs > *att.DurationMs) {
		writeError(w, http.StatusBadRequest, "slice exceeds attachment duration")
		return
	}
	if s.media == nil || !s.media.HasFFmpeg() {
		writeError(w, http.StatusServiceUnavailable, "Enable audio and video tools in Settings to export this selection.")
		return
	}

	inputPath, err := s.media.ResolveInputPath(r.Context(), att)
	if err != nil {
		if errors.Is(err, storage.ErrSourceOffline) {
			writeError(w, http.StatusServiceUnavailable, "source_offline")
		} else {
			writeError(w, http.StatusNotFound, "attachment content not found")
		}
		return
	}

	slice := s.media.SliceAudio
	if video {
		slice = s.media.SliceVideo
	}
	outPath, outName, outMime, err := slice(r.Context(), inputPath, att.Filename, startMs, endMs, s.store.TempDir)
	if err != nil {
		writeSliceError(w, err, video)
		return
	}
	defer os.Remove(outPath)

	f, err := os.Open(outPath)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "open slice output failed")
		return
	}
	defer f.Close()

	w.Header().Set("Content-Type", outMime)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename=%q`, outName))
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, outName, att.CreatedAt, f)
}

func writeSliceError(w http.ResponseWriter, err error, video bool) {
	switch {
	case errors.Is(err, media.ErrInvalidSliceRange):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, media.ErrUnprocessableMedia):
		if video {
			writeError(w, http.StatusUnprocessableEntity, "The hub could not trim this video. Check that it plays and try a different range.")
		} else {
			writeError(w, http.StatusUnprocessableEntity, err.Error())
		}
	default:
		writeError(w, http.StatusInternalServerError, "Could not render the selection. Check the hub’s free space and try again.")
	}
}

func (s *Server) handleUpdateAttachmentText(w http.ResponseWriter, r *http.Request) {
	auth, ok := requireScope(w, r, "items:write")
	if !ok {
		return
	}
	var req struct {
		ExtractedText string                `json:"extracted_text"`
		Cues          []model.TranscriptCue `json:"transcript_cues"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if len(req.Cues) > 0 {
		var lines []string
		for i, cue := range req.Cues {
			if cue.StartMs < 0 || strings.TrimSpace(cue.Text) == "" {
				writeError(w, http.StatusBadRequest, "each transcript cue needs a nonnegative start_ms and text")
				return
			}
			req.Cues[i].Text = strings.Join(strings.Fields(cue.Text), " ")
			lines = append(lines, req.Cues[i].Text)
		}
		text := strings.Join(lines, " ")
		if req.ExtractedText != "" && strings.Join(strings.Fields(req.ExtractedText), " ") != text {
			writeError(w, http.StatusBadRequest, "transcript cues must match extracted_text")
			return
		}
		req.ExtractedText = text
	}
	ev, err := s.db.UpdateAttachmentTranscript(r.Context(), r.PathValue("id"), req.ExtractedText, req.Cues, auth.ActorID)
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
	if ok, err := s.db.BlobVisible(r.Context(), hash); err != nil {
		mapDBError(w, err)
		return
	} else if !ok {
		writeError(w, http.StatusNotFound, "blob not found")
		return
	}
	rsc, _, err := s.store.Store.Open(r.Context(), hash)
	if err != nil {
		writeError(w, http.StatusNotFound, "blob not found")
		return
	}
	defer rsc.Close()

	// Sniff initial header bytes for accurate Content-Type (including SVG/AVIF/WebP/ICO and visual bundles).
	var buf [4096]byte
	n, _ := io.ReadFull(rsc, buf[:])
	_, _ = rsc.Seek(0, io.SeekStart)
	sniffed := unfurl.DetectBlobContentType(buf[:n])
	w.Header().Set("Content-Type", sniffed)
	setAttachmentSecurityHeaders(w, sniffed, "", unfurl.IsVisualArchiveBlob(buf[:n]))
	w.Header().Set("ETag", `"`+hash+`"`)
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	http.ServeContent(w, r, hash, time.Unix(0, 0), rsc)
}

func (s *Server) handleRenameAttachment(w http.ResponseWriter, r *http.Request) {
	auth, ok := requireAnyItemWriteScope(w, r)
	if !ok {
		return
	}
	var req struct {
		Filename string `json:"filename"`
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
	if err != nil || !utf8.Valid(body) || json.Unmarshal(body, &req) != nil {
		writeError(w, http.StatusBadRequest, "Enter a valid file name.")
		return
	}
	var renameView db.RenameAttachmentView
	if s.store.ViewsEnabled() {
		defer s.store.BeginRemoval()()
		renameView = s.store.RenameViewSymlink
	}
	item, ev, err := s.db.RenameAttachment(r.Context(), r.PathValue("id"), req.Filename, auth.ActorID, renameView, auth.Scopes...)
	if err != nil {
		mapDBError(w, err)
		return
	}
	if ev != nil {
		s.bus.Publish(ev)
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleDeleteAttachment(w http.ResponseWriter, r *http.Request) {
	auth, ok := requireAnyItemWriteScope(w, r)
	if !ok {
		return
	}
	var seq int64
	if raw := r.PathValue("seq"); raw != "" {
		var err error
		seq, err = strconv.ParseInt(raw, 10, 64)
		if err != nil || seq <= 0 {
			writeError(w, http.StatusBadRequest, "invalid parent revision")
			return
		}
	}
	ev, view, err := s.db.DeleteAttachmentAt(r.Context(), r.PathValue("id"), auth.ActorID, seq, auth.Scopes...)
	if err != nil {
		mapDBError(w, err)
		return
	}
	s.bus.Publish(ev)
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 15*time.Second)
	defer cancel()
	s.reconcileViews(ctx, []db.ViewAttachmentInfo{view})
	updated, _ := ev.Payload.(*model.Item)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "item_id": ev.ItemID, "item": updated, "item_deleted": ev.Type == "item.deleted", "deleted_at": ev.Timestamp, "cleanup_pending": false})
}
