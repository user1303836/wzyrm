package backup

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
)

type block struct {
	Sum      string `json:"h"`
	Revision string `json:"r"`
}

type fileRecord struct {
	Sum    string  `json:"h"`
	Size   int64   `json:"n"`
	Blocks []block `json:"b"`
}

type inventory struct {
	Seq       int64                 `json:"seq"`
	Database  fileRecord            `json:"db"`
	Originals map[string]fileRecord `json:"files"`
	Linked    map[string]string     `json:"linked,omitempty"`
}

type point struct {
	Manifest
	Serial    uint64 `json:"serial"`
	DBSize    int64  `json:"db_size"`
	IndexSize int64  `json:"index_size"`
	IndexHash string `json:"index_hash"`
	inv       inventory
}

type repository struct {
	dest      Destination
	key       *keys
	namespace string
	objects   map[string]Object
	known     map[string]fileRecord
	trusted   map[string]string
	cache     *os.Root
	suspect   string
}

func openRepository(ctx context.Context, dest Destination, key *keys, library, dataDir string) (*repository, error) {
	objects, err := dest.List(ctx)
	if err != nil {
		dest.Close()
		return nil, err
	}
	r := &repository{dest: dest, key: key, objects: objects, known: make(map[string]fileRecord), trusted: make(map[string]string)}
	if library != "" {
		r.namespace = key.namespace(library)
	}
	if dataDir != "" {
		dir := filepath.Join(dataDir, "backup-cache", key.id)
		if os.MkdirAll(dir, 0o700) == nil {
			r.cache, _ = os.OpenRoot(dir)
		}
	}
	return r, nil
}

func (r *repository) close() {
	if r.cache != nil {
		r.cache.Close()
	}
	r.dest.Close()
}

func (r *repository) blockName(kind, sum string) string {
	return r.namespace + kind + r.key.mac(kind+"/"+sum)
}

func (r *repository) indexName(p point, i int64) string {
	return r.blockName("i", p.LatestSnapshot+"/"+strconv.FormatInt(i, 10))
}

func (r *repository) cacheName(obj Object) string {
	return digest([]byte(obj.Name + "\x00" + obj.Revision + "\x00" + strconv.FormatInt(obj.Size, 10)))
}

// Only encrypted commit records and inventories are cached. Recovery and deep
// verification always open the repository with the cache disabled.
func (r *repository) read(ctx context.Context, name string, metadata bool) ([]byte, error) {
	obj, ok := r.objects[name]
	if !ok {
		return nil, errMissing
	}
	if obj.Size < overhead || obj.Size > blockSize+overhead {
		return nil, errIntegrity
	}
	cache := metadata && r.cache != nil && obj.Revision != ""
	if cache {
		if f, err := r.cache.Open(r.cacheName(obj)); err == nil {
			data, err := readBlock(f)
			f.Close()
			if err == nil && int64(len(data)) == obj.Size {
				if plain, err := r.key.open(name, data); err == nil {
					return plain, nil
				}
			}
		}
	}
	raw, err := r.dest.Get(ctx, obj)
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) != obj.Size {
		return nil, errIntegrity
	}
	plain, err := r.key.open(name, raw)
	if err != nil {
		r.suspect = name
	}
	if err == nil && cache {
		_ = writeAtomic(r.cache, r.cacheName(obj), raw)
	}
	return plain, err
}

func (r *repository) put(ctx context.Context, name string, data []byte, metadata bool) error {
	if len(data) > blockSize || !objectName.MatchString(name) {
		return errIntegrity
	}
	raw := r.key.seal(name, data)
	obj, err := r.dest.Put(ctx, name, raw)
	if err != nil {
		return err
	}
	if obj.Name != name || obj.Size != int64(len(raw)) || obj.Revision == "" {
		return errIntegrity
	}
	got, err := r.dest.Get(ctx, obj)
	if err != nil {
		return err
	}
	if !bytes.Equal(got, raw) {
		return errIntegrity
	}
	if _, err := r.key.open(name, got); err != nil {
		return err
	}
	r.objects[name] = obj
	r.trusted[name] = obj.Revision
	if metadata && r.cache != nil {
		_ = writeAtomic(r.cache, r.cacheName(obj), raw)
	}
	return nil
}

func (r *repository) unchanged(kind string, record fileRecord) bool {
	for i, b := range record.Blocks {
		name := r.blockName(kind, b.Sum)
		obj, ok := r.objects[name]
		if !ok || r.trusted[name] != b.Revision || obj.Revision != b.Revision || obj.Size != record.blockSize(i)+overhead {
			return false
		}
	}
	return true
}

func (f fileRecord) blockSize(i int) int64 {
	return min(blockSize, f.Size-int64(i)*blockSize)
}

func (f fileRecord) sameContent(other fileRecord) bool {
	return f.Sum == other.Sum && f.Size == other.Size && slices.EqualFunc(f.Blocks, other.Blocks, func(a, b block) bool { return a.Sum == b.Sum })
}

func (f fileRecord) valid() bool {
	if !hashID.MatchString(f.Sum) || f.Size < 0 || int64(len(f.Blocks)) != max(1, (f.Size+blockSize-1)/blockSize) {
		return false
	}
	for _, b := range f.Blocks {
		if !hashID.MatchString(b.Sum) || b.Revision == "" {
			return false
		}
	}
	return true
}

