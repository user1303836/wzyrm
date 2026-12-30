package importer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/model"
	"github.com/user1303836/wzyrm/internal/storage"
)

const (
	commitMicroBatchSize   = 35
	commitYieldDuration    = 10 * time.Millisecond
	maxConcurrentDownloads = 3
	defaultMaxAttachmentMB = 256
	cdnRefreshBatchSize    = 50
	replyLinkBatchSize     = 500
	maxStoredWarnings      = 200
)

type StartBatchRequest struct {
	SessionID        string `json:"session_id,omitempty"`
	RefreshSessionID string `json:"refresh_session_id,omitempty"`
	SkipPreview      bool   `json:"skip_preview,omitempty"`
}

type ResumeBatchRequest struct {
	SessionID        string `json:"session_id,omitempty"`
	RefreshSessionID string `json:"refresh_session_id,omitempty"`
}

func (m *Manager) StartBatch(ctx context.Context, batchID string, req StartBatchRequest) (*BatchView, error) {
	return m.launchBatch(ctx, batchID, req.SessionID, req.RefreshSessionID, req.SkipPreview, false)
}

func (m *Manager) ResumeBatch(ctx context.Context, batchID string, req ResumeBatchRequest) (*BatchView, error) {
	return m.launchBatch(ctx, batchID, req.SessionID, req.RefreshSessionID, false, true)
}

func (m *Manager) launchBatch(ctx context.Context, batchID, sessionID, refreshSessionID string, skipPreview, isResume bool) (*BatchView, error) {
	m.mu.Lock()
	if m.shuttingDown {
		m.mu.Unlock()
		return nil, context.Canceled
	}
	if _, already := m.runs[batchID]; already || len(m.rollingBack) > 0 || m.previewing[batchID] > 0 {
		m.mu.Unlock()
		return nil, ErrBatchRunning
	}
	m.mu.Unlock()

	b, err := m.db.GetImportBatch(ctx, batchID)
	if err != nil {
		return nil, err
	}

	if isResume {
		if b.Status != "paused" && b.Status != "failed" {
			return nil, fmt.Errorf("%w: batch in status %q cannot be resumed", ErrInvalidState, b.Status)
		}
	} else {
		switch b.Status {
		case "draft", "staging", "paused", "failed":
		case "running":
			return nil, ErrBatchRunning
		default:
			return nil, fmt.Errorf("%w: batch in status %q cannot be started", ErrInvalidState, b.Status)
		}
	}

	p, ok := m.Provider(b.Provider)
	if !ok {
		return nil, fmt.Errorf("%w: unknown provider %q", db.ErrInvalidInput, b.Provider)
	}

	if sessionID != "" || refreshSessionID != "" {
		m.bindSessions(batchID, sessionID, refreshSessionID)
	}
	creds, sid, rsid, err := m.resolveCredentials(b, sessionID, refreshSessionID)
	if err != nil {
		return nil, err
	}

	m.mu.Lock()
	if m.shuttingDown {
		m.mu.Unlock()
		return nil, context.Canceled
	}
	if _, already := m.runs[batchID]; already || len(m.rollingBack) > 0 || m.previewing[batchID] > 0 {
		m.mu.Unlock()
		return nil, ErrBatchRunning
	}

	if sid != "" && !m.Sessions.Pin(sid) {
		m.mu.Unlock()
		return nil, ErrSessionRequired
	}
	if rsid != "" {
		if !m.Sessions.Pin(rsid) {
			rsid = ""
		}
	}

	runCtx, cancel := context.WithCancel(m.rootCtx)
	run := &activeRun{
		ctx:        runCtx,
		cancel:     cancel,
		done:       make(chan struct{}),
		liveStatus: "running",
		livePhase:  "starting",
	}
	m.runs[batchID] = run
	m.mu.Unlock()

	cp := decodeBatchCheckpoint(b.CheckpointJSON)
	if !isResume {
		cp.SkipPreview = skipPreview
	}
	cpRaw, _ := json.Marshal(cp)
	cpStr := string(cpRaw)
	runningStatus := "running"
	emptyErr := ""
	updated, err := m.db.UpdateImportBatch(ctx, batchID, db.UpdateImportBatchInput{
		Status:           &runningStatus,
		ErrorMessage:     &emptyErr,
		CheckpointJSON:   &cpStr,
		ClearCompletedAt: true,
	})
	if err != nil {
		m.mu.Lock()
		delete(m.runs, batchID)
		m.mu.Unlock()
		cancel()
		close(run.done)
		if sid != "" {
			m.Sessions.Unpin(sid)
		}
		if rsid != "" {
			m.Sessions.Unpin(rsid)
		}
		return nil, err
	}

	view := m.buildBatchView(updated, nil)
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		defer close(run.done)
		sessionsReleased := false
		releaseSessions := func(wipe bool) {
			if sessionsReleased {
				return
			}
			sessionsReleased = true
			if sid != "" {
				m.Sessions.Unpin(sid)
				if wipe {
					m.Sessions.DeleteIfUnpinned(sid)
				}
			}
			if rsid != "" {
				m.Sessions.Unpin(rsid)
				if wipe {
					m.Sessions.DeleteIfUnpinned(rsid)
				}
			}
		}
		defer func() {
			m.mu.Lock()
			delete(m.runs, batchID)
			m.mu.Unlock()
			cancel()
			releaseSessions(false)
		}()
		m.executeRun(run, updated, p, creds, releaseSessions)
	}()

	return view, nil
}

func (m *Manager) PauseBatch(ctx context.Context, batchID string) (*BatchView, error) {
	b, err := m.db.GetImportBatch(ctx, batchID)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	run := m.runs[batchID]
	rb := m.rollingBack[batchID]
	m.mu.Unlock()
	if rb {
		return nil, ErrBatchRunning
	}

	if run != nil {
		run.mu.Lock()
		run.pauseRequested = true
		run.mu.Unlock()
		run.cancel()
		select {
		case <-run.done:
		case <-ctx.Done():
		}
		updated, err := m.db.GetImportBatch(ctx, batchID)
		if err != nil {
			return nil, err
		}
		return m.buildBatchView(updated, nil), nil
	}

	if b.Status == "paused" {
		return m.buildBatchView(b, nil), nil
	}
	if b.Status == "running" {
		st := "paused"
		updated, err := m.db.UpdateImportBatch(ctx, batchID, db.UpdateImportBatchInput{Status: &st})
		if err != nil {
			return nil, err
		}
		return m.buildBatchView(updated, nil), nil
	}
	return nil, fmt.Errorf("%w: batch in status %q cannot be paused", ErrBatchNotActive, b.Status)
}

func (m *Manager) CancelBatch(ctx context.Context, batchID string) (*BatchView, error) {
	b, err := m.db.GetImportBatch(ctx, batchID)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	run := m.runs[batchID]
	rb := m.rollingBack[batchID]
	m.mu.Unlock()
	if rb {
		return nil, ErrBatchRunning
	}

	if run != nil {
		run.mu.Lock()
		run.cancelRequested = true
		run.mu.Unlock()
		run.cancel()
		select {
		case <-run.done:
		case <-ctx.Done():
		}
		updated, err := m.db.GetImportBatch(ctx, batchID)
		if err != nil {
			return nil, err
		}
		return m.buildBatchView(updated, nil), nil
	}

	if b.Status == "cancelled" {
		return m.buildBatchView(b, nil), nil
	}
	if b.Status == "completed" || b.Status == "rolled_back" {
		return nil, fmt.Errorf("%w: batch in status %q cannot be cancelled", ErrInvalidState, b.Status)
	}

	st := "cancelled"
	updated, err := m.db.UpdateImportBatch(ctx, batchID, db.UpdateImportBatchInput{Status: &st})
	if err != nil {
		return nil, err
	}
	m.closeAndRemoveStaging(batchID)
	src := decodeBatchSourceSummary(b.SourceSummaryJSON)
	if src.ArchiveID != "" {
		m.deleteArchiveIfUnreferenced(ctx, src.ArchiveID, batchID)
	}
	view := m.buildBatchView(updated, nil)
	m.publishProgress(updated, nil, decodeBatchStats(updated.StatsJSON), decodeBatchWarnings(updated.WarningsJSON), true)
	return view, nil
}

type runState struct {
	mgr       *Manager
	run       *activeRun
	batch     *db.ImportBatch
	provider  SourceProvider
	creds     Credentials
	scope     BatchScope
	mapping   BatchMapping
	filters   BatchFilters
	opts        BatchOptions
	selection   SelectionSpec
	compiledSel *CompiledSelection
	src         BatchSourceSummary
	cp          BatchCheckpoint
	stats       BatchStats
	warnings    []string

	catCache      map[string]string
	chanCache     map[string]*model.Channel
	threadCache   map[string]string
	committedKeys map[string]bool
	seenWarnings  map[string]struct{}
	rules         []model.RoutingRule

	importedItemIDs []string
	linkedItemIDs   []string
	deferredReplies []db.ReplyLinkPair
}

func (rs *runState) addWarning(msg string) {
	msg = strings.TrimSpace(msg)
	if msg == "" {
		return
	}
	rs.stats.WarningsCount++
	if len(rs.warnings) < maxStoredWarnings {
		rs.warnings = append(rs.warnings, msg)
	}
}

func (rs *runState) addPageWarning(msg string) {
	msg = strings.TrimSpace(msg)
	if msg == "" {
		return
	}
	if rs.seenWarnings == nil {
		rs.seenWarnings = make(map[string]struct{})
	}
	if _, dup := rs.seenWarnings[msg]; dup {
		return
	}
	rs.seenWarnings[msg] = struct{}{}
	rs.addWarning(msg)
}

func (rs *runState) externalKeyFor(msgID string) string {
	if rs.opts.SkipDuplicates {
		return msgID
	}
	return rs.batch.ID + ":" + msgID
}

func (rs *runState) setPhase(phase string) {
	rs.stats.Phase = phase
	rs.run.mu.Lock()
	rs.run.livePhase = phase
	rs.run.mu.Unlock()
}

