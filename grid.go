package main

import "math"

// AccessKind selects which counters are drawn.
type AccessKind int

const (
	AccessAll AccessKind = iota
	AccessRead
	AccessWrite
)

func (k AccessKind) of(reads, writes uint64) uint64 {
	switch k {
	case AccessRead:
		return reads
	case AccessWrite:
		return writes
	}
	return reads + writes
}

type GridOptions struct {
	Memory     uint32
	Kind       AccessKind
	MaxCols    int  // upper bound for the number of time bins
	MaxRows    int  // upper bound for the number of address bins
	BySnapshot bool // time is the snapshot index instead of instructions
	PageLo     uint64
	PageHi     uint64 // 0: chosen from the data
	Trim       bool   // start the range at the lowest accessed page
	TotalPages uint64 // memory size in pages, 0 if unknown
	SpreadCold bool   // spread cold segment totals evenly over their pages
}

// Grid is a 2D histogram of access counts. Cells[row][col]: row 0 is the
// lowest address bin, col 0 the earliest time bin.
type Grid struct {
	Cols, Rows int
	Cells      [][]float64
	Min, Max   float64 // smallest non-zero and largest cell
	Total      float64 // accesses drawn
	ColdTotal  uint64  // accesses in cold segments, drawn only with SpreadCold

	TimeEnd        float64 // x axis spans [0, TimeEnd]
	PageLo, PageHi uint64  // y axis spans pages [PageLo, PageHi)
	PagesPerRow    float64
}

func BuildGrid(p *Profile, o GridOptions) *Grid {
	lo, hi := pageRange(p, o)
	pageSpan := hi - lo
	rows := int(min(pageSpan, uint64(max(o.MaxRows, 1))))
	cols := max(1, min(len(p.Snapshots), o.MaxCols))

	g := &Grid{
		Cols: cols, Rows: rows,
		Cells:  make([][]float64, rows),
		PageLo: lo, PageHi: hi,
		PagesPerRow: float64(pageSpan) / float64(rows),
	}
	for i := range g.Cells {
		g.Cells[i] = make([]float64, cols)
	}

	timeSpan := max(p.TotalInstructions(), 1)
	g.TimeEnd = float64(timeSpan)
	if o.BySnapshot {
		timeSpan = uint64(len(p.Snapshots))
		g.TimeEnd = float64(timeSpan)
	}

	add := func(page uint64, col int, count float64) {
		if page >= lo && page < hi {
			g.Cells[mulDiv(page-lo, uint64(rows), pageSpan)][col] += count
			g.Total += count
		}
	}

	for i, s := range p.Snapshots {
		t := s.Start
		if o.BySnapshot {
			t = uint64(i)
		}
		col := min(mulDiv(t, uint64(cols), timeSpan), cols-1)

		for _, a := range s.Pages {
			if c := o.Kind.of(a.Reads, a.Writes); a.Memory == o.Memory && c > 0 {
				add(a.Page, col, float64(c))
			}
		}
		for _, c := range s.Cold {
			count := o.Kind.of(c.Reads, c.Writes)
			if c.Memory != o.Memory || count == 0 {
				continue
			}
			g.ColdTotal += count
			if o.SpreadCold {
				first, end := segmentPages(p, o, c.Segment)
				for page := first; page < end; page++ {
					add(page, col, float64(count)/float64(end-first))
				}
			}
		}
	}

	g.Min = math.Inf(1)
	for _, row := range g.Cells {
		for _, v := range row {
			if v > 0 {
				g.Min = min(g.Min, v)
				g.Max = max(g.Max, v)
			}
		}
	}
	if g.Max == 0 {
		g.Min = 0
	}
	return g
}

// pageRange returns the pages [lo, hi) to draw.
func pageRange(p *Profile, o GridOptions) (lo, hi uint64) {
	lo, hi = o.PageLo, o.PageHi
	if hi == 0 {
		first, last := accessedPages(p, o)
		switch {
		case o.Trim:
			lo, hi = max(lo, first), last+1
		case o.TotalPages > 0:
			hi = max(o.TotalPages, last+1)
		default:
			hi = last + 1
		}
	}
	return lo, max(hi, lo+1)
}

// accessedPages returns the lowest and highest page with accesses (0, 0 if none).
func accessedPages(p *Profile, o GridOptions) (first, last uint64) {
	first = math.MaxUint64
	for _, s := range p.Snapshots {
		for _, a := range s.Pages {
			if a.Memory == o.Memory && o.Kind.of(a.Reads, a.Writes) > 0 {
				first, last = min(first, a.Page), max(last, a.Page)
			}
		}
		if !o.SpreadCold {
			continue
		}
		for _, c := range s.Cold {
			if c.Memory == o.Memory && o.Kind.of(c.Reads, c.Writes) > 0 {
				start, end := segmentPages(p, o, c.Segment)
				first, last = min(first, start), max(last, end-1)
			}
		}
	}
	if first > last {
		return 0, 0
	}
	return first, last
}

// segmentPages returns the pages [first, end) of a segment, clipped to the memory size.
func segmentPages(p *Profile, o GridOptions, segment uint64) (first, end uint64) {
	first = segment << p.SegmentShift
	end = first + 1<<p.SegmentShift
	if o.TotalPages > first && o.TotalPages < end {
		end = o.TotalPages
	}
	return first, end
}
