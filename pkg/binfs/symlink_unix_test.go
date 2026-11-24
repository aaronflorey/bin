//go:build !windows

package binfs

import (
	"os"
	"path/filepath"
	"testing"
)

func plantSymlinkDestination(t *testing.T) (dir, destination, target string) {
	t.Helper()
	dir = t.TempDir()
	target = filepath.Join(t.TempDir(), "target")
	if err := os.WriteFile(target, []byte("victim"), 0o755); err != nil {
		t.Fatal(err)
	}
	destination = filepath.Join(dir, "tool")
	if err := os.Symlink(target, destination); err != nil {
		t.Fatal(err)
	}
	return dir, destination, target
}

func assertSymlink(t *testing.T, path string) {
	t.Helper()
	if info, err := os.Lstat(path); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("symlink %s was replaced: %v", path, err)
	}
}

func TestPublishStagedRefusesSymlinkDestination(t *testing.T) {
	for _, overwrite := range []bool{false, true} {
		dir, destination, target := plantSymlinkDestination(t)
		stage := filepath.Join(dir, "tool.tmp")
		if err := os.WriteFile(stage, []byte("candidate"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := PublishStaged(stage, destination, overwrite); err == nil {
			t.Fatalf("overwrite=%v: published through a symlink", overwrite)
		}
		assertContent(t, target, "victim")
		assertSymlink(t, destination)
	}
}

func TestPublicationRefusesSymlinkDestination(t *testing.T) {
	dir, destination, target := plantSymlinkDestination(t)
	publication := stagedPublication(t, dir, "new", true)
	if _, err := publication.ReserveBackup(); err != nil {
		t.Fatal(err)
	}
	if err := publication.Publish(); err == nil {
		t.Fatal("Publish replaced a symlink destination")
	}
	assertContent(t, target, "victim")
	assertSymlink(t, destination)
}

func TestRunHelperRefusesUnprivilegedProcess(t *testing.T) {
	if ProcessElevated() {
		t.Skip("requires an unprivileged user")
	}
	target := filepath.Join(t.TempDir(), "created")
	if err := RunHelper([]string{string(opMkdir), target}); err == nil {
		t.Fatal("helper ran without elevation")
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("unprivileged helper performed the operation: %v", err)
	}
}
