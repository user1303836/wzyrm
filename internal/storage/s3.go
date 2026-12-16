package storage

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/user1303836/wzyrm/internal/config"
)

// S3Store implements BlobStore against any S3-compatible object store
// (Cloudflare R2, Backblaze B2, AWS S3, MinIO) backed by a local read-through hot cache.
type S3Store struct {
	cfg    config.S3Config
	cache  *LocalStore
	client *http.Client
}

func NewS3Store(cfg config.S3Config, localCache *LocalStore) (*S3Store, error) {
	if cfg.Endpoint == "" || cfg.Bucket == "" {
		return nil, fmt.Errorf("s3 storage requires endpoint and bucket")
	}
	if cfg.AccessKeyID == "" || cfg.SecretAccessKey == "" {
		return nil, fmt.Errorf("s3 storage requires access_key_id and secret_access_key")
	}
	if cfg.Region == "" {
		cfg.Region = "auto"
	}
	return &S3Store{
		cfg:   cfg,
		cache: localCache,
		client: &http.Client{
			Timeout: 0, // streaming uploads/downloads managed via context
		},
	}, nil
}

func (s *S3Store) BackendName() string { return "s3" }

func (s *S3Store) normalizeHash(hash string) (string, error) {
	if _, err := s.cache.BlobPath(hash); err != nil {
		return "", ErrBlobNotFound
	}
	return strings.ToLower(strings.TrimSpace(hash)), nil
}

func (s *S3Store) objectKey(hash string) string {
	prefix := strings.Trim(s.cfg.Prefix, "/")
	key := path.Join(hash[0:2], hash[2:4], hash)
	if prefix != "" {
		return prefix + "/" + key
	}
	return key
}

func (s *S3Store) objectURL(hash string) (string, error) {
	h, err := s.normalizeHash(hash)
	if err != nil {
		return "", err
	}
	u, err := url.Parse(strings.TrimRight(s.cfg.Endpoint, "/"))
	if err != nil {
		return "", err
	}
	key := s.objectKey(h)
	if s.cfg.ForcePathStyle {
		u.Path = "/" + path.Join(s.cfg.Bucket, key)
	} else {
		u.Host = s.cfg.Bucket + "." + u.Host
		u.Path = "/" + key
	}
	return u.String(), nil
}

func (s *S3Store) LocalPath(hash string) (string, bool) {
	return s.cache.LocalPath(hash)
}

func (s *S3Store) Put(ctx context.Context, r io.Reader) (string, int64, error) {
	hash, size, err := s.cache.Put(ctx, r)
	if err != nil {
		return "", 0, err
	}
	if err := s.uploadFromCache(ctx, hash, size); err != nil {
		return "", 0, err
	}
	return hash, size, nil
}

func (s *S3Store) PutFromFile(ctx context.Context, srcPath string, allowCoW bool) (string, int64, string, error) {
	hash, size, mode, err := s.cache.PutFromFile(ctx, srcPath, allowCoW)
	if err != nil {
		return "", 0, "", err
	}
	if err := s.uploadFromCache(ctx, hash, size); err != nil {
		return "", 0, "", err
	}
	return hash, size, mode, nil
}

func (s *S3Store) uploadFromCache(ctx context.Context, hash string, size int64) error {
	if remoteSize, err := s.headRemote(ctx, hash); err == nil && remoteSize == size {
		return nil
	}
	return s.writeRemote(ctx, hash, size)
}

func (s *S3Store) writeRemote(ctx context.Context, hash string, size int64) error {
	lp, ok := s.cache.LocalPath(hash)
	if !ok {
		return ErrBlobNotFound
	}
	f, err := os.Open(lp)
	if err != nil {
		return err
	}
	defer f.Close()

	objURL, err := s.objectURL(hash)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, objURL, f)
	if err != nil {
		return err
	}
	req.ContentLength = size
	req.Header.Set("Content-Type", "application/octet-stream")
	s.signV4(req, hash) // payload SHA-256 is already the blob hash!

	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("s3 PUT %s failed (%d): %s", hash[:8], resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return nil
}

func (s *S3Store) headRemote(ctx context.Context, hash string) (int64, error) {
	objURL, err := s.objectURL(hash)
	if err != nil {
		return 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, objURL, nil)
	if err != nil {
		return 0, err
	}
	s.signV4(req, emptySHA256)
	resp, err := s.client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return 0, ErrBlobNotFound
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return 0, fmt.Errorf("s3 HEAD failed (%d)", resp.StatusCode)
	}
	sz, err := strconv.ParseInt(resp.Header.Get("Content-Length"), 10, 64)
	if err != nil || sz < 0 {
		return 0, fmt.Errorf("s3 HEAD returned an invalid content length")
	}
	return sz, nil
}

