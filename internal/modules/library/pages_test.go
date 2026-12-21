package library

import (
	"testing"

	"go-museion/internal/platform/comic"
)

func TestPageCache(t *testing.T) {
	var c pageCache
	pages := []comic.Page{{Name: "1.jpg"}}
	for id := int64(1); id <= 64; id++ {
		c.put(pageKey{id, "a"}, pages)
	}
	if c.get(pageKey{1, "a"}) == nil {
		t.Fatal("missing first book")
	}
	c.put(pageKey{1, "b"}, []comic.Page{{Name: "new.jpg"}})
	if c.get(pageKey{2, "a"}) != nil || c.get(pageKey{1, "b"})[0].Name != "new.jpg" || c.get(pageKey{1, "a"})[0].Name != "1.jpg" {
		t.Fatal("incorrect eviction or stale pages")
	}
}
