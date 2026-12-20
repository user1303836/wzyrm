package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/model"
	"github.com/user1303836/wzyrm/internal/storage"
)

type HandoffState struct {
	Phase            string     `json:"phase"` // idle | inspecting | transferring_blobs | snapshotting | committing | retiring | completed | failed
	TargetURL        string     `json:"target_url,omitempty"`
	TargetLibraryID  string     `json:"target_library_id,omitempty"`
	TargetRole       string     `json:"target_role,omitempty"`
	TotalBlobs       int64      `json:"total_blobs"`
	ExistingBlobs    int64      `json:"existing_blobs"`
	MissingBlobs     int64      `json:"missing_blobs"`
	BlobsTransferred int64      `json:"blobs_transferred"`
	BytesTransferred int64      `json:"bytes_transferred"`
	BytesToTransfer  int64      `json:"bytes_to_transfer"`
	Percent          int        `json:"percent"`
	RetireSource     bool       `json:"retire_source"`
	RelocatedTo      string     `json:"relocated_to,omitempty"`
	Error            string     `json:"error,omitempty"`
	StartedAt        *time.Time `json:"started_at,omitempty"`
	CompletedAt      *time.Time `json:"completed_at,omitempty"`
}

type checkBlobsResponse struct {
	ExistingHashes  []string `json:"existing_hashes"`
	MissingHashes   []string `json:"missing_hashes"`
	ExistingCount   int64    `json:"existing_count"`
	MissingCount    int64    `json:"missing_count"`
	FreeBytes       int64    `json:"free_bytes"`
	TargetLibraryID string   `json:"target_library_id"`
	TargetRole      string   `json:"target_role"`
	TargetItemCount int64    `json:"target_item_count"`
}

func isValidSHA256Hex(s string) bool {
	if len(s) != 64 {
		return false
	}
	for _, r := range s {
		if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f')) {
			return false
		}
	}
	return true
}

func normalizeHandoffTargetURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("valid http:// or https:// target_url required")
	}
	u.Path = strings.TrimRight(u.Path, "/")
	u.RawQuery = ""
	u.Fragment = ""
	return strings.TrimRight(u.String(), "/"), nil
}

// --- Target (Receiving Hub / NAS) Endpoints ---

