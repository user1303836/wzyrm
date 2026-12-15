package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
)

func HashLinkedFile(ctx context.Context, path string, size int64) (string, error) {
	return copyLinkedFile(ctx, path, size, io.Discard)
}

func copyLinkedFile(ctx context.Context, path string, size int64, dst io.Writer) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	src, err := os.Open(path)
	if err != nil {
		return "", ErrSourceOffline
	}
	defer src.Close()
	stop := context.AfterFunc(ctx, func() { src.Close() })
	defer stop()
	info, err := src.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() != size {
		return "", ErrBlobNotFound
	}
	digest := sha256.New()
	if n, err := io.Copy(io.MultiWriter(digest, dst), io.LimitReader(src, size+1)); err != nil || n != size {
		return "", ErrBlobNotFound
	}
	return hex.EncodeToString(digest.Sum(nil)), ctx.Err()
}

// Serve only verified bytes. Seeking the original after hashing would race an external editor.
func OpenLinkedSnapshot(ctx context.Context, path string, size int64, hash string) (ReadSeekCloser, error) {
	f, err := os.CreateTemp("", "wzyrm-share-*")
	if err != nil {
		return nil, err
	}
	// Unlink immediately where supported, otherwise remove the file on close.
	var tmp ReadSeekCloser = f
	if os.Remove(f.Name()) != nil {
		tmp = &linkedSnapshot{f}
	}
	sum, err := copyLinkedFile(ctx, path, size, f)
	if err == nil && sum != hash {
		err = ErrBlobNotFound
	}
	if err == nil {
		_, err = tmp.Seek(0, io.SeekStart)
	}
	if err != nil {
		tmp.Close()
		return nil, err
	}
	return tmp, nil
}

type linkedSnapshot struct{ *os.File }

func (f *linkedSnapshot) Close() error {
	err := f.File.Close()
	os.Remove(f.Name())
	return err
}
