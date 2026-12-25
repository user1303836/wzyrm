package unfurl

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/image/webp"
	"golang.org/x/net/html"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/media"
	"github.com/user1303836/wzyrm/internal/model"
)

const (
	maxArticleImages         = 40
	maxArticleImageBytes     = 15 * 1024 * 1024
	maxArticleSVGBytes       = 5 * 1024 * 1024
	maxInlineSVGs            = 40
	maxInlineSVGBytes        = 1 * 1024 * 1024
	maxTotalInlineAssetBytes = 16 * 1024 * 1024
	maxInlineDataImageBytes  = 2 * 1024 * 1024
	articleImageConcurrency  = 4
	articleImageBudget       = 45 * time.Second
	maxTransparencyPixels    = 4_000_000
	maxSVGXMLTokens          = 250_000

	maxStylesheets           = 16
	maxAppliedStylesheets    = 16
	maxSingleStylesheetBytes = 512 * 1024
	maxTotalCSSBytes         = 2 * 1024 * 1024
	cssFetchConcurrency      = 4
	cssFetchReqTimeout       = 4 * time.Second
	cssFetchBudget           = 8 * time.Second
)

// InlineAsset holds a sanitized inline SVG or decoded data-URI image ready for
// content-addressed blob storage under KeyURL.
type InlineAsset struct {
	KeyURL      string
	MimeType    string
	Bytes       []byte
	Width       int
	Height      int
	Transparent bool
	Alt         string
	SHA256      string
}

// ParseArticleOmissions derives structured omission records from a LinkEmbed
// without requiring any SQLite schema changes.
func ParseArticleOmissions(link model.LinkEmbed) []model.ArticleOmission {
	return db.ParseArticleOmissions(link)
}

var (
	mdImageRe = regexp.MustCompile(`!\[[^\[\]\n]*\]\(((?:[^()\[\]\n]|\([^()\[\]\n]*\))+)\)`)
)

// ExtractMarkdownImageURLs collects unique http/https image URLs from article
// markdown in document order, skipping fenced code blocks and inline code spans.
func ExtractMarkdownImageURLs(md string, limit int) []string {
	if md == "" {
		return nil
	}
	if limit <= 0 {
		limit = maxArticleImages
	}
	lines := strings.Split(strings.ReplaceAll(strings.ReplaceAll(md, "\r\n", "\n"), "\r", "\n"), "\n")
	var fenced []bool
	if strings.Contains(md, "```") || strings.Contains(md, "~~~") {
		fenced = db.FencedLineMask(lines)
	}
	var urls []string
	seen := make(map[string]bool)

	for idx, line := range lines {
		if fenced != nil && fenced[idx] {
			continue
		}
		cleaned := stripInlineCodeSpans(line)
		for _, m := range mdImageRe.FindAllStringSubmatch(cleaned, -1) {
			raw := strings.TrimSpace(m[1])
			if raw == "" || seen[raw] {
				continue
			}
			u, err := url.Parse(raw)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
				continue
			}
			if db.IsReservedFigureURL(raw) {
				continue
			}
			seen[raw] = true
			urls = append(urls, raw)
			if len(urls) >= limit {
				return urls
			}
		}
	}
	return urls
}

func stripInlineCodeSpans(line string) string {
	if !strings.ContainsRune(line, '`') {
		return line
	}
	var out strings.Builder
	out.Grow(len(line))
	for i := 0; i < len(line); {
		if line[i] != '`' {
			out.WriteByte(line[i])
			i++
			continue
		}
		j := i
		for j < len(line) && line[j] == '`' {
			j++
		}
		marker := line[i:j]
		closeIdx := findMatchingBackticks(line, j, len(marker))
		if closeIdx < 0 {
			out.WriteString(marker)
			i = j
			continue
		}
		i = closeIdx + len(marker)
	}
	return out.String()
}

func findMatchingBackticks(s string, from, runLen int) int {
	for i := from; i < len(s); {
		if s[i] != '`' {
			i++
			continue
		}
		j := i
		for j < len(s) && s[j] == '`' {
			j++
		}
		if j-i == runLen {
			return i
		}
		i = j
	}
	return -1
}

// IsVisualArchiveBlob reports whether initial blob bytes belong to a wzyrm visual
// capsule manifest JSON or sanitized article stylesheet bundle, which must always be
// served with nosniff, sandbox CSP, and attachment disposition.
func IsVisualArchiveBlob(head []byte) bool {
	if bytes.HasPrefix(head, []byte(VisualStylePrefix)) {
		return true
	}
	trimmed := bytes.TrimLeft(head, " \t\r\n")
	return bytes.HasPrefix(trimmed, []byte(`{"schema":"`+VisualBundleSchema+`"`))
}

// DetectBlobContentType sniffs image formats including SVG, AVIF, WebP, and ICO,
// plus wzyrm visual archive bundles, before falling back to http.DetectContentType.
func DetectBlobContentType(head []byte) string {
	if mime := detectArticleImageMagic(head); mime != "" {
		return mime
	}
	if len(head) >= 4 && head[0] == 0x00 && head[1] == 0x00 && (head[2] == 0x01 || head[2] == 0x02) && head[3] == 0x00 {
		return "image/x-icon"
	}
	if bytes.HasPrefix(head, []byte(VisualStylePrefix)) {
		return "text/plain; charset=utf-8"
	}
	trimmed := bytes.TrimLeft(head, " \t\r\n")
	if bytes.HasPrefix(trimmed, []byte(`{"schema":"`+VisualBundleSchema+`"`)) {
		return "application/json; charset=utf-8"
	}
	return http.DetectContentType(head)
}

func detectArticleImageMagic(head []byte) string {
	if len(head) == 0 {
		return ""
	}
	if len(head) >= 8 && bytes.Equal(head[:8], []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}) {
		return "image/png"
	}
	if len(head) >= 3 && head[0] == 0xff && head[1] == 0xd8 && head[2] == 0xff {
		return "image/jpeg"
	}
	if len(head) >= 6 && (string(head[:6]) == "GIF87a" || string(head[:6]) == "GIF89a") {
		return "image/gif"
	}
	if len(head) >= 12 && string(head[:4]) == "RIFF" && string(head[8:12]) == "WEBP" {
		return "image/webp"
	}
	if media.IsAVIF(head) {
		return "image/avif"
	}
	if isSVGMagic(head) {
		return "image/svg+xml"
	}
	return ""
}

