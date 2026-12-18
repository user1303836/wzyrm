package semantic

import (
	"cmp"
	"math"
	"slices"
)

type gridLayout struct {
	cols        int
	rows        int
	itemPos     [][2]int      // item index -> (col, row)
	topicBounds []Bounds      // per topic inclusive bbox
	topicCenter []Coord       // per topic float mean {col, row}
	topicAnchor []Coord       // per topic interior medoid cell {col, row}
	colorSlots  []int         // per topic palette slot 0..9 (graph-colored for adjacency contrast)
}

// chooseGridDims picks clean landscape dimensions (cols >= rows, aspect ~1.15..1.4x, low waste).
func chooseGridDims(n int) (int, int) {
	switch {
	case n <= 0:
		return 0, 0
	case n == 1:
		return 1, 1
	case n == 2:
		return 2, 1
	case n == 3:
		return 3, 1
	case n == 4:
		return 2, 2
	case n <= 6:
		return 3, 2
	case n <= 8:
		return 4, 2
	case n == 9:
		return 3, 3
	case n <= 12:
		return 4, 3
	}

	bestCols, bestRows := n, 1
	bestScore := math.Inf(1)
	minR := max(2, int(math.Floor(math.Sqrt(float64(n)/1.65))))
	maxR := max(minR, int(math.Ceil(math.Sqrt(float64(n)*1.05))))

	for r := minR; r <= maxR; r++ {
		c := (n + r - 1) / r
		if c < r {
			continue
		}
		aspect := float64(c) / float64(r)
		waste := float64(c*r-n) / float64(n)
		score := waste*3.8 + math.Abs(aspect-1.24)
		if aspect < 1.05 || aspect > 1.55 {
			score += 0.45
		}
		if score < bestScore {
			bestScore = score
			bestCols = c
			bestRows = r
		}
	}
	return bestCols, bestRows
}

// selectActiveSlots picks N slots out of cols*rows leaving any few unused cells
// cleanly along the bottom-right corner so the map silhouette stays compact & rectangular.
func selectActiveSlots(n, cols, rows int) [][2]int {
	slots := make([][2]int, 0, n)
	for r := 0; r < rows; r++ {
		for c := 0; c < cols; c++ {
			if len(slots) < n {
				slots = append(slots, [2]int{c, r})
			}
		}
	}
	return slots
}

