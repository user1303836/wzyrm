package api

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/user1303836/wzyrm/internal/backup"
	"github.com/user1303836/wzyrm/internal/model"
)

func (s *Server) handleGetBackupStatus(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireOwnerOrAdmin(w, r); !ok {
		return
	}
	writeJSON(w, http.StatusOK, s.backups.Status(r.Context()))
}

func (s *Server) handleUpdateBackupConfig(w http.ResponseWriter, r *http.Request) {
	auth, ok := requireOwnerOrAdmin(w, r)
	if !ok {
		return
	}
	var req backup.BackupConfig
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	st, err := s.backups.SetConfig(r.Context(), req)
	if err != nil {
		mapDBError(w, err)
		return
	}
	if s.bus != nil {
		s.bus.Publish(&model.Event{
			Type:      "backup.updated",
			ActorID:   auth.ActorID,
			Timestamp: time.Now().UTC(),
			Payload:   st,
		})
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleRunBackup(w http.ResponseWriter, r *http.Request) {
	auth, ok := requireOwnerOrAdmin(w, r)
	if !ok {
		return
	}
	st, manifest, err := s.backups.Run(r.Context())
	if s.bus != nil {
		s.bus.Publish(&model.Event{
			Type:      "backup.updated",
			ActorID:   auth.ActorID,
			Timestamp: time.Now().UTC(),
			Payload:   st,
		})
	}
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":     false,
			"error":  err.Error(),
			"status": st,
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"status":   st,
		"manifest": manifest,
	})
}

func (s *Server) handleInspectBackup(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireOwnerOrAdmin(w, r); !ok {
		return
	}
	var req struct {
		Path string `json:"path"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	res := s.backups.Inspect(r.Context(), req.Path)
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleRestoreBackup(w http.ResponseWriter, r *http.Request) {
	auth, ok := requireOwnerOrAdmin(w, r)
	if !ok {
		return
	}
	var req struct {
		Path      string `json:"path"`
		Snapshot  string `json:"snapshot"`
		CopyBlobs *bool  `json:"copy_blobs"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	copyBlobs := true
	if req.CopyBlobs != nil {
		copyBlobs = *req.CopyBlobs
	}
	res, err := s.backups.Restore(r.Context(), req.Path, req.Snapshot, copyBlobs)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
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

// StartBackupScheduler runs periodic incremental backups when backups are enabled.
func (s *Server) StartBackupScheduler(ctx context.Context) {
	if s == nil || s.backups == nil {
		return
	}
	go func() {
		ticker := time.NewTicker(10 * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if s.backups.ShouldRunScheduled(ctx) {
					st, _, _ := s.backups.Run(ctx)
					if s.bus != nil {
						s.bus.Publish(&model.Event{
							Type:      "backup.updated",
							ActorID:   "system:backup",
							Timestamp: time.Now().UTC(),
							Payload:   st,
						})
					}
				}
			}
		}
	}()
}
