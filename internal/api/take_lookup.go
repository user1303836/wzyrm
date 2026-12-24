package api

import (
	"bytes"
	"container/list"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/storage"
)

const (
	takeLookupMaxBodyBytes       = 8 << 10   // 8 KiB
	takeVerifyMaxBodyBytes       = 64 << 10  // 64 KiB
	takeMaxAuditionInputBytes    = 2_880_044 // 10 s stereo 48 kHz 24-bit PCM WAV + 44 B header
	takeMaxAuditionFloatBytes    = 7_680_000
	takeMaxAuditionSeconds       = 10
	takeMaxWAVChunks             = 256
	takeAuditionProbeConcurrency = 4
	takeAuditionCacheMaxEntries  = 2048
)

var (
	// Configurable test seams; production defaults cap cold WAV probing well below the 10 s UI deadline.
	takeAuditionProbeTotalBudget = 1500 * time.Millisecond
	takeAuditionColdBytesBudget  = int64(takeMaxAuditionInputBytes)

	errTakeInvalidJSON  = errors.New("invalid json")
	errTakeDuplicateKey = errors.New("duplicate json key")
	errTakeBodyTooLarge = errors.New("request body too large")
)

type takeLookupRequest struct {
	SHA256    string `json:"sha256"`
	ChannelID string `json:"channel_id,omitempty"`
}

type takeVerifyRequest struct {
	SeedSHA256 string                `json:"seed_sha256"`
	Targets    []db.TakeVerifyTarget `json:"targets"`
}

type takeWAVCacheKey struct {
	storePtr uintptr
	dataDir  string
	backend  string
	sha256   string
	size     int64
}

type takeWAVCacheEntry struct {
	key      takeWAVCacheKey
	eligible bool
}

type takeWAVLRU struct {
	mu      sync.Mutex
	maxSize int
	items   map[takeWAVCacheKey]*list.Element
	order   *list.List
}

var takeWAVCache = &takeWAVLRU{
	maxSize: takeAuditionCacheMaxEntries,
	items:   make(map[takeWAVCacheKey]*list.Element),
	order:   list.New(),
}

func (c *takeWAVLRU) Get(key takeWAVCacheKey) (bool, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if elem, ok := c.items[key]; ok {
		c.order.MoveToFront(elem)
		return elem.Value.(takeWAVCacheEntry).eligible, true
	}
	return false, false
}

func (c *takeWAVLRU) Put(key takeWAVCacheKey, eligible bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if elem, ok := c.items[key]; ok {
		elem.Value = takeWAVCacheEntry{key: key, eligible: eligible}
		c.order.MoveToFront(elem)
		return
	}
	if c.order.Len() >= c.maxSize {
		if oldest := c.order.Back(); oldest != nil {
			c.order.Remove(oldest)
			delete(c.items, oldest.Value.(takeWAVCacheEntry).key)
		}
	}
	elem := c.order.PushFront(takeWAVCacheEntry{key: key, eligible: eligible})
	c.items[key] = elem
}

func takeStoreCacheIdentity(s *Server, st storage.BlobStore) (uintptr, string, string) {
	var ptr uintptr
	if v := reflect.ValueOf(st); v.IsValid() && v.Kind() == reflect.Pointer {
		ptr = v.Pointer()
	}
	dataDir := ""
	if s != nil && s.cfg != nil {
		dataDir = s.cfg.DataDir
	}
	return ptr, dataDir, st.BackendName()
}

func isJSONContentType(r *http.Request) bool {
	raw := strings.TrimSpace(r.Header.Get("Content-Type"))
	if raw == "" {
		return false
	}
	mediaType, _, err := mime.ParseMediaType(raw)
	return err == nil && strings.EqualFold(mediaType, "application/json")
}

func decodeStrictTakeJSON(w http.ResponseWriter, r *http.Request, maxBytes int64, dst any) error {
	limited := http.MaxBytesReader(w, r.Body, maxBytes)
	raw, err := io.ReadAll(limited)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return errTakeBodyTooLarge
		}
		return errTakeInvalidJSON
	}
	if int64(len(raw)) > maxBytes {
		return errTakeBodyTooLarge
	}

	// Reject duplicate keys anywhere in the JSON document and require a single root JSON object.
	dec := json.NewDecoder(bytes.NewReader(raw))
	tok, err := dec.Token()
	if err != nil {
		return errTakeInvalidJSON
	}
	delim, ok := tok.(json.Delim)
	if !ok || delim != '{' {
		return errTakeInvalidJSON
	}
	if err := validateJSONObjectNoDupKeys(dec); err != nil {
		return err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errTakeInvalidJSON
	}

	strict := json.NewDecoder(bytes.NewReader(raw))
	strict.DisallowUnknownFields()
	if err := strict.Decode(dst); err != nil {
		return errTakeInvalidJSON
	}
	if err := strict.Decode(new(any)); !errors.Is(err, io.EOF) {
		return errTakeInvalidJSON
	}
	return nil
}