func computeLayout(c *corpus, g *simGraph, cr clusterResult, mode Mode) gridLayout {
	n := len(c.docs)
	if n == 0 {
		return gridLayout{}
	}
	cols, rows := chooseGridDims(n)
	activeSlots := selectActiveSlots(n, cols, rows)

	// 1. Embed topic centroids in continuous 2D space.
	topicPos2D := embedTopicCentroids2D(c, g, cr, mode)

	// 2. Embed items in continuous 2D space preserving both cluster cohesion and cross-border semantic pull.
	itemPos2D := embedItems2D(c, g, cr, topicPos2D, mode)

	// Normalize both topic centers and item positions onto [0, cols-1] x [0, rows-1].
	normTopicCenters, normItemPts := normalizeToGrid(topicPos2D, itemPos2D, cr.assign, cols, rows)

	// 3. Partition the N active grid cells into K contiguous territories matching exact topic counts.
	caps := make([]int, cr.k)
	for t := 0; t < cr.k; t++ {
		caps[t] = len(cr.members[t])
	}
	cellTopic := partitionGrid(activeSlots, cols, rows, normTopicCenters, caps)

	// Group active grid slots by assigned topic.
	topicSlots := make([][][2]int, cr.k)
	for ci, t := range cellTopic {
		topicSlots[t] = append(topicSlots[t], activeSlots[ci])
	}

	// 4. Inside each topic territory, solve optimal 2D Linear Assignment (Jonker-Volgenant)
	//    mapping items' continuous 2D coordinates to the territory's integer grid cells.
	itemPos := make([][2]int, n)
	for t := 0; t < cr.k; t++ {
		members := cr.members[t]
		slots := topicSlots[t]
		m := len(members)
		if m == 0 {
			continue
		}
		if m <= 200 {
			cost := make([][]float64, m)
			for i, idx := range members {
				row := make([]float64, m)
				px, py := normItemPts[idx][0], normItemPts[idx][1]
				for j, s := range slots {
					dx := px - float64(s[0])
					dy := py - float64(s[1])
					row[j] = dx*dx + dy*dy
				}
				cost[i] = row
			}
			assign := solveLAP(cost)
			for i, idx := range members {
				itemPos[idx] = slots[assign[i]]
			}
		} else {
			pts := make([][2]float64, m)
			for i, idx := range members {
				pts[i] = normItemPts[idx]
			}
			assign := solveLargeAssignment(pts, slots)
			for i, idx := range members {
				itemPos[idx] = slots[assign[i]]
			}
		}
	}

	// 5. Local 2-opt swap refinement within each topic island optimizing 8-connected
	//    grid neighbor semantic similarity (including cross-border neighbors!).
	//    Preserves 100% territory contiguity while placing related items side-by-side.
	refineGridSwaps(g, cr, itemPos, cols, rows)

	// 6. Compute per-topic bounding boxes, float centroids, interior anchor cells,
	//    and adjacency-contrasting palette slots (0..9).
	bounds := make([]Bounds, cr.k)
	centers := make([]Coord, cr.k)
	anchors := make([]Coord, cr.k)

	gridItem := make([]int, cols*rows)
	for i := range gridItem {
		gridItem[i] = -1
	}
	for idx, p := range itemPos {
		gridItem[p[1]*cols+p[0]] = idx
	}

	for t := 0; t < cr.k; t++ {
		members := cr.members[t]
		if len(members) == 0 {
			continue
		}
		minC, maxC := cols, -1
		minR, maxR := rows, -1
		sumC, sumR := 0.0, 0.0
		for _, idx := range members {
			p := itemPos[idx]
			if p[0] < minC {
				minC = p[0]
			}
			if p[0] > maxC {
				maxC = p[0]
			}
			if p[1] < minR {
				minR = p[1]
			}
			if p[1] > maxR {
				maxR = p[1]
			}
			sumC += float64(p[0])
			sumR += float64(p[1])
		}
		meanC := sumC / float64(len(members))
		meanR := sumR / float64(len(members))
		bounds[t] = Bounds{
			MinCol: minC,
			MaxCol: maxC,
			MinRow: minR,
			MaxRow: maxR,
		}
		centers[t] = Coord{
			Col: round3(meanC),
			Row: round3(meanR),
		}

		// Pick anchor cell strictly inside the territory: maximize interior depth
		// (count of same-topic 4-neighbors) + proximity to centroid, so 1x floating
		// island labels sit cleanly inside the visual heart of the island.
		bestCell := itemPos[members[0]]
		bestScore := math.Inf(-1)
		for _, idx := range members {
			p := itemPos[idx]
			sameNb := 0
			for _, d := range [][2]int{{-1, 0}, {1, 0}, {0, -1}, {0, 1}} {
				nc, nr := p[0]+d[0], p[1]+d[1]
				if nc >= 0 && nc < cols && nr >= 0 && nr < rows {
					if nbIdx := gridItem[nr*cols+nc]; nbIdx >= 0 && cr.assign[nbIdx] == t {
						sameNb++
					}
				}
			}
			dist := math.Hypot(float64(p[0])-meanC, float64(p[1])-meanR)
			score := float64(sameNb)*0.75 - dist
			if score > bestScore+1e-9 || (math.Abs(score-bestScore) <= 1e-9 && (p[1] < bestCell[1] || (p[1] == bestCell[1] && p[0] < bestCell[0]))) {
				bestScore = score
				bestCell = p
			}
		}
		anchors[t] = Coord{
			Col: float64(bestCell[0]),
			Row: float64(bestCell[1]),
		}
	}

	colorSlots := assignContrastingSlots(cr, itemPos, cols, rows, gridItem)

	return gridLayout{
		cols:        cols,
		rows:        rows,
		itemPos:     itemPos,
		topicBounds: bounds,
		topicCenter: centers,
		topicAnchor: anchors,
		colorSlots:  colorSlots,
	}
}

