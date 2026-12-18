package semantic

import (
	"cmp"
	"math"
	"slices"
)

func chooseTopicCount(n, requested int) int {
	if n <= 0 {
		return 0
	}
	if requested > 0 {
		return min(min(requested, 10), n)
	}
	switch {
	case n <= 3:
		return 1
	case n <= 7:
		return 2
	case n <= 14:
		return 3
	case n <= 24:
		return 4
	case n <= 36:
		return 5
	case n <= 48:
		return 6
	case n <= 62:
		return 7
	case n <= 84:
		return 8
	case n <= 130:
		return 9
	default:
		return 10
	}
}

type clusterResult struct {
	k         int
	assign    []int         // item index -> cluster index 0..k-1
	members   [][]int       // cluster index -> sorted item indices
	spectral  [][2]float64  // optional 2D spectral hint per item (normalized)
	embedding [][]float64   // n x d spectral coordinates
}

func clusterCorpus(c *corpus, g *simGraph, mode Mode, requestedK int) clusterResult {
	n := len(c.docs)
	if n == 0 {
		return clusterResult{}
	}
	k := chooseTopicCount(n, requestedK)
	if k <= 1 {
		members := make([]int, n)
		for i := range members {
			members[i] = i
		}
		return clusterResult{
			k:       1,
			assign:  make([]int, n),
			members: [][]int{members},
		}
	}

	// Build normalized feature coordinates for clustering:
	// - In ModeColor (when colorCapable), cluster directly in CIELAB + visual space
	//   (with non-visual items cleanly separated into their own cluster if mixed).
	// - In ModeSemantic (or fallback), use sparse k-NN Normalized Spectral Embedding
	//   followed by deterministic density-weighted farthest-first k-means++ and
	//   direct affinity refinement on the full similarity matrix.
	var coords [][]float64
	if mode == ModeColor && c.colorCapable {
		coords = buildColorClusterCoords(c)
	} else {
		dim := min(n, max(k+1, 4))
		coords = spectralEmbedding(c, g, dim)
	}

	assign := deterministicKMeans(c, g, coords, k)

	// Refine directly against full pairwise similarity matrix S for high semantic purity
	// and balanced cluster sizes.
	assign = refineByAffinity(c, g, assign, k, mode)

	// Compact non-empty clusters & optionally merge tiny noise singletons on large slices
	// unless user explicitly pinned a topic count.
	assign, k = compactAndCleanClusters(c, g, assign, k, requestedK == 0)

	members := make([][]int, k)
	for i, cl := range assign {
		members[cl] = append(members[cl], i)
	}

	// Sort clusters deterministically: largest first, tie-broken by earliest canonical item ID.
	order := make([]int, k)
	for i := range order {
		order[i] = i
	}
	slices.SortFunc(order, func(a, b int) int {
		ma, mb := members[a], members[b]
		if c := cmp.Compare(len(mb), len(ma)); c != 0 {
			return c
		}
		return cmp.Compare(c.docs[ma[0]].item.ID, c.docs[mb[0]].item.ID)
	})

	remap := make([]int, k)
	newMembers := make([][]int, k)
	for newID, oldID := range order {
		remap[oldID] = newID
		newMembers[newID] = members[oldID]
	}
	for i := range assign {
		assign[i] = remap[assign[i]]
	}

	spec2D := make([][2]float64, n)
	for i := 0; i < n; i++ {
		if len(coords[i]) >= 2 {
			spec2D[i] = [2]float64{coords[i][0], coords[i][1]}
		} else if len(coords[i]) == 1 {
			spec2D[i] = [2]float64{coords[i][0], 0}
		}
	}

	return clusterResult{
		k:         k,
		assign:    assign,
		members:   newMembers,
		spectral:  spec2D,
		embedding: coords,
	}
}

func buildColorClusterCoords(c *corpus) [][]float64 {
	n := len(c.docs)
	coords := make([][]float64, n)
	for i := range c.docs {
		d := &c.docs[i]
		v := make([]float64, 5)
		if d.hasVisual && len(d.palette) > 0 {
			// Scaled Lab + visual indicator
			v[0] = (d.meanLab.l - 50.0) / 50.0
			v[1] = d.meanLab.a / 65.0
			v[2] = d.meanLab.b / 65.0
			v[3] = d.meanLab.chroma() / 70.0
			v[4] = 1.2
		} else {
			v[0] = 0
			v[1] = 0
			v[2] = 0
			v[3] = 0
			v[4] = -1.6
		}
		coords[i] = v
	}
	return coords
}

