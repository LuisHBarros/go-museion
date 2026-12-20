package metadata

import (
	"bytes"
	"cmp"
	"math"
	"slices"
	"strconv"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

const (
	pdfMaxPageNodes  = 1000 // page tree nodes looked at to find page 1
	pdfMaxPageDepth  = 50
	pdfMaxXObjects   = 200 // images and forms drawn
	pdfMaxFormDepth  = 5
	pdfMaxStateDepth = 256 // of q operators
	pdfMinCoverage   = 0.6 // part of the page that a cover fills
	pdfMinCoverSide  = 200 // pixels
)

// pdfMatrix is [a b c d e f]: x' = ax + cy + e, y' = bx + dy + f.
type pdfMatrix [6]float64

// mul returns the transformation that does m first and then n.
func (m pdfMatrix) mul(n pdfMatrix) pdfMatrix {
	return pdfMatrix{
		m[0]*n[0] + m[1]*n[2], m[0]*n[1] + m[1]*n[3],
		m[2]*n[0] + m[3]*n[2], m[2]*n[1] + m[3]*n[3],
		m[4]*n[0] + m[5]*n[2] + n[4], m[4]*n[1] + m[5]*n[3] + n[5],
	}
}

// pdfRotations has the clockwise rotations that a page can have, by degrees.
var pdfRotations = map[int]pdfMatrix{
	0:   {1, 0, 0, 1, 0, 0},
	90:  {0, -1, 1, 0, 0, 0},
	180: {-1, 0, 0, -1, 0, 0},
	270: {0, 1, -1, 0, 0, 0},
}

// pdfPage has the entries of a page, its inherited ones included.
type pdfPage struct {
	types.Dict
	box    [4]float64 // x0, y0, x1, y1 with x0 < x1 and y0 < y1
	rotate pdfMatrix
}

// cover returns the largest image that fills page 1, if there is one.
func (d *pdfDoc) cover() (cover []byte) {
	defer func() {
		if recover() != nil { // the rest of the metadata is still good
			cover = nil
		}
	}()
	page, ok := d.firstPage()
	if !ok {
		return nil
	}
	s := pdfScanner{doc: d, page: page, budget: pdfMaxDecoded}
	resources, _ := d.resolve(page.Dict["Resources"]).(types.Dict)
	s.scan(s.pageContent(), resources, pdfRotations[0], 0)
	// In scans with layers the images with a mask are the text.
	slices.SortStableFunc(s.images, func(a, b pdfImage) int {
		if a.masked != b.masked {
			if a.masked {
				return 1
			}
			return -1
		}
		return cmp.Compare(b.width*b.height, a.width*a.height)
	})
	for _, img := range s.images {
		if data := d.encodeImage(img); data != nil {
			return data
		}
	}
	return nil
}

func (d *pdfDoc) firstPage() (pdfPage, bool) {
	catalog, _ := d.resolve(d.root).(types.Dict)
	nodes := 0
	dict := d.firstLeaf(catalog["Pages"], types.Dict{}, 0, &nodes)
	if dict == nil {
		return pdfPage{}, false
	}
	page := pdfPage{Dict: dict}
	box := d.numbers(dict["CropBox"], 4)
	if box == nil {
		box = d.numbers(dict["MediaBox"], 4)
	}
	if box == nil {
		box = []float64{0, 0, 612, 792}
	}
	page.box = [4]float64{min(box[0], box[2]), min(box[1], box[3]), max(box[0], box[2]), max(box[1], box[3])}
	degrees, _ := d.integer(dict["Rotate"])
	page.rotate, _ = pdfRotations[(degrees%360+360)%360]
	return page, true
}

// firstLeaf walks down the page tree to the first page. inherited has the entries
// that a page takes from the nodes above it.
func (d *pdfDoc) firstLeaf(o types.Object, inherited types.Dict, depth int, nodes *int) types.Dict {
	*nodes++
	node, ok := d.resolve(o).(types.Dict)
	if !ok || depth > pdfMaxPageDepth || *nodes > pdfMaxPageNodes {
		return nil
	}
	entries := types.Dict{}
	for _, key := range []string{"Resources", "MediaBox", "CropBox", "Rotate"} {
		if entries[key] = node[key]; entries[key] == nil {
			entries[key] = inherited[key]
		}
	}
	kids, ok := d.resolve(node["Kids"]).(types.Array)
	if !ok {
		entries["Contents"] = node["Contents"]
		return entries
	}
	for _, kid := range kids {
		if page := d.firstLeaf(kid, entries, depth+1, nodes); page != nil || *nodes > pdfMaxPageNodes {
			return page
		}
	}
	return nil
}

// pdfImage is an image that is drawn on most of the page.
type pdfImage struct {
	types.StreamDict
	width, height int
	masked        bool
}

// pdfScanner runs a page's content far enough to know where the images go.
type pdfScanner struct {
	doc    *pdfDoc
	page   pdfPage
	images []pdfImage
	budget int64 // bytes of content left to read
	drawn  int
}

func (s *pdfScanner) load(o types.Object) []byte {
	sd, ok := s.doc.resolve(o).(types.StreamDict)
	if !ok {
		return nil
	}
	data := s.doc.decode(sd, s.budget)
	s.budget -= int64(len(data))
	return data
}

func (s *pdfScanner) pageContent() []byte {
	contents := s.doc.resolve(s.page.Dict["Contents"])
	parts, ok := contents.(types.Array)
	if !ok {
		return s.load(contents)
	}
	var all []byte
	for _, p := range parts {
		all = append(append(all, s.load(p)...), '\n')
		if s.budget--; s.budget <= 0 {
			break
		}
	}
	return all
}

// scan follows the operators that move and draw images.
func (s *pdfScanner) scan(content []byte, resources types.Dict, ctm pdfMatrix, depth int) {
	xobjects, _ := s.doc.resolve(resources["XObject"]).(types.Dict)
	lex := pdfLexer{data: content}
	var stack []pdfMatrix
	for {
		op, ok := lex.next()
		if !ok || s.drawn > pdfMaxXObjects {
			return
		}
		switch op {
		case "q":
			if len(stack) == pdfMaxStateDepth {
				return
			}
			stack = append(stack, ctm)
		case "Q":
			if n := len(stack); n > 0 {
				ctm, stack = stack[n-1], stack[:n-1]
			}
		case "cm":
			ctm = lex.operands.mul(ctm)
		case "Do":
			s.draw(xobjects[lex.name], ctm, depth)
		}
	}
}

func (s *pdfScanner) draw(o types.Object, ctm pdfMatrix, depth int) {
	s.drawn++
	sd, ok := s.doc.resolve(o).(types.StreamDict)
	if !ok {
		return
	}
	switch s.doc.name(sd.Dict["Subtype"]) {
	case "Image":
		s.addImage(sd, ctm)
	case "Form":
		if depth == pdfMaxFormDepth {
			return
		}
		if m := s.doc.numbers(sd.Dict["Matrix"], 6); m != nil {
			ctm = pdfMatrix(m).mul(ctm)
		}
		resources, _ := s.doc.resolve(sd.Dict["Resources"]).(types.Dict)
		s.scan(s.load(sd), resources, ctm, depth+1)
	}
}

func (s *pdfScanner) addImage(sd types.StreamDict, ctm pdfMatrix) {
	width, _ := s.doc.integer(sd.Dict["Width"])
	height, _ := s.doc.integer(sd.Dict["Height"])
	if width < pdfMinCoverSide || height < pdfMinCoverSide || width > pdfMaxPixels/height {
		return
	}
	if isMask, _ := s.doc.resolve(sd.Dict["ImageMask"]).(types.Boolean); isMask.Value() {
		return
	}
	if !ctm.mul(s.page.rotate).upright() || s.page.coverage(ctm) < pdfMinCoverage {
		return
	}
	masked := sd.Dict["SMask"] != nil || sd.Dict["Mask"] != nil
	s.images = append(s.images, pdfImage{StreamDict: sd, width: width, height: height, masked: masked})
}

// upright tells if an image drawn with m is neither turned nor mirrored, apart
// from the slight angle of a straightened scan.
func (m pdfMatrix) upright() bool {
	return m[0] > 0 && m[3] > 0 && math.Abs(m[1]) < m[0]/10 && math.Abs(m[2]) < m[3]/10
}

// coverage returns the part of the page under an image. An image is drawn on the
// unit square, transformed by ctm.
func (p *pdfPage) coverage(ctm pdfMatrix) float64 {
	x0, x1 := ctm[4]+min(0, ctm[0], ctm[2], ctm[0]+ctm[2]), ctm[4]+max(0, ctm[0], ctm[2], ctm[0]+ctm[2])
	y0, y1 := ctm[5]+min(0, ctm[1], ctm[3], ctm[1]+ctm[3]), ctm[5]+max(0, ctm[1], ctm[3], ctm[1]+ctm[3])
	w := min(x1, p.box[2]) - max(x0, p.box[0])
	h := min(y1, p.box[3]) - max(y0, p.box[1])
	area := (p.box[2] - p.box[0]) * (p.box[3] - p.box[1])
	if w <= 0 || h <= 0 || area <= 0 {
		return 0
	}
	return w * h / area
}

// pdfLexer splits page content into operators. Of the operands it only keeps the
// last six numbers and the last name.
type pdfLexer struct {
	data     []byte
	pos      int
	operands pdfMatrix
	name     string
}

const (
	pdfSpaces     = "\x00\t\n\f\r "
	pdfDelimiters = "()<>[]{}/%"
)

// next returns the next operator.
func (l *pdfLexer) next() (op string, ok bool) {
	l.operands, l.name = pdfMatrix{}, ""
	for l.pos < len(l.data) {
		c := l.data[l.pos]
		switch {
		case c == '(':
			l.skipString()
		case c == '%':
			l.skipPast("\n", "\r")
		case c == '<' && !bytes.HasPrefix(l.data[l.pos:], []byte("<<")):
			l.skipPast(">")
		case c == '<':
			l.pos += 2
		case c == '/':
			l.pos++
			l.name, _ = types.DecodeName(l.word())
		case bytes.IndexByte([]byte(pdfSpaces+pdfDelimiters), c) >= 0:
			l.pos++
		default:
			word := l.word()
			if number, err := strconv.ParseFloat(word, 64); err == nil {
				copy(l.operands[:], l.operands[1:])
				l.operands[5] = number
				continue
			}
			if word != "BI" {
				return word, true
			}
			l.skipInlineImage()
		}
	}
	return "", false
}

// word returns the bytes up to a space or a delimiter.
func (l *pdfLexer) word() string {
	rest := l.data[l.pos:]
	n := bytes.IndexAny(rest, pdfSpaces+pdfDelimiters)
	if n < 0 {
		n = len(rest)
	}
	l.pos += n
	return string(rest[:n])
}

func (l *pdfLexer) skipPast(ends ...string) {
	end := len(l.data)
	for _, e := range ends {
		if i := bytes.Index(l.data[l.pos:end], []byte(e)); i >= 0 {
			end = l.pos + i + len(e)
		}
	}
	l.pos = end
}

func (l *pdfLexer) skipString() {
	depth := 0
	for ; l.pos < len(l.data); l.pos++ {
		switch l.data[l.pos] {
		case '\\':
			l.pos++
		case '(':
			depth++
		case ')':
			if depth--; depth == 0 {
				l.pos++
				return
			}
		}
	}
}

// skipInlineImage goes to the first EI that stands on its own.
func (l *pdfLexer) skipInlineImage() {
	l.skipPast("ID")
	for l.pos < len(l.data) {
		l.skipPast("EI")
		before, after := l.pos-3, l.pos
		if bytes.IndexByte([]byte(pdfSpaces), l.data[before]) >= 0 &&
			(after == len(l.data) || bytes.IndexByte([]byte(pdfSpaces), l.data[after]) >= 0) {
			return
		}
	}
}
