package importer

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"mime/multipart"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/user1303836/wzyrm/internal/config"
	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/events"
	"github.com/user1303836/wzyrm/internal/model"
	"github.com/user1303836/wzyrm/internal/storage"
)

func TestSessionStoreSlidingTTLKeepaliveAndWipe(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	ss := NewSessionStore(30 * time.Minute)
	ss.SetClock(func() time.Time { return now })

	info := ss.Create("discord", ModeAPIBot, "super-secret-bot-token", ProbeResult{
		Account: &AccountInfo{ID: "1", Username: "bot"},
	})
	snap, ok := ss.Get(info.SessionID)
	if !ok || snap.Token != "super-secret-bot-token" {
		t.Fatalf("expected active session, got ok=%v", ok)
	}
	if strings.Contains(snap.String(), "super-secret") || strings.Contains(snap.GoString(), "super-secret") {
		t.Fatalf("token leaked into String/GoString: %s", snap.String())
	}

	// Sliding TTL extends on Get.
	now = now.Add(20 * time.Minute)
	if _, ok := ss.Get(info.SessionID); !ok {
		t.Fatal("expected session still valid at 20m")
	}
	now = now.Add(20 * time.Minute) // 40m total, but only 20m since last touch
	if removed := ss.Sweep(); removed != 0 || !ss.Has(info.SessionID) {
		t.Fatalf("expected sliding TTL to keep session alive, removed=%d", removed)
	}

	// Active-job keepalive via Pin protects session even past TTL.
	if !ss.Pin(info.SessionID) {
		t.Fatal("expected Pin to succeed")
	}
	now = now.Add(2 * time.Hour)
	if removed := ss.Sweep(); removed != 0 || !ss.Has(info.SessionID) {
		t.Fatalf("expected pinned session kept alive across sweep, removed=%d", removed)
	}
	if ss.DeleteIfUnpinned(info.SessionID) {
		t.Fatal("DeleteIfUnpinned must not delete a pinned session")
	}
	ss.Unpin(info.SessionID)

	// After Unpin + TTL expiry, Sweep wipes it.
	now = now.Add(31 * time.Minute)
	if removed := ss.Sweep(); removed != 1 || ss.Has(info.SessionID) || ss.Count() != 0 {
		t.Fatalf("expected unpinned expired session swept, removed=%d count=%d", removed, ss.Count())
	}

	// Explicit WipeAll clears all sessions.
	info2 := ss.Create("discord", ModeAPIUser, "user-tok", ProbeResult{})
	ss.WipeAll()
	if ss.Has(info2.SessionID) || ss.Count() != 0 {
		t.Fatal("expected WipeAll to clear all sessions")
	}
}

