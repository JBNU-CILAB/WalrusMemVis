package main

import "math"

// AccessKind selects which counters are drawn.
type AccessKind int

const (
	AccessAll AccessKind = iota
	AccessRead
	AccessWrite
)

func (k AccessKind) of(a PageAccess) uint64 {
	switch k {
	case AccessRead:
		return a.Reads
	case AccessWrite:
		return a.Writes
	}
	return a.Reads + a.Writes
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
}

// Grid is a 2D histogram of access counts. Cells[row][col]: row 0 is the
// lowest address bin, col 0 the earliest time bin.
type Grid struct {
	Cols, Rows int
	Cells      [][]uint64
	Min, Max   uint64 // smallest non-zero and largest cell
	Total      uint64 // accesses drawn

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
		Cells:  make([][]uint64, rows),
		PageLo: lo, PageHi: hi,
		PagesPerRow: float64(pageSpan) / float64(rows),
	}
	for i := range g.Cells {
		g.Cells[i] = make([]uint64, cols)
	}

	timeSpan := max(p.TotalInstructions(), 1)
	if o.BySnapshot {
		timeSpan = uint64(len(p.Snapshots))
	}
	g.TimeEnd = float64(timeSpan)

	for i, s := range p.Snapshots {
		t := s.Start
		if o.BySnapshot {
			t = uint64(i)
		}
		col := min(mulDiv(t, uint64(cols), timeSpan), cols-1)

		for _, a := range s.Pages {
			c := o.Kind.of(a)
			if a.Memory == o.Memory && c > 0 && a.Page >= lo && a.Page < hi {
				g.Cells[mulDiv(a.Page-lo, uint64(rows), pageSpan)][col] += c
				g.Total += c
			}
		}
	}

	g.Min = math.MaxUint64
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
			if a.Memory == o.Memory && o.Kind.of(a) > 0 {
				first, last = min(first, a.Page), max(last, a.Page)
			}
		}
	}
	if first > last {
		return 0, 0
	}
	return first, last
}