func isLowerSnakeASCIIKey(key string) bool {
	if key == "" {
		return false
	}
	for i := 0; i < len(key); i++ {
		c := key[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_') {
			return false
		}
	}
	return true
}

func validateJSONObjectNoDupKeys(dec *json.Decoder) error {
	seen := make(map[string]struct{})
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return errTakeInvalidJSON
		}
		key, ok := tok.(string)
		if !ok || !isLowerSnakeASCIIKey(key) {
			return errTakeInvalidJSON
		}
		if _, dup := seen[key]; dup {
			return errTakeDuplicateKey
		}
		seen[key] = struct{}{}
		if err := validateJSONValueNoDupKeys(dec); err != nil {
			return err
		}
	}
	tok, err := dec.Token()
	if err != nil {
		return errTakeInvalidJSON
	}
	if d, ok := tok.(json.Delim); !ok || d != '}' {
		return errTakeInvalidJSON
	}
	return nil
}

func validateJSONValueNoDupKeys(dec *json.Decoder) error {
	tok, err := dec.Token()
	if err != nil {
		return errTakeInvalidJSON
	}
	delim, ok := tok.(json.Delim)
	if !ok {
		return nil
	}
	switch delim {
	case '{':
		return validateJSONObjectNoDupKeys(dec)
	case '[':
		for dec.More() {
			if err := validateJSONValueNoDupKeys(dec); err != nil {
				return err
			}
		}
		end, err := dec.Token()
		if err != nil {
			return errTakeInvalidJSON
		}
		if d, ok := end.(json.Delim); !ok || d != ']' {
			return errTakeInvalidJSON
		}
		return nil
	default:
		return errTakeInvalidJSON
	}
}

func (s *Server) handleTakeLookup(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")

	if !isJSONContentType(r) {
		writeError(w, http.StatusUnsupportedMediaType, "Content-Type must be application/json")
		return
	}

	var req takeLookupRequest
	if err := decodeStrictTakeJSON(w, r, takeLookupMaxBodyBytes, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid take lookup request")
		return
	}
	if !db.IsValidSHA256Hex(req.SHA256) {
		writeError(w, http.StatusBadRequest, "sha256 must be 64 lowercase hex characters")
		return
	}

	// Leave Now zero so TakeLookup samples time inside its read-only tx AFTER acquiring the SQLite connection.
	res, err := s.db.TakeLookup(r.Context(), db.TakeLookupInput{
		SHA256:    req.SHA256,
		ChannelID: req.ChannelID,
		Scope:     liveScopeFromAuth(authFromCtx(r.Context())),
	})
	if err != nil {
		mapDBError(w, err)
		return
	}

	// Perform bounded, cached, context-aware WAV header/structure inspection strictly AFTER the DB tx is closed.
	s.annotateTakeAuditionEligibility(r.Context(), res)

	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleTakeVerify(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")

	if !isJSONContentType(r) {
		writeError(w, http.StatusUnsupportedMediaType, "Content-Type must be application/json")
		return
	}

	var req takeVerifyRequest
	if err := decodeStrictTakeJSON(w, r, takeVerifyMaxBodyBytes, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid take verify request")
		return
	}
	if !db.IsValidSHA256Hex(req.SeedSHA256) || len(req.Targets) == 0 || len(req.Targets) > db.TakeMaxVerifyTargets {
		writeError(w, http.StatusBadRequest, "expected a 64-character lowercase hex seed_sha256 and 1 to 64 targets")
		return
	}
	for _, t := range req.Targets {
		if t.ItemID == "" || t.AttachmentID == "" {
			writeError(w, http.StatusBadRequest, "each target requires item_id and attachment_id")
			return
		}
		if t.ExpectedHash != "" && !db.IsValidSHA256Hex(t.ExpectedHash) {
			writeError(w, http.StatusBadRequest, "expected_hash must be 64 lowercase hex characters")
			return
		}
		if t.ExpectedSize != nil && *t.ExpectedSize < 0 {
			writeError(w, http.StatusBadRequest, "expected_size must be non-negative")
			return
		}
	}

	// Leave Now zero so TakeVerify samples time inside its read-only tx AFTER acquiring the SQLite connection.
	res, err := s.db.TakeVerify(r.Context(), db.TakeVerifyInput{
		SeedSHA256: req.SeedSHA256,
		Targets:    req.Targets,
		Scope:      liveScopeFromAuth(authFromCtx(r.Context())),
	})
	if err != nil {
		writeTakeVerifyError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func writeTakeVerifyError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, db.ErrTakeSeedRemoved):
		writeJSON(w, http.StatusConflict, map[string]string{
			"error": "This file is no longer saved alongside the original.",
			"code":  "seed_removed",
		})
	case errors.Is(err, db.ErrTakeTargetChanged):
		writeJSON(w, http.StatusConflict, map[string]string{
			"error": "This file changed on the hub since you checked.",
			"code":  "target_changed",
		})
	case errors.Is(err, db.ErrTakeVirtualTarget):
		writeJSON(w, http.StatusConflict, map[string]string{
			"error": "This item is not a managed original file.",
			"code":  "virtual_target",
		})
	case errors.Is(err, db.ErrTakeSelfTarget):
		writeJSON(w, http.StatusConflict, map[string]string{
			"error": "Choose another file saved on this post, not the original file itself.",
			"code":  "self_target",
		})
	case errors.Is(err, db.ErrForbidden):
		writeError(w, http.StatusForbidden, "forbidden")
	case errors.Is(err, db.ErrNotFound):
		writeError(w, http.StatusNotFound, "This file is no longer available on the hub.")
	default:
		mapDBError(w, err)
	}
}