func embedTopicCentroids2D(c *corpus, g *simGraph, cr clusterResult, mode Mode) [][2]float64 {
	k := cr.k
	pos := make([][2]float64, k)
	if k <= 1 {
		return pos
	}
	if mode == ModeColor && c.colorCapable {
		for t := 0; t < k; t++ {
			var sumL, sumA, sumB float64
			visCnt := 0
			for _, idx := range cr.members[t] {
				if c.docs[idx].hasVisual && len(c.docs[idx].palette) > 0 {
					sumL += c.docs[idx].meanLab.l
					sumA += c.docs[idx].meanLab.a
					sumB += c.docs[idx].meanLab.b
					visCnt++
				}
			}
			if visCnt > 0 {
				mean := labColor{l: sumL / float64(visCnt), a: sumA / float64(visCnt), b: sumB / float64(visCnt)}
				x, y := colorTo2D(mean)
				pos[t] = [2]float64{x, y}
			} else {
				pos[t] = [2]float64{0, -1.65}
			}
		}
		separateOverlappingCenters(pos)
		return pos
	}

	// Compute K x K inter-topic similarity matrix.
	topicSim := make([][]float64, k)
	for a := 0; a < k; a++ {
		topicSim[a] = make([]float64, k)
		topicSim[a][a] = 1.0
	}
	for a := 0; a < k; a++ {
		ma := cr.members[a]
		for b := a + 1; b < k; b++ {
			mb := cr.members[b]
			sum := 0.0
			for _, i := range ma {
				for _, j := range mb {
					sum += g.at(i, j)
				}
			}
			avg := sum / float64(max(1, len(ma)*len(mb)))
			topicSim[a][b] = avg
			topicSim[b][a] = avg
		}
	}

	// Classical MDS on target distances d(a, b) = sqrt(max(0.05, 1 - sim(a, b))).
	distSq := make([][]float64, k)
	rowMean := make([]float64, k)
	grandMean := 0.0
	for a := 0; a < k; a++ {
		distSq[a] = make([]float64, k)
		for b := 0; b < k; b++ {
			if a == b {
				continue
			}
			d2 := math.Max(0.08, 1.0-topicSim[a][b])
			distSq[a][b] = d2
			rowMean[a] += d2
			grandMean += d2
		}
		rowMean[a] /= float64(k)
	}
	grandMean /= float64(k * k)

	// Double-centered Gram matrix B = -0.5 * (D^2 - rowMean - colMean + grandMean).
	B := make([][]float64, k)
	for a := 0; a < k; a++ {
		B[a] = make([]float64, k)
		for b := 0; b < k; b++ {
			B[a][b] = -0.5 * (distSq[a][b] - rowMean[a] - rowMean[b] + grandMean)
		}
	}

	// Extract top 2 eigenvectors of small symmetric K x K matrix B (K <= 10) via Jacobi / power iteration.
	eigs, vecs := top2EigenSymmetric(B)
	for t := 0; t < k; t++ {
		sx := math.Sqrt(math.Max(0, eigs[0]))
		sy := math.Sqrt(math.Max(0, eigs[1]))
		pos[t] = [2]float64{vecs[0][t] * sx, vecs[1][t] * sy}
	}

	// Fallback circular spread if degenerate (e.g. completely identical inter-topic distances).
	spread := 0.0
	for a := 0; a < k; a++ {
		for b := a + 1; b < k; b++ {
			spread += math.Hypot(pos[a][0]-pos[b][0], pos[a][1]-pos[b][1])
		}
	}
	if spread < 1e-4 {
		for t := 0; t < k; t++ {
			ang := 2.0 * math.Pi * float64(t) / float64(k)
			pos[t] = [2]float64{math.Cos(ang), math.Sin(ang)}
		}
	}

	// Light stress majorization (SMACOF) on topic centers so related topics sit adjacent
	// and proportional to cluster sizes without colliding.
	for iter := 0; iter < 30; iter++ {
		next := make([][2]float64, k)
		for a := 0; a < k; a++ {
			var sx, sy, wSum float64
			for b := 0; b < k; b++ {
				if a == b {
					continue
				}
				target := math.Sqrt(math.Max(0.15, 1.0-topicSim[a][b]))
				dx := pos[a][0] - pos[b][0]
				dy := pos[a][1] - pos[b][1]
				cur := math.Hypot(dx, dy)
				w := 0.5 + topicSim[a][b]
				if cur > 1e-6 {
					sx += w * (pos[b][0] + target*dx/cur)
					sy += w * (pos[b][1] + target*dy/cur)
				} else {
					ang := float64(a*7+b*3) * 1.1
					sx += w * (pos[b][0] + target*math.Cos(ang))
					sy += w * (pos[b][1] + target*math.Sin(ang))
				}
				wSum += w
			}
			if wSum > 0 {
				next[a] = [2]float64{sx / wSum, sy / wSum}
			} else {
				next[a] = pos[a]
			}
		}
		pos = next
	}

	separateOverlappingCenters(pos)
	return pos
}

