package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/user1303836/wzyrm/internal/media"
	"github.com/user1303836/wzyrm/internal/model"
	"github.com/user1303836/wzyrm/internal/tools"
)

type mediaToolsInstall struct {
	done chan struct{}
	res  MediaToolsResult
	err  error
}

type EnsureMediaToolsOptions struct {
	Actor       string
	ForceUpdate bool
}

type MediaToolsResult struct {
	Ready     bool
	Ytdlp     tools.ToolStatus
	FFmpeg    media.FFmpegPaths
	JSRuntime tools.JSRuntime
	YtdlpErr  error
	FFmpegErr error
	JSErr     error
}

func (s *Server) jsRuntimeStatus(ctx context.Context) (tools.JSRuntime, bool) {
	if s.deno != nil {
		if ctx == nil || ctx.Err() != nil {
			ctx = context.Background()
		}
		return s.deno.DetectWorking(ctx, s.cfg.DataDir), s.deno.Installing()
	}
	return tools.DetectJSRuntime(s.cfg.DataDir), false
}

func (s *Server) isMediaToolsInstalling() bool {
	s.mediaToolsMu.Lock()
	active := s.mediaToolsJob != nil
	s.mediaToolsMu.Unlock()
	return active
}

// MediaToolsReady reports whether yt-dlp, ffmpeg/ffprobe, and a working JS runtime are all available.
func (s *Server) MediaToolsReady(ctx context.Context) bool {
	yt := s.ytdlpStatus(ctx)
	ffPaths, _ := s.ffmpegStatus()
	jsRT, _ := s.jsRuntimeStatus(ctx)
	return yt.Installed && ffPaths.Available() && jsRT.Available()
}

// EnsureMediaTools installs any missing media tools (yt-dlp, ffmpeg/ffprobe, and managed Deno if
// no working JS runtime exists). Concurrent callers coalesce onto the in-flight provisioning job.
func (s *Server) EnsureMediaTools(ctx context.Context, opts EnsureMediaToolsOptions) (MediaToolsResult, error) {
	actor := strings.TrimSpace(opts.Actor)
	if actor == "" {
		actor = "system:tools"
	}

	s.mediaToolsMu.Lock()
	if current := s.mediaToolsJob; current != nil {
		s.mediaToolsMu.Unlock()
		select {
		case <-current.done:
			return current.res, current.err
		case <-ctx.Done():
			return s.snapshotMediaTools(context.Background()), ctx.Err()
		}
	}
	job := &mediaToolsInstall{done: make(chan struct{})}
	s.mediaToolsJob = job
	s.mediaToolsMu.Unlock()

	publish := func() {
		if s.bus == nil {
			return
		}
		pubCtx := ctx
		if pubCtx.Err() != nil {
			pubCtx = context.Background()
		}
		s.bus.Publish(&model.Event{
			Type:      "status.updated",
			ActorID:   actor,
			Timestamp: time.Now().UTC(),
			Payload:   s.buildSystemStatus(pubCtx, false),
		})
	}

	publish()
	res, err := s.runEnsureMediaTools(ctx, actor, opts.ForceUpdate)

	s.mediaToolsMu.Lock()
	job.res = res
	job.err = err
	s.mediaToolsJob = nil
	close(job.done)
	s.mediaToolsMu.Unlock()

	publish()
	return res, err
}

func (s *Server) snapshotMediaTools(ctx context.Context) MediaToolsResult {
	yt := s.ytdlpStatus(ctx)
	ffPaths, _ := s.ffmpegStatus()
	jsRT, _ := s.jsRuntimeStatus(ctx)
	return MediaToolsResult{
		Ready:     yt.Installed && ffPaths.Available() && jsRT.Available(),
		Ytdlp:     yt,
		FFmpeg:    ffPaths,
		JSRuntime: jsRT,
	}
}

