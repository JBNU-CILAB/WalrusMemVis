package main

import (
	"fmt"
	"image/color"
	"math"
	"math/bits"
)

// ---------------------------------------------------------------- units

// siFormat formats v with a k/M/G/T suffix, e.g. 1.25G.
func siFormat(v float64) string {
	abs := math.Abs(v)
	switch {
	case abs >= 1e12:
		return trimFloat(v/1e12) + "T"
	case abs >= 1e9:
		return trimFloat(v/1e9) + "G"
	case abs >= 1e6:
		return trimFloat(v/1e6) + "M"
	case abs >= 1e3:
		return trimFloat(v/1e3) + "k"
	default:
		return trimFloat(v)
	}
}

// trimFloat formats v with at most two decimals and no trailing zeros.
func trimFloat(v float64) string {
	if v != 0 && math.Abs(v) < 0.01 {
		return fmt.Sprintf("%.1g", v) // e.g. 0.001, 5e-05
	}
	s := fmt.Sprintf("%.2f", v)
	for s[len(s)-1] == '0' {
		s = s[:len(s)-1]
	}
	if s[len(s)-1] == '.' {
		s = s[:len(s)-1]
	}
	return s
}

// hexAddress formats a byte address as 0x... zero padded to digits.
func hexAddress(v uint64, digits int) string {
	return fmt.Sprintf("0x%0*X", digits, v)
}

// hexDigits returns the number of hex digits needed for v (at least 4).
func hexDigits(v uint64) int {
	return max(4, (bits.Len64(v)+3)/4)
}

// mulDiv returns a*b/c without overflowing the intermediate product.
// Integer math keeps bin indices exact (float division can put item i into bin i-1).
func mulDiv(a, b, c uint64) int {
	hi, lo := bits.Mul64(a, b)
	q, _ := bits.Div64(hi, lo, c)
	return int(q)
}

// niceStep returns a 1/2/5 x 10^k step giving roughly `want` intervals over span.
func niceStep(span float64, want int) float64 {
	raw := span / float64(want)
	mag := math.Pow(10, math.Floor(math.Log10(raw)))
	for _, m := range []float64{1, 2, 5, 10} {
		if m*mag >= raw {
			return m * mag
		}
	}
	return 10 * mag
}

// ---------------------------------------------------------------- colors

// Theme holds the non-data colors of the image.
type Theme struct {
	Page, Text, Axis, Empty color.RGBA
}

var themes = map[string]Theme{
	"dark":  {Page: rgb(0x1b1b1f), Text: rgb(0xe6e6e6), Axis: rgb(0x9a9aa2), Empty: rgb(0x000000)},
	"light": {Page: rgb(0xffffff), Text: rgb(0x202020), Axis: rgb(0x606060), Empty: rgb(0xf2f2f2)},
}

func rgb(v uint32) color.RGBA {
	return color.RGBA{uint8(v >> 16), uint8(v >> 8), uint8(v), 255}
}

func cssColor(c color.RGBA) string { return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B) }

// hueEnd is the hue (degrees) used for the highest frequency: violet.
const hueEnd = 280.0

// rampColor converts a fraction in [0, 1] to a fully saturated hue from red (0) to violet (1).
func rampColor(t float64) color.RGBA {
	t = math.Min(math.Max(t, 0), 1)
	return hsv(t*hueEnd, 1, 1)
}

// hsv converts hue (degrees), saturation and value in [0, 1] to RGB.
func hsv(h, s, v float64) color.RGBA {
	c := v * s
	hp := math.Mod(h/60, 6)
	x := c * (1 - math.Abs(math.Mod(hp, 2)-1))
	var r, g, b float64
	switch {
	case hp < 1:
		r, g = c, x
	case hp < 2:
		r, g = x, c
	case hp < 3:
		g, b = c, x
	case hp < 4:
		g, b = x, c
	case hp < 5:
		r, b = x, c
	default:
		r, b = c, x
	}
	m := v - c
	return color.RGBA{uint8(math.Round((r + m) * 255)), uint8(math.Round((g + m) * 255)), uint8(math.Round((b + m) * 255)), 255}
}

// Colormap maps an access count to a color on the red -> violet ramp.
type Colormap struct {
	Min, Max   float64 // value range mapped to red .. violet (Min > 0)
	Log        bool
	Background color.RGBA // color for zero
}

func newColormap(g *Grid, log bool, bg color.RGBA) Colormap {
	// Integer data starts the ramp at 1; spread cold segments can go lower.
	lo := math.Min(1, g.Min)
	if lo <= 0 {
		lo = 1
	}
	return Colormap{Min: lo, Max: math.Max(g.Max, lo), Log: log, Background: bg}
}

// Fraction returns the position of v on the ramp in [0, 1].
func (m Colormap) Fraction(v float64) float64 {
	if m.Max <= m.Min {
		return 1
	}
	var t float64
	if m.Log {
		t = math.Log(v/m.Min) / math.Log(m.Max/m.Min)
	} else {
		t = (v - m.Min) / (m.Max - m.Min)
	}
	return math.Min(math.Max(t, 0), 1)
}

// Color returns the background color for 0, otherwise red (rare) to violet (frequent).
func (m Colormap) Color(v float64) color.RGBA {
	if v <= 0 {
		return m.Background
	}
	return rampColor(m.Fraction(v))
}
