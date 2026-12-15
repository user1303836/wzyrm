package api

import (
	"context"
	"errors"
	"log"
	"net/http"
	"time"

	"github.com/user1303836/wzyrm/internal/media"
	"github.com/user1303836/wzyrm/internal/model"
	"github.com/user1303836/wzyrm/internal/tools"
)

type ffmpegInstall struct {
	done chan struct{}
	err  error
}

func (s *Server) ffmpegStatus() (media.FFmpegPaths, bool) {
	s.ffmpegMu.Lock()
	defer s.ffmpegMu.Unlock()
	return s.media.FFmpegPaths(), s.ffmpegJob != nil
}

func (s *Server) handleInstallFFmpeg(w http.ResponseWriter, r *http.Request) {
	auth, ok := requireOwnerOrAdmin(w, r)
	if !ok {
		return
	}
	if s.media == nil {
		writeError(w, http.StatusServiceUnavailable, "Media processing is unavailable on this hub.")
		return
	}
	if err := s.installFFmpeg(r.Context(), auth.ActorID); err != nil {
		if errors.Is(err, tools.ErrUnsupportedFFmpeg) {
			writeError(w, http.StatusNotImplemented, "This hub needs a manual installation of FFmpeg and FFprobe.")
			return
		}
		log.Printf("media: installing tools: %v", err)
		if errors.Is(err, tools.ErrIncompatibleFFmpeg) {
			writeError(w, http.StatusBadGateway, "This hub can’t run the downloaded tools. Install FFmpeg and FFprobe using the hub’s system packages, then restart the hub.")
			return
		}
		writeError(w, http.StatusBadGateway, "Couldn’t install audio and video tools. Check the hub’s internet connection and free space, then try again.")
		return
	}
	paths := s.media.FFmpegPaths()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "installed": paths.Available(), "managed": paths.Managed,
		"ffmpeg_path": paths.FFmpeg, "ffprobe_path": paths.FFprobe,
	})
}

func (s *Server) installFFmpeg(ctx context.Context, actor string) error {
	s.ffmpegMu.Lock()
	if current := s.ffmpegJob; current != nil {
		s.ffmpegMu.Unlock()
		select {
		case <-current.done:
			return current.err
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	job := &ffmpegInstall{done: make(chan struct{})}
	s.ffmpegJob = job
	s.ffmpegMu.Unlock()

	publish := func() {
		s.bus.Publish(&model.Event{
			Type: "status.updated", ActorID: actor, Timestamp: time.Now().UTC(),
			Payload: s.buildSystemStatus(ctx, false),
		})
	}
	publish()
	job.err = s.ffmpeg.Install(ctx, s.cfg.DataDir)
	s.ffmpegMu.Lock()
	if job.err == nil {
		s.media.ReloadFFmpeg(s.cfg)
		if !s.media.HasFFmpeg() {
			job.err = errors.New("could not locate installed audio and video tools")
		}
	}
	s.ffmpegJob = nil
	close(job.done)
	s.ffmpegMu.Unlock()
	publish()
	if job.err == nil {
		s.media.BackfillMedia()
	}
	return job.err
}
