package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"

	"github.com/user1303836/wzyrm/internal/model"
)

const (
	defaultMaxJSONResponseBytes int64 = 8 * 1024 * 1024
	maxErrorSnippetBytes              = 512
)

var ErrResponseTooLarge = errors.New("response body exceeded limit")

type Client struct {
	BaseURL              string
	ExplicitURL          bool
	Token                string
	Device               string
	HTTP                 *http.Client
	MaxJSONResponseBytes int64
}

func NewClient(baseURL, token, device string) *Client {
	if end := strings.IndexAny(baseURL, "?#"); end >= 0 {
		baseURL = baseURL[:end]
	}
	trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	explicitURL := trimmed != ""
	if trimmed == "" {
		trimmed = "http://127.0.0.1:7433"
	}
	if device == "" {
		if h, err := os.Hostname(); err == nil {
			device = strings.Split(h, ".")[0]
		} else {
			device = "cli"
		}
	}
	return &Client{
		BaseURL:     trimmed,
		ExplicitURL: explicitURL,
		Token:       token,
		Device:      device,
		HTTP:        &http.Client{Timeout: 0},
	}
}

func (c *Client) doJSON(ctx context.Context, method, path string, in any, out any) error {
	return c.doJSONLimit(ctx, method, path, in, out, 0)
}

func (c *Client) doJSONLimit(ctx context.Context, method, path string, in any, out any, maxBytes int64) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, body)
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return c.sendJSONLimit(req, out, maxBytes)
}

func (c *Client) sendJSON(req *http.Request, out any) error {
	return c.sendJSONLimit(req, out, 0)
}

func (c *Client) maxJSONBytes() int64 {
	if c != nil && c.MaxJSONResponseBytes > 0 {
		return c.MaxJSONResponseBytes
	}
	return defaultMaxJSONResponseBytes
}

func truncateClientUTF8(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	end := maxBytes
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end] + "…"
}

func (c *Client) sendJSONLimit(req *http.Request, out any, maxBytes int64) error {
	if maxBytes <= 0 {
		maxBytes = c.maxJSONBytes()
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	if c.Device != "" {
		req.Header.Set("X-Device-Name", c.Device)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return err
	}
	if int64(len(raw)) > maxBytes {
		return fmt.Errorf("HTTP %d: %w (%d bytes)", resp.StatusCode, ErrResponseTooLarge, maxBytes)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || resp.StatusCode == http.StatusPartialContent {
		var apiErr struct {
			Error              string `json:"error"`
			Message            string `json:"message"`
			DeveloperPortalURL string `json:"developer_portal_url"`
		}
		if json.Unmarshal(raw, &apiErr) == nil && (apiErr.Error != "" || apiErr.Message != "") {
			detail := apiErr.Error
			if apiErr.Message != "" && apiErr.Message != apiErr.Error {
				if detail != "" {
					detail += ": " + apiErr.Message
				} else {
					detail = apiErr.Message
				}
			}
			if apiErr.DeveloperPortalURL != "" {
				detail += " (" + apiErr.DeveloperPortalURL + ")"
			}
			return fmt.Errorf("HTTP %d: %s", resp.StatusCode, truncateClientUTF8(detail, maxErrorSnippetBytes))
		}
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, truncateClientUTF8(strings.TrimSpace(string(raw)), maxErrorSnippetBytes))
	}
	if out != nil {
		return json.Unmarshal(raw, out)
	}
	return nil
}

// UploadFileChunked streams a file of arbitrary size using 8 MB chunks.
func (c *Client) UploadFileChunked(ctx context.Context, filePath string) (*model.UploadSession, error) {
	f, err := os.Open(filePath)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if st.IsDir() {
		return nil, fmt.Errorf("%s is a directory, not a file", filePath)
	}

	var sess model.UploadSession
	err = c.doJSON(ctx, http.MethodPost, "/api/v1/uploads", map[string]any{
		"filename":   filepath.Base(filePath),
		"total_size": st.Size(),
	}, &sess)
	if err != nil {
		return nil, err
	}

	if sess.ID == "" || sess.Status != "open" || sess.ReceivedBytes != 0 {
		return nil, fmt.Errorf("invalid new upload session")
	}
	route := "/api/v1/uploads/" + url.PathEscape(sess.ID)
	digest := sha256.New()
	const chunkSize = 8 * 1024 * 1024
	buf := make([]byte, chunkSize)
	var offset int64
	for {
		n, rerr := f.Read(buf)
		if n > 0 {
			req, err := http.NewRequestWithContext(ctx, http.MethodPatch, c.BaseURL+route, bytes.NewReader(buf[:n]))
			if err != nil {
				return nil, err
			}
			req.Header.Set("X-Upload-Offset", strconv.FormatInt(offset, 10))
			var progress model.UploadSession
			if err := c.sendJSON(req, &progress); err != nil {
				// The hub can commit the chunk before the socket drops.
				var networkErr *url.Error
				if ctx.Err() != nil || !errors.As(err, &networkErr) && !errors.Is(err, io.ErrUnexpectedEOF) {
					return nil, err
				}
				if check := c.doJSON(ctx, http.MethodGet, route, nil, &progress); check != nil {
					return nil, fmt.Errorf("chunk upload failed: %w (checking progress: %v)", err, check)
				}
			}
			offset += int64(n)
			if progress.ID != sess.ID || progress.Status != "open" || progress.ReceivedBytes != offset {
				return nil, fmt.Errorf("hub did not confirm upload through byte %d", offset)
			}
			digest.Write(buf[:n])
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return nil, rerr
		}
	}

	current, err := os.Stat(filePath)
	if err != nil || !os.SameFile(st, current) || !st.ModTime().Equal(current.ModTime()) ||
		st.Size() != current.Size() || offset != st.Size() {
		return nil, fmt.Errorf("source changed while uploading")
	}
	var complete model.UploadSession
	if err := c.doJSON(ctx, http.MethodPost, route+"/complete", nil, &complete); err != nil {
		return nil, err
	}
	if complete.ID != sess.ID || complete.Status != "complete" || complete.ReceivedBytes != offset ||
		!strings.EqualFold(complete.SHA256, hex.EncodeToString(digest.Sum(nil))) {
		return nil, fmt.Errorf("hub did not confirm the uploaded file and checksum")
	}
	return &complete, nil
}

func (c *Client) DownloadAttachment(ctx context.Context, att model.Attachment, dstDir string) (string, error) {
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		return "", err
	}
	used := make(map[string]bool)
	for {
		name := uniqueExportFilename(att.Filename, att.ID, used)
		path := filepath.Join(dstDir, name)
		reserved, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if os.IsExist(err) {
			continue
		}
		if err != nil {
			return "", err
		}
		if err := reserved.Close(); err != nil {
			_ = os.Remove(path)
			return "", err
		}
		saved, err := c.DownloadAttachmentAs(ctx, att, dstDir, name)
		if err != nil {
			_ = os.Remove(path)
		}
		return saved, err
	}
}

