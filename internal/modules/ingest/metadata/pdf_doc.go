package metadata

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"time"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

// Limits on what is read from one PDF file.
const (
	// pdfcpu.Read loads every stream of the file in memory, and it has no option
	// against that. It is only used for files up to this size.
	pdfMaxWholeBytes = 8 << 20
	// Its repair of a hostile file can take minutes.
	pdfMaxWholeTime = 10 * time.Second
	// A real file takes milliseconds.
	pdfMaxTime = 30 * time.Second

	pdfMaxObjectBytes = 1 << 20  // of one object, without its stream
	pdfMaxDecoded     = 8 << 20  // of one stream
	pdfMaxDecodedSum  = 64 << 20 // of all streams, since a file can repeat one
	pdfMaxRefs        = 10       // references followed to get one object
	pdfMaxNesting     = 8        // objects that need another object to be read
)

var errPDFDamaged = errors.New("damaged file")

// pdfSource is the file. It remembers the first error that is not about the
// content, and fails once cancelled, the Err method of a context, returns one.
type pdfSource struct {
	cancelled func() error
	r         io.ReaderAt
	size      int64
	err       error
}

func (s *pdfSource) ReadAt(p []byte, off int64) (int, error) {
	if s.err == nil {
		s.err = s.cancelled()
	}
	if s.err != nil {
		return 0, s.err
	}
	if off < 0 || off >= s.size {
		return 0, io.EOF
	}
	n, err := s.r.ReadAt(p, off)
	if err != nil && !errors.Is(err, io.EOF) {
		s.err = err
	}
	return n, err
}

// read returns up to n bytes at off; fewer at the end of the file.
func (s *pdfSource) read(off, n int64) ([]byte, error) {
	if off < 0 || off >= s.size {
		return nil, io.ErrUnexpectedEOF
	}
	buf := make([]byte, min(n, s.size-off))
	got, err := s.ReadAt(buf, off)
	if got < len(buf) && err != nil {
		return nil, err
	}
	return buf, nil
}

// pdfDoc gives access to the objects of a file.
type pdfDoc struct {
	src        *pdfSource
	root, info types.Object
	fetch      func(num int) types.Object              // nil if there is no such object
	parse      func(text string) (types.Object, error) // only set if opened lazily
	close      func()
	decoded    int64 // bytes of streams so far; a stream that fails counts as its limit
}

// openPDF finds the objects through the cross-reference table, without reading the
// rest of the file. What that cannot handle, damaged and encrypted files, is left
// to pdfcpu if the file is small.
func openPDF(ctx context.Context, src *pdfSource) (*pdfDoc, error) {
	head, err := src.read(0, 1024)
	if err != nil {
		return nil, err
	}
	base := bytes.Index(head, []byte("%PDF-"))
	if base < 0 {
		return nil, errors.New("not a PDF file")
	}
	doc, err := openPDFLazily(ctx, src, int64(base))
	switch {
	case err == nil:
		return doc, nil
	case src.err != nil:
		return nil, src.err
	case src.size > pdfMaxWholeBytes:
		return emptyPDF(src), nil
	}
	return openWholePDF(ctx, src)
}

func emptyPDF(src *pdfSource) *pdfDoc {
	return &pdfDoc{
		src:   src,
		fetch: func(int) types.Object { return nil },
		close: func() {
			// Empty and lazy documents hold no whole-file decoding slot to release.
		},
	}
}

func openPDFLazily(ctx context.Context, src *pdfSource, base int64) (*pdfDoc, error) {
	doc := emptyPDF(src)
	doc.parse = func(text string) (types.Object, error) { return model.ParseObject(ctx, &text, 0) }
	x := &pdfXref{src: src, doc: doc, base: base}
	doc.fetch = x.object
	if err := x.load(); err != nil {
		return nil, err
	}
	if x.trailer["Encrypt"] != nil {
		return nil, errors.New("encrypted file")
	}
	doc.root, doc.info = x.trailer["Root"], x.trailer["Info"]
	catalog, ok := doc.resolve(doc.root).(types.Dict)
	if !ok {
		return nil, errPDFDamaged
	}
	_, ok = doc.resolve(catalog["Pages"]).(types.Dict)
	doc.resolve(doc.info)
	doc.resolve(catalog["Metadata"])
	if !ok || x.damaged {
		return nil, errPDFDamaged
	}
	return doc, nil
}

// pdfWholeSlot limits how many files are in memory at the same time.
var pdfWholeSlot = make(chan struct{}, 1)

