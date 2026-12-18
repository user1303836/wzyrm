package semantic

import (
	"math"
	"strconv"
	"strings"
)

type labColor struct {
	l, a, b float64
}

var linearRGBTable = func() [256]float64 {
	var values [256]float64
	for i := range values {
		v := float64(i) / 255.0
		if v <= 0.04045 {
			values[i] = v / 12.92
		} else {
			values[i] = math.Pow((v+0.055)/1.055, 2.4)
		}
	}
	return values
}()

func rgbToLab(r8, g8, b8 uint8) labColor {
	r := linearRGBTable[r8]
	g := linearRGBTable[g8]
	b := linearRGBTable[b8]
	f := func(t float64) float64 {
		if t > 216.0/24389.0 {
			return math.Cbrt(t)
		}
		return t*841.0/108.0 + 4.0/29.0
	}
	x := f((0.4124564*r + 0.3575761*g + 0.1804375*b) / 0.95047)
	y := f(0.2126729*r + 0.7151522*g + 0.0721750*b)
	z := f((0.0193339*r + 0.1191920*g + 0.9503041*b) / 1.08883)
	return labColor{
		l: 116.0*y - 16.0,
		a: 500.0 * (x - y),
		b: 200.0 * (y - z),
	}
}

func parseHexColor(raw string) (labColor, uint8, uint8, uint8, bool) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "#")
	if len(s) == 3 {
		s = string([]byte{s[0], s[0], s[1], s[1], s[2], s[2]})
	}
	if len(s) != 6 {
		return labColor{}, 0, 0, 0, false
	}
	n, err := strconv.ParseUint(s, 16, 24)
	if err != nil {
		return labColor{}, 0, 0, 0, false
	}
	r := uint8((n >> 16) & 0xff)
	g := uint8((n >> 8) & 0xff)
	b := uint8(n & 0xff)
	return rgbToLab(r, g, b), r, g, b, true
}

func (c labColor) distance(other labColor) float64 {
	dl := c.l - other.l
	da := c.a - other.a
	db := c.b - other.b
	return math.Sqrt(dl*dl + da*da + db*db)
}

func (c labColor) chroma() float64 {
	return math.Hypot(c.a, c.b)
}

func (c labColor) hueDeg() float64 {
	h := math.Atan2(c.b, c.a) * (180.0 / math.Pi)
	if h < 0 {
		h += 360.0
	}
	return h
}

type colorFamilyDef struct {
	key     string
	label   string
	samples []labColor
}

func hexLab(hex uint32) labColor {
	return rgbToLab(uint8((hex>>16)&0xff), uint8((hex>>8)&0xff), uint8(hex&0xff))
}

var colorFamilies = []colorFamilyDef{
	{key: "crimson", label: "Crimson & Red", samples: []labColor{hexLab(0xdc2626), hexLab(0xb91c1c), hexLab(0xef4444), hexLab(0x991b1b)}},
	{key: "amber", label: "Amber & Orange", samples: []labColor{hexLab(0xf97316), hexLab(0xea580c), hexLab(0xfb923c), hexLab(0xd97706)}},
	{key: "gold", label: "Gold & Yellow", samples: []labColor{hexLab(0xeab308), hexLab(0xfacc15), hexLab(0xfde047), hexLab(0xca8a04)}},
	{key: "emerald", label: "Emerald & Green", samples: []labColor{hexLab(0x16a34a), hexLab(0x22c55e), hexLab(0x15803d), hexLab(0x4d7c0f)}},
	{key: "teal", label: "Teal & Cyan", samples: []labColor{hexLab(0x0d9488), hexLab(0x14b8a6), hexLab(0x06b6d4), hexLab(0x0e7490)}},
	{key: "cobalt", label: "Cobalt & Blue", samples: []labColor{hexLab(0x2563eb), hexLab(0x1d4ed8), hexLab(0x3b82f6), hexLab(0x0284c7), hexLab(0x1e3a8a)}},
	{key: "violet", label: "Indigo & Violet", samples: []labColor{hexLab(0x7c3aed), hexLab(0x6366f1), hexLab(0x9333ea), hexLab(0x4f46e5)}},
	{key: "rose", label: "Rose & Magenta", samples: []labColor{hexLab(0xec4899), hexLab(0xdb2777), hexLab(0xf43f5e), hexLab(0xf472b6)}},
	{key: "earth", label: "Earth & Ochre", samples: []labColor{hexLab(0x92400e), hexLab(0x78350f), hexLab(0xa16207), hexLab(0x8b5a2b), hexLab(0xb08968)}},
	{key: "noir", label: "Charcoal & Noir", samples: []labColor{hexLab(0x09090b), hexLab(0x18181b), hexLab(0x27272a)}},
	{key: "chalk", label: "Paper & Light", samples: []labColor{hexLab(0xffffff), hexLab(0xf4f4f5), hexLab(0xe4e4e7), hexLab(0xfef9ee)}},
	{key: "slate", label: "Cool Slate", samples: []labColor{hexLab(0x52525b), hexLab(0x71717a), hexLab(0xa1a1aa), hexLab(0x64748b)}},
}

