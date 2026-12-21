package storage

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
)

var _ Storage = (*S3)(nil)

// isolateAWSConfig keeps the user's AWS configuration and environment out of a
// test, with credentials only if withKeys.
func isolateAWSConfig(t *testing.T, withKeys bool) {
	t.Helper()
	missing := filepath.Join(t.TempDir(), "missing")
	for _, name := range []string{
		"AWS_PROFILE", "AWS_REGION", "AWS_DEFAULT_REGION", "AWS_SESSION_TOKEN",
		"AWS_WEB_IDENTITY_TOKEN_FILE", "AWS_ROLE_ARN", "AWS_CONTAINER_CREDENTIALS_RELATIVE_URI",
		"AWS_CONTAINER_CREDENTIALS_FULL_URI", "AWS_ENDPOINT_URL", "AWS_ENDPOINT_URL_S3",
	} {
		t.Setenv(name, "")
	}
	t.Setenv("AWS_CONFIG_FILE", missing)
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", missing)
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	keyID, secret := "", ""
	if withKeys {
		keyID, secret = "test-key", "test-secret"
	}
	t.Setenv("AWS_ACCESS_KEY_ID", keyID)
	t.Setenv("AWS_SECRET_ACCESS_KEY", secret)
}

// newFakeStore returns an S3 storage on a new fake S3, with small parts so that
// multipart uploads are tested too. The caller must have called isolateAWSConfig.
func newFakeStore(t *testing.T) (*S3, *fakeS3) {
	t.Helper()
	fake, srv := newFakeS3(t, "books")
	s := mustNewS3(t, S3Options{Bucket: "books", Endpoint: srv.URL, Prefix: "museion", PathStyle: true})
	s.partSize = 4096
	t.Cleanup(func() {
		if n := fake.pendingUploads(); n != 0 {
			t.Errorf("%d multipart uploads left behind", n)
		}
		for _, key := range fake.keys() {
			if !strings.HasPrefix(key, "museion/") {
				t.Errorf("object %q is not under the prefix", key)
			}
		}
	})
	return s, fake
}

func mustNewS3(t *testing.T, opts S3Options) *S3 {
	t.Helper()
	s, err := NewS3(t.Context(), opts)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestS3Fake(t *testing.T) {
	isolateAWSConfig(t, true)
	newStore := func(t *testing.T) Storage {
		s, _ := newFakeStore(t)
		return s
	}
	reopen := func(t *testing.T, s Storage) Storage {
		endpoint := aws.ToString(s.(*S3).client.Options().BaseEndpoint)
		return mustNewS3(t, S3Options{Bucket: "books", Endpoint: endpoint, Prefix: "museion/", PathStyle: true})
	}
	runStorageTests(t, newStore, reopen)
	t.Run("Multipart", func(t *testing.T) {
		s, _ := newFakeStore(t)
		testMultipart(t, s)
	})
}

// TestS3 runs the tests on a real S3-compatible service, if TEST_S3_ENDPOINT is
// set. The credentials come from the usual AWS environment variables.
func TestS3(t *testing.T) {
	endpoint := os.Getenv("TEST_S3_ENDPOINT")
	if endpoint == "" {
		t.Skip("TEST_S3_ENDPOINT is not set")
	}
	opts := S3Options{
		Bucket:    orDefault(os.Getenv("TEST_S3_BUCKET"), "museion-test"),
		Region:    os.Getenv("TEST_S3_REGION"),
		Endpoint:  endpoint,
		PathStyle: true,
	}
	createBucket(t, opts)
	newStore := func(t *testing.T) Storage {
		opts := opts
		opts.Prefix = "test-" + rand.Text()
		s := mustNewS3(t, opts)
		t.Cleanup(func() { deletePrefix(t, s) })
		return s
	}
	reopen := func(t *testing.T, s Storage) Storage {
		opts := opts
		opts.Prefix = s.(*S3).prefix
		return mustNewS3(t, opts)
	}
	runStorageTests(t, newStore, reopen)
	t.Run("Multipart", func(t *testing.T) {
		s := newStore(t).(*S3)
		s.partSize = 5 << 20 // the smallest S3 allows
		testMultipart(t, s)
	})
	t.Run("Check", func(t *testing.T) {
		s := newStore(t).(*S3)
		if err := s.Check(t.Context()); err != nil {
			t.Fatal(err)
		}
		opts := opts
		opts.Bucket = "museion-missing-" + strings.ToLower(rand.Text())
		if err := mustNewS3(t, opts).Check(t.Context()); err == nil {
			t.Error("Check of a missing bucket succeeded")
		}
	})
}

func orDefault(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}

// createBucket creates the bucket of opts unless it exists.
func createBucket(t *testing.T, opts S3Options) {
	t.Helper()
	s := mustNewS3(t, opts)
	if _, err := s.client.HeadBucket(t.Context(), &s3.HeadBucketInput{Bucket: &s.bucket}); err == nil {
		return
	}
	_, err := s.client.CreateBucket(t.Context(), &s3.CreateBucketInput{Bucket: &s.bucket})
	var owned *types.BucketAlreadyOwnedByYou
	if err != nil && !errors.As(err, &owned) {
		t.Fatalf("create bucket %q: %v", s.bucket, err)
	}
}

// deletePrefix deletes every object under the prefix of s.
func deletePrefix(t *testing.T, s *S3) {
	t.Helper()
	ctx := context.WithoutCancel(t.Context())
	pages := s3.NewListObjectsV2Paginator(s.client, &s3.ListObjectsV2Input{Bucket: &s.bucket, Prefix: &s.prefix})
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			t.Errorf("list %q: %v", s.prefix, err)
			return
		}
		for _, obj := range page.Contents {
			if _, err := s.client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: &s.bucket, Key: obj.Key}); err != nil {
				t.Errorf("delete %q: %v", aws.ToString(obj.Key), err)
			}
		}
	}
}

