package backup

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/user1303836/wzyrm/internal/version"
)

func (m *Manager) Run(ctx context.Context) (BackupStatus, *Manifest, error) {
	return m.execute(ctx, false, nil)
}

func (m *Manager) Verify(ctx context.Context) (BackupStatus, error) {
	st, _, err := m.execute(ctx, true, nil)
	return st, err
}

func (m *Manager) RunScheduled(ctx context.Context, notify func(BackupStatus)) {
	verify := !m.ShouldRunScheduled(ctx)
	if verify && !m.ShouldVerify(ctx) {
		return
	}
	st, _, _ := m.execute(ctx, verify, notify)
	notify(st)
}

func (m *Manager) execute(ctx context.Context, verify bool, notify func(BackupStatus)) (BackupStatus, *Manifest, error) {
	op, done, err := m.begin(ctx, "checking")
	if err != nil {
		return m.Status(ctx), nil, err
	}
	defer done()
	c := m.GetConfig(ctx)
	rec := m.record(ctx, c)
	if notify != nil && !c.Enabled {
		return rec.BackupStatus, nil, nil
	}
	if c.KeyID == "" {
		return rec.BackupStatus, nil, errSetup
	}
	started := time.Now().UTC()
	previous := rec.BackupStatus
	saveFailure := func(err error) (BackupStatus, *Manifest, error) {
		if verify {
			previous.LastDeepVerifyAttemptAt, previous.LastDeepVerifyError = &started, err.Error()
		} else {
			previous.LastAttemptAt, previous.LastStatus, previous.LastError = &started, "failed", err.Error()
		}
		return previous, nil, err
	}
	if verify {
		rec.LastDeepVerifyAttemptAt, rec.Verifying = &started, true
	} else {
		if rec.Verifying {
			rec.Verifying = false
			rec.LastDeepVerifyError = "The previous integrity check was interrupted."
		}
		rec.LastAttemptAt, rec.LastStatus = &started, "running"
	}
	if err := m.save(ctx, statusKey(c), rec); err != nil {
		return saveFailure(err)
	}
	if notify != nil {
		notify(m.Status(ctx))
	}
	mf, err := m.transfer(op, c, &rec, verify)
	now := time.Now().UTC()
	if err != nil && op.Err() != nil {
		err = errInterrupted
	}
	if verify {
		rec.Verifying = false
		if err != nil {
			rec.VerifyFailures++
			rec.LastDeepVerifyError, rec.NextDeepVerifyAt = err.Error(), retryTime(now, rec.VerifyFailures)
		} else {
			rec.VerifyFailures, rec.LastDeepVerifyError, rec.Suspect = 0, "", ""
			rec.LastDeepVerifyAt, rec.LastVerifiedAt = &now, &now
			rec.NextDeepVerifyAt = nil
		}
	} else if err != nil {
		rec.LastStatus, rec.LastError = "failed", err.Error()
		rec.Failures++
		rec.RetryAt = retryTime(now, rec.Failures)
	} else {
		rec.Failures, rec.LastError, rec.LastStatus, rec.RetryAt = 0, "", "ok", nil
		rec.LastSuccessAt, rec.LastRunAt, rec.Pending = &now, &now, ""
		rec.ProtectedItems, rec.ProtectedBlobs, rec.ProtectedBytes = mf.Coverage.Items, mf.BlobCount, mf.TotalBytes
		rec.Coverage, rec.LastVerifiedAt = mf.Coverage, &now
		rec.VerificationLevel = "folder_verified"
		if c.Provider != folder {
			rec.VerificationLevel = "cloud_verified"
		}
	}
	if err == nil && rec.NextDeepVerifyAt == nil {
		next := now.Add(7 * 24 * time.Hour)
		rec.NextDeepVerifyAt = &next
	}
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if saveErr := m.save(saveCtx, statusKey(c), rec); saveErr != nil {
		return saveFailure(saveErr)
	}
	return rec.BackupStatus, mf, err
}

func retryTime(now time.Time, failures int) *time.Time {
	retry := now.Add(min(5*time.Minute<<min(max(failures-1, 0), 4), time.Hour))
	return &retry
}

