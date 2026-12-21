package comic

import (
	"errors"
	"io"
	"testing"
)

type repeatByte struct{}

func (repeatByte) Read(p []byte) (int, error) { return len(p), nil }

func TestReadPageLimit(t *testing.T) {
	if data, err := ReadPage(io.LimitReader(repeatByte{}, (50<<20)+1)); !errors.Is(err, ErrLimit) || data != nil {
		t.Fatal(len(data), err)
	}
}

func TestNames(t *testing.T) {
	if !IsImage("a.GIF") || IsImage("a/.hidden/b.jpeg") || IsImage("Thumbs.db") || !NaturalLess("p2.jpg", "p10.jpg") {
		t.Fatal("image order or filtering")
	}
}
