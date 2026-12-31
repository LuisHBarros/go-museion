package installer

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
)

// exactVersion is a version of semver.org, without build metadata: an image tag cannot
// have a +.
var exactVersion = regexp.MustCompile(`^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)` +
	`(?:-((?:0|[1-9]\d*|\d*[A-Za-z-][0-9A-Za-z-]*)(?:\.(?:0|[1-9]\d*|\d*[A-Za-z-][0-9A-Za-z-]*))*))?$`)

// release is an exact version, such as 1.4.0 or 1.0.0-rc.1.
type release struct {
	// numbers are the major, minor and patch version.
	numbers []string
	// pre has the parts of the pre-release, such as rc and 1, or nothing.
	pre []string
}

// parseRelease reads an exact version. ok is false for anything else, such as latest or 1.4.
func parseRelease(s string) (r release, ok bool) {
	m := exactVersion.FindStringSubmatch(s)
	if m == nil {
		return release{}, false
	}
	r.numbers = m[1:4]
	if m[4] != "" {
		r.pre = strings.Split(m[4], ".")
	}
	return r, true
}

// compare is negative if r is older than other, 0 if they are the same, or else positive.
func (r release) compare(other release) int {
	if c := slices.CompareFunc(r.numbers, other.numbers, compareNumbers); c != 0 {
		return c
	}
	// A pre-release comes before its release.
	if len(r.pre) == 0 || len(other.pre) == 0 {
		return cmp.Compare(len(other.pre), len(r.pre))
	}
	return slices.CompareFunc(r.pre, other.pre, comparePre)
}

// comparePre compares one part of two pre-releases. A number comes before a word.
func comparePre(a, b string) int {
	aNumber, bNumber := isNumber(a), isNumber(b)
	switch {
	case aNumber && bNumber:
		return compareNumbers(a, b)
	case aNumber:
		return -1
	case bNumber:
		return 1
	}
	return strings.Compare(a, b)
}

func isNumber(s string) bool { return strings.Trim(s, "0123456789") == "" }

// compareNumbers compares numbers of any size. They have no leading zeros, so the longer
// one is greater.
func compareNumbers(a, b string) int {
	return cmp.Or(cmp.Compare(len(a), len(b)), strings.Compare(a, b))
}
