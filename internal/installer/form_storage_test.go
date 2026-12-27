package installer

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The screens of the storage questions, for the tests of the whole form in form_test.go.

func keptLocalStorage() screen { return unchanged("Where to keep the books", 1) }

// droppedStorage goes from Amazon S3 back to this computer.
func droppedStorage() screen { return screen{"Where to keep the books", []string{"up:3"}} }

var everyStorage = s3{
	Kind: storageOther, Bucket: "my-books", Region: "eu-west-1", Endpoint: "https://s3.example.com",
	Prefix: "shelf", PathStyle: true, AccessKey: "AKIAEXAMPLE", SecretKey: "s3-secret",
}

func everyStorageScreens() []screen {
	return []screen{
		{"Where to keep the books", []string{"down:4"}},
		{"Endpoint", []string{"=https://s3.example.com", "=my-books", "=eu-west-1", "=shelf/", ""}},
		{"Access key", []string{"=AKIAEXAMPLE"}},
		{"Secret key", []string{"=s3-secret"}},
	}
}

func keptStorageScreens() []screen {
	return []screen{
		keptLocalStorage(), unchanged("Endpoint", 5), unchanged("Access key", 1), unchanged("Secret key", 1),
	}
}

var askedStorage = s3{Kind: storageAmazon, Bucket: "books", Region: "eu-west-1"}

func askedStorageScreens() []screen {
	return []screen{
		{"Where to keep the books", []string{"down:3"}},
		{"Bucket", []string{"=books", "=eu-west-1", ""}},
		unchanged("Access key", 1),
	}
}

// filled answers the storage questions: each field takes the next of the values given
// for its title, or keeps its own. A value that the field refuses ends the test.
type filled struct {
	t        *testing.T
	values   map[string][]string
	asked    []string
	problems []string
}

func (s *filled) show(_ context.Context, fields ...field) error {
	t := s.t
	t.Helper()
	for _, fd := range fields {
		s.asked = append(s.asked, fd.title)
		values := s.values[fd.title]
		var value string
		given := len(values) > 0
		if given {
			value, s.values[fd.title] = values[0], values[1:]
		}
		if value == "leave" {
			return ErrCancelled
		}
		if fd.kind == yesNoField {
			if given {
				*fd.flag = value == "y"
			}
			continue
		}
		if given {
			*fd.value = value
		}
		if err := fd.validate(*fd.value); err != nil {
			s.problems = append(s.problems, fd.title+": "+err.Error())
			return ErrCancelled
		}
	}
	return nil
}

func filledForm(t *testing.T, values map[string][]string) (*form, *filled) {
	t.Helper()
	f := newForm(formOptions(io.Discard))
	s := &filled{t: t, values: values}
	f.show = s.show
	return f, s
}

const storageQuestion = "Where to keep the books"

func TestAskStorageKinds(t *testing.T) {
	keys := map[string][]string{"Access key": {" id "}, "Secret key": {" secret "}}
	for name, tc := range map[string]struct {
		values map[string][]string
		want   s3
		asked  string
	}{
		"this computer": {
			values: map[string][]string{},
			asked:  storageQuestion,
		},
		"my RustFS": {
			values: map[string][]string{storageQuestion: {storageOwnRustFS}, "Bucket": {" books "}, "Folder in the bucket": {"a/"}},
			want: s3{
				Kind: storageOwnRustFS, Endpoint: "http://localhost:9000", Bucket: "books", Prefix: "a",
				PathStyle: true, AccessKey: "id", SecretKey: "secret",
			},
			asked: storageQuestion + ",Endpoint,Bucket,Folder in the bucket,Access key,Secret key",
		},
		"Amazon": {
			values: map[string][]string{storageQuestion: {storageAmazon}, "Bucket": {"books"}, "Region": {"eu-west-1"}},
			want:   s3{Kind: storageAmazon, Bucket: "books", Region: "eu-west-1", AccessKey: "id", SecretKey: "secret"},
			asked:  storageQuestion + ",Bucket,Region,Folder in the bucket,Access key,Secret key",
		},
		"another": {
			values: map[string][]string{
				storageQuestion: {storageOther}, "Endpoint": {"http://127.0.0.1:9000"}, "Bucket": {"books"},
				"Path-style addresses?": {"n"},
			},
			want: s3{Kind: storageOther, Endpoint: "http://127.0.0.1:9000", Bucket: "books", AccessKey: "id", SecretKey: "secret"},
			asked: storageQuestion + ",Endpoint,Bucket,Region,Folder in the bucket,Path-style addresses?," +
				"Access key,Secret key",
		},
	} {
		t.Run(name, func(t *testing.T) {
			for title, v := range keys {
				tc.values[title] = v
			}
			f, s := filledForm(t, tc.values)
			var a answers
			if err := f.askS3(t.Context(), &a); err != nil {
				t.Fatal(err, s.problems)
			}
			if a.S3 != tc.want {
				t.Errorf("got %+v\nwant %+v", a.S3, tc.want)
			}
			if got := strings.Join(s.asked, ","); got != tc.asked {
				t.Errorf("asked %s\nwant  %s", got, tc.asked)
			}
		})
	}
}

