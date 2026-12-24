package storage

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
)

const (
	// defaultPartSize is the size of the parts of a multipart upload, and so the
	// memory a Put buffers. S3 allows at most 10,000 parts, so objects up to 80 GB.
	defaultPartSize = 8 << 20
	// endpointRegion is the region used with a custom endpoint when none is set.
	// MinIO and most S3-compatible services accept it.
	endpointRegion = "us-east-1"
	// abortTimeout bounds the cleanup of a failed multipart upload.
	abortTimeout = 30 * time.Second
)

// S3Options says where an S3 storage keeps its objects. There are no credentials:
// they come from the AWS default chain (AWS_ACCESS_KEY_ID and
// AWS_SECRET_ACCESS_KEY, ~/.aws, or an IAM role).
type S3Options struct {
	Bucket string
	// Region may be empty to use the one of the default chain (AWS_REGION or
	// ~/.aws/config). If that is empty too, a custom Endpoint gets "us-east-1".
	Region string
	// Endpoint is the base URL of an S3-compatible service such as MinIO, R2 or
	// B2. Empty means AWS.
	Endpoint string
	// Prefix, such as "museion/", goes before every key. It may be empty.
	Prefix string
	// PathStyle puts the bucket in the URL path instead of the host name, which
	// many S3-compatible services need.
	PathStyle bool
}

// S3 is a Storage that keeps each object in an S3 bucket, or in a service with the
// same API.
type S3 struct {
	client   *s3.Client
	bucket   string
	prefix   string
	partSize int
}

// NewS3 returns an S3 storage for opts. It does not contact the service: use Check
// for that.
func NewS3(ctx context.Context, opts S3Options) (*S3, error) {
	prefix, err := checkS3Options(opts)
	if err != nil {
		return nil, err
	}
	cfg, err := config.LoadDefaultConfig(ctx)
	if err != nil {
		return nil, fmt.Errorf("storage: load AWS configuration: %w", err)
	}
	if opts.Region != "" {
		cfg.Region = opts.Region
	}
	if cfg.Region == "" {
		if opts.Endpoint == "" {
			return nil, errors.New("storage: S3 needs a region")
		}
		cfg.Region = endpointRegion
	}
	client := s3.NewFromConfig(cfg, func(o *s3.Options) {
		o.UsePathStyle = opts.PathStyle
		if opts.Endpoint != "" {
			o.BaseEndpoint = aws.String(opts.Endpoint)
			// Not every S3-compatible service knows the newer checksums.
			o.RequestChecksumCalculation = aws.RequestChecksumCalculationWhenRequired
			o.ResponseChecksumValidation = aws.ResponseChecksumValidationWhenRequired
		}
	})
	return &S3{client: client, bucket: opts.Bucket, prefix: prefix, partSize: defaultPartSize}, nil
}

// checkS3Options validates opts and returns its prefix ending in a slash, or empty.
func checkS3Options(opts S3Options) (string, error) {
	if opts.Bucket == "" || strings.ContainsAny(opts.Bucket, "/\\ ") {
		return "", fmt.Errorf("storage: invalid S3 bucket %q", opts.Bucket)
	}
	if opts.Endpoint != "" {
		u, err := url.Parse(opts.Endpoint)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return "", fmt.Errorf("storage: invalid S3 endpoint %q: want an http or https URL", opts.Endpoint)
		}
	}
	if opts.Prefix == "" {
		return "", nil
	}
	prefix := strings.TrimSuffix(opts.Prefix, "/")
	if !ValidKey(prefix) {
		return "", fmt.Errorf("storage: invalid S3 prefix %q", opts.Prefix)
	}
	return prefix + "/", nil
}

// CredentialsAvailable reports whether the AWS default chain yields credentials.
// Without them, an S3 storage cannot work. Looking for an IAM role can take a
// while, so ctx should have a deadline.
func CredentialsAvailable(ctx context.Context) bool {
	cfg, err := config.LoadDefaultConfig(ctx)
	if err != nil || cfg.Credentials == nil {
		return false
	}
	creds, err := cfg.Credentials.Retrieve(ctx)
	return err == nil && creds.HasKeys()
}

// Check verifies that the bucket can be reached and written: it writes and deletes
// a small object under the prefix.
func (s *S3) Check(ctx context.Context) error {
	if _, err := s.client.HeadBucket(ctx, &s3.HeadBucketInput{Bucket: &s.bucket}); err != nil {
		return fmt.Errorf("storage: check bucket %q: %w", s.bucket, err)
	}
	probe := s.prefix + ".museion-probe-" + rand.Text()
	content := []byte("museion")
	_, err := s.client.PutObject(ctx, &s3.PutObjectInput{
		Bucket:        &s.bucket,
		Key:           &probe,
		Body:          bytes.NewReader(content),
		ContentLength: aws.Int64(int64(len(content))),
	})
	if err != nil {
		return fmt.Errorf("storage: check bucket %q: write: %w", s.bucket, err)
	}
	if _, err := s.client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: &s.bucket, Key: &probe}); err != nil {
		return fmt.Errorf("storage: check bucket %q: delete: %w", s.bucket, err)
	}
	return nil
}

