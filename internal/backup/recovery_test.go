package backup

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/model"
	"github.com/user1303836/wzyrm/internal/storage"
)

const (
	privateNote    = "farsidesequencer"
	privateArticle = "seabirdsonar"
	privateName    = "my-private-track.wav"
	privateMedia   = "wzyrm-test-raw-audio-910234"
	driveMedia     = "private portable original"
)

type libraryFixture struct {
	lib, post, reply, thread, drive string
	hashes                          map[string]string
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func syntheticLibrary(t *testing.T, m *Manager) libraryFixture {
	t.Helper()
	ctx := t.Context()
	lib, err := m.db.LibraryID(ctx)
	check(t, err)
	ch, err := m.db.GetChannel(ctx, "general")
	check(t, err)
	drive := t.TempDir()
	source := filepath.Join(drive, "portable.wav")
	check(t, os.WriteFile(source, []byte(driveMedia), 0600))
	hash, n, err := m.store.Store.Put(ctx, io.LimitReader(strings.NewReader(strings.Repeat(privateMedia, 400000)), 2*blockSize+193))
	check(t, err)
	if n != 2*blockSize+193 {
		t.Fatal("synthetic recording too small")
	}
	attachments := []db.CreateAttachmentInput{
		{Kind: "audio", StorageMode: "managed", BlobHash: hash, SizeBytes: n, Filename: privateName, MimeType: "audio/wav"},
		{Kind: "audio", StorageMode: "cow_clone", BlobHash: hash, SizeBytes: n, Filename: "second take.wav", MimeType: "audio/wav"},
		{Kind: "audio", StorageMode: "linked", LinkedPath: source, SizeBytes: int64(len(driveMedia)), Filename: "portable.wav", MimeType: "audio/wav"},
	}
	post, _, err := m.db.CreateItem(ctx, db.CreateItemInput{
		ChannelID: ch.ID, Body: privateNote, Tags: []string{"fieldwork"}, Attachments: attachments, Pinned: true,
		ArchivedLink: &model.LinkEmbed{URL: "https://example.test/field-notes", Title: "Field notes", ArticleMarkdown: "**" + privateArticle + "**", ArticleText: privateArticle},
	})
	check(t, err)
	_, _, err = m.db.ModifyAttachmentTags(ctx, post.Attachments[0].ID, []string{"recorder"}, nil, "manual", "test")
	check(t, err)
	th, _, err := m.db.CreateThread(ctx, ch.ID, &post.ID, "Field recordings", "", "test")
	check(t, err)
	reply, _, err := m.db.CreateItem(ctx, db.CreateItemInput{ChannelID: ch.ID, ThreadID: &th.ID, Body: "Keep both takes", RefItemIDs: []string{post.ID}})
	check(t, err)
	_, _, err = m.db.CreateSavedView(ctx, db.CreateSavedViewInput{Name: "Outdoor", Query: "#fieldwork", ViewState: &model.SavedViewState{ViewMode: "grid", Sort: "oldest"}}, "test")
	check(t, err)
	return libraryFixture{lib: lib, post: post.ID, reply: reply.ID, thread: th.ID, drive: drive, hashes: map[string]string{
		privateName: hash, "second take.wav": hash, "portable.wav": digest([]byte(driveMedia)),
	}}
}

func (l libraryFixture) checkRestored(t *testing.T, m *Manager) {
	t.Helper()
	ctx := t.Context()
	id, err := m.db.LibraryID(ctx)
	check(t, err)
	if id != l.lib || m.Status(ctx).Destination != "" || m.ShouldRunScheduled(ctx) {
		t.Fatal("identity or backup configuration restored incorrectly")
	}
	post, err := m.db.GetItem(ctx, l.post)
	check(t, err)
	if len(post.Attachments) != 3 || post.Body != privateNote || !post.Pinned || len(post.Tags) != 1 || post.Tags[0].Name != "fieldwork" ||
		len(post.Links) != 1 || post.Links[0].ArticleMarkdown != "**"+privateArticle+"**" || post.ReplyCount != 1 {
		t.Fatal("incomplete post or archived article")
	}
	tagged := false
	for _, a := range post.Attachments {
		if len(a.Tags) == 1 && a.Tags[0].Name == "recorder" {
			tagged = true
		}
		if a.StorageMode == "linked" || a.LinkedPath != "" || a.BlobHash != l.hashes[a.Filename] || a.Filename == "portable.wav" && a.StorageMode != "managed" {
			t.Fatal("missing attachment name or unmanaged original")
		}
		r, _, err := m.store.OpenAttachment(ctx, a.StorageMode, a.BlobHash, a.LinkedPath)
		check(t, err)
		h := sha256.New()
		n, err := io.Copy(h, r)
		r.Close()
		check(t, err)
		if n != a.SizeBytes || hex.EncodeToString(h.Sum(nil)) != a.BlobHash {
			t.Fatal("original bytes changed")
		}
	}
	if !tagged {
		t.Fatal("attachment tag lost")
	}
	thread, err := m.db.GetThread(ctx, l.thread)
	check(t, err)
	reply, err := m.db.GetItem(ctx, l.reply)
	check(t, err)
	if thread.ParentItemID == nil || *thread.ParentItemID != post.ID || reply.ThreadID == nil || *reply.ThreadID != thread.ID ||
		len(reply.Refs) != 1 || reply.Refs[0].TargetItemID != post.ID {
		t.Fatal("thread or reference lost")
	}
	views, err := m.db.ListSavedViews(ctx)
	check(t, err)
	if len(views) != 1 || views[0].Query != "#fieldwork" || views[0].ViewState == nil || views[0].ViewState.Sort != "oldest" {
		t.Fatal("saved view or options lost")
	}
	for _, q := range []string{privateNote, privateArticle, "#fieldwork"} {
		hits, err := m.db.Search(ctx, db.ParseSearchQuery(q))
		check(t, err)
		if len(hits) != 1 || hits[0].ID != l.post {
			t.Fatalf("search unavailable after recovery for %s", q)
		}
	}
}

func (l libraryFixture) takeOffline(t *testing.T, m *Manager) {
	t.Helper()
	check(t, m.db.Close())
	check(t, os.RemoveAll(m.cfg.DataDir))
	check(t, os.RemoveAll(l.drive))
}

func assertOpaque(t *testing.T, raw []byte, extra ...string) {
	t.Helper()
	for _, fragment := range append([]string{privateNote, privateArticle, privateMedia, privateName, driveMedia, "portable.wav", "SQLite format 3"}, extra...) {
		if fragment != "" && bytes.Contains(raw, []byte(fragment)) {
			t.Fatal("plaintext escaped into the destination or status")
		}
	}
}

func checkOpaqueFolder(t *testing.T, dir string, extra ...string) {
	t.Helper()
	check(t, filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		assertOpaque(t, []byte(entry.Name()), extra...)
		if entry.IsDir() {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		assertOpaque(t, raw, extra...)
		return nil
	}))
}

