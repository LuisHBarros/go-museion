package limit

import (
	"math"
	"syscall"
)

// freeSpace returns the bytes that the server, which may not be root, can still write.
func freeSpace(dir string) (bytes int64, known bool, err error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0, false, err
	}
	blocks, size := st.Bavail, uint64(max(st.Bsize, 1)) //nolint:gosec // G115: at least 1
	if blocks > math.MaxInt64/size {
		return math.MaxInt64, true, nil
	}
	return int64(blocks * size), true, nil //nolint:gosec // G115: checked above
}