func (rs *runState) checkDiskSpace(extraBytes int64) error {
	rs.mgr.mu.Lock()
	reserve := rs.mgr.diskReserve
	freeFn := rs.mgr.diskFreeFn
	rs.mgr.mu.Unlock()
	if reserve <= 0 || freeFn == nil || rs.mgr.store == nil {
		return nil
	}
	dir := rs.mgr.store.CurrentBlobDir()
	if dir == "" {
		dir = rs.mgr.dataDir
	}
	free, ok := freeFn(dir)
	if !ok {
		return nil
	}
	need := reserve
	if extraBytes > 0 {
		need += extraBytes
	}
	if free < need {
		return fmt.Errorf("%w: need %d bytes free, have %d", ErrDiskSpaceLow, need, free)
	}
	return nil
}

func (m *Manager) executeRun(run *activeRun, b *db.ImportBatch, p SourceProvider, creds Credentials, releaseSessions func(wipe bool)) {
	rs := &runState{
		mgr:         m,
		run:         run,
		batch:       b,
		provider:    p,
		creds:       creds,
		scope:       decodeBatchScope(b.ScopeJSON),
		mapping:     decodeBatchMapping(b.MappingJSON),
		filters:     decodeBatchFilters(b.FilterJSON),
		opts:        decodeBatchOptions(b.OptionsJSON),
		selection:   decodeBatchSelection(b.SelectionJSON),
		src:         decodeBatchSourceSummary(b.SourceSummaryJSON),
		cp:          decodeBatchCheckpoint(b.CheckpointJSON),
		stats:       decodeBatchStats(b.StatsJSON),
		warnings:    decodeBatchWarnings(b.WarningsJSON),
		catCache:      make(map[string]string),
		chanCache:     make(map[string]*model.Channel),
		threadCache:   make(map[string]string),
		committedKeys: make(map[string]bool),
		seenWarnings:  make(map[string]struct{}),
	}
	rs.compiledSel = CompileSelection(rs.selection)
	for _, w := range rs.warnings {
		rs.seenWarnings[w] = struct{}{}
	}
	if rs.stats.WarningsCount < len(rs.warnings) {
		rs.stats.WarningsCount = len(rs.warnings)
	}
	rs.deferredReplies = slices.Clone(rs.cp.PendingReplies)

	if rs.opts.ApplyRoutingRules {
		if rules, err := m.db.ListRoutingRules(run.ctx); err == nil {
			for _, r := range rules {
				if r.Enabled {
					rs.rules = append(rs.rules, r)
				}
			}
		}
	}

	m.publishProgress(b, run, rs.stats, rs.warnings, true)

	err := rs.runPipeline(run.ctx)
	rs.finalize(err, releaseSessions)
}

func (rs *runState) runPipeline(ctx context.Context) error {
	hasStaging := !rs.cp.SkipPreview && StagingDBExists(rs.mgr.dataDir, rs.batch.ID)
	var staging *StagingDB
	if hasStaging {
		var err error
		staging, err = rs.mgr.openStaging(rs.batch.ID)
		if err != nil {
			return err
		}
		if cnt, err := staging.CountMessages(ctx); err != nil || cnt == 0 {
			hasStaging = false
		}
	}

	if hasStaging {
		if totalStr, ok, _ := staging.GetMeta(ctx, "total_results"); ok && rs.stats.TotalEstimated == nil {
			if n, err := strconv.Atoi(totalStr); err == nil {
				rs.stats.TotalEstimated = &n
			}
		}
		if approxStr, ok, _ := staging.GetMeta(ctx, "total_is_approximate"); ok {
			rs.stats.TotalIsApproximate = approxStr == "true"
		}

		// Mode A1: Cherry-pick include mode — commit ONLY selected staged rows, zero extra API calls.
		if rs.selection.NormalizedMode() == SelectionModeInclude {
			rs.setPhase("committing")
			msgs, err := staging.ListByIDsOrdered(ctx, rs.selection.IDs)
			if err != nil {
				return err
			}
			total := len(msgs)
			rs.stats.TotalEstimated = &total
			rs.stats.TotalIsApproximate = false
			if err := rs.commitMessagesInChunks(ctx, msgs, false); err != nil {
				return err
			}
			rs.cp.StagedCommitted = true
			rs.cp.StreamDone = true
		} else {
			// Mode A2: Exclude mode — commit staged rows first, then stream unfetched remainder.
			if !rs.cp.StagedCommitted {
				rs.setPhase("committing")
				for {
					if ctx.Err() != nil {
						return ctx.Err()
					}
					batchMsgs, err := staging.ListOrderedChunk(ctx, rs.cp.LastStagedIsThread, rs.cp.LastStagedChannel, rs.cp.LastStagedTS, rs.cp.LastStagedMsgID, commitMicroBatchSize)
					if err != nil {
						return err
					}
					if len(batchMsgs) == 0 {
						rs.cp.StagedCommitted = true
						break
					}
					if err := rs.commitMessagesInChunks(ctx, batchMsgs, true); err != nil {
						return err
					}
					last := batchMsgs[len(batchMsgs)-1]
					rs.cp.LastStagedIsThread = last.ThreadID != ""
					rs.cp.LastStagedChannel = last.ChannelID
					rs.cp.LastStagedTS = last.Timestamp.UTC().UnixNano()
					rs.cp.LastStagedMsgID = last.ID
					rs.persistCheckpoint(ctx)
				}
			}

			if !rs.cp.StreamDone {
				hasMoreStr, _, _ := staging.GetMeta(ctx, "has_more")
				if hasMoreStr == "true" {
					if rs.cp.StreamCursor == "" {
						if cur, ok, _ := staging.GetMeta(ctx, "next_cursor"); ok {
							rs.cp.StreamCursor = cur
						}
					}
					if rs.cp.SnapshotMaxID == "" {
						if snap, ok, _ := staging.GetMeta(ctx, "snapshot_max_id"); ok {
							rs.cp.SnapshotMaxID = snap
						}
					}
					if err := rs.streamRemainingPages(ctx); err != nil {
						return err
					}
				} else {
					rs.cp.StreamDone = true
				}
			}
		}
	} else {
		// Mode B: Direct streaming commit (skip_preview=true or no staged rows), zero staging writes.
		if !rs.cp.StreamDone {
			if err := rs.streamRemainingPages(ctx); err != nil {
				return err
			}
		}
	}

	// Post-batch reply linking across all committed pages/channels.
	if rs.opts.IncludeReplyContext && len(rs.deferredReplies) > 0 {
		rs.setPhase("linking")
		rs.mgr.publishProgress(rs.batch, rs.run, rs.stats, rs.warnings, false)
		for i := 0; i < len(rs.deferredReplies); i += replyLinkBatchSize {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			end := min(i+replyLinkBatchSize, len(rs.deferredReplies))
			if err := rs.mgr.db.LinkImportedReplies(ctx, rs.batch.ID, rs.batch.Provider, rs.deferredReplies[i:end]); err != nil {
				return err
			}
		}
		rs.deferredReplies = nil
		rs.cp.PendingReplies = nil
	}

	if rs.opts.PreserveThreads {
		if _, err := rs.mgr.db.LinkImportedThreadParents(ctx, rs.batch.ID, rs.batch.Provider); err != nil {
			return err
		}
	}

	rs.setPhase("finalizing")
	return nil
}

func (rs *runState) streamRemainingPages(ctx context.Context) error {
	for !rs.cp.StreamDone {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		rs.setPhase("fetching")
		page, err := rs.mgr.fetchPageMulti(
			ctx, rs.provider, rs.creds, rs.batch.Mode,
			rs.scope, rs.src, rs.filters, rs.opts,
			rs.cp.StreamCursor, rs.cp.SnapshotMaxID, 100, true,
		)
		if err != nil {
			var rlErr *ErrRateLimited
			if errors.As(err, &rlErr) {
				if sleepErr := rs.waitRateLimit(ctx, rlErr.RetryAfter, "Discord rate limit"); sleepErr != nil {
					return sleepErr
				}
				continue
			}
			var idxErr *ErrIndexing
			if errors.As(err, &idxErr) {
				if sleepErr := rs.waitRateLimit(ctx, idxErr.RetryAfter, "Discord search index warming up"); sleepErr != nil {
					return sleepErr
				}
				continue
			}
			return err
		}

		for _, w := range page.Warnings {
			rs.addPageWarning(w)
		}
		if len(page.Threads) > 0 {
			srcChanged := false
			for tid, ti := range page.Threads {
				if _, exists := rs.src.Threads[tid]; !exists {
					srcChanged = true
				}
				rs.src.Threads[tid] = ti
			}
			if srcChanged {
				if raw, err := json.Marshal(rs.src); err == nil {
					s := string(raw)
					_, _ = rs.mgr.db.UpdateImportBatch(ctx, rs.batch.ID, db.UpdateImportBatchInput{SourceSummaryJSON: &s})
				}
			}
		}
		if page.TotalResults != nil && rs.stats.TotalEstimated == nil {
			v := *page.TotalResults
			rs.stats.TotalEstimated = &v
			rs.stats.TotalIsApproximate = page.TotalIsApproximate
		}
		rs.stats.ScannedMessages += page.ScannedCount

		if page.RateLimitRetryAfterMS > 0 {
			if page.NextCursor != "" {
				rs.cp.StreamCursor = page.NextCursor
			}
			if page.SnapshotMaxID != "" {
				rs.cp.SnapshotMaxID = page.SnapshotMaxID
			}
			if sleepErr := rs.waitRateLimit(ctx, time.Duration(page.RateLimitRetryAfterMS)*time.Millisecond, "Discord rate limit"); sleepErr != nil {
				return sleepErr
			}
			continue
		}
		if page.IndexingRetryAfterMS > 0 {
			if page.NextCursor != "" {
				rs.cp.StreamCursor = page.NextCursor
			}
			if page.SnapshotMaxID != "" {
				rs.cp.SnapshotMaxID = page.SnapshotMaxID
			}
			if sleepErr := rs.waitRateLimit(ctx, time.Duration(page.IndexingRetryAfterMS)*time.Millisecond, "Discord search index warming up"); sleepErr != nil {
				return sleepErr
			}
			continue
		}

		if page.SnapshotMaxID != "" {
			rs.cp.SnapshotMaxID = page.SnapshotMaxID
		}
		nextCursor := page.NextCursor
		streamDone := !page.HasMore || (nextCursor != "" && nextCursor == rs.cp.StreamCursor && len(page.Items) == 0)

		if len(page.Items) > 0 {
			rs.setPhase("committing")
			items := slices.Clone(page.Items)
			for i := range items {
				enrichMessageNames(&items[i], rs.src, page.Threads)
			}
			// Sort non-thread parent messages strictly before thread messages, then
			// oldest -> newest per channel so thread starter messages exist before child threads.
			sort.SliceStable(items, func(i, j int) bool {
				tiThread := items[i].ThreadID != ""
				tjThread := items[j].ThreadID != ""
				if tiThread != tjThread {
					return !tiThread
				}
				if items[i].ChannelID != items[j].ChannelID {
					return items[i].ChannelID < items[j].ChannelID
				}
				ti, tj := items[i].Timestamp, items[j].Timestamp
				if !ti.Equal(tj) {
					return ti.Before(tj)
				}
				return items[i].ID < items[j].ID
			})

			if err := rs.commitMessagesInChunks(ctx, items, true); err != nil {
				return err
			}
			if err := rs.flushReadyDeferredReplies(ctx); err != nil {
				return err
			}
			// Only advance stream cursor/done after every micro-batch of this page has committed.
			rs.cp.StreamCursor = nextCursor
			rs.cp.StreamDone = streamDone
			rs.persistCheckpoint(ctx)
			rs.mgr.publishProgress(rs.batch, rs.run, rs.stats, rs.warnings, false)
		} else {
			rs.cp.StreamCursor = nextCursor
			rs.cp.StreamDone = streamDone
			rs.persistCheckpoint(ctx)
			rs.mgr.publishProgress(rs.batch, rs.run, rs.stats, rs.warnings, false)
		}
	}
	return nil
}

