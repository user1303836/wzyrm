package semantic

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/user1303836/wzyrm/internal/model"
)

type Mode string

const (
	ModeSemantic Mode = "semantic"
	ModeColor    Mode = "color"
)

type CellKind string

const (
	CellKindNote    CellKind = "note"
	CellKindCode    CellKind = "code"
	CellKindImage   CellKind = "image"
	CellKindVideo   CellKind = "video"
	CellKindAudio   CellKind = "audio"
	CellKindLink    CellKind = "link"
	CellKindFile    CellKind = "file"
	CellKindTabDump CellKind = "tab_dump"
)

type Coord struct {
	Col float64 `json:"col"`
	Row float64 `json:"row"`
}

type Bounds struct {
	MinCol int `json:"min_col"`
	MaxCol int `json:"max_col"`
	MinRow int `json:"min_row"`
	MaxRow int `json:"max_row"`
}

type Topic struct {
	ID            string   `json:"id"`
	Label         string   `json:"label"`
	Summary       string   `json:"summary"`
	Terms         []string `json:"terms"`
	ColorSlot     int      `json:"color_slot"`
	DominantColor string   `json:"dominant_color,omitempty"`
	Count         int      `json:"count"`
	Centroid      Coord    `json:"centroid"`
	Anchor        Coord    `json:"anchor"`
	Bounds        Bounds   `json:"bounds"`
}

type RelatedItem struct {
	ItemID  string  `json:"item_id"`
	Title   string  `json:"title"`
	TopicID string  `json:"topic_id"`
	Score   float64 `json:"score"`
}

type Cell struct {
	ItemID        string        `json:"item_id"`
	Col           int           `json:"col"`
	Row           int           `json:"row"`
	TopicID       string        `json:"topic_id"`
	Title         string        `json:"title"`
	FullTitle     string        `json:"full_title"`
	Excerpt       string        `json:"excerpt"`
	Kind          CellKind      `json:"kind"`
	DominantColor string        `json:"dominant_color,omitempty"`
	Related       []RelatedItem `json:"related"`
	Item          model.Item    `json:"item"`
}

type Response struct {
	Version      int     `json:"version"`
	Seq          int64   `json:"seq"`
	Mode         Mode    `json:"mode"`
	ColorCapable bool    `json:"color_capable"`
	TotalItems   int     `json:"total_items"`
	ItemCount    int     `json:"item_count"`
	Truncated    bool    `json:"truncated"`
	Cols         int     `json:"cols"`
	Rows         int     `json:"rows"`
	Topics       []Topic `json:"topics"`
	Cells        []Cell  `json:"cells"`
	ComputeMs    float64 `json:"compute_ms"`
	Cached       bool    `json:"cached"`
	Method       string  `json:"method"`
}

type Options struct {
	Mode       Mode
	Topics     int   // 0 = auto (1..10)
	Seq        int64 // hub latest seq for response metadata
	TotalItems int   // total matching items before limit truncation
	Truncated  bool
}

const (
	MethodSemantic = "local-multimodal-tfidf-mds-grid"
	MethodColor    = "local-color-lab-grid"
)

