package metadata

import (
	"context"
	"encoding/binary"
	"hash/crc32"
	"strings"
	"testing"
)

const (
	rar4Sig = "Rar!\x1a\x07\x00"
	rar5Sig = "Rar!\x1a\x07\x01\x00"
)

// rar4Block is a RAR 4 block. body starts after the header size field.
func rar4Block(kind byte, flags uint16, body []byte) []byte {
	b := []byte{0, 0, kind}
	b = binary.LittleEndian.AppendUint16(b, flags)
	b = binary.LittleEndian.AppendUint16(b, uint16(7+len(body)))
	b = append(b, body...)
	binary.LittleEndian.PutUint16(b, uint16(crc32.ChecksumIEEE(b[2:])))
	return b
}

// rar4File is the header of a stored file of size bytes.
func rar4File(name string, flags uint16, size, crc uint32) []byte {
	b := binary.LittleEndian.AppendUint32(nil, size) // packed
	b = binary.LittleEndian.AppendUint32(b, size)    // unpacked
	b = append(b, 3)                                 // Unix
	b = binary.LittleEndian.AppendUint32(b, crc)
	b = binary.LittleEndian.AppendUint32(b, 0) // time
	b = append(b, 20, 0x30)                    // version, stored
	b = binary.LittleEndian.AppendUint16(b, uint16(len(name)))
	b = binary.LittleEndian.AppendUint32(b, 0o644)
	return rar4Block(0x74, 0x8000|flags, append(b, name...))
}

func rar4Archive(archiveFlags, fileFlags uint16, entries ...entry) []byte {
	b := append([]byte(rar4Sig), rar4Block(0x73, archiveFlags, make([]byte, 6))...)
	for _, e := range entries {
		flags := fileFlags
		if strings.HasSuffix(e.name, "/") {
			flags |= 0xe0
		}
		b = append(b, rar4File(strings.TrimSuffix(e.name, "/"), flags, uint32(len(e.body)), crc32.ChecksumIEEE([]byte(e.body)))...)
		b = append(b, e.body...)
	}
	return append(b, rar4Block(0x7b, 0x4000, nil)...)
}

func rar4Of(entries ...entry) []byte { return rar4Archive(0, 0, entries...) }

// rar5Block is a RAR 5 block: the fields after the header size.
func rar5Block(fields []byte) []byte {
	b := append(binary.AppendUvarint(nil, uint64(len(fields))), fields...)
	return append(binary.LittleEndian.AppendUint32(nil, crc32.ChecksumIEEE(b)), b...)
}

// rar5File is a file whose header claims any sizes and compression.
func rar5File(name string, packed, unpacked, compression uint64, body string) []byte {
	var b []byte
	for _, v := range []uint64{2, 2, packed, 0, unpacked, 0, compression, 1, uint64(len(name))} {
		b = binary.AppendUvarint(b, v)
	}
	return append(rar5Block(append(b, name...)), body...)
}

func rar5Of(files ...[]byte) []byte {
	b := append([]byte(rar5Sig), rar5Block([]byte{1, 0, 0})...)
	for _, f := range files {
		b = append(b, f...)
	}
	return append(b, rar5Block([]byte{5, 0, 0})...)
}

func rar5Stored(name, body string) []byte {
	return rar5File(name, uint64(len(body)), uint64(len(body)), 0, body)
}

func TestCBR(t *testing.T) {
	entries := []entry{{"10.jpg", "ten"}, {"2.jpg", "two"}, {"ComicInfo.xml", testComicInfo}, {`sub\1.jpg`, "sub"}}
	archives := map[string][]byte{
		"RAR 4": rar4Of(entries...),
		"solid": rar4Archive(0x08, 0x10, entries...),
		"RAR 5": rar5Of(rar5Stored("10.jpg", "ten"), rar5Stored("2.jpg", "two"), rar5Stored("ComicInfo.xml", testComicInfo)),
	}
	for name, data := range archives {
		t.Run(name, func(t *testing.T) {
			checkMetadata(t, mustParse(t, CBR{}, data), comicMetadata("two"))
		})
	}
}

func TestCBREncrypted(t *testing.T) {
	checkMetadata(t, mustParse(t, CBR{}, rar4Archive(0, 0x04, entry{"1.jpg", "1"}, entry{"ComicInfo.xml", testComicInfo})), Metadata{})
	data := string(rar4Archive(0x80, 0, entry{"1.jpg", "1"}))
	if _, err := (CBR{}).Parse(context.Background(), strings.NewReader(data), int64(len(data))); err == nil {
		t.Error("encrypted headers: no error")
	}
}