func (rs *runState) waitRateLimit(ctx context.Context, d time.Duration, reason string) error {
	if d < 250*time.Millisecond {
		d = 250 * time.Millisecond
	}
	untilStr := time.Now().UTC().Add(d).Format(time.RFC3339)
	rs.run.mu.Lock()
	rs.run.liveStatus = "rate_limited"
	rs.run.rateLimitUntil = &untilStr
	rs.run.rateLimitReason = reason
	rs.run.mu.Unlock()
	rs.stats.RateLimitUntil = &untilStr
	rs.stats.RateLimitReason = reason
	rs.mgr.publishProgress(rs.batch, rs.run, rs.stats, rs.warnings, true)

	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
	}

	rs.run.mu.Lock()
	rs.run.liveStatus = "running"
	rs.run.rateLimitUntil = nil
	rs.run.rateLimitReason = ""
	rs.run.mu.Unlock()
	rs.stats.RateLimitUntil = nil
	rs.stats.RateLimitReason = ""
	rs.mgr.publishProgress(rs.batch, rs.run, rs.stats, rs.warnings, true)
	return nil
}

func (rs *runState) commitMessagesInChunks(ctx context.Context, msgs []NormalizedMessage, applySelection bool) error {
	filtered := make([]NormalizedMessage, 0, len(msgs))
	for _, msg := range msgs {
		if applySelection && !rs.compiledSel.Matches(msg) {
			rs.stats.SkippedExcluded++
			continue
		}
		rs.stats.MatchedMessages++
		filtered = append(filtered, msg)
	}
	if len(filtered) == 0 {
		rs.persistCheckpoint(ctx)
		rs.mgr.publishProgress(rs.batch, rs.run, rs.stats, rs.warnings, false)
		return nil
	}

	for start := 0; start < len(filtered); {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		end := min(start+commitMicroBatchSize, len(filtered))
		// Split at non-thread -> thread boundary so starter items commit in SQLite
		// before resolveTargetThread looks up their parent_item_id.
		startIsThread := filtered[start].ThreadID != ""
		for k := start + 1; k < end; k++ {
			if (filtered[k].ThreadID != "") != startIsThread {
				end = k
				break
			}
		}
		chunk := filtered[start:end]
		if err := rs.commitSingleChunk(ctx, chunk); err != nil {
			return err
		}
		start = end
		// Yield briefly between micro-batches so wzyrm.db write lock stays responsive to live user traffic.
		if start < len(filtered) {
			timer := time.NewTimer(commitYieldDuration)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
			}
		}
	}
	return nil
}

type viewMirrorEntry struct {
	channelSlug string
	storageMode string
	blobHash    string
	filename    string
	createdAt   time.Time
}

type spooledAttachment struct {
	msgIdx      int
	att         NormalizedAttachment
	filename    string
	contentType string
	localPath   string
	isTemp      bool
	size        int64
}

func (rs *runState) commitSingleChunk(ctx context.Context, chunk []NormalizedMessage) error {
	// Pre-check duplicates using effective external keys so resume and cross-batch dedup
	// avoid downloading attachments for messages already committed live.
	skipMap := map[string]string{}
	keys := make([]string, 0, len(chunk))
	for _, m := range chunk {
		keys = append(keys, rs.externalKeyFor(m.ID))
	}
	if found, err := rs.mgr.db.LookupImportedItemIDs(ctx, rs.batch.Provider, keys); err == nil {
		skipMap = found
		for k := range found {
			rs.committedKeys[k] = true
		}
	}

	activeChunk := make([]NormalizedMessage, 0, len(chunk))
	for _, msg := range chunk {
		if _, dup := skipMap[rs.externalKeyFor(msg.ID)]; dup {
			rs.stats.SkippedDuplicates++
			continue
		}
		activeChunk = append(activeChunk, msg)
	}
	if len(activeChunk) == 0 {
		rs.persistCheckpoint(ctx)
		rs.mgr.publishProgress(rs.batch, rs.run, rs.stats, rs.warnings, false)
		return nil
	}

	// Stage/download attachments OUTSIDE BeginIngest() so slow network/ZIP I/O never
	// stalls concurrent Trash purge or rollback, and oversized streams are rejected
	// purely on temp spool files without ever touching BlobStore.
	var spooled []spooledAttachment
	if rs.opts.DownloadAttachments {
		var err error
		spooled, err = rs.downloadChunkAttachments(ctx, activeChunk)
		if err != nil {
			return err
		}
		defer func() {
			for _, sp := range spooled {
				if sp.isTemp && sp.localPath != "" {
					_ = os.Remove(sp.localPath)
				}
			}
		}()
	}

	// Hold BlobStore ingest lock strictly across fast local Put + DB commit so concurrent
	// GC cannot delete a freshly stored dedup blob before CommitImportChunk references it.
	unlockIngest := rs.mgr.store.BeginIngest()
	committed := false
	var attResults [][]db.ImportAttachmentInput
	defer func() {
		unlockIngest()
		if !committed {
			rs.mgr.cleanupUncommittedAttachments(ctx, attResults)
		}
	}()
	attResults, err := rs.storeSpooledAttachments(ctx, len(activeChunk), spooled)
	if err != nil {
		return err
	}

	var inputs []db.ImportItemInput
	var mirrorEntries []viewMirrorEntry
	var chunkLinkMsgs []int
	var chunkReplies []db.ReplyLinkPair
	var commitRes db.ImportCommitResult

	for attempt := 0; attempt < 2; attempt++ {
		inputs = make([]db.ImportItemInput, 0, len(activeChunk))
		mirrorEntries = mirrorEntries[:0]
		chunkLinkMsgs = chunkLinkMsgs[:0]
		chunkReplies = chunkReplies[:0]

		for i, msg := range activeChunk {
			ch, err := rs.resolveTargetChannel(ctx, msg)
			if err != nil {
				return err
			}

			var threadIDPtr *string
			if rs.opts.PreserveThreads && msg.ThreadID != "" {
				tid, err := rs.resolveTargetThread(ctx, ch.ID, msg)
				if err != nil {
					return err
				}
				threadIDPtr = &tid
			}

			itemIn := rs.buildImportItemInput(msg, ch, threadIDPtr, attResults[i])
			effectiveCh := ch
			if rs.opts.ApplyRoutingRules && len(rs.rules) > 0 {
				effectiveCh = rs.applyRoutingRules(ctx, ch, &itemIn, msg)
			}
			rs.stats.CurrentChannelName = effectiveCh.Slug
			if rs.stats.TargetChannelID == "" {
				rs.stats.TargetChannelID = effectiveCh.ID
				rs.stats.TargetChannelSlug = effectiveCh.Slug
			}

			if rs.opts.IncludeReplyContext && msg.ReplyTo != nil && strings.TrimSpace(msg.ReplyTo.MessageID) != "" {
				chunkReplies = append(chunkReplies, db.ReplyLinkPair{
					SourceExternalKey: rs.externalKeyFor(msg.ID),
					TargetExternalKey: rs.externalKeyFor(msg.ReplyTo.MessageID),
				})
			}

			if len(itemIn.Links) > 0 {
				chunkLinkMsgs = append(chunkLinkMsgs, len(inputs))
			}
			for _, a := range itemIn.Attachments {
				ts := time.Now().UTC()
				if itemIn.PreserveTimestamp && !itemIn.OriginalTimestamp.IsZero() {
					ts = itemIn.OriginalTimestamp
				}
				mirrorEntries = append(mirrorEntries, viewMirrorEntry{
					channelSlug: effectiveCh.Slug,
					storageMode: a.StorageMode,
					blobHash:    a.BlobHash,
					filename:    a.Filename,
					createdAt:   ts,
				})
			}

			inputs = append(inputs, itemIn)
		}

		// Project post-chunk stats inside the single atomic CommitImportChunk tx to avoid
		// a redundant second write tx per micro-batch.
		projectedStats := rs.stats
		projectedStats.ImportedItems += len(inputs)
		for _, group := range attResults {
			projectedStats.ImportedAtts += len(group)
			for _, att := range group {
				projectedStats.ImportedBytes += att.SizeBytes
			}
		}
		rs.syncBoundedCheckpointReplies()
		cpRaw, _ := json.Marshal(rs.cp)
		statsRaw, _ := json.Marshal(projectedStats)
		warnRaw, _ := json.Marshal(rs.warnings)

		commitRes, err = rs.mgr.db.CommitImportChunk(ctx, rs.batch.ID, rs.batch.Provider, inputs, string(cpRaw), string(statsRaw), string(warnRaw))
		if err == nil {
			committed = true
			rs.stats.ImportedAtts = projectedStats.ImportedAtts
			rs.stats.ImportedBytes = projectedStats.ImportedBytes
			break
		}
		if attempt == 0 && errors.Is(err, db.ErrNotFound) {
			clear(rs.chanCache)
			clear(rs.threadCache)
			clear(rs.catCache)
			continue
		}
		return err
	}

	rs.stats.ImportedItems += commitRes.ImportedCount
	rs.stats.SkippedDuplicates += commitRes.SkippedCount
	rs.importedItemIDs = append(rs.importedItemIDs, commitRes.ImportedIDs...)
	for k := range commitRes.ExternalToItemID {
		rs.committedKeys[k] = true
	}
	for _, idx := range chunkLinkMsgs {
		if id := commitRes.ExternalToItemID[inputs[idx].ExternalKey]; id != "" {
			rs.linkedItemIDs = append(rs.linkedItemIDs, id)
		}
	}

	// Immediately link replies whose parent is already committed; defer only cross-page replies.
	if len(chunkReplies) > 0 {
		var readyPairs []db.ReplyLinkPair
		for _, p := range chunkReplies {
			if rs.committedKeys[p.TargetExternalKey] {
				readyPairs = append(readyPairs, p)
			} else {
				rs.deferredReplies = append(rs.deferredReplies, p)
			}
		}
		if len(readyPairs) > 0 {
			if err := rs.mgr.db.LinkImportedReplies(ctx, rs.batch.ID, rs.batch.Provider, readyPairs); err != nil {
				return err
			}
		}
	}

	// Only issue an extra update if intra-chunk dedup caused projected stats to differ.
	if commitRes.SkippedCount > 0 {
		rs.persistCheckpoint(ctx)
	}

	if rs.mgr.store != nil && rs.mgr.store.ViewsEnabled() {
		for _, ve := range mirrorEntries {
			_ = rs.mgr.store.EnsureViewSymlink(ve.channelSlug, ve.storageMode, ve.blobHash, "", ve.filename, ve.createdAt)
		}
	}

	rs.mgr.publishProgress(rs.batch, rs.run, rs.stats, rs.warnings, false)
	return nil
}