func separateOverlappingCenters(pos [][2]float64) {
	k := len(pos)
	if k <= 1 {
		return
	}
	for iter := 0; iter < 15; iter++ {
		for a := 0; a < k; a++ {
			for b := a + 1; b < k; b++ {
				dx := pos[a][0] - pos[b][0]
				dy := pos[a][1] - pos[b][1]
				d := math.Hypot(dx, dy)
				const minSep = 0.28
				if d < minSep {
					var ux, uy float64
					if d > 1e-6 {
						ux, uy = dx/d, dy/d
					} else {
						ang := float64(a*11+b*5) * 0.9
						ux, uy = math.Cos(ang), math.Sin(ang)
					}
					push := 0.5 * (minSep - d)
					pos[a][0] += ux * push
					pos[a][1] += uy * push
					pos[b][0] -= ux * push
					pos[b][1] -= uy * push
				}
			}
		}
	}
}

func top2EigenSymmetric(A [][]float64) ([2]float64, [2][]float64) {
	k := len(A)
	// Copy A and run classic deterministic Jacobi eigendecomposition (K <= 10 -> instant & exact!).
	M := make([][]float64, k)
	V := make([][]float64, k)
	for i := 0; i < k; i++ {
		M[i] = make([]float64, k)
		V[i] = make([]float64, k)
		copy(M[i], A[i])
		V[i][i] = 1.0
	}

	for sweep := 0; sweep < 40; sweep++ {
		maxOff := 0.0
		p, q := 0, 1
		for i := 0; i < k; i++ {
			for j := i + 1; j < k; j++ {
				if v := math.Abs(M[i][j]); v > maxOff {
					maxOff = v
					p, q = i, j
				}
			}
		}
		if maxOff < 1e-11 {
			break
		}
		diff := M[q][q] - M[p][p]
		var t float64
		if math.Abs(M[p][q]) < math.Abs(diff)*1e-18 {
			t = M[p][q] / diff
		} else {
			phi := diff / (2.0 * M[p][q])
			t = 1.0 / (math.Abs(phi) + math.Sqrt(phi*phi+1.0))
			if phi < 0 {
				t = -t
			}
		}
		c := 1.0 / math.Sqrt(1.0+t*t)
		s := t * c
		tau := s / (1.0 + c)
		h := t * M[p][q]
		M[p][p] -= h
		M[q][q] += h
		M[p][q] = 0
		M[q][p] = 0
		for r := 0; r < k; r++ {
			if r == p || r == q {
				continue
			}
			rp := M[r][p]
			rq := M[r][q]
			M[r][p] = rp - s*(rq+tau*rp)
			M[p][r] = M[r][p]
			M[r][q] = rq + s*(rp-tau*rq)
			M[q][r] = M[r][q]
		}
		for r := 0; r < k; r++ {
			vp := V[r][p]
			vq := V[r][q]
			V[r][p] = vp - s*(vq+tau*vp)
			V[r][q] = vq + s*(vp-tau*vq)
		}
	}

	order := make([]int, k)
	for i := range order {
		order[i] = i
	}
	slices.SortFunc(order, func(a, b int) int {
		return cmp.Compare(M[b][b], M[a][a])
	})

	var eigs [2]float64
	var vecs [2][]float64
	for axis := 0; axis < 2; axis++ {
		vecs[axis] = make([]float64, k)
		if axis < k {
			col := order[axis]
			eigs[axis] = M[col][col]
			for i := 0; i < k; i++ {
				vecs[axis][i] = V[i][col]
			}
			// Canonical sign convention for strict determinism (first largest-magnitude entry >= 0).
			maxI := 0
			for i := 1; i < k; i++ {
				if math.Abs(vecs[axis][i]) > math.Abs(vecs[axis][maxI]) {
					maxI = i
				}
			}
			if vecs[axis][maxI] < 0 {
				for i := 0; i < k; i++ {
					vecs[axis][i] = -vecs[axis][i]
				}
			}
		}
	}
	return eigs, vecs
}

