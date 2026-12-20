package unfurl

import (
	"bytes"
	"context"
	"encoding/binary"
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

	"github.com/user1303836/wzyrm/internal/model"
)

const (
	maxArticleImages        = 40
	maxArticleImageBytes    = 15 * 1024 * 1024
	maxArticleSVGBytes      = 5 * 1024 * 1024
	articleImageConcurrency = 4
	articleImageBudget      = 45 * time.Second
	maxTransparencyPixels   = 4_000_000
	maxSVGXMLTokens         = 250_000
)

var (
	fenceLineRe = regexp.MustCompile(`^[ \t]*(` + "`{3,}|~{3,})(.*)$")
	mdImageRe   = regexp.MustCompile(`!\[[^\[\]\n]*\]\(((?:[^()\[\]\n]|\([^()\[\]\n]*\))+)\)`)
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
	lines := strings.Split(strings.ReplaceAll(md, "\r\n", "\n"), "\n")
	var urls []string
	seen := make(map[string]bool)
	var fenceChar byte
	var fenceLen int

	for _, line := range lines {
		if m := fenceLineRe.FindStringSubmatch(line); m != nil {
			marker := m[1]
			rest := strings.TrimSpace(m[2])
			if fenceLen == 0 {
				if !(marker[0] == '`' && strings.ContainsRune(rest, '`')) {
					fenceChar = marker[0]
					fenceLen = len(marker)
					continue
				}
			} else if marker[0] == fenceChar && len(marker) >= fenceLen && rest == "" {
				fenceLen = 0
				fenceChar = 0
				continue
			}
		}
		if fenceLen > 0 {
			continue
		}
		cleaned := stripInlineCodeSpans(line)
		for _, m := range mdImageRe.FindAllStringSubmatch(cleaned, -1) {
			raw := strings.TrimSpace(m[1])
			if raw == "" || seen[raw] {
				continue
			}
			u, err := url.Parse(raw)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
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

// DetectBlobContentType sniffs image formats including SVG, AVIF, WebP, and ICO
// from initial header bytes before falling back to http.DetectContentType.
func DetectBlobContentType(head []byte) string {
	if mime := detectArticleImageMagic(head); mime != "" {
		return mime
	}
	if len(head) >= 4 && head[0] == 0x00 && head[1] == 0x00 && (head[2] == 0x01 || head[2] == 0x02) && head[3] == 0x00 {
		return "image/x-icon"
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
	if isAVIFMagic(head) {
		return "image/avif"
	}
	if isSVGMagic(head) {
		return "image/svg+xml"
	}
	return ""
}

func isAVIFMagic(head []byte) bool {
	if len(head) < 12 || string(head[4:8]) != "ftyp" {
		return false
	}
	boxSize := int(binary.BigEndian.Uint32(head[0:4]))
	if boxSize < 12 {
		return false
	}
	if boxSize > len(head) {
		boxSize = len(head)
	}
	major := string(head[8:12])
	if major == "avif" || major == "avis" {
		return true
	}
	for off := 16; off+4 <= boxSize; off += 4 {
		brand := string(head[off : off+4])
		if brand == "avif" || brand == "avis" {
			return true
		}
	}
	return false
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
	urls := ExtractMarkdownImageURLs(articleMD, maxArticleImages)
	if len(urls) == 0 {
		return nil
	}
	budgetCtx, cancel := context.WithTimeout(ctx, articleImageBudget)
	defer cancel()

	results := make([]*model.LinkMedia, len(urls))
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
			if m, ok := w.cacheArticleImage(budgetCtx, imgURL); ok {
				results[idx] = &m
			}
		}(i, rawURL)
	}
	wg.Wait()

	var out []model.LinkMedia
	for _, r := range results {
		if r != nil {
			out = append(out, *r)
		}
	}
	return out
}

func (w *Worker) cacheArticleImage(ctx context.Context, rawURL string) (model.LinkMedia, bool) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return model.LinkMedia{}, false
	}
	reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, u.String(), nil)
	if err != nil {
		return model.LinkMedia{}, false
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; wzyrm/1.0; +https://github.com/user1303836/wzyrm)")
	req.Header.Set("Accept", "image/avif,image/webp,image/png,image/jpeg,image/gif,image/svg+xml,*/*;q=0.5")

	resp, err := w.client.Do(req)
	if err != nil {
		return model.LinkMedia{}, false
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK || resp.ContentLength > maxArticleImageBytes {
		return model.LinkMedia{}, false
	}
	if isRejectedImageHeaderCT(resp.Header.Get("Content-Type")) {
		return model.LinkMedia{}, false
	}

	limited := http.MaxBytesReader(nil, resp.Body, maxArticleImageBytes)
	head := make([]byte, 4096)
	n, readErr := io.ReadFull(limited, head)
	if readErr != nil && !errors.Is(readErr, io.EOF) && !errors.Is(readErr, io.ErrUnexpectedEOF) {
		return model.LinkMedia{}, false
	}
	head = head[:n]
	mime := detectArticleImageMagic(head)
	if mime == "" {
		return model.LinkMedia{}, false
	}

	maxAllowed := int64(maxArticleImageBytes)
	if mime == "image/svg+xml" {
		maxAllowed = maxArticleSVGBytes
		if resp.ContentLength > maxAllowed {
			return model.LinkMedia{}, false
		}
	}

	tmp, err := os.CreateTemp(w.store.TempDir, "article-img-*")
	if err != nil {
		return model.LinkMedia{}, false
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
		return model.LinkMedia{}, false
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
			return model.LinkMedia{}, false
		}
		written += nc
	}
	if written == 0 || written > maxAllowed || resp.ContentLength > 0 && written != resp.ContentLength {
		tmp.Close()
		return model.LinkMedia{}, false
	}
	if err := tmp.Close(); err != nil {
		return model.LinkMedia{}, false
	}

	width, height, transparent, valid := inspectImageFile(tmpPath, mime)
	if !valid {
		return model.LinkMedia{}, false
	}

	hash, size, err := w.store.CommitTempFile(ctx, tmpPath)
	if err != nil || hash == "" {
		return model.LinkMedia{}, false
	}
	cleanup = false

	return model.LinkMedia{
		URL:         rawURL,
		BlobHash:    hash,
		BlobURL:     "/api/v1/blobs/" + hash,
		MimeType:    mime,
		Width:       width,
		Height:      height,
		SizeBytes:   size,
		Transparent: transparent,
	}, true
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