const maxPersistedPendingReplies = 2000

func (rs *runState) syncBoundedCheckpointReplies() {
	if len(rs.deferredReplies) == 0 {
		rs.cp.PendingReplies = nil
		return
	}
	if len(rs.deferredReplies) <= maxPersistedPendingReplies {
		rs.cp.PendingReplies = rs.deferredReplies
		return
	}
	rs.cp.PendingReplies = rs.deferredReplies[len(rs.deferredReplies)-maxPersistedPendingReplies:]
}

func (rs *runState) flushReadyDeferredReplies(ctx context.Context) error {
	if len(rs.deferredReplies) == 0 {
		return nil
	}
	var ready, stillPending []db.ReplyLinkPair
	for _, p := range rs.deferredReplies {
		if rs.committedKeys[p.TargetExternalKey] {
			ready = append(ready, p)
		} else {
			stillPending = append(stillPending, p)
		}
	}
	if len(ready) > 0 {
		for i := 0; i < len(ready); i += replyLinkBatchSize {
			end := min(i+replyLinkBatchSize, len(ready))
			if err := rs.mgr.db.LinkImportedReplies(ctx, rs.batch.ID, rs.batch.Provider, ready[i:end]); err != nil {
				return err
			}
		}
		rs.deferredReplies = stillPending
		rs.syncBoundedCheckpointReplies()
	}
	return nil
}

func (rs *runState) persistCheckpoint(ctx context.Context) {
	rs.syncBoundedCheckpointReplies()
	cpRaw, _ := json.Marshal(rs.cp)
	statsRaw, _ := json.Marshal(rs.stats)
	warnRaw, _ := json.Marshal(rs.warnings)
	cpStr := string(cpRaw)
	statsStr := string(statsRaw)
	warnStr := string(warnRaw)
	_, _ = rs.mgr.db.UpdateImportBatch(ctx, rs.batch.ID, db.UpdateImportBatchInput{
		CheckpointJSON: &cpStr,
		StatsJSON:      &statsStr,
		WarningsJSON:   &warnStr,
	})
}

func parseCDNExHex(rawURL string, now time.Time) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	ex := strings.TrimSpace(u.Query().Get("ex"))
	if ex == "" {
		return false
	}
	sec, err := strconv.ParseInt(ex, 16, 64)
	if err != nil || sec <= 0 {
		return false
	}
	return !time.Unix(sec, 0).UTC().After(now.UTC().Add(5 * time.Minute))
}

func (rs *runState) downloadChunkAttachments(ctx context.Context, chunk []NormalizedMessage) ([]spooledAttachment, error) {
	now := time.Now().UTC()

	// Pre-download batch CDN URL refresh (50 URLs/req) for any expired/near-expiry signed URLs.
	canRefresh := rs.creds.Token != "" || rs.creds.RefreshToken != ""
	unrefreshableExpired := make(map[string]bool)
	if canRefresh {
		var expiredURLs []string
		seenURL := make(map[string]struct{})
		for i := range chunk {
			for j := range chunk[i].Attachments {
				a := chunk[i].Attachments[j]
				if a.LocalRelPath != "" || a.ZipEntryPath != "" {
					continue
				}
				rawURL := firstNonEmptyStr(a.URL, a.BaseURL)
				if rawURL == "" {
					continue
				}
				needsRefresh := a.MediaStatus == MediaStatusCDNExpired ||
					(a.ExpiresAt != nil && !a.ExpiresAt.After(now.Add(5*time.Minute))) ||
					parseCDNExHex(rawURL, now)
				if needsRefresh {
					if _, dup := seenURL[rawURL]; !dup {
						seenURL[rawURL] = struct{}{}
						expiredURLs = append(expiredURLs, rawURL)
					}
				}
			}
		}
		if len(expiredURLs) > 0 {
			refreshedAll := make(map[string]string, len(expiredURLs))
			batchSucceeded := make(map[string]bool, len(expiredURLs))
			for s := 0; s < len(expiredURLs); s += cdnRefreshBatchSize {
				e := min(s+cdnRefreshBatchSize, len(expiredURLs))
				sub := expiredURLs[s:e]
				if m, err := rs.provider.RefreshCDNURLs(ctx, rs.creds, sub); err == nil {
					for _, u := range sub {
						batchSucceeded[u] = true
					}
					for orig, fresh := range m {
						if fresh != "" && !parseCDNExHex(fresh, now) {
							refreshedAll[orig] = fresh
						}
					}
				}
			}
			for i := range chunk {
				for j := range chunk[i].Attachments {
					rawURL := firstNonEmptyStr(chunk[i].Attachments[j].URL, chunk[i].Attachments[j].BaseURL)
					if rawURL == "" {
						continue
					}
					if fresh := refreshedAll[rawURL]; fresh != "" {
						chunk[i].Attachments[j].URL = fresh
						chunk[i].Attachments[j].MediaStatus = MediaStatusCDNLive
						chunk[i].Attachments[j].ExpiresAt = nil
						chunk[i].Attachments[j].RefreshAttempted = true
					} else if batchSucceeded[rawURL] {
						chunk[i].Attachments[j].RefreshAttempted = true
						unrefreshableExpired[rawURL] = true
					}
				}
			}
		}
	}

	type dlTask struct {
		msgIdx int
		attIdx int
		msg    NormalizedMessage
		att    NormalizedAttachment
	}
	var tasks []dlTask
	for i := range chunk {
		for j := range chunk[i].Attachments {
			tasks = append(tasks, dlTask{msgIdx: i, attIdx: j, msg: chunk[i], att: chunk[i].Attachments[j]})
		}
	}
	if len(tasks) == 0 {
		return nil, nil
	}

	maxMB := rs.opts.MaxAttachmentMB
	if maxMB <= 0 {
		maxMB = defaultMaxAttachmentMB
	}
	maxBytes := int64(maxMB) << 20

	type dlOutcome struct {
		spooled  *spooledAttachment
		skipped  bool
		failed   bool
		warning  string
		fatalErr error
	}
	outcomes := make([]dlOutcome, len(tasks))

	dlCtx, dlCancel := context.WithCancel(ctx)
	defer dlCancel()

	sem := make(chan struct{}, maxConcurrentDownloads)
	var wg sync.WaitGroup
	var fatalMu sync.Mutex
	var fatalErr error

	for idx, t := range tasks {
		wg.Add(1)
		go func(i int, task dlTask) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-dlCtx.Done():
				return
			}

			if task.att.Size > 0 && task.att.Size > maxBytes {
				outcomes[i] = dlOutcome{
					skipped: true,
					warning: fmt.Sprintf("skipped attachment %q on message %s: size %d exceeds max_attachment_mb (%d MB)", task.att.Filename, task.msg.ID, task.att.Size, maxMB),
				}
				return
			}

			if err := rs.checkDiskSpace(task.att.Size); err != nil {
				fatalMu.Lock()
				if fatalErr == nil {
					fatalErr = err
				}
				fatalMu.Unlock()
				dlCancel()
				outcomes[i] = dlOutcome{fatalErr: err}
				return
			}

			rawURL := firstNonEmptyStr(task.att.URL, task.att.BaseURL)
			if task.att.LocalRelPath == "" && task.att.ZipEntryPath == "" && rawURL != "" && unrefreshableExpired[rawURL] {
				outcomes[i] = dlOutcome{
					skipped: true,
					warning: fmt.Sprintf("skipped expired attachment %q on message %s", task.att.Filename, task.msg.ID),
				}
				return
			}

			src, err := rs.provider.ResolveAttachment(dlCtx, rs.creds, task.msg, task.att)
			if err != nil {
				if errors.Is(err, ErrAttachmentExpired) {
					outcomes[i] = dlOutcome{
						skipped: true,
						warning: fmt.Sprintf("skipped expired attachment %q on message %s", task.att.Filename, task.msg.ID),
					}
					return
				}
				if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
					outcomes[i] = dlOutcome{fatalErr: err}
					return
				}
				outcomes[i] = dlOutcome{
					failed:  true,
					warning: fmt.Sprintf("failed to resolve attachment %q on message %s: %v", task.att.Filename, task.msg.ID, err),
				}
				return
			}

			sp, warn, skipped, spErr := rs.spoolDownloadSource(dlCtx, task.msgIdx, src, task.att, maxBytes)
			if spErr != nil {
				if errors.Is(spErr, ErrAttachmentExpired) {
					outcomes[i] = dlOutcome{
						skipped: true,
						warning: fmt.Sprintf("skipped expired attachment %q on message %s", task.att.Filename, task.msg.ID),
					}
					return
				}
				if errors.Is(spErr, ErrDiskSpaceLow) || errors.Is(spErr, context.Canceled) || errors.Is(spErr, context.DeadlineExceeded) {
					fatalMu.Lock()
					if fatalErr == nil {
						fatalErr = spErr
					}
					fatalMu.Unlock()
					dlCancel()
					outcomes[i] = dlOutcome{fatalErr: spErr}
					return
				}
				outcomes[i] = dlOutcome{
					failed:  true,
					warning: fmt.Sprintf("failed to download attachment %q on message %s: %v", task.att.Filename, task.msg.ID, spErr),
				}
				return
			}
			if skipped {
				outcomes[i] = dlOutcome{skipped: true, warning: warn}
				return
			}
			outcomes[i] = dlOutcome{spooled: sp}
		}(idx, t)
	}
	wg.Wait()

	cleanupSpooled := func() {
		for _, o := range outcomes {
			if o.spooled != nil && o.spooled.isTemp && o.spooled.localPath != "" {
				_ = os.Remove(o.spooled.localPath)
			}
		}
	}
	if fatalErr != nil {
		cleanupSpooled()
		return nil, fatalErr
	}
	if ctx.Err() != nil {
		cleanupSpooled()
		return nil, ctx.Err()
	}

	out := make([]spooledAttachment, 0, len(tasks))
	for _, o := range outcomes {
		if o.warning != "" {
			rs.addWarning(o.warning)
		}
		if o.skipped {
			rs.stats.SkippedAtts++
			continue
		}
		if o.failed {
			rs.stats.FailedAtts++
			continue
		}
		if o.spooled != nil {
			out = append(out, *o.spooled)
		}
	}
	return out, nil
}