// Nothing is asked for the RustFS that the installer starts, and its keys stay.
func TestAskStorageRustFS(t *testing.T) {
	f, s := filledForm(t, map[string][]string{storageQuestion: {storageRustFS}})
	dir := t.TempDir()
	a := answers{
		Dir: filepath.Join(dir, "museion"), DataDir: filepath.Join(dir, "data"),
		S3: s3{Kind: storageAmazon, Bucket: "old", Region: "old", AccessKey: "old", SecretKey: "old"},
	}
	if err := f.askS3(t.Context(), &a); err != nil {
		t.Fatal(err)
	}
	first := a.S3
	want := s3{
		Kind: storageRustFS, Bucket: "museion", Endpoint: "http://rustfs:9000", PathStyle: true,
		AccessKey: first.AccessKey, SecretKey: first.SecretKey, Folder: a.DataDir + "-rustfs",
	}
	if first != want || len(first.AccessKey) < 16 || len(first.SecretKey) < 16 || first.AccessKey == first.SecretKey {
		t.Errorf("got kind %q, folder %q", first.Kind, first.Folder)
	}
	if err := f.askS3(t.Context(), &a); err != nil || a.S3 != first {
		t.Errorf("asked again: %v, changed: %v", err, a.S3 != first)
	}
	if len(s.asked) != 2 {
		t.Errorf("asked %v", s.asked)
	}
}

func TestAskStorageRefuses(t *testing.T) {
	for name, tc := range map[string]struct {
		values map[string][]string
		want   string
	}{
		"no endpoint": {
			map[string][]string{storageQuestion: {storageOther}, "Endpoint": {""}}, "Endpoint: this is required",
		},
		"no region at Amazon": {
			map[string][]string{storageQuestion: {storageAmazon}, "Bucket": {"books"}}, "Region: this is required",
		},
		"no key elsewhere": {
			map[string][]string{storageQuestion: {storageOwnRustFS}, "Bucket": {"books"}}, "Access key: this is required",
		},
		"no secret key": {
			map[string][]string{storageQuestion: {storageAmazon}, "Bucket": {"books"}, "Region": {"r"}, "Access key": {"id"}},
			"Secret key: this is required",
		},
	} {
		f, s := filledForm(t, tc.values)
		a := answers{}
		err := f.askS3(t.Context(), &a)
		if !errors.Is(err, ErrCancelled) || a.S3 != (s3{}) || strings.Join(s.problems, ",") != tc.want {
			t.Errorf("%s: %v, %v", name, err, s.problems)
		}
	}
}

// Accessible mode gives "" for a password that it could not read.
func TestAskKeysWithoutTerminal(t *testing.T) {
	f, _ := filledForm(t, nil)
	f.show = func(context.Context, ...field) error { return nil }
	if err := f.askKeys(t.Context(), &s3{Kind: storageOther}); !errors.Is(err, errNoTerminal) {
		t.Error(err)
	}
	b := s3{Kind: storageAmazon, SecretKey: "left"}
	if err := f.askKeys(t.Context(), &b); err != nil || b.SecretKey != "" {
		t.Errorf("IAM role: %v, secret left: %v", err, b.SecretKey != "")
	}
}

func TestRustFSFolderRules(t *testing.T) {
	base := t.TempDir()
	full := filepath.Join(base, "full")
	if err := os.MkdirAll(filepath.Join(full+"-rustfs", "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	ours := answers{Dir: filepath.Join(base, "museion"), DataDir: full}
	if err := os.MkdirAll(ours.Dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		a    answers
		want string
	}{
		"a volume":              {answers{}, ""},
		"new":                   {answers{Dir: ours.Dir, DataDir: filepath.Join(base, "data")}, ""},
		"a colon":               {answers{Dir: ours.Dir, DataDir: filepath.Join(base, "a:b")}, "colon"},
		"not empty":             {ours, "not empty"},
		"holds the files":       {answers{Dir: filepath.Join(base, "x-rustfs"), DataDir: filepath.Join(base, "x")}, "installation files"},
		"inside the import one": {answers{Dir: ours.Dir, DataDir: filepath.Join(base, "data"), ImportDir: base}, "overlaps"},
	} {
		err := checkRustFSFolder(tc.a)
		if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// One that .env names has what RustFS put in it.
	env := envLine(rustfsDataKey, full+"-rustfs") + "\n"
	if err := os.WriteFile(filepath.Join(ours.Dir, envFile), []byte(env), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := checkRustFSFolder(ours); err != nil {
		t.Error(err)
	}
}

// After a folder that RustFS cannot have, the question comes back.
func TestAskStorageAgainAfterABadFolder(t *testing.T) {
	f, s := filledForm(t, map[string][]string{storageQuestion: {storageRustFS, "leave"}})
	a := answers{DataDir: "/srv/a:b"}
	if err := f.askS3(t.Context(), &a); !errors.Is(err, ErrCancelled) || len(s.asked) != 2 {
		t.Errorf("%v, asked %v", err, s.asked)
	}
}

func TestStorageAndKeysText(t *testing.T) {
	for want, s := range map[string]s3{
		"with the other data":                                                       {},
		"RustFS, started next to the server, bucket museion":                        newS3(storageRustFS),
		"RustFS, started next to the server, bucket museion, its data in /d-rustfs": {Kind: storageRustFS, Bucket: "museion", Folder: "/d-rustfs"},
		"my RustFS server, bucket b, at http://localhost:9000, path-style":          {Kind: storageOwnRustFS, Bucket: "b", Endpoint: "http://localhost:9000", PathStyle: true},
		"Amazon S3, bucket b, folder f, region r":                                   {Kind: storageAmazon, Bucket: "b", Prefix: "f", Region: "r"},
		"S3-compatible storage, bucket b, at https://e":                             {Kind: storageOther, Bucket: "b", Endpoint: "https://e"},
	} {
		if got := storageText(s); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	for want, s := range map[string]s3{
		"generated, kept in .env": {Kind: storageRustFS, AccessKey: "a"},
		"none (IAM role)":         {Kind: storageAmazon},
		"given, not shown":        {Kind: storageOther, AccessKey: "a"},
	} {
		if got := keysText(s); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}
