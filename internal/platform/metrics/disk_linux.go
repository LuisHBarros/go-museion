package metrics

import "syscall"

// diskSpace returns the bytes that are free for this user, and all of them, on the
// disk that has dir.
func diskSpace(dir string) (free, total float64, ok bool) {
	var s syscall.Statfs_t
	if err := syscall.Statfs(dir, &s); err != nil {
		return 0, 0, false
	}
	size := float64(s.Bsize)
	return float64(s.Bavail) * size, float64(s.Blocks) * size, true
}
