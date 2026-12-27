package xdl

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/media"
	"github.com/user1303836/wzyrm/internal/model"
	"github.com/user1303836/wzyrm/internal/storage"
)

const userAgent = "wzyrm/0.4 (+https://github.com/user1303836/wzyrm)"

var (
	errBlockedURL  = errors.New("blocked private/internal address")
	errInvalidFile = errors.New("link did not return a supported file")
)

func checkPublicURL(u *url.URL) error {
	if u == nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil {
		return errBlockedURL
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if host == "" || host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") || strings.Contains(host, "%") {
		return errBlockedURL
	}
	if ip := net.ParseIP(host); ip != nil && isBlockedIP(ip) {
		return errBlockedURL
	}
	return nil
}

func publicRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 6 {
		return errors.New("too many redirects")
	}
	req.Header.Del("Referer")
	if len(via) > 0 && (via[0].Header.Get("Authorization") != "" || via[0].Method == http.MethodPost) {
		return http.ErrUseLastResponse
	}
	return checkPublicURL(req.URL)
}

// safeDialContext checks every DNS answer and dials the checked IP directly.
func (w *Worker) request(ctx context.Context, method, raw string, headers http.Header) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, raw, nil)
	if err != nil {
		return nil, errBlockedURL
	}
	return w.doPublic(req, headers)
}

func (w *Worker) doPublic(req *http.Request, headers http.Header) (*http.Response, error) {
	return w.doPublicWithin(req, headers, w.client.Timeout)
}

func (w *Worker) doPublicWithin(req *http.Request, headers http.Header, timeout time.Duration) (*http.Response, error) {
	ctx := req.Context()
	if checkPublicURL(req.URL) != nil {
		return nil, errBlockedURL
	}
	req.Header.Set("User-Agent", userAgent)
	for k, values := range headers {
		req.Header[k] = values
	}
	client := *w.client
	client.Timeout = timeout
	client.CheckRedirect = publicRedirect
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if errors.Is(err, errBlockedURL) {
			return nil, errBlockedURL
		}
		// Signed URLs may contain secrets. Do not relay them in error messages.
		return nil, fmt.Errorf("could not reach %s", req.URL.Hostname())
	}
	if resp.Request == nil {
		resp.Request = req
	}
	return resp, nil
}

func directLink(raw string) (MediaLink, bool) {
	u, err := url.Parse(raw)
	if err != nil || checkPublicURL(u) != nil {
		return MediaLink{}, false
	}
	u.Fragment = ""
	link := MediaLink{Platform: "direct", Key: "direct:" + u.String(), OriginalURL: raw, CanonicalURL: u.String()}
	if fileTypes[strings.ToLower(path.Ext(u.Path))] == "" {
		link.Kind = "probe"
	}
	return link, true
}

func responseType(resp *http.Response) string {
	mt, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	return mt
}

// Arbitrary links are only download candidates. Don't show progress or
// failures for a regular page, even if its server rejects HEAD requests.
func (w *Worker) probeFile(ctx context.Context, item *model.Item, raw string, hashes map[string]bool, maxBytes int64, start func()) error {
	headCtx, cancel := context.WithTimeout(ctx, defaultHTTPAPITimeout)
	head, err := w.request(headCtx, http.MethodHead, raw, nil)
	cancel()
	if err != nil {
		return errInvalidFile
	}
	head.Body.Close()
	// Signed GETs and servers without HEAD support still get a bounded sniff.
	switch head.StatusCode {
	case 400, 403, 405, 501:
	case 200:
		ct := responseType(head)
		possible := false
		for ext := range fileTypes {
			if compatibleType(ct, ext) {
				possible = true
				break
			}
		}
		if !possible {
			return errInvalidFile
		}
		if head.ContentLength > maxBytes {
			return errDownloadLimit
		}
	default:
		return errInvalidFile
	}
	resp, err := w.request(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return errInvalidFile
	}
	defer resp.Body.Close()
	_, err = w.attachFile(ctx, item, remoteFile{URL: raw}, resp, hashes, maxBytes, start)
	return err
}

type fileHTTPError struct{ status int }

func (e *fileHTTPError) Error() string { return fmt.Sprintf("file returned HTTP %d", e.status) }

type remoteFile struct {
	URL           string
	Filename      string
	Want          string
	Shared        bool
	DriveID       string
	Alternatives  []string
	Metadata      map[string]any
	Width, Height int
}

