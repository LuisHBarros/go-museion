package installer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"
)

// The limits of the server, see internal/modules/settings.
const (
	maxBucketLength   = 255
	maxRegionLength   = 255
	maxEndpointLength = 2048
	maxPrefixLength   = 512
)

var errNoFolder = errors.New("type a folder")

// expandDir makes a typed folder absolute: ~ is the home folder. "" stays "".
func expandDir(dir string) string {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return ""
	}
	if dir == "~" || strings.HasPrefix(dir, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			dir = filepath.Join(home, dir[1:])
		}
	}
	// Abs fails only without a current folder; the check of the folder then fails.
	if abs, err := filepath.Abs(dir); err == nil {
		return abs
	}
	return filepath.Clean(dir)
}

// folderPath expands a typed folder that must not be empty.
func folderPath(dir string) (string, error) {
	path := expandDir(dir)
	if path == "" {
		return "", errNoFolder
	}
	return path, plainLine(path)
}

// checkDir accepts a folder for the installation: new, empty or installed before.
func checkDir(dir string) error {
	path, err := folderPath(dir)
	if err != nil {
		return err
	}
	if path == string(filepath.Separator) || isHome(path) {
		return errors.New("pick a folder of its own, not / or your home folder")
	}
	if projectName(path) == "" {
		return errors.New("the name of the folder needs a letter a-z or a digit")
	}
	if ok, err := installed(path); err == nil && ok {
		return nil
	}
	return checkEmpty(path)
}

func isHome(path string) bool {
	home, err := os.UserHomeDir()
	if err != nil {
		return false
	}
	if path == filepath.Clean(home) {
		return true
	}
	a, errA := os.Stat(path)
	b, errB := os.Stat(home)
	return errA == nil && errB == nil && os.SameFile(a, b)
}

// checkDataDir accepts a new or empty folder that the installer can write in.
func checkDataDir(dir string) error {
	path, err := folderPath(dir)
	if err != nil {
		return err
	}
	return checkEmpty(path)
}

// checkEmpty accepts a folder that is empty and writable, or that can be created.
func checkEmpty(path string) error {
	f, err := os.Open(path) // #nosec G304 -- the folder the user typed
	if errors.Is(err, fs.ErrNotExist) {
		return checkParent(path)
	}
	if err != nil {
		return openError(err)
	}
	names, err := f.Readdirnames(1)
	if closeErr := f.Close(); closeErr != nil {
		return openError(closeErr)
	}
	if len(names) > 0 {
		return errors.New("this folder is not empty")
	}
	if !errors.Is(err, io.EOF) {
		return openError(err)
	}
	return writable(path)
}

// checkParent looks at the first folder above path that exists.
func checkParent(path string) error {
	for {
		path = filepath.Dir(path)
		info, err := os.Stat(path)
		if errors.Is(err, fs.ErrNotExist) && path != filepath.Dir(path) {
			continue
		}
		if err != nil {
			return openError(err)
		}
		if !info.IsDir() {
			return fmt.Errorf("%s is a file, not a folder", path)
		}
		return writable(path)
	}
}

func writable(path string) error {
	if err := access(path, mayWrite|mayExecute); err != nil {
		return fmt.Errorf("you cannot write in %s", path)
	}
	return nil
}

// openError says in plain words why a folder cannot be used.
func openError(err error) error {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return errors.New("this folder does not exist")
	case errors.Is(err, fs.ErrPermission):
		return errors.New("you have no permission to open this folder")
	case errors.Is(err, syscall.ENOTDIR):
		return errors.New("this is a file, or is inside one, not a folder")
	}
	return fmt.Errorf("cannot use this folder: %w", err)
}

// checkImportDir accepts an existing folder that the containers can read. asUser
// means that they run as this user, not as the user of the image.
func checkImportDir(dir string, asUser bool) error {
	path, err := folderPath(dir)
	if err != nil {
		return err
	}
	info, err := os.Stat(path)
	if err != nil {
		return openError(err)
	}
	if !info.IsDir() {
		return errors.New("this is a file, not a folder")
	}
	if asUser {
		return checkReadableBy(path, info, os.Geteuid(), os.Getegid())
	}
	const othersReadAndEnter = 0o005
	if info.Mode().Perm()&othersReadAndEnter != othersReadAndEnter {
		return fmt.Errorf("the server (user %d) cannot read this folder: allow it with chmod -R o+rX %s, or pick another one",
			imageUID, shellQuote(path))
	}
	return nil
}

// checkReadableBy looks at the mode bits for a container that runs as uid and gid. It
// does not have the other groups of the user, which access(2) would count.
func checkReadableBy(path string, info fs.FileInfo, uid, gid int) error {
	ownerUID, ownerGID, ok := owner(info)
	if !ok {
		return nil
	}
	who, need := "o", fs.FileMode(0o005)
	switch {
	case ownerUID == uid:
		who, need = "u", 0o500
	case ownerGID == gid:
		who, need = "g", 0o050
	}
	if info.Mode().Perm()&need != need {
		return fmt.Errorf("the server (user %d, group %d) cannot read this folder: allow it with chmod -R %s+rX %s,"+
			" or pick another one", uid, gid, who, shellQuote(path))
	}
	return nil
}