func encryptedSetup(t *testing.T, m *Manager, dest string, include bool) Setup {
	t.Helper()
	req := Setup{BackupConfig: BackupConfig{Provider: folder, Destination: dest, Enabled: true, IncludeLinkedOriginals: include}, RecoveryKey: m.IssueKey(), KeySaved: true}
	st, err := m.Configure(t.Context(), req)
	check(t, err)
	if !st.Encrypted || st.LastSuccessAt != nil || st.VerificationLevel != "unverified" {
		t.Fatal("new destination received old success")
	}
	return req
}

func TestEncryptedDisasterRecoveryFromRetrievedFolder(t *testing.T) {
	ctx := t.Context()
	src := backupHub(t)
	lib := syntheticLibrary(t, src)
	dest := filepath.Join(t.TempDir(), "OneDrive")
	check(t, os.Mkdir(dest, 0700))
	req := encryptedSetup(t, src, dest, true)
	review, err := src.Review(ctx, req)
	check(t, err)
	if !review.SyncedFolder || !review.SameVolumeAsStorage || review.LinkedIncluded != 1 || review.Managed != 1 || review.ManagedBytes != 2*blockSize+193 ||
		review.LinkedBytes != int64(len(driveMedia)) || review.EstimatedBytes <= review.ManagedBytes || review.AvailableBytes == nil {
		t.Fatal("unexpected coverage estimate", review)
	}
	st, mf, err := src.Run(ctx)
	check(t, err)
	if st.VerificationLevel != "folder_verified" || !st.SyncedFolder || mf.BlobCount != 2 || mf.Coverage.LinkedIncluded != 1 ||
		mf.Coverage.Items != 2 || st.LastSuccessAt == nil {
		t.Fatal("unexpected coverage or status", st)
	}
	if _, err := src.Verify(ctx); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(src.cfg.DataDir, "backup-secrets", st.KeyID))
	check(t, err)
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
		t.Fatal("insecure secret file")
	}
	raw, err := json.Marshal(src.Status(ctx))
	check(t, err)
	assertOpaque(t, raw, req.RecoveryKey)
	checkOpaqueFolder(t, dest, req.RecoveryKey, lib.lib, lib.hashes[privateName])
	if entries, err := os.ReadDir(src.cfg.TempDir()); err != nil || len(entries) != 0 {
		t.Fatal("temporary snapshot left behind")
	}
	restoredCopy := t.TempDir()
	check(t, os.CopyFS(restoredCopy, os.DirFS(dest)))
	lib.takeOffline(t, src)
	check(t, os.RemoveAll(dest))
	fresh := backupHub(t)
	locked := fresh.Inspect(ctx, restoredCopy)
	if !locked.Locked || !locked.Encrypted || locked.Found || locked.LibraryID != "" {
		t.Fatal("locked folder exposed metadata")
	}
	source := Source{Path: restoredCopy, RecoveryKey: strings.ToLower(req.RecoveryKey) + "\n"}
	view := fresh.InspectSource(ctx, source)
	if !view.Found || len(view.Snapshots) != 1 || view.LibraryID != lib.lib || view.Snapshots[0].RequiredBytes <= mf.TotalBytes {
		t.Fatal("fresh hub failed discovery", view)
	}
	res, err := fresh.Recover(ctx, RestoreRequest{Source: source, Snapshot: view.Snapshots[0].Filename, LibraryID: lib.lib, Target: &view.Target})
	check(t, err)
	if !res.OK || res.RestoredBlobs != 2 || res.VerificationLevel != "restore_tested" {
		t.Fatal("incomplete recovery")
	}
	lib.checkRestored(t, fresh)
}