func isTakeWAVCandidate(att db.TakeAttachment) bool {
	if att.Size <= 44 || att.Size > takeMaxAuditionInputBytes {
		return false
	}
	if strings.HasSuffix(strings.ToLower(att.Filename), ".wav") {
		return true
	}
	mimeType := strings.ToLower(strings.TrimSpace(strings.Split(att.MimeType, ";")[0]))
	switch mimeType {
	case "audio/wav", "audio/x-wav", "audio/wave", "audio/vnd.wave":
		return true
	default:
		return false
	}
}

func (s *Server) annotateTakeAuditionEligibility(ctx context.Context, res *db.TakeLookupResult) {
	if res == nil || s.store == nil || s.store.Store == nil || !res.Capabilities.CanReadContent {
		return
	}
	if ctx.Err() != nil {
		return
	}

	st := s.store.Store
	storePtr, dataDir, backend := takeStoreCacheIdentity(s, st)

	type probeItem struct {
		sha  string
		size int64
		key  takeWAVCacheKey
	}

	resolved := make(map[takeWAVCacheKey]bool)
	queued := make(map[takeWAVCacheKey]bool)
	var uncached []probeItem

	for pi := range res.Posts {
		for ci := range res.Posts[pi].Companions {
			att := &res.Posts[pi].Companions[ci]
			if !isTakeWAVCandidate(*att) {
				continue
			}
			key := takeWAVCacheKey{
				storePtr: storePtr,
				dataDir:  dataDir,
				backend:  backend,
				sha256:   att.SHA256,
				size:     att.Size,
			}
			if elig, hit := takeWAVCache.Get(key); hit {
				resolved[key] = elig
				continue
			}
			if !queued[key] {
				queued[key] = true
				uncached = append(uncached, probeItem{sha: att.SHA256, size: att.Size, key: key})
			}
		}
	}

	if len(uncached) > 0 && ctx.Err() == nil {
		probeCtx, cancel := context.WithTimeout(ctx, takeAuditionProbeTotalBudget)
		defer cancel()

		var (
			mu        sync.Mutex
			nextIdx   int
			coldBytes int64
			wg        sync.WaitGroup
		)

		workers := takeAuditionProbeConcurrency
		if len(uncached) < workers {
			workers = len(uncached)
		}
		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for {
					if probeCtx.Err() != nil {
						return
					}
					mu.Lock()
					if nextIdx >= len(uncached) || probeCtx.Err() != nil {
						mu.Unlock()
						return
					}
					item := uncached[nextIdx]
					nextIdx++
					_, isLocal := st.LocalPath(item.sha)
					if !isLocal && coldBytes >= takeAuditionColdBytesBudget {
						mu.Unlock()
						return
					}
					mu.Unlock()

					if probeCtx.Err() != nil {
						return
					}

					var reserved int64
					if !isLocal {
						// Preflight cold remote objects via Stat (HEAD: 0 body bytes) before Open so an
						// inconsistent DB size never pulls oversized objects into cache.
						statSize, statErr := st.Stat(probeCtx, item.sha)
						if probeCtx.Err() != nil {
							return
						}
						if statErr == nil {
							if statSize != item.size || statSize <= 44 || statSize > takeMaxAuditionInputBytes {
								continue
							}
							mu.Lock()
							if coldBytes > 0 && coldBytes+statSize > takeAuditionColdBytesBudget {
								mu.Unlock()
								continue
							}
							coldBytes += statSize
							reserved = statSize
							mu.Unlock()
						} else if errors.Is(statErr, storage.ErrBlobNotFound) {
							continue
						} else {
							// Store does not support Stat; reserve expected size before Open and reconcile actual size below.
							mu.Lock()
							if coldBytes > 0 && coldBytes+item.size > takeAuditionColdBytesBudget {
								mu.Unlock()
								continue
							}
							coldBytes += item.size
							reserved = item.size
							mu.Unlock()
						}
					}

					if probeCtx.Err() != nil {
						return
					}

					remainingBudget := int64(takeMaxAuditionInputBytes)
					if !isLocal {
						mu.Lock()
						rem := takeAuditionColdBytesBudget - (coldBytes - reserved)
						mu.Unlock()
						if rem <= 0 {
							return
						}
						if rem < remainingBudget {
							remainingBudget = rem
						}
					}
					elig, actualSize, bytesRead, cacheable := probeWAVBlobAuditionEligible(probeCtx, st, item.sha, item.size, remainingBudget)
					if !isLocal {
						// Charge actual transferred/read bytes (not just untrusted DB metadata) against the hard cold budget.
						charged := actualSize
						if bytesRead > charged {
							charged = bytesRead
						}
						if charged > reserved {
							mu.Lock()
							coldBytes += charged - reserved
							mu.Unlock()
						}
					}
					if cacheable && probeCtx.Err() == nil {
						takeWAVCache.Put(item.key, elig)
					}
					if elig {
						mu.Lock()
						resolved[item.key] = true
						mu.Unlock()
					}
				}
			}()
		}
		wg.Wait()
	}

	for pi := range res.Posts {
		for ci := range res.Posts[pi].Companions {
			att := &res.Posts[pi].Companions[ci]
			if !isTakeWAVCandidate(*att) {
				continue
			}
			key := takeWAVCacheKey{
				storePtr: storePtr,
				dataDir:  dataDir,
				backend:  backend,
				sha256:   att.SHA256,
				size:     att.Size,
			}
			att.AuditionEligible = resolved[key]
		}
	}
}

