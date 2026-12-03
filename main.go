// walrusmemvis renders the memory page access counts of a walrus profile as
// an SVG heatmap: time on the x axis, address on the y axis, and access
// frequency as color from red (rare) to violet (frequent).
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "walrusmemvis:", err)
		os.Exit(1)
	}
}

func run() error {
	fs := flag.NewFlagSet("walrusmemvis", flag.ExitOnError)
	out := fs.String("o", "memaccess.svg", "output SVG file")
	mem := fs.Int("mem", -1, "memory id to plot (-1: the most accessed memory)")
	kind := fs.String("kind", "all", "access kind: all, read, write")
	scale := fs.String("scale", "log", "color scale: log or linear")
	width := fs.Int("width", 1400, "image width in pixels")
	height := fs.Int("height", 800, "image height in pixels")
	cols := fs.Int("cols", 0, "max time bins (0: one per pixel column)")
	rows := fs.Int("rows", 0, "max address bins (0: one per pixel row)")
	xaxis := fs.String("x", "instructions", "time axis: instructions or snapshot")
	addrMin := fs.String("addr-min", "", "lowest address to show (bytes, e.g. 0x10000)")
	addrMax := fs.String("addr-max", "", "highest address to show (bytes, exclusive)")
	full := fs.Bool("full", false, "show the whole memory instead of trimming to the accessed range")
	cold := fs.String("cold", "drop", "cold segments in page-policy profiles (totals only): drop or spread evenly over their pages")
	theme := fs.String("theme", "dark", "color theme: dark or light")
	font := fs.String("font", "sans-serif", "CSS font-family for labels, e.g. monospace or \"'Noto Sans', sans-serif\"")
	title := fs.String("title", "", "chart title (default: derived from input)")
	fs.Usage = func() {
		fmt.Fprintf(fs.Output(), "usage: walrusmemvis [flags] walrus.profile\n\n")
		fs.PrintDefaults()
	}
	fs.Parse(os.Args[1:])
	if fs.NArg() != 1 {
		fs.Usage()
		os.Exit(2)
	}
	input := fs.Arg(0)

	for _, err := range []error{
		oneOf("kind", *kind, "all", "read", "write"),
		oneOf("scale", *scale, "log", "linear"),
		oneOf("x", *xaxis, "instructions", "snapshot"),
		oneOf("cold", *cold, "drop", "spread"),
		oneOf("theme", *theme, "dark", "light"),
	} {
		if err != nil {
			return err
		}
	}
	if !strings.EqualFold(filepath.Ext(*out), ".svg") {
		return fmt.Errorf("-o must end in .svg")
	}
	lo, err := parseAddress(*addrMin)
	if err != nil {
		return fmt.Errorf("-addr-min: %v", err)
	}
	hi, err := parseAddress(*addrMax)
	if err != nil {
		return fmt.Errorf("-addr-max: %v", err)
	}

	p, err := ReadProfile(input)
	if err != nil {
		return err
	}
	if !p.Complete {
		fmt.Fprintln(os.Stderr, "walrusmemvis: warning: profile has no trailer (truncated?)")
	}
	if len(p.Snapshots) == 0 {
		hint := ""
		if p.Version >= 7 {
			hint = " (was the profiler started with --profile or walrus.profile_start?)"
		}
		return fmt.Errorf("%s: no snapshots%s", input, hint)
	}

	opts := GridOptions{
		Kind:       map[string]AccessKind{"all": AccessAll, "read": AccessRead, "write": AccessWrite}[*kind],
		MaxCols:    *cols,
		MaxRows:    *rows,
		BySnapshot: *xaxis == "snapshot",
		PageLo:     lo >> p.PageShift,
		Trim:       !*full && *addrMin == "",
		SpreadCold: *cold == "spread",
	}
	if hi != 0 {
		opts.PageHi = (hi + 1<<p.PageShift - 1) >> p.PageShift // round up to a page
		if opts.PageHi <= opts.PageLo {
			return fmt.Errorf("-addr-max must be greater than -addr-min")
		}
	}
	if opts.Memory, err = pickMemory(p, opts.Kind, *mem); err != nil {
		return fmt.Errorf("%s: %v", input, err)
	}
	opts.TotalPages = p.MemoryPages[opts.Memory]

	if *title == "" {
		*title = fmt.Sprintf("%s - memory %d, %s accesses", filepath.Base(input), opts.Memory, *kind)
	}
	xlabel, clabel := "time (instructions)", "count"
	if opts.BySnapshot {
		xlabel = "time (snapshot)"
	}
	if *scale == "log" {
		clabel = "count (log)"
	}

	g, err := renderImage(p, opts, ImageOptions{
		Path: *out, Width: *width, Height: *height, Font: *font, Theme: themes[*theme],
		Log: *scale == "log", Title: *title, XLabel: xlabel, CLabel: clabel,
		FixedCols: *cols > 0, FixedRows: *rows > 0,
	})
	if err != nil {
		return err
	}
	printSummary(p, opts, g)
	fmt.Fprintf(os.Stderr, "wrote %s\n", *out)
	return nil
}

