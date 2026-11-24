package binfs

import (
	"os"
	"path/filepath"
	"testing"
)

func writeStagePair(t *testing.T) (stage, destination string) {
	t.Helper()
	dir := t.TempDir()
	stage, destination = filepath.Join(dir, "tool.tmp"), filepath.Join(dir, "tool")
	if err := os.WriteFile(destination, []byte("existing"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stage, []byte("candidate"), 0o755); err != nil {
		t.Fatal(err)
	}
	return stage, destination
}

func TestPublishStagedWithoutOverwriteKeepsExistingDestination(t *testing.T) {
	stage, destination := writeStagePair(t)
	if err := PublishStaged(stage, destination, false); err == nil {
		t.Fatal("expected existing destination to reject non-overwrite publication")
	}
	if contents, _ := os.ReadFile(destination); string(contents) != "existing" {
		t.Fatalf("destination bytes = %q, want existing bytes", contents)
	}
	if _, err := os.Stat(stage); err != nil {
		t.Fatalf("stage owned by failed publication was removed: %v", err)
	}
}

func TestPublishStagedOverwriteReplacesDestination(t *testing.T) {
	stage, destination := writeStagePair(t)
	if err := PublishStaged(stage, destination, true); err != nil {
		t.Fatal(err)
	}
	if contents, _ := os.ReadFile(destination); string(contents) != "candidate" {
		t.Fatalf("destination bytes = %q, want candidate bytes", contents)
	}
	if _, err := os.Lstat(stage); !os.IsNotExist(err) {
		t.Fatalf("published stage still exists, err = %v", err)
	}
}

func TestPublishStagedWithoutOverwriteCreatesNewDestination(t *testing.T) {
	stage, destination := writeStagePair(t)
	if err := os.Remove(destination); err != nil {
		t.Fatal(err)
	}
	if err := PublishStaged(stage, destination, false); err != nil {
		t.Fatal(err)
	}
	if contents, _ := os.ReadFile(destination); string(contents) != "candidate" {
		t.Fatalf("destination bytes = %q, want candidate bytes", contents)
	}
	if _, err := os.Lstat(stage); !os.IsNotExist(err) {
		t.Fatalf("published stage still exists, err = %v", err)
	}
}
