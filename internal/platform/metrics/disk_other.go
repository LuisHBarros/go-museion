//go:build !linux

package metrics

// diskSpace is only known on Linux, which the image runs.
func diskSpace(string) (free, total float64, ok bool) { return 0, 0, false }