func TestLinkedCoverageAndFailureSurviveRestart(t *testing.T) {
	m := backupHub(t)
	lib := syntheticLibrary(t, m)
	ctx := t.Context()
	req := encryptedSetup(t, m, t.TempDir(), false)
	st, first, err := m.Run(ctx)
	check(t, err)
	if first.Coverage.LinkedExcluded != 1 || first.Coverage.LinkedIncluded != 0 || st.ProtectedBlobs != 1 {
		t.Fatal("exclusion was not honored")
	}
	req.IncludeLinkedOriginals = true
	_, err = m.SetConfig(ctx, req.BackupConfig)
	check(t, err)
	st, second, err := m.Run(ctx)
	check(t, err)
	if second.Coverage.LinkedIncluded != 1 || st.SnapshotsCount != 2 {
		t.Fatal("missing linked original")
	}
	check(t, os.RemoveAll(lib.drive))
	failed, _, err := m.Run(ctx)
	if !errors.Is(err, errLinked) || failed.Coverage.LinkedUnavailable != 1 || failed.Coverage.LinkedIncluded != 0 ||
		failed.SnapshotsCount != 2 || !failed.LastSuccessAt.Equal(*st.LastSuccessAt) || !failed.LastRunAt.Equal(*st.LastSuccessAt) || failed.RetryAt == nil {
		t.Fatal("incomplete backup replaced prior success", failed, err)
	}
	check(t, m.db.Close())
	reopened, err := db.Open(m.cfg.DBPath())
	check(t, err)
	defer reopened.Close()
	restart := NewManager(m.cfg, reopened, m.store)
	got := restart.Status(ctx)
	if got.LastError == "" || got.LastStatus != "failed" || !got.LastSuccessAt.Equal(*st.LastSuccessAt) || !got.LastAttemptAt.After(*st.LastSuccessAt) || restart.ShouldRunScheduled(ctx) ||
		got.RetryAt.Sub(*got.LastAttemptAt) > 10*time.Minute || inspectActive(t, restart).Snapshots[0].Filename != second.LatestSnapshot {
		t.Fatal("incorrect status after relaunch", got)
	}
	target := backupHub(t)
	_, err = target.Recover(ctx, RestoreRequest{Source: Source{Path: req.Destination, RecoveryKey: req.RecoveryKey}, LibraryID: lib.lib, Snapshot: first.LatestSnapshot})
	check(t, err)
	it, err := target.db.GetItem(ctx, lib.post)
	check(t, err)
	for _, a := range it.Attachments {
		if a.Filename == "portable.wav" && (a.StorageMode != "linked" || a.LinkedPath != "" || a.BlobHash != "") {
			t.Fatal("an excluded path was activated on another hub")
		}
	}
	encryptedSetup(t, restart, t.TempDir(), false)
	if restart.Status(ctx).LastError != "" {
		t.Fatal("new destination inherited failure")
	}
}