func (rs *runState) spoolDownloadSource(ctx context.Context, msgIdx int, src DownloadSource, att NormalizedAttachment, maxBytes int64) (*spooledAttachment, string, bool, error) {
	filename := firstNonEmptyStr(att.Filename, src.Filename, "attachment")
	contentType := firstNonEmptyStr(att.ContentType, src.ContentType)

	// Confined local archive files are verified via os.OpenRoot + real-path confinement
	// and ingested directly with PutFromFile (CoW-eligible) inside BeginIngest().
	if src.Kind == "local" && src.RootDir != "" && src.LocalRelPath != "" {
		if safePath, size, ok := verifiedConfinedFilePath(src.RootDir, src.LocalRelPath, maxBytes); ok {
			if err := rs.checkDiskSpace(size); err != nil {
				return nil, "", false, err
			}
			return &spooledAttachment{
				msgIdx:      msgIdx,
				att:         att,
				filename:    filename,
				contentType: contentType,
				localPath:   safePath,
				isTemp:      false,
				size:        size,
			}, "", false, nil
		}
	}

	if src.Open == nil {
		return nil, "", false, errors.New("download source cannot be opened")
	}
	rc, declaredSize, sniffedCT, err := src.Open(ctx)
	if err != nil {
		return nil, "", false, err
	}
	defer rc.Close()

	if declaredSize > 0 && declaredSize > maxBytes {
		return nil, fmt.Sprintf("skipped attachment %q: size %d exceeds limit %d", filename, declaredSize, maxBytes), true, nil
	}
	if err := rs.checkDiskSpace(declaredSize); err != nil {
		return nil, "", false, err
	}
	if sniffedCT != "" && (contentType == "" || contentType == "application/octet-stream") {
		contentType = sniffedCT
	}

	tempDir := rs.mgr.store.TempDir
	if tempDir == "" {
		tempDir = ImportTempDir(rs.mgr.dataDir)
	}
	if err := os.MkdirAll(tempDir, 0o700); err != nil {
		return nil, "", false, err
	}
	tmp, err := os.CreateTemp(tempDir, "imp-att-*")
	if err != nil {
		return nil, "", false, err
	}
	tmpPath := tmp.Name()
	_ = tmp.Chmod(0o600)

	// Cap stream at maxBytes+1 into a temp file BEFORE ever touching BlobStore so oversized
	// streams or zip bombs are discarded cleanly without risking Store.Delete on live blobs.
	n, copyErr := io.Copy(tmp, io.LimitReader(rc, maxBytes+1))
	closeErr := tmp.Close()
	if copyErr != nil {
		_ = os.Remove(tmpPath)
		return nil, "", false, copyErr
	}
	if closeErr != nil {
		_ = os.Remove(tmpPath)
		return nil, "", false, closeErr
	}
	if n > maxBytes {
		_ = os.Remove(tmpPath)
		return nil, fmt.Sprintf("skipped attachment %q: stream exceeded limit %d bytes", filename, maxBytes), true, nil
	}
	if err := rs.checkDiskSpace(n); err != nil {
		_ = os.Remove(tmpPath)
		return nil, "", false, err
	}
	return &spooledAttachment{
		msgIdx:      msgIdx,
		att:         att,
		filename:    filename,
		contentType: contentType,
		localPath:   tmpPath,
		isTemp:      true,
		size:        n,
	}, "", false, nil
}

func (rs *runState) storeSpooledAttachments(ctx context.Context, chunkLen int, spooled []spooledAttachment) ([][]db.ImportAttachmentInput, error) {
	out := make([][]db.ImportAttachmentInput, chunkLen)
	for i := range spooled {
		sp := &spooled[i]
		if err := rs.checkDiskSpace(sp.size); err != nil {
			return out, err
		}

		var blobHash string
		var writtenSize int64
		storageMode := "managed"

		if !sp.isTemp {
			h, sz, mode, err := rs.mgr.store.Store.PutFromFile(ctx, sp.localPath, rs.mgr.store.EnableCoWClone)
			if err != nil {
				rs.addWarning(fmt.Sprintf("failed to store local attachment %q: %v", sp.filename, err))
				rs.stats.FailedAtts++
				continue
			}
			blobHash = h
			writtenSize = sz
			if mode != "" {
				storageMode = mode
			}
		} else {
			f, err := os.Open(sp.localPath)
			if err != nil {
				rs.addWarning(fmt.Sprintf("failed to open spooled attachment %q: %v", sp.filename, err))
				rs.stats.FailedAtts++
				continue
			}
			h, sz, putErr := rs.mgr.store.Store.Put(ctx, f)
			_ = f.Close()
			_ = os.Remove(sp.localPath)
			sp.localPath = ""
			if putErr != nil {
				rs.addWarning(fmt.Sprintf("failed to store attachment %q: %v", sp.filename, putErr))
				rs.stats.FailedAtts++
				continue
			}
			blobHash = h
			writtenSize = sz
		}

		kind, normMime := storage.ClassifyAttachment(sp.filename, sp.contentType)
		var widthPtr, heightPtr *int
		if sp.att.Width > 0 {
			w := sp.att.Width
			widthPtr = &w
		}
		if sp.att.Height > 0 {
			h := sp.att.Height
			heightPtr = &h
		}
		var durationPtr *int64
		if sp.att.DurationMs > 0 {
			d := sp.att.DurationMs
			durationPtr = &d
		}
		var waveform []float32
		if len(sp.att.Waveform) > 0 {
			waveform = slices.Clone(sp.att.Waveform)
		}
		meta := map[string]any{}
		if sp.att.ID != "" {
			meta["discord_attachment_id"] = sp.att.ID
		}
		if sp.att.Description != "" {
			meta["alt_text"] = sp.att.Description
		}
		out[sp.msgIdx] = append(out[sp.msgIdx], db.ImportAttachmentInput{
			Kind:           kind,
			StorageMode:    storageMode,
			StorageBackend: rs.mgr.store.Store.BackendName(),
			BlobHash:       blobHash,
			Filename:       sp.filename,
			MimeType:       normMime,
			SizeBytes:      writtenSize,
			Width:          widthPtr,
			Height:         heightPtr,
			DurationMs:     durationPtr,
			Waveform:       waveform,
			ExtractedText:  strings.TrimSpace(sp.att.Description),
			Metadata:       meta,
		})
	}
	return out, nil
}

func verifiedConfinedFilePath(rootDir, relPath string, maxBytes int64) (string, int64, bool) {
	root, err := os.OpenRoot(rootDir)
	if err != nil {
		return "", 0, false
	}
	defer root.Close()
	info, err := root.Stat(relPath)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxBytes {
		return "", 0, false
	}
	absRoot, err := filepath.EvalSymlinks(rootDir)
	if err != nil {
		return "", 0, false
	}
	candidate := filepath.Join(rootDir, filepath.FromSlash(relPath))
	realCandidate, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		return "", 0, false
	}
	relCheck, err := filepath.Rel(absRoot, realCandidate)
	if err != nil || relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(os.PathSeparator)) || filepath.IsAbs(relCheck) {
		return "", 0, false
	}
	return realCandidate, info.Size(), true
}

