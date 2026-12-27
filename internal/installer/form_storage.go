package installer

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
)

const (
	// What the RustFS that is started next to the server has, see compose.rustfs.yaml.
	rustfsBucket   = "museion"
	rustfsEndpoint = "http://rustfs:9000"
	// ownRustFSEndpoint is where a RustFS on this computer listens by default.
	ownRustFSEndpoint = "http://localhost:9000"
	// choiceLocal is storageLocal as an answer of a choice, which should not be empty.
	choiceLocal = "local"
)

// askS3 asks where the books go, and what is needed for that.
func (f *form) askS3(ctx context.Context, a *answers) error {
	kind, err := f.askStorageKind(ctx, a)
	if err != nil {
		return err
	}
	if kind == storageLocal {
		a.S3 = s3{}
		return nil
	}
	b := a.S3
	if b.Kind != kind {
		b = newS3(kind) // the values of another kind are no defaults for this one
	}
	if kind == storageRustFS {
		if b.AccessKey == "" {
			b.AccessKey, b.SecretKey = rand.Text(), rand.Text()
		}
		b.Folder = rustfsFolder(a.DataDir)
		a.S3 = b
		return nil
	}
	if err := f.askBucket(ctx, &b); err != nil {
		return err
	}
	if err := f.askKeys(ctx, &b); err != nil {
		return err
	}
	a.S3 = b
	return nil
}

// newS3 has the defaults of a kind of storage.
func newS3(kind string) s3 {
	s := s3{Kind: kind}
	switch kind {
	case storageRustFS:
		s.Bucket, s.Endpoint, s.PathStyle = rustfsBucket, rustfsEndpoint, true
	case storageOwnRustFS:
		s.Endpoint, s.PathStyle = ownRustFSEndpoint, true
	case storageOther:
		s.PathStyle = true
	}
	return s
}

// askStorageKind asks for the kind, again while RustFS cannot have its folder.
func (f *form) askStorageKind(ctx context.Context, a *answers) (string, error) {
	choice := cmp.Or(a.S3.Kind, choiceLocal)
	for {
		err := f.show(ctx, f.choose(question{
			title: "Where to keep the books",
			help: "Your books and their covers. Object storage (S3-compatible) can be on this computer " +
				"or elsewhere; uploads in progress still need space here. RustFS is the recommended object " +
				"storage: the one started for you is about 1.1 GB to download.",
		}, &choice,
			newOption("On this computer, with the other data", choiceLocal),
			newOption("RustFS, started for you next to the server (recommended object storage)", storageRustFS),
			newOption("A RustFS server I already have", storageOwnRustFS),
			newOption("Amazon S3", storageAmazon),
			newOption("Another S3-compatible service (Cloudflare R2, Backblaze B2, MinIO, Garage and others)",
				storageOther),
		))
		switch {
		case err != nil:
			return "", err
		case choice == choiceLocal:
			return storageLocal, nil
		case choice != storageRustFS:
			return choice, nil
		}
		err = checkRustFSFolder(*a)
		if err == nil {
			return choice, nil
		}
		f.problem(err.Error())
		choice = choiceLocal
	}
}

// rustfsFolder is where the RustFS next to the server keeps its data if the server
// keeps its own in the folder dataDir. Without one, both use Docker volumes.
func rustfsFolder(dataDir string) string {
	if dataDir == "" {
		return ""
	}
	return dataDir + "-rustfs"
}

// checkRustFSFolder applies the rules of the data folder to the folder of RustFS.
func checkRustFSFolder(a answers) error {
	folder := rustfsFolder(a.DataDir)
	if folder == "" {
		return nil
	}
	// Compose reads a colon as the end of the folder in compose.rustfs.yaml.
	if strings.Contains(folder, ":") {
		return errors.New("RustFS cannot use a data folder with a colon in its path: go back and pick another folder")
	}
	err := checkDataOverlap(folder, a.Dir)
	if err == nil && a.ImportDir != "" {
		err = checkImportOverlap(a.ImportDir, a.DataDir)
	}
	// One that .env names is of this installation, and has what RustFS put in it.
	if err == nil && !hasEnvLine(a.Dir, rustfsDataKey, folder) {
		err = checkDataDir(folder)
	}
	if err != nil {
		return fmt.Errorf("RustFS would keep its data in %s: %w", folder, err)
	}
	return nil
}