// spectralEmbedding computes the top `dim` non-trivial eigenvectors of the symmetric
// normalized affinity matrix D^{-1/2} W D^{-1/2} using deterministic orthogonal subspace
// iteration on a sparse symmetrized k-NN graph (fast: ~2-5 ms for N=500).
func spectralEmbedding(c *corpus, g *simGraph, dim int) [][]float64 {
	n := g.n
	if n == 0 {
		return nil
	}
	if dim > n {
		dim = n
	}

	// Build sparse symmetric k-NN adjacency with tiny global epsilon for connectivity.
	type edge struct {
		j int
		w float64
	}
	adj := make([][]edge, n)
	kNN := min(24, max(1, n-1))
	edgeMaps := make([]map[int]float64, n)
	for i := 0; i < n; i++ {
		edgeMaps[i] = make(map[int]float64, kNN)
	}
	for i := 0; i < n; i++ {
		nbrs := g.knn[i]
		lim := min(kNN, len(nbrs))
		for m := 0; m < lim; m++ {
			j := nbrs[m].idx
			// Sharpen similarities slightly so cluster boundaries stand out cleanly.
			w := math.Pow(nbrs[m].score, 1.35) + 0.004
			if w > edgeMaps[i][j] {
				edgeMaps[i][j] = w
			}
			if w > edgeMaps[j][i] {
				edgeMaps[j][i] = w
			}
		}
	}

	deg := make([]float64, n)
	for i := 0; i < n; i++ {
		row := make([]edge, 0, len(edgeMaps[i])+1)
		// Self-loop (lazy random walk) ensures positive semi-definite spectrum and fast convergence!
		row = append(row, edge{j: i, w: 1.0})
		for j, w := range edgeMaps[i] {
			row = append(row, edge{j: j, w: w})
		}
		slices.SortFunc(row, func(a, b edge) int { return cmp.Compare(a.j, b.j) })
		sum := 0.0
		for _, e := range row {
			sum += e.w
		}
		adj[i] = row
		deg[i] = sum
	}
	invSqrtDeg := make([]float64, n)
	for i := 0; i < n; i++ {
		if deg[i] > 0 {
			invSqrtDeg[i] = 1.0 / math.Sqrt(deg[i])
		}
	}

	// Normalized lazy transition matrix M = 0.5 * (I + D^{-1/2} W D^{-1/2}) has eigenvalues in [0, 1],
	// with top eigenvector v0 = sqrt(deg). We iterate `cols = min(dim+1, n)` vectors
	// initialized deterministically (v0 = sqrt(deg), others deterministic orthogonal cosines).
	mCols := min(dim+1, n)
	Q := make([][]float64, mCols) // Q[col][row]
	for col := 0; col < mCols; col++ {
		v := make([]float64, n)
		if col == 0 {
			for i := 0; i < n; i++ {
				v[i] = math.Sqrt(deg[i])
			}
		} else {
			// Deterministic orthogonal basis using item index + hash phase
			for i := 0; i < n; i++ {
				phase := float64((i+1)*(col*7+3)) * 0.61803398875
				v[i] = math.Sin(phase*2*math.Pi) + 0.35*math.Cos(float64(i*col+col)*1.31)
			}
		}
		Q[col] = v
	}
	orthonormalize(Q)

	Z := make([][]float64, mCols)
	for col := range Z {
		Z[col] = make([]float64, n)
	}

	iters := 22
	if n > 250 {
		iters = 16
	}
	for iter := 0; iter < iters; iter++ {
		for col := 0; col < mCols; col++ {
			src := Q[col]
			dst := Z[col]
			for i := 0; i < n; i++ {
				acc := 0.0
				di := invSqrtDeg[i]
				for _, e := range adj[i] {
					acc += e.w * invSqrtDeg[e.j] * src[e.j]
				}
				dst[i] = 0.5*src[i] + 0.5*di*acc
			}
		}
		Q, Z = Z, Q
		orthonormalize(Q)
	}

	// Skip trivial leading eigenvector Q[0] (proportional to sqrt(deg)) when mCols > 1.
	startCol := 1
	if mCols == 1 {
		startCol = 0
	}
	outDim := mCols - startCol
	coords := make([][]float64, n)
	for i := 0; i < n; i++ {
		row := make([]float64, outDim)
		normSq := 0.0
		for d := 0; d < outDim; d++ {
			val := Q[startCol+d][i]
			if math.IsNaN(val) || math.IsInf(val, 0) {
				val = 0
			}
			row[d] = val
			normSq += val * val
		}
		// Row-normalize (Ng-Jordan-Weiss) for spherical clustering
		if normSq > 1e-12 {
			inv := 1.0 / math.Sqrt(normSq)
			for d := range row {
				row[d] *= inv
			}
		}
		coords[i] = row
	}
	return coords
}

