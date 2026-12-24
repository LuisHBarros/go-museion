package storage

import (
	"crypto/rand"
	"encoding/xml"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeS3 is a minimal S3 in memory, with one bucket and path-style URLs. It knows
// just the requests S3 makes.
type fakeS3 struct {
	bucket string

	mu      sync.Mutex
	objects map[string]fakeObject
	uploads map[string]map[int][]byte // upload ID, part number
	gets    int                       // GetObject requests
	fail    func(r *http.Request) bool
}

type fakeObject struct {
	data    []byte
	modTime time.Time
	etag    string
}

func newFakeS3(t *testing.T, bucket string) (*fakeS3, *httptest.Server) {
	t.Helper()
	f := &fakeS3{bucket: bucket, objects: map[string]fakeObject{}, uploads: map[string]map[int][]byte{}}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return f, srv
}

func (f *fakeS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != nil && f.fail(r) {
		writeS3Error(w, r, http.StatusForbidden, "AccessDenied") // not retried
		return
	}
	bucket, key, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	if bucket != f.bucket {
		writeS3Error(w, r, http.StatusNotFound, "NoSuchBucket")
		return
	}
	q := r.URL.Query()
	if key == "" && q.Get("list-type") == "2" {
		f.list(w, q)
		return
	}
	if key == "" {
		return // HeadBucket or CreateBucket
	}
	switch {
	case r.Method == http.MethodHead:
		f.head(w, r, key)
	case r.Method == http.MethodGet:
		f.get(w, r, key)
	case r.Method == http.MethodPut && q.Has("uploadId"):
		f.uploadPart(w, r)
	case r.Method == http.MethodPut:
		f.store(key, readBody(r))
		w.Header().Set("ETag", f.objects[key].etag)
	case r.Method == http.MethodPost && q.Has("uploads"):
		id := rand.Text()
		f.uploads[id] = map[int][]byte{}
		_, _ = fmt.Fprintf(w, "<InitiateMultipartUploadResult><Bucket>%s</Bucket><Key>%s</Key><UploadId>%s</UploadId></InitiateMultipartUploadResult>", bucket, key, id)
	case r.Method == http.MethodPost && q.Has("uploadId"):
		f.complete(w, r, bucket, key)
	case r.Method == http.MethodDelete && q.Has("uploadId"):
		delete(f.uploads, q.Get("uploadId"))
		w.WriteHeader(http.StatusNoContent)
	case r.Method == http.MethodDelete:
		delete(f.objects, key)
		w.WriteHeader(http.StatusNoContent)
	default:
		writeS3Error(w, r, http.StatusNotImplemented, "NotImplemented")
	}
}

func readBody(r *http.Request) []byte {
	data, _ := io.ReadAll(r.Body)
	return data
}

func (f *fakeS3) store(key string, data []byte) {
	f.objects[key] = fakeObject{data: data, modTime: time.Now(), etag: `"` + rand.Text() + `"`}
}

func (f *fakeS3) head(w http.ResponseWriter, r *http.Request, key string) {
	obj, ok := f.objects[key]
	if !ok {
		writeS3Error(w, r, http.StatusNotFound, "NotFound")
		return
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(obj.data)))
	w.Header().Set("Last-Modified", obj.modTime.UTC().Format(http.TimeFormat))
	w.Header().Set("ETag", obj.etag)
}

func (f *fakeS3) get(w http.ResponseWriter, r *http.Request, key string) {
	f.gets++
	obj, ok := f.objects[key]
	if !ok {
		writeS3Error(w, r, http.StatusNotFound, "NoSuchKey")
		return
	}
	if m := r.Header.Get("If-Match"); m != "" && m != obj.etag {
		writeS3Error(w, r, http.StatusPreconditionFailed, "PreconditionFailed")
		return
	}
	start := 0
	if rng := r.Header.Get("Range"); rng != "" {
		start, _ = strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(rng, "bytes="), "-"))
		if start >= len(obj.data) {
			writeS3Error(w, r, http.StatusRequestedRangeNotSatisfiable, "InvalidRange")
			return
		}
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, len(obj.data)-1, len(obj.data)))
		w.Header().Set("Content-Length", strconv.Itoa(len(obj.data)-start))
		w.WriteHeader(http.StatusPartialContent)
	}
	_, _ = w.Write(obj.data[start:])
}

// list answers with pages of two objects.
func (f *fakeS3) list(w http.ResponseWriter, q url.Values) {
	type object struct {
		Key          string
		Size         int
		LastModified string
	}
	var res struct {
		XMLName               xml.Name `xml:"ListBucketResult"`
		IsTruncated           bool
		NextContinuationToken string   `xml:",omitempty"`
		Contents              []object `xml:"Contents"`
	}
	for _, key := range slices.Sorted(maps.Keys(f.objects)) {
		if !strings.HasPrefix(key, q.Get("prefix")) || key <= q.Get("continuation-token") {
			continue
		}
		if len(res.Contents) == 2 {
			res.IsTruncated, res.NextContinuationToken = true, res.Contents[1].Key
			break
		}
		o := f.objects[key]
		res.Contents = append(res.Contents, object{key, len(o.data), o.modTime.UTC().Format(time.RFC3339)})
	}
	w.Header().Set("Content-Type", "application/xml")
	_ = xml.NewEncoder(w).Encode(res)
}

func (f *fakeS3) uploadPart(w http.ResponseWriter, r *http.Request) {
	parts, ok := f.uploads[r.URL.Query().Get("uploadId")]
	if !ok {
		writeS3Error(w, r, http.StatusNotFound, "NoSuchUpload")
		return
	}
	number, _ := strconv.Atoi(r.URL.Query().Get("partNumber"))
	parts[number] = readBody(r)
	w.Header().Set("ETag", fmt.Sprintf(`"part-%d"`, number))
}

func (f *fakeS3) complete(w http.ResponseWriter, r *http.Request, bucket, key string) {
	id := r.URL.Query().Get("uploadId")
	parts, ok := f.uploads[id]
	if !ok {
		writeS3Error(w, r, http.StatusNotFound, "NoSuchUpload")
		return
	}
	var req struct {
		Parts []struct{ PartNumber int } `xml:"Part"`
	}
	if err := xml.Unmarshal(readBody(r), &req); err != nil || len(req.Parts) == 0 {
		writeS3Error(w, r, http.StatusBadRequest, "MalformedXML")
		return
	}
	var data []byte
	for _, p := range req.Parts {
		data = append(data, parts[p.PartNumber]...)
	}
	delete(f.uploads, id)
	f.store(key, data)
	_, _ = fmt.Fprintf(w, "<CompleteMultipartUploadResult><Bucket>%s</Bucket><Key>%s</Key><ETag>%s</ETag></CompleteMultipartUploadResult>", bucket, key, f.objects[key].etag)
}

func writeS3Error(w http.ResponseWriter, r *http.Request, status int, code string) {
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		_, _ = fmt.Fprintf(w, "<Error><Code>%s</Code><Message>%s</Message></Error>", code, code)
	}
}

// keys returns the stored keys, sorted.
func (f *fakeS3) keys() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var keys []string
	for k := range f.objects {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func (f *fakeS3) pendingUploads() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.uploads)
}

func (f *fakeS3) getCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.gets
}