func embedItems2D(c *corpus, g *simGraph, cr clusterResult, topicPos [][2]float64, mode Mode) [][2]float64 {
	n := len(c.docs)
	pts := make([][2]float64, n)
	if n == 0 {
		return pts
	}
	if mode == ModeColor && c.colorCapable {
		for i := range c.docs {
			d := &c.docs[i]
			tc := topicPos[cr.assign[i]]
			if d.hasVisual && len(d.palette) > 0 {
				x, y := colorTo2D(d.meanLab)
				// Anchor softly toward topic centroid while letting exact Lab coordinates drive smooth gradients.
				pts[i] = [2]float64{0.35*tc[0] + 0.65*x, 0.35*tc[1] + 0.65*y}
			} else {
				sp := cr.spectral[i]
				pts[i] = [2]float64{tc[0] + 0.25*sp[0], tc[1] + 0.25*sp[1]}
			}
		}
		return pts
	}

	// Initialize each item near its topic centroid + subtle deterministic spectral offset.
	for i := 0; i < n; i++ {
		tc := topicPos[cr.assign[i]]
		var sx, sy float64
		if i < len(cr.spectral) {
			sx, sy = cr.spectral[i][0], cr.spectral[i][1]
		}
		// Add tiny deterministic spiral perturbation so identical items never collapse to exact same float point.
		ang := float64(i) * 2.399963229728653 // golden angle
		pts[i] = [2]float64{
			tc[0] + 0.26*sx + 0.02*math.Cos(ang),
			tc[1] + 0.26*sy + 0.02*math.Sin(ang),
		}
	}

	// Sparse neighbor-attracted relaxation: each item blends its topic centroid with
	// its top-12 semantic neighbors (including cross-topic neighbors so related items
	// gravitate cleanly toward shared territory borders!).
	next := make([][2]float64, n)
	for iter := 0; iter < 14; iter++ {
		for i := 0; i < n; i++ {
			tc := topicPos[cr.assign[i]]
			// Strong centroid cohesion keeps items grounded in their territory.
			sumX := 1.45 * tc[0]
			sumY := 1.45 * tc[1]
			wSum := 1.45

			nbrs := g.knn[i]
			lim := min(12, len(nbrs))
			for m := 0; m < lim; m++ {
				nb := nbrs[m]
				if nb.score <= 0.02 {
					break
				}
				w := nb.score
				if cr.assign[nb.idx] != cr.assign[i] {
					// Cross-topic neighbors gently pull boundary items toward the facing edge!
					w *= 0.65
				}
				sumX += w * pts[nb.idx][0]
				sumY += w * pts[nb.idx][1]
				wSum += w
			}
			next[i] = [2]float64{sumX / wSum, sumY / wSum}
		}
		pts, next = next, pts
	}
	return pts
}

