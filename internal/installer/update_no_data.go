package installer

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"io"
	"path"
)

// errHasData means that the server has more than an empty installation.
var errHasData = errors.New("the database of the server is missing or empty, but its folder is not: see that DB_NAME is" +
	" right and that no file was lost")

// checkNoData returns nil only if the folder of the SQLite file name has nothing but folders
// and that file, without content. All else means that the name is wrong or a file was lost.
func (d docker) checkNoData(ctx context.Context, name string) error {
	folder := path.Dir(name)
	r, w := io.Pipe()
	read := make(chan error, 1)
	go func() {
		err := onlyEmpty(r, path.Join(path.Base(folder), path.Base(name)))
		// Docker then stops: a library can be large.
		_ = r.Close()
		read <- err
	}()
	streamErr := d.run.stream(ctx, d.dir, w, d.compose("cp", "server:"+folder, "-")...)
	_ = w.CloseWithError(streamErr) // without an error, the reader gets the end
	err := <-read
	// If the reader stopped first, docker failed only because of that.
	if streamErr != nil && (err == nil || errors.Is(err, streamErr)) {
		return fmt.Errorf("list the files of the server: %w", streamErr)
	}
	return err
}

// onlyEmpty reads a tar of a folder until its end or the first thing that is neither a
// folder nor the file with that name, without content.
func onlyEmpty(r io.Reader, file string) error {
	archive := tar.NewReader(r)
	for n := 0; ; n++ {
		entry, err := archive.Next()
		if errors.Is(err, io.EOF) && n > 0 {
			_, err = io.Copy(io.Discard, r) // what follows the end, so that docker ends well
			return err
		}
		if err != nil {
			return fmt.Errorf("read the list of files of the server: %w", err)
		}
		isEmptyFile := entry.Typeflag == tar.TypeReg && entry.Size == 0 && path.Clean(entry.Name) == file
		if entry.Typeflag != tar.TypeDir && !isEmptyFile {
			return fmt.Errorf("%w (it has %s)", errHasData, entry.Name)
		}
	}
}