// shellQuote makes s one word of a shell command that the user may copy.
func shellQuote(s string) string {
	if bareValue.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// checkDataOverlap keeps the installation folder out of the data folder: the server can
// read that one, and .env has the secrets.
func checkDataOverlap(dataDir, installDir string) error {
	if within(installDir, dataDir) {
		return errors.New("choose another folder: this one holds the installation files")
	}
	return nil
}

// checkImportOverlap keeps scans away from the server's own files, and from those of
// RustFS next to it. An empty dataDir is a Docker volume.
func checkImportOverlap(importDir, dataDir string) error {
	if dataDir == "" {
		return nil
	}
	for _, own := range []string{dataDir, rustfsFolder(dataDir)} {
		if within(importDir, own) || within(own, importDir) {
			return errors.New("choose another folder: this one overlaps the data folder of the server")
		}
	}
	return nil
}

// within reports whether path is dir or is inside it.
func within(path, dir string) bool {
	rel, err := filepath.Rel(resolve(expandDir(dir)), resolve(expandDir(path)))
	return err == nil && filepath.IsLocal(rel)
}

// resolve follows the symlinks of the part of path that exists.
func resolve(path string) string {
	rest := ""
	for {
		target, err := filepath.EvalSymlinks(path)
		if err == nil {
			return filepath.Join(target, rest)
		}
		parent := filepath.Dir(path)
		if parent == path {
			return filepath.Join(path, rest)
		}
		rest = filepath.Join(filepath.Base(path), rest)
		path = parent
	}
}

// checkPort accepts a port that the server can listen on.
func checkPort(port string) error {
	if err := checkDBPort(port); err != nil {
		return err
	}
	var config net.ListenConfig
	l, err := config.Listen(context.Background(), "tcp", net.JoinHostPort("127.0.0.1", strings.TrimSpace(port)))
	if errors.Is(err, syscall.EADDRINUSE) {
		return errors.New("another program uses this port")
	}
	if err != nil {
		// A port below 1024 is closed to this user, but not to Docker.
		return checkNobodyAnswers(strings.TrimSpace(port))
	}
	return l.Close()
}

// checkNobodyAnswers is for a port that this user cannot try to listen on.
func checkNobodyAnswers(port string) error {
	dialer := net.Dialer{Timeout: time.Second}
	conn, err := dialer.DialContext(context.Background(), "tcp", net.JoinHostPort("127.0.0.1", port))
	if err != nil {
		return nil //nolint:nilerr // if Docker cannot use it either, starting says so
	}
	defer func() { _ = conn.Close() }()
	return errors.New("another program uses this port")
}

// checkDBPort accepts a port number.
func checkDBPort(port string) error {
	n, err := strconv.ParseUint(strings.TrimSpace(port), 10, 16)
	if err != nil || n == 0 {
		return errors.New("type a number from 1 to 65535")
	}
	return nil
}

func required(value string) error {
	if strings.TrimSpace(value) == "" {
		return errors.New("this is required")
	}
	return nil
}

// plainLine refuses what would break a line of .env or of the YAML.
func plainLine(value string) error {
	if !utf8.ValidString(value) || strings.ContainsFunc(value, unicode.IsControl) {
		return errors.New("must not have line breaks, tabs or other control characters")
	}
	return nil
}

// checkEndpoint accepts what the server accepts as the S3 endpoint.
func checkEndpoint(endpoint string) error {
	endpoint = strings.TrimSpace(endpoint)
	if endpoint == "" {
		return nil
	}
	u, err := url.Parse(endpoint)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return errors.New("type an http or https URL without a user or password, or leave it empty")
	}
	if utf8.RuneCountInString(endpoint) > maxEndpointLength {
		return tooLong(maxEndpointLength)
	}
	return plainLine(endpoint)
}

// serverEndpoint is the endpoint as the containers reach it: in one of them, localhost
// is the container itself.
func (s s3) serverEndpoint() string {
	u, err := url.Parse(s.Endpoint)
	if err != nil || !isLoopback(u.Hostname()) {
		return s.Endpoint
	}
	if port := u.Port(); port != "" {
		u.Host = net.JoinHostPort(hostAlias, port)
	} else {
		u.Host = hostAlias
	}
	return u.String()
}

// isLoopback reports whether host names the machine that reads it.
func isLoopback(host string) bool {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	addr, err := netip.ParseAddr(host)
	return err == nil && addr.IsLoopback()
}

// checkRegion accepts what the server accepts as the region of a bucket, or nothing.
func checkRegion(region string) error {
	region = strings.TrimSpace(region)
	if utf8.RuneCountInString(region) > maxRegionLength {
		return tooLong(maxRegionLength)
	}
	if strings.ContainsFunc(region, func(r rune) bool { return r <= ' ' || r >= 0x7f }) {
		return errors.New("must not have spaces or special characters")
	}
	return nil
}

// checkBucket accepts what the server accepts as the name of a bucket.
func checkBucket(bucket string) error {
	bucket = strings.TrimSpace(bucket)
	if err := required(bucket); err != nil {
		return err
	}
	if utf8.RuneCountInString(bucket) > maxBucketLength {
		return tooLong(maxBucketLength)
	}
	// Only printable ASCII other than the space.
	if strings.ContainsFunc(bucket, func(r rune) bool { return r <= ' ' || r >= 0x7f || r == '/' || r == '\\' }) {
		return errors.New("must not have spaces, slashes or special characters")
	}
	return nil
}

// checkPrefix accepts what the server accepts as the folder inside a bucket, or nothing.
func checkPrefix(prefix string) error {
	prefix = strings.TrimSuffix(strings.TrimSpace(prefix), "/")
	if prefix == "" {
		return nil
	}
	if utf8.RuneCountInString(prefix) > maxPrefixLength {
		return tooLong(maxPrefixLength)
	}
	if !fs.ValidPath(prefix) || prefix == "." || strings.ContainsAny(prefix, "\\\x00") {
		return errors.New("must be a path such as museion/books")
	}
	return plainLine(prefix)
}

func tooLong(limit int) error {
	return fmt.Errorf("must have at most %d characters", limit)
}