func (w *Worker) downloadFile(ctx context.Context, item *model.Item, f remoteFile, hashes map[string]bool, maxBytes int64) (*model.Attachment, error) {
	resp, err := w.request(ctx, http.MethodGet, f.URL, nil)
	if err != nil {
		return nil, err
	}
	if f.DriveID != "" && resp.StatusCode == http.StatusOK && responseType(resp) == "text/html" {
		confirm, err := driveConfirmation(resp, f.DriveID)
		resp.Body.Close()
		if err != nil {
			return nil, err
		}
		resp, err = w.request(ctx, http.MethodGet, confirm, nil)
		if err != nil {
			return nil, err
		}
	}
	defer resp.Body.Close()
	return w.attachFile(ctx, item, f, resp, hashes, maxBytes, nil)
}

func (w *Worker) attachFile(ctx context.Context, item *model.Item, f remoteFile, resp *http.Response, hashes map[string]bool, maxBytes int64, start func()) (*model.Attachment, error) {
	if resp.StatusCode == 429 {
		return nil, errSourceLimited
	}
	if resp.StatusCode != http.StatusOK {
		return nil, &fileHTTPError{resp.StatusCode}
	}
	if resp.ContentLength > maxBytes {
		return nil, errDownloadLimit
	}
	ct := responseType(resp)
	if ct == "text/html" || ct == "application/xhtml+xml" || ct == "application/json" && !f.Shared {
		return nil, errInvalidFile
	}
	_, disposition, _ := mime.ParseMediaType(resp.Header.Get("Content-Disposition"))
	original, _ := url.Parse(f.URL)
	name := cleanFilename(disposition["filename"])
	if name == "" {
		name = cleanFilename(f.Filename)
	}
	if name == "" && original != nil {
		name = cleanFilename(original.Path)
	}
	if final := cleanFilename(resp.Request.URL.Path); name == "" || (disposition["filename"] == "" && f.Filename == "" && fileTypes[strings.ToLower(path.Ext(name))] == "" && fileTypes[strings.ToLower(path.Ext(final))] != "") {
		name = final
	}
	if name == "" {
		name = "download"
	}
	reader := bufio.NewReader(io.LimitReader(resp.Body, maxBytes+1))
	header, err := reader.Peek(512)
	if err != nil && err != io.EOF {
		return nil, err
	}
	if int64(len(header)) > maxBytes {
		return nil, errDownloadLimit
	}
	suffix := strings.ToLower(path.Ext(name))
	detected := sniffFile(header, ct, suffix)
	var kind, mt string
	// Some image CDNs transcode JPEG paths to WebP or AVIF. Require a
	// positive MIME and signature match before correcting those extensions.
	if f.Metadata != nil && strings.HasPrefix(fileTypes[suffix], "image/") && strings.HasPrefix(ct, "image/") && ct == fileTypes[detected] && ct != fileTypes[suffix] {
		name = strings.TrimSuffix(name, path.Ext(name)) + detected
		suffix = detected
	}
	if detected == ".ogv" && suffix == ".ogg" {
		suffix = detected
	}
	if detected == "" && f.Shared && fileTypes[suffix] == "" {
		mt = sharedFileType(suffix, ct, header)
		if mt == "" {
			return nil, errInvalidFile
		}
		kind, mt = storage.ClassifyAttachment(name, mt)
	} else {
		if detected == "" || !compatibleType(ct, detected) || fileTypes[suffix] != "" && fileTypes[suffix] != fileTypes[detected] {
			return nil, errInvalidFile
		}
		if fileTypes[suffix] == "" {
			name = shortFilename(name, 240-len(detected)) + detected
		}
		kind, mt = storage.ClassifyAttachment(name, fileTypes[detected])
	}
	if f.Want != "" && f.Want != kind && f.Want != mt {
		return nil, errInvalidFile
	}
	if start != nil {
		start()
	}
	// Keep the sniffed bytes and the rest of the stream in one size budget.
	stream := *resp
	stream.Body = io.NopCloser(reader)
	input := db.CreateAttachmentInput{Filename: name, Kind: kind, MimeType: mt, Metadata: f.Metadata}
	if f.Width > 0 && f.Height > 0 {
		input.Width, input.Height = &f.Width, &f.Height
	}
	return w.attachMediaResponse(ctx, item, &stream, input, hashes, maxBytes)
}

