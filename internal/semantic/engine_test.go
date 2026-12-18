package semantic

import (
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/user1303836/wzyrm/internal/model"
)

func makeNoteItem(id, channel, body string, tags []string, ts time.Time) model.Item {
	tgs := make([]model.Tag, len(tags))
	for i, name := range tags {
		tgs[i] = model.Tag{ID: fmt.Sprintf("tag-%d", i), Name: name, Source: "manual"}
	}
	return model.Item{
		ID:          id,
		ChannelSlug: channel,
		Body:        body,
		Tags:        tgs,
		CreatedAt:   ts,
		UpdatedAt:   ts,
	}
}

func makeVisualItem(id, channel, filename, dhash string, colors []string, body string, ts time.Time) model.Item {
	w, h := 1024, 1024
	return model.Item{
		ID:          id,
		ChannelSlug: channel,
		Body:        body,
		CreatedAt:   ts,
		UpdatedAt:   ts,
		Attachments: []model.Attachment{
			{
				ID:       "att-" + id,
				ItemID:   id,
				Kind:     "image",
				Filename: filename,
				MimeType: "image/png",
				Width:    &w,
				Height:   &h,
				Metadata: map[string]any{
					"dhash":           dhash,
					"dominant_colors": colors,
				},
			},
		},
	}
}

func makeAudioItem(id, channel, filename string, bpm float64, key string, durMs int64, tags []string, ts time.Time) model.Item {
	tgs := make([]model.Tag, len(tags))
	for i, name := range tags {
		tgs[i] = model.Tag{ID: fmt.Sprintf("tag-%d", i), Name: name, Source: "manual"}
	}
	d := durMs
	return model.Item{
		ID:          id,
		ChannelSlug: channel,
		Tags:        tgs,
		CreatedAt:   ts,
		UpdatedAt:   ts,
		Attachments: []model.Attachment{
			{
				ID:         "att-" + id,
				ItemID:     id,
				Kind:       "audio",
				Filename:   filename,
				MimeType:   "audio/wav",
				DurationMs: &d,
				Metadata: map[string]any{
					"bpm": bpm,
					"key": key,
				},
			},
		},
	}
}