type boundedWAVReadSeeker struct {
	rs       io.ReadSeeker
	maxBytes int64
	read     int64
	exceeded bool
}

func (b *boundedWAVReadSeeker) Read(p []byte) (int, error) {
	if b.read >= b.maxBytes {
		b.exceeded = true
		return 0, io.ErrUnexpectedEOF
	}
	rem := b.maxBytes - b.read
	if int64(len(p)) > rem {
		p = p[:rem]
	}
	n, err := b.rs.Read(p)
	b.read += int64(n)
	return n, err
}

func (b *boundedWAVReadSeeker) Seek(offset int64, whence int) (int64, error) {
	return b.rs.Seek(offset, whence)
}

func probeWAVBlobAuditionEligible(ctx context.Context, st storage.BlobStore, blobHash string, expectedSize, maxBudget int64) (eligible bool, actualSize int64, bytesRead int64, cacheable bool) {
	if ctx.Err() != nil || maxBudget <= 0 {
		return false, 0, 0, false
	}
	rc, actualSize, err := st.Open(ctx, blobHash)
	if err != nil {
		return false, 0, 0, false
	}
	defer rc.Close()
	if ctx.Err() != nil {
		return false, actualSize, 0, false
	}
	if actualSize != expectedSize || actualSize <= 44 || actualSize > takeMaxAuditionInputBytes {
		return false, actualSize, 0, false
	}
	readCap := expectedSize
	if maxBudget > 0 && maxBudget < readCap {
		readCap = maxBudget
	}
	if readCap > takeMaxAuditionInputBytes {
		readCap = takeMaxAuditionInputBytes
	}
	bounded := &boundedWAVReadSeeker{rs: rc, maxBytes: readCap}
	ok := inspectCanonicalWAVStructure(ctx, bounded, actualSize)
	if bounded.exceeded {
		return false, actualSize, bounded.read, false
	}
	return ok, actualSize, bounded.read, true
}

