package semantic

import (
	"math"
)

// solveLAP solves the square Linear Assignment Problem (minimizing sum_i cost[i][assign[i]])
// using the exact O(m^3) shortest augmenting path (Jonker-Volgenant / Hungarian) algorithm.
// Deterministic for any finite square matrix.
func solveLAP(cost [][]float64) []int {
	m := len(cost)
	if m == 0 {
		return nil
	}
	if m == 1 {
		return []int{0}
	}

	u := make([]float64, m+1)
	v := make([]float64, m+1)
	p := make([]int, m+1)
	way := make([]int, m+1)
	minv := make([]float64, m+1)
	used := make([]bool, m+1)

	for i := 1; i <= m; i++ {
		p[0] = i
		j0 := 0
		for j := 0; j <= m; j++ {
			minv[j] = math.Inf(1)
			used[j] = false
			way[j] = 0
		}
		for {
			used[j0] = true
			i0 := p[j0]
			delta := math.Inf(1)
			j1 := 0
			row := cost[i0-1]
			ui0 := u[i0]
			for j := 1; j <= m; j++ {
				if used[j] {
					continue
				}
				cur := row[j-1] - ui0 - v[j]
				if cur < minv[j] {
					minv[j] = cur
					way[j] = j0
				}
				if minv[j] < delta {
					delta = minv[j]
					j1 = j
				}
			}
			if j1 == 0 || math.IsInf(delta, 0) || math.IsNaN(delta) {
				break
			}
			for j := 0; j <= m; j++ {
				if used[j] {
					u[p[j]] += delta
					v[j] -= delta
				} else {
					minv[j] -= delta
				}
			}
			j0 = j1
			if p[j0] == 0 {
				break
			}
		}
		for {
			j1 := way[j0]
			p[j0] = p[j1]
			j0 = j1
			if j0 == 0 {
				break
			}
		}
	}

	assign := make([]int, m)
	for j := 1; j <= m; j++ {
		if p[j] >= 1 && p[j] <= m {
			assign[p[j]-1] = j - 1
		}
	}
	return assign
}

// solveLargeAssignment handles rare m > 200 single-topic cases (e.g. topics=1 with 500 items)
// in O(m log m + m * passes) time using greedy spatial assignment + 2-opt Euclidean refinement.
func solveLargeAssignment(pts [][2]float64, slots [][2]int) []int {
	m := len(pts)
	if m == 0 {
		return nil
	}
	// Initial greedy assignment ordered by distance from grid center (outer points first).
	cx, cy := 0.0, 0.0
	for _, s := range slots {
		cx += float64(s[0])
		cy += float64(s[1])
	}
	cx /= float64(m)
	cy /= float64(m)

	used := make([]bool, m)
	assign := make([]int, m)
	for i := 0; i < m; i++ {
		bestSlot := -1
		bestD := math.Inf(1)
		px, py := pts[i][0], pts[i][1]
		for s := 0; s < m; s++ {
			if used[s] {
				continue
			}
			dx := px - float64(slots[s][0])
			dy := py - float64(slots[s][1])
			d := dx*dx + dy*dy
			if d < bestD {
				bestD = d
				bestSlot = s
			}
		}
		used[bestSlot] = true
		assign[i] = bestSlot
	}

	// 2-opt swap refinement minimizing total squared Euclidean displacement.
	for pass := 0; pass < 12; pass++ {
		swapped := false
		for i := 0; i < m; i++ {
			si := assign[i]
			pix, piy := pts[i][0], pts[i][1]
			six, siy := float64(slots[si][0]), float64(slots[si][1])
			di := (pix-six)*(pix-six) + (piy-siy)*(piy-siy)
			for j := i + 1; j < m; j++ {
				sj := assign[j]
				pjx, pjy := pts[j][0], pts[j][1]
				sjx, sjy := float64(slots[sj][0]), float64(slots[sj][1])
				cur := di + (pjx-sjx)*(pjx-sjx) + (pjy-sjy)*(pjy-sjy)
				alt := (pix-sjx)*(pix-sjx) + (piy-sjy)*(piy-sjy) + (pjx-six)*(pjx-six) + (pjy-siy)*(pjy-siy)
				if alt+1e-9 < cur {
					assign[i], assign[j] = sj, si
					si = sj
					six, siy = sjx, sjy
					di = (pix-six)*(pix-six) + (piy-siy)*(piy-siy)
					swapped = true
				}
			}
		}
		if !swapped {
			break
		}
	}
	return assign
}