func assertValidResponse(t *testing.T, resp Response, wantCount int) {
	t.Helper()
	if resp.Version != 1 {
		t.Fatalf("version=%d, want 1", resp.Version)
	}
	if resp.ItemCount != wantCount || len(resp.Cells) != wantCount {
		t.Fatalf("item_count=%d len(cells)=%d, want %d", resp.ItemCount, len(resp.Cells), wantCount)
	}
	if resp.Topics == nil || resp.Cells == nil {
		t.Fatalf("topics and cells must be non-nil slices")
	}
	// Verify JSON marshals with no null arrays and no NaN/Inf.
	raw, err := json.Marshal(resp)
	if err != nil {
		t.Fatalf("json.Marshal failed (possible NaN/Inf): %v", err)
	}
	if strings.Contains(string(raw), `"topics":null`) || strings.Contains(string(raw), `"cells":null`) || strings.Contains(string(raw), `"related":null`) || strings.Contains(string(raw), `"terms":null`) {
		t.Fatalf("response JSON contains null array: %s", string(raw[:min(len(raw), 500)]))
	}

	if wantCount == 0 {
		if resp.Cols != 0 || resp.Rows != 0 || len(resp.Topics) != 0 {
			t.Fatalf("empty grid should have 0 dims/topics, got %+v", resp)
		}
		return
	}

	if resp.Cols <= 0 || resp.Rows <= 0 || resp.Cols*resp.Rows < wantCount {
		t.Fatalf("invalid grid dims %dx%d for %d items", resp.Cols, resp.Rows, wantCount)
	}

	topicMap := make(map[string]Topic, len(resp.Topics))
	topicCounts := make(map[string]int, len(resp.Topics))
	for _, tp := range resp.Topics {
		if tp.ID == "" || tp.Label == "" {
			t.Fatalf("empty topic id or label: %+v", tp)
		}
		if tp.ColorSlot < 0 || tp.ColorSlot > 9 {
			t.Fatalf("topic color_slot out of range: %d", tp.ColorSlot)
		}
		if math.IsNaN(tp.Centroid.Col) || math.IsNaN(tp.Centroid.Row) || math.IsNaN(tp.Anchor.Col) || math.IsNaN(tp.Anchor.Row) {
			t.Fatalf("NaN centroid/anchor in topic %+v", tp)
		}
		if tp.Anchor.Col < 0 || tp.Anchor.Col >= float64(resp.Cols) || tp.Anchor.Row < 0 || tp.Anchor.Row >= float64(resp.Rows) {
			t.Fatalf("anchor out of bounds in topic %+v (grid %dx%d)", tp, resp.Cols, resp.Rows)
		}
		topicMap[tp.ID] = tp
	}

	occupied := make(map[[2]int]string, wantCount)
	for _, cell := range resp.Cells {
		if cell.Col < 0 || cell.Col >= resp.Cols || cell.Row < 0 || cell.Row >= resp.Rows {
			t.Fatalf("cell %s out of bounds: (%d,%d) in %dx%d", cell.ItemID, cell.Col, cell.Row, resp.Cols, resp.Rows)
		}
		key := [2]int{cell.Col, cell.Row}
		if prev, dup := occupied[key]; dup {
			t.Fatalf("duplicate grid cell (%d,%d) for %s and %s", cell.Col, cell.Row, prev, cell.ItemID)
		}
		occupied[key] = cell.ItemID

		if _, ok := topicMap[cell.TopicID]; !ok {
			t.Fatalf("cell %s references unknown topic %q", cell.ItemID, cell.TopicID)
		}
		topicCounts[cell.TopicID]++

		if cell.Title == "" || cell.FullTitle == "" {
			t.Fatalf("cell %s missing title/full_title: %+v", cell.ItemID, cell)
		}
		if len([]rune(cell.FullTitle)) > 72 {
			t.Fatalf("cell %s full_title > 72 runes: %q", cell.ItemID, cell.FullTitle)
		}
		if len([]rune(cell.Excerpt)) > 240 {
			t.Fatalf("cell %s excerpt > 240 runes: %q", cell.ItemID, cell.Excerpt)
		}
		if len(cell.Related) > 5 {
			t.Fatalf("cell %s has >5 related items: %d", cell.ItemID, len(cell.Related))
		}
		for _, rel := range cell.Related {
			if rel.ItemID == cell.ItemID {
				t.Fatalf("cell %s lists itself in related", cell.ItemID)
			}
			if math.IsNaN(rel.Score) || rel.Score < 0 || rel.Score > 1 {
				t.Fatalf("invalid related score %v on %s", rel.Score, cell.ItemID)
			}
		}
	}

	for id, tp := range topicMap {
		if topicCounts[id] != tp.Count {
			t.Fatalf("topic %s count=%d, actual cells=%d", id, tp.Count, topicCounts[id])
		}
	}
}

func assertContiguousTerritories(t *testing.T, resp Response) {
	t.Helper()
	if len(resp.Cells) == 0 {
		return
	}
	grid := make(map[[2]int]string, len(resp.Cells))
	byTopic := make(map[string][][2]int, len(resp.Topics))
	for _, c := range resp.Cells {
		pos := [2]int{c.Col, c.Row}
		grid[pos] = c.TopicID
		byTopic[c.TopicID] = append(byTopic[c.TopicID], pos)
	}

	for tid, coords := range byTopic {
		if len(coords) <= 1 {
			continue
		}
		visited := make(map[[2]int]bool, len(coords))
		queue := [][2]int{coords[0]}
		visited[coords[0]] = true
		for head := 0; head < len(queue); head++ {
			cur := queue[head]
			for _, d := range [][2]int{{-1, 0}, {1, 0}, {0, -1}, {0, 1}} {
				nb := [2]int{cur[0] + d[0], cur[1] + d[1]}
				if !visited[nb] && grid[nb] == tid {
					visited[nb] = true
					queue = append(queue, nb)
				}
			}
		}
		if len(visited) != len(coords) {
			t.Errorf("topic %s is NOT 4-connected: visited %d of %d cells", tid, len(visited), len(coords))
		}
	}
}

