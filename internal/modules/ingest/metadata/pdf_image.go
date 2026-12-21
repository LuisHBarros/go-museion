package metadata

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"io"

	"github.com/pdfcpu/pdfcpu/pkg/filter"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

const (
	pdfMaxPixels = 40_000_000
	// Images stored as plain pixels are scaled down to this while they are read.
	pdfCoverWidth  = 1200
	pdfCoverHeight = 1800
)

// encodeImage returns an image as a JPEG file, or nil if it is of a kind that is
// not supported: CMYK and other print colours, JPEG 2000 and JBIG2.
func (d *pdfDoc) encodeImage(img pdfImage) []byte {
	palette, ok := d.colors(img.Dict["ColorSpace"])
	if !ok {
		return nil
	}
	filters := d.filters(img.StreamDict)
	if n := len(filters); n > 0 && filters[n-1].Name == filter.DCT {
		return d.passJPEG(img, n)
	}
	bits, ok := d.integer(img.Dict["BitsPerComponent"])
	if !ok && len(filters) > 0 && filters[len(filters)-1].Name == filter.CCITTFax {
		bits = 1
	}
	inverted, ok := d.inverted(img.Dict["Decode"])
	if indexes := d.numbers(img.Dict["Decode"], 2); palette.kind == "Indexed" && indexes != nil {
		ok = indexes[0] == 0 && indexes[1] == float64(int(1)<<min(max(bits, 0), 8)-1) // the default
	}
	if !ok || inverted && palette.kind != "Gray" {
		return nil
	}
	p := pdfPixels{width: img.width, height: img.height, bits: bits, inverted: inverted, palette: palette}
	if !p.supported() {
		return nil
	}
	rows := d.pixelRows(img.StreamDict, filters, &p)
	if rows == nil {
		return nil
	}
	return p.encode(rows)
}

// passJPEG returns a JPEG image as it is in the file. Another filter around it is
// rare, but allowed.
func (d *pdfDoc) passJPEG(img pdfImage, filters int) []byte {
	if inverted, ok := d.inverted(img.Dict["Decode"]); inverted || !ok {
		return nil
	}
	raw := d.raw(img.StreamDict)
	if filters == 1 && !pdfUsableJPEG(raw) { // before it is loaded
		return nil
	}
	data := d.decode(img.StreamDict, maxCoverBytes)
	if data == nil || !pdfUsableJPEG(bytes.NewReader(data)) {
		return nil
	}
	return data
}

func pdfUsableJPEG(r io.Reader) bool {
	cfg, err := jpeg.DecodeConfig(r)
	return err == nil && cfg.ColorModel != color.CMYKModel &&
		cfg.Width > 0 && cfg.Height > 0 && cfg.Width <= pdfMaxPixels/cfg.Height
}

// inverted reads the Decode array. ok is false if it does anything else than
// keeping or inverting the colours.
func (d *pdfDoc) inverted(o types.Object) (inverted, ok bool) {
	a, isArray := d.resolve(o).(types.Array)
	if !isArray {
		return false, true
	}
	values := d.numbers(a, len(a))
	if len(values) < 2 || len(values)%2 != 0 {
		return false, false
	}
	for i := 0; i < len(values); i += 2 {
		low, high := values[i], values[i+1]
		if low+high != 1 || low*high != 0 || low != values[0] {
			return false, false
		}
	}
	return values[0] == 1, true
}

// pdfPalette is a colour space: Gray, RGB, or Indexed with the colours it has.
type pdfPalette struct {
	kind   string
	colors []color.RGBA
}

func (d *pdfDoc) colors(o types.Object) (pdfPalette, bool) {
	o = d.resolve(o)
	a, _ := o.(types.Array)
	if len(a) > 0 {
		o = a[0]
	}
	switch name := d.name(o); {
	case name == "DeviceGray" || name == "CalGray":
		return pdfPalette{kind: "Gray"}, true
	case name == "DeviceRGB" || name == "CalRGB":
		return pdfPalette{kind: "RGB"}, true
	case name == "ICCBased" && len(a) == 2:
		profile, _ := d.resolve(a[1]).(types.StreamDict)
		n, _ := d.integer(profile.Dict["N"])
		kind := map[int]string{1: "Gray", 3: "RGB"}[n]
		return pdfPalette{kind: kind}, kind != ""
	case name == "Indexed" && len(a) == 4:
		return d.indexed(a)
	}
	return pdfPalette{}, false
}