// Only dedicated sharing services may supply archives and text files.
func sharedFileType(ext, ct string, b []byte) string {
	if bytes.HasPrefix(b, []byte("PK\x03\x04")) {
		switch ext {
		case ".zip":
			return "application/zip"
		case ".docx", ".xlsx", ".pptx", ".odt", ".ods", ".odp":
			return mime.TypeByExtension(ext)
		}
	}
	if len(b) == 0 || bytes.HasPrefix(bytes.TrimSpace(bytes.TrimPrefix(b, []byte("\xef\xbb\xbf"))), []byte("<")) || !strings.HasPrefix(http.DetectContentType(b), "text/plain") {
		return ""
	}
	switch ext {
	case ".txt", ".md", ".csv", ".tsv", ".log":
		return "text/plain"
	case ".json":
		if ct == "application/json" {
			return ct
		}
	}
	return ""
}

func cleanFilename(raw string) string {
	name := path.Base(strings.ReplaceAll(raw, "\\", "/"))
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || strings.ContainsRune(`:*?"<>|`, r) {
			return '_'
		}
		return r
	}, name)
	name = strings.Trim(name, ". ")
	if name == "/" {
		return ""
	}
	return shortFilename(name, 240)
}

func shortFilename(name string, limit int) string {
	if len(name) <= limit {
		return name
	}
	ext := path.Ext(name)
	if len(ext) > 16 {
		ext = ""
	}
	name = name[:limit-len(ext)]
	for !utf8.ValidString(name) {
		name = name[:len(name)-1]
	}
	return name + ext
}

var fileTypes = map[string]string{
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".webp": "image/webp", ".gif": "image/gif", ".svg": "image/svg+xml", ".avif": "image/avif",
	".wav": "audio/wav", ".wave": "audio/wav", ".mp3": "audio/mpeg", ".flac": "audio/flac", ".ogv": "video/ogg", ".ogg": "audio/ogg", ".opus": "audio/ogg", ".aif": "audio/aiff", ".aiff": "audio/aiff", ".m4a": "audio/mp4",
	".mp4": "video/mp4", ".mov": "video/quicktime", ".webm": "video/webm",
	".pdf": "application/pdf", ".epub": "application/epub+zip", ".mid": "audio/midi", ".midi": "audio/midi", ".psd": "image/vnd.adobe.photoshop",
	".ttf": "font/ttf", ".otf": "font/otf", ".woff": "font/woff", ".woff2": "font/woff2",
}

func compatibleType(ct, ext string) bool {
	switch ct {
	case "", "application/octet-stream", "application/binary", "binary/octet-stream", "application/force-download", "application/download", "text/plain":
		return true
	case "image/jpg", "image/pjpeg":
		return ext == ".jpg"
	case "text/xml", "application/xml":
		return ext == ".svg"
	case "audio/wave", "audio/x-wav", "audio/vnd.wave":
		return ext == ".wav"
	case "audio/x-flac":
		return ext == ".flac"
	case "audio/mp3", "audio/x-mp3":
		return ext == ".mp3"
	case "application/ogg":
		return ext == ".ogg" || ext == ".opus" || ext == ".ogv"
	case "audio/opus":
		return ext == ".ogg" || ext == ".opus"
	case "audio/x-aiff":
		return ext == ".aiff"
	case "audio/x-m4a", "audio/m4a":
		return ext == ".m4a"
	case "audio/x-midi", "application/x-midi", "application/midi", "audio/mid":
		return ext == ".mid"
	case "application/zip", "application/x-zip-compressed":
		return ext == ".epub"
	case "image/psd", "application/photoshop", "image/x-photoshop", "application/x-photoshop":
		return ext == ".psd"
	case "application/x-font-ttf", "application/x-font-truetype", "application/x-font-opentype", "application/vnd.ms-opentype", "application/font-sfnt", "application/font-woff", "application/x-font-woff", "application/font-woff2":
		return strings.HasPrefix(fileTypes[ext], "font/")
	}
	return ct == fileTypes[ext]
}

