package semantic

import (
	"math"
	"math/bits"
)

type neighborEntry struct {
	idx   int
	score float64
}

type simGraph struct {
	n   int
	mat []float64 // flat n x n symmetric, values in [0, 1]
	knn [][]neighborEntry
}

func (g *simGraph) at(i, j int) float64 {
	return g.mat[i*g.n+j]
}

func dotSparse(a, b []termWeight) float64 {
	var sum float64
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		if a[i].id == b[j].id {
			sum += a[i].w * b[j].w
			i++
			j++
		} else if a[i].id < b[j].id {
			i++
		} else {
			j++
		}
	}
	return sum
}

func visualPairSim(a, b *itemDoc) float64 {
	var sColor float64
	hasColor := len(a.palette) > 0 && len(b.palette) > 0
	if hasColor {
		sColor = symmetricPaletteSimilarity(a.palette, b.palette)
		// Also include mean-Lab proximity for smooth tonal gradients.
		meanSim := math.Exp(-a.meanLab.distance(b.meanLab) / 36.0)
		sColor = 0.72*sColor + 0.28*meanSim
	}
	var sHash float64
	hasHash := a.hasDHash && b.hasDHash
	if hasHash {
		hamming := bits.OnesCount64(a.dhash ^ b.dhash)
		if hamming < 26 {
			sHash = 1.0 - float64(hamming)/26.0
		}
	}
	switch {
	case hasColor && hasHash:
		return 0.65*sColor + 0.35*sHash
	case hasColor:
		return sColor
	case hasHash:
		return sHash
	default:
		return 0
	}
}

func buildSimGraph(c *corpus, mode Mode) *simGraph {
	n := len(c.docs)
	g := &simGraph{
		n:   n,
		mat: make([]float64, n*n),
		knn: make([][]neighborEntry, n),
	}
	if n == 0 {
		return g
	}
	for i := 0; i < n; i++ {
		g.mat[i*n+i] = 1.0
	}

	for i := 0; i < n; i++ {
		da := &c.docs[i]
		for j := i + 1; j < n; j++ {
			db := &c.docs[j]
			var sim float64

			if mode == ModeColor {
				switch {
				case da.hasVisual && db.hasVisual:
					sim = visualPairSim(da, db)
					// Very gentle tie-break if identical palettes.
					if sText := dotSparse(da.vec, db.vec); sText > 0 {
						sim = 0.92*sim + 0.08*sText
					}
				case !da.hasVisual && !db.hasVisual:
					sText := dotSparse(da.vec, db.vec)
					sim = 0.30 + 0.55*sText
				default:
					sim = 0.02
				}
			} else {
				sText := dotSparse(da.vec, db.vec)
				sim = sText

				if da.hasVisual && db.hasVisual {
					sVis := visualPairSim(da, db)
					avgRich := 0.5 * (da.textRichness + db.textRichness)
					visW := 0.72 - 0.34*avgRich
					sim = (1.0-visW)*sText + visW*sVis
				} else if da.audio.hasAudio && db.audio.hasAudio {
					sAud := audioSimilarity(da.audio, db.audio)
					avgRich := 0.5 * (da.textRichness + db.textRichness)
					audW := 0.64 - 0.30*avgRich
					sim = (1.0-audW)*sText + audW*sAud
				}

				// Tiny structural/temporal tie-breaker only for very sparse pairs.
				if sim < 0.12 {
					bonus := 0.0
					if da.cellKind == db.cellKind {
						bonus += 0.025
					}
					if da.item.ChannelSlug != "" && da.item.ChannelSlug == db.item.ChannelSlug {
						bonus += 0.012
					}
					dtDays := math.Abs(da.item.CreatedAt.Sub(db.item.CreatedAt).Hours()) / 24.0
					if !math.IsNaN(dtDays) && !math.IsInf(dtDays, 0) {
						bonus += 0.012 * math.Exp(-dtDays/14.0)
					}
					sim += bonus * (1.0 - sim/0.12)
				}
			}

			if math.IsNaN(sim) || sim < 0 {
				sim = 0
			} else if sim > 1 {
				sim = 1
			}
			g.mat[i*n+j] = sim
			g.mat[j*n+i] = sim
		}
	}

	// Build deterministic top-K neighbor lists (up to 32 neighbors) using bounded
	// sorted insertion — O(n * kMax) instead of O(n^2 log n) full sort!
	kMax := min(32, max(0, n-1))
	for i := 0; i < n; i++ {
		if kMax == 0 {
			continue
		}
		top := make([]neighborEntry, 0, kMax)
		rowOff := i * n
		for j := 0; j < n; j++ {
			if i == j {
				continue
			}
			sc := g.mat[rowOff+j]
			if len(top) == kMax {
				last := top[kMax-1]
				if sc < last.score || (sc == last.score && j > last.idx) {
					continue
				}
			}
			// Insert in descending score, ascending doc index (docs are already sorted by item.ID).
			pos := len(top)
			if pos < kMax {
				top = append(top, neighborEntry{})
			} else {
				pos = kMax - 1
			}
			for pos > 0 {
				prev := top[pos-1]
				if sc > prev.score || (sc == prev.score && j < prev.idx) {
					top[pos] = prev
					pos--
				} else {
					break
				}
			}
			top[pos] = neighborEntry{idx: j, score: sc}
		}
		g.knn[i] = top
	}

	return g
}
