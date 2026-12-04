package main

import (
	"image"
	"image/color"
	"math"
)

// Graph is one memory access heatmap with its axes, labels and colorbar.
type Graph struct {
	Grid     *Grid
	Colormap Colormap
	Theme    Theme

	Title, XLabel, YLabel, CLabel string
	BySnapshot                    bool // x axis counts snapshots, not instructions
	PageShift                     uint // log2 of the page size, for address labels
}

// Sizes in pixels.
const (
	titleSize = 16.0 // font size
	labelSize = 13.0 // font size
	pad       = 12   // image border
	gap       = 6    // between text and what it labels
	tickLen   = 5
	barWidth  = 18
	barGap    = 28 // between heatmap and colorbar

	// bitmapScale is the resolution of the embedded bitmaps relative to
	// their size in the SVG, so they stay sharp on HiDPI screens and zoom.
	bitmapScale = 4
)

// Tick is an axis label at Pos in [0, 1] along the axis.
type Tick struct {
	Pos   float64
	Label string
}

// Align is the horizontal anchor of a text label.
type Align int

const (
	AlignStart Align = iota
	AlignMiddle
	AlignEnd
)

type graphLayout struct {
	plot, bar     image.Rectangle // heatmap and colorbar
	titleH, lineH int             // text heights
}

// layout places the heatmap and colorbar. It depends on the address range
// (width of the y labels) but not on the grid resolution, so renderImage can
// use it to size the grid before building the final one.
func (g *Graph) layout(cv *svgCanvas, width, height int) graphLayout {
	_, titleH := cv.Measure(g.Title, titleSize)
	_, lineH := cv.Measure("0x", labelSize)
	textW := func(s string) int { w, _ := cv.Measure(s, labelSize); return w }

	yLabelW := 0
	for _, t := range g.yTicks() {
		yLabelW = max(yLabelW, textW(t.Label))
	}
	cLabelW := textW("888.88k") // room for typical counts
	for _, t := range g.cTicks() {
		cLabelW = max(cLabelW, textW(t.Label))
	}

	top := pad + titleH + gap + lineH + gap // title, colorbar caption
	bottom := height - (pad + lineH + gap + lineH + gap + tickLen)
	left := pad + lineH + 2*gap + yLabelW + gap + tickLen
	barRight := width - (pad + cLabelW + gap + tickLen)
	barLeft := barRight - barWidth
	right := barLeft - barGap

	right = max(right, left+50)
	bottom = max(bottom, top+50)
	return graphLayout{
		plot:   image.Rect(left, top, right, bottom),
		bar:    image.Rect(barLeft, top, barRight, bottom),
		titleH: titleH,
		lineH:  lineH,
	}
}

func drawGraph(cv *svgCanvas, g *Graph, width, height int) {
	th := g.Theme
	l := g.layout(cv, width, height)
	p, bar, lh := l.plot, l.bar, l.lineH

	cv.FillRect(image.Rect(0, 0, width, height), th.Page)
	cv.Bitmap(p, g.heatmap(p.Dx()*bitmapScale, p.Dy()*bitmapScale))
	cv.Bitmap(bar, colorbarImage(bar.Dx()*bitmapScale, bar.Dy()*bitmapScale))
	cv.StrokeRect(p.Inset(-1), th.Axis)
	cv.StrokeRect(bar.Inset(-1), th.Axis)

	// at converts a tick position to a pixel offset along an axis of n pixels.
	at := func(pos float64, n int) int { return int(math.Round(pos * float64(n-1))) }

	for _, t := range g.xTicks() {
		x := p.Min.X + at(t.Pos, p.Dx())
		cv.Line(x, p.Max.Y, x, p.Max.Y+tickLen, th.Axis)
		cv.Text(x, p.Max.Y+tickLen+gap+lh/2, t.Label, labelSize, AlignMiddle, th.Text)
	}
	for _, t := range g.yTicks() {
		y := p.Max.Y - 1 - at(t.Pos, p.Dy())
		cv.Line(p.Min.X-tickLen, y, p.Min.X, y, th.Axis)
		cv.Text(p.Min.X-tickLen-gap, y, t.Label, labelSize, AlignEnd, th.Text)
	}
	for _, t := range g.cTicks() {
		y := bar.Max.Y - 1 - at(t.Pos, bar.Dy())
		cv.Line(bar.Max.X, y, bar.Max.X+tickLen, y, th.Axis)
		cv.Text(bar.Max.X+tickLen+gap, y, t.Label, labelSize, AlignStart, th.Text)
	}

	cv.Text(width/2, pad+l.titleH/2, g.Title, titleSize, AlignMiddle, th.Text)
	cv.Text(width-pad, p.Min.Y-gap-lh/2, g.CLabel, labelSize, AlignEnd, th.Text)
	cv.Text((p.Min.X+p.Max.X)/2, height-pad-lh/2, g.XLabel, labelSize, AlignMiddle, th.Text)
	cv.VerticalText(pad+lh/2, (p.Min.Y+p.Max.Y)/2, g.YLabel, labelSize, th.Text)
}