func classifyColorFamily(c labColor) int {
	bestIdx := 11
	bestDist := math.Inf(1)
	for i, fam := range colorFamilies {
		for _, s := range fam.samples {
			if d := c.distance(s); d < bestDist {
				bestDist = d
				bestIdx = i
			}
		}
	}
	return bestIdx
}

func colorToneBucket(c labColor) string {
	switch {
	case c.l < 30:
		return "dark"
	case c.l > 74:
		return "bright"
	default:
		return "mid"
	}
}

func colorSatBucket(c labColor) string {
	ch := c.chroma()
	switch {
	case ch < 12:
		return "mono"
	case ch > 44:
		return "vivid"
	default:
		return "muted"
	}
}

// paletteDistance computes weighted asymmetric Lab distance from palette a to b.
func paletteDistance(a, b []labColor) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 100.0
	}
	limit := min(len(a), 4)
	sum, weight := 0.0, 0.0
	for i := 0; i < limit; i++ {
		nearest := math.Inf(1)
		for _, other := range b {
			if d := a[i].distance(other); d < nearest {
				nearest = d
			}
		}
		w := 1.0 / float64(i+1)
		sum += nearest * w
		weight += w
	}
	return sum / weight
}

func symmetricPaletteSimilarity(a, b []labColor) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	dist := 0.5 * (paletteDistance(a, b) + paletteDistance(b, a))
	return math.Exp(-dist / 30.0)
}

// colorTo2D projects a CIELAB color onto a perceptual 2D plane for color-mode maps:
// chromatic colors distribute smoothly around their Lab (a*, b*) chromaticity wheel,
// while low-chroma grays/blacks/whites separate cleanly along lightness.
func colorTo2D(c labColor) (float64, float64) {
	ch := c.chroma()
	if ch < 8.0 {
		// Place achromatic items along a calm bottom/neutral axis ordered by lightness.
		return (c.l-50.0)*0.015, -1.25 - (100.0-c.l)*0.004
	}
	scale := math.Log1p(ch/20.0) / 1.8
	ang := math.Atan2(c.b, c.a)
	return math.Cos(ang) * scale, math.Sin(ang) * scale + (c.l-50.0)*0.005
}

func colorClusterLabel(mean labColor, hist [12]float64, hasVisual bool) (string, string) {
	if !hasVisual {
		return "Notes & Text", "Text notes and items without extracted image palettes."
	}
	topIdx, secondIdx := -1, -1
	topVal, secondVal := 0.0, 0.0
	for i, v := range hist {
		if v > topVal {
			secondVal, secondIdx = topVal, topIdx
			topVal, topIdx = v, i
		} else if v > secondVal {
			secondVal, secondIdx = v, i
		}
	}
	if topIdx < 0 || topVal <= 0 {
		topIdx = classifyColorFamily(mean)
	}
	primary := colorFamilies[topIdx]
	tone := colorToneBucket(mean)
	sat := colorSatBucket(mean)

	title := primary.label
	// Refine single-word or mood qualifier when distinct.
	if secondIdx >= 0 && secondVal > topVal*0.58 && secondIdx != topIdx {
		pWord := strings.Split(primary.label, " ")[0]
		sWord := strings.Split(colorFamilies[secondIdx].label, " ")[0]
		if pWord != sWord {
			title = pWord + " & " + sWord
		}
	}

	var mood string
	switch {
	case tone == "dark" && sat == "mono":
		mood = "deep low-key monochrome tones"
	case tone == "bright" && sat == "mono":
		mood = "bright minimal neutral tones"
	case tone == "dark":
		mood = "deep shadow-rich palettes"
	case tone == "bright":
		mood = "high-key luminous palettes"
	case sat == "vivid":
		mood = "high-saturation chromatic palettes"
	case sat == "mono":
		mood = "balanced neutral monochrome palettes"
	default:
		mood = "soft muted tonal palettes"
	}
	summary := "Visual cluster anchored by " + strings.ToLower(primary.label) + " with " + mood + "."
	return title, summary
}