func (d *pdfDoc) indexed(a types.Array) (pdfPalette, bool) {
	// The base is looked at by name or as an ICC profile, never as another palette.
	base := d.resolve(a[1])
	if inner, ok := base.(types.Array); ok && (len(inner) == 0 || d.name(inner[0]) == "Indexed") {
		return pdfPalette{}, false
	}
	kind, ok := d.colors(base)
	if !ok {
		return pdfPalette{}, false
	}
	var table []byte
	switch t := d.resolve(a[3]).(type) {
	case types.StreamDict:
		table = d.decode(t, 64<<10)
	case types.StringLiteral:
		table, _ = types.Unescape(t.Value())
	case types.HexLiteral:
		table, _ = t.Bytes()
	}
	p := pdfPalette{kind: "Indexed"}
	size := 3
	if kind.kind == "Gray" {
		size = 1
	}
	for ; len(table) >= size && len(p.colors) < 256; table = table[size:] {
		p.colors = append(p.colors, color.RGBA{R: table[0], G: table[size/2], B: table[size-1], A: 255})
	}
	return p, len(p.colors) > 0
}

// pdfPixels describes an image that is stored as rows of pixels.
type pdfPixels struct {
	width, height, bits int
	inverted            bool
	palette             pdfPalette
}

func (p *pdfPixels) supported() bool {
	switch p.bits {
	case 1, 2, 4:
		return p.palette.kind != "RGB"
	case 8:
		return true
	}
	return false
}

func (p *pdfPixels) components() int {
	if p.palette.kind == "RGB" {
		return 3
	}
	return 1
}

func (p *pdfPixels) rowSize() int { return (p.width*p.bits*p.components() + 7) / 8 }

// pixelRows returns a reader of the pixels, or nil. Deflate, the usual filter, is
// read as a stream since the pixels can take more than 100 MB.
func (d *pdfDoc) pixelRows(sd types.StreamDict, filters []types.PDFFilter, p *pdfPixels) io.Reader {
	if len(filters) == 0 {
		return bufio.NewReader(d.raw(sd))
	}
	if len(filters) > 1 || filters[0].Name != filter.Flate {
		data := d.decode(sd, pdfMaxDecoded)
		if data == nil {
			return nil
		}
		return bytes.NewReader(data)
	}
	parm := func(name string, missing int) int {
		if n, ok := filters[0].DecodeParms[name].(types.Integer); ok {
			return n.Value()
		}
		return missing
	}
	predictor := parm("Predictor", 1)
	if predictor != 1 &&
		(parm("Columns", 1) != p.width || parm("Colors", 1) != p.components() || parm("BitsPerComponent", 8) != p.bits) {
		return nil
	}
	zr, err := zlib.NewReader(bufio.NewReader(d.raw(sd)))
	if err != nil {
		return nil
	}
	return p.undoPredictor(zr, predictor)
}

// undoPredictor returns a reader of the pixels in r, or nil if the predictor is not
// supported. Predictor 1 means that there is none.
func (p *pdfPixels) undoPredictor(r io.Reader, predictor int) io.Reader {
	step := max(p.components()*p.bits/8, 1)
	switch {
	case predictor == 1:
		return r
	case predictor >= 10:
		return &pdfPNGReader{r: r, step: step, row: make([]byte, p.rowSize()), last: make([]byte, p.rowSize())}
	case predictor == 2 && p.bits == 8:
		return &pdfTIFFReader{r: r, step: step, row: make([]byte, p.rowSize())}
	}
	return nil
}

// pdfTIFFReader undoes TIFF predictor 2. Read must be called with whole rows.
type pdfTIFFReader struct {
	r    io.Reader
	step int
	row  []byte
}

func (t *pdfTIFFReader) Read(p []byte) (int, error) {
	if _, err := io.ReadFull(t.r, t.row); err != nil {
		return 0, err
	}
	for i := t.step; i < len(t.row); i++ {
		t.row[i] += t.row[i-t.step]
	}
	return copy(p, t.row), nil
}