// heatmap renders the grid at w x h pixels, lowest address at the bottom.
// Each pixel takes the color of the cell under it (nearest neighbour), so
// cell edges stay sharp even in viewers that smooth scaled images.
func (g *Graph) heatmap(w, h int) *image.RGBA {
	gr := g.Grid
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	colors := make([]color.RGBA, gr.Cols) // colors of the current row
	prev := -1
	for y := range h {
		if row := mulDiv(uint64(h-1-y), uint64(gr.Rows), uint64(h)); row != prev {
			for col, v := range gr.Cells[row] {
				colors[col] = g.Colormap.Color(float64(v))
			}
			prev = row
		}
		for x := range w {
			img.SetRGBA(x, y, colors[mulDiv(uint64(x), uint64(gr.Cols), uint64(w))])
		}
	}
	return img
}

// colorbarImage renders the color ramp at w x h pixels, highest value at the top.
func colorbarImage(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		c := rampColor(1 - float64(y)/float64(max(h-1, 1)))
		for x := range w {
			img.SetRGBA(x, y, c)
		}
	}
	return img
}

// xTicks labels time at round numbers (1/2/5 x 10^k).
func (g *Graph) xTicks() []Tick {
	end := g.Grid.TimeEnd
	step := niceStep(end, 8)
	if g.BySnapshot {
		step = math.Max(1, math.Round(step))
	}
	var ticks []Tick
	for v := 0.0; v <= end+step*1e-9; v += step {
		ticks = append(ticks, Tick{v / end, siFormat(v)})
	}
	return ticks
}

// yTicks labels addresses at power-of-two steps, at most about 10 of them.
func (g *Graph) yTicks() []Tick {
	lo := g.Grid.PageLo << g.PageShift
	hi := g.Grid.PageHi << g.PageShift
	span := hi - lo
	step := uint64(1) << g.PageShift
	for span/step > 10 {
		step <<= 1
	}
	digits := hexDigits(hi)
	var ticks []Tick
	for v := (lo + step - 1) / step * step; v <= hi; v += step {
		ticks = append(ticks, Tick{float64(v-lo) / float64(span), hexAddress(v, digits)})
		if v+step < v {
			break // overflow at the top of the address space
		}
	}
	return ticks
}

// cTicks labels the colorbar at powers of ten (log) or round numbers
// (linear), plus the maximum.
func (g *Graph) cTicks() []Tick {
	cm := g.Colormap
	if cm.Max <= 0 {
		return nil
	}
	var ticks []Tick
	add := func(v float64) { ticks = append(ticks, Tick{cm.Fraction(v), siFormat(v)}) }
	if cm.Log {
		for v := math.Pow(10, math.Ceil(math.Log10(cm.Min)-1e-9)); v <= cm.Max*(1+1e-9); v *= 10 {
			add(v)
		}
	} else {
		add(cm.Min)
		step := niceStep(cm.Max-cm.Min, 6)
		for v := math.Ceil(cm.Min/step+1e-9) * step; v <= cm.Max; v += step {
			add(v)
		}
	}
	if len(ticks) == 0 || 1-ticks[len(ticks)-1].Pos > 0.06 { // skip if it would overlap
		add(cm.Max)
	}
	return ticks
}
