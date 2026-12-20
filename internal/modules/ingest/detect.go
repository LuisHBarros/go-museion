// Package ingest turns files into books.
package ingest

import (
	"bytes"
	"encoding/binary"
	"path/filepath"
	"strings"
)

// Book formats, as stored in the catalog.
const (
	formatEPUB = "epub"
	formatPDF  = "pdf"
	formatCBZ  = "cbz"
	formatCBR  = "cbr"
)

const (
	zipMagic  = "PK\x03\x04"
	rar4Magic = "Rar!\x1a\x07\x00"
	rar5Magic = "Rar!\x1a\x07\x01\x00"
	pdfMagic  = "%PDF-"
)

// detect returns the format of a file from its first bytes (512 are enough) and,
// where those are ambiguous, from the extension of its name.
func detect(head []byte, name string) (format string, ok bool) {
	ext := strings.ToLower(filepath.Ext(name))
	switch {
	case hasMagic(head, zipMagic):
		return detectInZip(head, ext)
	case hasMagic(head, rar4Magic), hasMagic(head, rar5Magic):
		if isComicExt(ext) {
			return formatCBR, true
		}
		return "", false
	case bytes.Contains(head, []byte(pdfMagic)): // readers accept junk before it
		return formatPDF, true
	}
	return "", false
}

func hasMagic(head []byte, magic string) bool {
	return bytes.HasPrefix(head, []byte(magic))
}

// detectInZip tells EPUBs and comics from the many other formats that are zips.
func detectInZip(head []byte, ext string) (format string, ok bool) {
	switch {
	case isEPUBHead(head), ext == ".epub":
		return formatEPUB, true
	case isComicExt(ext):
		return formatCBZ, true
	}
	return "", false
}

// isEPUBHead reports whether the first entry of the zip is the uncompressed
// "mimetype" that the EPUB standard asks for.
func isEPUBHead(head []byte) bool {
	const headerSize = 30 // of a local file header, before the name
	if len(head) < headerSize {
		return false
	}
	method := binary.LittleEndian.Uint16(head[8:])
	nameEnd := headerSize + int(binary.LittleEndian.Uint16(head[26:]))
	dataStart := nameEnd + int(binary.LittleEndian.Uint16(head[28:]))
	if method != 0 || dataStart > len(head) {
		return false
	}
	return string(head[headerSize:nameEnd]) == "mimetype" &&
		hasMagic(head[dataStart:], "application/epub+zip")
}

// isComicExt reports whether files with the lowercase extension are comics. The
// archive type is not trusted: many .cbr files are zips and the reverse.
func isComicExt(ext string) bool {
	switch ext {
	case ".cbz", ".cbr", ".zip", ".rar":
		return true
	}
	return false
}