// orthonormalize performs Modified Gram-Schmidt in place on column vectors Q[col][row].
func orthonormalize(Q [][]float64) {
	if len(Q) == 0 {
		return
	}
	n := len(Q[0])
	for c := 0; c < len(Q); c++ {
		v := Q[c]
		for prev := 0; prev < c; prev++ {
			u := Q[prev]
			dot := 0.0
			for i := 0; i < n; i++ {
				dot += v[i] * u[i]
			}
			for i := 0; i < n; i++ {
				v[i] -= dot * u[i]
			}
		}
		normSq := 0.0
		for i := 0; i < n; i++ {
			normSq += v[i] * v[i]
		}
		if normSq > 1e-15 {
			inv := 1.0 / math.Sqrt(normSq)
			for i := 0; i < n; i++ {
				v[i] *= inv
			}
		} else {
			// Deterministic fallback orthogonal vector if rank-deficient
			for i := 0; i < n; i++ {
				v[i] = 0
			}
			v[c%n] = 1.0
		}
	}
}

func sqDist(a, b []float64) float64 {
	sum := 0.0
	for i := range a {
		d := a[i] - b[i]
		sum += d * d
	}
	return sum
}

// deterministicKMeans runs density-weighted farthest-first k-means++ initialization
// followed by Lloyd's algorithm. 100% deterministic (zero RNG).
func deterministicKMeans(c *corpus, g *simGraph, coords [][]float64, k int) []int {
	n := len(coords)
	dim := len(coords[0])

	// Local density per item = average similarity to top-5 neighbors (prevents picking outliers as seeds).
	density := make([]float64, n)
	for i := 0; i < n; i++ {
		nbrs := g.knn[i]
		m := min(5, len(nbrs))
		sum := 0.0
		for j := 0; j < m; j++ {
			sum += nbrs[j].score
		}
		if m > 0 {
			density[i] = 0.25 + sum/float64(m)
		} else {
			density[i] = 0.25
		}
	}

	seeds := make([]int, 0, k)
	used := make([]bool, n)

	// First seed: highest density exemplar (tie-broken by item ID).
	first := 0
	for i := 1; i < n; i++ {
		if density[i] > density[first] || (density[i] == density[first] && c.docs[i].item.ID < c.docs[first].item.ID) {
			first = i
		}
	}
	seeds = append(seeds, first)
	used[first] = true

	minDistSq := make([]float64, n)
	for i := 0; i < n; i++ {
		minDistSq[i] = sqDist(coords[i], coords[first])
	}

	// Remaining seeds: deterministic density-weighted farthest-first selection.
	for len(seeds) < k {
		bestIdx := -1
		bestScore := -1.0
		for i := 0; i < n; i++ {
			if used[i] {
				continue
			}
			score := minDistSq[i] * density[i]
			if bestIdx == -1 || score > bestScore || (score == bestScore && c.docs[i].item.ID < c.docs[bestIdx].item.ID) {
				bestIdx = i
				bestScore = score
			}
		}
		if bestIdx == -1 {
			break
		}
		seeds = append(seeds, bestIdx)
		used[bestIdx] = true
		for i := 0; i < n; i++ {
			if d := sqDist(coords[i], coords[bestIdx]); d < minDistSq[i] {
				minDistSq[i] = d
			}
		}
	}

	centroids := make([][]float64, len(seeds))
	for ci, s := range seeds {
		centroids[ci] = make([]float64, dim)
		copy(centroids[ci], coords[s])
	}

	assign := make([]int, n)
	counts := make([]int, len(centroids))
	for iter := 0; iter < 25; iter++ {
		changed := false
		for i := 0; i < n; i++ {
			bestC := 0
			bestD := sqDist(coords[i], centroids[0])
			for ci := 1; ci < len(centroids); ci++ {
				if d := sqDist(coords[i], centroids[ci]); d < bestD {
					bestD = d
					bestC = ci
				}
			}
			if assign[i] != bestC {
				assign[i] = bestC
				changed = true
			}
		}
		if !changed && iter > 0 {
			break
		}
		for ci := range centroids {
			counts[ci] = 0
			for d := 0; d < dim; d++ {
				centroids[ci][d] = 0
			}
		}
		for i, ci := range assign {
			counts[ci]++
			for d := 0; d < dim; d++ {
				centroids[ci][d] += coords[i][d]
			}
		}
		for ci := range centroids {
			if counts[ci] > 0 {
				inv := 1.0 / float64(counts[ci])
				for d := 0; d < dim; d++ {
					centroids[ci][d] *= inv
				}
			}
		}
	}
	return assign
}

