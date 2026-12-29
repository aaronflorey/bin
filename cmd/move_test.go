package cmd

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/aaronflorey/bin/pkg/config"
)

func seedMoveTarget(t *testing.T) (source string, destDir string) {
	t.Helper()
	dir := setupTestConfig(t)
	source = filepath.Join(dir, "bat")
	if err := os.WriteFile(source, []byte("bat-content"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := config.UpsertBinaries(&config.Binary{
		Path:       source,
		RemoteName: "bat",
		Version:    "1.2.3",
		Hash:       "abc",
		Pinned:     true,
	}); err != nil {
		t.Fatal(err)
	}
	return source, t.TempDir()
}

func runMove(t *testing.T, args ...string) error {
	t.Helper()
	cmd := newMoveCmd().cmd
	cmd.SetArgs(args)
	return cmd.Execute()
}

func TestMoveDirectoryAndFullPathResolveToSameDestination(t *testing.T) {
	for name, target := range map[string]func(dir string) string{
		"directory":          func(dir string) string { return dir },
		"trailing separator": func(dir string) string { return dir + string(filepath.Separator) },
		"full path":          func(dir string) string { return filepath.Join(dir, "bat") },
	} {
		t.Run(name, func(t *testing.T) {
			source, destDir := seedMoveTarget(t)
			want := filepath.Join(destDir, "bat")

			if err := runMove(t, source, target(destDir)); err != nil {
				t.Fatalf("move: %v", err)
			}

			content, err := os.ReadFile(want)
			if err != nil || string(content) != "bat-content" {
				t.Fatalf("destination content = %q, %v", content, err)
			}
			// Windows has no permission bits to carry over.
			if info, _ := os.Stat(want); runtime.GOOS != "windows" && info.Mode().Perm() != 0o750 {
				t.Fatalf("destination mode = %v, want 0750", info.Mode().Perm())
			}
			if _, err := os.Lstat(source); !os.IsNotExist(err) {
				t.Fatalf("source still exists: %v", err)
			}
			bins := config.Get().Bins
			if _, ok := bins[source]; ok {
				t.Fatal("old record was kept")
			}
			moved := bins[want]
			if moved == nil || moved.Path != want || moved.Version != "1.2.3" || !moved.Pinned || moved.Hash != "abc" {
				t.Fatalf("moved record = %+v", moved)
			}
		})
	}
}

func TestMoveToFullPathCanRename(t *testing.T) {
	source, destDir := seedMoveTarget(t)
	want := filepath.Join(destDir, "b")
	t.Setenv("PATH", t.TempDir())

	if err := runMove(t, "bat", want); err != nil {
		t.Fatalf("move: %v", err)
	}
	if config.Get().Bins[want] == nil {
		t.Fatalf("record not stored under %s", want)
	}
	if _, err := os.Lstat(source); !os.IsNotExist(err) {
		t.Fatalf("source still exists: %v", err)
	}
}

func TestMoveRejectsUnmanagedBinary(t *testing.T) {
	setupTestConfig(t)
	t.Setenv("PATH", t.TempDir())
	unmanaged := filepath.Join(t.TempDir(), "other")
	if err := os.WriteFile(unmanaged, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := runMove(t, unmanaged, t.TempDir()); err == nil {
		t.Fatal("expected an error for an unmanaged binary")
	}
	if _, err := os.Stat(unmanaged); err != nil {
		t.Fatalf("unmanaged file was touched: %v", err)
	}
}

func TestMoveRejectsSystemPackage(t *testing.T) {
	dir := setupTestConfig(t)
	path := filepath.Join(dir, "pkg")
	if err := config.UpsertBinaries(&config.Binary{Path: path, InstallMode: config.InstallModeSystemPackage}); err != nil {
		t.Fatal(err)
	}

	err := runMove(t, path, t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "system package") {
		t.Fatalf("err = %v, want system package rejection", err)
	}
}

func TestMoveLeavesEverythingWhenDestinationExists(t *testing.T) {
	source, destDir := seedMoveTarget(t)
	existing := filepath.Join(destDir, "bat")
	if err := os.WriteFile(existing, []byte("other"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := runMove(t, source, destDir); err == nil {
		t.Fatal("expected an error when the destination exists")
	}
	if content, _ := os.ReadFile(existing); string(content) != "other" {
		t.Fatalf("existing destination was overwritten: %q", content)
	}
	if _, err := os.Stat(source); err != nil {
		t.Fatalf("source was removed: %v", err)
	}
	if config.Get().Bins[source] == nil {
		t.Fatal("record was changed")
	}
}

func TestMoveRejectsCurrentLocation(t *testing.T) {
	source, _ := seedMoveTarget(t)

	if err := runMove(t, source, filepath.Dir(source)); err == nil {
		t.Fatal("expected an error moving a binary onto itself")
	}
	if _, err := os.Stat(source); err != nil {
		t.Fatalf("source was removed: %v", err)
	}
}
