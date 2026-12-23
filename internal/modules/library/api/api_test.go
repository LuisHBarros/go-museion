package api

import "testing"

func TestCoverKeys(t *testing.T) {
	if got := CoverKey("UID", CoverLargeWidth); got != "covers/UID/600.jpg" {
		t.Errorf("key = %q", got)
	}
	for key, want := range map[string]string{
		"covers/UID/600.jpg": "covers/UID/300.jpg",
		"covers/7/600.jpg":   "covers/7/300.jpg", // made before books had a uid
		"custom.jpg":         "300.jpg",          // a valid key, with no "./"
	} {
		if got := CoverKeyNextTo(key, CoverSmallWidth); got != want {
			t.Errorf("next to %s: %q, want %q", key, got, want)
		}
	}
}
