package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/model"
	"github.com/user1303836/wzyrm/internal/storage"
)

type incomingFile struct {
	part      *multipart.FileHeader
	session   *model.UploadSession
	localPath string
}

func multipartFiles(form *multipart.Form) []incomingFile {
	var files []incomingFile
	// Capture receipts depend on a stable file order, even across different form fields.
	fields := make([]string, 0, len(form.File))
	for field := range form.File {
		fields = append(fields, field)
	}
	slices.Sort(fields)
	for _, field := range fields {
		for _, part := range form.File[field] {
			files = append(files, incomingFile{part: part})
		}
	}
	return files
}

func (f incomingFile) input() db.CreateAttachmentInput {
	var a db.CreateAttachmentInput
	switch {
	case f.part != nil:
		a.Filename, a.MimeType = f.part.Filename, f.part.Header.Get("Content-Type")
	case f.session != nil:
		u := f.session
		a.UploadID, a.Filename, a.MimeType = u.ID, u.Filename, u.MimeType
		a.BlobHash, a.SizeBytes = u.SHA256, u.ReceivedBytes
	default:
		a.Filename = filepath.Base(f.localPath)
	}
	a.Kind, a.MimeType = storage.ClassifyAttachment(a.Filename, a.MimeType)
	return a
}

func (s *Server) stagedUpload(u *model.UploadSession) bool {
	if u == nil || filepath.Dir(u.TempPath) != s.store.TempDir || !strings.HasPrefix(filepath.Base(u.TempPath), "upload-") {
		return false
	}
	st, err := os.Lstat(u.TempPath)
	return err == nil && st.Mode().IsRegular()
}

func (s *Server) openIncoming(ctx context.Context, f incomingFile) (io.ReadCloser, error) {
	switch {
	case f.part != nil:
		return f.part.Open()
	case f.session != nil:
		if f.session.TempPath != "" {
			if !s.stagedUpload(f.session) {
				return nil, os.ErrNotExist
			}
			return os.Open(f.session.TempPath)
		}
		// Sessions completed before the first binding already live in the managed store.
		src, _, err := s.store.Store.Open(ctx, f.session.SHA256)
		return src, err
	default:
		return os.Open(f.localPath)
	}
}

// Keep the request name and hash unchanged for receipt checks. The final disk name
// is assigned only when the item transaction publishes a staged file.
func (s *Server) stageIncoming(ctx context.Context, f incomingFile, a *db.CreateAttachmentInput, root *os.Root) error {
	if root == nil && f.localPath != "" {
		var err error
		a.BlobHash, a.SizeBytes, a.StorageMode, err = s.store.Store.PutFromFile(ctx, f.localPath, s.store.EnableCoWClone)
		if err != nil {
			log.Printf("ingest local file: %v", err)
			return fmt.Errorf("%w: Could not read the local file on the hub.", db.ErrInvalidInput)
		}
		return nil
	}
	if root == nil && f.session != nil && f.session.TempPath == "" {
		return nil
	}
	src, err := s.openIncoming(ctx, f)
	if err != nil {
		log.Printf("open upload: %v", err)
		return fmt.Errorf("%w: Could not read the file. Upload it again.", db.ErrInvalidInput)
	}
	defer src.Close()
	if root != nil {
		a.StagedFile, err = storage.StageFolderFile(ctx, root, src)
		if err != nil {
			return err
		}
		a.BlobHash, a.SizeBytes = a.StagedFile.Hash, a.StagedFile.Size
		a.StorageMode, a.StorageBackend = "linked", "local"
	} else {
		a.BlobHash, a.SizeBytes, err = s.store.Store.Put(ctx, src)
		if err != nil {
			log.Printf("store upload: %v", err)
			return errors.New("Could not save the file. Check storage on the hub and try again.")
		}
	}
	if u := f.session; u != nil && (a.BlobHash != u.SHA256 || a.SizeBytes != u.ReceivedBytes) {
		return fmt.Errorf("%w: Upload changed. Upload the file again.", db.ErrConflict)
	}
	return nil
}

type uploadBatch struct {
	files     []incomingFile
	inputs    []db.CreateAttachmentInput
	root      *os.Root
	committed bool
}

func newUploadBatch(files []incomingFile) *uploadBatch {
	b := &uploadBatch{files: files, inputs: make([]db.CreateAttachmentInput, len(files))}
	for i, file := range files {
		b.inputs[i] = file.input()
	}
	return b
}

