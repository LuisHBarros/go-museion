//go:build unix

package installer

import (
	"io/fs"
	"syscall"
)

// The modes of access(2), which syscall does not name.
const (
	mayExecute = 1
	mayWrite   = 2
	mayRead    = 4
)

// access reports why this user may not use path, without creating anything.
func access(path string, mode uint32) error { return syscall.Access(path, mode) }

// owner is the user and group that a file belongs to.
func owner(info fs.FileInfo) (uid, gid int, ok bool) {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0, false
	}
	return int(stat.Uid), int(stat.Gid), true
}
