package main

// Reader for the profiles written by the walrus profiler
// (src/runtime/Profiler.cpp, format 8). Only the memory access data is kept.
//
// A profile is "WPRF" followed by records <tag byte> <length varint> <body>.
// All numbers in a body are unsigned LEB128 varints; pages are delta coded
// (gap since the previous page + 1).
//
//	H header:   <version> <interval> <keyframe interval> <page shift> <features: memory 1, exit 2, stack 4>
//	K keyframe: <first snapshot id> <snapshots>
//	    per snapshot: <instructions>
//	                  <block entries> <entry tokens>  (low 2 bits tag; 1 = an extra jump follows)
//	                  <memories> (<memory> <pages> (<page gap> <reads> <writes>)*)*
//	                  [stack feature: <keep> <n> <slot>*]
//	    <exits> (<snapshot> <kind> <slot> <skipped>)*
//	L layout:   <functions> <blocks> <memories>
//	            (<index> <first slot> <blocks>)* <block length>* (<memory> <pages>)*

import (
	"bytes"
	"errors"
	"fmt"
	"os"
)

const (
	profileMagic   = "WPRF"
	profileVersion = 8
	stackFeature   = 4
)

// PageAccess is the access count of one page during one snapshot.
type PageAccess struct {
	Memory uint32
	Page   uint64 // page index from the start of the memory
	Reads  uint64
	Writes uint64
}

// Snapshot is one sampling interval.
type Snapshot struct {
	Start        uint64 // instructions executed before this snapshot
	Instructions uint64 // instructions executed during this snapshot
	Pages        []PageAccess
}

type Profile struct {
	PageShift   uint
	Snapshots   []Snapshot
	MemoryPages map[uint32]uint64 // memory size in pages
	Complete    bool              // false if the file ends before the layout record

	features uint64
}

// TotalInstructions returns the number of instructions covered by the profile.
func (p *Profile) TotalInstructions() uint64 {
	if len(p.Snapshots) == 0 {
		return 0
	}
	last := p.Snapshots[len(p.Snapshots)-1]
	return last.Start + last.Instructions
}

func ReadProfile(path string) (*Profile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	data, ok := bytes.CutPrefix(data, []byte(profileMagic))
	if !ok {
		return nil, fmt.Errorf("%s: not a walrus profile", path)
	}
	p := &Profile{MemoryPages: map[uint32]uint64{}}
	if err := p.read(data); err != nil {
		return nil, fmt.Errorf("%s: %v", path, err)
	}
	return p, nil
}

// read parses the records. A record cut off at the end of the file is
// ignored, so profiles of interrupted runs can still be drawn.
func (p *Profile) read(data []byte) error {
	file := &decoder{buf: data}
	header := false
	for file.pos < len(data) {
		offset := len(profileMagic) + file.pos
		tag := data[file.pos]
		file.pos++
		length := file.next()
		if file.err != nil || length > uint64(len(data)-file.pos) {
			break // truncated
		}
		d := &decoder{buf: data[file.pos : file.pos+int(length)]}
		file.pos += int(length)

		switch {
		case tag == 'H':
			p.readHeader(d)
			header = true
		case !header:
			return errors.New("missing header record")
		case tag == 'K':
			p.readKeyframe(d)
		case tag == 'L':
			p.readLayout(d)
		default:
			return fmt.Errorf("unknown record %q at offset %d", tag, offset)
		}
		if d.err == nil && d.pos != len(d.buf) {
			d.err = fmt.Errorf("%d unread bytes", len(d.buf)-d.pos)
		}
		if d.err != nil {
			return fmt.Errorf("record %q at offset %d: %v", tag, offset, d.err)
		}
	}
	if !header {
		return errors.New("missing header record")
	}
	return nil
}

func (p *Profile) readHeader(d *decoder) {
	if v := d.next(); d.err == nil && v != profileVersion {
		d.err = fmt.Errorf("unsupported profile format %d (want %d)", v, profileVersion)
		return
	}
	d.next() // interval
	d.next() // keyframe interval
	p.PageShift = uint(d.next())
	p.features = d.next()
}

func (p *Profile) readKeyframe(d *decoder) {
	d.next() // first snapshot id
	for range d.count() {
		s := Snapshot{Start: p.TotalInstructions(), Instructions: d.next()}
		d.skipEntries()
		for range d.count() {
			memory := uint32(d.next())
			page := uint64(0)
			for range d.count() {
				page += d.next()
				s.Pages = append(s.Pages, PageAccess{memory, page, d.next(), d.next()})
				page++
			}
		}
		if p.features&stackFeature != 0 {
			d.next() // keep depth
			d.skip(d.count())
		}
		if d.err != nil {
			return
		}
		p.Snapshots = append(p.Snapshots, s)
	}
	d.skip(4 * d.count()) // exits
}

func (p *Profile) readLayout(d *decoder) {
	functions, blocks, memories := d.count(), d.count(), d.count()
	d.skip(3*functions + blocks)
	for range memories {
		memory := uint32(d.next())
		p.MemoryPages[memory] = d.next()
	}
	p.Complete = d.err == nil
}

// decoder reads varints from a byte slice. The first error is kept in err;
// after that every call returns 0, so callers check err only once.
type decoder struct {
	buf []byte
	pos int
	err error
}

func (d *decoder) next() uint64 {
	var v uint64
	for shift := uint(0); d.err == nil; shift += 7 {
		switch {
		case d.pos >= len(d.buf):
			d.err = errors.New("record ends inside a value")
		case shift > 63:
			d.err = errors.New("varint overflows 64 bits")
		default:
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

func (d *decoder) skip(n int) {
	for range n {
		d.next()
	}
}

// skipEntries skips the block counter entries of a snapshot. Each token
// covers one entry, except a run token (tag 2) that covers value>>2 entries.
func (d *decoder) skipEntries() {
	for remaining := d.next(); remaining > 0 && d.err == nil; {
		v := d.next()
		covered := uint64(1)
		switch v & 3 {
		case 1: // count with a jump
			d.next()
		case 2: // run
			covered = v >> 2
		}
		if covered == 0 || covered > remaining {
			d.err = errors.New("block entry run exceeds the entry count")
		}
		remaining -= min(covered, remaining)
	}
}