func (s *Server) handleHandoffCheckBlobs(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireOwnerOrAdmin(w, r); !ok {
		return
	}
	var req struct {
		LibraryID string   `json:"library_id"`
		Hashes    []string `json:"hashes"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}

	existing := make([]string, 0)
	missing := make([]string, 0)
	seen := make(map[string]bool, len(req.Hashes))
	for _, raw := range req.Hashes {
		h := strings.ToLower(strings.TrimSpace(raw))
		if !isValidSHA256Hex(h) || seen[h] {
			continue
		}
		seen[h] = true
		if sz, err := s.store.StatOriginal(r.Context(), h); err == nil && sz >= 0 {
			existing = append(existing, h)
		} else {
			missing = append(missing, h)
		}
	}

	vol := s.store.VolumeStatus(true)
	libID, _ := s.db.LibraryID(r.Context())
	itemCount, _, _, _ := s.db.HubCounts(r.Context())
	writeJSON(w, http.StatusOK, checkBlobsResponse{
		ExistingHashes:  existing,
		MissingHashes:   missing,
		ExistingCount:   int64(len(existing)),
		MissingCount:    int64(len(missing)),
		FreeBytes:       vol.FreeBytes,
		TargetLibraryID: libID,
		TargetRole:      s.cfg.Server.Role,
		TargetItemCount: itemCount,
	})
}

func (s *Server) handleHandoffPutBlob(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireOwnerOrAdmin(w, r); !ok {
		return
	}
	expected := strings.ToLower(strings.TrimSpace(r.PathValue("hash")))
	if !isValidSHA256Hex(expected) {
		writeError(w, http.StatusBadRequest, "invalid sha256 hash")
		return
	}

	tmp, err := os.CreateTemp(s.store.TempDir, "handoff-blob-*")
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	hasher := sha256.New()
	if _, err := io.Copy(io.MultiWriter(tmp, hasher), r.Body); err != nil {
		tmp.Close()
		writeError(w, http.StatusBadRequest, "failed to read blob body")
		return
	}
	if err := tmp.Close(); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	actual := hex.EncodeToString(hasher.Sum(nil))
	if actual != expected {
		writeError(w, http.StatusBadRequest, "blob sha256 mismatch")
		return
	}

	if _, _, err := s.store.CommitTempFile(r.Context(), tmpPath); err != nil {
		writeError(w, http.StatusInternalServerError, "store handoff blob: "+err.Error())
		return
	}
	cleanup = false
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleHandoffCommit(w http.ResponseWriter, r *http.Request) {
	auth, ok := requireOwnerOrAdmin(w, r)
	if !ok {
		return
	}
	expected := strings.ToLower(strings.TrimSpace(r.Header.Get("X-Wzyrm-Snapshot-SHA256")))
	if !isValidSHA256Hex(expected) {
		writeError(w, http.StatusBadRequest, "valid X-Wzyrm-Snapshot-SHA256 header required")
		return
	}

	tmp, err := os.CreateTemp(s.store.TempDir, "handoff-snap-*.db")
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)

	hasher := sha256.New()
	if _, err := io.Copy(io.MultiWriter(tmp, hasher), r.Body); err != nil {
		tmp.Close()
		writeError(w, http.StatusBadRequest, "failed to read snapshot body")
		return
	}
	if err := tmp.Close(); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if hex.EncodeToString(hasher.Sum(nil)) != expected {
		writeError(w, http.StatusBadRequest, "snapshot sha256 mismatch")
		return
	}

	libID, err := s.importHandoff(r.Context(), tmpPath)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	// Ensure receiving hub is unambiguously active (not retired).
	_ = s.db.SetRelocatedTo(r.Context(), "")
	s.replaceAllViewSymlinks(r.Context())

	itemCount, _, _, _ := s.db.HubCounts(r.Context())
	blobCount, _, _ := s.db.StorageUsage(r.Context())
	res := map[string]any{
		"ok":         true,
		"library_id": libID,
		"item_count": itemCount,
		"blob_count": blobCount,
	}
	if s.bus != nil {
		s.bus.Publish(&model.Event{
			Type:      "library.restored",
			ActorID:   auth.ActorID,
			Timestamp: time.Now().UTC(),
			Payload:   res,
		})
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) importHandoff(ctx context.Context, snapshot string) (string, error) {
	// A purge can race the initial inventory. Keep every verified original
	// alive until the incoming references commit.
	defer s.store.BeginIngest()()
	files, err := db.SnapshotContents(ctx, snapshot)
	if err != nil {
		return "", fmt.Errorf("could not read incoming library: %w", err)
	}
	for _, f := range files.Managed {
		if err := s.store.VerifyOriginal(ctx, f.Hash, f.SizeBytes); err != nil {
			return "", fmt.Errorf("an original file is missing or damaged. Check storage and retry the move")
		}
	}
	for _, hash := range files.LinkImages {
		size, err := s.store.StatOriginal(ctx, hash)
		if err != nil || s.store.VerifyOriginal(ctx, hash, size) != nil {
			return "", fmt.Errorf("a saved link image is missing or damaged. Check storage and retry the move")
		}
	}
	safetyPath := filepath.Join(s.cfg.DataDir, fmt.Sprintf("wzyrm.db.pre-handoff-%s", time.Now().UTC().Format("20060102-150405")))
	return s.db.ImportHandoff(ctx, snapshot, safetyPath)
}

// --- Source (Originating Hub) Orchestration Endpoints ---

func (s *Server) handoffHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout}
}

func (s *Server) callTargetCheckBlobs(ctx context.Context, targetURL, token, libID string, hashes []string) (*checkBlobsResponse, error) {
	body, _ := json.Marshal(map[string]any{
		"library_id": libID,
		"hashes":     hashes,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL+"/api/v1/handoff/check-blobs", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := s.handoffHTTPClient(20 * time.Second).Do(req)
	if err != nil {
		return nil, fmt.Errorf("contact destination hub: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, fmt.Errorf("destination hub rejected credentials (HTTP %d)", resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("destination check-blobs failed (HTTP %d): %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var out checkBlobsResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("decode check-blobs response: %w", err)
	}
	// Transfer only originals from this inventory, each exactly once.
	pending := make(map[string]bool, len(hashes))
	for _, h := range hashes {
		pending[h] = true
	}
	for _, group := range [][]string{out.ExistingHashes, out.MissingHashes} {
		for _, h := range group {
			if !pending[h] || !isValidSHA256Hex(h) {
				return nil, fmt.Errorf("destination returned an unexpected file in its inventory")
			}
			delete(pending, h)
		}
	}
	if len(pending) != 0 || int64(len(out.ExistingHashes)) != out.ExistingCount || int64(len(out.MissingHashes)) != out.MissingCount {
		return nil, fmt.Errorf("destination returned an incomplete file inventory")
	}
	return &out, nil
}

func (s *Server) handleHandoffInspect(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireOwnerOrAdmin(w, r); !ok {
		return
	}
	var req struct {
		TargetURL string `json:"target_url"`
		Token     string `json:"token"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	targetURL, err := normalizeHandoffTargetURL(req.TargetURL)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}

	// 1. Probe target /api/v1/health
	hReq, _ := http.NewRequestWithContext(r.Context(), http.MethodGet, targetURL+"/api/v1/health", nil)
	hResp, err := s.handoffHTTPClient(10 * time.Second).Do(hReq)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "target_url": targetURL, "error": "cannot reach destination hub: " + err.Error()})
		return
	}
	hResp.Body.Close()
	if hResp.StatusCode != http.StatusOK {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "target_url": targetURL, "error": fmt.Sprintf("destination hub health check returned HTTP %d", hResp.StatusCode)})
		return
	}

	// 2. Inventory managed blobs and cached embed media, then ask target which ones already exist.
	hashes, sizeByHash, err := s.collectHandoffBlobs(r.Context())
	if err != nil {
		mapDBError(w, err)
		return
	}
	libID, _ := s.db.LibraryID(r.Context())
	check, err := s.callTargetCheckBlobs(r.Context(), targetURL, strings.TrimSpace(req.Token), libID, hashes)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "target_url": targetURL, "error": err.Error()})
		return
	}

	var bytesToTransfer int64
	for _, mh := range check.MissingHashes {
		bytesToTransfer += sizeByHash[mh]
	}

	warning := ""
	if check.TargetItemCount > 0 {
		warning = fmt.Sprintf("Destination hub currently has %d item(s) that will be replaced (a safety backup will be saved first).", check.TargetItemCount)
	} else if check.FreeBytes > 0 && bytesToTransfer > check.FreeBytes {
		warning = "Destination hub may not have enough free disk space for missing files."
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                true,
		"target_url":        targetURL,
		"target_library_id": check.TargetLibraryID,
		"target_role":       check.TargetRole,
		"target_item_count": check.TargetItemCount,
		"free_bytes":        check.FreeBytes,
		"total_blobs":       int64(len(hashes)),
		"existing_blobs":    check.ExistingCount,
		"missing_blobs":     check.MissingCount,
		"bytes_to_transfer": bytesToTransfer,
		"warning":           warning,
	})
}