// testMultipart stores objects of a few parts.
func testMultipart(t *testing.T, s *S3) {
	content := make([]byte, 2*s.partSize+100)
	_, _ = rand.Read(content)
	for _, size := range []int64{int64(len(content)), -1} {
		if err := s.Put(t.Context(), "big", bytes.NewReader(content), size); err != nil {
			t.Fatalf("Put of size %d: %v", size, err)
		}
		checkContent(t, s, "big", string(content))
	}
	exact := content[:2*s.partSize] // no last, short part
	if err := s.Put(t.Context(), "exact", bytes.NewReader(exact), -1); err != nil {
		t.Fatal(err)
	}
	checkContent(t, s, "exact", string(exact))

	errRead := errors.New("read failed")
	failures := []struct {
		name string
		r    io.Reader
		size int64
	}{
		{"too short", bytes.NewReader(content), int64(len(content) + 1)},
		{"too long", bytes.NewReader(content), int64(len(content) - 1)},
		{"too long by a part", bytes.NewReader(content), int64(s.partSize + 1)},
		{"reader fails", &failingReader{bytes.NewReader(content), errRead}, -1},
	}
	for _, f := range failures {
		if err := s.Put(t.Context(), "big", f.r, f.size); err == nil {
			t.Errorf("%s: Put succeeded", f.name)
		}
	}
	checkContent(t, s, "big", string(content))
}

func TestS3PutPanicAbortsUpload(t *testing.T) {
	isolateAWSConfig(t, true)
	s, fake := newFakeStore(t)
	func() {
		defer func() {
			if recover() == nil {
				t.Error("the panic was swallowed")
			}
		}()
		content := bytes.Repeat([]byte("x"), 3*s.partSize)
		_ = s.Put(t.Context(), "a", &failingReader{data: bytes.NewReader(content)}, -1)
	}()
	if n := fake.pendingUploads(); n != 0 {
		t.Errorf("%d multipart uploads left behind", n)
	}
}