func isSVGMagic(head []byte) bool {
	trimmed := bytes.TrimPrefix(head, []byte{0xef, 0xbb, 0xbf})
	trimmed = bytes.TrimLeft(trimmed, " \t\r\n")
	if len(trimmed) < 4 || trimmed[0] != '<' {
		return false
	}
	lower := strings.ToLower(string(trimmed))
	// Walk past optional XML prolog, comments, and SVG DOCTYPE only.
	s := lower
	for {
		s = strings.TrimLeft(s, " \t\r\n")
		switch {
		case strings.HasPrefix(s, "<?xml"):
			end := strings.Index(s, "?>")
			if end < 0 {
				return false
			}
			s = s[end+2:]
		case strings.HasPrefix(s, "<!--"):
			end := strings.Index(s, "-->")
			if end < 0 {
				return false
			}
			s = s[end+3:]
		case strings.HasPrefix(s, "<!doctype"):
			end := strings.IndexByte(s, '>')
			if end < 0 {
				return false
			}
			dt := strings.TrimSpace(s[len("<!doctype"):end])
			if !strings.HasPrefix(dt, "svg") {
				return false
			}
			s = s[end+1:]
		default:
			if !strings.HasPrefix(s, "<svg") {
				return false
			}
			if len(s) == 4 {
				return true
			}
			next := s[4]
			return next == ' ' || next == '\t' || next == '\r' || next == '\n' || next == '>' || next == '/' || next == ':'
		}
	}
}

func isTrackingPixel(w, h int) bool {
	if w <= 0 || h <= 0 {
		return false
	}
	return w <= 1 || h <= 1 || (w <= 4 && h <= 4)
}

func isRejectedImageHeaderCT(raw string) bool {
	ct := strings.ToLower(strings.TrimSpace(strings.Split(raw, ";")[0]))
	if ct == "" {
		return false
	}
	if strings.HasPrefix(ct, "image/") {
		return false
	}
	switch ct {
	case "application/octet-stream", "binary/octet-stream", "text/xml", "application/xml":
		return false
	default:
		return true
	}
}

func (w *Worker) cacheArticleImages(ctx context.Context, articleMD string) []model.LinkMedia {
	out, _ := w.cacheArticleImageURLsWithErr(ctx, ExtractMarkdownImageURLs(articleMD, maxArticleImages))
	return out
}

func (w *Worker) cacheArticleImageURLsWithErr(ctx context.Context, urls []string) ([]model.LinkMedia, bool) {
	if len(urls) == 0 {
		return nil, false
	}
	if len(urls) > maxArticleImages {
		urls = urls[:maxArticleImages]
	}
	budgetCtx, cancel := context.WithTimeout(ctx, articleImageBudget)
	defer cancel()

	results := make([]*model.LinkMedia, len(urls))
	persistFails := make([]bool, len(urls))
	sem := make(chan struct{}, articleImageConcurrency)
	var wg sync.WaitGroup
	for i, rawURL := range urls {
		if budgetCtx.Err() != nil {
			break
		}
		sem <- struct{}{}
		wg.Add(1)
		go func(idx int, imgURL string) {
			defer wg.Done()
			defer func() { <-sem }()
			if m, ok, persistErr := w.cacheArticleImageWithErr(budgetCtx, imgURL); ok {
				results[idx] = &m
			} else if persistErr {
				persistFails[idx] = true
			}
		}(i, rawURL)
	}
	wg.Wait()

	var out []model.LinkMedia
	anyPersistErr := false
	for i, r := range results {
		if r != nil {
			out = append(out, *r)
		} else if persistFails[i] {
			anyPersistErr = true
		}
	}
	return out, anyPersistErr
}

func (w *Worker) cacheArticleImage(ctx context.Context, rawURL string) (model.LinkMedia, bool) {
	m, ok, _ := w.cacheArticleImageWithErr(ctx, rawURL)
	return m, ok
}

func (w *Worker) cacheArticleImageWithErr(ctx context.Context, rawURL string) (model.LinkMedia, bool, bool) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" || db.IsReservedFigureURL(rawURL) {
		return model.LinkMedia{}, false, false
	}
	m, ok, persistErr := w.cacheArticleImageURL(ctx, rawURL, rawURL)
	if ok {
		return m, true, false
	}
	if persistErr {
		return model.LinkMedia{}, false, true
	}
	if fallback := unwrapNextImageURL(rawURL); fallback != "" && fallback != rawURL {
		if m, ok, fbPersist := w.cacheArticleImageURL(ctx, fallback, rawURL); ok {
			return m, true, false
		} else if fbPersist {
			return model.LinkMedia{}, false, true
		}
	}
	return model.LinkMedia{}, false, false
}

func unwrapNextImageURL(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ""
	}
	if u.Path != "/_next/image" && !strings.HasSuffix(u.Path, "/_next/image") {
		return ""
	}
	inner := strings.TrimSpace(u.Query().Get("url"))
	if inner == "" {
		return ""
	}
	parsed, err := url.Parse(inner)
	if err != nil {
		return ""
	}
	if !parsed.IsAbs() {
		parsed = u.ResolveReference(parsed)
	}
	if (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || parsed.User != nil {
		return ""
	}
	return parsed.String()
}

