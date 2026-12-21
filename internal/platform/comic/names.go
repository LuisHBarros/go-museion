// Package comic reads pages in ZIP and RAR comics without extracting paths.
package comic

import (
	"cmp"
	"path"
	"strings"
)

// CleanName cleans the path of a file in a comic archive. It returns "" for files
// that are not part of the comic: hidden ones, those that macOS adds, and those
// outside the archive.
func CleanName(name string) string {
	name = strings.ReplaceAll(name, `\`, "/")
	if strings.HasSuffix(name, "/") {
		return ""
	}
	name = path.Clean(name)
	for part := range strings.SplitSeq(name, "/") {
		if strings.HasPrefix(part, ".") || part == "__MACOSX" {
			return ""
		}
	}
	return name
}

// IsImage reports whether name is a visible comic image.
func IsImage(name string) bool {
	switch strings.ToLower(path.Ext(CleanName(name))) {
	case ".jpg", ".jpeg", ".png", ".webp", ".gif":
		return true
	}
	return false
}

// ComparePages orders file names as a reader does: "2.jpg" before "10.jpg", in
// any case, and a folder before the ones whose names continue its own.
func ComparePages(a, b string) int {
	x, y := pageKey(a), pageKey(b)
	for x != "" && y != "" {
		nx, ny := digits(x), digits(y)
		if nx == "" || ny == "" {
			if x[0] != y[0] {
				return cmp.Compare(x[0], y[0])
			}
			x, y = x[1:], y[1:]
			continue
		}
		if c := compareDigits(nx, ny); c != 0 {
			return c
		}
		x, y = x[len(nx):], y[len(ny):]
	}
	return cmp.Or(cmp.Compare(len(x), len(y)), cmp.Compare(a, b))
}

func pageKey(name string) string {
	return strings.ReplaceAll(strings.ToLower(name), "/", "\x00")
}

// digits returns the digits that s begins with.
func digits(s string) string {
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return s[:i]
		}
	}
	return s
}

// compareDigits compares two numbers of any length.
func compareDigits(a, b string) int {
	a, b = strings.TrimLeft(a, "0"), strings.TrimLeft(b, "0")
	return cmp.Or(cmp.Compare(len(a), len(b)), cmp.Compare(a, b))
}

// NaturalLess reports whether a comes before b in reading order.
func NaturalLess(a, b string) bool { return ComparePages(a, b) < 0 }