func TestRecoveryKeyChecksumAndObjectBinding(t *testing.T) {
	s := NewRecoveryKey()
	k, err := parseKey(s)
	check(t, err)
	changed := s[:len(s)-1] + "Z"
	if changed == s {
		changed = s[:len(s)-1] + "A"
	}
	if _, err := parseKey(changed); err == nil {
		t.Fatal("accepted checksum typo")
	}
	raw := k.seal("library-a/object", []byte("note"))
	if bytes.Equal(raw, k.seal("library-a/object", []byte("note"))) {
		t.Fatal("repeated nonce")
	}
	if _, err := k.open("library-b/object", raw); err == nil {
		t.Fatal("accepted wrong object identity")
	}
	if _, err := k.open("library-a/object", raw[:len(raw)-1]); err == nil {
		t.Fatal("accepted truncation")
	}
}

func TestRecoveryRequiresConfirmationForChannelFolder(t *testing.T) {
	ctx := t.Context()
	src, path, _ := backupFixture(t)
	_, mf, err := src.Run(ctx)
	check(t, err)
	dst := backupHub(t)
	folder := storage.ChannelFolder{Path: t.TempDir(), Identity: "studio"}
	_, _, err = dst.db.UpdateChannel(ctx, "general", db.UpdateChannelInput{LocalFolder: &folder}, "owner")
	check(t, err)
	req := RestoreRequest{Source: Source{Path: path, RecoveryKey: activeKey(t, src)}, LibraryID: mf.LibraryID, Snapshot: mf.LatestSnapshot}
	if _, err := dst.Recover(ctx, req); !errors.Is(err, db.ErrConfirmRestore) {
		t.Fatalf("restore without confirming replacement of a channel folder: %v", err)
	}
	_, got, err := dst.db.ChannelFolder(ctx, "general")
	check(t, err)
	if got != folder {
		t.Fatalf("lost folder binding: %+v", got)
	}
	req.ConfirmReplace = true
	_, err = dst.Recover(ctx, req)
	check(t, err)
}

func TestPopulatedLibrarySurvivesFailedRecovery(t *testing.T) {
	ctx := t.Context()
	src, path, hash := backupFixture(t)
	_, mf, err := src.Run(ctx)
	check(t, err)
	dst := backupHub(t)
	ch, err := dst.db.GetChannel(ctx, "general")
	check(t, err)
	item, _, err := dst.db.CreateItem(ctx, db.CreateItemInput{ChannelID: ch.ID, Body: "mustsurvive"})
	check(t, err)
	_, _, err = dst.store.Store.Put(ctx, strings.NewReader("original recording"))
	check(t, err)
	target, err := dst.db.RecoveryTarget(ctx)
	check(t, err)
	req := RestoreRequest{Source: Source{Path: path, RecoveryKey: activeKey(t, src)}, LibraryID: mf.LibraryID, Snapshot: mf.LatestSnapshot, Target: &target}
	reject := func(ctx context.Context, req RestoreRequest) {
		t.Helper()
		if _, err := dst.Recover(ctx, req); err == nil {
			t.Fatal("unsafe restore succeeded")
		}
		got, err := dst.db.GetItem(t.Context(), item.ID)
		if err != nil || got.Body != item.Body {
			t.Fatal("existing library lost")
		}
	}
	reject(ctx, req)
	req.ConfirmReplace = true
	bad := req
	bad.RecoveryKey = NewRecoveryKey()
	reject(ctx, bad)
	bad = req
	bad.LibraryID = "different"
	reject(ctx, bad)
	free := dst.diskFree
	dst.diskFree = func(string) (int64, bool) { return 1, true }
	reject(ctx, req)
	dst.diskFree = free
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	reject(cancelled, req)
	key, err := parseKey(req.RecoveryKey)
	check(t, err)
	root := filepath.Join(ResolveBackupRoot(path), "encrypted")
	for _, kind := range []string{"b", "s", "i", "p"} {
		names, err := filepath.Glob(filepath.Join(root, key.namespace(mf.LibraryID)+kind+"*"))
		check(t, err)
		if len(names) == 0 {
			t.Fatal("missing block", kind)
		}
		name := names[0]
		raw, err := os.ReadFile(name)
		check(t, err)
		raw[len(raw)-1] ^= 1
		check(t, os.WriteFile(name, raw, 0600))
		reject(ctx, req)
		check(t, os.Remove(name))
		reject(ctx, req)
		if _, ok := dst.store.OriginalLocalPath(hash); !ok {
			t.Fatal("live duplicate removed")
		}
		raw[len(raw)-1] ^= 1
		check(t, os.WriteFile(name, raw, 0600))
	}
	_, _, err = dst.db.CreateItem(ctx, db.CreateItemInput{ChannelID: ch.ID, Body: "arrived after confirmation"})
	check(t, err)
	reject(ctx, req)
	if entries, err := os.ReadDir(dst.cfg.TempDir()); err != nil || len(entries) != 0 {
		t.Fatal("restore staging not cleaned up")
	}
}

