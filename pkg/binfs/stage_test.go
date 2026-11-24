package binfs

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aaronflorey/bin/pkg/digest"
)

func accept(string) error { return nil }

func TestStageRecordsHashAndCreatesMissingDirectory(t *testing.T) {
	destination := filepath.Join(t.TempDir(), "nested", "tool")
	staged, err := New(true).Stage(destination, strings.NewReader("payload"), accept)
	if err != nil {
		t.Fatal(err)
	}
	if want := digest.Bytes([]byte("payload")); staged.Hash != want {
		t.Fatalf("Hash = %s, want %s", staged.Hash, want)
	}
	assertContent(t, staged.Path, "payload")
	if filepath.Dir(staged.Path) != filepath.Dir(destination) {
		t.Fatalf("stage %s is not beside destination %s", staged.Path, destination)
	}
}

func TestStageRejectedByFinalizeLeavesNothingBehind(t *testing.T) {
	dir := t.TempDir()
	rejected := errors.New("not runnable")
	_, err := New(true).Stage(filepath.Join(dir, "tool"), strings.NewReader("<html>error page</html>"), func(string) error { return rejected })
	if !errors.Is(err, rejected) {
		t.Fatalf("Stage error = %v, want finalize rejection", err)
	}
	assertDirEmpty(t, dir)
}

func TestDiscardRemovesStagedFile(t *testing.T) {
	staged, err := New(true).Stage(filepath.Join(t.TempDir(), "tool"), strings.NewReader("payload"), accept)
	if err != nil {
		t.Fatal(err)
	}
	staged.Discard()
	if _, err := os.Lstat(staged.Path); !os.IsNotExist(err) {
		t.Fatalf("staged file remains: %v", err)
	}
	(*Staged)(nil).Discard()
}

func stagedPublication(t *testing.T, dir, content string, overwrite bool) *Publication {
	t.Helper()
	staged, err := New(true).Stage(filepath.Join(dir, "tool"), strings.NewReader(content), accept)
	if err != nil {
		t.Fatal(err)
	}
	return NewPublication(staged, filepath.Join(dir, "tool"), overwrite)
}

func writeExisting(t *testing.T, dir, content string) string {
	t.Helper()
	destination := filepath.Join(dir, "tool")
	if err := os.WriteFile(destination, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
	return destination
}

func TestPublicationReplacesAndRollsBack(t *testing.T) {
	dir := t.TempDir()
	destination := writeExisting(t, dir, "old")
	publication := stagedPublication(t, dir, "new", true)
	backup, err := publication.ReserveBackup()
	if err != nil {
		t.Fatal(err)
	}
	if err := publication.Publish(); err != nil {
		t.Fatal(err)
	}
	assertContent(t, destination, "new")
	assertContent(t, backup, "old")

	if err := publication.Rollback(); err != nil {
		t.Fatal(err)
	}
	assertContent(t, destination, "old")
	if _, err := os.Lstat(backup); !os.IsNotExist(err) {
		t.Fatalf("backup remains after rollback: %v", err)
	}
}

func TestPublicationCleanupDropsBackupOnceFinal(t *testing.T) {
	dir := t.TempDir()
	destination := writeExisting(t, dir, "old")
	publication := stagedPublication(t, dir, "new", true)
	backup, err := publication.ReserveBackup()
	if err != nil {
		t.Fatal(err)
	}
	if err := publication.Publish(); err != nil {
		t.Fatal(err)
	}
	if err := publication.Cleanup(); err != nil {
		t.Fatal(err)
	}
	assertContent(t, destination, "new")
	if _, err := os.Lstat(backup); !os.IsNotExist(err) {
		t.Fatalf("backup remains after cleanup: %v", err)
	}
}

func TestPublicationRollbackOfNewInstallRemovesIt(t *testing.T) {
	dir := t.TempDir()
	publication := stagedPublication(t, dir, "new", false)
	if _, err := publication.ReserveBackup(); err != nil {
		t.Fatal(err)
	}
	if err := publication.Publish(); err != nil {
		t.Fatal(err)
	}
	if err := publication.Rollback(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(dir, "tool")); !os.IsNotExist(err) {
		t.Fatalf("rolled-back new install remains: %v", err)
	}
}

func TestPublicationRefusesExistingDestinationWithoutOverwrite(t *testing.T) {
	dir := t.TempDir()
	destination := writeExisting(t, dir, "existing")
	publication := stagedPublication(t, dir, "new", false)
	if _, err := publication.ReserveBackup(); err != nil {
		t.Fatal(err)
	}
	if err := publication.Publish(); !errors.Is(err, ErrDestinationExists) {
		t.Fatalf("Publish error = %v, want ErrDestinationExists", err)
	}
	assertContent(t, destination, "existing")
}

func TestPublicationRefusesDirectoryDestination(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "tool"), 0o755); err != nil {
		t.Fatal(err)
	}
	publication := stagedPublication(t, dir, "new", true)
	if _, err := publication.ReserveBackup(); err != nil {
		t.Fatal(err)
	}
	if err := publication.Publish(); err == nil {
		t.Fatal("Publish replaced a directory")
	}
	if info, err := os.Lstat(filepath.Join(dir, "tool")); err != nil || !info.IsDir() {
		t.Fatalf("directory destination was disturbed: %v", err)
	}
}

func TestPublicationOverwriteNeedsReservedBackup(t *testing.T) {
	dir := t.TempDir()
	destination := writeExisting(t, dir, "old")
	if err := stagedPublication(t, dir, "new", true).Publish(); err == nil {
		t.Fatal("overwrite proceeded without a journaled backup path")
	}
	assertContent(t, destination, "old")
}

func assertContent(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil || string(got) != want {
		t.Fatalf("%s = %q, err = %v, want %q", path, got, err, want)
	}
}

func assertDirEmpty(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("%s should be empty: %v, err = %v", dir, entries, err)
	}
}