func (w *Worker) cacheArticleImageURL(ctx context.Context, fetchURL, keyURL string) (model.LinkMedia, bool, bool) {
	u, err := url.Parse(strings.TrimSpace(fetchURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return model.LinkMedia{}, false, false
	}
	reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, u.String(), nil)
	if err != nil {
		return model.LinkMedia{}, false, false
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; wzyrm/1.0; +https://github.com/user1303836/wzyrm)")
	req.Header.Set("Accept", "image/avif,image/webp,image/png,image/jpeg,image/gif,image/svg+xml,*/*;q=0.5")

	resp, err := w.client.Do(req)
	if err != nil {
		return model.LinkMedia{}, false, false
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK || strings.TrimSpace(resp.Header.Get("Content-Range")) != "" || resp.ContentLength > maxArticleImageBytes {
		return model.LinkMedia{}, false, false
	}
	if isRejectedImageHeaderCT(resp.Header.Get("Content-Type")) {
		return model.LinkMedia{}, false, false
	}

	limited := http.MaxBytesReader(nil, resp.Body, maxArticleImageBytes)
	head := make([]byte, 4096)
	n, readErr := io.ReadFull(limited, head)
	if readErr != nil && !errors.Is(readErr, io.EOF) && !errors.Is(readErr, io.ErrUnexpectedEOF) {
		return model.LinkMedia{}, false, false
	}
	head = head[:n]
	mime := detectArticleImageMagic(head)
	if mime == "" {
		return model.LinkMedia{}, false, false
	}

	maxAllowed := int64(maxArticleImageBytes)
	if mime == "image/svg+xml" {
		maxAllowed = maxArticleSVGBytes
		if resp.ContentLength > maxAllowed {
			return model.LinkMedia{}, false, false
		}
		var svgBuf bytes.Buffer
		svgBuf.Write(head)
		if readErr == nil {
			rem := maxAllowed - int64(svgBuf.Len())
			nc, err := io.Copy(&svgBuf, io.LimitReader(limited, rem+1))
			if err != nil {
				return model.LinkMedia{}, false, false
			}
			_ = nc
		}
		rawSVG := svgBuf.Bytes()
		if int64(len(rawSVG)) == 0 || int64(len(rawSVG)) > maxAllowed || (resp.ContentLength > 0 && int64(len(rawSVG)) != resp.ContentLength) {
			return model.LinkMedia{}, false, false
		}
		compiled, err := SanitizeStandaloneSVG(rawSVG, maxArticleSVGBytes)
		if err != nil || len(compiled.Bytes) == 0 || isTrackingPixel(compiled.Width, compiled.Height) {
			return model.LinkMedia{}, false, false
		}
		hash, size, err := w.store.Store.Put(ctx, bytes.NewReader(compiled.Bytes))
		if err != nil || hash == "" {
			return model.LinkMedia{}, false, true
		}
		return model.LinkMedia{
			URL:         keyURL,
			BlobHash:    hash,
			BlobURL:     "/api/v1/blobs/" + hash,
			MimeType:    "image/svg+xml",
			Width:       compiled.Width,
			Height:      compiled.Height,
			SizeBytes:   size,
			Transparent: compiled.Transparent,
		}, true, false
	}

	tmp, err := os.CreateTemp(w.store.TempDir, "article-img-*")
	if err != nil {
		return model.LinkMedia{}, false, true
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	var written int64
	if nw, err := tmp.Write(head); err != nil {
		tmp.Close()
		return model.LinkMedia{}, false, true
	} else {
		written += int64(nw)
	}
	if readErr == nil {
		var src io.Reader = limited
		if maxAllowed < maxArticleImageBytes {
			src = http.MaxBytesReader(nil, limited, maxAllowed-written)
		}
		nc, err := io.Copy(tmp, src)
		if err != nil {
			tmp.Close()
			return model.LinkMedia{}, false, false
		}
		written += nc
	}
	if written == 0 || written > maxAllowed || resp.ContentLength > 0 && written != resp.ContentLength {
		tmp.Close()
		return model.LinkMedia{}, false, false
	}
	if err := tmp.Close(); err != nil {
		return model.LinkMedia{}, false, true
	}

	width, height, transparent, valid := inspectImageFile(tmpPath, mime)
	if !valid {
		return model.LinkMedia{}, false, false
	}

	hash, size, err := w.store.CommitTempFile(ctx, tmpPath)
	if err != nil || hash == "" {
		return model.LinkMedia{}, false, true
	}
	cleanup = false

	return model.LinkMedia{
		URL:         keyURL,
		BlobHash:    hash,
		BlobURL:     "/api/v1/blobs/" + hash,
		MimeType:    mime,
		Width:       width,
		Height:      height,
		SizeBytes:   size,
		Transparent: transparent,
	}, true, false
}

func inspectImageFile(path, mime string) (width, height int, transparent, valid bool) {
	f, err := os.Open(path)
	if err != nil {
		return 0, 0, false, false
	}
	defer f.Close()

	switch mime {
	case "image/png":
		cfg, err := png.DecodeConfig(f)
		if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || isTrackingPixel(cfg.Width, cfg.Height) {
			return 0, 0, false, false
		}
		tr := false
		if hasPNGAlphaHeader(f) && int64(cfg.Width)*int64(cfg.Height) <= maxTransparencyPixels {
			if _, err := f.Seek(0, io.SeekStart); err == nil {
				if img, err := png.Decode(f); err == nil {
					tr = needsLightMat(img)
				}
			}
		}
		return cfg.Width, cfg.Height, tr, true

	case "image/jpeg":
		cfg, err := jpeg.DecodeConfig(f)
		if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || isTrackingPixel(cfg.Width, cfg.Height) {
			return 0, 0, false, false
		}
		return cfg.Width, cfg.Height, false, true

	case "image/gif":
		cfg, err := gif.DecodeConfig(f)
		if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || isTrackingPixel(cfg.Width, cfg.Height) {
			return 0, 0, false, false
		}
		tr := false
		if int64(cfg.Width)*int64(cfg.Height) <= maxTransparencyPixels {
			if _, err := f.Seek(0, io.SeekStart); err == nil {
				if img, err := gif.Decode(f); err == nil {
					tr = needsLightMat(img)
				}
			}
		}
		return cfg.Width, cfg.Height, tr, true

	case "image/webp":
		cfg, err := webp.DecodeConfig(f)
		if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || isTrackingPixel(cfg.Width, cfg.Height) {
			return 0, 0, false, false
		}
		tr := false
		if hasWebPAlphaHeader(f) && int64(cfg.Width)*int64(cfg.Height) <= maxTransparencyPixels {
			if _, err := f.Seek(0, io.SeekStart); err == nil {
				if img, err := webp.Decode(f); err == nil {
					tr = needsLightMat(img)
				}
			}
		}
		return cfg.Width, cfg.Height, tr, true

	case "image/avif":
		w, h := parseAVIFDimensions(f)
		if isTrackingPixel(w, h) {
			return 0, 0, false, false
		}
		return w, h, false, true

	case "image/svg+xml":
		w, h, ok := parseSVGFile(f)
		if !ok || isTrackingPixel(w, h) {
			return 0, 0, false, false
		}
		return w, h, true, true
	}
	return 0, 0, false, false
}

func hasPNGAlphaHeader(f *os.File) bool {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return false
	}
	var hdr [29]byte
	if _, err := io.ReadFull(f, hdr[:]); err != nil {
		return false
	}
	// IHDR color type at offset 25: 4 (grayscale+alpha) or 6 (RGBA).
	if hdr[25] == 4 || hdr[25] == 6 {
		return true
	}
	// Palette/grayscale PNGs can still declare transparency via a tRNS chunk before IDAT.
	if _, err := f.Seek(8, io.SeekStart); err != nil {
		return false
	}
	var chunkHdr [8]byte
	for i := 0; i < 64; i++ {
		if _, err := io.ReadFull(f, chunkHdr[:]); err != nil {
			return false
		}
		length := int64(binary.BigEndian.Uint32(chunkHdr[:4]))
		typ := string(chunkHdr[4:8])
		if typ == "tRNS" {
			return true
		}
		if typ == "IDAT" || typ == "IEND" {
			return false
		}
		if _, err := f.Seek(length+4, io.SeekCurrent); err != nil {
			return false
		}
	}
	return false
}

func hasWebPAlphaHeader(f *os.File) bool {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return false
	}
	var hdr [21]byte
	n, err := io.ReadFull(f, hdr[:])
	if err != nil && n < 16 {
		return false
	}
	chunk := string(hdr[12:16])
	if chunk == "VP8L" {
		return true
	}
	if chunk == "VP8X" && n >= 21 {
		return (hdr[20] & 0x10) != 0
	}
	return false
}

// needsLightMat returns true when an image has genuinely transparent pixels and
// dark/mid-tone foreground content that would disappear against a dark canvas.
func needsLightMat(img image.Image) bool {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return false
	}
	step := 1
	if total := w * h; total > 16384 {
		step = max(1, int(math.Sqrt(float64(total)/16384.0)))
	}
	var transparentCount, visibleCount int
	var lumaSum float64
	for y := b.Min.Y; y < b.Max.Y; y += step {
		for x := b.Min.X; x < b.Max.X; x += step {
			r, g, bl, a := img.At(x, y).RGBA()
			a8 := a >> 8
			if a8 < 245 {
				transparentCount++
			}
			if a8 >= 64 {
				visibleCount++
				// Un-premultiply before computing relative luminance.
				af := float64(a)
				rf := float64(r) / af
				gf := float64(g) / af
				bf := float64(bl) / af
				lumaSum += 0.299*rf + 0.587*gf + 0.114*bf
			}
		}
	}
	if transparentCount == 0 {
		return false
	}
	if visibleCount == 0 {
		return true
	}
	return (lumaSum / float64(visibleCount)) < 0.72
}

