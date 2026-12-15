package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"time"

	"github.com/user1303836/wzyrm/internal/backup"
	"github.com/user1303836/wzyrm/internal/model"
)

func (s *Server) registerBackups() {
	const base = "/api/v1/backups/"
	handle := func(method, route string, handler http.HandlerFunc) {
		s.mux.HandleFunc(method+" "+base+route, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			if _, ok := requireOwnerOrAdmin(w, r); !ok {
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, 32<<10)
			handler(w, r)
		})
	}
	handle("GET", "status", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, clientBackupStatus(s.backups.Status(r.Context())))
	})
	handle("GET", "providers", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.backups.Providers())
	})
	handle("POST", "key", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"recovery_key": s.backups.IssueKey()})
	})
	handle("POST", "review", func(w http.ResponseWriter, r *http.Request) {
		var req backup.Setup
		if !backupBody(w, r, &req) {
			return
		}
		review, err := s.backups.Review(r.Context(), req)
		backupResponse(w, review, err)
	})
	handle("PUT", "config", s.handleUpdateBackupConfig)
	handle("POST", "run", s.handleRunBackup)
	handle("POST", "verify", s.handleRunBackup)
	handle("POST", "cancel", func(w http.ResponseWriter, r *http.Request) {
		s.backups.Cancel()
		writeJSON(w, http.StatusOK, clientBackupStatus(s.backups.Status(r.Context())))
	})
	handle("POST", "disconnect", func(w http.ResponseWriter, r *http.Request) {
		err := s.backups.Disconnect(r.Context())
		st := s.backups.Status(r.Context())
		s.backupEvent(authFromCtx(r.Context()).ActorID, st)
		backupResponse(w, clientBackupStatus(st), err)
	})
	handle("POST", "inspect", func(w http.ResponseWriter, r *http.Request) {
		var req backup.Source
		if !backupBody(w, r, &req) {
			return
		}
		writeJSON(w, http.StatusOK, s.backups.InspectSource(r.Context(), req))
	})
	handle("POST", "restore", s.handleRestoreBackup)
	handle("POST", "oauth/start", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Provider string `json:"provider"`
		}
		if !backupBody(w, r, &req) {
			return
		}
		res, err := s.backups.StartSignIn(req.Provider)
		backupResponse(w, res, err)
	})
	signIn := func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ConnectionID string `json:"connection_id"`
		}
		if !backupBody(w, r, &req) {
			return
		}
		if r.URL.Path == base+"oauth/cancel" {
			s.backups.CancelSignIn(req.ConnectionID)
			writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
			return
		}
		res, err := s.backups.SignInStatus(req.ConnectionID)
		backupResponse(w, res, err)
	}
	handle("POST", "oauth/status", signIn)
	handle("POST", "oauth/cancel", signIn)
	s.mux.HandleFunc("GET "+base+"oauth/{provider}/callback", s.handleBackupCallback)
}

func backupBody(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(r.Body)
	if dec.Decode(v) != nil || dec.Decode(new(any)) != io.EOF {
		writeError(w, http.StatusBadRequest, "invalid backup request")
		return false
	}
	return true
}

func backupResponse(w http.ResponseWriter, res any, err error) {
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleBackupCallback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	q := r.URL.Query()
	if err := s.backups.FinishSignIn(r.Context(), r.PathValue("provider"), q.Get("state"), q.Get("code")); err != nil {
		http.Error(w, "Sign-in did not finish. Return to wzyrm and try again.", http.StatusBadRequest)
		return
	}
	_, _ = io.WriteString(w, "Connected. Return to wzyrm to continue. You can close this tab.")
}

func clientBackupStatus(st backup.BackupStatus) backup.BackupStatus {
	st.KeyID, st.Root = "", ""
	return st
}

func (s *Server) backupEvent(actor string, st backup.BackupStatus) {
	if s.bus != nil {
		s.bus.Publish(&model.Event{Type: "backup.updated", ActorID: actor, Timestamp: time.Now().UTC(), Payload: clientBackupStatus(st)})
	}
}

func (s *Server) handleUpdateBackupConfig(w http.ResponseWriter, r *http.Request) {
	var req struct {
		backup.Setup
		Include *bool `json:"include_linked_originals"`
		Enabled *bool `json:"enabled"`
	}
	if !backupBody(w, r, &req) {
		return
	}
	if req.RecoveryKey == "" {
		current := s.backups.GetConfig(r.Context())
		req.Setup.Enabled, req.IncludeLinkedOriginals = current.Enabled, current.IncludeLinkedOriginals
	}
	if req.Include != nil {
		req.IncludeLinkedOriginals = *req.Include
	}
	if req.Enabled != nil {
		req.Setup.Enabled = *req.Enabled
	}
	st, err := s.backups.Configure(r.Context(), req.Setup)
	if err == nil {
		s.backupEvent(authFromCtx(r.Context()).ActorID, st)
	}
	backupResponse(w, clientBackupStatus(st), err)
}

func (s *Server) handleRunBackup(w http.ResponseWriter, r *http.Request) {
	var st backup.BackupStatus
	var manifest *backup.Manifest
	var err error
	if r.URL.Path == "/api/v1/backups/verify" {
		st, err = s.backups.Verify(r.Context())
	} else {
		st, manifest, err = s.backups.Run(r.Context())
	}
	s.backupEvent(authFromCtx(r.Context()).ActorID, st)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error(), "status": clientBackupStatus(st)})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "status": clientBackupStatus(st), "manifest": manifest})
}

func (s *Server) handleRestoreBackup(w http.ResponseWriter, r *http.Request) {
	var req backup.RestoreRequest
	if !backupBody(w, r, &req) {
		return
	}
	res, err := s.backups.Recover(r.Context(), req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if s.media != nil {
		s.media.RegeneratePreviews()
	}
	s.backupEvent(authFromCtx(r.Context()).ActorID, s.backups.Status(r.Context()))
	if s.bus != nil {
		s.bus.Publish(&model.Event{Type: "library.restored", ActorID: authFromCtx(r.Context()).ActorID, Timestamp: time.Now().UTC(), Payload: res})
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) StartBackupScheduler(ctx context.Context) {
	if s == nil || s.backups == nil {
		return
	}
	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			s.backups.RunScheduled(ctx, func(st backup.BackupStatus) {
				s.backupEvent("system:backup", st)
			})
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
}