func (rs *runState) resolveTargetChannel(ctx context.Context, msg NormalizedMessage) (*model.Channel, error) {
	// Thread messages belong to their parent channel in wzyrm.
	sourceChanID := msg.ChannelID
	if msg.ThreadID != "" && msg.ParentChannelID != "" {
		sourceChanID = msg.ParentChannelID
	}
	if ch, ok := rs.chanCache[sourceChanID]; ok {
		return ch, nil
	}

	if rs.mapping.Strategy == "single" {
		reuseRef := firstNonEmptyStr(rs.mapping.TargetChannelID, rs.mapping.TargetChannelSlug)
		if reuseRef != "" {
			ch, created, err := rs.mgr.db.EnsureImportedChannel(ctx, db.EnsureChannelInput{
				BatchID:         rs.batch.ID,
				Provider:        rs.batch.Provider,
				ExternalKey:     "single:" + sourceChanID,
				Name:            reuseRef,
				ReuseExistingID: reuseRef,
			})
			if err != nil {
				return nil, err
			}
			if created {
				rs.stats.CreatedChannels++
			}
			rs.chanCache[sourceChanID] = ch
			return ch, nil
		}
	}

	if rs.mapping.Strategy == "custom" {
		if ov, ok := rs.mapping.ChannelOverrides[sourceChanID]; ok {
			if !ov.CreateNew {
				if reuseRef := firstNonEmptyStr(ov.TargetChannelID, ov.TargetChannelSlug); reuseRef != "" {
					ch, created, err := rs.mgr.db.EnsureImportedChannel(ctx, db.EnsureChannelInput{
						BatchID:         rs.batch.ID,
						Provider:        rs.batch.Provider,
						ExternalKey:     "custom:" + sourceChanID,
						Name:            firstNonEmptyStr(ov.TargetChannelName, ov.SourceName, reuseRef),
						ReuseExistingID: reuseRef,
					})
					if err == nil {
						if created {
							rs.stats.CreatedChannels++
						}
						rs.chanCache[sourceChanID] = ch
						return ch, nil
					}
				}
			}
			catID, err := rs.ensureCategoryForOverride(ctx, ov.TargetCategoryID, ov.TargetCategoryName)
			if err != nil {
				return nil, err
			}
			name := firstNonEmptyStr(ov.TargetChannelName, ov.SourceName, rs.channelNameFor(sourceChanID, msg))
			slug := firstNonEmptyStr(ov.TargetChannelSlug, name)
			extKey := "custom:" + sourceChanID
			if ov.CreateNew {
				extKey = "custom:" + rs.batch.ID + ":" + sourceChanID
			}
			ch, created, err := rs.mgr.db.EnsureImportedChannel(ctx, db.EnsureChannelInput{
				BatchID:       rs.batch.ID,
				Provider:      rs.batch.Provider,
				ExternalKey:   extKey,
				Name:          name,
				PreferredSlug: slug,
				CategoryID:    catID,
				ReuseBySlug:   !ov.CreateNew,
			})
			if err != nil {
				return nil, err
			}
			if created {
				rs.stats.CreatedChannels++
			}
			rs.chanCache[sourceChanID] = ch
			return ch, nil
		}
	}

	// Default mirror strategy.
	catID, err := rs.resolveMirrorCategory(ctx, sourceChanID, msg)
	if err != nil {
		return nil, err
	}
	chName := rs.channelNameFor(sourceChanID, msg)
	ch, created, err := rs.mgr.db.EnsureImportedChannel(ctx, db.EnsureChannelInput{
		BatchID:       rs.batch.ID,
		Provider:      rs.batch.Provider,
		ExternalKey:   sourceChanID,
		Name:          chName,
		PreferredSlug: chName,
		CategoryID:    catID,
		ReuseBySlug:   true,
	})
	if err != nil {
		return nil, err
	}
	if created {
		rs.stats.CreatedChannels++
	}
	rs.chanCache[sourceChanID] = ch
	return ch, nil
}

func (rs *runState) channelNameFor(sourceChanID string, msg NormalizedMessage) string {
	if ch, ok := rs.src.Channels[sourceChanID]; ok && strings.TrimSpace(ch.Name) != "" {
		return ch.Name
	}
	if dm, ok := rs.src.DMs[sourceChanID]; ok && strings.TrimSpace(dm.Name) != "" {
		return dm.Name
	}
	if strings.TrimSpace(msg.ChannelName) != "" {
		return msg.ChannelName
	}
	return "discord-" + sourceChanID
}

func (rs *runState) ensureCategoryForOverride(ctx context.Context, catID, catName string) (*string, error) {
	catID = strings.TrimSpace(catID)
	catName = strings.TrimSpace(catName)
	if catID != "" {
		return &catID, nil
	}
	if catName == "" {
		return nil, nil
	}
	key := "name:" + strings.ToLower(catName)
	if cached, ok := rs.catCache[key]; ok {
		return &cached, nil
	}
	cat, created, err := rs.mgr.db.EnsureImportedCategory(ctx, db.EnsureCategoryInput{
		BatchID:     rs.batch.ID,
		Provider:    rs.batch.Provider,
		ExternalKey: key,
		Name:        catName,
		ReuseByName: true,
	})
	if err != nil {
		return nil, err
	}
	if created {
		rs.stats.CreatedCategories++
	}
	rs.catCache[key] = cat.ID
	return &cat.ID, nil
}

func (rs *runState) resolveMirrorCategory(ctx context.Context, sourceChanID string, msg NormalizedMessage) (*string, error) {
	if cid := strings.TrimSpace(rs.mapping.TargetCategoryID); cid != "" {
		return &cid, nil
	}

	_, isDM := rs.src.DMs[sourceChanID]
	if isDM || msg.GuildID == "" {
		dmCatName := firstNonEmptyStr(rs.mapping.DMCategoryName, "Discord DMs")
		return rs.ensureCategoryForOverride(ctx, "", dmCatName)
	}

	if chInfo, ok := rs.src.Channels[sourceChanID]; ok && chInfo.CategoryID != "" {
		if ovID, hasOv := rs.mapping.CategoryOverrides[chInfo.CategoryID]; hasOv && strings.TrimSpace(ovID) != "" {
			v := strings.TrimSpace(ovID)
			return &v, nil
		}
		if cached, ok := rs.catCache[chInfo.CategoryID]; ok {
			return &cached, nil
		}
		if catInfo, ok := rs.src.Categories[chInfo.CategoryID]; ok && strings.TrimSpace(catInfo.Name) != "" {
			pos := catInfo.Position
			cat, created, err := rs.mgr.db.EnsureImportedCategory(ctx, db.EnsureCategoryInput{
				BatchID:     rs.batch.ID,
				Provider:    rs.batch.Provider,
				ExternalKey: chInfo.CategoryID,
				Name:        catInfo.Name,
				Position:    &pos,
				ReuseByName: true,
			})
			if err != nil {
				return nil, err
			}
			if created {
				rs.stats.CreatedCategories++
			}
			rs.catCache[chInfo.CategoryID] = cat.ID
			return &cat.ID, nil
		}
	}

	if name := strings.TrimSpace(rs.mapping.TargetCategoryName); name != "" {
		return rs.ensureCategoryForOverride(ctx, "", name)
	}
	return nil, nil
}

func (rs *runState) resolveTargetThread(ctx context.Context, channelID string, msg NormalizedMessage) (string, error) {
	if tid, ok := rs.threadCache[msg.ThreadID]; ok {
		return tid, nil
	}
	// In Discord, a thread's ID equals its starter message's ID. Look up if starter item is already imported.
	var parentItemID *string
	if found, err := rs.mgr.db.LookupImportedItemIDs(ctx, rs.batch.Provider, []string{rs.externalKeyFor(msg.ThreadID)}); err == nil {
		if pid := found[rs.externalKeyFor(msg.ThreadID)]; pid != "" {
			parentItemID = &pid
		}
	}

	title := strings.TrimSpace(msg.ThreadName)
	archived := false
	createdAt := msg.Timestamp
	if ti, ok := rs.src.Threads[msg.ThreadID]; ok {
		if title == "" {
			title = strings.TrimSpace(ti.Name)
		}
		archived = ti.Archived
		if ti.CreatedAt != "" {
			if t, err := time.Parse(time.RFC3339, ti.CreatedAt); err == nil {
				createdAt = t
			}
		}
	}
	if title == "" {
		title = "Thread " + msg.ThreadID
	}

	th, created, err := rs.mgr.db.EnsureImportedThread(ctx, db.EnsureThreadInput{
		BatchID:      rs.batch.ID,
		Provider:     rs.batch.Provider,
		ExternalKey:  msg.ThreadID,
		ChannelID:    channelID,
		ParentItemID: parentItemID,
		Title:        title,
		Archived:     archived,
		CreatedAt:    createdAt,
	})
	if err != nil {
		return "", err
	}
	if created {
		rs.stats.CreatedThreads++
	}
	rs.threadCache[msg.ThreadID] = th.ID
	return th.ID, nil
}