func parseAVIFDimensions(f *os.File) (int, int) {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return 0, 0
	}
	data, err := io.ReadAll(io.LimitReader(f, 128*1024))
	if err != nil {
		return 0, 0
	}
	return findISPE(data)
}

func findISPE(buf []byte) (int, int) {
	off := 0
	for off+8 <= len(buf) {
		size := int(binary.BigEndian.Uint32(buf[off : off+4]))
		boxType := string(buf[off+4 : off+8])
		hdr := 8
		if size == 1 {
			if off+16 > len(buf) {
				break
			}
			size64 := binary.BigEndian.Uint64(buf[off+8 : off+16])
			if size64 < 16 || size64 > uint64(len(buf)-off) {
				break
			}
			size = int(size64)
			hdr = 16
		} else if size == 0 {
			size = len(buf) - off
		} else if size < 8 || off+size > len(buf) {
			break
		}
		payload := buf[off+hdr : off+size]
		switch boxType {
		case "ispe":
			if len(payload) >= 12 {
				w := int(binary.BigEndian.Uint32(payload[4:8]))
				h := int(binary.BigEndian.Uint32(payload[8:12]))
				if w > 0 && h > 0 {
					return w, h
				}
			}
		case "meta":
			if len(payload) > 4 {
				if w, h := findISPE(payload[4:]); w > 0 && h > 0 {
					return w, h
				}
			}
		case "iprp", "ipco":
			if w, h := findISPE(payload); w > 0 && h > 0 {
				return w, h
			}
		}
		off += size
	}
	return 0, 0
}

func parseSVGFile(f *os.File) (int, int, bool) {
	dec := xml.NewDecoder(f)
	dec.Strict = true
	dec.Entity = xml.HTMLEntity
	var rootSeen bool
	depth := 0
	var width, height int
	tokens := 0
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			return width, height, rootSeen && depth == 0
		}
		if err != nil {
			return 0, 0, false
		}
		tokens++
		if tokens > maxSVGXMLTokens {
			return 0, 0, false
		}
		switch se := tok.(type) {
		case xml.EndElement:
			depth--
		case xml.CharData:
			if depth == 0 && len(bytes.TrimSpace(bytes.TrimPrefix(se, []byte("\xef\xbb\xbf")))) != 0 {
				return 0, 0, false
			}
		case xml.StartElement:
			depth++
			if depth != 1 {
				continue
			}
			if rootSeen || se.Name.Local != "svg" || se.Name.Space != "" && se.Name.Space != "http://www.w3.org/2000/svg" {
				return 0, 0, false
			}
			rootSeen = true
			var vbW, vbH int
			for _, attr := range se.Attr {
				switch strings.ToLower(attr.Name.Local) {
				case "width":
					width = parseSVGLength(attr.Value)
				case "height":
					height = parseSVGLength(attr.Value)
				case "viewbox":
					parts := strings.Fields(strings.ReplaceAll(attr.Value, ",", " "))
					if len(parts) == 4 {
						if vw, err := strconv.ParseFloat(parts[2], 64); err == nil && vw > 0 && vw < 100000 {
							vbW = int(math.Round(vw))
						}
						if vh, err := strconv.ParseFloat(parts[3], 64); err == nil && vh > 0 && vh < 100000 {
							vbH = int(math.Round(vh))
						}
					}
				}
			}
			if (width <= 0 || height <= 0) && vbW > 0 && vbH > 0 {
				width, height = vbW, vbH
			}
		}
	}
}

func parseSVGLength(raw string) int {
	s := strings.TrimSpace(strings.ToLower(raw))
	if s == "" || strings.HasSuffix(s, "%") {
		return 0
	}
	s = strings.TrimSuffix(s, "px")
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || v <= 0 || v >= 100000 {
		return 0
	}
	return int(math.Round(v))
}

func (w *Worker) Enabled() bool {
	return w != nil && w.enabled
}

