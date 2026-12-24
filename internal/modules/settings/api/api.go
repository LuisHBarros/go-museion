// Package api is what other modules use of the settings module: the server
// options in effect.
package api

import "time"

// DefaultComicMemoryMB is the comic_memory_mb of a server whose sudo user has not
// changed it.
const DefaultComicMemoryMB = 200

// ServerOptions are the server-wide options in effect, with the values from the
// environment filled in where the sudo user has not saved one.
type ServerOptions struct {
	ServerName       string
	RegistrationOpen bool          // new accounts allowed once a user exists
	UploadMaxBytes   int64         // effective: DB value, else env, else default
	ScanInterval     time.Duration // effective; 0 = scheduled scans off
	SessionTTL       time.Duration
	LoginMaxAttempts int
	LoginLockout     time.Duration
	CleanupInterval  time.Duration // 0 = scheduled cleanups off
	ComicMemoryBytes int64         // of comic pages being read or sent at once
}

// Options gives the server options in effect.
type Options interface {
	// Current returns the effective options. It never touches the database:
	// it reads a cached copy that Update replaces.
	Current() ServerOptions
}