func TestCBRNotARAR(t *testing.T) {
	if _, err := (CBR{}).Parse(context.Background(), strings.NewReader("not a rar"), 9); err == nil {
		t.Error("no error")
	}
}

func TestCBRDamaged(t *testing.T) {
	good := rar5Stored("2.jpg", "two")
	tests := []struct {
		name string
		data []byte
		want string
	}{
		{"wrong checksum", func() []byte {
			b := rar4Of(entry{"1.jpg", "one"}, entry{"2.jpg", "two"})
			return []byte(strings.Replace(string(b), "one", "ONE", 1))
		}(), "two"},
		{"no end", rar4Of(entry{"2.jpg", "two"})[:len(rar4Of(entry{"2.jpg", "two"}))-10], ""},
		{"huge dictionary", rar5Of(good, rar5File("1.jpg", 4, 1<<40, 1<<7|15<<10, "\x00\x00\x00\x00")), "two"},
		{"negative size", rar5Of(good, rar5File("1.jpg", 1<<63+5, 100, 0, "")), "two"},
		{"garbage compressed data", rar5Of(good, rar5File("1.jpg", 4, 100, 1<<7, "\xff\xff\xff\xff")), "two"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			checkMemory(t, 4<<20, func() {
				if m := mustParse(t, CBR{}, tt.data); string(m.Cover) != tt.want {
					t.Errorf("Cover = %q, want %q", m.Cover, tt.want)
				}
			})
		})
	}
}

func TestCBRTooLarge(t *testing.T) {
	data := rar4Of(
		entry{"1.jpg", strings.Repeat("a", maxCoverBytes+1)},
		entry{"2.jpg", "two"},
		entry{"ComicInfo.xml", "<ComicInfo><Title>T</Title>" + strings.Repeat(" ", 5<<20) + "</ComicInfo>"},
	)
	checkMemory(t, 8<<20, func() {
		checkMetadata(t, mustParse(t, CBR{}, data), Metadata{Title: "T", Cover: []byte("two")})
	})
}

func TestCBRManyEntries(t *testing.T) {
	entries := make([]entry, maxArchiveEntries, maxArchiveEntries+1)
	for i := range entries {
		entries[i].name = "x.txt"
	}
	if m := mustParse(t, CBR{}, rar4Of(append(entries, entry{"1.jpg", "1"})...)); m.Cover != nil {
		t.Error("read past maxArchiveEntries")
	}
}

func TestCBRLargeFile(t *testing.T) {
	const gap = 500 << 20
	all := rar4Of(entry{"9.jpg", "nine"})
	start := len(rar4Sig) + 13
	head := append([]byte(nil), all[:start]...)
	g := &gapReader{head: append(head, rar4File("1.jpg", 0, gap, 0)...), gap: gap, tail: all[start:]}
	checkMemory(t, 2<<20, func() {
		m, err := CBR{}.Parse(context.Background(), g, g.size())
		if err != nil || string(m.Cover) != "nine" {
			t.Errorf("Parse = %+v, %v", m, err)
		}
	})
}

func TestCBRCanceled(t *testing.T) { checkCanceled(t, CBR{}, rar4Of(entry{"1.jpg", "1"})) }

func TestCBRTruncated(t *testing.T) {
	checkTruncated(t, CBR{}, rar4Of(entry{"1.jpg", "1"}, entry{"ComicInfo.xml", testComicInfo}))
	checkTruncated(t, CBR{}, rar5Of(rar5Stored("1.jpg", "1"), rar5Stored("ComicInfo.xml", testComicInfo)))
	all := rar5Of(rar5Stored("1.jpg", "one"), rar5Stored("2.jpg", "two"))
	if m := mustParse(t, CBR{}, all[:len(all)-12]); string(m.Cover) != "one" {
		t.Errorf("Cover = %q, want one", m.Cover)
	}
}

func FuzzCBR(f *testing.F) {
	f.Add(rar4Of(entry{"1.jpg", "1"}, entry{"ComicInfo.xml", testComicInfo}))
	f.Add(rar5Of(rar5Stored("1.jpg", "1"), rar5File("0.jpg", 4, 100, 1<<7, "\xc0\x9a\x00\x00")))
	fuzzParser(f, CBR{})
}

func TestCBRReadError(t *testing.T) {
	checkReadError(t, CBR{}, rar4Of(entry{"1.jpg", strings.Repeat("1", 9000)}, entry{"ComicInfo.xml", testComicInfo}))
}