func (s *Server) runEnsureMediaTools(ctx context.Context, actor string, forceUpdate bool) (MediaToolsResult, error) {
	_ = os.MkdirAll(filepath.Join(s.cfg.DataDir, "bin"), 0o755)

	ytStatus := s.ytdlpStatus(ctx)
	ffPaths, _ := s.ffmpegStatus()

	needYtdlp := !ytStatus.Installed || (forceUpdate && (ytStatus.Managed || strings.TrimSpace(s.cfg.Media.YtdlpPath) == ""))
	needFFmpeg := s.media != nil && !ffPaths.Available()

	var (
		wg       sync.WaitGroup
		ytErr    error
		ffErr    error
		jsErr    error
	)

	if needYtdlp && s.tools != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, ytErr = s.tools.InstallOrUpdate(ctx)
		}()
	}

	if needFFmpeg && s.ffmpeg != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ffErr = s.installFFmpeg(ctx, actor)
		}()
	}

	if s.deno != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, jsErr = s.deno.Ensure(ctx, s.cfg.DataDir)
		}()
	}

	wg.Wait()

	snapCtx := ctx
	if snapCtx.Err() != nil {
		snapCtx = context.Background()
	}
	res := s.snapshotMediaTools(snapCtx)
	res.YtdlpErr = ytErr
	res.FFmpegErr = ffErr
	res.JSErr = jsErr

	var joinedErr error
	if ytErr != nil || ffErr != nil || jsErr != nil {
		joinedErr = errors.Join(ytErr, ffErr, jsErr)
	}
	return res, joinedErr
}

func (s *Server) handleInstallMediaTools(w http.ResponseWriter, r *http.Request) {
	auth, ok := requireOwnerOrAdmin(w, r)
	if !ok {
		return
	}

	var req struct {
		RetryItemID string `json:"retry_item_id"`
		ItemID      string `json:"item_id"`
		ForceUpdate *bool  `json:"force_update"`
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

	retryID := strings.TrimSpace(req.RetryItemID)
	if retryID == "" {
		retryID = strings.TrimSpace(req.ItemID)
	}

	forceUpdate := false
	if req.ForceUpdate != nil {
		forceUpdate = *req.ForceUpdate
	} else if retryID == "" && s.MediaToolsReady(r.Context()) {
		// Explicit "Update" action from Settings when all tools are already installed refreshes yt-dlp.
		forceUpdate = true
	}

	res, err := s.EnsureMediaTools(r.Context(), EnsureMediaToolsOptions{
		Actor:       auth.ActorID,
		ForceUpdate: forceUpdate,
	})
	if err != nil {
		log.Printf("media: ensure media tools failed: %v", err)
		statusCode := http.StatusBadGateway
		msg := "Couldn’t set up media saving tools right now. Check the hub’s internet connection and free space, then try again."
		if errors.Is(err, tools.ErrUnsupportedFFmpeg) && res.YtdlpErr == nil && res.JSErr == nil {
			statusCode = http.StatusNotImplemented
			msg = "This platform requires manual setup for audio and video processing tools."
		} else if errors.Is(err, tools.ErrUnsupportedDeno) && res.YtdlpErr == nil && res.FFmpegErr == nil {
			statusCode = http.StatusNotImplemented
			msg = "This platform requires manual setup for a JavaScript runtime."
		}
		writeJSON(w, statusCode, map[string]any{
			"ok":                 false,
			"ready":              res.Ready,
			"error":              msg,
			"ytdlp":              res.Ytdlp,
			"ffmpeg_enabled":     res.FFmpeg.Available(),
			"ffmpeg_managed":     res.FFmpeg.Managed,
			"ffmpeg_path":        res.FFmpeg.FFmpeg,
			"ffprobe_path":       res.FFmpeg.FFprobe,
			"js_runtime_enabled": res.JSRuntime.Available(),
			"js_runtime_name":    res.JSRuntime.Name,
			"js_runtime_managed": res.JSRuntime.Managed,
		})
		return
	}

	if retryID != "" && s.xdl != nil {
		if item, err := s.db.GetItem(r.Context(), retryID); err == nil {
			s.xdl.EnqueueItem(item)
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                 true,
		"ready":              res.Ready,
		"ytdlp":              res.Ytdlp,
		"ffmpeg_enabled":     res.FFmpeg.Available(),
		"ffmpeg_managed":     res.FFmpeg.Managed,
		"ffmpeg_path":        res.FFmpeg.FFmpeg,
		"ffprobe_path":       res.FFmpeg.FFprobe,
		"js_runtime_enabled": res.JSRuntime.Available(),
		"js_runtime_name":    res.JSRuntime.Name,
		"js_runtime_managed": res.JSRuntime.Managed,
	})
}
