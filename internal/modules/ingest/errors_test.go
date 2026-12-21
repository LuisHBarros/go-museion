package ingest

import (
	"strings"
	"testing"
)

func TestDuplicateErrorNamesTheBook(t *testing.T) {
	err := &DuplicateError{BookID: 42}
	if !strings.Contains(err.Error(), "book 42") {
		t.Errorf("error = %q, want it to name book 42", err)
	}
}