// Build runs the full 100% local deterministic multi-modal Semantic Grid pipeline on items.
func Build(items []model.Item, opts Options) Response {
	start := time.Now()
	mode := opts.Mode
	if mode != ModeColor {
		mode = ModeSemantic
	}
	method := MethodSemantic
	if mode == ModeColor {
		method = MethodColor
	}

	totalItems := opts.TotalItems
	if totalItems < len(items) {
		totalItems = len(items)
	}

	if len(items) == 0 {
		return Response{
			Version:      1,
			Seq:          opts.Seq,
			Mode:         mode,
			ColorCapable: false,
			TotalItems:   0,
			ItemCount:    0,
			Truncated:    false,
			Cols:         0,
			Rows:         0,
			Topics:       []Topic{},
			Cells:        []Cell{},
			ComputeMs:    round3(float64(time.Since(start).Microseconds()) / 1000.0),
			Cached:       false,
			Method:       method,
		}
	}

	// Canonicalize input ordering by item ID so output is 100% deterministic
	// regardless of SQL tie-breaking or slice order.
	ordered := make([]model.Item, len(items))
	copy(ordered, items)
	slices.SortFunc(ordered, func(a, b model.Item) int {
		return cmp.Compare(a.ID, b.ID)
	})

	// 1. Multi-modal feature extraction (TF-IDF + tags + links + OCR/transcripts + Lab colors + dhash + audio)
	c := extractCorpus(ordered)

	// 2. Pairwise similarity graph & top-K neighbor lists
	g := buildSimGraph(c, mode)

	// 3. Deterministic topic clustering
	cr := clusterCorpus(c, g, mode, opts.Topics)

	// 4. 2D semantic projection + contiguous territory partitioning + LAPJV + 2-opt swap refinement
	layout := computeLayout(c, g, cr, mode)

	// 5. Crisp topic auto-labeling, summaries, and per-item copy
	topicMeta := buildTopicLabels(c, cr, mode)

	topicIDs := make([]string, cr.k)
	topics := make([]Topic, cr.k)
	for t := 0; t < cr.k; t++ {
		tid := fmt.Sprintf("topic-%d", t+1)
		topicIDs[t] = tid
		tm := topicMeta[t]
		terms := tm.terms
		if terms == nil {
			terms = []string{}
		}
		topics[t] = Topic{
			ID:            tid,
			Label:         tm.label,
			Summary:       tm.summary,
			Terms:         terms,
			ColorSlot:     layout.colorSlots[t],
			DominantColor: tm.dominantColor,
			Count:         len(cr.members[t]),
			Centroid:      layout.topicCenter[t],
			Anchor:        layout.topicAnchor[t],
			Bounds:        layout.topicBounds[t],
		}
	}

	// Precompute per-item titles and excerpts so related lists can display neighbor full_title cleanly.
	n := len(c.docs)
	shortTitles := make([]string, n)
	fullTitles := make([]string, n)
	excerpts := make([]string, n)
	for i := 0; i < n; i++ {
		shortTitles[i], fullTitles[i], excerpts[i] = buildCellCopy(c, &c.docs[i])
	}

	cells := make([]Cell, n)
	for i := 0; i < n; i++ {
		doc := &c.docs[i]
		pos := layout.itemPos[i]
		tIdx := cr.assign[i]

		nbrs := g.knn[i]
		relCount := min(5, len(nbrs))
		related := make([]RelatedItem, 0, relCount)
		for r := 0; r < relCount; r++ {
			nb := nbrs[r]
			nbTitle := fullTitles[nb.idx]
			if nbTitle == "" {
				nbTitle = shortTitles[nb.idx]
			}
			score := round3(clamp01(nb.score))
			related = append(related, RelatedItem{
				ItemID:  c.docs[nb.idx].item.ID,
				Title:   nbTitle,
				TopicID: topicIDs[cr.assign[nb.idx]],
				Score:   score,
			})
		}

		cells[i] = Cell{
			ItemID:        doc.item.ID,
			Col:           pos[0],
			Row:           pos[1],
			TopicID:       topicIDs[tIdx],
			Title:         shortTitles[i],
			FullTitle:     fullTitles[i],
			Excerpt:       excerpts[i],
			Kind:          doc.cellKind,
			DominantColor: doc.dominantHex,
			Related:       related,
			Item:          doc.item,
		}
	}

	// Deterministic grid reading order (row ascending, col ascending).
	slices.SortFunc(cells, func(a, b Cell) int {
		if c := cmp.Compare(a.Row, b.Row); c != 0 {
			return c
		}
		return cmp.Compare(a.Col, b.Col)
	})

	return Response{
		Version:      1,
		Seq:          opts.Seq,
		Mode:         mode,
		ColorCapable: c.colorCapable,
		TotalItems:   totalItems,
		ItemCount:    len(cells),
		Truncated:    opts.Truncated,
		Cols:         layout.cols,
		Rows:         layout.rows,
		Topics:       topics,
		Cells:        cells,
		ComputeMs:    round3(float64(time.Since(start).Microseconds()) / 1000.0),
		Cached:       false,
		Method:       method,
	}
}

func clamp01(v float64) float64 {
	if math.IsNaN(v) || v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
