package api

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/media"
	"github.com/user1303836/wzyrm/internal/model"
	"github.com/user1303836/wzyrm/internal/storage"
)

func (s *Server) handleSaveVideoClip(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireScope(w, r, "attachments:read"); !ok {
		return
	}
	if _, ok := requireAnyItemWriteScope(w, r); !ok {
		return
	}
	var req struct {
		ChannelID    string   `json:"channel_id"`
		StartMs      *int64   `json:"start_ms"`
		EndMs        *int64   `json:"end_ms"`
		CaptureID    string   `json:"capture_id"`
		Device       string   `json:"device"`
		SourceDevice string   `json:"source_device"`
		ParentID     string   `json:"parent_id"`
		ThreadID     *string  `json:"thread_id"`
		Tags         []string `json:"tags"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	dec.DisallowUnknownFields()
	if dec.Decode(&req) != nil || dec.Decode(new(any)) != io.EOF {
		writeError(w, http.StatusBadRequest, "Invalid video clip request.")
		return
	}
	if strings.TrimSpace(req.ChannelID) == "" || len(req.CaptureID) > 128 {
		writeError(w, http.StatusBadRequest, "A valid channel_id and an optional capture_id of at most 128 bytes are required.")
		return
	}
	if req.StartMs == nil || req.EndMs == nil || *req.StartMs < 0 || *req.EndMs <= *req.StartMs {
		writeError(w, http.StatusBadRequest, "Choose a start and end time with end_ms > start_ms >= 0.")
		return
	}
	if req.ThreadID != nil && (req.ParentID != "" || *req.ThreadID == "") {
		writeError(w, http.StatusBadRequest, "Choose a parent_id or a thread_id.")
		return
	}
	ctx := r.Context()
	channelID, slug, err := s.db.ResolveChannel(ctx, req.ChannelID)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "This channel is no longer available. Choose another channel.")
		return
	}
	if err != nil {
		mapDBError(w, err)
		return
	}
	auth, ok := requireScope(w, r, "items:write:"+slug)
	if !ok {
		return
	}
	sourceID := r.PathValue("id")
	in := db.CreateItemInput{
		ChannelID: channelID, ThreadID: req.ThreadID, Tags: req.Tags, CaptureID: req.CaptureID,
		ActorID: auth.ActorID, TokenID: auth.TokenID, Scopes: auth.Scopes,
		SourceDevice: auth.sourceName(cmp.Or(req.SourceDevice, req.Device, r.Header.Get("X-Device-Name"))),
		RefRelation:  "derived",
		Metadata: map[string]any{
			"derived_kind": "video_clip", "source_attachment_id": sourceID,
			"start_ms": *req.StartMs, "end_ms": *req.EndMs,
		},
	}
	if in.CaptureID != "" {
		defer s.lockUpload("clip:" + in.ActorID + ":" + in.CaptureID)()
		in.Metadata["parent_id"] = req.ParentID
		previous, err := s.db.PrepareCapture(ctx, &in)
		delete(in.Metadata, "parent_id")
		if err != nil {
			mapDBError(w, err)
			return
		}
		if previous != nil {
			writeVideoClip(w, http.StatusOK, auth, *previous)
			return
		}
	}
	source, err := s.db.GetAttachment(ctx, sourceID)
	if errors.Is(err, db.ErrNotFound) {
		writeError(w, http.StatusNotFound, "The original video is no longer available on the hub.")
		return
	}
	if err != nil {
		mapDBError(w, err)
		return
	}
	if source.Kind != "video" {
		writeError(w, http.StatusBadRequest, "Choose a video attachment to save a clip.")
		return
	}
	if req.ParentID != "" {
		parent, err := s.db.GetItem(ctx, req.ParentID)
		if err != nil {
			mapDBError(w, err)
			return
		}
		if parent.ChannelID != channelID {
			writeError(w, http.StatusBadRequest, "Choose a reply parent in this channel.")
			return
		}
	} else if req.ThreadID != nil {
		thread, err := s.db.GetThread(ctx, *req.ThreadID)
		if err != nil {
			mapDBError(w, err)
			return
		}
		if thread.ChannelID != channelID {
			writeError(w, http.StatusBadRequest, "Choose a thread in this channel.")
			return
		}
	}
	if !s.media.HasFFmpeg() {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{
			"code": "media_tools_missing", "error": "Enable audio and video tools in Settings to save this clip.",
		})
		return
	}
	path, err := s.media.ResolveInputPath(ctx, source)
	if err != nil {
		switch {
		case errors.Is(err, storage.ErrSourceOffline):
			writeError(w, http.StatusServiceUnavailable, "The linked source is offline. Reconnect it and try again.")
		case errors.Is(err, storage.ErrBlobNotFound):
			writeError(w, http.StatusNotFound, "The source file is missing from the hub.")
		default:
			writeError(w, http.StatusServiceUnavailable, "The hub cannot reach the source file. Check storage and try again.")
		}
		return
	}
	clip, err := s.media.StageVideoClip(ctx, path, source.Filename, *req.StartMs, *req.EndMs)
	if err != nil {
		writeSliceError(w, err, true)
		return
	}
	defer os.Remove(clip.Path)

	in.RefItemIDs = []string{source.ItemID}
	in.Metadata["source_item_id"] = source.ItemID
	in.Metadata["source_filename"] = source.Filename
	in.Metadata["end_ms"] = clip.EndMs
	item, status := s.commitVideoClip(w, r, auth, in, req.ParentID, clip)
	if item == nil {
		return
	}
	if status == http.StatusCreated {
		// Once committed, finish the previews even if the client disconnects.
		previewCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
		defer cancel()
		s.media.ProcessAttachment(previewCtx, item.Attachments[0].ID)
		if ready, err := s.db.GetItem(previewCtx, item.ID); err == nil {
			ready.RoutingApplied = item.RoutingApplied
			item = ready
		}
	}
	writeVideoClip(w, status, auth, *item)
}

func (s *Server) commitVideoClip(w http.ResponseWriter, r *http.Request, auth AuthInfo, in db.CreateItemInput, parentID string, clip *media.VideoClip) (*model.Item, int) {
	defer s.store.BeginIngest()()
	in.Attachments = []db.CreateAttachmentInput{{
		Kind: "video", StorageMode: "managed", StorageBackend: s.store.Store.BackendName(),
		Filename: clip.Filename, MimeType: "video/mp4", Width: clip.Width, Height: clip.Height, DurationMs: clip.DurationMs,
	}}
	var folder storage.ChannelFolder
	var err error
	if parentID != "" {
		folder, err = s.db.AttachmentFolder(r.Context(), parentID, auth.Scopes)
	} else {
		folder, err = s.db.UploadFolder(r.Context(), in)
	}
	if err != nil {
		mapDBError(w, err)
		return nil, 0
	}
	batch := &uploadBatch{files: []incomingFile{{localPath: clip.Path}}, inputs: in.Attachments}
	defer s.finishBatch(batch)
	if folder.Path != "" {
		if err := s.stageBatch(r.Context(), batch, folder); err != nil {
			mapDBError(w, err)
			return nil, 0
		}
	} else {
		att := &in.Attachments[0]
		att.UploadFolder = &folder
		att.BlobHash, att.SizeBytes, err = s.store.CommitTempFile(r.Context(), clip.Path)
		if err != nil {
			writeError(w, http.StatusServiceUnavailable, "Could not save the clip. Check the hub’s storage and try again.")
			return nil, 0
		}
	}
	if parentID != "" {
		thread, ev, err := s.db.CreateThread(r.Context(), in.ChannelID, &parentID, "", "", auth.ActorID)
		if err != nil {
			mapDBError(w, err)
			return nil, 0
		}
		s.bus.Publish(ev)
		in.ChannelID = thread.ChannelID
		in.ThreadID = &thread.ID
	}
	item, status := s.createItem(w, r, auth, in)
	batch.committed = status == http.StatusCreated
	return item, status
}

func writeVideoClip(w http.ResponseWriter, status int, auth AuthInfo, item model.Item) {
	item.Refs = slices.Clone(item.Refs)
	for i, ref := range item.Refs {
		if ref.Target != nil && !db.TokenHasScope(auth.Scopes, "channels:read:"+ref.Target.ChannelSlug) &&
			!db.TokenHasScope(auth.Scopes, "items:read:"+ref.Target.ChannelSlug) {
			item.Refs[i].Target = nil
		}
	}
	writeJSON(w, status, item)
}