func normalizeToGrid(topicPos [][2]float64, itemPts [][2]float64, assign []int, cols, rows int) ([][2]float64, [][2]float64) {
	n := len(itemPts)
	k := len(topicPos)
	outItems := make([][2]float64, n)
	outTopics := make([][2]float64, k)
	if n == 0 {
		return outTopics, outItems
	}

	minX, maxX := itemPts[0][0], itemPts[0][0]
	minY, maxY := itemPts[0][1], itemPts[0][1]
	for i := 1; i < n; i++ {
		if itemPts[i][0] < minX {
			minX = itemPts[i][0]
		}
		if itemPts[i][0] > maxX {
			maxX = itemPts[i][0]
		}
		if itemPts[i][1] < minY {
			minY = itemPts[i][1]
		}
		if itemPts[i][1] > maxY {
			maxY = itemPts[i][1]
		}
	}
	// If landscape grid has cols > rows and vertical spread exceeds horizontal spread,
	// swap axes so the principal semantic axis spans the wider horizontal dimension!
	spanX := maxX - minX
	spanY := maxY - minY
	swapAxes := cols > rows && spanY > spanX*1.15

	getXY := func(p [2]float64) (float64, float64) {
		if swapAxes {
			return p[1], p[0]
		}
		return p[0], p[1]
	}
	if swapAxes {
		minX, maxX, minY, maxY = minY, maxY, minX, maxX
		spanX, spanY = spanY, spanX
	}

	// Blend linear coordinate scaling with quantile rank scaling so items fill the grid cleanly.
	orderX := make([]int, n)
	orderY := make([]int, n)
	for i := 0; i < n; i++ {
		orderX[i] = i
		orderY[i] = i
	}
	slices.SortFunc(orderX, func(a, b int) int {
		xa, _ := getXY(itemPts[a])
		xb, _ := getXY(itemPts[b])
		if c := cmp.Compare(xa, xb); c != 0 {
			return c
		}
		return cmp.Compare(a, b)
	})
	slices.SortFunc(orderY, func(a, b int) int {
		_, ya := getXY(itemPts[a])
		_, yb := getXY(itemPts[b])
		if c := cmp.Compare(ya, yb); c != 0 {
			return c
		}
		return cmp.Compare(a, b)
	})
	rankX := make([]float64, n)
	rankY := make([]float64, n)
	denom := float64(max(1, n-1))
	for pos, idx := range orderX {
		rankX[idx] = float64(pos) / denom
	}
	for pos, idx := range orderY {
		rankY[idx] = float64(pos) / denom
	}

	maxC := float64(max(0, cols-1))
	maxR := float64(max(0, rows-1))
	for i := 0; i < n; i++ {
		x, y := getXY(itemPts[i])
		var lx, ly float64
		if spanX > 1e-9 {
			lx = (x - minX) / spanX
		} else {
			lx = rankX[i]
		}
		if spanY > 1e-9 {
			ly = (y - minY) / spanY
		} else {
			ly = rankY[i]
		}
		// 65% metric linear + 35% rank spread avoids collapsing dense clusters into a single corner.
		nx := (0.65*lx + 0.35*rankX[i]) * maxC
		ny := (0.65*ly + 0.35*rankY[i]) * maxR
		outItems[i] = [2]float64{nx, ny}
	}

	// Recompute normalized topic centers as the mean of their normalized items!
	counts := make([]int, k)
	for i, p := range outItems {
		t := assign[i]
		outTopics[t][0] += p[0]
		outTopics[t][1] += p[1]
		counts[t]++
	}
	for t := 0; t < k; t++ {
		if counts[t] > 0 {
			outTopics[t][0] /= float64(counts[t])
			outTopics[t][1] /= float64(counts[t])
		}
	}
	return outTopics, outItems
}

// refineGridSwaps runs intra-topic 2-opt swap passes strictly increasing total
// 8-connected grid neighbor semantic similarity (including across territory borders!).
// Preserves 100% territory geometry & zero cell overlaps.
func refineGridSwaps(g *simGraph, cr clusterResult, itemPos [][2]int, cols, rows int) {
	n := len(itemPos)
	if n <= 2 {
		return
	}
	grid := make([]int, cols*rows)
	for i := range grid {
		grid[i] = -1
	}
	for idx, p := range itemPos {
		grid[p[1]*cols+p[0]] = idx
	}

	// 8-connected offsets: 4-neighbors weighted 1.0, diagonal 8-neighbors weighted 0.55.
	type offW struct {
		dc, dr int
		w      float64
	}
	offs := [8]offW{
		{-1, 0, 1.0}, {1, 0, 1.0}, {0, -1, 1.0}, {0, 1, 1.0},
		{-1, -1, 0.55}, {1, -1, 0.55}, {-1, 1, 0.55}, {1, 1, 0.55},
	}

	localAffinity := func(itemIdx, c, r, ignoreIdx int) float64 {
		acc := 0.0
		rowOff := itemIdx * g.n
		for _, o := range offs {
			nc, nr := c+o.dc, r+o.dr
			if nc < 0 || nc >= cols || nr < 0 || nr >= rows {
				continue
			}
			nb := grid[nr*cols+nc]
			if nb >= 0 && nb != ignoreIdx && nb != itemIdx {
				acc += o.w * g.mat[rowOff+nb]
			}
		}
		return acc
	}

	for pass := 0; pass < 4; pass++ {
		swaps := 0
		for t := 0; t < cr.k; t++ {
			members := cr.members[t]
			m := len(members)
			if m <= 1 {
				continue
			}
			// Cap quadratic inner loop stride if single giant cluster > 64 items.
			stepLimit := m
			if m > 64 {
				stepLimit = 64
			}
			// Precompute current local affinity for all members in this topic.
			curAff := make([]float64, m)
			for idxM, u := range members {
				pu := itemPos[u]
				curAff[idxM] = localAffinity(u, pu[0], pu[1], -1)
			}
			for a := 0; a < m; a++ {
				u := members[a]
				pu := itemPos[u]
				cu, ru := pu[0], pu[1]
				curU := curAff[a]

				bestB := -1
				bestGain := 1e-6
				bEnd := min(m, a+1+stepLimit)
				for b := a + 1; b < bEnd; b++ {
					v := members[b]
					pv := itemPos[v]
					cv, rv := pv[0], pv[1]

					before := curU + curAff[b]
					after := localAffinity(u, cv, rv, v) + localAffinity(v, cu, ru, u)
					dc, dr := absInt(cu-cv), absInt(ru-rv)
					if dc <= 1 && dr <= 1 {
						w := 1.0
						if dc == 1 && dr == 1 {
							w = 0.55
						}
						after += 2.0 * w * g.at(u, v)
					}
					if gain := after - before; gain > bestGain {
						bestGain = gain
						bestB = b
					}
				}
				if bestB >= 0 {
					v := members[bestB]
					pv := itemPos[v]
					itemPos[u], itemPos[v] = pv, pu
					grid[pu[1]*cols+pu[0]] = v
					grid[pv[1]*cols+pv[0]] = u
					curAff[a] = localAffinity(u, pv[0], pv[1], -1)
					curAff[bestB] = localAffinity(v, pu[0], pu[1], -1)
					swaps++
				}
			}
		}
		if swaps == 0 {
			break
		}
	}
}