func (m *Manager) active(ctx context.Context, c BackupConfig, write, cache bool) (*repository, error) {
	lib, err := m.db.LibraryID(ctx)
	if err != nil || lib != c.LibraryID {
		return nil, errSnapshot
	}
	secret, err := m.readSecret(c.KeyID)
	if err != nil {
		return nil, err
	}
	key, err := parseKey(secret.Key)
	if err != nil {
		return nil, err
	}
	var dest Destination
	if c.Provider == folder {
		path, folderErr := m.checkFolder(c.Destination)
		if folderErr != nil {
			return nil, folderErr
		}
		if path != c.Destination {
			return nil, errFolder
		}
		dest, err = openFolder(c.Root, c.KeyID)
	} else {
		if secret.Cloud.ID != c.Destination || secret.Cloud.Provider != c.Provider {
			return nil, errAccount
		}
		dest, err = m.oauth.destination(ctx, secret.Cloud, write, func(account cloudAccount) error {
			secret.Cloud = account
			return m.writeSecret(c.KeyID, secret)
		})
	}
	if err != nil {
		return nil, err
	}
	dir := ""
	if cache {
		dir = m.cfg.DataDir
	}
	return openRepository(ctx, dest, key, lib, dir)
}

func (m *Manager) transfer(ctx context.Context, c BackupConfig, rec *statusRecord, verify bool) (*Manifest, error) {
	repo, err := m.active(ctx, c, !verify, !verify && rec.Pending == "" && rec.LastDeepVerifyError == "")
	if err != nil {
		return nil, err
	}
	defer repo.close()
	points, damaged, err := repo.points(ctx)
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp(m.cfg.TempDir(), "backup-")
	if err != nil {
		return nil, errSpace
	}
	defer os.RemoveAll(dir)
	var absent []string
	for _, name := range rec.Retained {
		if _, ok := repo.objects[name]; !ok {
			damaged = true
			absent = append(absent, name)
		}
	}
	verified := make(map[string]fileRecord)
	var incomplete bool
	var pending *point
	for i := len(points) - 1; i >= 0; i-- {
		p := &points[i]
		if err := repo.loadIndex(ctx, p); err != nil {
			if verify || (!errors.Is(err, errMissing) && !errors.Is(err, errIntegrity)) {
				return nil, err
			}
			damaged = true
			continue
		}
		repo.remember(*p)
		if !repo.complete(*p, false) {
			incomplete = true
			continue
		}
		if !verify && i == 0 && rec.Pending == p.LatestSnapshot {
			seq, err := m.db.LatestSeq(ctx)
			if err != nil {
				return nil, errState
			}
			// A retry must still capture edits and coverage changes since the lost response.
			if seq == p.inv.Seq && (!c.IncludeLinkedOriginals || p.Coverage.LinkedExcluded == 0) &&
				(c.IncludeLinkedOriginals || p.Coverage.LinkedIncluded == 0) && m.linkedUnchanged(ctx, *p) {
				pending = p
			}
		}
		if verify || pending == p {
			if err := m.verifyPoint(ctx, repo, *p, dir, verified); err != nil {
				if repo.suspect != "" {
					rec.Suspect = repo.suspect
				}
				if verify || !errors.Is(err, errIntegrity) {
					return nil, err
				}
				pending = nil
			}
		}
	}
	if verify {
		if damaged || incomplete || len(points) == 0 {
			return nil, errMissing
		}
		return &points[0].Manifest, nil
	}
	if pending == nil {
		delete(repo.trusted, rec.Suspect)
		inv, err := m.prepare(ctx, filepath.Join(dir, "snapshot.db"), c, repo, rec)
		if err != nil {
			return nil, err
		}
		p := point{Manifest: Manifest{LibraryID: c.LibraryID, LibraryName: hostName(), CreatedAt: time.Now().UTC(),
			LatestSnapshot: repo.blockName("p", randomID()), DBSHA256: inv.Database.Sum, BlobCount: int64(len(inv.Originals)),
			Version: version.Normalized(), Coverage: rec.Coverage}, DBSize: inv.Database.Size, Serial: 1, inv: inv}
		if len(points) > 0 {
			p.Serial = points[0].Serial + 1
		}
		for _, f := range inv.Originals {
			p.TotalBytes += f.Size
		}
		m.advance("publishing", 0, 0)
		if err := repo.writeIndex(ctx, &p); err != nil {
			return nil, err
		}
		if err := repo.refresh(ctx, p); err != nil {
			return nil, err
		}
		raw, err := json.Marshal(p)
		if err != nil {
			return nil, errIntegrity
		}
		// The provider may commit the point and lose the response. Verify that
		// exact point on retry before deciding to publish another one.
		rec.Pending = p.LatestSnapshot
		if err := m.save(ctx, statusKey(c), rec); err != nil {
			return nil, err
		}
		if err := repo.put(ctx, p.LatestSnapshot, raw, true); err != nil {
			return nil, err
		}
		published := repo.objects[p.LatestSnapshot]
		if err := repo.refresh(ctx, p); err != nil {
			return nil, err
		}
		if repo.objects[p.LatestSnapshot] != published {
			return nil, errMissing
		}
		points = append([]point{p}, points...)
	}
	m.advance("retention", 0, 0)
	rec.Warning = ""
	rec.Retained = absent
	for i, p := range points {
		if !damaged && i >= KeepSnapshots {
			break
		}
		rec.Retained = append(rec.Retained, p.LatestSnapshot)
	}
	if damaged {
		rec.Warning = "An older recovery point is missing or damaged. Cleanup was skipped."
	} else {
		// Persist the survivor set before retiring any point. A delete can
		// succeed even when its response is lost or the hub stops.
		if len(points) > KeepSnapshots {
			if err := m.save(ctx, statusKey(c), rec); err != nil {
				return nil, err
			}
		}
		if err := repo.prune(ctx, &points); errors.Is(err, errMissing) {
			rec.Warning = "An older recovery point is incomplete. Check the backup location."
		} else if err != nil {
			rec.Warning = "The backup was saved. Cleanup will retry after the next backup."
		}
	}
	rec.DatabaseBytes = points[0].DBSize
	rec.SnapshotsCount = len(points)
	return &points[0].Manifest, nil
}

