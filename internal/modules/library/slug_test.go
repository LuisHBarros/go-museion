package library

import "testing"

// Only author slugs ignore word order, since "Tolkien, J.R.R." and
// "J.R.R. Tolkien" are the same person. Other names keep theirs.
func TestSlugWordOrder(t *testing.T) {
	author, err := NewAuthor("Tolkien, J.R.R.", "")
	if err != nil {
		t.Fatal(err)
	}
	genre, err := NewGenre("Science Fiction", "")
	if err != nil {
		t.Fatal(err)
	}
	publisher, err := NewPublisher("Penguin Books", "")
	if err != nil {
		t.Fatal(err)
	}
	series, err := NewSeries("The Wheel of Time")
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct{ name, got, want string }{
		{"author", author.Slug, "jrr-tolkien"},
		{"genre", genre.Slug, "science-fiction"},
		{"publisher", publisher.Slug, "penguin-books"},
		{"series", series.Slug, "the-wheel-of-time"},
	}
	for _, tt := range tests {
		if tt.got != tt.want {
			t.Errorf("%s slug = %q, want %q", tt.name, tt.got, tt.want)
		}
	}
}