func (rs *runState) buildImportItemInput(msg NormalizedMessage, ch *model.Channel, threadID *string, atts []db.ImportAttachmentInput) db.ImportItemInput {
	authorKind := "user"
	authorName := ""
	if rs.opts.IncludeAuthorNames {
		authorName = msg.Author.BestName()
		if msg.Author.Bot || msg.Author.Webhook {
			authorKind = "webhook"
		}
	}

	importMeta := map[string]any{
		"provider":        rs.batch.Provider,
		"batch_id":        rs.batch.ID,
		"channel_id":      msg.ChannelID,
		"message_id":      msg.ID,
		"author_id":       msg.Author.ID,
		"author_username": msg.Author.Username,
		"author_is_bot":   msg.Author.Bot || msg.Author.Webhook,
	}
	if msg.GuildID != "" {
		importMeta["guild_id"] = msg.GuildID
		if gName := rs.src.GuildNames[msg.GuildID]; gName != "" {
			importMeta["guild_name"] = gName
		}
	}
	if msg.ChannelName != "" {
		importMeta["channel_name"] = msg.ChannelName
	}
	if msg.ThreadID != "" {
		importMeta["thread_id"] = msg.ThreadID
		if msg.ThreadName != "" {
			importMeta["thread_name"] = msg.ThreadName
		}
	}
	if msg.Forwarded {
		importMeta["forwarded"] = true
	}
	if (msg.Flags & (1 << 13)) != 0 {
		importMeta["voice_message"] = true
	}
	if isSafeHTTPURL(msg.JumpURL) {
		safeJump := strings.TrimSpace(msg.JumpURL)
		importMeta["jump_url"] = safeJump
		importMeta["original_url"] = safeJump
	}
	if rs.opts.IncludeReplyContext && msg.ReplyTo != nil {
		importMeta["reply_to"] = map[string]any{
			"message_id":  msg.ReplyTo.MessageID,
			"author_name": msg.ReplyTo.AuthorName,
			"excerpt":     msg.ReplyTo.Excerpt,
		}
	}
	if len(msg.Reactions) > 0 {
		reacts := make([]map[string]any, 0, len(msg.Reactions))
		for _, r := range msg.Reactions {
			reacts = append(reacts, map[string]any{
				"emoji": r.Emoji,
				"name":  r.Emoji,
				"count": r.Count,
			})
		}
		importMeta["reactions"] = reacts
	}

	body := msg.Content
	var extractedParts []string

	links := make([]db.ImportLinkInput, 0, len(msg.Embeds)+len(msg.Links))
	seenURL := make(map[string]struct{})
	var richEmbedsMeta []map[string]any
	for _, emb := range msg.Embeds {
		rawURL := strings.TrimSpace(emb.URL)
		if isSafeHTTPURL(rawURL) {
			if _, dup := seenURL[rawURL]; !dup {
				seenURL[rawURL] = struct{}{}
				links = append(links, db.ImportLinkInput{
					URL:         rawURL,
					Domain:      firstNonEmptyStr(emb.Domain, ExtractDomain(rawURL)),
					Title:       emb.Title,
					Description: emb.Description,
				})
			}
			if len(emb.Fields) > 0 || emb.Footer != "" {
				collectEmbedSearchText(emb, &extractedParts)
			}
			continue
		}
		md := formatRichEmbedMarkdown(emb)
		if md != "" {
			if strings.TrimSpace(body) != "" {
				body += "\n\n" + md
			} else {
				body = md
			}
		}
		collectEmbedSearchText(emb, &extractedParts)
		if emMeta := buildSanitizedEmbedMeta(emb); len(emMeta) > 0 {
			richEmbedsMeta = append(richEmbedsMeta, emMeta)
		}
	}
	if len(richEmbedsMeta) > 0 {
		importMeta["embeds"] = richEmbedsMeta
	}
	for _, rawURL := range msg.Links {
		rawURL = strings.TrimSpace(rawURL)
		if !isSafeHTTPURL(rawURL) {
			continue
		}
		if _, dup := seenURL[rawURL]; dup {
			continue
		}
		seenURL[rawURL] = struct{}{}
		links = append(links, db.ImportLinkInput{
			URL:    rawURL,
			Domain: ExtractDomain(rawURL),
		})
	}

	if msg.Poll != nil {
		importMeta["poll"] = msg.Poll
		if q := strings.TrimSpace(msg.Poll.Question); q != "" {
			extractedParts = append(extractedParts, q)
		}
		for _, a := range msg.Poll.Answers {
			if t := strings.TrimSpace(a.Text); t != "" {
				extractedParts = append(extractedParts, t)
			}
		}
		pollMD := formatPollMarkdown(msg.Poll)
		if pollMD != "" {
			q := strings.TrimSpace(msg.Poll.Question)
			if q == "" || !strings.Contains(body, q) {
				if strings.TrimSpace(body) != "" {
					body += "\n\n" + pollMD
				} else {
					body = pollMD
				}
			}
		}
	}

	var tags []string
	if rs.opts.BatchTag != "" {
		tags = append(tags, rs.opts.BatchTag)
	}

	if len(msg.Stickers) > 0 {
		stickers := make([]map[string]any, 0, len(msg.Stickers))
		for _, st := range msg.Stickers {
			if st.Name != "" {
				extractedParts = append(extractedParts, st.Name)
			}
			entry := map[string]any{
				"id":   st.ID,
				"name": st.Name,
			}
			if st.FormatType != 0 {
				entry["format_type"] = st.FormatType
			}
			if isSafeHTTPURL(st.URL) {
				entry["url"] = strings.TrimSpace(st.URL)
			}
			stickers = append(stickers, entry)
		}
		importMeta["stickers"] = stickers
	}

	var pinnedAt *time.Time
	if msg.Pinned && !msg.Timestamp.IsZero() {
		t := msg.Timestamp
		pinnedAt = &t
	}

	return db.ImportItemInput{
		ExternalKey:       rs.externalKeyFor(msg.ID),
		ChannelID:         ch.ID,
		ThreadID:          threadID,
		AuthorKind:        authorKind,
		AuthorName:        authorName,
		Body:              body,
		ExtractedText:     strings.Join(extractedParts, " "),
		Pinned:            msg.Pinned,
		PinnedAt:          pinnedAt,
		Metadata:          map[string]any{"import": importMeta},
		Tags:              tags,
		Attachments:       atts,
		Links:             links,
		OriginalTimestamp: msg.Timestamp,
		TieBits:           msg.SnowflakeLow22,
		PreserveTimestamp: rs.opts.PreserveTimestamps,
		EditedAt:          msg.EditedAt,
	}
}

func collectEmbedSearchText(emb NormalizedEmbed, out *[]string) {
	for _, s := range []string{emb.AuthorName, emb.Provider, emb.Title, emb.Description, emb.Footer} {
		if t := strings.TrimSpace(s); t != "" {
			*out = append(*out, t)
		}
	}
	for _, f := range emb.Fields {
		if n := strings.TrimSpace(f.Name); n != "" {
			*out = append(*out, n)
		}
		if v := strings.TrimSpace(f.Value); v != "" {
			*out = append(*out, v)
		}
	}
}

func buildSanitizedEmbedMeta(emb NormalizedEmbed) map[string]any {
	m := map[string]any{}
	if emb.Type != "" {
		m["type"] = emb.Type
	}
	if emb.AuthorName != "" {
		m["author_name"] = emb.AuthorName
	}
	if emb.Provider != "" {
		m["provider"] = emb.Provider
	}
	if emb.Title != "" {
		m["title"] = emb.Title
	}
	if emb.Description != "" {
		m["description"] = emb.Description
	}
	if len(emb.Fields) > 0 {
		m["fields"] = emb.Fields
	}
	if emb.Footer != "" {
		m["footer"] = emb.Footer
	}
	if isSafeHTTPURL(emb.ImageURL) {
		m["image_url"] = strings.TrimSpace(emb.ImageURL)
	}
	if isSafeHTTPURL(emb.ThumbURL) {
		m["thumb_url"] = strings.TrimSpace(emb.ThumbURL)
	}
	return m
}

func formatRichEmbedMarkdown(emb NormalizedEmbed) string {
	var lines []string
	header := strings.TrimSpace(emb.Title)
	author := strings.TrimSpace(firstNonEmptyStr(emb.AuthorName, emb.Provider))
	switch {
	case author != "" && header != "" && !strings.EqualFold(author, header):
		lines = append(lines, "**"+author+": "+header+"**")
	case header != "":
		lines = append(lines, "**"+header+"**")
	case author != "":
		lines = append(lines, "**"+author+"**")
	}
	if desc := strings.TrimSpace(emb.Description); desc != "" {
		lines = append(lines, desc)
	}
	for _, f := range emb.Fields {
		n := strings.TrimSpace(f.Name)
		v := strings.TrimSpace(f.Value)
		switch {
		case n != "" && v != "":
			lines = append(lines, "- **"+n+":** "+v)
		case n != "":
			lines = append(lines, "- **"+n+"**")
		case v != "":
			lines = append(lines, "- "+v)
		}
	}
	if isSafeHTTPURL(emb.ImageURL) {
		lines = append(lines, strings.TrimSpace(emb.ImageURL))
	}
	if footer := strings.TrimSpace(emb.Footer); footer != "" {
		lines = append(lines, "_"+footer+"_")
	}
	return strings.Join(lines, "\n")
}

func formatPollMarkdown(p *NormalizedPoll) string {
	if p == nil {
		return ""
	}
	var lines []string
	if q := strings.TrimSpace(p.Question); q != "" {
		lines = append(lines, "**Poll:** "+q)
	} else {
		lines = append(lines, "**Poll**")
	}
	showVotes := p.Finalized || p.TotalVotes > 0
	for _, a := range p.Answers {
		if a.Votes > 0 {
			showVotes = true
			break
		}
	}
	for _, a := range p.Answers {
		label := strings.TrimSpace(a.Text)
		if a.Emoji != "" {
			if label != "" {
				label = a.Emoji + " " + label
			} else {
				label = a.Emoji
			}
		}
		if label == "" {
			continue
		}
		if showVotes {
			unit := "votes"
			if a.Votes == 1 {
				unit = "vote"
			}
			lines = append(lines, fmt.Sprintf("- %s (%d %s)", label, a.Votes, unit))
		} else {
			lines = append(lines, "- "+label)
		}
	}
	if p.Finalized {
		lines = append(lines, "_Poll closed_")
	}
	return strings.Join(lines, "\n")
}

func (rs *runState) applyRoutingRules(ctx context.Context, ch *model.Channel, in *db.ImportItemInput, msg NormalizedMessage) *model.Channel {
	domains := make([]string, 0, len(in.Links))
	for _, l := range in.Links {
		if d := NormalizeDomain(firstNonEmptyStr(l.Domain, l.URL)); d != "" {
			domains = append(domains, d)
		}
	}
	kinds := make(map[string]bool)
	exts := make(map[string]bool)
	filenames := make([]string, 0, len(in.Attachments))
	for _, a := range in.Attachments {
		if a.Kind != "" {
			kinds[strings.ToLower(a.Kind)] = true
		}
		if ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(a.Filename)), "."); ext != "" {
			exts[ext] = true
		}
		if a.Filename != "" {
			filenames = append(filenames, strings.ToLower(a.Filename))
		}
	}
	if len(domains) > 0 {
		kinds["link"] = true
	}
	if strings.TrimSpace(in.Body) != "" && len(in.Attachments) == 0 {
		kinds["note"] = true
	}
	lowerBody := strings.ToLower(in.Body)
	lowerSlug := strings.ToLower(ch.Slug)

	var targetSlug string
	for _, rule := range rs.rules {
		if !importRuleMatches(rule, lowerSlug, domains, kinds, exts, lowerBody, filenames) {
			continue
		}
		if targetSlug == "" {
			if slug := strings.TrimPrefix(strings.TrimSpace(rule.ActionChannelSlug), "#"); slug != "" {
				targetSlug = slug
			}
		}
		for _, t := range rule.ActionAddTags {
			if t != "" && !slices.Contains(in.Tags, t) {
				in.Tags = append(in.Tags, t)
			}
		}
	}
	effectiveCh := ch
	if targetSlug != "" && !strings.EqualFold(targetSlug, ch.Slug) {
		if targetCh, err := rs.mgr.db.GetChannel(ctx, targetSlug); err == nil && targetCh != nil {
			in.ChannelID = targetCh.ID
			// Thread belongs to original channel; detach if rerouted to a different channel.
			in.ThreadID = nil
			effectiveCh = targetCh
		}
	}
	_ = msg
	return effectiveCh
}

