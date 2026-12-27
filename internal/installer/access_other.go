//go:build !unix

package installer

import "io/fs"

const (
	mayExecute = 1
	mayWrite   = 2
	mayRead    = 4
)

// access leaves it to the write that follows where there is no access(2).
func access(string, uint32) error { return nil }

// owner is not known here.
func owner(fs.FileInfo) (uid, gid int, ok bool) { return 0, 0, false }
