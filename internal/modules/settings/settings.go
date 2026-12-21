// Package settings keeps what a sudo user can change while the server runs: the
// storage backend new files go to, where S3 keeps them, and the job that moves
// the files already stored from one backend to the other.
package settings

import (
	"io/fs"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"go-museion/internal/modules/library/api"
	"go-museion/internal/platform/storage"
)

// Maximum lengths in characters of the S3 settings, those of the database columns.
const (
	MaxBucketLength   = 255
	MaxRegionLength   = 255
	MaxEndpointLength = 2048
	MaxPrefixLength   = 512
)

const s3BucketField = "s3.bucket"

// StorageSettings says which backend new files go to and where S3 keeps them.
// There are no S3 credentials: they come from the environment.
type StorageSettings struct {
	ActiveBackend string // local | s3
	S3            S3Settings
	UpdatedAt     time.Time
}

// S3Settings says where the S3 backend keeps its objects. An empty Bucket means S3
// is not configured; the other fields must then be empty too.
type S3Settings struct {
	Bucket    string
	Region    string
	Endpoint  string
	Prefix    string
	PathStyle bool
}

func (s S3Settings) configured() bool { return s.Bucket != "" }

// sameLocation reports whether s and o point to the same objects: the same bucket
// on the same service, under the same prefix. A different region or path style
// reaches the same objects.
func (s S3Settings) sameLocation(o S3Settings) bool {
	return s.Bucket == o.Bucket && s.Endpoint == o.Endpoint && s.Prefix == o.Prefix
}

func (s S3Settings) options() storage.S3Options {
	return storage.S3Options{
		Bucket: s.Bucket, Region: s.Region, Endpoint: s.Endpoint, Prefix: s.Prefix, PathStyle: s.PathStyle,
	}
}

// normalize trims the spaces around the text fields and the slash after the
// prefix, which S3 adds anyway.
func (s *StorageSettings) normalize() {
	s.ActiveBackend = strings.TrimSpace(s.ActiveBackend)
	s.S3.Bucket = strings.TrimSpace(s.S3.Bucket)
	s.S3.Region = strings.TrimSpace(s.S3.Region)
	s.S3.Endpoint = strings.TrimSpace(s.S3.Endpoint)
	s.S3.Prefix = strings.TrimSuffix(strings.TrimSpace(s.S3.Prefix), "/")
}

// validate returns an *InputError if s is not valid. s must be normalized.
func (s *StorageSettings) validate() error {
	if !api.ValidBackend(s.ActiveBackend) {
		return &InputError{Field: "active_backend", Reason: "must be local or s3"}
	}
	if err := s.S3.validate(); err != nil {
		return err
	}
	if s.ActiveBackend == storage.BackendS3 && !s.S3.configured() {
		return &InputError{Field: s3BucketField, Reason: "is required when s3 is active"}
	}
	return nil
}

func (s S3Settings) validate() error {
	if !s.configured() {
		if s != (S3Settings{}) {
			return &InputError{Field: s3BucketField, Reason: "is required with the other S3 settings"}
		}
		return nil
	}
	switch {
	case utf8.RuneCountInString(s.Bucket) > MaxBucketLength:
		return tooLong(s3BucketField, MaxBucketLength)
	case !plainText(s.Bucket) || strings.ContainsAny(s.Bucket, "/\\"):
		return &InputError{Field: s3BucketField, Reason: "must not have spaces, slashes or control characters"}
	case utf8.RuneCountInString(s.Region) > MaxRegionLength:
		return tooLong("s3.region", MaxRegionLength)
	case !plainText(s.Region):
		return &InputError{Field: "s3.region", Reason: "must not have spaces or control characters"}
	case utf8.RuneCountInString(s.Endpoint) > MaxEndpointLength:
		return tooLong("s3.endpoint", MaxEndpointLength)
	case s.Endpoint != "" && !validEndpoint(s.Endpoint):
		return &InputError{Field: "s3.endpoint", Reason: "must be an http or https URL without credentials"}
	case utf8.RuneCountInString(s.Prefix) > MaxPrefixLength:
		return tooLong("s3.prefix", MaxPrefixLength)
	case s.Prefix != "" && !validPrefix(s.Prefix):
		return &InputError{Field: "s3.prefix", Reason: "must be a path such as museion/books"}
	}
	return nil
}

func tooLong(field string, limit int) *InputError {
	return &InputError{Field: field, Reason: "must have at most " + strconv.Itoa(limit) + " characters"}
}

// plainText reports whether s has only printable ASCII characters other than space.
func plainText(s string) bool {
	for i := range len(s) {
		if s[i] <= ' ' || s[i] >= 0x7f {
			return false
		}
	}
	return true
}

// validEndpoint reports whether s is an http or https URL with a host. Credentials
// in it are refused: they come only from the environment.
func validEndpoint(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" && u.User == nil
}

// validPrefix reports whether s is a slash-separated path in its simplest form,
// the keys storage accepts.
func validPrefix(s string) bool {
	return fs.ValidPath(s) && s != "." && !strings.ContainsAny(s, "\\\x00")
}