// Put implements Storage. It reads the content in parts of a few megabytes: a
// small object takes one request, a larger one a multipart upload, which S3 only
// makes visible once complete. An upload that fails is aborted; a bucket lifecycle
// rule that removes incomplete uploads catches those whose abort fails too.
func (s *S3) Put(ctx context.Context, key string, r io.Reader, size int64) error {
	if err := checkCall(ctx, key); err != nil {
		return err
	}
	if err := s.put(ctx, s.prefix+key, r, size); err != nil {
		return fmt.Errorf("storage: put %q: %w", key, err)
	}
	return nil
}

func (s *S3) put(ctx context.Context, name string, r io.Reader, size int64) error {
	r = &contextReader{cancelled: ctx.Err, r: r}
	bufSize := s.partSize
	if size >= 0 {
		r = io.LimitReader(r, size+1) // one more, to notice that r is too long
		bufSize = int(min(size+1, int64(bufSize)))
	}
	buf := make([]byte, bufSize)
	n, last, err := readPart(r, buf)
	if err != nil {
		return err
	}
	if err := checkSize(int64(n), size, last); err != nil {
		return err
	}
	if !last {
		return s.putMultipart(ctx, name, r, size, buf)
	}
	_, err = s.client.PutObject(ctx, &s3.PutObjectInput{
		Bucket:        &s.bucket,
		Key:           &name,
		Body:          bytes.NewReader(buf[:n]),
		ContentLength: aws.Int64(int64(n)),
	})
	return err
}

// putMultipart uploads buf, which is full, and the rest of r as a multipart upload.
func (s *S3) putMultipart(ctx context.Context, name string, r io.Reader, size int64, buf []byte) error {
	upload, err := s.client.CreateMultipartUpload(ctx, &s3.CreateMultipartUploadInput{Bucket: &s.bucket, Key: &name})
	if err != nil {
		return err
	}
	completed := false
	defer func() {
		if !completed {
			s.abort(ctx, name, upload.UploadId)
		}
	}()
	parts, err := s.uploadParts(ctx, name, upload.UploadId, r, size, buf)
	if err != nil {
		return err
	}
	_, err = s.client.CompleteMultipartUpload(ctx, &s3.CompleteMultipartUploadInput{
		Bucket:          &s.bucket,
		Key:             &name,
		UploadId:        upload.UploadId,
		MultipartUpload: &types.CompletedMultipartUpload{Parts: parts},
	})
	completed = err == nil
	return err
}

// uploadParts uploads buf, which is full, and the rest of r as the parts of an
// upload. It fails before the last part is uploaded if the size is wrong.
func (s *S3) uploadParts(ctx context.Context, name string, uploadID *string, r io.Reader, size int64, buf []byte) ([]types.CompletedPart, error) {
	var parts []types.CompletedPart
	var total int64
	n, last := len(buf), false
	for number := int32(1); n > 0; number++ {
		total += int64(n)
		if err := checkSize(total, size, last); err != nil {
			return nil, err
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		out, err := s.client.UploadPart(ctx, &s3.UploadPartInput{
			Bucket:        &s.bucket,
			Key:           &name,
			UploadId:      uploadID,
			PartNumber:    aws.Int32(number),
			Body:          bytes.NewReader(buf[:n]),
			ContentLength: aws.Int64(int64(n)),
		})
		if err != nil {
			return nil, err
		}
		parts = append(parts, types.CompletedPart{ETag: out.ETag, PartNumber: aws.Int32(number)})
		if last {
			break
		}
		if n, last, err = readPart(r, buf); err != nil {
			return nil, err
		}
	}
	if err := checkSize(total, size, true); err != nil {
		return nil, err
	}
	return parts, nil
}

// checkSize returns an error if having read total bytes shows that the content
// does not have the expected size, if known. ended says there is nothing more.
func checkSize(total, size int64, ended bool) error {
	if size >= 0 && (total > size || ended && total != size) {
		return sizeError(size)
	}
	return nil
}

// readPart fills buf from r. last reports that r has nothing more.
func readPart(r io.Reader, buf []byte) (n int, last bool, err error) {
	n, err = io.ReadFull(r, buf)
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return n, true, nil
	}
	return n, false, err
}

// abort cancels a multipart upload, also when ctx is done. It is best effort.
func (s *S3) abort(ctx context.Context, name string, uploadID *string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), abortTimeout)
	defer cancel()
	_, _ = s.client.AbortMultipartUpload(ctx, &s3.AbortMultipartUploadInput{
		Bucket:   &s.bucket,
		Key:      &name,
		UploadId: uploadID,
	})
}