// HydrateLinkMedia caches inline article images for an already-saved link on demand.
// Concurrent requests for the same link deduplicate via singleflight.
func (w *Worker) HydrateLinkMedia(ctx context.Context, linkID string) (*model.LinkEmbed, error) {
	if w == nil || w.db == nil {
		return nil, errors.New("unfurl worker unavailable")
	}
	res, err, _ := w.hydrateGroup.Do(linkID, func() (any, error) {
		opCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), articleImageBudget+5*time.Second)
		defer cancel()

		link, err := w.db.GetLinkEmbed(opCtx, linkID)
		if err != nil {
			return nil, err
		}
		if link.MediaHydrated || !w.enabled {
			return link, nil
		}

		var media []model.LinkMedia
		if link.ArticleMarkdown != "" {
			defer w.store.BeginIngest()()
			media = w.cacheArticleImages(opCtx, link.ArticleMarkdown)
		}
		updated, ev, err := w.db.HydrateArticleMedia(opCtx, link.ID, link.ArticleMarkdown, media)
		if err != nil {
			return nil, err
		}
		if ev != nil {
			w.publishLinkReadyAndUpdated(opCtx, ev, link.ItemID)
		}
		return updated, nil
	})
	if err != nil {
		return nil, err
	}
	return res.(*model.LinkEmbed), nil
}

// BuildReservedFigureURL constructs a deterministic, Markdown-safe content-addressed
// URL anchored to the article's final URL (with credentials & prior fragment stripped).
func BuildReservedFigureURL(base *url.URL, sha256Hex string) string {
	const fallbackOrigin = "https://inline.wzyrm.invalid/"
	anchor := fallbackOrigin
	if base != nil && (base.Scheme == "http" || base.Scheme == "https") && base.Host != "" {
		copied := *base
		copied.User = nil
		copied.Fragment = ""
		copied.RawFragment = ""
		anchor = escapeMarkdownURL(copied.String())
	}
	return anchor + db.ReservedFigureFragmentPrefix + sha256Hex
}

func escapeMarkdownURL(raw string) string {
	return strings.NewReplacer(
		"(", "%28",
		")", "%29",
		"[", "%5B",
		"]", "%5D",
		" ", "%20",
		"\t", "%09",
		"\n", "",
		"\r", "",
	).Replace(strings.TrimSpace(raw))
}

func (w *Worker) commitInlineAssets(ctx context.Context, assets []InlineAsset) []model.LinkMedia {
	if w == nil || w.store == nil || len(assets) == 0 {
		return nil
	}
	out := make([]model.LinkMedia, 0, len(assets))
	seen := make(map[string]bool, len(assets))
	for _, asset := range assets {
		if asset.KeyURL == "" || len(asset.Bytes) == 0 || seen[asset.KeyURL] {
			continue
		}
		hash, size, err := w.store.Store.Put(ctx, bytes.NewReader(asset.Bytes))
		if err != nil || hash == "" {
			continue
		}
		seen[asset.KeyURL] = true
		out = append(out, model.LinkMedia{
			URL:         asset.KeyURL,
			BlobHash:    hash,
			BlobURL:     "/api/v1/blobs/" + hash,
			MimeType:    asset.MimeType,
			Width:       asset.Width,
			Height:      asset.Height,
			SizeBytes:   size,
			Transparent: asset.Transparent,
		})
	}
	return out
}

func decodeDataImageURI(raw string, maxBytes int) (InlineAsset, bool) {
	if maxBytes <= 0 {
		maxBytes = maxInlineDataImageBytes
	}
	if !strings.HasPrefix(strings.ToLower(raw), "data:") {
		return InlineAsset{}, false
	}
	comma := strings.IndexByte(raw, ',')
	if comma < 5 {
		return InlineAsset{}, false
	}
	meta := strings.ToLower(strings.TrimSpace(raw[5:comma]))
	payload := raw[comma+1:]
	if len(payload) == 0 || len(payload) > maxBytes*2 {
		return InlineAsset{}, false
	}
	parts := strings.Split(meta, ";")
	mimeType := strings.TrimSpace(parts[0])
	isBase64 := false
	for _, p := range parts[1:] {
		if strings.TrimSpace(p) == "base64" {
			isBase64 = true
		}
	}

	var decoded []byte
	var err error
	if isBase64 {
		cleaned := strings.Map(func(r rune) rune {
			if r == ' ' || r == '\t' || r == '\r' || r == '\n' {
				return -1
			}
			return r
		}, payload)
		decoded, err = base64.StdEncoding.DecodeString(cleaned)
		if err != nil {
			decoded, err = base64.RawStdEncoding.DecodeString(cleaned)
		}
	} else {
		var unescaped string
		unescaped, err = url.PathUnescape(payload)
		if err == nil {
			decoded = []byte(unescaped)
		}
	}
	if err != nil || len(decoded) == 0 || len(decoded) > maxBytes {
		return InlineAsset{}, false
	}

	if mimeType == "image/svg+xml" || isSVGMagic(decoded) {
		compiled, err := SanitizeStandaloneSVG(decoded, min(maxBytes, maxInlineSVGBytes))
		if err != nil || len(compiled.Bytes) == 0 || isTrackingPixel(compiled.Width, compiled.Height) {
			return InlineAsset{}, false
		}
		return InlineAsset{
			MimeType:    "image/svg+xml",
			Bytes:       compiled.Bytes,
			Width:       compiled.Width,
			Height:      compiled.Height,
			Transparent: compiled.Transparent,
			Alt:         compiled.AltText,
			SHA256:      compiled.SHA256,
		}, true
	}

	sniffed := detectArticleImageMagic(decoded)
	if sniffed == "" || sniffed == "image/svg+xml" {
		return InlineAsset{}, false
	}
	var width, height int
	var transparent bool
	switch sniffed {
	case "image/png":
		cfg, err := png.DecodeConfig(bytes.NewReader(decoded))
		if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || isTrackingPixel(cfg.Width, cfg.Height) {
			return InlineAsset{}, false
		}
		width, height = cfg.Width, cfg.Height
		if int64(width)*int64(height) <= maxTransparencyPixels {
			if img, err := png.Decode(bytes.NewReader(decoded)); err == nil {
				transparent = needsLightMat(img)
			}
		}
	case "image/jpeg":
		cfg, err := jpeg.DecodeConfig(bytes.NewReader(decoded))
		if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || isTrackingPixel(cfg.Width, cfg.Height) {
			return InlineAsset{}, false
		}
		width, height = cfg.Width, cfg.Height
	case "image/gif":
		cfg, err := gif.DecodeConfig(bytes.NewReader(decoded))
		if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || isTrackingPixel(cfg.Width, cfg.Height) {
			return InlineAsset{}, false
		}
		width, height = cfg.Width, cfg.Height
		if int64(width)*int64(height) <= maxTransparencyPixels {
			if img, err := gif.Decode(bytes.NewReader(decoded)); err == nil {
				transparent = needsLightMat(img)
			}
		}
	case "image/webp":
		cfg, err := webp.DecodeConfig(bytes.NewReader(decoded))
		if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || isTrackingPixel(cfg.Width, cfg.Height) {
			return InlineAsset{}, false
		}
		width, height = cfg.Width, cfg.Height
		if int64(width)*int64(height) <= maxTransparencyPixels {
			if img, err := webp.Decode(bytes.NewReader(decoded)); err == nil {
				transparent = needsLightMat(img)
			}
		}
	default:
		return InlineAsset{}, false
	}

	sum := sha256.Sum256(decoded)
	return InlineAsset{
		MimeType:    sniffed,
		Bytes:       decoded,
		Width:       width,
		Height:      height,
		Transparent: transparent,
		SHA256:      hex.EncodeToString(sum[:]),
	}, true
}