func sniffFile(b []byte, ct, suffix string) string {
	starts := func(s string) bool { return bytes.HasPrefix(b, []byte(s)) }
	switch {
	case starts("\x89PNG\r\n\x1a\n"):
		return ".png"
	case starts("\xff\xd8\xff"):
		return ".jpg"
	case starts("GIF89a"), starts("GIF87a"):
		return ".gif"
	case len(b) >= 12 && starts("RIFF"):
		switch string(b[8:12]) {
		case "WEBP":
			return ".webp"
		case "WAVE":
			return ".wav"
		}
	case len(b) >= 12 && starts("FORM") && (string(b[8:12]) == "AIFF" || string(b[8:12]) == "AIFC"):
		return ".aiff"
	case starts("fLaC"):
		return ".flac"
	case starts("OggS\x00"):
		if bytes.Contains(b, []byte("OpusHead")) {
			return ".opus"
		}
		if bytes.Contains(b, []byte("theora")) {
			return ".ogv"
		}
		return ".ogg"
	case len(b) >= 10 && starts("ID3") && b[3] >= 2 && b[3] <= 4, len(b) >= 4 && b[0] == 0xff && b[1]&0xe6 == 0xe2 && b[2]&0xf0 != 0xf0 && b[2]&12 != 12:
		return ".mp3"
	case media.IsAVIF(b):
		return ".avif"
	case len(b) >= 12 && string(b[4:8]) == "ftyp":
		brand := string(b[8:12])
		switch brand {
		case "qt  ":
			return ".mov"
		case "M4A ", "M4B ":
			return ".m4a"
		case "isom", "iso2", "iso3", "iso4", "iso5", "iso6", "mp41", "mp42", "avc1", "M4V ", "dash", "MSNV", "cmfc", "cmfs":
			if ct == "audio/mp4" || suffix == ".m4a" {
				return ".m4a"
			}
			if ct == "video/quicktime" || suffix == ".mov" {
				return ".mov"
			}
			return ".mp4"
		}
	case starts("\x1a\x45\xdf\xa3") && bytes.Contains(b, []byte("webm")):
		return ".webm"
	case starts("%PDF-"):
		return ".pdf"
	case starts("PK\x03\x04") && len(b) >= 58 && binary.LittleEndian.Uint16(b[26:28]) == 8 && string(b[30:58]) == "mimetypeapplication/epub+zip":
		return ".epub"
	case starts("MThd\x00\x00\x00\x06"):
		return ".mid"
	case starts("8BPS\x00\x01"):
		return ".psd"
	case starts("\x00\x01\x00\x00"), starts("true\x00"):
		return ".ttf"
	case starts("OTTO"):
		return ".otf"
	case starts("wOFF"):
		return ".woff"
	case starts("wOF2"):
		return ".woff2"
	case bytes.HasPrefix(bytes.TrimSpace(bytes.TrimPrefix(b, []byte("\xef\xbb\xbf"))), []byte("<")):
		if ct == "image/svg+xml" || suffix == ".svg" || bytes.Contains(b, []byte("<svg")) {
			return ".svg"
		}
	}
	return ""
}

func validateSVG(filename string) error {
	f, err := os.Open(filename)
	if err != nil {
		return err
	}
	defer f.Close()
	// Cap individual XML tokens as well as nesting. Large path data must not
	// let the XML decoder allocate an entire download in a single Token call.
	limited := &io.LimitedReader{R: f}
	dec := xml.NewDecoder(limited)
	root, depth := false, 0
	for {
		limited.N = 2 << 20
		token, err := dec.Token()
		if limited.N == 0 {
			return errInvalidFile
		}
		if err == io.EOF && root && depth == 0 {
			return nil
		}
		if err != nil {
			return errInvalidFile
		}
		switch t := token.(type) {
		case xml.StartElement:
			if depth == 0 && (root || t.Name.Local != "svg" || t.Name.Space != "" && t.Name.Space != "http://www.w3.org/2000/svg") {
				return errInvalidFile
			}
			root = true
			depth++
			if depth > 256 {
				return errInvalidFile
			}
			switch strings.ToLower(t.Name.Local) {
			case "script", "foreignobject", "iframe", "object", "embed", "set", "animate", "animatetransform", "animatemotion":
				return errInvalidFile
			}
			for _, a := range t.Attr {
				key := strings.ToLower(a.Name.Local)
				v := strings.ToLower(strings.Join(strings.Fields(a.Value), ""))
				if strings.HasPrefix(key, "on") || strings.Contains(v, "javascript:") || (key == "href" && !strings.HasPrefix(v, "#")) {
					return errInvalidFile
				}
			}
		case xml.EndElement:
			depth--
		case xml.Directive:
			return errInvalidFile
		case xml.ProcInst:
			if t.Target != "xml" || root {
				return errInvalidFile
			}
		case xml.CharData:
			if depth == 0 && len(bytes.TrimSpace(bytes.TrimPrefix(t, []byte("\xef\xbb\xbf")))) != 0 {
				return errInvalidFile
			}
		}
	}
}
