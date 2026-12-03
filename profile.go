package main

// Reader for the profiles written by the walrus profiler
// (src/runtime/Profiler.cpp). Only the memory access data is kept.
//
// Version 7 has a text header ending in a "data" line, followed by binary
// records <tag byte> <length varint> <body>. All numbers in a body are
// unsigned LEB128 varints; slots and pages are delta coded (gap since the
// previous entry + 1).
//
//	K keyframe: <first snapshot id> <snapshots>
//	    per snapshot: <instructions>
//	                  <blocks> (<slot gap> <count>)*
//	                  <memories> (<memory> <pages> (<page gap> <reads> <writes>)*)*
//	                  [stack feature: <keep> <n> <slot>*]
//	    <exits> (<snapshot> <kind> <slot> <skipped>)*
//	L layout:   <functions> <blocks> <memories>
//	            (<index> <first slot> <blocks>)* <block length>* (<memory> <pages>)*
//
// Versions 5 and 6 are line based text; see profiletext.go.

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
)

// PageAccess is the access count of one page during one snapshot.
type PageAccess struct {
	Memory uint32
	Page   uint64 // page index from the start of the memory
	Reads  uint64
	Writes uint64
}

// SegmentTotal is the access count of a whole segment whose pages were not
// recorded individually ("cold" segments of the sink/pcy page policies).
type SegmentTotal struct {
	Memory  uint32
	Segment uint64
	Reads   uint64
	Writes  uint64
}

// Snapshot is one sampling interval.
type Snapshot struct {
	Start        uint64 // instructions executed before this snapshot
	Instructions uint64 // instructions executed during this snapshot
	Pages        []PageAccess
	Cold         []SegmentTotal
}

type Profile struct {
	Version      int
	PageShift    uint
	SegmentShift uint
	PagePolicy   string   // empty for profiles that record every page
	Features     []string // from the "features" header line
	Snapshots    []Snapshot
	MemoryPages  map[uint32]uint64 // memory size in pages
	Complete     bool              // false if the file ends before the trailer
}

// TotalInstructions returns the number of instructions covered by the profile.
func (p *Profile) TotalInstructions() uint64 {
	if len(p.Snapshots) == 0 {
		return 0
	}
	last := p.Snapshots[len(p.Snapshots)-1]
	return last.Start + last.Instructions
}

func (p *Profile) addSnapshot(s Snapshot) {
	s.Start = p.TotalInstructions()
	p.Snapshots = append(p.Snapshots, s)
}

func ReadProfile(path string) (*Profile, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	in := bufio.NewReaderSize(f, 1<<20)
	header, _ := in.ReadString('\n')
	var version int
	if _, err := fmt.Sscanf(header, "walrus-profile %d", &version); err != nil {
		return nil, fmt.Errorf("%s: not a walrus profile", path)
	}

	p := &Profile{Version: version, PageShift: 12, SegmentShift: 10, MemoryPages: map[uint32]uint64{}}
	switch {
	case version == 7:
		err = p.readBinary(in)
	case version < 7:
		err = p.readText(in)
	default:
		err = fmt.Errorf("unsupported profile format %d", version)
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %v", path, err)
	}
	return p, nil
}

func (p *Profile) readBinary(in *bufio.Reader) error {
	for {
		line, err := in.ReadString('\n')
		if err != nil {
			return errors.New("header has no data line")
		}
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		if fields[0] == "data" {
			break
		}
		if err := p.headerLine(fields); err != nil {
			return err
		}
	}

	for offset := 0; ; {
		tag, err := in.ReadByte()
		if err == io.EOF {
			return nil // truncated profile: keep what was read
		}
		length, err := readVarint(in)
		if err != nil {
			return nil
		}
		body := make([]byte, length)
		if _, err := io.ReadFull(in, body); err != nil {
			return nil
		}

		d := &decoder{buf: body}
		switch tag {
		case 'K':
			p.readKeyframe(d)
		case 'L':
			p.readLayout(d)
		default:
			return fmt.Errorf("unknown record %q at data offset %d", tag, offset)
		}
		if d.err == nil && d.pos != len(d.buf) {
			d.err = fmt.Errorf("%d unread bytes", len(d.buf)-d.pos)
		}
		if d.err != nil {
			return fmt.Errorf("record %q at data offset %d: %v", tag, offset, d.err)
		}
		offset += 1 + varintLen(length) + int(length)
	}
}