// refineByAffinity refines cluster assignments directly against the full multi-modal
// similarity matrix S, with a gentle size-balance penalty so clusters remain crisp
// and well-proportioned (avoiding one giant cluster absorbing everything).
func refineByAffinity(c *corpus, g *simGraph, assign []int, k int, mode Mode) []int {
	n := len(assign)
	if k <= 1 || n <= k {
		return assign
	}
	out := make([]int, n)
	copy(out, assign)

	targetSize := float64(n) / float64(k)
	maxDesired := math.Max(targetSize*2.1, targetSize+4.0)

	counts := make([]int, k)
	for _, cl := range out {
		if cl >= 0 && cl < k {
			counts[cl]++
		}
	}

	// Precompute sumSim[i][cl] = sum_{j in cl} S(i, j)
	sumSim := make([]float64, n*k)
	for i := 0; i < n; i++ {
		rowOff := i * n
		sOff := i * k
		for j := 0; j < n; j++ {
			sumSim[sOff+out[j]] += g.mat[rowOff+j]
		}
	}

	for pass := 0; pass < 12; pass++ {
		moves := 0
		for i := 0; i < n; i++ {
			cur := out[i]
			if counts[cur] <= 1 {
				continue // keep cluster alive during refinement
			}
			bestCl := cur
			bestScore := math.Inf(-1)
			sOff := i * k
			for cl := 0; cl < k; cl++ {
				cnt := counts[cl]
				if cl == cur {
					cnt--
				}
				if cnt <= 0 {
					continue
				}
				simSum := sumSim[sOff+cl]
				if cl == cur {
					simSum -= 1.0 // exclude self-similarity S(i,i)=1
				}
				avg := simSum / float64(cnt)
				// Gentle soft penalty if cluster is already much larger than average.
				if float64(cnt) > maxDesired {
					excess := (float64(cnt) - maxDesired) / maxDesired
					avg *= 1.0 / (1.0 + 0.18*excess)
				}
				// In color mode, keep visual vs non-visual strictly separated.
				if mode == ModeColor && c.colorCapable {
					// Already encoded via very low 0.02 cross-similarity in simGraph.
				}
				if avg > bestScore+1e-9 {
					bestScore = avg
					bestCl = cl
				}
			}
			if bestCl != cur {
				out[i] = bestCl
				counts[cur]--
				counts[bestCl]++
				rowOff := i * n
				for u := 0; u < n; u++ {
					s := g.mat[rowOff+u]
					sumSim[u*k+cur] -= s
					sumSim[u*k+bestCl] += s
				}
				moves++
			}
		}
		if moves == 0 {
			break
		}
	}
	return out
}

func compactAndCleanClusters(c *corpus, g *simGraph, assign []int, k int, allowMergeSingletons bool) ([]int, int) {
	n := len(assign)
	counts := make([]int, k)
	for _, cl := range assign {
		counts[cl]++
	}

	// Merge 1-item noise clusters on larger slices if they have real affinity to another cluster.
	if allowMergeSingletons && n >= 18 {
		for cl := 0; cl < k; cl++ {
			if counts[cl] != 1 {
				continue
			}
			itemIdx := -1
			for i, a := range assign {
				if a == cl {
					itemIdx = i
					break
				}
			}
			if itemIdx < 0 {
				continue
			}
			bestTarget := -1
			bestSim := 0.0
			for other := 0; other < k; other++ {
				if other == cl || counts[other] == 0 {
					continue
				}
				sum := 0.0
				for j, a := range assign {
					if a == other {
						sum += g.at(itemIdx, j)
					}
				}
				avg := sum / float64(counts[other])
				if avg > bestSim {
					bestSim = avg
					bestTarget = other
				}
			}
			if bestTarget >= 0 && bestSim >= 0.08 {
				assign[itemIdx] = bestTarget
				counts[cl] = 0
				counts[bestTarget]++
			}
		}
	}

	// Compact cluster IDs to 0..newK-1.
	remap := make([]int, k)
	newK := 0
	for cl := 0; cl < k; cl++ {
		if counts[cl] > 0 {
			remap[cl] = newK
			newK++
		} else {
			remap[cl] = -1
		}
	}
	for i := range assign {
		assign[i] = remap[assign[i]]
	}
	return assign, newK
}
