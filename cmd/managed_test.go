package cmd

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/aaronflorey/bin/pkg/config"
)

func executableName(name string) string {
	if runtime.GOOS == "windows" {
		return name + ".exe"
	}
	return name
}

func writeExecutable(t *testing.T, dir, name string) string {
	t.Helper()
	path := filepath.Join(dir, executableName(name))
	if err := os.WriteFile(path, []byte("binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLookupManagedBinaryResolvesEveryNameForm(t *testing.T) {
	installDir := setupTestConfig(t)
	managed := writeExecutable(t, installDir, "tool")
	bundle := filepath.Join(installDir, "Fancy.app", "Contents", "MacOS", "fancy-bin")
	bins := map[string]*config.Binary{
		managed: {Path: managed, RemoteName: "tool"},
		bundle:  {Path: bundle, RemoteName: "fancy-remote", AppBundle: "Fancy.app"},
	}
	t.Setenv("PATH", installDir)

	for name, want := range map[string]string{
		managed:        managed,       // explicit path
		"tool":         managed,       // command found in PATH
		"fancy-remote": bundle,        // remote_name alias
		"fancy":        bundle,        // app bundle name without .app
		"FANCY":        bundle,        // aliases ignore case
		"fancy-bin":    bundle,        // command name of an entry that is not in PATH
		"Fancy.app":    "<not found>", // only the bundle name without .app is an alias
	} {
		got, err := lookupManagedBinary(bins, name)
		if want == "<not found>" {
			if err == nil {
				t.Errorf("lookupManagedBinary(%q) = %q, want an error", name, got)
			}
			continue
		}
		if err != nil || got != want {
			t.Errorf("lookupManagedBinary(%q) = %q, %v; want %q", name, got, err, want)
		}
	}
}

func TestLookupManagedBinaryDoesNotUseAliasForUnmanagedCommandOnPATH(t *testing.T) {
	installDir := setupTestConfig(t)
	managed := filepath.Join(installDir, "tool-cli")
	shadowDir := t.TempDir()
	writeExecutable(t, shadowDir, "tool")
	bins := map[string]*config.Binary{managed: {Path: managed, RemoteName: "tool"}}
	t.Setenv("PATH", shadowDir)

	if got, err := lookupManagedBinary(bins, "tool"); !errors.Is(err, errNotManaged) {
		t.Fatalf("lookupManagedBinary() = %q, %v; want errNotManaged", got, err)
	}
}

func TestLookupManagedBinaryUsesAliasWhenPATHHitIsMiseShim(t *testing.T) {
	installDir := setupTestConfig(t)
	managed := filepath.Join(installDir, "tool-cli")
	shimDir := filepath.Join(t.TempDir(), "mise", "shims")
	if err := os.MkdirAll(shimDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeExecutable(t, shimDir, "tool")
	bins := map[string]*config.Binary{managed: {Path: managed, RemoteName: "tool"}}
	t.Setenv("PATH", shimDir)

	got, err := lookupManagedBinary(bins, "tool")
	if err != nil || got != managed {
		t.Fatalf("lookupManagedBinary() = %q, %v; want the entry whose remote_name is tool", got, err)
	}
}

func TestLookupManagedBinaryMatchesExplicitPathsExactly(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation requires privileges on Windows")
	}
	installDir := setupTestConfig(t)
	managed := writeExecutable(t, installDir, "tool")
	linkDir := t.TempDir()
	symlink := filepath.Join(linkDir, "link")
	if err := os.Symlink(managed, symlink); err != nil {
		t.Fatal(err)
	}
	hardlink := filepath.Join(linkDir, "hard")
	if err := os.Link(managed, hardlink); err != nil {
		t.Fatal(err)
	}
	bins := map[string]*config.Binary{managed: {Path: managed, RemoteName: "tool"}}
	t.Setenv("PATH", t.TempDir())

	for _, link := range []string{symlink, hardlink} {
		if got, err := lookupManagedBinary(bins, link); !errors.Is(err, errNotManaged) {
			t.Errorf("lookupManagedBinary(%q) = %q, %v; want errNotManaged", link, got, err)
		}
	}
	unclean := filepath.Join(installDir, ".", "sub", "..", "tool")
	if got, err := lookupManagedBinary(bins, unclean); err != nil || got != managed {
		t.Errorf("lookupManagedBinary(%q) = %q, %v; want %q", unclean, got, err, managed)
	}
}

func TestLookupManagedBinaryReportsUnmanagedAndMissingCommands(t *testing.T) {
	setupTestConfig(t)
	dir := t.TempDir()
	writeExecutable(t, dir, "external")
	t.Setenv("PATH", dir)
	bins := map[string]*config.Binary{}

	_, err := lookupManagedBinary(bins, "external")
	if !errors.Is(err, errNotManaged) || !strings.Contains(err.Error(), "is not managed by bin") {
		t.Fatalf("unmanaged command error = %v, want errNotManaged", err)
	}
	if isNotFound(err) {
		t.Fatalf("unmanaged command reported as not found: %v", err)
	}

	_, err = lookupManagedBinary(bins, "absent-command")
	if !isNotFound(err) || !errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("missing command error = %v, want a not-found error", err)
	}
}