// openWholePDF reads the file with pdfcpu, which repairs damaged files and decrypts
// the ones that open without a password.
func openWholePDF(parent context.Context, src *pdfSource) (*pdfDoc, error) {
	select {
	case pdfWholeSlot <- struct{}{}:
	case <-parent.Done():
		return nil, parent.Err()
	}
	opened := false
	defer func() { // also if pdfcpu panics
		if !opened {
			<-pdfWholeSlot
		}
	}()

	ctx, cancel := context.WithTimeout(parent, pdfMaxWholeTime)
	defer cancel()
	// pdfcpu does not look at the context everywhere, but it stops when it cannot read.
	timed := &pdfSource{cancelled: ctx.Err, r: src.r, size: src.size}

	// Unlike the default configuration, this one does not use the disk.
	conf := model.NewStatelessConfiguration()
	conf.Limits.MaxObjectBytes = pdfMaxObjectBytes
	conf.Limits.MaxDecodeBytes = pdfMaxDecoded
	conf.Limits.MaxObjectCount = 100_000
	conf.Limits.MaxXRefEntries = 100_000
	file, err := pdfcpu.Read(ctx, io.NewSectionReader(timed, 0, src.size), conf)
	if parent.Err() == nil && ctx.Err() != nil {
		return nil, fmt.Errorf("%w: it takes too long to repair", errPDFDamaged)
	}
	if timed.err != nil {
		return nil, timed.err
	}
	if errors.Is(err, pdfcpu.ErrWrongPassword) {
		return emptyPDF(src), nil
	}
	if err != nil {
		return nil, err
	}
	opened = true
	doc := &pdfDoc{src: src, close: func() { <-pdfWholeSlot }}
	if file.Root != nil {
		doc.root = *file.Root
	}
	if file.Info != nil {
		doc.info = *file.Info
	}
	doc.fetch = func(num int) types.Object {
		o, err := file.Dereference(*types.NewIndirectRef(num, 0))
		if err != nil {
			return nil
		}
		return o
	}
	return doc, nil
}

// resolve follows references. It returns nil if the object cannot be read.
func (d *pdfDoc) resolve(o types.Object) types.Object {
	for range pdfMaxRefs {
		ref, ok := o.(types.IndirectRef)
		if !ok {
			return o
		}
		o = d.fetch(ref.ObjectNumber.Value())
	}
	return nil
}

func (d *pdfDoc) integer(o types.Object) (int, bool) {
	n, ok := d.resolve(o).(types.Integer)
	return n.Value(), ok
}

func (d *pdfDoc) name(o types.Object) string {
	n, _ := d.resolve(o).(types.Name)
	return n.Value()
}

func (d *pdfDoc) text(o types.Object) string {
	s, err := types.StringOrHexLiteral(d.resolve(o))
	if err != nil {
		return ""
	}
	return *s
}

// numbers returns the items of an array, or nil if they are not n numbers.
func (d *pdfDoc) numbers(o types.Object, n int) []float64 {
	a, _ := d.resolve(o).(types.Array)
	if len(a) != n {
		return nil
	}
	list := make([]float64, n)
	for i, item := range a {
		switch v := d.resolve(item).(type) {
		case types.Integer:
			list[i] = float64(v.Value())
		case types.Float:
			list[i] = v.Value()
		default:
			return nil
		}
	}
	return list
}

// filters returns the filters of a stream with the parameters resolved.
func (d *pdfDoc) filters(sd types.StreamDict) []types.PDFFilter {
	names, ok := d.resolve(sd.Dict["Filter"]).(types.Array)
	if !ok {
		names = types.Array{sd.Dict["Filter"]}
	}
	parms, ok := d.resolve(sd.Dict["DecodeParms"]).(types.Array)
	if !ok {
		parms = types.Array{sd.Dict["DecodeParms"]}
	}
	var list []types.PDFFilter
	for i, n := range names {
		f := types.PDFFilter{Name: d.name(n)}
		if f.Name == "" {
			continue
		}
		if i < len(parms) {
			dict, _ := d.resolve(parms[i]).(types.Dict)
			f.DecodeParms = types.Dict{}
			for k, v := range dict {
				f.DecodeParms[k] = d.resolve(v)
			}
		}
		list = append(list, f)
	}
	return list
}

// raw returns a stream as it is in the file.
func (d *pdfDoc) raw(sd types.StreamDict) *io.SectionReader {
	if sd.Raw != nil { // read by pdfcpu
		return io.NewSectionReader(bytes.NewReader(sd.Raw), 0, int64(len(sd.Raw)))
	}
	length, ok := d.integer(sd.Dict["Length"])
	if !ok || !d.streamEndsAt(sd.StreamOffset, int64(length)) {
		length = d.findStreamEnd(sd.StreamOffset)
	}
	return io.NewSectionReader(d.src, sd.StreamOffset, int64(length))
}