func splitRuleCSV(s string) []string {
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func normalizeRuleKindAlias(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "img", "images", "pic", "photo", "photos":
		return "image"
	case "vid", "videos":
		return "video"
	case "sound", "music", "wav", "mp3":
		return "audio"
	case "links", "url", "urls":
		return "link"
	case "doc", "docs", "pdf":
		return "document"
	case "files":
		return "file"
	case "notes", "text":
		return "note"
	case "tab_dump", "tabdump", "tab-dump", "dump", "dumps", "tab_dumps":
		return "tab_dump"
	default:
		return strings.ToLower(strings.TrimSpace(s))
	}
}

func importRuleMatches(r model.RoutingRule, srcSlug string, domains []string, kinds, exts map[string]bool, lowerBody string, lowerFilenames []string) bool {
	if r.MatchChannel == "" && r.MatchDomain == "" && r.MatchKind == "" && r.MatchExt == "" && r.MatchContains == "" {
		return false
	}
	if r.MatchChannel != "" {
		matched := false
		for _, p := range splitRuleCSV(r.MatchChannel) {
			if strings.EqualFold(strings.TrimPrefix(p, "#"), srcSlug) {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	if r.MatchDomain != "" {
		matched := false
		for _, wantRaw := range splitRuleCSV(r.MatchDomain) {
			want := NormalizeDomain(wantRaw)
			if want == "" {
				continue
			}
			for _, d := range domains {
				if DomainMatches(d, want) {
					matched = true
					break
				}
			}
			if matched {
				break
			}
		}
		if !matched {
			return false
		}
	}
	if r.MatchKind != "" {
		matched := false
		for _, want := range splitRuleCSV(r.MatchKind) {
			if kinds[normalizeRuleKindAlias(want)] {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	if r.MatchExt != "" {
		matched := false
		for _, want := range splitRuleCSV(r.MatchExt) {
			w := strings.TrimPrefix(strings.ToLower(want), ".")
			if w != "" && exts[w] {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	if r.MatchContains != "" {
		needle := strings.ToLower(strings.TrimSpace(r.MatchContains))
		matched := strings.Contains(lowerBody, needle)
		if !matched {
			for _, fn := range lowerFilenames {
				if strings.Contains(fn, needle) {
					matched = true
					break
				}
			}
		}
		if !matched {
			return false
		}
	}
	return true
}

func (rs *runState) finalize(runErr error, releaseSessions func(wipe bool)) {
	finCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	rs.run.mu.Lock()
	pausedReq := rs.run.pauseRequested
	cancelledReq := rs.run.cancelRequested
	rs.run.mu.Unlock()

	var finalStatus string
	var errMsg string

	switch {
	case runErr == nil:
		if rs.stats.FailedAtts > 0 || rs.stats.SkippedAtts > 0 {
			finalStatus = "partial"
		} else {
			finalStatus = "completed"
		}
		rs.stats.Phase = finalStatus
	case cancelledReq:
		finalStatus = "cancelled"
		rs.stats.Phase = "cancelled"
	case pausedReq || rs.mgr.rootCtx.Err() != nil:
		finalStatus = "paused"
		rs.stats.Phase = "paused"
		if rs.mgr.rootCtx.Err() != nil && !pausedReq {
			errMsg = "Paused after hub restart — resume to continue"
		}
	case errors.Is(runErr, ErrDiskSpaceLow):
		finalStatus = "paused"
		rs.stats.Phase = "paused"
		errMsg = "Paused: low disk space (< 512 MiB free)"
		rs.addWarning(errMsg)
	case errors.Is(runErr, ErrAuthFailed):
		finalStatus = "paused"
		rs.stats.Phase = "paused"
		errMsg = "Paused: Discord authentication expired or rejected — re-authenticate to resume"
	default:
		finalStatus = "failed"
		rs.stats.Phase = "failed"
		errMsg = runErr.Error()
	}

	rs.stats.RateLimitUntil = nil
	rs.stats.RateLimitReason = ""

	runXDLPass := false
	if (finalStatus == "completed" || finalStatus == "partial") && rs.opts.DownloadLinkedMedia && len(rs.linkedItemIDs) > 0 {
		switch {
		case rs.mgr.xdl == nil:
			rs.addWarning("Linked media download skipped: media downloader worker is unavailable")
		case !rs.mgr.xdl.IsEnabled(finCtx):
			rs.addWarning("Linked media download skipped: enable Auto-Download Media in Settings -> Media")
		default:
			runXDLPass = true
			if !rs.mgr.xdl.HasYtdlp() {
				rs.addWarning("Linked media download may skip video links: yt-dlp is not installed")
			}
		}
	}

	cpRaw, _ := json.Marshal(rs.cp)
	statsRaw, _ := json.Marshal(rs.stats)
	warnRaw, _ := json.Marshal(rs.warnings)
	cpStr := string(cpRaw)
	statsStr := string(statsRaw)
	warnStr := string(warnRaw)

	upd := db.UpdateImportBatchInput{
		Status:         &finalStatus,
		CheckpointJSON: &cpStr,
		StatsJSON:      &statsStr,
		WarningsJSON:   &warnStr,
		ErrorMessage:   &errMsg,
	}
	if finalStatus == "completed" || finalStatus == "partial" {
		now := time.Now().UTC()
		upd.CompletedAt = &now
	}

	// Clean up ephemeral staging/archive files and wipe RAM session tokens BEFORE
	// exposing terminal status in SQLite so observers never race cleanup.
	authFailed := errors.Is(runErr, ErrAuthFailed)
	if finalStatus == "completed" || finalStatus == "partial" {
		rs.mgr.closeAndRemoveStaging(rs.batch.ID)
		if rs.src.ArchiveID != "" {
			rs.mgr.deleteArchiveIfUnreferenced(finCtx, rs.src.ArchiveID, rs.batch.ID)
		}
		if releaseSessions != nil {
			releaseSessions(true)
		}
	} else if finalStatus == "cancelled" {
		rs.mgr.closeAndRemoveStaging(rs.batch.ID)
		if rs.src.ArchiveID != "" {
			rs.mgr.deleteArchiveIfUnreferenced(finCtx, rs.src.ArchiveID, rs.batch.ID)
		}
		if releaseSessions != nil {
			releaseSessions(false)
		}
	} else {
		// Close SQLite staging handle without deleting the .db file so resume can reopen cleanly.
		rs.mgr.closeStaging(rs.batch.ID)
		if authFailed {
			rs.mgr.unbindSession(rs.batch.ID)
			if releaseSessions != nil {
				releaseSessions(true)
			}
		} else if releaseSessions != nil {
			releaseSessions(false)
		}
	}

	rs.syncBoundedCheckpointReplies()
	cpRaw, _ = json.Marshal(rs.cp)
	cpStr = string(cpRaw)
	upd.CheckpointJSON = &cpStr

	updated, err := rs.mgr.db.UpdateImportBatch(finCtx, rs.batch.ID, upd)
	if err != nil {
		return
	}

	// Remove active run entry before exposing terminal status to callers so an
	// immediate rollback, resume, or delete never races goroutine teardown.
	rs.mgr.mu.Lock()
	delete(rs.mgr.runs, rs.batch.ID)
	rs.mgr.mu.Unlock()

	rs.run.mu.Lock()
	rs.run.liveStatus = finalStatus
	rs.run.livePhase = rs.stats.Phase
	rs.run.rateLimitUntil = nil
	rs.run.rateLimitReason = ""
	rs.run.mu.Unlock()

	if finalStatus == "completed" || finalStatus == "partial" {
		view := rs.mgr.buildBatchView(updated, nil)
		if ev, evErr := rs.mgr.db.AppendEvent(finCtx, "import.batch_committed", "import:"+rs.batch.Provider, view); evErr == nil && rs.mgr.bus != nil {
			rs.mgr.bus.Publish(ev)
		}

		// Paced post-commit media processing (never floods the 256-slot processor queue).
		if rs.stats.ImportedAtts > 0 && rs.mgr.media != nil {
			rs.mgr.media.RegeneratePreviews()
			rs.mgr.media.BackfillMedia()
		}

		// Opt-in throttled post-import link archiving (1 concurrent, 500ms spacing).
		if rs.opts.UnfurlLinks && rs.mgr.unfurl != nil && len(rs.linkedItemIDs) > 0 {
			rs.mgr.startThrottledUnfurl(rs.batch.Provider, slices.Clone(rs.linkedItemIDs))
		}
		// Opt-in paced media-link downloader pass.
		if runXDLPass {
			rs.mgr.startThrottledXDL(slices.Clone(rs.linkedItemIDs))
		}
		return
	}

	rs.mgr.publishProgress(updated, rs.run, rs.stats, rs.warnings, true)
}

func (m *Manager) startThrottledUnfurl(provider string, itemIDs []string) {
	if !m.enterInflight() {
		return
	}
	go func() {
		defer m.wg.Done()
		actor := "import:" + provider
		for _, itemID := range itemIDs {
			if m.rootCtx.Err() != nil {
				return
			}
			it, err := m.db.GetItem(m.rootCtx, itemID)
			if err != nil || it == nil {
				continue
			}
			for _, lnk := range it.Links {
				if m.rootCtx.Err() != nil {
					return
				}
				_, _ = m.unfurl.RefreshLink(m.rootCtx, lnk.ID, actor)
				timer := time.NewTimer(500 * time.Millisecond)
				select {
				case <-m.rootCtx.Done():
					timer.Stop()
					return
				case <-timer.C:
				}
			}
		}
	}()
}

func (m *Manager) startThrottledXDL(itemIDs []string) {
	if !m.enterInflight() {
		return
	}
	go func() {
		defer m.wg.Done()
		for _, itemID := range itemIDs {
			if m.rootCtx.Err() != nil {
				return
			}
			m.xdl.Enqueue(itemID)
			timer := time.NewTimer(250 * time.Millisecond)
			select {
			case <-m.rootCtx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
		}
	}()
}