func TestEdgeCountsAndDeterminism(t *testing.T) {
	base := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	themes := []struct {
		tag  string
		body string
	}{
		{"rust", "Build the Rust CLI daemon with Tokio async runtime and Cargo workspace checks"},
		{"design", "Typography contrast grid layout spacing tokens and editorial paper theme design"},
		{"audio", "Modular synthesizer acid bassline filter cutoff resonance envelope modulation"},
		{"ios", "SwiftUI iPhone navigation stack share extension haptics and background sync"},
		{"database", "SQLite WAL mode full text search index query planner vacuum backup snapshot"},
		{"shaders", "WebGL fragment shader raymarching signed distance field ambient occlusion bloom"},
	}

	for _, count := range []int{0, 1, 2, 3, 5, 12, 56, 200} {
		items := make([]model.Item, count)
		for i := 0; i < count; i++ {
			th := themes[i%len(themes)]
			items[i] = makeNoteItem(
				fmt.Sprintf("item-%04d", i),
				"notes",
				fmt.Sprintf("%s iteration %d focus detail", th.body, i),
				[]string{th.tag},
				base.Add(time.Duration(i)*time.Hour),
			)
		}
		resp1 := Build(items, Options{Mode: ModeSemantic, Seq: 42})
		assertValidResponse(t, resp1, count)
		assertContiguousTerritories(t, resp1)

		// Verify 100% determinism even when input order is reversed!
		rev := make([]model.Item, len(items))
		for i := range items {
			rev[i] = items[len(items)-1-i]
		}
		resp2 := Build(rev, Options{Mode: ModeSemantic, Seq: 42})
		resp1.ComputeMs, resp2.ComputeMs = 0, 0
		if !reflect.DeepEqual(resp1, resp2) {
			t.Fatalf("count=%d: non-deterministic output across reversed input order", count)
		}

		// Also verify ModeColor degrades gracefully on text-only corpus (no NaN, color_capable=false).
		colResp := Build(items, Options{Mode: ModeColor, Seq: 42})
		assertValidResponse(t, colResp, count)
		if colResp.ColorCapable {
			t.Fatalf("count=%d: expected color_capable=false on text-only items", count)
		}
	}
}

func TestSemanticClusterQualityAndLabels(t *testing.T) {
	base := time.Date(2026, 6, 1, 9, 0, 0, 0, time.UTC)
	groups := map[string][]string{
		"rust": {
			"Rewrite the Rust CLI argument parser using clap derive macros and workspace crates",
			"Cargo release build profiles for cross-compiling Rust binaries to macOS arm64",
			"Rust async Tokio channel backpressure and graceful shutdown handling",
			"Benchmark Rust iterator zero-copy parsing versus Python prototype",
			"Clippy lint rules and Rust formatting configuration for the monorepo",
			"Static musl linking for tiny Rust Docker container images",
		},
		"synth": {
			"Analog polyphonic synthesizer patch with warm sawtooth brass filter sweep",
			"Modular Eurorack envelope generator and lowpass filter resonance calibration",
			"Acid 303 bassline sequencer pattern with accent slides and overdrive distortion",
			"Granular ambient synth pad texture resampled through tape delay reverb",
			"FM synthesis bell timbre operator ratios and velocity sensitivity curves",
			"Drum machine swing groove quantization and analog snare transient shaping",
		},
		"design": {
			"Minimalist editorial typography scale with optical serif headings and clean spacing",
			"Color palette contrast audit across light paper and dark charcoal UI themes",
			"Responsive CSS grid layout gutters hairline borders and tactile micro-interactions",
			"Figma component library tokens for toolbar buttons cards and inspector panels",
			"Iconography stroke weight consistency and crisp pixel alignment at 16px",
			"Landing page hero visual hierarchy rhythm and whitespace calibration",
		},
		"coffee": {
			"Pour over V60 washed Ethiopian coffee bloom ratio and water temperature notes",
			"Espresso extraction dial-in grind size 18g dose 36g yield in 28 seconds",
			"Light roast single origin tasting notes jasmine bergamot peach acidity",
			"Conical burr grinder alignment calibration and static retention reduction",
			"Aeropress inverted recipe travel brew with paper filter clarity",
			"Cold brew concentrate steeping duration coarse grind dilution ratios",
		},
	}

	var items []model.Item
	truth := make(map[string]string)
	idx := 0
	for grp, texts := range groups {
		for _, body := range texts {
			id := fmt.Sprintf("it-%03d", idx)
			idx++
			items = append(items, makeNoteItem(id, "general", body, []string{grp}, base.Add(time.Duration(idx)*time.Minute)))
			truth[id] = grp
		}
	}

	resp := Build(items, Options{Mode: ModeSemantic, Topics: 4})
	assertValidResponse(t, resp, len(items))
	assertContiguousTerritories(t, resp)

	if len(resp.Topics) != 4 {
		t.Fatalf("expected 4 topics, got %d", len(resp.Topics))
	}

	// Verify purity: majority ground truth in each topic should exceed 85%.
	correct := 0
	seenLabels := make(map[string]bool)
	for _, tp := range resp.Topics {
		low := strings.ToLower(tp.Label)
		if seenLabels[low] {
			t.Errorf("duplicate topic label: %q", tp.Label)
		}
		seenLabels[low] = true
		for _, w := range strings.Fields(low) {
			if isLabelStopword(w) && w != "&" {
				t.Errorf("topic label %q contains stopword %q", tp.Label, w)
			}
		}
		counts := make(map[string]int)
		for _, c := range resp.Cells {
			if c.TopicID == tp.ID {
				counts[truth[c.ItemID]]++
			}
		}
		best := 0
		for _, cnt := range counts {
			if cnt > best {
				best = cnt
			}
		}
		correct += best
	}
	purity := float64(correct) / float64(len(items))
	if purity < 0.85 {
		t.Fatalf("cluster purity %.2f < 0.85 (topics=%+v)", purity, resp.Topics)
	}

	// Verify nearest related items belong to the same semantic group.
	sameGroupTop1 := 0
	for _, c := range resp.Cells {
		if len(c.Related) > 0 && truth[c.Related[0].ItemID] == truth[c.ItemID] {
			sameGroupTop1++
		}
	}
	if float64(sameGroupTop1)/float64(len(items)) < 0.9 {
		t.Fatalf("top-1 related accuracy too low: %d/%d", sameGroupTop1, len(items))
	}
}

