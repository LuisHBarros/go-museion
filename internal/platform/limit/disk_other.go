//go:build !linux

package limit

// freeSpace does not know: the server is deployed on Linux.
func freeSpace(string) (bytes int64, known bool, err error) { return 0, false, nil }