func TestRestoreRepairsDamagedFilesAheadOfPrimaryStorage(t *testing.T) {
	ctx := t.Context()
	m, path, hash := backupFixture(t)
	_, mf, err := m.Run(ctx)
	check(t, err)
	dst := backupHub(t)
	for _, cache := range []*storage.LocalStore{dst.store.OfflineCache, dst.store.Spool} {
		p, err := cache.BlobPath(hash)
		check(t, err)
		check(t, os.MkdirAll(filepath.Dir(p), 0700))
		check(t, os.WriteFile(p, []byte("damaged recording!"), 0600))
	}
	req := RestoreRequest{Source: Source{Path: path, RecoveryKey: activeKey(t, m)}, LibraryID: mf.LibraryID, Snapshot: mf.LatestSnapshot}
	_, err = dst.Recover(ctx, req)
	check(t, err)
	for _, cache := range []*storage.LocalStore{dst.store.Spool, dst.store.OfflineCache, dst.store.Local} {
		f, _, err := dst.store.Store.Open(ctx, hash)
		check(t, err)
		data, err := io.ReadAll(f)
		f.Close()
		check(t, err)
		if digest(data) != hash {
			t.Fatal("a stale local file hid a successfully restored original")
		}
		check(t, cache.Delete(ctx, hash))
	}
}

func TestLegacyUpgradeAndRevocations(t *testing.T) {
	ctx := t.Context()
	m, _, _ := backupFixture(t)
	check(t, m.Disconnect(ctx))
	dir := t.TempDir()
	legacy := BackupConfig{Destination: dir, Enabled: true, IntervalHours: 12}
	check(t, m.save(ctx, ConfigMetaKey, legacy))
	items, err := m.db.ListItems(ctx, db.ListItemsFilter{})
	check(t, err)
	pair, sess, err := m.db.CreatePairingSession(ctx, time.Minute)
	check(t, err)
	_, err = m.db.RequestPairing(ctx, pair, "test device", "web", "test")
	check(t, err)
	_, _, err = m.db.ApprovePairingSession(ctx, sess.ID)
	check(t, err)
	_, dev, deviceKey, err := m.db.ClaimPairingSession(ctx, sess.ID, pair)
	check(t, err)
	share, err := m.db.CreateShare(ctx, []string{items[0].ID}, "sample", "owner", time.Hour)
	check(t, err)
	token, meta, err := m.db.CreateAPIToken(ctx, "sample", []string{"*"}, "owner")
	check(t, err)
	mf := legacyFixture(t, m, dir)
	original, err := os.ReadFile(filepath.Join(ResolveBackupRoot(dir), "manifest.json"))
	check(t, err)
	if view := m.Inspect(ctx, dir); !view.Found || view.Encrypted || view.LibraryID != mf.LibraryID || !view.LegacyAvailable {
		t.Fatal("failed legacy inspection")
	}
	if m.ShouldRunScheduled(ctx) || !m.Status(ctx).LegacyAvailable {
		t.Fatal("legacy was silently scheduled")
	}
	if _, _, err := m.Run(ctx); err == nil {
		t.Fatal("plaintext writer still active")
	}
	_, err = m.db.RevokeDevice(ctx, dev.ID)
	check(t, err)
	check(t, m.db.RevokeShare(ctx, share.ID))
	check(t, m.db.RevokeAPIToken(ctx, meta.ID))
	st, err := m.Configure(ctx, Setup{BackupConfig: BackupConfig{Provider: folder, Destination: dir, Enabled: true}, KeySaved: true, RecoveryKey: m.IssueKey()})
	check(t, err)
	if !st.LegacyAvailable || !st.Encrypted {
		t.Fatal("upgrade did not preserve old point")
	}
	_, _, err = m.Run(ctx)
	check(t, err)
	_, err = m.Verify(ctx)
	check(t, err)
	got, err := os.ReadFile(filepath.Join(ResolveBackupRoot(dir), "manifest.json"))
	check(t, err)
	if !bytes.Equal(original, got) {
		t.Fatal("upgrade changed old manifest")
	}
	if _, err := m.Restore(ctx, dir, "", false); err == nil {
		t.Fatal("implicit overwrite allowed")
	}
	res, err := m.Recover(ctx, RestoreRequest{Source: Source{Path: dir, Legacy: true}, ConfirmReplace: true, Snapshot: mf.LatestSnapshot, LibraryID: mf.LibraryID})
	check(t, err)
	if !res.OK || res.RestoredBlobs != 1 || !m.db.RequireDevicePairing(ctx) {
		t.Fatal("legacy restore lost files or reset local pairing policy")
	}
	if _, err := m.db.AuthenticateDeviceSession(ctx, deviceKey); err == nil {
		t.Fatal("revoked device reactivated")
	}
	if _, err := m.db.AuthenticateToken(ctx, token); err == nil {
		t.Fatal("revoked API token reactivated")
	}
	if _, err := m.db.GetShareByToken(ctx, share.Token); err == nil {
		t.Fatal("old share reactivated")
	}
	if _, err := m.db.GetPairingSessionByToken(ctx, sess.ID, pair); err == nil {
		t.Fatal("old pairing reactivated")
	}
	if m.GetConfig(ctx).Destination != "" || m.ShouldRunScheduled(ctx) {
		t.Fatal("stale backup configuration restored")
	}
	if _, err := m.readSecret(st.KeyID); err == nil {
		t.Fatal("the old key was left active")
	}
	fresh := backupHub(t)
	res, err = fresh.Recover(ctx, RestoreRequest{Source: Source{Path: dir, Legacy: true}})
	check(t, err)
	if res.RestoredBlobs != 1 {
		t.Fatal("failed fresh legacy restore")
	}
	if _, err := fresh.db.AuthenticateDeviceSession(ctx, deviceKey); err == nil {
		t.Fatal("source device imported")
	}
	if _, err := fresh.db.AuthenticateToken(ctx, token); err == nil {
		t.Fatal("source token imported")
	}
}