// partitionGrid assigns N active grid cells to K topics with exact capacities `caps`
// minimizing sum_cell ||cell - center[topic]||^2 (exact discrete Laguerre / Power Diagram)
// via negative-cycle canceling on the K-node topic transfer graph, followed by 4-connectivity healing.
func partitionGrid(activeSlots [][2]int, cols, rows int, centers [][2]float64, caps []int) []int {
	n := len(activeSlots)
	k := len(caps)
	cellTopic := make([]int, n)
	if n == 0 || k <= 1 {
		return cellTopic
	}

	// Precompute squared Euclidean cost[cell][topic].
	cost := make([]float64, n*k)
	for ci, s := range activeSlots {
		sx, sy := float64(s[0]), float64(s[1])
		off := ci * k
		for t := 0; t < k; t++ {
			dx := sx - centers[t][0]
			dy := sy - centers[t][1]
			cost[off+t] = dx*dx + dy*dy
		}
	}

	// Deterministic initial capacity-feasible assignment: assign each cell to nearest
	// topic with remaining capacity, breaking ties by topic index.
	rem := make([]int, k)
	copy(rem, caps)
	for ci := 0; ci < n; ci++ {
		off := ci * k
		bestT := -1
		bestC := math.Inf(1)
		for t := 0; t < k; t++ {
			if rem[t] <= 0 {
				continue
			}
			if cost[off+t] < bestC {
				bestC = cost[off+t]
				bestT = t
			}
		}
		cellTopic[ci] = bestT
		rem[bestT]--
	}

	// Exact Min-Cost Flow Cycle-Canceling on the K-node transfer graph (K <= 10).
	// Edge (a -> b) has weight min_{c in a} (cost[c][b] - cost[c][a]).
	const eps = 1e-9
	edgeWeight := make([]float64, k*k)
	edgeCell := make([]int, k*k)
	dist := make([]float64, k)
	parent := make([]int, k)

	maxIters := n * 4
	if maxIters < 64 {
		maxIters = 64
	}
	for iter := 0; iter < maxIters; iter++ {
		for idx := range edgeWeight {
			edgeWeight[idx] = math.Inf(1)
			edgeCell[idx] = -1
		}
		for ci := 0; ci < n; ci++ {
			a := cellTopic[ci]
			off := ci * k
			ca := cost[off+a]
			for b := 0; b < k; b++ {
				if b == a {
					continue
				}
				w := cost[off+b] - ca
				eIdx := a*k + b
				if w < edgeWeight[eIdx] {
					edgeWeight[eIdx] = w
					edgeCell[eIdx] = ci
				}
			}
		}

		// Bellman-Ford from virtual super-source (dist[t]=0) to detect any negative cycle.
		for t := 0; t < k; t++ {
			dist[t] = 0
			parent[t] = -1
		}
		cycleNode := -1
		for step := 0; step < k; step++ {
			cycleNode = -1
			for a := 0; a < k; a++ {
				for b := 0; b < k; b++ {
					if a == b {
						continue
					}
					w := edgeWeight[a*k+b]
					if math.IsInf(w, 1) {
						continue
					}
					if dist[a]+w < dist[b]-eps {
						dist[b] = dist[a] + w
						parent[b] = a
						if step == k-1 {
							cycleNode = b
						}
					}
				}
			}
		}
		if cycleNode == -1 {
			break // Globally optimal discrete Power Diagram!
		}

		// Walk back k steps to guarantee we are strictly inside the cycle.
		v := cycleNode
		for step := 0; step < k; step++ {
			v = parent[v]
		}
		// Extract cycle nodes.
		var cycle []int
		cur := v
		for {
			cycle = append(cycle, cur)
			cur = parent[cur]
			if cur == v || len(cycle) > k {
				break
			}
		}
		if len(cycle) < 2 || cur != v {
			break
		}
		// Apply simultaneous transfer along cycle (parent[x] -> x).
		// Check net delta and ensure distinct cells before mutating.
		valid := true
		totalDelta := 0.0
		moves := make([]struct {
			cell int
			to   int
		}, len(cycle))
		for idx, to := range cycle {
			from := parent[to]
			ci := edgeCell[from*k+to]
			if ci < 0 || cellTopic[ci] != from {
				valid = false
				break
			}
			totalDelta += edgeWeight[from*k+to]
			moves[idx] = struct {
				cell int
				to   int
			}{cell: ci, to: to}
		}
		if !valid || totalDelta >= -eps {
			break
		}
		for _, mv := range moves {
			cellTopic[mv.cell] = mv.to
		}
	}

	// Verify 4-connectivity of every topic island and heal any rare diagonal-only splits.
	healContiguity(activeSlots, cols, rows, cellTopic, cost, k)
	return cellTopic
}