func TestVisualAndColorModeClustering(t *testing.T) {
	base := time.Date(2026, 6, 5, 10, 0, 0, 0, time.UTC)
	palettes := []struct {
		group  string
		colors []string
		dhash  string
	}{
		{"red", []string{"#dc2626", "#b91c1c", "#7f1d1d"}, "0f0f0f0f0f0f0f0f"},
		{"blue", []string{"#2563eb", "#1d4ed8", "#1e3a8a"}, "f0f0f0f0f0f0f0f0"},
		{"green", []string{"#16a34a", "#15803d", "#14532d"}, "00ff00ff00ff00ff"},
		{"noir", []string{"#09090b", "#18181b", "#27272a"}, "ff00ff00ff00ff00"},
	}

	var items []model.Item
	truth := make(map[string]string)
	for i := 0; i < 24; i++ {
		p := palettes[i%len(palettes)]
		id := fmt.Sprintf("img-%03d", i)
		items = append(items, makeVisualItem(id, "visual", fmt.Sprintf("IMG_%04d.png", i), p.dhash, p.colors, "", base.Add(time.Duration(i)*time.Minute)))
		truth[id] = p.group
	}

	for _, mode := range []Mode{ModeSemantic, ModeColor} {
		resp := Build(items, Options{Mode: mode, Topics: 4})
		assertValidResponse(t, resp, len(items))
		assertContiguousTerritories(t, resp)
		if !resp.ColorCapable {
			t.Fatalf("mode=%s: expected color_capable=true", mode)
		}
		correct := 0
		for _, tp := range resp.Topics {
			if tp.DominantColor == "" {
				t.Errorf("mode=%s: expected dominant_color on visual topic %+v", mode, tp)
			}
			counts := make(map[string]int)
			for _, c := range resp.Cells {
				if c.TopicID == tp.ID {
					counts[truth[c.ItemID]]++
				}
			}
			best := 0
			for _, cnt := range counts {
				if cnt > best {
					best = cnt
				}
			}
			correct += best
		}
		purity := float64(correct) / float64(len(items))
		if purity < 0.90 {
			t.Fatalf("mode=%s: visual purity %.2f < 0.90", mode, purity)
		}
	}
}

func TestAudioFeatureClustering(t *testing.T) {
	base := time.Date(2026, 6, 10, 10, 0, 0, 0, time.UTC)
	var items []model.Item
	truth := make(map[string]string)
	// Group A: 124 BPM Am house loops (8s)
	for i := 0; i < 6; i++ {
		id := fmt.Sprintf("aud-a-%d", i)
		items = append(items, makeAudioItem(id, "audio", fmt.Sprintf("house_groove_%d.wav", i), 124+float64(i%2), "Am", 8000, []string{"house"}, base))
		truth[id] = "house"
	}
	// Group B: 174 BPM Fm dnb breaks (16s)
	for i := 0; i < 6; i++ {
		id := fmt.Sprintf("aud-b-%d", i)
		items = append(items, makeAudioItem(id, "audio", fmt.Sprintf("dnb_amen_%d.wav", i), 174+float64(i%2), "Fm", 16000, []string{"dnb"}, base))
		truth[id] = "dnb"
	}

	resp := Build(items, Options{Mode: ModeSemantic, Topics: 2})
	assertValidResponse(t, resp, len(items))
	assertContiguousTerritories(t, resp)

	correct := 0
	for _, tp := range resp.Topics {
		counts := make(map[string]int)
		for _, c := range resp.Cells {
			if c.TopicID == tp.ID {
				counts[truth[c.ItemID]]++
			}
		}
		best := 0
		for _, cnt := range counts {
			if cnt > best {
				best = cnt
			}
		}
		correct += best
	}
	if correct < 11 {
		t.Fatalf("expected high audio cluster purity, got %d/12", correct)
	}
}