func TestS3ReaderIsLazy(t *testing.T) {
	isolateAWSConfig(t, true)
	s, fake := newFakeStore(t)
	mustPut(t, s, "a", "0123456789")
	f, _, err := s.Open(t.Context(), "a")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Seek(5, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	if n := fake.getCount(); n != 0 {
		t.Errorf("%d GET requests before reading, want 0", n)
	}
	buf := make([]byte, 2)
	for range 2 {
		if _, err := io.ReadFull(f, buf); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.Seek(0, io.SeekCurrent); err != nil {
		t.Fatal(err)
	}
	if string(buf) != "78" || fake.getCount() != 1 {
		t.Errorf("read %q with %d GET requests, want 78 with 1", buf, fake.getCount())
	}
	if _, err := f.Seek(0, 42); err == nil {
		t.Error("Seek with an invalid whence succeeded")
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Read(buf); !errors.Is(err, fs.ErrClosed) {
		t.Errorf("Read after Close = %v, want fs.ErrClosed", err)
	}
	if _, err := f.Seek(0, io.SeekStart); !errors.Is(err, fs.ErrClosed) {
		t.Errorf("Seek after Close = %v, want fs.ErrClosed", err)
	}
	if err := f.Close(); !errors.Is(err, fs.ErrClosed) {
		t.Errorf("second Close = %v, want fs.ErrClosed", err)
	}
}

func TestS3ReaderFailsWhenReplaced(t *testing.T) {
	isolateAWSConfig(t, true)
	s, _ := newFakeStore(t)
	mustPut(t, s, "a", "old")
	f, _, err := s.Open(t.Context(), "a")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	mustPut(t, s, "a", "new")
	if got, err := io.ReadAll(f); err == nil {
		t.Errorf("read %q from a replaced object", got)
	}
}

// shortBody stops early, as if the connection broke.
type shortBody struct{ io.Reader }

func (shortBody) Close() error { return nil }

func TestS3ReaderShortBody(t *testing.T) {
	r := &s3Reader{
		size: 10,
		get:  func(int64) (io.ReadCloser, error) { return shortBody{strings.NewReader("abc")}, nil },
	}
	if _, err := io.ReadAll(r); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("ReadAll = %v, want io.ErrUnexpectedEOF", err)
	}
}

func TestS3ServiceErrors(t *testing.T) {
	isolateAWSConfig(t, true)
	s, fake := newFakeStore(t)
	mustPut(t, s, "a", "x")
	f, _, err := s.Open(t.Context(), "a")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	fake.fail = func(*http.Request) bool { return true }
	checkErr := func(op string, err error) {
		t.Helper()
		if err == nil || errors.Is(err, ErrNotFound) || !strings.Contains(err.Error(), "StatusCode: 403") {
			t.Errorf("%s = %v, want a 403 error", op, err)
		}
	}
	checkErr("Put", s.Put(t.Context(), "a", strings.NewReader("y"), 1))
	checkErr("Put of parts", s.Put(t.Context(), "a", bytes.NewReader(make([]byte, 2*s.partSize)), -1))
	_, _, err = s.Open(t.Context(), "a")
	checkErr("Open", err)
	_, err = s.Exists(t.Context(), "a")
	checkErr("Exists", err)
	checkErr("Delete", s.Delete(t.Context(), "a"))
	_, err = io.ReadAll(f)
	checkErr("Read", err)
}

func TestS3FailedPartsAreAborted(t *testing.T) {
	isolateAWSConfig(t, true)
	for _, query := range []string{"partNumber", "uploadId=", "uploads"} {
		t.Run(query, func(t *testing.T) {
			s, fake := newFakeStore(t)
			fake.fail = func(r *http.Request) bool {
				return r.Method != http.MethodDelete && strings.Contains(r.URL.RawQuery, query)
			}
			if err := s.Put(t.Context(), "a", bytes.NewReader(make([]byte, 2*s.partSize)), -1); err == nil {
				t.Error("Put succeeded")
			}
			checkMissing(t, s, "a")
		})
	}
}

func TestS3Check(t *testing.T) {
	isolateAWSConfig(t, true)
	s, fake := newFakeStore(t)
	if err := s.Check(t.Context()); err != nil {
		t.Fatal(err)
	}
	if keys := fake.keys(); len(keys) != 0 {
		t.Errorf("Check left %q behind", keys)
	}
	for _, method := range []string{http.MethodHead, http.MethodPut, http.MethodDelete} {
		fake.fail = func(r *http.Request) bool { return r.Method == method }
		if err := s.Check(t.Context()); err == nil {
			t.Errorf("Check succeeded with %s failing", method)
		}
	}
	fake.fail = nil
	s.bucket = "other"
	if err := s.Check(t.Context()); err == nil {
		t.Error("Check of a missing bucket succeeded")
	}
}

func TestNewS3Options(t *testing.T) {
	isolateAWSConfig(t, true)
	tests := []struct {
		opts       S3Options
		wantPrefix string
		wantRegion string
		wantErr    bool
	}{
		{S3Options{Bucket: "b", Region: "eu-west-1"}, "", "eu-west-1", false},
		{S3Options{Bucket: "b", Endpoint: "http://localhost:9000"}, "", "us-east-1", false},
		{S3Options{Bucket: "b", Endpoint: "https://x.r2.dev", Region: "auto", Prefix: "museion"}, "museion/", "auto", false},
		{S3Options{Bucket: "b", Region: "r", Prefix: "a/b/"}, "a/b/", "r", false},
		{S3Options{Bucket: "b"}, "", "", true}, // no region
		{S3Options{Region: "r"}, "", "", true},
		{S3Options{Bucket: "a/b", Region: "r"}, "", "", true},
		{S3Options{Bucket: "b", Region: "r", Endpoint: "localhost:9000"}, "", "", true},
		{S3Options{Bucket: "b", Region: "r", Endpoint: "ftp://host"}, "", "", true},
		{S3Options{Bucket: "b", Region: "r", Endpoint: "http://"}, "", "", true},
		{S3Options{Bucket: "b", Region: "r", Prefix: "/"}, "", "", true},
		{S3Options{Bucket: "b", Region: "r", Prefix: "/abs"}, "", "", true},
		{S3Options{Bucket: "b", Region: "r", Prefix: "a//"}, "", "", true},
		{S3Options{Bucket: "b", Region: "r", Prefix: "../x"}, "", "", true},
	}
	for _, tt := range tests {
		t.Run(fmt.Sprintf("%+v", tt.opts), func(t *testing.T) {
			s, err := NewS3(t.Context(), tt.opts)
			if tt.wantErr {
				if err == nil {
					t.Error("NewS3 succeeded")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if s.prefix != tt.wantPrefix || s.client.Options().Region != tt.wantRegion {
				t.Errorf("prefix, region = %q, %q, want %q, %q", s.prefix, s.client.Options().Region, tt.wantPrefix, tt.wantRegion)
			}
		})
	}
}

func TestNewS3RegionFromEnvironment(t *testing.T) {
	isolateAWSConfig(t, true)
	t.Setenv("AWS_REGION", "sa-east-1")
	s := mustNewS3(t, S3Options{Bucket: "b"})
	if got := s.client.Options().Region; got != "sa-east-1" {
		t.Errorf("region = %q, want sa-east-1", got)
	}
}

func TestCredentialsAvailable(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	isolateAWSConfig(t, false)
	if CredentialsAvailable(ctx) {
		t.Error("credentials found in an empty environment")
	}
	isolateAWSConfig(t, true)
	if !CredentialsAvailable(ctx) {
		t.Error("credentials of the environment not found")
	}
}

func TestIsNotFound(t *testing.T) {
	tests := []struct {
		err  error
		want bool
	}{
		{&types.NoSuchKey{}, true},
		{fmt.Errorf("wrapped: %w", &types.NotFound{}), true},
		{&smithy.GenericAPIError{Code: "NoSuchKey"}, true},
		{&smithy.GenericAPIError{Code: "NotFound"}, true},
		{&smithy.GenericAPIError{Code: "NoSuchBucket"}, false},
		{&smithy.GenericAPIError{Code: "AccessDenied"}, false},
		{errors.New("NoSuchKey"), false},
		{nil, false},
	}
	for _, tt := range tests {
		if got := isNotFound(tt.err); got != tt.want {
			t.Errorf("isNotFound(%v) = %v, want %v", tt.err, got, tt.want)
		}
	}
}
