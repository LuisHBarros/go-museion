//go:build !unix

package installer

import "errors"

// lockDir lets only one update at a time work on the installation in dir.
func lockDir(string) (unlock func(), err error) { return nil, errors.New("not implemented") }