func (r *repository) upload(ctx context.Context, kind string, source io.Reader, size int64, progress func(int64)) (fileRecord, error) {
	record := fileRecord{Size: size}
	if size < 0 {
		return record, errSource
	}
	h := sha256.New()
	buf := make([]byte, min(size, blockSize))
	for left := size; left > 0 || len(record.Blocks) == 0; {
		if err := ctx.Err(); err != nil {
			return record, err
		}
		data := buf[:min(left, blockSize)]
		if _, err := io.ReadFull(source, data); err != nil {
			return record, errSource
		}
		h.Write(data)
		sum := digest(data)
		name := r.blockName(kind, sum)
		obj, exists := r.objects[name]
		if exists && (obj.Revision == "" || r.trusted[name] != obj.Revision || obj.Size != int64(len(data)+overhead)) {
			got, err := r.read(ctx, name, false)
			if err != nil && !errors.Is(err, errIntegrity) && !errors.Is(err, errMissing) {
				return record, err
			}
			exists = err == nil && bytes.Equal(got, data)
		}
		if !exists {
			if err := r.put(ctx, name, data, false); err != nil {
				return record, err
			}
			obj = r.objects[name]
		}
		r.trusted[name] = obj.Revision
		record.Blocks = append(record.Blocks, block{Sum: sum, Revision: obj.Revision})
		left -= int64(len(data))
		if progress != nil {
			progress(int64(len(data)))
		}
	}
	if n, err := source.Read(make([]byte, 1)); n != 0 || err != io.EOF {
		return record, errSource
	}
	record.Sum = hex.EncodeToString(h.Sum(nil))
	return record, nil
}

func (r *repository) download(ctx context.Context, kind string, record fileRecord, dst io.Writer, progress func(int64)) error {
	if !record.valid() {
		return errIntegrity
	}
	h := sha256.New()
	for i, b := range record.Blocks {
		if err := ctx.Err(); err != nil {
			return err
		}
		data, err := r.read(ctx, r.blockName(kind, b.Sum), false)
		if err != nil {
			return err
		}
		if int64(len(data)) != record.blockSize(i) || digest(data) != b.Sum {
			return errIntegrity
		}
		if _, err := dst.Write(data); err != nil {
			return errSpace
		}
		h.Write(data)
		if progress != nil {
			progress(int64(len(data)))
		}
	}
	if hex.EncodeToString(h.Sum(nil)) != record.Sum {
		return errIntegrity
	}
	return nil
}

func (r *repository) points(ctx context.Context) ([]point, bool, error) {
	var result []point
	damaged := false
	for name := range r.objects {
		if !objectName.MatchString(name) || !strings.HasPrefix(name, r.key.prefix()) || name[len(name)-65] != 'p' {
			continue
		}
		raw, err := r.read(ctx, name, true)
		if err != nil && !errors.Is(err, errIntegrity) && !errors.Is(err, errMissing) {
			return nil, false, err
		}
		var p point
		if err != nil || json.Unmarshal(raw, &p) != nil || p.LibraryID == "" || p.LatestSnapshot != name ||
			!strings.HasPrefix(name, r.key.namespace(p.LibraryID)) || p.IndexSize <= 0 || p.IndexSize > 512<<20 ||
			!hashID.MatchString(p.IndexHash) || !hashID.MatchString(p.DBSHA256) || p.DBSize <= 0 || p.TotalBytes < 0 {
			damaged = true
			continue
		}
		if r.namespace == "" {
			r.namespace = r.key.namespace(p.LibraryID)
		}
		if !strings.HasPrefix(name, r.namespace) {
			return nil, false, errSnapshot
		}
		result = append(result, p)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Serial > result[j].Serial })
	return result, damaged, nil
}

func (r *repository) loadIndex(ctx context.Context, p *point) error {
	var buf bytes.Buffer
	for i := int64(0); i*blockSize < p.IndexSize; i++ {
		raw, err := r.read(ctx, r.indexName(*p, i), true)
		if err != nil {
			return err
		}
		if int64(len(raw)) != min(blockSize, p.IndexSize-i*blockSize) {
			return errIntegrity
		}
		buf.Write(raw)
	}
	if digest(buf.Bytes()) != p.IndexHash || json.Unmarshal(buf.Bytes(), &p.inv) != nil {
		return errIntegrity
	}
	if !p.inv.Database.valid() || p.inv.Database.Sum != p.DBSHA256 || p.inv.Database.Size != p.DBSize || int64(len(p.inv.Originals)) != p.BlobCount {
		return errIntegrity
	}
	var total int64
	for sum, f := range p.inv.Originals {
		if sum != f.Sum || !f.valid() {
			return errIntegrity
		}
		total += f.Size
	}
	if total != p.TotalBytes {
		return errIntegrity
	}
	return nil
}

func (r *repository) remember(p point) {
	for sum, f := range p.inv.Originals {
		r.known[sum] = f
		for _, b := range f.Blocks {
			r.trusted[r.blockName("b", b.Sum)] = b.Revision
		}
	}
	for _, b := range p.inv.Database.Blocks {
		r.trusted[r.blockName("s", b.Sum)] = b.Revision
	}
}

func (r *repository) writeIndex(ctx context.Context, p *point) error {
	raw, err := json.Marshal(p.inv)
	if err != nil || len(raw) > 512<<20 {
		return errIntegrity
	}
	p.IndexSize, p.IndexHash = int64(len(raw)), digest(raw)
	for i := int64(0); len(raw) > 0; i++ {
		n := min(len(raw), blockSize)
		if err := r.put(ctx, r.indexName(*p, i), raw[:n], true); err != nil {
			return err
		}
		raw = raw[n:]
	}
	return nil
}
