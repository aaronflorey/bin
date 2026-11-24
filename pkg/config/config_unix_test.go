//go:build !windows

package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPreferredDefaultPathCreatesMissingDirectory(t *testing.T) {
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)

	got := preferredDefaultPath()
	want := filepath.Join(homeDir, ".local", "bin")
	if got != want {
		t.Fatalf("unexpected path: got %q, want %q", got, want)
	}

	info, err := os.Stat(want)
	if err != nil {
		t.Fatalf("stat %q: %v", want, err)
	}
	if !info.IsDir() {
		t.Fatalf("expected %q to be a directory", want)
	}
}