// assignContrastingSlots assigns deterministic palette slots 0..9 to topics such that
// spatially adjacent topic territories get maximally separated palette slots.
func assignContrastingSlots(cr clusterResult, itemPos [][2]int, cols, rows int, gridItem []int) []int {
	k := cr.k
	slots := make([]int, k)
	if k == 0 {
		return slots
	}
	// Build topic adjacency weights (count of shared 4-connected grid borders).
	adj := make([][]int, k)
	for i := range adj {
		adj[i] = make([]int, k)
	}
	for r := 0; r < rows; r++ {
		for c := 0; c < cols; c++ {
			idx := gridItem[r*cols+c]
			if idx < 0 {
				continue
			}
			ta := cr.assign[idx]
			if c+1 < cols {
				if nb := gridItem[r*cols+(c+1)]; nb >= 0 {
					tb := cr.assign[nb]
					if ta != tb {
						adj[ta][tb]++
						adj[tb][ta]++
					}
				}
			}
			if r+1 < rows {
				if nb := gridItem[(r+1)*cols+c]; nb >= 0 {
					tb := cr.assign[nb]
					if ta != tb {
						adj[ta][tb]++
						adj[tb][ta]++
					}
				}
			}
		}
	}

	// Palette slot ordering spreads hues evenly around the 10-slot wheel.
	preferredOrder := [10]int{0, 4, 7, 2, 9, 5, 1, 6, 3, 8}
	used := make([]bool, 10)
	assigned := make([]bool, k)

	for t := 0; t < k; t++ {
		bestSlot := preferredOrder[t%10]
		bestScore := math.Inf(-1)
		for _, cand := range preferredOrder {
			if used[cand] && t < 10 {
				continue
			}
			// Circular distance around the 10-slot palette wheel to all already-assigned adjacent topics.
			minDist := 10.0
			weightedDist := 0.0
			totalBorder := 0
			for other := 0; other < k; other++ {
				if !assigned[other] || adj[t][other] == 0 {
					continue
				}
				d := absInt(cand - slots[other])
				if d > 5 {
					d = 10 - d
				}
				if float64(d) < minDist {
					minDist = float64(d)
				}
				weightedDist += float64(d * adj[t][other])
				totalBorder += adj[t][other]
			}
			score := minDist*10.0
			if totalBorder > 0 {
				score += weightedDist / float64(totalBorder)
			}
			if score > bestScore {
				bestScore = score
				bestSlot = cand
			}
		}
		slots[t] = bestSlot
		if bestSlot >= 0 && bestSlot < 10 {
			used[bestSlot] = true
		}
		assigned[t] = true
	}
	return slots
}

func round3(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return math.Round(v*1000.0) / 1000.0
}