func TestUnavailableVolumeAndSetupGuard(t *testing.T) {
	ctx := t.Context()
	m := backupHub(t)
	for _, path := range []string{m.cfg.DataDir, m.cfg.TempDir(), m.store.CurrentBlobDir(), filepath.Join(t.TempDir(), "absent")} {
		if _, err := m.Configure(ctx, Setup{BackupConfig: BackupConfig{Provider: folder, Destination: path}, RecoveryKey: m.IssueKey(), KeySaved: true}); err == nil {
			t.Fatal("unsafe folder accepted")
		}
	}
	drive := t.TempDir()
	req := Setup{BackupConfig: BackupConfig{Provider: folder, Destination: drive, Enabled: true}, RecoveryKey: m.IssueKey()}
	if _, err := m.Configure(ctx, req); err == nil {
		t.Fatal("unconfirmed setup")
	}
	req.KeySaved = true
	_, err := m.Configure(ctx, req)
	check(t, err)
	st, _, err := m.Run(ctx)
	check(t, err)
	check(t, os.Rename(drive, drive+"-offline"))
	t.Cleanup(func() { os.RemoveAll(drive + "-offline") })
	if _, _, err := m.Run(ctx); !errors.Is(err, errFolder) {
		t.Fatal("missing volume accepted", err)
	}
	if _, err := os.Stat(drive); !os.IsNotExist(err) {
		t.Fatal("created phantom mount point")
	}
	check(t, os.Mkdir(drive, 0700))
	failed, _, err := m.Run(ctx)
	if !errors.Is(err, errFolder) || !failed.LastSuccessAt.Equal(*st.LastSuccessAt) {
		t.Fatal("substitute drive accepted")
	}
	if entries, err := os.ReadDir(drive); err != nil || len(entries) != 0 {
		t.Fatal("wrote to substitute drive")
	}
}

func TestDeepVerificationDueAndScheduledRetry(t *testing.T) {
	ctx := t.Context()
	m, _, _ := backupFixture(t)
	c := m.GetConfig(ctx)
	c.Enabled = true
	_, err := m.SetConfig(ctx, c)
	check(t, err)
	if !m.ShouldRunScheduled(ctx) {
		t.Fatal("no first backup")
	}
	_, _, err = m.Run(ctx)
	check(t, err)
	rec := m.record(ctx, c)
	past := time.Now().Add(-time.Hour)
	rec.NextDeepVerifyAt = &past
	check(t, m.save(ctx, statusKey(c), rec))
	if !m.ShouldVerify(ctx) || m.ShouldRunScheduled(ctx) {
		t.Fatal("weekly verification not separately scheduled")
	}
	_, err = m.Verify(ctx)
	check(t, err)
	if m.ShouldVerify(ctx) {
		t.Fatal("did not reschedule verification")
	}
	rec = m.record(ctx, c)
	rec.RetryAt = &past
	rec.LastStatus = "failed"
	check(t, m.save(ctx, statusKey(c), rec))
	if !m.ShouldRunScheduled(ctx) {
		t.Fatal("backoff did not override daily schedule")
	}
	rec.LastStatus = "running"
	rec.RetryAt = nil
	check(t, m.save(ctx, statusKey(c), rec))
	fresh := NewManager(m.cfg, m.db, m.store)
	if st := fresh.Status(ctx); st.LastStatus != "failed" || st.LastError == "" || !fresh.ShouldRunScheduled(ctx) {
		t.Fatal("previous crash was not reported or retried")
	}
}

