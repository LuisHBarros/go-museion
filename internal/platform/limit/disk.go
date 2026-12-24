package limit

import (
	"errors"
	"fmt"
	"sync"
)

// ErrDiskFull means a file would leave less free disk than the minimum.
var ErrDiskFull = errors.New("limit: not enough free disk space")

// Disk keeps some space free on the disk of a folder. A nil Disk has no limit. It is
// safe for concurrent use.
type Disk struct {
	dir     string
	minFree int64
	free    func(dir string) (bytes int64, known bool, err error) // tests replace it

	mu       sync.Mutex
	reserved int64
}

// NewDisk returns a Disk that keeps minFree bytes free where dir is. On a system that
// does not tell the free space it refuses nothing.
func NewDisk(dir string, minFree int64) *Disk {
	return &Disk{dir: dir, minFree: minFree, free: freeSpace}
}

// Reserve sets n bytes aside for files about to be written, so that parallel ones do
// not count on the same space, or returns ErrDiskFull. The caller calls release once,
// when the files are written or gone. Until then what is already written counts twice,
// which errs on the side of a free disk.
func (d *Disk) Reserve(n int64) (release func(), err error) {
	if d == nil {
		return func() { /* nothing was set aside */ }, nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	free, known, err := d.free(d.dir)
	if err != nil {
		return nil, fmt.Errorf("limit: read the free disk space: %w", err)
	}
	if known && free-d.reserved-n < d.minFree {
		return nil, ErrDiskFull
	}
	d.reserved += n
	return func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		d.reserved -= n
	}, nil
}