// pdfPNGReader undoes the PNG predictors. Read must be called with whole rows.
type pdfPNGReader struct {
	r         io.Reader
	step      int
	row, last []byte
}

func (t *pdfPNGReader) Read(p []byte) (int, error) {
	t.row, t.last = t.last, t.row
	var kind [1]byte
	if _, err := io.ReadFull(t.r, kind[:]); err != nil {
		return 0, err
	}
	if _, err := io.ReadFull(t.r, t.row); err != nil {
		return 0, err
	}
	if kind[0] > 4 {
		return 0, errors.New("unknown PNG filter")
	}
	for i := range t.row {
		var left, corner byte
		if i >= t.step {
			left, corner = t.row[i-t.step], t.last[i-t.step]
		}
		t.row[i] += pdfPredict(kind[0], left, t.last[i], corner)
	}
	return copy(p, t.row), nil
}

func pdfPredict(kind, left, up, corner byte) byte {
	switch kind {
	case 1:
		return left
	case 2:
		return up
	case 3:
		return left&up + (left^up)/2 // the average, without overflow
	case 4:
		return pdfPaeth(left, up, corner)
	}
	return 0
}

// pdfPaeth returns the neighbour that is closest to left + up - corner.
func pdfPaeth(left, up, corner byte) byte {
	estimate := int(left) + int(up) - int(corner)
	distance := func(b byte) int { return max(estimate-int(b), int(b)-estimate) }
	switch l, u, c := distance(left), distance(up), distance(corner); {
	case l <= u && l <= c:
		return left
	case u <= c:
		return up
	}
	return corner
}

// encode reads the rows and returns them as a JPEG file. Each pixel is the average
// of a square of scale by scale.
func (p *pdfPixels) encode(rows io.Reader) []byte {
	scale := max(1, (p.width+pdfCoverWidth-1)/pdfCoverWidth, (p.height+pdfCoverHeight-1)/pdfCoverHeight)
	out := image.NewRGBA(image.Rect(0, 0, p.width/scale, p.height/scale))
	width := out.Rect.Dx()
	if width == 0 || out.Rect.Dy() == 0 {
		return nil
	}
	row := make([]byte, p.rowSize())
	sums := make([]int, 3*width)
	for y := range out.Rect.Dy() {
		clear(sums)
		for range scale {
			if _, err := io.ReadFull(rows, row); err != nil || !p.addRow(sums, row, scale) {
				return nil
			}
		}
		line := out.Pix[y*out.Stride:]
		for x := range width {
			for c := range 3 {
				line[4*x+c] = byte(sums[3*x+c] / (scale * scale) & 0xFF)
			}
			line[4*x+3] = 255
		}
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, out, &jpeg.Options{Quality: 90}); err != nil {
		return nil
	}
	return b.Bytes()
}

// addRow adds the colours of a row to the sums. It fails on a colour that is not
// in the palette.
func (p *pdfPixels) addRow(sums []int, row []byte, scale int) bool {
	for x := range len(sums) / 3 * scale {
		c, ok := p.colorAt(row, x)
		if !ok {
			return false
		}
		sum := sums[x/scale*3:]
		sum[0] += int(c.R)
		sum[1] += int(c.G)
		sum[2] += int(c.B)
	}
	return true
}

func (p *pdfPixels) colorAt(row []byte, x int) (color.RGBA, bool) {
	if p.palette.kind == "RGB" {
		return color.RGBA{R: row[3*x], G: row[3*x+1], B: row[3*x+2]}, true
	}
	bit := x * p.bits
	most := 1<<p.bits - 1
	v := int(row[bit/8]) >> (8 - p.bits - bit%8) & most
	if p.palette.kind == "Indexed" {
		if v >= len(p.palette.colors) {
			return color.RGBA{}, false
		}
		return p.palette.colors[v], true
	}
	if p.inverted {
		v = most - v
	}
	gray := byte(v * 255 / most & 0xFF)
	return color.RGBA{R: gray, G: gray, B: gray}, true
}
