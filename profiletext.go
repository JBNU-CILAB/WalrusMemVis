package main

// Reader for the line based text profiles (versions 5 and 6).
//
//	page-shift <n> / segment-shift <n> / page-policy <name> <arg>
//	snapshot <id> <instructions> <blocks> <records>
//	  <blocks> block counter lines                  (skipped)
//	  memory <mem> <seg> <n>                         plain profiles: <records> counts pages
//	  memory <mem> <seg> <reads> <writes> <n>        page-policy profiles: <records> counts segments
//	    n lines: <page in segment> <reads> <writes>
//	stack <keep> <n>                                 followed by one line if n > 0 (skipped)
//	memory <mem> <pages>                             trailer: memory size
//	end

import (
	"bufio"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// readText reads the rest of a text profile after its version line.
func (p *Profile) readText(in io.Reader) error {
	r := newReader(in)
	for r.err == nil {
		fields := r.next()
		if fields == nil {
			break // truncated profile: keep what was read
		}
		switch fields[0] {
		case "page-shift", "segment-shift", "page-policy", "features":
			if err := p.headerLine(fields); err != nil {
				r.fail("%v", err)
			}
		case "snapshot":
			p.readSnapshot(r, fields)
		case "stack":
			if r.uints(fields[1:], 2)[1] > 0 {
				r.mustNext()
			}
		case "memory":
			v := r.uints(fields[1:], 2)
			p.MemoryPages[uint32(v[0])] = v[1]
		case "end":
			p.Complete = true
			return nil
		}
	}
	return r.err
}

func (p *Profile) readSnapshot(r *reader, fields []string) {
	v := r.uints(fields[1:], 4) // id, instructions, block lines, memory records
	s := Snapshot{Instructions: v[1]}

	for i := uint64(0); i < v[2]; i++ {
		r.mustNext()
	}

	for remaining := v[3]; remaining > 0 && r.err == nil; {
		group := r.mustNext()
		if group == nil {
			return
		}
		if group[0] != "memory" {
			r.fail("expected a memory record, got %q", group[0])
			return
		}

		var memory, segment, n uint64
		if p.PagePolicy != "" {
			g := r.uints(group[1:], 5)
			memory, segment, n = g[0], g[1], g[4]
			if n == 0 {
				s.Cold = append(s.Cold, SegmentTotal{uint32(memory), segment, g[2], g[3]})
			}
			remaining--
		} else {
			g := r.uints(group[1:], 3)
			memory, segment, n = g[0], g[1], g[2]
			if n > remaining {
				r.fail("memory record has more pages than its snapshot")
				return
			}
			remaining -= n
		}

		for i := uint64(0); i < n && r.err == nil; i++ {
			e := r.uints(r.mustNext(), 3)
			s.Pages = append(s.Pages, PageAccess{uint32(memory), segment<<p.SegmentShift | e[0], e[1], e[2]})
		}
	}
	p.addSnapshot(s)
}

// reader reads whitespace separated lines. The first error is kept in err;
// after that every call returns zero values, so callers check err only once.
type reader struct {
	sc   *bufio.Scanner
	line int
	err  error
}

func newReader(f io.Reader) *reader {
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<30) // stack lines can be long
	return &reader{sc: sc, line: 1}       // the version line was already read
}

func (r *reader) fail(format string, args ...any) {
	if r.err == nil {
		r.err = fmt.Errorf("line %d: %s", r.line, fmt.Sprintf(format, args...))
	}
}

// next returns the fields of the next non-empty line, or nil at the end.
func (r *reader) next() []string {
	if r.err != nil {
		return nil
	}
	for r.sc.Scan() {
		r.line++
		if fields := strings.Fields(r.sc.Text()); len(fields) > 0 {
			return fields
		}
	}
	r.err = r.sc.Err()
	return nil
}

// mustNext is next for lines that have to exist.
func (r *reader) mustNext() []string {
	fields := r.next()
	if fields == nil {
		r.fail("unexpected end of file")
	}
	return fields
}

// uints parses the first n fields as unsigned numbers.
func (r *reader) uints(fields []string, n int) []uint64 {
	v := make([]uint64, n)
	if r.err != nil {
		return v
	}
	if len(fields) < n {
		r.fail("expected %d numbers, got %d fields", n, len(fields))
		return v
	}
	for i := range v {
		x, err := strconv.ParseUint(fields[i], 10, 64)
		if err != nil {
			r.fail("bad number %q", fields[i])
			return v
		}
		v[i] = x
	}
	return v
}