func (d *pdfDoc) streamEndsAt(off, length int64) bool {
	if length < 0 || length > d.src.size-off {
		return false
	}
	tail, err := d.src.read(off+length, 20)
	return err == nil && bytes.HasPrefix(bytes.TrimLeft(tail, "\x00\t\n\f\r "), []byte("endstream"))
}

// findStreamEnd is for streams with a wrong length.
func (d *pdfDoc) findStreamEnd(off int64) int {
	data, err := d.src.read(off, pdfMaxDecoded)
	if err != nil {
		return 0
	}
	return max(bytes.Index(data, []byte("endstream")), 0)
}

// decode returns the content of a stream, or nil if it is broken or if it takes
// more than limit bytes, encoded or not. It also returns nil once the streams of the
// file add up to pdfMaxDecodedSum.
func (d *pdfDoc) decode(sd types.StreamDict, limit int64) []byte {
	if d.decoded >= pdfMaxDecodedSum {
		return nil
	}
	data := d.decodeStream(sd, limit)
	if data == nil {
		d.decoded += limit
	}
	d.decoded += int64(len(data))
	return data
}

func (d *pdfDoc) decodeStream(sd types.StreamDict, limit int64) []byte {
	raw := d.raw(sd)
	if raw.Size() > limit {
		return nil
	}
	data := make([]byte, raw.Size())
	if _, err := io.ReadFull(raw, data); err != nil {
		return nil
	}
	sd.Raw, sd.FilterPipeline = data, d.filters(sd)
	if len(sd.FilterPipeline) == 0 {
		return data
	}
	if err := sd.DecodeWithLimit(limit); err != nil {
		return nil
	}
	return sd.Content
}

// readObject parses the object at off, which must be number num. The stream of a
// stream object is not read.
func (d *pdfDoc) readObject(off int64, num int) (types.Object, error) {
	text, isStream, length, err := d.objectText(off)
	if err != nil {
		return nil, err
	}
	head, body, ok := bytes.Cut(text, []byte("obj"))
	fields := bytes.Fields(head)
	if !ok || len(fields) != 2 || string(fields[0]) != strconv.Itoa(num) {
		return nil, fmt.Errorf("object %d: %w", num, errPDFDamaged)
	}
	o, err := d.parse(string(body))
	if err != nil {
		return nil, err
	}
	if dict, ok := o.(types.Dict); ok && isStream {
		return types.StreamDict{Dict: dict, StreamOffset: off + length}, nil
	}
	return o, nil
}

// objectText returns the object at off up to its stream, if it has one, or up to
// its end. length is how far the start of the stream is from off.
func (d *pdfDoc) objectText(off int64) (text []byte, isStream bool, length int64, err error) {
	for n := int64(4 << 10); n <= pdfMaxObjectBytes; n *= 4 {
		buf, err := d.src.read(off, n)
		if err != nil {
			return nil, false, 0, err
		}
		end := bytes.Index(buf, []byte("endobj"))
		if i := pdfStreamKeyword(buf); i >= 0 && (end < 0 || i < end) {
			return buf[:i], true, pdfStreamStart(buf, i), nil
		}
		if end >= 0 {
			return buf[:end], false, 0, nil
		}
		if int64(len(buf)) < n {
			break
		}
	}
	return nil, false, 0, errPDFDamaged
}

// pdfStreamStart returns the position after the "stream" at i and its line end.
func pdfStreamStart(buf []byte, i int) int64 {
	start := i + len("stream")
	if bytes.HasPrefix(buf[start:], []byte("\r\n")) {
		return int64(start + 2)
	}
	return int64(start + 1)
}

// pdfStreamKeyword returns the position of the "stream" that follows a dictionary,
// or -1. The bytes of the line end must be in buf too.
func pdfStreamKeyword(buf []byte) int {
	const keyword = "stream"
	for from := 0; ; {
		i := bytes.Index(buf[from:], []byte(keyword))
		if i < 0 || from+i+len(keyword)+2 > len(buf) {
			return -1
		}
		i += from
		next := buf[i+len(keyword)]
		if (next == '\r' || next == '\n') && bytes.HasSuffix(bytes.TrimRight(buf[:i], "\x00\t\n\f\r "), []byte(">>")) {
			return i
		}
		from = i + len(keyword)
	}
}