func sameOrigin(a, b *url.URL) bool {
	if a == nil || b == nil {
		return false
	}
	schemeA, schemeB := strings.ToLower(a.Scheme), strings.ToLower(b.Scheme)
	if (schemeA != "http" && schemeA != "https") || schemeA != schemeB {
		return false
	}
	if !strings.EqualFold(a.Hostname(), b.Hostname()) {
		return false
	}
	return effectivePort(a) == effectivePort(b)
}

func effectivePort(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	if strings.EqualFold(u.Scheme, "https") {
		return "443"
	}
	return "80"
}

func isApplicableStyleMedia(mediaAttr string) bool {
	m := strings.ToLower(strings.TrimSpace(mediaAttr))
	if m == "" || m == "all" || m == "screen" {
		return true
	}
	if strings.Contains(m, "print") && !strings.Contains(m, "screen") && !strings.Contains(m, "all") {
		return false
	}
	if strings.Contains(m, "speech") || strings.Contains(m, "aural") ||
		strings.Contains(m, "braille") || strings.Contains(m, "embossed") || strings.Contains(m, "tty") {
		return false
	}
	return true
}

func sanitizeStyleMediaQuery(raw string) string {
	cleaned := strings.Join(strings.Fields(strings.TrimSpace(raw)), " ")
	if cleaned == "" || len(cleaned) > 256 {
		return ""
	}
	lower := strings.ToLower(cleaned)
	if lower == "all" || lower == "screen" || lower == "only screen" || lower == "only all" {
		return ""
	}
	if strings.ContainsAny(cleaned, "{};@<>\\\"'") ||
		strings.Contains(lower, "/*") ||
		strings.Contains(lower, "*/") ||
		strings.Contains(lower, "url(") ||
		strings.Contains(lower, "expression(") {
		return ""
	}
	return cleaned
}

func wrapStyleMedia(mediaAttr, css string) string {
	q := sanitizeStyleMediaQuery(mediaAttr)
	if q == "" {
		return css
	}
	return "@media " + q + " {\n" + css + "\n}"
}

func isStylesheetRel(rel string) bool {
	hasStylesheet := false
	for _, tok := range strings.Fields(strings.ToLower(rel)) {
		if tok == "alternate" {
			return false
		}
		if tok == "stylesheet" {
			hasStylesheet = true
		}
	}
	return hasStylesheet
}

type styleSlot struct {
	isInline bool
	css      string
	href     string
	media    string
}

type cssImportDirective struct {
	start int
	end   int
	href  string
	media string
}

// extractLeadingCSSImports scans valid leading @import statements (skipping leading
// whitespace, comments, and @charset) per CSS Syntax rules.
func extractLeadingCSSImports(css string) []cssImportDirective {
	var out []cssImportDirective
	n := len(css)
	i := 0
	for i < n && len(out) < maxStylesheets {
		for i < n {
			if css[i] == ' ' || css[i] == '\t' || css[i] == '\r' || css[i] == '\n' || css[i] == '\f' {
				i++
				continue
			}
			if i+1 < n && css[i] == '/' && css[i+1] == '*' {
				end := strings.Index(css[i+2:], "*/")
				if end < 0 {
					return out
				}
				i += end + 4
				continue
			}
			break
		}
		if i >= n || css[i] != '@' {
			break
		}
		stmtStart := i
		semi := findCSSImportSemicolon(css, i)
		if semi < 0 {
			break
		}
		stmt := strings.TrimSpace(css[stmtStart:semi])
		lower := strings.ToLower(stmt)
		if strings.HasPrefix(lower, "@charset") {
			i = semi + 1
			continue
		}
		if !strings.HasPrefix(lower, "@import") {
			break
		}
		rest := strings.TrimSpace(stmt[len("@import"):])
		href, media, ok := parseCSSImportTarget(rest)
		if ok {
			out = append(out, cssImportDirective{
				start: stmtStart,
				end:   semi + 1,
				href:  href,
				media: media,
			})
		}
		i = semi + 1
	}
	return out
}

func findCSSImportSemicolon(s string, from int) int {
	var quote byte
	parenDepth := 0
	for i := from; i < len(s); i++ {
		c := s[i]
		if c == '\\' {
			i++
			continue
		}
		if quote != 0 {
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
			continue
		}
		if c == '/' && i+1 < len(s) && s[i+1] == '*' {
			end := strings.Index(s[i+2:], "*/")
			if end < 0 {
				return -1
			}
			i += end + 3
			continue
		}
		switch c {
		case '(':
			parenDepth++
		case ')':
			if parenDepth > 0 {
				parenDepth--
			}
		case '{':
			return -1
		case ';':
			if parenDepth == 0 {
				return i
			}
		}
	}
	return -1
}

