package installer

import "testing"

func TestParseRelease(t *testing.T) {
	for text, exact := range map[string]bool{
		"0.0.1": true, "1.2.3": true, "10.20.30": true, "1.0.0-rc.1": true, "1.0.0-alpha": true, "1.0.0-0.3.7": true,

		"": false, "latest": false, "edge": false, "dev": false, "1": false, "1.4": false, "1.4-rc.1": false,
		"1.2.x": false, "1.2.3.4": false, "1..3": false, "-1.2.3": false, "1.2.3-": false, "1.2.3-rc..1": false,
		"sha256:0123": false,
	} {
		if _, ok := parseRelease(text); ok != exact {
			t.Errorf("parseRelease(%q) is exact: %v, want %v", text, ok, exact)
		}
	}
}

// The order of the pre-releases is the one of semver.org.
func TestCompareReleases(t *testing.T) {
	ordered := []string{
		"0.0.1", "0.9.0", "0.10.0",
		"1.0.0-1", "1.0.0-alpha", "1.0.0-alpha.1", "1.0.0-alpha.beta", "1.0.0-beta", "1.0.0-beta.2", "1.0.0-beta.11",
		"1.0.0-rc.1", "1.0.0-rc.2", "1.0.0-rc.10", "1.0.0",
		"1.0.1-rc.1", "1.0.1", "1.0.9", "1.0.10", "1.2.0", "2.0.0", "10.0.0",
	}
	releases := make([]release, len(ordered))
	for i, text := range ordered {
		r, ok := parseRelease(text)
		if !ok {
			t.Fatalf("%s is not read as an exact version", text)
		}
		releases[i] = r
	}
	for i, a := range releases {
		for j, b := range releases {
			got := a.compare(b)
			if got < 0 != (i < j) || got > 0 != (i > j) {
				t.Errorf("%s compared with %s = %d", ordered[i], ordered[j], got)
			}
		}
	}
}