func healContiguity(activeSlots [][2]int, cols, rows int, cellTopic []int, cost []float64, k int) {
	n := len(activeSlots)
	if n <= 2 || k <= 1 {
		return
	}
	grid := make([]int, cols*rows)
	for i := range grid {
		grid[i] = -1
	}
	for ci, s := range activeSlots {
		grid[s[1]*cols+s[0]] = ci
	}

	neighbors4 := func(ci int) [4]int {
		res := [4]int{-1, -1, -1, -1}
		c, r := activeSlots[ci][0], activeSlots[ci][1]
		if c > 0 {
			res[0] = grid[r*cols+(c-1)]
		}
		if c+1 < cols {
			res[1] = grid[r*cols+(c+1)]
		}
		if r > 0 {
			res[2] = grid[(r-1)*cols+c]
		}
		if r+1 < rows {
			res[3] = grid[(r+1)*cols+c]
		}
		return res
	}

	// Returns connected components for topic t.
	componentsOf := func(t int) [][]int {
		seen := make([]bool, n)
		var comps [][]int
		queue := make([]int, 0, 32)
		for ci := 0; ci < n; ci++ {
			if cellTopic[ci] != t || seen[ci] {
				continue
			}
			comp := []int{ci}
			seen[ci] = true
			queue = queue[:0]
			queue = append(queue, ci)
			for head := 0; head < len(queue); head++ {
				u := queue[head]
				for _, nb := range neighbors4(u) {
					if nb >= 0 && !seen[nb] && cellTopic[nb] == t {
						seen[nb] = true
						comp = append(comp, nb)
						queue = append(queue, nb)
					}
				}
			}
			comps = append(comps, comp)
		}
		return comps
	}

	totalComponents := func() int {
		tot := 0
		for t := 0; t < k; t++ {
			tot += len(componentsOf(t))
		}
		return tot
	}

	// Up to 24 healing swaps: strictly reduce total disconnected components while minimizing cost increase.
	for pass := 0; pass < 24; pass++ {
		curComps := totalComponents()
		if curComps <= k {
			break // Every topic is a single 4-connected territory!
		}
		improved := false
		for t := 0; t < k; t++ {
			comps := componentsOf(t)
			if len(comps) <= 1 {
				continue
			}
			// Largest component is the main island; pick cells in smaller fragments.
			mainIdx := 0
			for i := 1; i < len(comps); i++ {
				if len(comps[i]) > len(comps[mainIdx]) {
					mainIdx = i
				}
			}
			inMain := make([]bool, n)
			for _, ci := range comps[mainIdx] {
				inMain[ci] = true
			}

			// Collect frontier cells adjacent to main island (belonging to other topics).
			var frontier []int
			inFront := make([]bool, n)
			for _, ci := range comps[mainIdx] {
				for _, nb := range neighbors4(ci) {
					if nb >= 0 && cellTopic[nb] != t && !inFront[nb] {
						inFront[nb] = true
						frontier = append(frontier, nb)
					}
				}
			}

			bestSwapU, bestSwapV := -1, -1
			bestDelta := math.Inf(1)
			bestNewComps := curComps

			for ci, comp := range comps {
				if ci == mainIdx {
					continue
				}
				for _, u := range comp {
					// Try swapping fragment cell u (topic t) with frontier cell v (topic b)
					for _, v := range frontier {
						b := cellTopic[v]
						// Prefer direct neighbor topic b touching u, or any frontier cell that reduces components.
						cellTopic[u], cellTopic[v] = b, t
						nc := totalComponents()
						cellTopic[u], cellTopic[v] = t, b
						if nc < bestNewComps || (nc == bestNewComps && nc < curComps) {
							delta := (cost[u*k+b] + cost[v*k+t]) - (cost[u*k+t] + cost[v*k+b])
							if nc < bestNewComps || delta < bestDelta {
								bestNewComps = nc
								bestDelta = delta
								bestSwapU = u
								bestSwapV = v
							}
						}
					}
				}
			}
			if bestSwapU >= 0 && bestNewComps < curComps {
				cellTopic[bestSwapU], cellTopic[bestSwapV] = cellTopic[bestSwapV], cellTopic[bestSwapU]
				improved = true
				break
			}
		}
		if !improved {
			break
		}
	}
}