func (c *Client) DownloadAttachmentAs(ctx context.Context, att model.Attachment, dstDir, filename string) (string, error) {
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+att.ContentURL, nil)
	if err != nil {
		return "", err
	}
	q := req.URL.Query()
	q.Set("download", "1")
	req.URL.RawQuery = q.Encode()
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download failed: HTTP %d", resp.StatusCode)
	}
	outName := filepath.Base(strings.TrimSpace(filename))
	if outName == "" || outName == "." || outName == ".." {
		outName = "attachment"
	}
	outPath := filepath.Join(dstDir, outName)
	f, err := os.CreateTemp(dstDir, ".wzyrm-download-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	digest := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(f, digest), resp.Body)
	closeErr := f.Close()
	if copyErr != nil {
		return "", copyErr
	}
	if closeErr != nil {
		return "", closeErr
	}
	if att.StorageMode != "linked" {
		if att.SizeBytes > 0 && n != att.SizeBytes {
			return "", fmt.Errorf("downloaded %d bytes, expected %d", n, att.SizeBytes)
		}
		if att.BlobHash != "" && !strings.EqualFold(hex.EncodeToString(digest.Sum(nil)), att.BlobHash) {
			return "", fmt.Errorf("download checksum mismatch")
		}
	}
	if err := os.Rename(f.Name(), outPath); err != nil {
		return "", err
	}
	return outPath, nil
}

func (c *Client) WatchEvents(ctx context.Context, channelSlug string, sinceSeq int64, onEvent func(raw []byte)) error {
	u, err := url.Parse(c.BaseURL + "/api/v1/events")
	if err != nil {
		return err
	}
	if u.Scheme == "https" {
		u.Scheme = "wss"
	} else {
		u.Scheme = "ws"
	}
	q := u.Query()
	if channelSlug != "" {
		q.Set("channels", strings.TrimPrefix(channelSlug, "#"))
	}
	if sinceSeq >= 0 {
		q.Set("since_seq", strconv.FormatInt(sinceSeq, 10))
	}
	if c.Token != "" {
		q.Set("token", c.Token)
	}
	u.RawQuery = q.Encode()

	dialCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	conn, _, err := websocket.Dial(dialCtx, u.String(), nil)
	cancel()
	if err != nil {
		return err
	}
	defer conn.CloseNow()

	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			return err
		}
		onEvent(data)
	}
}