// Open implements Storage. The object is read lazily with ranged requests made
// with ctx, which must stay alive while reading. Seeking only moves the offset. If
// the object is replaced meanwhile, reading fails instead of mixing two versions.
func (s *S3) Open(ctx context.Context, key string) (io.ReadSeekCloser, ObjectInfo, error) {
	if err := checkCall(ctx, key); err != nil {
		return nil, ObjectInfo{}, err
	}
	name := s.prefix + key
	head, err := s.client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: &s.bucket, Key: &name})
	if isNotFound(err) {
		return nil, ObjectInfo{}, ErrNotFound
	}
	if err != nil {
		return nil, ObjectInfo{}, fmt.Errorf("storage: open %q: %w", key, err)
	}
	size := aws.ToInt64(head.ContentLength)
	get := func(offset int64) (io.ReadCloser, error) {
		out, err := s.client.GetObject(ctx, &s3.GetObjectInput{
			Bucket:  &s.bucket,
			Key:     &name,
			Range:   aws.String(fmt.Sprintf("bytes=%d-", offset)),
			IfMatch: head.ETag,
		})
		if err != nil {
			return nil, fmt.Errorf("storage: read %q: %w", key, err)
		}
		return out.Body, nil
	}
	info := ObjectInfo{Size: size, ModTime: aws.ToTime(head.LastModified)}
	return &s3Reader{get: get, size: size}, info, nil
}

// s3Reader reads an object of the given size from offset on, getting a new body
// from get after each seek.
type s3Reader struct {
	get    func(offset int64) (io.ReadCloser, error)
	size   int64
	offset int64
	body   io.ReadCloser // nil until the next read
	closed bool
}

func (r *s3Reader) Read(p []byte) (int, error) {
	if r.closed {
		return 0, fs.ErrClosed
	}
	if r.offset >= r.size {
		return 0, io.EOF
	}
	if r.body == nil {
		body, err := r.get(r.offset)
		if err != nil {
			return 0, err
		}
		r.body = body
	}
	n, err := r.body.Read(p)
	r.offset += int64(n)
	if errors.Is(err, io.EOF) && r.offset < r.size {
		err = io.ErrUnexpectedEOF
	}
	return n, err
}

func (r *s3Reader) Seek(offset int64, whence int) (int64, error) {
	if r.closed {
		return 0, fs.ErrClosed
	}
	switch whence {
	case io.SeekStart:
	case io.SeekCurrent:
		offset += r.offset
	case io.SeekEnd:
		offset += r.size
	default:
		return 0, errors.New("storage: seek: invalid whence")
	}
	if offset < 0 {
		return 0, errors.New("storage: seek: negative position")
	}
	if offset != r.offset {
		r.closeBody()
		r.offset = offset
	}
	return offset, nil
}

func (r *s3Reader) Close() error {
	if r.closed {
		return fs.ErrClosed
	}
	r.closed = true
	r.closeBody()
	return nil
}

func (r *s3Reader) closeBody() {
	if r.body != nil {
		_ = r.body.Close()
		r.body = nil
	}
}

// Delete implements Storage.
func (s *S3) Delete(ctx context.Context, key string) error {
	if err := checkCall(ctx, key); err != nil {
		return err
	}
	name := s.prefix + key
	if _, err := s.client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: &s.bucket, Key: &name}); err != nil {
		return fmt.Errorf("storage: delete %q: %w", key, err)
	}
	return nil
}

// Exists implements Storage.
func (s *S3) Exists(ctx context.Context, key string) (bool, error) {
	if err := checkCall(ctx, key); err != nil {
		return false, err
	}
	name := s.prefix + key
	_, err := s.client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: &s.bucket, Key: &name})
	if isNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("storage: stat %q: %w", key, err)
	}
	return true, nil
}

// List implements Storage. An upload that was never completed is not an object, so it is
// not listed.
func (s *S3) List(ctx context.Context, prefix string, fn func(key string, info ObjectInfo) error) error {
	dir := strings.TrimSuffix(prefix, "/")
	if err := checkCall(ctx, dir); err != nil {
		return err
	}
	pages := s3.NewListObjectsV2Paginator(s.client, &s3.ListObjectsV2Input{
		Bucket: &s.bucket,
		Prefix: aws.String(s.prefix + dir + "/"),
	})
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return fmt.Errorf("storage: list %q: %w", prefix, err)
		}
		for _, o := range page.Contents {
			key := strings.TrimPrefix(aws.ToString(o.Key), s.prefix)
			if strings.HasSuffix(key, "/") {
				continue // some tools create an empty object for each folder
			}
			if err := fn(key, ObjectInfo{Size: aws.ToInt64(o.Size), ModTime: aws.ToTime(o.LastModified)}); err != nil {
				return err
			}
		}
	}
	return nil
}

// isNotFound reports whether err means there is no such object. A missing bucket
// is not that: it is a configuration error.
func isNotFound(err error) bool {
	var noSuchKey *types.NoSuchKey
	var notFound *types.NotFound
	if errors.As(err, &noSuchKey) || errors.As(err, &notFound) {
		return true
	}
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) {
		switch apiErr.ErrorCode() {
		case "NoSuchKey", "NotFound":
			return true
		}
	}
	return false
}