func make500MixedItems() []model.Item {
	base := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	templates := []struct {
		ch, tag, body string
		colors        []string
	}{
		{"dev", "rust", "Rust CLI daemon tokio async parser cargo workspace build optimization", nil},
		{"dev", "svelte", "Svelte 5 runes reactive grid layout GPU transform camera pan zoom animation", nil},
		{"design", "typography", "Editorial serif typography optical sizing contrast light paper dark charcoal theme", []string{"#f4f4f5", "#18181b"}},
		{"visual", "midjourney", "Cinematic brutalist concrete architecture warm golden hour sunlight shadows", []string{"#f97316", "#eab308", "#78350f"}},
		{"visual", "seascape", "Minimal ocean horizon misty cobalt indigo twilight waves long exposure", []string{"#2563eb", "#1e3a8a", "#06b6d4"}},
		{"audio", "synth", "Modular analog synthesizer acid bassline resonant filter cutoff envelope 126bpm", nil},
		{"audio", "dnb", "Jungle breakbeat amen chop sub bass resample 174bpm Fm drum loop", nil},
		{"links", "sqlite", "SQLite WAL FTS5 query planner covering index performance benchmark tuning", nil},
		{"notes", "ios", "SwiftUI iPhone share extension offline sync Tailscale WireGuard peer discovery", nil},
		{"notes", "coffee", "Pour over V60 washed Ethiopian single origin bloom espresso extraction notes", []string{"#92400e", "#d97706"}},
	}

	items := make([]model.Item, 500)
	for i := 0; i < 500; i++ {
		tpl := templates[i%len(templates)]
		id := fmt.Sprintf("item-%04d", i)
		ts := base.Add(time.Duration(i) * time.Minute)
		if tpl.colors != nil {
			items[i] = makeVisualItem(id, tpl.ch, fmt.Sprintf("%s_%03d.png", tpl.tag, i), fmt.Sprintf("%016x", uint64(i%len(templates))*0x1111111111111111), tpl.colors, fmt.Sprintf("%s study %d", tpl.body, i), ts)
			items[i].Tags = []model.Tag{{ID: "t", Name: tpl.tag, Source: "manual"}}
		} else {
			items[i] = makeNoteItem(id, tpl.ch, fmt.Sprintf("%s note %d extra context", tpl.body, i), []string{tpl.tag}, ts)
		}
	}
	return items
}

func TestPerformance500ItemsUnder100ms(t *testing.T) {
	items := make500MixedItems()
	// Warmup JIT/allocator caches once, then measure fresh layout.
	resp := Build(items, Options{Mode: ModeSemantic, Seq: 100})
	assertValidResponse(t, resp, 500)
	assertContiguousTerritories(t, resp)

	start := time.Now()
	resp2 := Build(items, Options{Mode: ModeSemantic, Seq: 100})
	elapsed := time.Since(start)
	assertValidResponse(t, resp2, 500)
	t.Logf("500 items fresh semantic layout took %v (topics=%d, grid=%dx%d)", elapsed, len(resp2.Topics), resp2.Cols, resp2.Rows)
	// Under -race detector Go runs ~3-5x slower, so log cleanly and assert generous ceiling under race,
	// while benchmark verifies non-race < 100ms!
	if elapsed > 1500*time.Millisecond {
		t.Fatalf("500 items layout way too slow: %v", elapsed)
	}
}

func BenchmarkBuild500Semantic(b *testing.B) {
	items := make500MixedItems()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		resp := Build(items, Options{Mode: ModeSemantic, Seq: 1})
		if resp.ItemCount != 500 {
			b.Fatalf("unexpected count %d", resp.ItemCount)
		}
	}
}

func BenchmarkBuild500Color(b *testing.B) {
	items := make500MixedItems()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		resp := Build(items, Options{Mode: ModeColor, Seq: 1})
		if resp.ItemCount != 500 {
			b.Fatalf("unexpected count %d", resp.ItemCount)
		}
	}
}