func (s *S3Store) Open(ctx context.Context, hash string) (ReadSeekCloser, int64, error) {
	h, err := s.normalizeHash(hash)
	if err != nil {
		return nil, 0, err
	}
	// 1. Check local hot cache first
	if rsc, sz, err := s.cache.Open(ctx, h); err == nil {
		return rsc, sz, nil
	}
	// 2. Pull through from S3 into local hot cache for fast seeking & subsequent hits
	objURL, err := s.objectURL(h)
	if err != nil {
		return nil, 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, objURL, nil)
	if err != nil {
		return nil, 0, err
	}
	s.signV4(req, emptySHA256)
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, 0, ErrBlobNotFound
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, 0, fmt.Errorf("s3 GET failed (%d)", resp.StatusCode)
	}
	if _, _, err := s.cache.putStream(resp.Body, s.cache.TempDir, h); err != nil {
		return nil, 0, err
	}
	return s.cache.Open(ctx, h)
}

func (s *S3Store) Stat(ctx context.Context, hash string) (int64, error) {
	h, err := s.normalizeHash(hash)
	if err != nil {
		return 0, err
	}
	if sz, err := s.cache.Stat(ctx, h); err == nil {
		return sz, nil
	}
	return s.headRemote(ctx, h)
}

func (s *S3Store) Delete(ctx context.Context, hash string) error {
	h, err := s.normalizeHash(hash)
	if err != nil {
		return err
	}
	_ = s.cache.Delete(ctx, h)
	objURL, err := s.objectURL(h)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, objURL, nil)
	if err != nil {
		return err
	}
	s.signV4(req, emptySHA256)
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound || (resp.StatusCode >= 200 && resp.StatusCode < 300) {
		return nil
	}
	return fmt.Errorf("s3 DELETE failed (%d)", resp.StatusCode)
}

// --- Minimal AWS Signature Version 4 ---

const emptySHA256 = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"

func (s *S3Store) signV4(req *http.Request, payloadHash string) {
	now := time.Now().UTC()
	amzDate := now.Format("20060102T150405Z")
	dateStamp := now.Format("20060102")

	req.Header.Set("Host", req.URL.Host)
	req.Header.Set("x-amz-date", amzDate)
	req.Header.Set("x-amz-content-sha256", payloadHash)

	headers := map[string]string{
		"host":                 req.URL.Host,
		"x-amz-content-sha256": payloadHash,
		"x-amz-date":           amzDate,
	}
	keys := make([]string, 0, len(headers))
	for k := range headers {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var canonHeaders strings.Builder
	for _, k := range keys {
		canonHeaders.WriteString(k)
		canonHeaders.WriteByte(':')
		canonHeaders.WriteString(strings.TrimSpace(headers[k]))
		canonHeaders.WriteByte('\n')
	}
	signedHeaders := strings.Join(keys, ";")

	canonURI := req.URL.EscapedPath()
	if canonURI == "" {
		canonURI = "/"
	}
	canonReq := strings.Join([]string{
		req.Method,
		canonURI,
		req.URL.RawQuery,
		canonHeaders.String(),
		signedHeaders,
		payloadHash,
	}, "\n")

	crSum := sha256.Sum256([]byte(canonReq))
	scope := fmt.Sprintf("%s/%s/s3/aws4_request", dateStamp, s.cfg.Region)
	stringToSign := strings.Join([]string{
		"AWS4-HMAC-SHA256",
		amzDate,
		scope,
		hex.EncodeToString(crSum[:]),
	}, "\n")

	kDate := hmacSHA256([]byte("AWS4"+s.cfg.SecretAccessKey), dateStamp)
	kRegion := hmacSHA256(kDate, s.cfg.Region)
	kService := hmacSHA256(kRegion, "s3")
	kSigning := hmacSHA256(kService, "aws4_request")
	sig := hex.EncodeToString(hmacSHA256(kSigning, stringToSign))

	auth := fmt.Sprintf("AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		s.cfg.AccessKeyID, scope, signedHeaders, sig)
	req.Header.Set("Authorization", auth)
}

func hmacSHA256(key []byte, data string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(data))
	return mac.Sum(nil)
}