func TestDeepCheckRepairsCorruptionWithUnchangedTimestamp(t *testing.T) {
	m, dir, hash := backupFixture(t)
	ctx := t.Context()
	_, first, err := m.Run(ctx)
	check(t, err)
	name := encryptedObject(t, m, dir, first.LibraryID, "b")
	st, err := os.Stat(name)
	check(t, err)
	raw, err := os.ReadFile(name)
	check(t, err)
	raw[0] ^= 1
	check(t, os.WriteFile(name, raw, 0600))
	check(t, os.Chtimes(name, st.ModTime(), st.ModTime()))
	if _, err := m.Verify(ctx); !errors.Is(err, errIntegrity) {
		t.Fatal("deep verification relied on the timestamp")
	}
	m = NewManager(m.cfg, m.db, m.store)
	if m.Status(ctx).LastDeepVerifyError == "" {
		t.Fatal("integrity failure lost on restart")
	}
	_, _, err = m.Run(ctx)
	check(t, err)
	verified, err := m.Verify(ctx)
	check(t, err)
	if verified.LastDeepVerifyError != "" {
		t.Fatal("repaired file is still marked damaged")
	}
	if _, ok := m.store.OriginalLocalPath(hash); !ok {
		t.Fatal("damaged backup affected the original")
	}
}

func encryptedObject(t *testing.T, m *Manager, dir, library, kind string) string {
	t.Helper()
	key, err := parseKey(activeKey(t, m))
	check(t, err)
	files, err := filepath.Glob(filepath.Join(ResolveBackupRoot(dir), "encrypted", key.namespace(library)+kind+"*"))
	check(t, err)
	if len(files) != 1 {
		t.Fatal("expected one encrypted object", kind)
	}
	return files[0]
}

func TestAbsentPointPreventsOrphanSweep(t *testing.T) {
	ctx := t.Context()
	m, dir, hash := backupFixture(t)
	_, first, err := m.Run(ctx)
	check(t, err)
	name := encryptedObject(t, m, dir, first.LibraryID, "p")
	hidden := filepath.Join(t.TempDir(), "removed")
	check(t, os.Rename(name, hidden))
	items, err := m.db.ListItems(ctx, db.ListItemsFilter{})
	check(t, err)
	_, err = m.db.SoftDeleteItem(ctx, items[0].ID, "test")
	check(t, err)
	_, err = m.db.PurgeTrash(ctx, "item", items[0].ID)
	check(t, err)
	check(t, m.store.Store.Delete(ctx, hash))
	for range 2 {
		st, _, err := m.Run(ctx)
		check(t, err)
		if st.Warning == "" {
			t.Fatal("the temporarily unlisted point lost its warning")
		}
	}
	check(t, os.Rename(hidden, name))
	target := backupHub(t)
	_, err = target.Recover(ctx, RestoreRequest{Source: Source{Path: dir, RecoveryKey: activeKey(t, m)}, LibraryID: first.LibraryID, Snapshot: first.LatestSnapshot})
	check(t, err)
	if _, ok := target.store.OriginalLocalPath(hash); !ok {
		t.Fatal("the earlier original was swept")
	}
}

func TestSetupRejectsSubstitutedFolderAfterReview(t *testing.T) {
	ctx := t.Context()
	m := backupHub(t)
	drive := filepath.Join(t.TempDir(), "external")
	check(t, os.Mkdir(drive, 0700))
	req := Setup{BackupConfig: BackupConfig{Provider: folder, Destination: drive, Enabled: true}}
	review, err := m.Review(ctx, req)
	check(t, err)
	if review.ReviewID == "" {
		t.Fatal("folder identity missing")
	}
	req.ReviewID, req.LibraryID = review.ReviewID, review.LibraryID
	req.RecoveryKey, req.KeySaved = m.IssueKey(), true
	check(t, os.Rename(drive, drive+"-unplugged"))
	check(t, os.Mkdir(drive, 0700))
	if _, err := m.Configure(ctx, req); err == nil {
		t.Fatal("setup silently changed folders")
	}
	entries, err := os.ReadDir(drive)
	check(t, err)
	if len(entries) != 0 {
		t.Fatal("wrote to the wrong mount")
	}
	check(t, os.Remove(drive))
	check(t, os.Rename(drive+"-unplugged", drive))
	_, err = m.Configure(ctx, req)
	check(t, err)
}

