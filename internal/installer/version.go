package installer

// release is an exact version, such as 1.4.0 or 1.0.0-rc.1.
type release struct{}

// parseRelease reads an exact version. ok is false for anything else, such as latest or 1.4.
func parseRelease(string) (r release, ok bool) { return release{}, false }

// compare is negative if r is older than other, 0 if they are the same, or else positive.
func (r release) compare(release) int { return 0 }
