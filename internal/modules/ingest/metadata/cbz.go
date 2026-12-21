package metadata

import (
	"archive/zip"
	"context"
	"io"
	"slices"

	"go-museion/internal/platform/comic"
)

// CBZ reads a comic in a ZIP archive: its ComicInfo.xml and its first page.
type CBZ struct{}

// Parse implements Parser.
func (CBZ) Parse(ctx context.Context, r io.ReaderAt, size int64) (*Metadata, error) {
	files, src, err := zipFiles(ctx, r, size)
	if err != nil {
		return nil, err
	}
	info, pages := comicFiles(files)
	m := &Metadata{}
	if info != nil {
		m = parseComicInfo(readZipXML(info))
	}
	for _, page := range pages[:min(len(pages), maxCoverTries)] {
		if m.Cover, err = readZipCover(page.file); err == nil {
			break
		}
	}
	if err := src.failure(ctx); err != nil {
		return nil, err
	}
	return m, nil
}

type comicPage struct {
	name string
	file *zip.File
}

// comicFiles returns the ComicInfo.xml, or nil, and the images in reading order.
func comicFiles(files []*zip.File) (info *zip.File, pages []comicPage) {
	infoDepth := 0
	for _, f := range files {
		name := comic.CleanName(f.Name)
		switch {
		case comic.IsImage(name):
			pages = append(pages, comicPage{name, f})
		case isComicInfo(name) && (info == nil || comicDepth(name) < infoDepth):
			info, infoDepth = f, comicDepth(name)
		}
	}
	slices.SortFunc(pages, func(a, b comicPage) int { return comic.ComparePages(a.name, b.name) })
	return info, pages
}