// inspectCanonicalWAVStructure reads strictly bounded RIFF/WAVE header and chunk metadata
// (never reading full PCM payloads) and returns true ONLY for canonical mono/stereo PCM16
// or packed PCM24 at 44100 or 48000 Hz, <= 10 s, fmt strictly before data, valid odd-byte
// RIFF chunk padding, exact frame alignment, and exact chunk end.
func inspectCanonicalWAVStructure(ctx context.Context, r io.ReadSeeker, actualSize int64) bool {
	if actualSize <= 44 || actualSize > takeMaxAuditionInputBytes {
		return false
	}
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return false
	}
	var riffHdr [12]byte
	if _, err := io.ReadFull(r, riffHdr[:]); err != nil {
		return false
	}
	if string(riffHdr[0:4]) != "RIFF" || string(riffHdr[8:12]) != "WAVE" {
		return false
	}
	riffSize := int64(binary.LittleEndian.Uint32(riffHdr[4:8]))
	riffEnd := 8 + riffSize
	if riffSize < 36 || riffEnd != actualSize {
		return false
	}

	var (
		fmtFound      bool
		audioFormat   uint16
		channels      uint16
		sampleRate    uint32
		byteRate      uint32
		blockAlign    uint16
		bitsPerSample uint16

		dataFound  bool
		dataOffset int64
		dataSize   int64
	)

	offset := int64(12)
	for chunks := 0; offset < riffEnd; chunks++ {
		if ctx.Err() != nil {
			return false
		}
		if chunks >= takeMaxWAVChunks || offset+8 > riffEnd {
			return false
		}
		if _, err := r.Seek(offset, io.SeekStart); err != nil {
			return false
		}
		var chHdr [8]byte
		if _, err := io.ReadFull(r, chHdr[:]); err != nil {
			return false
		}
		chunkID := string(chHdr[0:4])
		chunkSize := int64(binary.LittleEndian.Uint32(chHdr[4:8]))
		chunkDataStart := offset + 8
		chunkDataEnd := chunkDataStart + chunkSize
		paddedEnd := chunkDataEnd + (chunkSize & 1)
		if chunkDataEnd > riffEnd || paddedEnd > riffEnd || paddedEnd > actualSize {
			return false
		}

		switch chunkID {
		case "fmt ":
			if fmtFound || dataFound {
				return false
			}
			if chunkSize != 16 && chunkSize != 18 {
				return false
			}
			var fmtBuf [18]byte
			if _, err := io.ReadFull(r, fmtBuf[:chunkSize]); err != nil {
				return false
			}
			if chunkSize == 18 && binary.LittleEndian.Uint16(fmtBuf[16:18]) != 0 {
				return false
			}
			audioFormat = binary.LittleEndian.Uint16(fmtBuf[0:2])
			channels = binary.LittleEndian.Uint16(fmtBuf[2:4])
			sampleRate = binary.LittleEndian.Uint32(fmtBuf[4:8])
			byteRate = binary.LittleEndian.Uint32(fmtBuf[8:12])
			blockAlign = binary.LittleEndian.Uint16(fmtBuf[12:14])
			bitsPerSample = binary.LittleEndian.Uint16(fmtBuf[14:16])
			fmtFound = true
		case "data":
			if !fmtFound || dataFound {
				return false
			}
			dataOffset = chunkDataStart
			dataSize = chunkSize
			dataFound = true
		}

		offset = paddedEnd
	}

	if offset != riffEnd || !fmtFound || !dataFound {
		return false
	}
	if audioFormat != 1 {
		return false
	}
	if channels != 1 && channels != 2 {
		return false
	}
	if sampleRate != 44100 && sampleRate != 48000 {
		return false
	}
	if bitsPerSample != 16 && bitsPerSample != 24 {
		return false
	}
	expectedBlockAlign := channels * (bitsPerSample / 8)
	expectedByteRate := sampleRate * uint32(expectedBlockAlign)
	if blockAlign != expectedBlockAlign || byteRate != expectedByteRate {
		return false
	}
	if dataSize <= 0 || dataOffset+dataSize > actualSize {
		return false
	}
	if dataSize%int64(blockAlign) != 0 {
		return false
	}
	frameCount := dataSize / int64(blockAlign)
	if frameCount <= 0 || frameCount > int64(sampleRate)*takeMaxAuditionSeconds {
		return false
	}
	floatBytes := frameCount * int64(channels) * 4
	return floatBytes <= takeMaxAuditionFloatBytes
}