// oneOf checks that a string flag has one of the allowed values.
func oneOf(flag, value string, allowed ...string) error {
	if slices.Contains(allowed, value) {
		return nil
	}
	last := len(allowed) - 1
	return fmt.Errorf("-%s must be %s or %s", flag, strings.Join(allowed[:last], ", "), allowed[last])
}

// parseAddress accepts decimal, 0x hex and 0o octal, with optional _ separators.
func parseAddress(s string) (uint64, error) {
	s = strings.ReplaceAll(strings.TrimSpace(s), "_", "")
	if s == "" {
		return 0, nil
	}
	return strconv.ParseUint(s, 0, 64)
}

// pickMemory returns id if that memory has recorded accesses, or the most
// accessed memory if id is negative.
func pickMemory(p *Profile, kind AccessKind, id int) (uint32, error) {
	totals := map[uint32]uint64{}
	for _, s := range p.Snapshots {
		for _, a := range s.Pages {
			totals[a.Memory] += kind.of(a.Reads, a.Writes)
		}
		for _, c := range s.Cold {
			totals[c.Memory] += kind.of(c.Reads, c.Writes)
		}
	}
	if len(totals) == 0 {
		return 0, fmt.Errorf("no memory accesses recorded (was the memory feature enabled?)")
	}

	ids := make([]uint32, 0, len(totals))
	for m := range totals {
		ids = append(ids, m)
	}
	slices.Sort(ids)

	if id >= 0 {
		if _, ok := totals[uint32(id)]; !ok {
			return 0, fmt.Errorf("memory %d has no recorded accesses (memories with accesses: %v)", id, ids)
		}
		return uint32(id), nil
	}
	best := ids[0]
	for _, m := range ids {
		if totals[m] > totals[best] {
			best = m
		}
	}
	return best, nil
}

func printSummary(p *Profile, opts GridOptions, g *Grid) {
	pageSize := uint64(1) << p.PageShift
	fmt.Fprintf(os.Stderr, "snapshots: %d, instructions: %d, page size: %d B\n",
		len(p.Snapshots), p.TotalInstructions(), pageSize)
	if p.PagePolicy != "" {
		fmt.Fprintf(os.Stderr, "page policy: %s\n", p.PagePolicy)
	}
	fmt.Fprintf(os.Stderr, "memory %d: %.0f accesses drawn, address 0x%X-0x%X, grid %dx%d (%.3g pages/row), max cell %.0f\n",
		opts.Memory, g.Total, g.PageLo*pageSize, g.PageHi*pageSize, g.Cols, g.Rows, g.PagesPerRow, g.Max)
	if g.ColdTotal > 0 {
		what := "dropped (use -cold spread to draw them)"
		if opts.SpreadCold {
			what = "spread evenly over their segments"
		}
		fmt.Fprintf(os.Stderr, "cold segments: %d accesses without per-page counts, %s\n", g.ColdTotal, what)
	}
}
