package binfs

import (
	"errors"
	"io"
	"os"
	"strings"
	"testing"
)

func TestCreateTempFromCopiesSource(t *testing.T) {
	dir := t.TempDir()
	path, err := CreateTempFrom(dir, "copy-*.txt", strings.NewReader("payload"))
	if err != nil {
		t.Fatal(err)
	}
	if content, err := os.ReadFile(path); err != nil || string(content) != "payload" {
		t.Fatalf("content = %q, %v", content, err)
	}
}

func TestCreateTempFromRemovesFileWhenCopyFails(t *testing.T) {
	dir := t.TempDir()
	copyErr := errors.New("read failed")
	if _, err := CreateTempFrom(dir, "copy-*", io.MultiReader(strings.NewReader("partial"), failingReader{copyErr})); !errors.Is(err, copyErr) {
		t.Fatalf("error = %v, want %v", err, copyErr)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("leftover files = %v, %v", entries, err)
	}
}

type failingReader struct{ err error }

func (r failingReader) Read([]byte) (int, error) { return 0, r.err }