func (f *form) askBucket(ctx context.Context, b *s3) error {
	bucket := f.input(question{
		title: "Bucket",
		help:  "The name of the bucket, which must already exist.",
	}, &b.Bucket, checkBucket)
	prefix := f.input(question{
		title: "Folder in the bucket",
		help:  "Optional. Keeps the books under this name, apart from other things.",
	}, &b.Prefix, checkPrefix)
	var fields []field
	switch b.Kind {
	case storageAmazon:
		fields = []field{bucket, f.input(question{
			title: "Region",
			help:  "Where the bucket is, such as eu-west-1.",
		}, &b.Region, checkAmazonRegion), prefix}
	case storageOwnRustFS:
		fields = []field{f.endpoint(b, "The web address of your RustFS. localhost is this computer: it must "+
			"then accept connections from Docker containers, not only on 127.0.0.1."), bucket, prefix}
	default:
		fields = []field{
			f.endpoint(b, "The web address of the service, which your provider gives you."),
			bucket,
			f.input(question{
				title: "Region",
				help:  "Such as auto or eu-central-003. Empty if your provider has none.",
			}, &b.Region, checkRegion),
			prefix,
			f.yesNo(question{
				title: "Path-style addresses?",
				help:  "Yes suits most services. Say No if your provider wants the bucket in the address.",
			}, &b.PathStyle),
		}
	}
	if err := f.show(ctx, fields...); err != nil {
		return err
	}
	trim(&b.Bucket, &b.Region, &b.Endpoint, &b.Prefix)
	// The server drops the slash too.
	b.Prefix = strings.TrimSuffix(b.Prefix, "/")
	return nil
}

func (f *form) endpoint(b *s3, help string) field {
	return f.input(question{title: "Endpoint", help: help}, &b.Endpoint, func(s string) error {
		if err := required(s); err != nil {
			return err
		}
		return checkEndpoint(s)
	})
}

func checkAmazonRegion(s string) error {
	if err := required(s); err != nil {
		return err
	}
	return checkRegion(s)
}

// askKeys asks for the keys. Only Amazon can do without them, with an IAM role.
func (f *form) askKeys(ctx context.Context, b *s3) error {
	help := "The name half of the key to the bucket."
	check := requiredLine
	if b.Kind == storageAmazon {
		help += " Leave both keys empty if this computer gets access by itself (an IAM role)."
		check = plainLine
	}
	err := f.show(ctx, f.secret(question{title: "Access key", help: help}, &b.AccessKey, check))
	if err != nil {
		return err
	}
	trim(&b.AccessKey)
	if b.AccessKey != "" {
		err = f.show(ctx, f.secret(question{
			title: "Secret key",
			help:  "The secret half of the key. It is not shown.",
		}, &b.SecretKey, requiredLine))
		if err != nil {
			return err
		}
		trim(&b.SecretKey)
	} else {
		b.SecretKey = ""
	}
	// Accessible mode gives "" if the password could not be read.
	if b.SecretKey == "" && (b.AccessKey != "" || b.Kind != storageAmazon) {
		return errNoTerminal
	}
	return nil
}

// storageText says in the summary where the books go. It never has a key.
func storageText(s s3) string {
	var text string
	switch s.Kind {
	case storageLocal:
		return "with the other data"
	case storageRustFS:
		text = "RustFS, started next to the server, bucket " + s.Bucket
		if s.Folder != "" {
			text += ", its data in " + s.Folder
		}
		return text
	case storageOwnRustFS:
		text = "my RustFS server, bucket " + s.Bucket
	case storageAmazon:
		text = "Amazon S3, bucket " + s.Bucket
	default:
		text = "S3-compatible storage, bucket " + s.Bucket
	}
	if s.Prefix != "" {
		text += ", folder " + s.Prefix
	}
	if s.Region != "" {
		text += ", region " + s.Region
	}
	if s.Endpoint != "" {
		text += ", at " + s.Endpoint
	}
	if s.PathStyle {
		text += ", path-style"
	}
	return text
}

// keysText says in the summary where the keys come from.
func keysText(s s3) string {
	switch {
	case s.Kind == storageRustFS:
		return "generated, kept in .env"
	case s.AccessKey == "":
		return "none (IAM role)"
	}
	return "given, not shown"
}