func parseCSSImportTarget(rest string) (href, media string, ok bool) {
	rest = strings.TrimSpace(rest)
	if rest == "" {
		return "", "", false
	}
	if rest[0] == '"' || rest[0] == '\'' {
		q := rest[0]
		end := 1
		for end < len(rest) {
			if rest[end] == '\\' {
				end += 2
				continue
			}
			if rest[end] == q {
				return strings.TrimSpace(rest[1:end]), strings.TrimSpace(rest[end+1:]), true
			}
			end++
		}
		return "", "", false
	}
	if len(rest) >= 4 && strings.EqualFold(rest[:4], "url(") {
		closeIdx := -1
		var quote byte
		for i := 4; i < len(rest); i++ {
			c := rest[i]
			if c == '\\' {
				i++
				continue
			}
			if quote != 0 {
				if c == quote {
					quote = 0
				}
				continue
			}
			if c == '"' || c == '\'' {
				quote = c
				continue
			}
			if c == ')' {
				closeIdx = i
				break
			}
		}
		if closeIdx < 0 {
			return "", "", false
		}
		inner := strings.TrimSpace(rest[4:closeIdx])
		if len(inner) >= 2 && (inner[0] == '"' || inner[0] == '\'') && inner[len(inner)-1] == inner[0] {
			inner = inner[1 : len(inner)-1]
		}
		return strings.TrimSpace(inner), strings.TrimSpace(rest[closeIdx+1:]), inner != ""
	}
	return "", "", false
}

type cssByteBudget struct {
	mu        sync.Mutex
	cond      *sync.Cond
	remaining int
	active    int
	closed    bool
}

func newCSSByteBudget(total int) *cssByteBudget {
	b := &cssByteBudget{remaining: max(0, total)}
	b.cond = sync.NewCond(&b.mu)
	return b
}

func (b *cssByteBudget) close() {
	b.mu.Lock()
	b.closed = true
	b.cond.Broadcast()
	b.mu.Unlock()
}

func (b *cssByteBudget) acquire(maxGrant int) (int, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for !b.closed && b.remaining <= 0 && b.active > 0 {
		b.cond.Wait()
	}
	if b.closed || b.remaining <= 0 {
		return 0, false
	}
	grant := min(maxGrant, b.remaining)
	b.remaining -= grant
	b.active++
	return grant, true
}

func (b *cssByteBudget) release(grant, bytesRead int) {
	b.mu.Lock()
	b.active--
	if bytesRead < 0 {
		bytesRead = 0
	}
	if bytesRead > grant {
		bytesRead = grant
	}
	b.remaining += grant - bytesRead
	b.cond.Broadcast()
	b.mu.Unlock()
}

type fetchedStylesheet struct {
	css      string
	finalURL *url.URL
}

type stylesheetCollectionStats struct {
	declaredExternal int
	fetchedExternal  int
}

func collectDocumentStylesheets(ctx context.Context, doc *html.Node, base *url.URL, client *http.Client) []StyleSheetInput {
	sheets, _ := collectDocumentStylesheetsWithStats(ctx, doc, base, client)
	return sheets
}