func (p *Profile) readKeyframe(d *decoder) {
	d.next() // first snapshot id
	for range d.count() {
		s := Snapshot{Instructions: d.next()}

		for range d.count() { // block counters
			d.next()
			d.next()
		}
		for range d.count() {
			memory := uint32(d.next())
			page := uint64(0)
			for range d.count() {
				page += d.next()
				s.Pages = append(s.Pages, PageAccess{memory, page, d.next(), d.next()})
				page++
			}
		}
		if slices.Contains(p.Features, "stack") {
			d.next() // keep depth
			for range d.count() {
				d.next()
			}
		}
		if d.err != nil {
			return
		}
		p.addSnapshot(s)
	}
	for range d.count() { // exits
		d.next()
		d.next()
		d.next()
		d.next()
	}
}

func (p *Profile) readLayout(d *decoder) {
	functions, blocks, memories := d.count(), d.count(), d.count()
	for range 3*functions + blocks {
		d.next()
	}
	for range memories {
		memory := uint32(d.next())
		p.MemoryPages[memory] = d.next()
	}
	p.Complete = d.err == nil
}

// headerLine applies a "<key> <values...>" header line. Unknown keys are ignored.
func (p *Profile) headerLine(fields []string) error {
	var n uint
	var err error
	switch fields[0] {
	case "page-shift":
		_, err = fmt.Sscan(strings.Join(fields[1:], " "), &n)
		p.PageShift = n
	case "segment-shift":
		_, err = fmt.Sscan(strings.Join(fields[1:], " "), &n)
		p.SegmentShift = n
	case "page-policy":
		p.PagePolicy = strings.Join(fields[1:], " ")
	case "features":
		p.Features = fields[1:]
	}
	if err != nil {
		return fmt.Errorf("bad %s header", fields[0])
	}
	return nil
}

// decoder reads varints from a record body. The first error is kept in err;
// after that every call returns 0, so callers check err only once.
type decoder struct {
	buf []byte
	pos int
	err error
}

func (d *decoder) next() uint64 {
	var v uint64
	for shift := uint(0); d.err == nil; shift += 7 {
		if d.pos >= len(d.buf) {
			d.err = errors.New("record ends inside a value")
		} else if shift > 63 {
			d.err = errors.New("varint overflows 64 bits")
		} else {
			b := d.buf[d.pos]
			d.pos++
			v |= uint64(b&0x7f) << shift
			if b < 0x80 {
				return v
			}
		}
	}
	return 0
}

// count reads an item count. Every item takes at least one byte, so a count
// larger than the rest of the record is an error (and never allocates).
func (d *decoder) count() int {
	n := d.next()
	if d.err == nil && n > uint64(len(d.buf)-d.pos) {
		d.err = fmt.Errorf("count %d exceeds the record", n)
	}
	if d.err != nil {
		return 0
	}
	return int(n)
}

func readVarint(r io.ByteReader) (uint64, error) {
	var v uint64
	for shift := uint(0); shift < 64; shift += 7 {
		b, err := r.ReadByte()
		if err != nil {
			return 0, err
		}
		v |= uint64(b&0x7f) << shift
		if b < 0x80 {
			return v, nil
		}
	}
	return 0, errors.New("varint overflows 64 bits")
}

func varintLen(v uint64) int {
	n := 1
	for ; v >= 0x80; v >>= 7 {
		n++
	}
	return n
}