func (r *repository) references(p point, visit func(string, int64, string) bool) bool {
	check := func(kind string, f fileRecord) bool {
		for i, b := range f.Blocks {
			if !visit(r.blockName(kind, b.Sum), f.blockSize(i)+overhead, b.Revision) {
				return false
			}
		}
		return true
	}
	if !check("s", p.inv.Database) {
		return false
	}
	for _, f := range p.inv.Originals {
		if !check("b", f) {
			return false
		}
	}
	for i := int64(0); i*blockSize < p.IndexSize; i++ {
		name := r.indexName(p, i)
		if !visit(name, min(blockSize, p.IndexSize-i*blockSize)+overhead, r.trusted[name]) {
			return false
		}
	}
	return true
}

func (r *repository) complete(p point, exact bool) bool {
	return r.references(p, func(name string, size int64, rev string) bool {
		o, ok := r.objects[name]
		return ok && o.Size == size && (!exact || (rev != "" && o.Revision == rev))
	})
}

func (r *repository) refresh(ctx context.Context, p point) error {
	objects, err := r.dest.List(ctx)
	if err != nil {
		return err
	}
	r.objects = objects
	if !r.complete(p, true) {
		return errMissing
	}
	return nil
}

// One hub issues each key and serializes all writes to that namespace. Retire
// descriptors first. An interrupted sweep can leak space, never a live block.
func (r *repository) prune(ctx context.Context, points *[]point) error {
	retained := (*points)[:min(len(*points), KeepSnapshots)]
	keep := map[string]bool{}
	for _, p := range retained {
		if _, ok := r.objects[p.LatestSnapshot]; !ok || !r.complete(p, false) {
			return errMissing
		}
		keep[p.LatestSnapshot] = true
		r.references(p, func(name string, _ int64, _ string) bool {
			keep[name] = true
			return true
		})
	}
	for name := range r.objects {
		if strings.HasPrefix(name, r.namespace+"p") && !slices.ContainsFunc(*points, func(p point) bool { return p.LatestSnapshot == name }) {
			return errIntegrity
		}
	}
	for len(*points) > KeepSnapshots {
		last := len(*points) - 1
		name := (*points)[last].LatestSnapshot
		if err := r.dest.Delete(ctx, r.objects[name]); err != nil {
			return err
		}
		delete(r.objects, name)
		*points = (*points)[:last]
	}
	for name, o := range r.objects {
		if objectName.MatchString(name) && strings.HasPrefix(name, r.namespace) && !keep[name] {
			if err := r.dest.Delete(ctx, o); err != nil {
				return err
			}
			delete(r.objects, name)
		}
	}
	if r.cache != nil {
		active := make(map[string]bool)
		for name, o := range r.objects {
			if strings.HasPrefix(name, r.namespace+"i") || strings.HasPrefix(name, r.namespace+"p") {
				active[r.cacheName(o)] = true
			}
		}
		entries, _ := os.ReadDir(r.cache.Name())
		for _, entry := range entries {
			if hashID.MatchString(entry.Name()) && !active[entry.Name()] {
				_ = r.cache.Remove(entry.Name())
			}
		}
	}
	return nil
}