func (s *Server) handleHandoffStatus(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireOwnerOrAdmin(w, r); !ok {
		return
	}
	s.handoffMu.Lock()
	st := s.handoffState
	s.handoffMu.Unlock()
	if st.Phase == "" {
		st.Phase = "idle"
	}
	st.RelocatedTo = s.db.RelocatedTo(r.Context())
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleHandoffStart(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireOwnerOrAdmin(w, r); !ok {
		return
	}
	var req struct {
		TargetURL    string `json:"target_url"`
		Token        string `json:"token"`
		RetireSource *bool  `json:"retire_source"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	targetURL, err := normalizeHandoffTargetURL(req.TargetURL)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	retire := true
	if req.RetireSource != nil {
		retire = *req.RetireSource
	}

	s.handoffMu.Lock()
	if s.handoffRunning {
		cur := s.handoffState
		s.handoffMu.Unlock()
		writeJSON(w, http.StatusConflict, map[string]any{"error": "handoff already in progress", "state": cur})
		return
	}
	now := time.Now().UTC()
	s.handoffRunning = true
	s.handoffLastEmit = time.Time{}
	s.handoffState = HandoffState{
		Phase:        "inspecting",
		TargetURL:    targetURL,
		RetireSource: retire,
		StartedAt:    &now,
	}
	initState := s.handoffState
	s.handoffMu.Unlock()

	s.emitHandoffProgress(initState, true)
	go s.runLibraryHandoff(targetURL, strings.TrimSpace(req.Token), retire)
	writeJSON(w, http.StatusAccepted, initState)
}

func (s *Server) handleHandoffUnretire(w http.ResponseWriter, r *http.Request) {
	auth, ok := requireOwnerOrAdmin(w, r)
	if !ok {
		return
	}
	if err := s.db.SetRelocatedTo(r.Context(), ""); err != nil {
		mapDBError(w, err)
		return
	}
	s.handoffMu.Lock()
	s.handoffState.RelocatedTo = ""
	s.handoffMu.Unlock()
	if s.bus != nil {
		s.bus.Publish(&model.Event{
			Type:      "storage.updated",
			ActorID:   auth.ActorID,
			Timestamp: time.Now().UTC(),
			Payload:   s.buildStorageStatus(r.Context(), false),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"relocated_to": "",
	})
}

func (s *Server) emitHandoffProgress(st HandoffState, force bool) {
	if s.bus == nil {
		return
	}
	s.handoffMu.Lock()
	if !force && time.Since(s.handoffLastEmit) < 200*time.Millisecond {
		s.handoffMu.Unlock()
		return
	}
	s.handoffLastEmit = time.Now()
	s.handoffMu.Unlock()

	s.bus.Publish(&model.Event{
		Type:      "library.handoff",
		ActorID:   "system:handoff",
		Timestamp: time.Now().UTC(),
		Payload:   st,
	})
}

func (s *Server) failHandoff(err error) {
	s.handoffMu.Lock()
	s.handoffRunning = false
	s.handoffState.Phase = "failed"
	s.handoffState.Error = err.Error()
	st := s.handoffState
	s.handoffMu.Unlock()
	s.emitHandoffProgress(st, true)
}

func (s *Server) runLibraryHandoff(targetURL, token string, retireSource bool) {
	ctx := context.Background()
	libID, _ := s.db.LibraryID(ctx)

	hashes, sizeByHash, err := s.collectHandoffBlobs(ctx)
	if err != nil {
		s.failHandoff(err)
		return
	}

	check, err := s.callTargetCheckBlobs(ctx, targetURL, token, libID, hashes)
	if err != nil {
		s.failHandoff(err)
		return
	}
	var bytesToTransfer int64
	for _, mh := range check.MissingHashes {
		bytesToTransfer += sizeByHash[mh]
	}

	s.handoffMu.Lock()
	s.handoffState.Phase = "transferring_blobs"
	s.handoffState.TargetLibraryID = check.TargetLibraryID
	s.handoffState.TargetRole = check.TargetRole
	s.handoffState.TotalBlobs = int64(len(hashes))
	s.handoffState.ExistingBlobs = check.ExistingCount
	s.handoffState.MissingBlobs = check.MissingCount
	s.handoffState.BytesToTransfer = bytesToTransfer
	s.handoffState.Percent = 10
	st := s.handoffState
	s.handoffMu.Unlock()
	s.emitHandoffProgress(st, true)

	// 1. Stream ONLY missing blobs (0 bytes transferred when target already has all blobs in place!).
	putClient := s.handoffHTTPClient(10 * time.Minute)
	var transferredCount, transferredBytes int64
	for _, mh := range check.MissingHashes {
		rsc, sz, err := s.store.Store.Open(ctx, mh)
		if err != nil {
			s.failHandoff(fmt.Errorf("open source blob %s: %w", mh[:12], err))
			return
		}
		putReq, err := http.NewRequestWithContext(ctx, http.MethodPut, targetURL+"/api/v1/handoff/blobs/"+mh, rsc)
		if err != nil {
			rsc.Close()
			s.failHandoff(err)
			return
		}
		if sz > 0 {
			putReq.ContentLength = sz
		}
		putReq.Header.Set("Content-Type", "application/octet-stream")
		if token != "" {
			putReq.Header.Set("Authorization", "Bearer "+token)
		}
		putResp, err := putClient.Do(putReq)
		rsc.Close()
		if err != nil {
			s.failHandoff(fmt.Errorf("upload blob %s: %w", mh[:12], err))
			return
		}
		rawErr, _ := io.ReadAll(io.LimitReader(putResp.Body, 512))
		putResp.Body.Close()
		if putResp.StatusCode < 200 || putResp.StatusCode >= 300 {
			s.failHandoff(fmt.Errorf("upload blob %s failed (HTTP %d): %s", mh[:12], putResp.StatusCode, strings.TrimSpace(string(rawErr))))
			return
		}
		transferredCount++
		transferredBytes += sz
		pct := 10 + int((transferredCount*65)/max(1, check.MissingCount))
		s.handoffMu.Lock()
		s.handoffState.BlobsTransferred = transferredCount
		s.handoffState.BytesTransferred = transferredBytes
		s.handoffState.Percent = pct
		st = s.handoffState
		s.handoffMu.Unlock()
		s.emitHandoffProgress(st, false)
	}

	// 2. Snapshot SQLite online via VACUUM INTO.
	s.handoffMu.Lock()
	s.handoffState.Phase = "snapshotting"
	s.handoffState.Percent = 80
	st = s.handoffState
	s.handoffMu.Unlock()
	s.emitHandoffProgress(st, true)

	snapPath := filepath.Join(s.store.TempDir, fmt.Sprintf("handoff-src-%d.db", time.Now().UnixNano()))
	defer os.Remove(snapPath)
	if err := s.db.VacuumInto(ctx, snapPath); err != nil {
		s.failHandoff(fmt.Errorf("snapshot database: %w", err))
		return
	}
	contents, err := db.SnapshotContents(ctx, snapPath)
	if err != nil {
		s.failHandoff(fmt.Errorf("read outgoing library: %w", err))
		return
	}
	for _, file := range contents.Managed {
		if _, ok := sizeByHash[file.Hash]; !ok {
			s.failHandoff(fmt.Errorf("a new file arrived during the move. Retry to include it"))
			return
		}
	}
	var unavailable []string
	for _, hash := range contents.LinkImages {
		if _, sent := sizeByHash[hash]; sent {
			continue
		}
		if _, err := s.store.StatOriginal(ctx, hash); !errors.Is(err, storage.ErrBlobNotFound) {
			s.failHandoff(fmt.Errorf("the saved link images changed during the move. Check storage and retry"))
			return
		}
		unavailable = append(unavailable, hash)
	}
	if len(unavailable) != 0 {
		if err := db.PrepareHandoff(ctx, snapPath, unavailable); err != nil {
			s.failHandoff(fmt.Errorf("prepare saved link images: %w", err))
			return
		}
	}
	snapSHA, snapSize, err := hashFileAndSize(snapPath)
	if err != nil {
		s.failHandoff(err)
		return
	}

	// 3. Commit verified snapshot to destination hub.
	s.handoffMu.Lock()
	s.handoffState.Phase = "committing"
	s.handoffState.Percent = 90
	st = s.handoffState
	s.handoffMu.Unlock()
	s.emitHandoffProgress(st, true)

	sf, err := os.Open(snapPath)
	if err != nil {
		s.failHandoff(err)
		return
	}
	commitReq, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL+"/api/v1/handoff/commit", sf)
	if err != nil {
		sf.Close()
		s.failHandoff(err)
		return
	}
	commitReq.ContentLength = snapSize
	commitReq.Header.Set("Content-Type", "application/octet-stream")
	commitReq.Header.Set("X-Wzyrm-Snapshot-SHA256", snapSHA)
	if token != "" {
		commitReq.Header.Set("Authorization", "Bearer "+token)
	}
	commitResp, err := putClient.Do(commitReq)
	sf.Close()
	if err != nil {
		s.failHandoff(fmt.Errorf("commit snapshot: %w", err))
		return
	}
	rawCommit, _ := io.ReadAll(io.LimitReader(commitResp.Body, 1024))
	commitResp.Body.Close()
	if commitResp.StatusCode != http.StatusOK {
		s.failHandoff(fmt.Errorf("destination commit failed (HTTP %d): %s", commitResp.StatusCode, strings.TrimSpace(string(rawCommit))))
		return
	}
	var ack struct {
		OK        bool   `json:"ok"`
		LibraryID string `json:"library_id"`
	}
	if json.Unmarshal(rawCommit, &ack) != nil || !ack.OK || ack.LibraryID != libID {
		s.failHandoff(fmt.Errorf("destination did not confirm this library. Check the destination before retrying"))
		return
	}

	// 4. Retire source hub cleanly to enforce single-writer invariant.
	relocVal := ""
	if retireSource {
		s.handoffMu.Lock()
		s.handoffState.Phase = "retiring"
		s.handoffState.Percent = 96
		st = s.handoffState
		s.handoffMu.Unlock()
		s.emitHandoffProgress(st, true)

		if err := s.db.RetireHandoff(ctx, targetURL, libID, contents.Seq); err != nil {
			s.failHandoff(fmt.Errorf("retire source hub: %w", err))
			return
		}
		relocVal = targetURL
		if s.bus != nil {
			s.bus.Publish(&model.Event{
				Type:      "library.relocated",
				ActorID:   "system:handoff",
				Timestamp: time.Now().UTC(),
				Payload: map[string]any{
					"target_url": targetURL,
					"library_id": libID,
				},
			})
		}
	}

	doneAt := time.Now().UTC()
	s.handoffMu.Lock()
	s.handoffRunning = false
	s.handoffState.Phase = "completed"
	s.handoffState.Percent = 100
	s.handoffState.RelocatedTo = relocVal
	s.handoffState.CompletedAt = &doneAt
	finalState := s.handoffState
	s.handoffMu.Unlock()
	s.emitHandoffProgress(finalState, true)
}

func (s *Server) collectHandoffBlobs(ctx context.Context) ([]string, map[string]int64, error) {
	contents, err := s.db.BackupContents(ctx)
	if err != nil {
		return nil, nil, err
	}
	sizeByHash := make(map[string]int64, len(contents.Managed)+len(contents.LinkImages))
	hashes := make([]string, 0, len(contents.Managed)+len(contents.LinkImages))
	for _, b := range contents.Managed {
		h := strings.ToLower(strings.TrimSpace(b.Hash))
		if isValidSHA256Hex(h) {
			if _, dup := sizeByHash[h]; !dup {
				hashes = append(hashes, h)
				sizeByHash[h] = b.SizeBytes
			}
		}
	}
	for _, raw := range contents.LinkImages {
		h := strings.ToLower(strings.TrimSpace(raw))
		if !isValidSHA256Hex(h) {
			continue
		}
		if _, dup := sizeByHash[h]; dup {
			continue
		}
		if sz, err := s.store.StatOriginal(ctx, h); err == nil && sz >= 0 {
			hashes = append(hashes, h)
			sizeByHash[h] = sz
		}
	}
	return hashes, sizeByHash, nil
}

func hashFileAndSize(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}