func TestStagingDBPermissionsAndStaleTempGC(t *testing.T) {
	tmp := t.TempDir()
	st, err := OpenStagingDB(tmp, "batch-active")
	if err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(st.Path())
	if err != nil {
		t.Fatal(err)
	}
	if perm := fi.Mode().Perm(); perm != 0o600 {
		t.Fatalf("expected staging DB mode 0600, got %o", perm)
	}
	_ = st.Close()

	// Create stale (>7d) and active staging files & archive directories.
	oldTime := time.Now().Add(-10 * 24 * time.Hour)
	staleDB, _ := StagingDBPath(tmp, "batch-stale")
	if err := os.WriteFile(staleDB, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(staleDB, oldTime, oldTime)
	_ = os.Chtimes(st.Path(), oldTime, oldTime)

	staleArc := filepath.Join(ImportTempDir(tmp), "archives", "imparc_stale")
	keepArc := filepath.Join(ImportTempDir(tmp), "archives", "imparc_keep")
	_ = os.MkdirAll(staleArc, 0o700)
	_ = os.MkdirAll(keepArc, 0o700)
	_ = os.Chtimes(staleArc, oldTime, oldTime)
	_ = os.Chtimes(keepArc, oldTime, oldTime)

	if err := CleanupStaleImportTemp(tmp, 7*24*time.Hour, map[string]bool{"batch-active": true}, map[string]bool{"imparc_keep": true}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(staleDB); !os.IsNotExist(err) {
		t.Fatal("expected stale staging DB deleted")
	}
	if _, err := os.Stat(st.Path()); err != nil {
		t.Fatalf("expected active staging DB preserved: %v", err)
	}
	if _, err := os.Stat(staleArc); !os.IsNotExist(err) {
		t.Fatal("expected stale archive dir deleted")
	}
	if _, err := os.Stat(keepArc); err != nil {
		t.Fatalf("expected active archive dir preserved: %v", err)
	}
}

func TestResumableArchiveRetention(t *testing.T) {
	for _, status := range []string{"failed", "paused"} {
		t.Run(status, func(t *testing.T) {
			ctx := t.Context()
			tmp := t.TempDir()
			database, err := db.Open(filepath.Join(tmp, "hub.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer database.Close()
			mgr := NewManager(ManagerConfig{DataDir: tmp, DB: database})
			defer mgr.Shutdown(context.Background())
			arc, err := mgr.Archives.InitChunked("archive.json", 2)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := mgr.Archives.AppendChunk(arc.ID, 0, strings.NewReader("{}"), 2); err != nil {
				t.Fatal(err)
			}
			src, _ := json.Marshal(BatchSourceSummary{ArchiveID: arc.ID})
			b, err := database.CreateImportBatch(ctx, db.CreateImportBatchInput{
				Provider: "discord", Mode: ModeArchiveJSON, Status: status, SourceSummaryJSON: string(src),
			})
			if err != nil {
				t.Fatal(err)
			}
			if status == "paused" {
				for range 501 {
					if _, err := database.CreateImportBatch(ctx, db.CreateImportBatchInput{
						Provider: "discord", Mode: ModeAPIBot, Status: "completed",
					}); err != nil {
						t.Fatal(err)
					}
				}
			}
			st, err := OpenStagingDB(tmp, b.ID)
			if err != nil {
				t.Fatal(err)
			}
			if err := st.Close(); err != nil {
				t.Fatal(err)
			}
			old := time.Now().Add(-10 * 24 * time.Hour)
			for _, path := range []string{st.Path(), filepath.Dir(arc.MediaDir)} {
				if err := os.Chtimes(path, old, old); err != nil {
					t.Fatal(err)
				}
			}
			if err := mgr.Startup(ctx); err != nil {
				t.Fatal(err)
			}
			if !StagingDBExists(tmp, b.ID) {
				t.Error("startup removed resumable staging data")
			}
			if _, err := os.Stat(arc.ArchivePath); err != nil {
				t.Errorf("startup removed resumable archive: %v", err)
			}
			if err := mgr.DeleteArchive(ctx, arc.ID); !errors.Is(err, ErrBatchRunning) {
				t.Fatalf("expected referenced archive to be protected, got %v", err)
			}
			if _, err := mgr.CancelBatch(ctx, b.ID); err != nil {
				t.Fatal(err)
			}
			if _, ok := mgr.Archives.Get(arc.ID); ok {
				t.Fatal("cancel left an unreferenced archive")
			}
		})
	}
}

func TestArchiveStoreDiskFreeGuard(t *testing.T) {
	tmp := t.TempDir()
	as := NewArchiveStore(tmp)
	as.SetDiskSpaceGuard(DefaultDiskFreeReserveBytes, func(string) (int64, bool) {
		return 100 << 20, true // 100 MiB < 512 MiB reserve
	})
	if _, err := as.InitChunked("huge.zip", 10<<20); err == nil {
		t.Fatal("expected ErrDiskSpaceLow when free disk < 512 MiB + file size")
	}
}

func TestArchiveSanitizeLongExtLockCleanupAndTotalSizeCap(t *testing.T) {
	longName := "archive." + strings.Repeat("x", 220)
	got := sanitizeSingleArchiveName(longName)
	if len(got) == 0 || len(got) > maxArchiveFilenameLen {
		t.Fatalf("unexpected sanitized name length %d (%q)", len(got), got)
	}

	tmp := t.TempDir()
	as := NewArchiveStore(tmp)
	as.SetDiskSpaceGuard(0, nil)

	if _, err := as.InitChunked("huge.zip", MaxArchiveUploadBytes+1); !errors.Is(err, ErrArchiveTooLarge) {
		t.Fatalf("expected ErrArchiveTooLarge on oversized InitChunked, got %v", err)
	}

	arc, err := as.InitChunked("sample.json", 20)
	if err != nil {
		t.Fatal(err)
	}
	off, err := as.AppendChunk(arc.ID, 0, bytes.NewReader([]byte("0123456789")), 10)
	if err != nil || off != 10 {
		t.Fatalf("first chunk failed: off=%d err=%v", off, err)
	}
	// Overflow with unknown Content-Length (-1) must fail with ErrArchiveTooLarge and truncate back to 10.
	off, err = as.AppendChunk(arc.ID, 10, bytes.NewReader(bytes.Repeat([]byte("Z"), 50)), -1)
	if !errors.Is(err, ErrArchiveTooLarge) || off != 10 {
		t.Fatalf("expected ErrArchiveTooLarge preserving offset 10, got off=%d err=%v", off, err)
	}
	fi, err := os.Stat(arc.ArchivePath)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Size() != 10 {
		t.Fatalf("expected file truncated back to 10 bytes, got %d", fi.Size())
	}

	// Complete before reaching total_size must fail with ErrOffsetMismatch.
	if _, err := as.Complete(context.Background(), arc.ID, nil); !errors.Is(err, ErrOffsetMismatch) {
		t.Fatalf("expected ErrOffsetMismatch on incomplete archive Complete, got %v", err)
	}

	// Exact remaining 10 bytes succeeds.
	off, err = as.AppendChunk(arc.ID, 10, bytes.NewReader([]byte("abcdefghij")), 10)
	if err != nil || off != 20 {
		t.Fatalf("final chunk failed: off=%d err=%v", off, err)
	}
	if err := as.Delete(arc.ID); err != nil {
		t.Fatal(err)
	}

	as.mu.Lock()
	remainingLocks := len(as.locks)
	as.mu.Unlock()
	if remainingLocks != 0 {
		t.Fatalf("expected archive locks map cleaned up to 0, got %d", remainingLocks)
	}
}

func TestTruncateRunesSafeHTTPURLAndTokenControlRejection(t *testing.T) {
	s := truncateRunes("hello 🌍🌎🌏 world", 8)
	if !utf8.ValidString(s) || !strings.HasSuffix(s, "…") || len([]rune(s)) != 9 {
		t.Fatalf("invalid UTF-8 rune truncation: %q (valid=%v runes=%d)", s, utf8.ValidString(s), len([]rune(s)))
	}

	for _, okURL := range []string{"http://example.com/a", "https://discord.com/channels/1/2/3"} {
		if !isSafeHTTPURL(okURL) {
			t.Fatalf("expected safe HTTP URL %q", okURL)
		}
	}
	for _, badURL := range []string{"", "javascript:alert(1)", "JAVASCRIPT:void(0)", "data:text/html,hi", "file:///etc/passwd", "https://", "ftp://example.com/x"} {
		if isSafeHTTPURL(badURL) {
			t.Fatalf("expected untrusted URL %q rejected", badURL)
		}
	}

	tmp := t.TempDir()
	cfg := config.Default()
	cfg.DataDir = tmp
	cfg.Normalize()
	database, err := db.Open(cfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	storeMgr, err := storage.NewManager(cfg)
	if err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(ManagerConfig{
		DataDir:    tmp,
		DB:         database,
		Store:      storeMgr,
		Bus:        events.NewBus(),
		SessionTTL: time.Minute,
	})
	t.Cleanup(func() { mgr.Shutdown(context.Background()) })
	mgr.RegisterProvider(stubNoCallProvider{t: t})

	for _, badTok := range []string{"abc\r\nX-Injected: 1", "abc\ndef", "abc\x00def", "abc\x7fdef"} {
		if _, err := mgr.CreateSession(context.Background(), "discord", ModeAPIBot, badTok); err == nil || !strings.Contains(err.Error(), "control characters") {
			t.Fatalf("expected control-char rejection for %q, got %v", badTok, err)
		}
	}
}

type stubNoCallProvider struct{ t *testing.T }

func (s stubNoCallProvider) ID() string { return "discord" }
func (s stubNoCallProvider) Capabilities() ProviderCapability {
	return ProviderCapability{ID: "discord"}
}
func (s stubNoCallProvider) Probe(context.Context, Credentials) (ProbeResult, error) {
	s.t.Fatal("Probe must not be called for rejected control-char token")
	return ProbeResult{}, nil
}
func (s stubNoCallProvider) ListSources(context.Context, Credentials) (SourceInfo, error) {
	return SourceInfo{}, nil
}
func (s stubNoCallProvider) ListGuildContainers(context.Context, Credentials, string, bool) (ContainerTree, error) {
	return ContainerTree{}, nil
}
func (s stubNoCallProvider) FetchPage(context.Context, Credentials, PageRequest) (PageResult, error) {
	return PageResult{}, nil
}
func (s stubNoCallProvider) ResolveAttachment(context.Context, Credentials, NormalizedMessage, NormalizedAttachment) (DownloadSource, error) {
	return DownloadSource{}, nil
}
func (s stubNoCallProvider) RefreshCDNURLs(context.Context, Credentials, []string) (map[string]string, error) {
	return nil, nil
}

type localImportProvider struct {
	stubNoCallProvider
	dir string
}

func (p localImportProvider) ResolveAttachment(_ context.Context, _ Credentials, _ NormalizedMessage, att NormalizedAttachment) (DownloadSource, error) {
	return DownloadSource{Kind: "local", RootDir: p.dir, LocalRelPath: att.Filename}, nil
}

func TestFailedChunkDiscardsOnlyUnreferencedBlobs(t *testing.T) {
	ctx := t.Context()
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	cfg.Normalize()
	database, err := db.Open(cfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	store, err := storage.NewManager(cfg)
	if err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(ManagerConfig{DataDir: cfg.DataDir, DB: database, Store: store})
	defer mgr.Shutdown(context.Background())
	batch, err := database.CreateImportBatch(ctx, db.CreateImportBatchInput{Provider: "discord", Mode: ModeArchiveJSON})
	if err != nil {
		t.Fatal(err)
	}
	ch, err := database.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}
	shared, size, err := store.Store.Put(ctx, strings.NewReader("shared"))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := database.CreateItem(ctx, db.CreateItemInput{
		ChannelID: ch.ID,
		Attachments: []db.CreateAttachmentInput{{
			Kind: "file", Filename: "existing", StorageMode: "managed", StorageBackend: "local", BlobHash: shared, SizeBytes: size,
		}},
	}); err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	msg := NormalizedMessage{ID: "message", ChannelID: "source"}
	for _, name := range []string{"shared", "orphan"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
		msg.Attachments = append(msg.Attachments, NormalizedAttachment{Filename: name})
	}
	rs := runState{
		mgr: mgr, batch: batch, provider: localImportProvider{dir: dir},
		opts: DefaultBatchOptions(), mapping: BatchMapping{Strategy: "single", TargetChannelID: "deleted"},
	}
	if err := rs.commitSingleChunk(ctx, []NormalizedMessage{msg}); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("expected missing target, got %v", err)
	}
	if _, err := store.Store.Stat(ctx, shared); err != nil {
		t.Fatalf("lost pre-existing blob: %v", err)
	}
	orphan := fmt.Sprintf("%x", sha256.Sum256([]byte("orphan")))
	if _, err := store.Store.Stat(ctx, orphan); !errors.Is(err, storage.ErrBlobNotFound) {
		t.Errorf("failed chunk left unreferenced blob: %v", err)
	}
	if rs.stats.ImportedAtts != 0 || rs.stats.ImportedBytes != 0 {
		t.Errorf("failed chunk counted %d attachments and %d bytes", rs.stats.ImportedAtts, rs.stats.ImportedBytes)
	}
}

func TestStagingHandleCloseIdleSweepAndRollingBackGuard(t *testing.T) {
	tmp := t.TempDir()
	cfg := config.Default()
	cfg.DataDir = tmp
	cfg.Normalize()
	database, err := db.Open(cfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	storeMgr, err := storage.NewManager(cfg)
	if err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(ManagerConfig{
		DataDir:    tmp,
		DB:         database,
		Store:      storeMgr,
		Bus:        events.NewBus(),
		SessionTTL: time.Minute,
	})
	t.Cleanup(func() { mgr.Shutdown(context.Background()) })

	if _, err := mgr.openStaging("batch-idle"); err != nil {
		t.Fatal(err)
	}
	if got := mgr.OpenStagingCount(); got != 1 {
		t.Fatalf("expected 1 open staging handle, got %d", got)
	}
	mgr.closeStaging("batch-idle")
	if got := mgr.OpenStagingCount(); got != 0 {
		t.Fatalf("expected 0 open staging handles after closeStaging, got %d", got)
	}
	if !StagingDBExists(tmp, "batch-idle") {
		t.Fatal("expected closeStaging to preserve .db file on disk for resume")
	}

	if _, err := mgr.openStaging("batch-idle"); err != nil {
		t.Fatal(err)
	}
	mgr.mu.Lock()
	mgr.stagingHandles["batch-idle"].lastUsed = time.Now().Add(-10 * time.Minute)
	mgr.mu.Unlock()
	if closed := mgr.SweepIdleStaging(5 * time.Minute); closed != 1 || mgr.OpenStagingCount() != 0 {
		t.Fatalf("expected SweepIdleStaging to close 1 idle handle, closed=%d open=%d", closed, mgr.OpenStagingCount())
	}

	b, err := database.CreateImportBatch(context.Background(), db.CreateImportBatchInput{
		Provider: "discord",
		Mode:     ModeArchiveJSON,
		Status:   "completed",
	})
	if err != nil {
		t.Fatal(err)
	}
	mgr.mu.Lock()
	mgr.rollingBack[b.ID] = true
	mgr.mu.Unlock()
	defer func() {
		mgr.mu.Lock()
		delete(mgr.rollingBack, b.ID)
		mgr.mu.Unlock()
	}()

	view, err := mgr.GetBatch(context.Background(), b.ID)
	if err != nil || view.Status != "rolling_back" || view.Stats.Phase != "rolling_back" {
		t.Fatalf("expected rolling_back status/phase, got view=%+v err=%v", view, err)
	}
	if _, err := mgr.RollbackBatch(context.Background(), b.ID, "owner"); !errors.Is(err, ErrBatchRunning) {
		t.Fatalf("expected ErrBatchRunning on concurrent RollbackBatch, got %v", err)
	}
	if _, err := mgr.StartBatch(context.Background(), b.ID, StartBatchRequest{}); !errors.Is(err, ErrBatchRunning) {
		t.Fatalf("expected ErrBatchRunning on StartBatch during rollback, got %v", err)
	}
	if _, err := mgr.ResumeBatch(context.Background(), b.ID, ResumeBatchRequest{}); !errors.Is(err, ErrBatchRunning) {
		t.Fatalf("expected ErrBatchRunning on ResumeBatch during rollback, got %v", err)
	}
	if _, err := mgr.PauseBatch(context.Background(), b.ID); !errors.Is(err, ErrBatchRunning) {
		t.Fatalf("expected ErrBatchRunning on PauseBatch during rollback, got %v", err)
	}
	if _, err := mgr.CancelBatch(context.Background(), b.ID); !errors.Is(err, ErrBatchRunning) {
		t.Fatalf("expected ErrBatchRunning on CancelBatch during rollback, got %v", err)
	}
	if _, _, err := mgr.UpdateBatch(context.Background(), b.ID, UpdateBatchRequest{}); !errors.Is(err, ErrBatchRunning) {
		t.Fatalf("expected ErrBatchRunning on UpdateBatch during rollback, got %v", err)
	}
	if err := mgr.DeleteBatch(context.Background(), b.ID); !errors.Is(err, ErrBatchRunning) {
		t.Fatalf("expected ErrBatchRunning on DeleteBatch during rollback, got %v", err)
	}
	if _, err := mgr.UpdateSelection(context.Background(), b.ID, SelectionSpec{}); !errors.Is(err, ErrBatchRunning) {
		t.Fatalf("expected ErrBatchRunning on UpdateSelection during rollback, got %v", err)
	}
	if _, err := mgr.PreviewBatch(context.Background(), b.ID, "", 50); !errors.Is(err, ErrBatchRunning) {
		t.Fatalf("expected ErrBatchRunning on PreviewBatch during rollback, got %v", err)
	}
}

func TestStagingDeduplicatesDuplicateAttachmentRefs(t *testing.T) {
	tmp := t.TempDir()
	st, err := OpenStagingDB(tmp, "batch-dup-refs")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	msgs := []NormalizedMessage{{
		ID:        "1340000000000000001",
		ChannelID: "3001",
		Timestamp: time.Date(2025, 11, 1, 12, 0, 0, 0, time.UTC),
		Attachments: []NormalizedAttachment{
			{Ref: "1340000000000000001:dup", ID: "dup", Filename: "image.png", URL: "https://cdn.discordapp.com/1/image.png"},
			{Ref: "1340000000000000001:dup", ID: "dup", Filename: "image.png", URL: "https://cdn.discordapp.com/2/image.png"},
			{Ref: "1340000000000000001:dup", ID: "dup", Filename: "image.png", URL: "https://cdn.discordapp.com/3/image.png"},
		},
	}}
	if _, err := st.AppendMessages(context.Background(), msgs); err != nil {
		t.Fatal(err)
	}

	seen := map[string]string{}
	for i, att := range msgs[0].Attachments {
		if att.Ref == "" {
			t.Fatalf("attachment %d has empty ref", i)
		}
		if prev, dup := seen[att.Ref]; dup {
			t.Fatalf("duplicate ref %q after AppendMessages (prev=%s cur=%s)", att.Ref, prev, att.URL)
		}
		seen[att.Ref] = att.URL
		_, looked, found, err := st.LookupAttachment(context.Background(), att.Ref)
		if err != nil || !found {
			t.Fatalf("LookupAttachment(%q) failed: found=%v err=%v", att.Ref, found, err)
		}
		if looked.URL != att.URL {
			t.Fatalf("LookupAttachment(%q) got URL %q, want %q", att.Ref, looked.URL, att.URL)
		}
	}
}

func TestImportRuleMatchesCSVHashPrefixAndKindAliases(t *testing.T) {
	rule := model.RoutingRule{
		Enabled:       true,
		MatchChannel:  "#general, #inspo",
		MatchDomain:   "github.com, shadertoy.com",
		MatchKind:     "img, doc",
		MatchExt:      ".png, pdf",
		MatchContains: "caustics",
	}
	if !importRuleMatches(
		rule,
		"inspo",
		[]string{"www.shadertoy.com"},
		map[string]bool{"image": true, "link": true},
		map[string]bool{"png": true},
		"water caustics reference",
		[]string{"art.png"},
	) {
		t.Fatal("expected CSV/#-prefixed/kind-alias routing rule to match")
	}

	linksRule := model.RoutingRule{
		Enabled:   true,
		MatchKind: "links",
	}
	if !importRuleMatches(linksRule, "inspo", []string{"example.com"}, map[string]bool{"link": true}, nil, "", nil) {
		t.Fatal("expected 'links' alias to match kind 'link'")
	}

	if importRuleMatches(rule, "other", []string{"shadertoy.com"}, map[string]bool{"image": true}, map[string]bool{"png": true}, "caustics", nil) {
		t.Fatal("expected non-matching channel to fail rule match")
	}
}

func TestArchiveSanitizersUTF8AndControlBytes(t *testing.T) {
	// Multi-byte UTF-8 truncation must always yield valid UTF-8 <= maxArchiveFilenameLen.
	for _, raw := range []string{
		"a." + strings.Repeat("漢", 100),
		strings.Repeat("漢", 100) + ".json",
		strings.Repeat("🎨", 80) + ".zip",
		"foo\x00bar.json",
		"foo\r\nbar\x7f.json",
		"\x00.\x00",
		string([]byte{0xff, 0xfe, 'a', '.', 'j', 's', 'o', 'n'}),
	} {
		got := sanitizeSingleArchiveName(raw)
		if !utf8.ValidString(got) {
			t.Fatalf("sanitizeSingleArchiveName(%q) returned invalid UTF-8: %q", raw, got)
		}
		if len(got) == 0 || len(got) > maxArchiveFilenameLen {
			t.Fatalf("sanitizeSingleArchiveName(%q) invalid len %d (%q)", raw, len(got), got)
		}
		if hasControlChars(got) {
			t.Fatalf("sanitizeSingleArchiveName(%q) left control chars in %q", raw, got)
		}
		if got == "." || got == ".." {
			t.Fatalf("sanitizeSingleArchiveName(%q) returned dot segment %q", raw, got)
		}
	}
	if got := sanitizeSingleArchiveName("foo\x00bar.json"); got != "foobar.json" {
		t.Fatalf("expected NUL stripped -> foobar.json, got %q", got)
	}
	if got := sanitizeSingleArchiveName("\x00.\x00"); got != "archive.json" {
		t.Fatalf("expected fallback archive.json for control-padded dot, got %q", got)
	}

	// sanitizeArchiveRelPath must reject NUL, CR/LF, DEL, and invalid UTF-8 with ErrUnsafePath.
	for _, bad := range []string{
		"dir/foo\x00bar.json",
		"dir/foo\nbar.json",
		"dir/foo\rbar.json",
		"dir/foo\x7fbar.json",
		"dir/" + string([]byte{0xff, 0xfe}) + ".json",
	} {
		if got, err := sanitizeArchiveRelPath(bad); !errors.Is(err, ErrUnsafePath) {
			t.Fatalf("sanitizeArchiveRelPath(%q) = (%q, %v), want ErrUnsafePath", bad, got, err)
		}
	}
}

type failingAfterReader struct {
	data []byte
	pos  int
}

func (r *failingAfterReader) Read(p []byte) (int, error) {
	if r.pos < len(r.data) {
		n := copy(p, r.data[r.pos:])
		r.pos += n
		return n, nil
	}
	return 0, errors.New("simulated network reset")
}

func TestWave5ArchiveSecurityCapsTruncateAndSessionRedaction(t *testing.T) {
	// 1. SessionSnapshot.Token must never serialize to JSON.
	snap := SessionSnapshot{
		Info:  SessionInfo{SessionID: "sess_1", Provider: "discord", Mode: ModeAPIBot},
		Token: "super-secret-wave5-token",
	}
	rawSnap, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rawSnap), "super-secret-wave5-token") {
		t.Fatalf("SessionSnapshot.Token leaked into JSON: %s", string(rawSnap))
	}

	tmp := t.TempDir()
	as := NewArchiveStore(tmp)
	as.SetDiskSpaceGuard(0, nil)

	// 2. AppendChunk error mid-chunk must truncate partial garbage back to prior offset.
	arc, err := as.InitChunked("partial.json", 0)
	if err != nil {
		t.Fatal(err)
	}
	off, err := as.AppendChunk(arc.ID, 0, bytes.NewReader([]byte("0123456789")), 10)
	if err != nil || off != 10 {
		t.Fatalf("chunk 1 failed: off=%d err=%v", off, err)
	}
	off, err = as.AppendChunk(arc.ID, 10, &failingAfterReader{data: []byte("GARBAGE_BYTES")}, -1)
	if err == nil || off != 10 {
		t.Fatalf("expected error preserving offset 10, got off=%d err=%v", off, err)
	}
	fi, err := os.Stat(arc.ArchivePath)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Size() != 10 {
		t.Fatalf("expected partial garbage truncated back to 10 bytes, got %d", fi.Size())
	}

	// 3. SaveMultipartReader must cap non-file part byte bypass with ErrArchiveTooLarge.
	var mpBuf bytes.Buffer
	mw := multipart.NewWriter(&mpBuf)
	fw, _ := mw.CreateFormField("junk")
	_, _ = fw.Write(bytes.Repeat([]byte("X"), int(maxMultipartNonFileBytes)+128))
	_ = mw.Close()
	mr := multipart.NewReader(&mpBuf, mw.Boundary())
	if _, err := as.SaveMultipartReader(mr); !errors.Is(err, ErrArchiveTooLarge) {
		t.Fatalf("expected ErrArchiveTooLarge for oversized non-file multipart field, got %v", err)
	}
}