func TestCachedArticleImagesAndMissingFavicon(t *testing.T) {
	ctx := t.Context()
	src := backupHub(t)
	ch, err := src.db.GetChannel(ctx, "general")
	check(t, err)
	item, _, err := src.db.CreateItem(ctx, db.CreateItemInput{ChannelID: ch.ID,
		ArchivedLink: &model.LinkEmbed{URL: "https://example.test/story", ArticleMarkdown: privateArticle, ArticleText: privateArticle}})
	check(t, err)
	image, _, err := src.store.Store.Put(ctx, strings.NewReader(privateMedia))
	check(t, err)
	_, err = src.db.UpdateLinkEmbedWithArticle(ctx, item.Links[0].ID, item.Links[0].URL, "example.test", "Test", "", image, digest([]byte("missing")), privateArticle, privateArticle, "ready")
	check(t, err)
	dir := t.TempDir()
	setup := encryptedSetup(t, src, dir, false)
	_, mf, err := src.Run(ctx)
	check(t, err)
	if mf.BlobCount != 1 {
		t.Fatal("cached artwork missing")
	}
	checkOpaqueFolder(t, dir)
	dst := backupHub(t)
	_, err = dst.Recover(ctx, RestoreRequest{Source: Source{Path: dir, RecoveryKey: setup.RecoveryKey}, LibraryID: mf.LibraryID, Snapshot: mf.LatestSnapshot})
	check(t, err)
	it, err := dst.db.GetItem(ctx, item.ID)
	check(t, err)
	if len(it.Links) != 1 || it.Links[0].ImageBlobHash != image || it.Links[0].FaviconHash != "" || it.Links[0].ArticleText != privateArticle {
		t.Fatal("lost archive or stale preview")
	}
	file, _, err := dst.store.Store.Open(ctx, image)
	check(t, err)
	defer file.Close()
	content, err := io.ReadAll(file)
	check(t, err)
	if string(content) != privateMedia {
		t.Fatal("artwork content changed")
	}
}

type observedSyncRoot struct {
	folderRoot
	t       *testing.T
	key     *keys
	secrets []string
	seen    map[byte]bool
}

func (d *observedSyncRoot) Rename(tmp, name string) error {
	d.t.Helper()
	if !strings.HasPrefix(tmp, "tmp-") || !objectName.MatchString(name) {
		d.t.Fatal("sync file does not have an opaque name")
	}
	f, err := d.Open(tmp)
	check(d.t, err)
	raw, err := readBlock(f)
	f.Close()
	check(d.t, err)
	assertOpaque(d.t, raw, d.secrets...)
	if _, err := d.key.open(name, raw); err != nil {
		d.t.Fatal("temporary file was not authenticated ciphertext")
	}
	d.seen[name[len(name)-65]] = true
	return d.folderRoot.Rename(tmp, name)
}

func TestSyncClientSeesOnlyCiphertextBeforeRename(t *testing.T) {
	ctx := t.Context()
	m := backupHub(t)
	lib := syntheticLibrary(t, m)
	req := encryptedSetup(t, m, t.TempDir(), true)
	c := m.GetConfig(ctx)
	repo, err := m.active(ctx, c, true, false)
	check(t, err)
	defer repo.close()
	dst := repo.dest.(*folderDestination)
	spy := &observedSyncRoot{folderRoot: dst.folderRoot, t: t, key: repo.key,
		secrets: []string{req.RecoveryKey, lib.lib, lib.hashes[privateName]}, seen: make(map[byte]bool)}
	dst.folderRoot = spy
	path := filepath.Join(m.cfg.TempDir(), "snapshot.db")
	inv, err := m.prepare(ctx, path, c, repo, &statusRecord{})
	check(t, err)
	p := point{Manifest: Manifest{LatestSnapshot: repo.blockName("p", randomID()), LibraryID: lib.lib}, inv: inv}
	check(t, repo.writeIndex(ctx, &p))
	raw, err := json.Marshal(p)
	check(t, err)
	check(t, repo.put(ctx, p.LatestSnapshot, raw, true))
	for _, kind := range []byte("bsip") {
		if !spy.seen[kind] {
			t.Fatalf("did not observe temporary %c block", kind)
		}
	}
}
