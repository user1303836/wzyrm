package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/model"
	"github.com/user1303836/wzyrm/internal/storage"
)

type mergeChannelsRequest struct {
	SourceChannelIDs []string `json:"source_channel_ids"`
	Name             string   `json:"name"`
	Slug             string   `json:"slug"`
	Icon             *string  `json:"icon"`
	Tint             *string  `json:"tint"`
	CategoryID       *string  `json:"category_id"`
	DryRun           bool     `json:"dry_run"`
}

func decodeMergeChannelsRequest(w http.ResponseWriter, r *http.Request) (mergeChannelsRequest, bool, bool) {
	raw, err := io.ReadAll(io.LimitReader(r.Body, 64<<10+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "failed to read merge request")
		return mergeChannelsRequest{}, false, false
	}
	if len(raw) > 64<<10 {
		writeError(w, http.StatusRequestEntityTooLarge, "merge request too large")
		return mergeChannelsRequest{}, false, false
	}
	var req mergeChannelsRequest
	dec := json.NewDecoder(io.NopCloser(bytesReader(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil || dec.Decode(new(any)) != io.EOF {
		writeError(w, http.StatusBadRequest, "invalid merge request JSON")
		return mergeChannelsRequest{}, false, false
	}
	var rawMap map[string]json.RawMessage
	_ = json.Unmarshal(raw, &rawMap)
	_, setCategory := rawMap["category_id"]
	return req, setCategory, true
}

func bytesReader(b []byte) *sliceReader { return &sliceReader{b: b} }

type sliceReader struct {
	b []byte
	i int
}

func (r *sliceReader) Read(p []byte) (int, error) {
	if r.i >= len(r.b) {
		return 0, io.EOF
	}
	n := copy(p, r.b[r.i:])
	r.i += n
	return n, nil
}

func (s *Server) handlePreviewMergeChannels(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireScope(w, r, "channels:write"); !ok {
		return
	}
	req, setCategory, ok := decodeMergeChannelsRequest(w, r)
	if !ok {
		return
	}
	preview, err := s.db.PreviewMergeChannels(r.Context(), db.MergeChannelsInput{
		SourceChannelIDs: req.SourceChannelIDs,
		Name:             req.Name,
		Slug:             req.Slug,
		Icon:             req.Icon,
		Tint:             req.Tint,
		CategoryID:       req.CategoryID,
		SetCategory:      setCategory,
	})
	if err != nil {
		mapDBError(w, err)
		return
	}
	s.annotateMergePreviewViewsConflict(preview)
	writeJSON(w, http.StatusOK, preview)
}

func (s *Server) annotateMergePreviewViewsConflict(preview *model.MergeChannelsPreview) {
	if preview == nil || !preview.NameValid || preview.TargetSlug == "" || preview.ReusingChannelID != nil || !s.store.ViewsEnabled() {
		return
	}
	srcSlugs := make([]string, len(preview.Sources))
	for i, src := range preview.Sources {
		srcSlugs[i] = src.Slug
	}
	if errors.Is(s.store.CheckMergeTargetViewAvailable(srcSlugs, preview.TargetSlug), os.ErrExist) {
		preview.NameValid = false
		preview.NameError = "A folder or file already exists at the target channel location in views."
	}
}

func (s *Server) handleMergeChannels(w http.ResponseWriter, r *http.Request) {
	auth, ok := requireScope(w, r, "channels:write")
	if !ok {
		return
	}
	req, setCategory, ok := decodeMergeChannelsRequest(w, r)
	if !ok {
		return
	}
	if req.DryRun {
		preview, err := s.db.PreviewMergeChannels(r.Context(), db.MergeChannelsInput{
			SourceChannelIDs: req.SourceChannelIDs,
			Name:             req.Name,
			Slug:             req.Slug,
			Icon:             req.Icon,
			Tint:             req.Tint,
			CategoryID:       req.CategoryID,
			SetCategory:      setCategory,
		})
		if err != nil {
			mapDBError(w, err)
			return
		}
		s.annotateMergePreviewViewsConflict(preview)
		writeJSON(w, http.StatusOK, preview)
		return
	}

	result, events, downgradedTokens, err := s.executeMergeChannels(r.Context(), db.MergeChannelsInput{
		SourceChannelIDs: req.SourceChannelIDs,
		Name:             req.Name,
		Slug:             req.Slug,
		Icon:             req.Icon,
		Tint:             req.Tint,
		CategoryID:       req.CategoryID,
		SetCategory:      setCategory,
		MergeViews:       s.mergeChannelViews,
	}, auth.ActorID)
	if errors.Is(err, os.ErrExist) {
		writeError(w, http.StatusConflict, "A folder or file already exists at the target channel location in views.")
		return
	}
	if err != nil {
		mapDBError(w, err)
		return
	}

	for _, tokID := range downgradedTokens {
		s.revokeEventStreams("", tokID)
	}
	s.bus.ExpandChannelFilter(result.SourceIDs, result.TargetChannel.ID)

	clientID := r.Header.Get("X-Wzyrm-Client")
	for _, ev := range events {
		if ev.Type == "channel.merged" {
			ev.ClientID = clientID
		}
		s.bus.Publish(ev)
	}

	// Best-effort async offline cache hydration so large remote/external channels
	// never block or time out the HTTP merge response.
	if result.Counts.OfflinePinsMigrated > 0 || s.isChannelOfflinePinned(r.Context(), result.TargetChannel.ID) {
		targetID := result.TargetChannel.ID
		actorID := auth.ActorID
		go func() {
			bgCtx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
			defer cancel()
			s.hydrateMergedChannelOfflinePin(bgCtx, targetID, actorID)
		}()
	}

	writeJSON(w, http.StatusOK, result)
}

func (s *Server) executeMergeChannels(ctx context.Context, in db.MergeChannelsInput, actorID string) (*model.MergeChannelsResult, []*model.Event, []string, error) {
	if s.store.ViewsEnabled() {
		// Acquire store removal lock BEFORE db.writeMu (matches handleUpdateChannel lock order).
		defer s.store.BeginRemoval()()
	} else {
		in.MergeViews = nil
	}
	return s.db.MergeChannels(ctx, in, actorID)
}

func (s *Server) mergeChannelViews(sourceSlugs []string, targetSlug string, files db.MergeViewFiles) (func() error, func() error, error) {
	if !s.store.ViewsEnabled() {
		return nil, nil, nil
	}
	atts, err := files()
	if err != nil {
		return nil, nil, err
	}
	viewFiles := make([]storage.MergeViewFile, len(atts))
	for i, a := range atts {
		viewFiles[i] = storage.MergeViewFile{
			ID:             a.ID,
			OldChannelSlug: a.OldChannelSlug,
			StorageMode:    a.StorageMode,
			BlobHash:       a.BlobHash,
			LinkedPath:     a.LinkedPath,
			Filename:       a.Filename,
			CreatedAt:      a.CreatedAt,
			AttachedAt:     a.AttachedAt,
		}
	}
	return s.store.MergeChannelViews(sourceSlugs, targetSlug, viewFiles)
}

func (s *Server) isChannelOfflinePinned(ctx context.Context, channelID string) bool {
	pins, err := s.db.ListOfflinePins(ctx)
	if err != nil {
		return false
	}
	for _, p := range pins {
		if p.TargetKind == "channel" && p.TargetID == channelID {
			return true
		}
	}
	return false
}

func (s *Server) hydrateMergedChannelOfflinePin(ctx context.Context, channelID, actorID string) {
	s.offlinePinMu.Lock()
	defer s.offlinePinMu.Unlock()
	hashes, err := s.db.ListBlobHashesForTarget(ctx, "channel", channelID)
	if err != nil || len(hashes) == 0 {
		return
	}
	_, _ = s.store.HydrateOfflineBlobs(ctx, hashes)
	if s.bus != nil {
		s.bus.Publish(&model.Event{
			Type:      "storage.updated",
			ActorID:   actorID,
			Timestamp: time.Now().UTC(),
			Payload:   s.buildStorageStatus(ctx, false),
		})
	}
}
