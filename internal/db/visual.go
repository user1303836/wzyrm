package db

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"math/bits"
	"slices"
	"strconv"
	"strings"

	"github.com/user1303836/wzyrm/internal/model"
)

const imageHashExpr = `CASE WHEN json_valid(metadata_json) THEN json_extract(metadata_json, '$.dhash') END`

func (d *DB) StoredImageSignature(ctx context.Context, hash string) (*model.ImageSignature, error) {
	var raw string
	err := d.sql.QueryRowContext(ctx, `SELECT a.metadata_json FROM attachments a INDEXED BY idx_attachments_hash
		JOIN items i ON i.id = a.item_id WHERE a.deleted_at IS NULL AND a.kind = 'image' AND a.blob_hash = ? AND i.deleted_at IS NULL
		ORDER BY CASE WHEN json_valid(a.metadata_json) THEN json_extract(a.metadata_json, '$.dhash') END IS NOT NULL DESC,
		a.id DESC LIMIT 1`, hash).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var sig model.ImageSignature
	_ = json.Unmarshal([]byte(raw), &sig)
	sig.BlobHash = hash
	return &sig, nil
}

// The partial index lets a backfill resume past unsupported and offline images.
func (d *DB) UnhashedImages(ctx context.Context, after string, limit int) ([]string, error) {
	rows, err := d.sql.QueryContext(ctx, `SELECT id FROM attachments
		WHERE deleted_at IS NULL AND kind = 'image' AND `+imageHashExpr+` IS NULL AND id > ?
		AND EXISTS (SELECT 1 FROM items i WHERE i.id = attachments.item_id AND i.deleted_at IS NULL)
		ORDER BY id LIMIT ?`, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

type lab struct{ l, a, b float64 }

var linearRGB = func() [256]float64 {
	var values [256]float64
	for i := range values {
		v := float64(i) / 255
		if v <= 0.04045 {
			values[i] = v / 12.92
		} else {
			values[i] = math.Pow((v+0.055)/1.055, 2.4)
		}
	}
	return values
}()

// sRGB to CIELAB with a D65 reference white.
func toLab(rgb uint64) lab {
	r, g, b := linearRGB[byte(rgb>>16)], linearRGB[byte(rgb>>8)], linearRGB[byte(rgb)]
	f := func(t float64) float64 {
		if t > 216.0/24389 {
			return math.Cbrt(t)
		}
		return t*841/108 + 4.0/29
	}
	x := f((0.4124564*r + 0.3575761*g + 0.1804375*b) / 0.95047)
	y := f(0.2126729*r + 0.7151522*g + 0.0721750*b)
	z := f((0.0193339*r + 0.1191920*g + 0.9503041*b) / 1.08883)
	return lab{116*y - 16, 500 * (x - y), 200 * (y - z)}
}

func (c lab) distance(other lab) float64 {
	l, a, b := c.l-other.l, c.a-other.a, c.b-other.b
	return math.Sqrt(l*l + a*a + b*b)
}

var namedColors = []struct {
	name    string
	samples []lab
}{
	{"red", []lab{toLab(0xff0000), toLab(0xb91c1c), toLab(0xe63848)}},
	{"orange", []lab{toLab(0xff8800), toLab(0xf97316), toLab(0xffad57)}},
	{"yellow", []lab{toLab(0xffff00), toLab(0xffd234), toLab(0xffed92)}},
	{"green", []lab{toLab(0x00ff00), toLab(0x168a32), toLab(0x44bd68)}},
	{"teal", []lab{toLab(0x008080), toLab(0x14b8a6), toLab(0x00ffff)}},
	{"blue", []lab{toLab(0x0000ff), toLab(0x000080), toLab(0x2563eb), toLab(0x2196f3), toLab(0x87ceeb)}},
	{"purple", []lab{toLab(0x800080), toLab(0x9333ea), toLab(0xc084fc)}},
	{"pink", []lab{toLab(0xffc0cb), toLab(0xff1493), toLab(0xff00ff)}},
	{"brown", []lab{toLab(0x8b4513), toLab(0x734835), toLab(0xa52a2a)}},
	{"black", []lab{toLab(0x000000), toLab(0x1f1f1f)}},
	{"white", []lab{toLab(0xffffff), toLab(0xf4f4f4)}},
	{"gray", []lab{toLab(0x484848), toLab(0x808080), toLab(0xbcbcbc)}},
}

func parseColor(s string) (lab, bool) {
	if !strings.HasPrefix(s, "#") {
		for _, c := range namedColors {
			if c.name == s {
				return c.samples[0], true
			}
		}
		return lab{}, false
	}
	s = s[1:]
	if len(s) == 3 {
		s = strings.Repeat(s[:1], 2) + strings.Repeat(s[1:2], 2) + strings.Repeat(s[2:], 2)
	}
	if len(s) != 6 {
		return lab{}, false
	}
	n, err := strconv.ParseUint(s, 16, 24)
	return toLab(n), err == nil
}

func colorMatch(value string, palette []lab) bool {
	if value == "" {
		return true
	}
	target, _ := parseColor(value)
	for _, swatch := range palette {
		if strings.HasPrefix(value, "#") {
			if target.distance(swatch) <= 18 {
				return true
			}
			continue
		}
		nearest, name := math.Inf(1), ""
		for _, c := range namedColors {
			for _, sample := range c.samples {
				if d := sample.distance(swatch); d < nearest {
					nearest, name = d, c.name
				}
			}
		}
		if name == value {
			return true
		}
	}
	return false
}

func isScreenshot(name, mime string, width, height int64, metadata bool) bool {
	name = strings.ToLower(name)
	if metadata || strings.Contains(name, "screenshot") || strings.Contains(name, "screen shot") ||
		strings.Contains(name, "screen_shot") || strings.Contains(name, "screen-shot") ||
		strings.Contains(name, "screen capture") || strings.HasPrefix(name, "screencapture") {
		return true
	}
	if width < 640 || height < 640 || (mime != "image/png" && !strings.HasSuffix(name, ".png")) {
		return false
	}
	long, short := max(width, height), min(width, height)
	ratio := float64(long) / float64(short)
	return (ratio >= 1.95 && ratio <= 2.25) || (short >= 900 && (math.Abs(ratio-16.0/9) < 0.002 || math.Abs(ratio-1.6) < 0.002))
}

func fileConditions(q model.SearchQuery, args *[]any) []string {
	var cond []string
	if q.Color != "" || q.Screenshot || q.SimilarTo != nil {
		cond = append(cond, "a.kind='image'")
	}
	if q.ExcludeAttachmentID != "" {
		cond = append(cond, "a.id <> ?")
		*args = append(*args, q.ExcludeAttachmentID)
	}
	if q.SimilarTo != nil && q.SimilarTo.DHash == "" {
		cond = append(cond, "a.blob_hash = ?")
		*args = append(*args, q.SimilarTo.BlobHash)
	}
	if q.Orientation != "" {
		cond = append(cond, "a.kind IN ('image','video') AND a.width > 0 AND a.height > 0")
		switch q.Orientation {
		case "portrait":
			cond = append(cond, "a.height > a.width")
		case "landscape":
			cond = append(cond, "a.width > a.height")
		case "square":
			cond = append(cond, "a.width = a.height")
		}
	}
	if q.MinDurationMs != nil {
		cond = append(cond, "a.duration_ms >= ?")
		*args = append(*args, *q.MinDurationMs)
	}
	if q.MaxDurationMs != nil {
		cond = append(cond, "a.duration_ms <= ?")
		*args = append(*args, *q.MaxDurationMs)
	}
	if len(q.Extensions) > 0 {
		cond = append(cond, extensionCondition(q.Extensions, args))
	}
	return cond
}

type imageFeatures struct {
	hash    uint64
	valid   bool
	palette []lab
}

func features(s model.ImageSignature) imageFeatures {
	f := imageFeatures{palette: make([]lab, 0, len(s.Colors))}
	if len(s.DHash) == 16 {
		hash, err := strconv.ParseUint(s.DHash, 16, 64)
		f.hash, f.valid = hash, err == nil
	}
	for _, hex := range s.Colors {
		if c, ok := parseColor(hex); ok {
			f.palette = append(f.palette, c)
		}
	}
	return f
}

func paletteDistance(a, b []lab) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	sum, weight := 0.0, 0.0
	for i, c := range a[:min(len(a), 3)] {
		nearest := math.Inf(1)
		for _, other := range b {
			nearest = min(nearest, c.distance(other))
		}
		w := 1 / float64(i+1)
		sum += nearest * w
		weight += w
	}
	return sum / weight
}

func (a imageFeatures) distance(b imageFeatures) (float64, bool) {
	if !a.valid || !b.valid {
		return 0, false
	}
	hamming := bits.OnesCount64(a.hash ^ b.hash)
	if hamming > 18 {
		return 0, false
	}
	// Flat images can share all 64 bits despite completely different colors.
	delta := (paletteDistance(a.palette, b.palette) + paletteDistance(b.palette, a.palette)) / 2
	score := float64(hamming) + delta/3
	return math.Round(score*100) / 100, score <= 22 && delta <= 50
}

type fileHit struct {
	itemID string
	model.Similarity
	usage *model.AssetUsage
}

func searchFileHits(ctx context.Context, tx *sql.Tx, q model.SearchQuery, plan searchSQL, limit int, total *int, pageAfterMatch bool) ([]fileHit, error) {
	from := plan.from
	var ref imageFeatures
	if q.SimilarTo != nil {
		ref = features(*q.SimilarTo)
	} else if plan.order != "" {
		from += " ORDER BY " + plan.order + ", a.id"
	}
	var hit fileHit
	var hash, name, mime, raw string
	var width, height int64
	fields := "i.id, coalesce(a.id, '')"
	dest := []any{&hit.itemID, &hit.AttachmentID}
	var action, device, usedAt string
	perAsset := q.Usage != nil && q.Usage.PerAsset
	if q.Usage != nil {
		fields += ", u.action, u.source_device, u.used_at"
		dest = append(dest, &action, &device, &usedAt)
	}
	if q.SimilarTo != nil {
		fields += ", a.blob_hash"
		dest = append(dest, &hash)
	}
	if q.Screenshot {
		fields += ", a.filename, a.mime_type, coalesce(a.width,0), coalesce(a.height,0)"
		dest = append(dest, &name, &mime, &width, &height)
	}
	if q.Color != "" || q.Screenshot || q.SimilarTo != nil {
		fields += ", a.metadata_json"
		dest = append(dest, &raw)
	}
	rows, err := tx.QueryContext(ctx, "SELECT "+fields+" "+from, plan.args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var hits []fileHit
	var previous string
	offset := max(q.Offset, 0)
	count := 0
	for rows.Next() {
		hit = fileHit{}
		if err := rows.Scan(dest...); err != nil {
			return nil, err
		}
		var meta struct {
			model.ImageSignature
			Screenshot   bool `json:"screenshot"`
			IsScreenshot bool `json:"is_screenshot"`
		}
		if raw != "" && raw != "{}" {
			_ = json.Unmarshal([]byte(raw), &meta)
		}
		if q.Screenshot && !isScreenshot(name, mime, width, height, meta.Screenshot || meta.IsScreenshot) {
			continue
		}
		f := features(meta.ImageSignature)
		if !colorMatch(q.Color, f.palette) {
			continue
		}
		if q.SimilarTo != nil {
			hit.Exact = hash != "" && hash == q.SimilarTo.BlobHash
			if !hit.Exact {
				var similar bool
				hit.Distance, similar = ref.distance(f)
				if !similar {
					continue
				}
			}
		} else if !pageAfterMatch {
			if perAsset || previous != hit.itemID {
				previous = hit.itemID
				count++
			}
			if count <= offset {
				continue
			}
			if count-offset > limit {
				if total != nil {
					continue
				}
				break
			}
		}
		if q.Usage != nil {
			hit.usage = &model.AssetUsage{
				AttachmentID: hit.AttachmentID, Action: action, SourceDevice: device, UsedAt: parseTime(usedAt),
			}
		}
		hits = append(hits, hit)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if total != nil {
		*total = count
		if q.SimilarTo != nil {
			*total = len(hits)
		}
	}
	if q.SimilarTo != nil {
		slices.SortFunc(hits, func(a, b fileHit) int {
			if a.Exact != b.Exact {
				if a.Exact {
					return -1
				}
				return 1
			}
			if c := cmp.Compare(a.Distance, b.Distance); c != 0 {
				return c
			}
			return cmp.Compare(b.AttachmentID, a.AttachmentID)
		})
		if !pageAfterMatch {
			hits = hits[min(len(hits), offset):]
			hits = hits[:min(len(hits), limit)]
		}
	}
	return hits, nil
}

func (d *DB) searchFiles(ctx context.Context, tx *sql.Tx, q model.SearchQuery, plan searchSQL, limit int, total *int) ([]model.Item, error) {
	perAsset := q.Usage != nil && q.Usage.PerAsset
	var usageTerms []searchTerm
	if q.Usage != nil {
		usageTerms = matchTerms(q.Text)
	}
	// The bounded ledger can interleave siblings. Page after checking each
	// file's words and grouping the surviving hits in last-use order.
	pageAfterMatch := q.Usage != nil && (!perAsset || len(usageTerms) > 0)
	hits, err := searchFileHits(ctx, tx, q, plan, limit, total, pageAfterMatch)
	if err != nil {
		return nil, err
	}
	if len(hits) == 0 {
		return []model.Item{}, nil
	}

	index := make(map[string]int)
	var ids []string
	for _, hit := range hits {
		if _, seen := index[hit.itemID]; !seen {
			index[hit.itemID] = len(ids)
			ids = append(ids, hit.itemID)
		}
	}
	data, _ := json.Marshal(ids)
	items, err := d.queryAndHydrateItemsQ(ctx, tx, `SELECT `+itemSelectColumns+`
		FROM json_each(?) hit JOIN items i ON i.id=hit.value
		JOIN channels c ON c.id=i.channel_id ORDER BY hit.key`, []any{string(data)}, len(ids), q.Usage == nil || q.Usage.ReadChannels == nil)
	if err != nil {
		return nil, err
	}
	grouped := make(map[string]int)
	results := make([]model.Item, 0, len(items))
	for _, hit := range hits {
		item := items[index[hit.itemID]]
		item.LastUsed = hit.usage
		if q.SimilarTo != nil {
			item.Similarity = &hit.Similarity
		}
		if hit.AttachmentID != "" {
			item.MatchedAttachmentIDs = []string{hit.AttachmentID}
		}
		if len(usageTerms) > 0 && !usageMatchesText(item, usageTerms) {
			continue
		}
		if q.SimilarTo == nil && !perAsset {
			if i, seen := grouped[hit.itemID]; seen {
				results[i].MatchedAttachmentIDs = append(results[i].MatchedAttachmentIDs, item.MatchedAttachmentIDs...)
				continue
			}
			grouped[hit.itemID] = len(results)
		}
		results = append(results, item)
	}
	if pageAfterMatch {
		offset := max(q.Offset, 0)
		if total != nil {
			*total = len(results)
		}
		results = results[min(len(results), offset):]
		results = results[:min(len(results), limit)]
	}
	return results, nil
}