// collectDocumentStylesheetsWithStats gathers inline <style> blocks and fetches bounded,
// SSRF-safe external <link rel="stylesheet"> assets (including cross-origin CDNs,
// dark-mode media sheets, and 1-level @import expansion) in exact DOM cascade order.
// Caps: <= maxStylesheets (16) unique external fetches, <= maxAppliedStylesheets (16)
// applied cascade positions, <= 512 KiB per sheet, and <= 2 MiB aggregate decoded
// bytes enforced before/during downloading across inline + external + imported sheets.
func collectDocumentStylesheetsWithStats(ctx context.Context, doc *html.Node, base *url.URL, client *http.Client) ([]StyleSheetInput, stylesheetCollectionStats) {
	if doc == nil {
		return nil, stylesheetCollectionStats{}
	}

	var slots []styleSlot
	var uniqueURLs []string
	seenURL := make(map[string]bool)
	inlineBytes := 0

	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if len(slots) >= maxAppliedStylesheets {
			return
		}
		if n.Type == html.ElementNode {
			tag := strings.ToLower(n.Data)
			switch tag {
			case "style":
				// Collect both HTML <style> and inline SVG <style> blocks in exact DOM cascade order
				// (skipping strictly non-screen media like print/speech).
				mediaAttr := getAttr(n, "media")
				if isApplicableStyleMedia(mediaAttr) {
					var b strings.Builder
					for c := n.FirstChild; c != nil; c = c.NextSibling {
						if c.Type == html.TextNode {
							b.WriteString(c.Data)
						}
					}
					css := b.String()
					if strings.TrimSpace(css) != "" && len(css) <= maxSingleStylesheetBytes && inlineBytes+len(css) <= maxTotalCSSBytes {
						inlineBytes += len(css)
						slots = append(slots, styleSlot{isInline: true, css: css, media: mediaAttr})
					}
				}
				return
			case "link":
				mediaAttr := getAttr(n, "media")
				if client != nil && base != nil && !hasAttr(n, "disabled") && isStylesheetRel(getAttr(n, "rel")) && isApplicableStyleMedia(mediaAttr) {
					href := strings.TrimSpace(getAttr(n, "href"))
					if href != "" {
						u, err := url.Parse(href)
						if err == nil {
							u = base.ResolveReference(u)
							u.Fragment = ""
							if (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" && u.User == nil {
								resolved := u.String()
								if seenURL[resolved] {
									slots = append(slots, styleSlot{href: resolved, media: mediaAttr})
								} else if len(uniqueURLs) < maxStylesheets {
									seenURL[resolved] = true
									uniqueURLs = append(uniqueURLs, resolved)
									slots = append(slots, styleSlot{href: resolved, media: mediaAttr})
								}
							}
						}
					}
				}
				return
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)

	remainingDownloadBudget := maxTotalCSSBytes - inlineBytes
	fetched := make(map[string]fetchedStylesheet, len(uniqueURLs))
	if remainingDownloadBudget > 0 && client != nil && base != nil {
		if ctx == nil {
			ctx = context.Background()
		}
		budgetCtx, cancel := context.WithTimeout(ctx, cssFetchBudget)
		defer cancel()

		cssClient := &http.Client{
			Transport: client.Transport,
			Timeout:   cssFetchReqTimeout,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if req.URL.User != nil {
					return errors.New("stylesheet redirect contains credentials")
				}
				if len(via) >= 6 {
					return errors.New("too many redirects")
				}
				if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
					return errors.New("unsupported redirect scheme")
				}
				if client.CheckRedirect != nil {
					return client.CheckRedirect(req, via)
				}
				return nil
			},
		}

		budget := newCSSByteBudget(remainingDownloadBudget)
		stopCancel := context.AfterFunc(budgetCtx, budget.close)
		defer stopCancel()

		fetchBatch := func(targets []string) {
			if len(targets) == 0 {
				return
			}
			var (
				mu  sync.Mutex
				wg  sync.WaitGroup
				sem = make(chan struct{}, cssFetchConcurrency)
			)
			for _, target := range targets {
				if budgetCtx.Err() != nil {
					break
				}
				grant, ok := budget.acquire(maxSingleStylesheetBytes)
				if !ok {
					break
				}
				select {
				case sem <- struct{}{}:
				case <-budgetCtx.Done():
					budget.release(grant, 0)
					break
				}
				if budgetCtx.Err() != nil {
					budget.release(grant, 0)
					<-sem
					break
				}
				wg.Add(1)
				go func(cssURL string, maxRead int) {
					defer wg.Done()
					defer func() { <-sem }()
					css, finalURL, bytesRead, ok := fetchSingleStylesheet(budgetCtx, cssClient, cssURL, maxRead)
					budget.release(maxRead, bytesRead)
					if ok {
						mu.Lock()
						fetched[cssURL] = fetchedStylesheet{css: css, finalURL: finalURL}
						mu.Unlock()
					}
				}(target, grant)
			}
			wg.Wait()
		}

		fetchBatch(uniqueURLs)

		// Bounded 1-level @import expansion sharing the exact same maxStylesheets & byte budget.
		var importURLs []string
		collectImports := func(css string, sheetBase *url.URL) {
			if sheetBase == nil || len(uniqueURLs)+len(importURLs) >= maxStylesheets {
				return
			}
			for _, imp := range extractLeadingCSSImports(css) {
				if len(uniqueURLs)+len(importURLs) >= maxStylesheets {
					break
				}
				if imp.media != "" && !isApplicableStyleMedia(imp.media) {
					continue
				}
				u, err := url.Parse(imp.href)
				if err != nil {
					continue
				}
				u = sheetBase.ResolveReference(u)
				u.Fragment = ""
				if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
					continue
				}
				resolved := u.String()
				if seenURL[resolved] {
					continue
				}
				seenURL[resolved] = true
				importURLs = append(importURLs, resolved)
			}
		}
		for _, slot := range slots {
			if slot.isInline {
				collectImports(slot.css, base)
			} else if fs, ok := fetched[slot.href]; ok {
				sheetBase := fs.finalURL
				if sheetBase == nil {
					sheetBase, _ = url.Parse(slot.href)
				}
				collectImports(fs.css, sheetBase)
			}
		}
		fetchBatch(importURLs)
	}

	inlineImports := func(css string, sheetBase *url.URL) string {
		if sheetBase == nil || !strings.Contains(strings.ToLower(css), "@import") {
			return css
		}
		imps := extractLeadingCSSImports(css)
		if len(imps) == 0 {
			return css
		}
		var b strings.Builder
		pos := 0
		for _, imp := range imps {
			b.WriteString(css[pos:imp.start])
			pos = imp.end
			if imp.media != "" && !isApplicableStyleMedia(imp.media) {
				continue
			}
			u, err := url.Parse(imp.href)
			if err != nil {
				continue
			}
			u = sheetBase.ResolveReference(u)
			u.Fragment = ""
			if fs, ok := fetched[u.String()]; ok && fs.css != "" {
				part := fs.css
				if imp.media != "" {
					part = wrapStyleMedia(imp.media, part)
				}
				if b.Len()+len(part)+len(css)-pos <= maxSingleStylesheetBytes {
					b.WriteString(part)
					b.WriteByte('\n')
				}
			}
		}
		b.WriteString(css[pos:])
		return b.String()
	}

	var (
		out        []StyleSheetInput
		totalBytes int
	)
	for _, slot := range slots {
		if len(out) >= maxAppliedStylesheets {
			break
		}
		css := slot.css
		sheetBase := base
		if !slot.isInline {
			fs, ok := fetched[slot.href]
			if !ok {
				continue
			}
			css = fs.css
			if fs.finalURL != nil {
				sheetBase = fs.finalURL
			} else if parsed, err := url.Parse(slot.href); err == nil {
				sheetBase = parsed
			}
		}
		css = inlineImports(css, sheetBase)
		css = wrapStyleMedia(slot.media, css)
		if len(css) == 0 || len(css) > maxSingleStylesheetBytes {
			continue
		}
		if totalBytes+len(css) > maxTotalCSSBytes {
			continue
		}
		totalBytes += len(css)
		out = append(out, StyleSheetInput{
			CSS:      css,
			IsInline: slot.isInline,
		})
	}
	stats := stylesheetCollectionStats{
		declaredExternal: len(uniqueURLs),
	}
	for _, u := range uniqueURLs {
		if _, ok := fetched[u]; ok {
			stats.fetchedExternal++
		}
	}
	return out, stats
}

func fetchSingleStylesheet(ctx context.Context, client *http.Client, rawURL string, maxRead int) (css string, finalURL *url.URL, bytesRead int, ok bool) {
	if maxRead <= 0 {
		return "", nil, 0, false
	}
	if maxRead > maxSingleStylesheetBytes {
		maxRead = maxSingleStylesheetBytes
	}
	reqCtx, cancel := context.WithTimeout(ctx, cssFetchReqTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", nil, 0, false
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; wzyrm/1.0; +https://github.com/user1303836/wzyrm)")
	req.Header.Set("Accept", "text/css,*/*;q=0.1")

	resp, err := client.Do(req)
	if err != nil {
		return "", nil, 0, false
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK || strings.TrimSpace(resp.Header.Get("Content-Range")) != "" || resp.ContentLength > int64(maxRead) {
		return "", nil, 0, false
	}
	ct := strings.ToLower(strings.TrimSpace(strings.Split(resp.Header.Get("Content-Type"), ";")[0]))
	if ct != "text/css" {
		return "", nil, 0, false
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, int64(maxRead)+1))
	bytesRead = len(body)
	if err != nil || bytesRead == 0 || bytesRead > maxRead {
		return "", nil, min(bytesRead, maxRead), false
	}
	if resp.ContentLength > 0 && int64(bytesRead) != resp.ContentLength {
		return "", nil, bytesRead, false
	}
	var resolved *url.URL
	if resp.Request != nil {
		resolved = resp.Request.URL
	}
	return string(body), resolved, bytesRead, true
}
