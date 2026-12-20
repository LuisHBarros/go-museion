package metadata

import (
	"bytes"
	"fmt"
	"strconv"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

const (
	pdfMaxXrefBytes    = 4 << 20 // of all the xref streams, decoded; about 600,000 objects
	pdfMaxXrefSections = 10000
	pdfMaxUpdates      = 2000 // sections that follow each other with Prev
	pdfXrefEntrySize   = 20   // in a classic table
)

// pdfXref is the cross-reference table. Classic tables stay in the file: an entry
// is read when it is needed.
type pdfXref struct {
	src      *pdfSource
	doc      *pdfDoc
	base     int64 // where the header is; offsets are relative to it
	trailer  types.Dict
	sections []pdfXrefSection // the newest first
	streamed int              // bytes in the sections
	nesting  int
	damaged  bool // an object was not where the table says

	// The last object stream used.
	objStmNum  int
	objStm     []byte
	objStmHead []int // object number and offset of each object
	objStmBase int
}

// pdfXrefSection has the entries of count objects, starting with number first.
type pdfXrefSection struct {
	first, count int
	offset       int64  // of a classic table in the file
	data         []byte // of an xref stream
	widths       [3]int
}

// pdfXrefEntry is the place of an object: at a file offset, or at an index in the
// object stream number stream.
type pdfXrefEntry struct {
	offset        int64
	stream, index int
}

func (x *pdfXref) load() error {
	const tailSize = 32 << 10
	tail, err := x.src.read(max(x.src.size-tailSize, 0), tailSize)
	if err != nil {
		return err
	}
	i := bytes.LastIndex(tail, []byte("startxref"))
	if i < 0 {
		return errPDFDamaged
	}
	fields := bytes.Fields(tail[i+len("startxref"):])
	if len(fields) == 0 {
		return errPDFDamaged
	}
	start, err := strconv.Atoi(string(fields[0]))
	if err != nil {
		return errPDFDamaged
	}

	x.trailer = types.Dict{}
	seen := map[int]bool{}
	for next := start; next > 0 && !seen[next] && len(seen) < pdfMaxUpdates; {
		seen[next] = true
		trailer, err := x.loadSection(x.base + int64(next))
		if err != nil {
			return err
		}
		for k, v := range trailer {
			if _, ok := x.trailer[k]; !ok {
				x.trailer[k] = v
			}
		}
		next = 0
		if prev := trailer.IntEntry("Prev"); prev != nil {
			next = *prev
		}
	}
	return nil
}

// loadSection reads the table or the xref stream at off, and returns its trailer.
func (x *pdfXref) loadSection(off int64) (types.Dict, error) {
	head, err := x.src.read(off, 64)
	if err != nil {
		return nil, err
	}
	rest := bytes.TrimLeft(head, "\x00\t\n\f\r ")
	if after, ok := bytes.CutPrefix(rest, []byte("xref")); ok {
		return x.loadTable(off + int64(len(head)-len(after)))
	}
	return x.loadStream(off)
}

func (x *pdfXref) loadTable(off int64) (types.Dict, error) {
	var found []pdfXrefSection
	for len(x.sections)+len(found) < pdfMaxXrefSections {
		buf, err := x.src.read(off, 64)
		if err != nil {
			return nil, err
		}
		rest := bytes.TrimLeft(buf, "\x00\t\n\f\r ")
		off += int64(len(buf) - len(rest))
		if bytes.HasPrefix(rest, []byte("trailer")) {
			return x.loadTrailer(off+int64(len("trailer")), found)
		}
		var first, count int
		if _, err := fmt.Sscanf(string(rest), "%d %d", &first, &count); err != nil || first < 0 || count < 0 {
			return nil, errPDFDamaged
		}
		line := bytes.IndexAny(rest, "\r\n")
		if line < 0 {
			return nil, errPDFDamaged
		}
		entries := rest[line:]
		off += int64(line + len(entries) - len(bytes.TrimLeft(entries, "\r\n ")))
		if int64(count) > x.src.size/pdfXrefEntrySize {
			return nil, errPDFDamaged
		}
		found = append(found, pdfXrefSection{first: first, count: count, offset: off})
		off += int64(count) * pdfXrefEntrySize
	}
	return nil, errPDFDamaged
}

func (x *pdfXref) loadTrailer(off int64, found []pdfXrefSection) (types.Dict, error) {
	buf, err := x.src.read(off, 16<<10)
	if err != nil {
		return nil, err
	}
	buf, _, _ = bytes.Cut(buf, []byte("startxref"))
	line := string(buf)
	o, err := model.ParseObject(x.src.ctx, &line, 0)
	if err != nil {
		return nil, err
	}
	trailer, ok := o.(types.Dict)
	if !ok {
		return nil, errPDFDamaged
	}
	// A hybrid file: the table says that the objects in this stream are free, so
	// the stream goes first.
	if hidden := trailer.IntEntry("XRefStm"); hidden != nil {
		if _, err := x.loadStream(x.base + int64(*hidden)); err != nil {
			return nil, err
		}
	}
	x.sections = append(x.sections, found...)
	return trailer, nil
}

func (x *pdfXref) loadStream(off int64) (types.Dict, error) {
	head, err := x.src.read(off, 32)
	if err != nil {
		return nil, err
	}
	var num int
	if _, err := fmt.Sscan(string(head), &num); err != nil {
		return nil, errPDFDamaged
	}
	o, err := x.doc.readObject(off, num)
	if err != nil {
		return nil, err
	}
	sd, ok := o.(types.StreamDict)
	if !ok || x.doc.name(sd.Dict["Type"]) != "XRef" {
		return nil, errPDFDamaged
	}
	data := x.doc.decode(sd, int64(pdfMaxXrefBytes-x.streamed))
	x.streamed += len(data)

	s := pdfXrefSection{data: data}
	widths := x.doc.numbers(sd.Dict["W"], 3)
	for i, w := range widths {
		if w < 0 || w > 7 {
			return nil, errPDFDamaged
		}
		s.widths[i] = int(w)
	}
	if s.entrySize() == 0 || len(data) == 0 {
		return nil, errPDFDamaged
	}
	index, ok := sd.Dict["Index"].(types.Array)
	if !ok {
		index = types.Array{types.Integer(0), sd.Dict["Size"]}
	}
	return sd.Dict, x.addStreamSections(s, index)
}

// addStreamSections splits the data of s in the ranges of object numbers in index.
func (x *pdfXref) addStreamSections(s pdfXrefSection, index types.Array) error {
	data := s.data
	for i := 0; i+1 < len(index); i += 2 {
		first, ok1 := index[i].(types.Integer)
		count, ok2 := index[i+1].(types.Integer)
		if !ok1 || !ok2 || first < 0 || count < 0 || len(x.sections) >= pdfMaxXrefSections {
			return errPDFDamaged
		}
		s.first = first.Value()
		s.count = min(count.Value(), len(data)/s.entrySize())
		s.data = data[:s.count*s.entrySize()]
		data = data[len(s.data):]
		x.sections = append(x.sections, s)
	}
	return nil
}

func (s *pdfXrefSection) entrySize() int { return s.widths[0] + s.widths[1] + s.widths[2] }

// find returns the newest entry of an object, if the object is in use.
func (x *pdfXref) find(num int) (pdfXrefEntry, bool) {
	for i := range x.sections {
		s := &x.sections[i]
		if num < s.first || num-s.first >= s.count {
			continue
		}
		if s.data != nil {
			return s.streamEntry(num - s.first)
		}
		return x.tableEntry(s.offset + int64(num-s.first)*pdfXrefEntrySize)
	}
	return pdfXrefEntry{}, false
}

func (x *pdfXref) tableEntry(off int64) (pdfXrefEntry, bool) {
	buf, err := x.src.read(off, pdfXrefEntrySize)
	if err != nil {
		return pdfXrefEntry{}, false
	}
	fields := bytes.Fields(buf)
	if len(fields) != 3 || len(fields[0]) != 10 || len(fields[2]) != 1 {
		x.damaged = true
		return pdfXrefEntry{}, false
	}
	offset, err := strconv.ParseInt(string(fields[0]), 10, 64)
	return pdfXrefEntry{offset: offset}, err == nil && fields[2][0] == 'n'
}

func (s *pdfXrefSection) streamEntry(i int) (pdfXrefEntry, bool) {
	row := s.data[i*s.entrySize():]
	var v [3]int
	for f, w := range s.widths {
		for _, b := range row[:w] {
			v[f] = v[f]<<8 | int(b)
		}
		row = row[w:]
	}
	if s.widths[0] == 0 {
		v[0] = 1 // the default type
	}
	switch v[0] {
	case 1:
		return pdfXrefEntry{offset: int64(v[1])}, true
	case 2:
		return pdfXrefEntry{stream: v[1], index: v[2]}, v[1] > 0
	}
	return pdfXrefEntry{}, false
}

// object reads an object. It returns nil if there is none.
func (x *pdfXref) object(num int) types.Object {
	if x.nesting >= pdfMaxNesting {
		return nil
	}
	x.nesting++
	defer func() { x.nesting-- }()

	entry, ok := x.find(num)
	if !ok {
		return nil
	}
	if entry.stream > 0 {
		return x.compressedObject(entry, num)
	}
	o, err := x.doc.readObject(x.base+entry.offset, num)
	if err != nil {
		x.damaged = true
		return nil
	}
	return o
}

func (x *pdfXref) compressedObject(entry pdfXrefEntry, num int) types.Object {
	if x.objStmNum != entry.stream && !x.loadObjectStream(entry.stream) {
		x.damaged = true
		return nil
	}
	i := entry.index * 2
	if i+1 >= len(x.objStmHead) || x.objStmHead[i] != num {
		x.damaged = true
		return nil
	}
	start, end := x.objStmBase+x.objStmHead[i+1], len(x.objStm)
	if i+3 < len(x.objStmHead) {
		end = x.objStmBase + x.objStmHead[i+3]
	}
	if start < x.objStmBase || start > end || end > len(x.objStm) || end-start > pdfMaxObjectBytes {
		return nil
	}
	line := string(x.objStm[start:end])
	o, err := model.ParseObject(x.src.ctx, &line, 0)
	if err != nil {
		return nil
	}
	return o
}

func (x *pdfXref) loadObjectStream(num int) bool {
	entry, ok := x.find(num)
	if !ok || entry.stream > 0 {
		return false
	}
	o, err := x.doc.readObject(x.base+entry.offset, num)
	if err != nil {
		return false
	}
	sd, _ := o.(types.StreamDict)
	first, ok := x.doc.integer(sd.Dict["First"])
	if !ok {
		return false
	}
	x.objStmNum, x.objStm = 0, nil // let go of the old one first
	data := x.doc.decode(sd, pdfMaxDecoded)
	if first < 0 || first > len(data) {
		return false
	}
	head := bytes.Fields(bytes.ReplaceAll(data[:first], []byte{0}, []byte{' '}))
	numbers := make([]int, len(head))
	for i, f := range head {
		if numbers[i], err = strconv.Atoi(string(f)); err != nil {
			return false
		}
	}
	x.objStmNum, x.objStm, x.objStmHead, x.objStmBase = num, data, numbers, first
	return true
}
