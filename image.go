package main

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"html"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
)

type ImageOptions struct {
	Path                  string // output .svg file
	Width, Height         int
	Font                  string // CSS font-family, rendered by the SVG viewer
	Theme                 Theme
	Log                   bool // logarithmic color scale
	Title, XLabel, CLabel string
	FixedCols, FixedRows  bool // use opts.MaxCols/MaxRows as given instead of the plot size
}

// renderImage builds the grid, draws the graph and writes the SVG file.
// It returns the grid that was drawn.
func renderImage(p *Profile, opts GridOptions, o ImageOptions) (*Grid, error) {
	newGraph := func(g *Grid) *Graph {
		return &Graph{
			Grid: g, Colormap: newColormap(g, o.Log, o.Theme.Empty), Theme: o.Theme,
			Title: o.Title, XLabel: o.XLabel, YLabel: "address", CLabel: o.CLabel,
			BySnapshot: opts.BySnapshot, PageShift: p.PageShift,
		}
	}
	cv := &svgCanvas{}

	// Use one bin per plot pixel by default. The plot size depends on the
	// address labels, which are only known once the grid exists, so build
	// at image size first and rebuild if the plot turned out smaller.
	if !o.FixedCols {
		opts.MaxCols = o.Width
	}
	if !o.FixedRows {
		opts.MaxRows = o.Height
	}
	g := BuildGrid(p, opts)
	plot := newGraph(g).layout(cv, o.Width, o.Height).plot
	refit := false
	if !o.FixedCols && g.Cols > plot.Dx() {
		opts.MaxCols, refit = plot.Dx(), true
	}
	if !o.FixedRows && g.Rows > plot.Dy() {
		opts.MaxRows, refit = plot.Dy(), true
	}
	if refit {
		g = BuildGrid(p, opts)
	}

	drawGraph(cv, newGraph(g), o.Width, o.Height)
	return g, os.WriteFile(o.Path, cv.svg(o.Width, o.Height, o.Font), 0o644)
}

// svgCanvas collects the SVG elements drawn by drawGraph.
type svgCanvas struct {
	body bytes.Buffer
}

// Measure estimates the size of s. The viewer picks the actual font, so
// width uses 0.6em per character: exact for monospace and generous for
// sans-serif, which keeps labels from being clipped.
func (c *svgCanvas) Measure(s string, size float64) (w, h int) {
	n := len([]rune(s))
	return int(math.Ceil(float64(n) * size * 0.6)), int(math.Ceil(size * 1.2))
}

func (c *svgCanvas) FillRect(r image.Rectangle, col color.RGBA) {
	fmt.Fprintf(&c.body, `<rect x="%d" y="%d" width="%d" height="%d" fill="%s"/>`+"\n",
		r.Min.X, r.Min.Y, r.Dx(), r.Dy(), cssColor(col))
}

// StrokeRect draws a 1px outline on the outermost pixels of r.
func (c *svgCanvas) StrokeRect(r image.Rectangle, col color.RGBA) {
	fmt.Fprintf(&c.body, `<rect x="%.1f" y="%.1f" width="%d" height="%d" fill="none" stroke="%s"/>`+"\n",
		float64(r.Min.X)+0.5, float64(r.Min.Y)+0.5, r.Dx()-1, r.Dy()-1, cssColor(col))
}

// Line draws a 1px line through the centres of the given pixels.
func (c *svgCanvas) Line(x0, y0, x1, y1 int, col color.RGBA) {
	fmt.Fprintf(&c.body, `<line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" stroke="%s"/>`+"\n",
		float64(x0)+0.5, float64(y0)+0.5, float64(x1)+0.5, float64(y1)+0.5, cssColor(col))
}

// Bitmap embeds img as a PNG stretched over r without smoothing.
func (c *svgCanvas) Bitmap(r image.Rectangle, img *image.RGBA) {
	var buf bytes.Buffer
	png.Encode(&buf, img) // cannot fail for an in-memory RGBA image
	fmt.Fprintf(&c.body, `<image x="%d" y="%d" width="%d" height="%d" preserveAspectRatio="none" style="image-rendering:pixelated;image-rendering:crisp-edges" href="data:image/png;base64,%s"/>`+"\n",
		r.Min.X, r.Min.Y, r.Dx(), r.Dy(), base64.StdEncoding.EncodeToString(buf.Bytes()))
}

// Text draws s vertically centred on y; x is its left edge, centre or right
// edge depending on align.
func (c *svgCanvas) Text(x, y int, s string, size float64, align Align, col color.RGBA) {
	anchor := [...]string{"start", "middle", "end"}[align]
	fmt.Fprintf(&c.body, `<text x="%d" y="%d" text-anchor="%s" dominant-baseline="central" font-size="%g" fill="%s">%s</text>`+"\n",
		x, y, anchor, size, cssColor(col), html.EscapeString(s))
}

// VerticalText draws s rotated 90° counter-clockwise, centred on (x, y).
func (c *svgCanvas) VerticalText(x, y int, s string, size float64, col color.RGBA) {
	fmt.Fprintf(&c.body, `<text transform="translate(%d %d) rotate(-90)" text-anchor="middle" dominant-baseline="central" font-size="%g" fill="%s">%s</text>`+"\n",
		x, y, size, cssColor(col), html.EscapeString(s))
}

// svg returns the complete document.
func (c *svgCanvas) svg(width, height int, fontFamily string) []byte {
	var buf bytes.Buffer
	fmt.Fprintf(&buf, `<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="0 0 %d %d" font-family="%s">`+"\n",
		width, height, width, height, html.EscapeString(fontFamily))
	buf.Write(c.body.Bytes())
	buf.WriteString("</svg>\n")
	return buf.Bytes()
}