func (s *Server) stageBatch(ctx context.Context, batch *uploadBatch, folder storage.ChannelFolder) error {
	if folder.Path != "" {
		root, err := s.store.OpenChannelFolder(folder)
		if err != nil {
			return err
		}
		batch.root = root
	}
	for i, file := range batch.files {
		a := &batch.inputs[i]
		a.UploadFolder = &folder
		a.StorageMode, a.StorageBackend = "managed", s.store.Store.BackendName()
		if err := s.stageIncoming(ctx, file, a, batch.root); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) finishBatch(b *uploadBatch) {
	for i, file := range b.files {
		if staged := b.inputs[i].StagedFile; staged != nil {
			staged.Finish(b.committed)
		}
		if b.committed && s.stagedUpload(file.session) {
			_ = os.Remove(file.session.TempPath)
		}
	}
	if b.root != nil {
		b.root.Close()
	}
}

func (s *Server) retryConsumedUploads(ctx context.Context, in db.CreateItemInput, digest func(string) []byte) (*model.Item, error) {
	ids, err := s.db.ChannelLineageIDs(ctx, in.ChannelID)
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		in.UploadRequestDigest = digest(id)
		var item *model.Item
		item, err = s.db.RetryConsumedUploads(ctx, in)
		if !errors.Is(err, db.ErrConflict) {
			return item, err
		}
	}
	return nil, err
}

func (s *Server) retryFileCapture(ctx context.Context, in *db.CreateItemInput, files []incomingFile) (*model.Item, error) {
	if exists, err := s.db.HasCaptureReceipt(ctx, in.ActorID, in.CaptureID); err != nil || !exists {
		return nil, err
	}
	var managed []string
	for i, file := range files {
		if file.session != nil {
			if file.session.TempPath == "" {
				managed = append(managed, file.session.ID)
			}
			continue
		}
		src, err := s.openIncoming(ctx, file)
		if err != nil {
			return nil, fmt.Errorf("%w: Could not read the file.", db.ErrInvalidInput)
		}
		h := sha256.New()
		_, err = io.Copy(h, src)
		src.Close()
		if err != nil {
			return nil, fmt.Errorf("%w: Could not read the file.", db.ErrInvalidInput)
		}
		in.Attachments[i].BlobHash = hex.EncodeToString(h.Sum(nil))
	}
	if len(managed) == 0 {
		return s.db.PrepareCapture(ctx, in)
	}
	defer s.store.BeginRemoval()()
	item, err := s.db.PrepareCapture(ctx, in)
	if item == nil && !errors.Is(err, db.ErrCaptureDeleted) {
		return nil, err
	}
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	orphans, cleanupErr := s.db.ConsumeReplayedUploads(cleanup, *in, managed)
	if cleanupErr != nil {
		return nil, cleanupErr
	}
	for _, hash := range orphans {
		if e := s.store.Store.Delete(cleanup, hash); e != nil && !os.IsNotExist(e) {
			log.Printf("clean up replayed upload: %v", e)
		}
	}
	return item, err
}

func (s *Server) createUploadedItem(w http.ResponseWriter, r *http.Request, auth AuthInfo, in db.CreateItemInput, files []incomingFile) (*model.Item, int) {
	if len(files) == 0 {
		if len(in.Attachments) > 0 {
			defer s.store.BeginIngest()()
		}
		return s.createItem(w, r, auth, in)
	}
	ctx := r.Context()
	if len(in.CaptureID) > 128 {
		mapDBError(w, db.ErrInvalidInput)
		return nil, 0
	}
	if in.CaptureID != "" {
		defer s.lockUpload("capture:" + in.ActorID + "\x00" + in.CaptureID)()
	}
	batch := newUploadBatch(files)
	in.Attachments = append(batch.inputs, in.Attachments...)
	batch.inputs = in.Attachments[:len(files)]
	if in.CaptureID != "" {
		previous, err := s.retryFileCapture(ctx, &in, files)
		if previous != nil || errors.Is(err, db.ErrCaptureDeleted) {
			batch.committed = true
			s.finishBatch(batch)
		}
		if err != nil {
			mapDBError(w, err)
			return nil, 0
		}
		if previous != nil {
			return previous, http.StatusOK
		}
	}
	defer s.store.BeginIngest()()
	defer s.finishBatch(batch)
	folder, err := s.db.UploadFolder(ctx, in)
	if err == nil {
		err = s.stageBatch(ctx, batch, folder)
	}
	if err != nil {
		mapDBError(w, err)
		return nil, 0
	}
	item, status := s.createItem(w, r, auth, in)
	batch.committed = status == http.StatusCreated
	return item, status
}
