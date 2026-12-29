package cmd

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/aaronflorey/bin/pkg/completion"
	"github.com/aaronflorey/bin/pkg/config"
	"github.com/aaronflorey/bin/pkg/digest"
	"github.com/aaronflorey/bin/pkg/prompt"
	"github.com/aaronflorey/bin/pkg/providers"
	"github.com/caarlos0/log"
)

type removeTestProvider struct{ cleanupErr error }

func (p removeTestProvider) Fetch(*providers.FetchOpts) (*providers.File, error) { return nil, nil }
func (p removeTestProvider) GetLatestVersion() (*providers.ReleaseInfo, error)   { return nil, nil }
func (p removeTestProvider) Cleanup(*providers.CleanupOpts) error                { return p.cleanupErr }
func (p removeTestProvider) GetID() string                                       { return "test" }

func TestRemoveResolvesManagedAliasWhenPATHMatchIsMiseShim(t *testing.T) {
	defaultPath := setupTestConfig(t)
	trackedPath := filepath.Join(defaultPath, "wheel")
	if err := config.UpsertBinaries(&config.Binary{
		Path:       trackedPath,
		RemoteName: "WHEEL",
		URL:        "https://example.test/wheel",
		Provider:   "generic",
	}); err != nil {
		t.Fatal(err)
	}

	shimDir := filepath.Join(t.TempDir(), "mise", "shims")
	if err := os.MkdirAll(shimDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(shimDir, "WHEEL"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", shimDir)

	root := newRemoveCmd()
	targets, err := root.resolveTargets(root.cmd, config.Get().Bins, []string{"WHEEL"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(targets) != 1 || targets[0].configPath != trackedPath {
		t.Fatalf("unexpected targets: %+v", targets)
	}
}

func TestRemoveSkipsSymlinkToManagedBinary(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation requires privileges on Windows")
	}
	defaultPath := setupTestConfig(t)
	managed := filepath.Join(defaultPath, "tool")
	if err := os.WriteFile(managed, []byte("binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := config.UpsertBinaries(&config.Binary{Path: managed, RemoteName: "tool"}); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(managed, link); err != nil {
		t.Fatal(err)
	}

	root := newRemoveCmd()
	var stderr bytes.Buffer
	root.cmd.SetErr(&stderr)
	targets, err := root.resolveTargets(root.cmd, config.Get().Bins, []string{link})
	if err != nil {
		t.Fatal(err)
	}
	if len(targets) != 0 || !strings.Contains(stderr.String(), "not managed by bin, skipping") {
		t.Fatalf("symlink resolved to targets %+v (stderr %q)", targets, stderr.String())
	}
}

func TestRemoveRejectsAmbiguousManagedAlias(t *testing.T) {
	defaultPath := setupTestConfig(t)
	paths := []string{filepath.Join(defaultPath, "tool-a"), filepath.Join(defaultPath, "tool-b")}
	for _, binary := range []*config.Binary{
		{Path: paths[0], RemoteName: "tool"},
		{Path: paths[1], AppBundle: "Tool.app"},
	} {
		if err := config.UpsertBinaries(binary); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", t.TempDir())

	root := newRemoveCmd()
	_, err := root.resolveTargets(root.cmd, config.Get().Bins, []string{"tool"})
	if err == nil {
		t.Fatal("expected ambiguous alias error")
	}
	if !strings.Contains(err.Error(), "ambiguous") || !strings.Contains(err.Error(), paths[0]) || !strings.Contains(err.Error(), paths[1]) {
		t.Fatalf("unexpected ambiguity error: %v", err)
	}
}

func TestResolveTargetsKeepsTrackedFilenameLiteral(t *testing.T) {
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	t.Setenv("remote_name", "outside/tool")
	trackedPath := "$HOME/bin/$remote_name"
	bins := map[string]*config.Binary{
		trackedPath: {Path: trackedPath, RemoteName: "$remote_name"},
	}

	targets := removeTargetsForPaths(bins, []string{trackedPath})
	if len(targets) != 1 {
		t.Fatalf("unexpected targets: %+v", targets)
	}
	want := filepath.Join(homeDir, "bin", "$remote_name")
	if targets[0].deletePath != want {
		t.Fatalf("unexpected delete path: got %q, want %q", targets[0].deletePath, want)
	}
}

func TestRemoveWithoutArgsRequiresInteractive(t *testing.T) {
	defaultPath := setupTestConfig(t)

	trackedPath := filepath.Join(defaultPath, "tool-a")
	if err := config.UpsertBinaries(&config.Binary{
		Path:       trackedPath,
		RemoteName: "tool-a",
		Version:    "1.0.0",
		Hash:       "hash",
		URL:        "https://example.test/acme/tool-a",
		Provider:   "github",
	}); err != nil {
		t.Fatalf("failed to seed test config: %v", err)
	}

	root := newRemoveCmd()
	stubInteractive(t, false)

	root.cmd.SetArgs([]string{})
	err := root.cmd.Execute()
	if err == nil {
		t.Fatal("expected interactive terminal error")
	}
	if !strings.Contains(err.Error(), "requires an interactive terminal") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestRemoveWithoutArgsUsesSelector(t *testing.T) {
	defaultPath := setupTestConfig(t)

	trackedPathA := filepath.Join(defaultPath, "tool-a")
	trackedPathB := filepath.Join(defaultPath, "tool-b")
	for _, trackedPath := range []string{trackedPathA, trackedPathB} {
		if err := os.WriteFile(trackedPath, []byte("binary"), 0o755); err != nil {
			t.Fatalf("failed creating binary file %s: %v", trackedPath, err)
		}
		if err := config.UpsertBinaries(&config.Binary{
			Path:       trackedPath,
			RemoteName: filepath.Base(trackedPath),
			Version:    "1.0.0",
			Hash:       "hash",
			URL:        "https://example.test/acme/" + filepath.Base(trackedPath),
			Provider:   "unknown-provider",
		}); err != nil {
			t.Fatalf("failed to seed test config: %v", err)
		}
	}

	root := newRemoveCmd()
	stubInteractive(t, true)
	root.selectTargets = func(_ string, options []prompt.MultiSelectOption) ([]string, error) {
		if len(options) != 2 {
			t.Fatalf("expected 2 options, got %d", len(options))
		}
		return []string{trackedPathA, trackedPathB}, nil
	}

	root.cmd.SetArgs([]string{})
	if err := root.cmd.Execute(); err != nil {
		t.Fatalf("unexpected remove error: %v", err)
	}

	if _, ok := config.Get().Bins[trackedPathA]; ok {
		t.Fatalf("expected config entry %s to be removed", trackedPathA)
	}
	if _, ok := config.Get().Bins[trackedPathB]; ok {
		t.Fatalf("expected config entry %s to be removed", trackedPathB)
	}
}

func TestRemoveSystemPackageRequiresYesInNonInteractiveMode(t *testing.T) {
	defaultPath := setupTestConfig(t)

	trackedPath := filepath.Join(defaultPath, "com.example.Tool")
	if err := config.UpsertBinaries(&config.Binary{
		Path:        trackedPath,
		RemoteName:  "tool",
		Version:     "1.0.0",
		Hash:        "hash",
		URL:         "https://example.test/acme/tool",
		Provider:    "github",
		InstallMode: config.InstallModeSystemPackage,
		PackageType: "flatpak",
	}); err != nil {
		t.Fatalf("failed to seed test config: %v", err)
	}

	cmd := newRemoveCmd().cmd
	cmd.SetArgs([]string{filepath.Base(trackedPath)})
	err := cmd.Execute()
	if err == nil {
		t.Fatal("expected remove to require --yes in non-interactive mode")
	}
	if !strings.Contains(err.Error(), "requires --yes") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestRemoveSystemPackageWithYesRemovesConfigEntry(t *testing.T) {
	defaultPath := setupTestConfig(t)

	trackedPath := filepath.Join(defaultPath, "com.example.Tool")
	if err := config.UpsertBinaries(&config.Binary{
		Path:        trackedPath,
		RemoteName:  "tool",
		Version:     "1.0.0",
		Hash:        "hash",
		URL:         "https://example.test/acme/tool",
		Provider:    "github",
		InstallMode: config.InstallModeSystemPackage,
		PackageType: "flatpak",
	}); err != nil {
		t.Fatalf("failed to seed test config: %v", err)
	}

	originalExec := packageManager.Exec
	packageManager.Exec = helperExecCommand(t, 0, nil)
	defer func() {
		packageManager.Exec = originalExec
	}()

	cmd := newRemoveCmd().cmd
	cmd.SetArgs([]string{"--yes", filepath.Base(trackedPath)})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("unexpected remove error: %v", err)
	}

	if _, ok := config.Get().Bins[trackedPath]; ok {
		t.Fatalf("expected config entry %s to be removed", trackedPath)
	}
}

func TestRemoveWarnsForUnmanagedBinary(t *testing.T) {
	setupTestConfig(t)

	toolDir := t.TempDir()
	toolName := "external-tool"
	if runtime.GOOS == "windows" {
		toolName += ".exe"
	}
	toolPath := filepath.Join(toolDir, toolName)
	if err := os.WriteFile(toolPath, []byte("binary"), 0o755); err != nil {
		t.Fatalf("failed creating executable: %v", err)
	}
	t.Setenv("PATH", toolDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	root := newRemoveCmd()
	var stderr bytes.Buffer
	root.cmd.SetErr(&stderr)
	root.cmd.SetArgs([]string{"external-tool"})

	if err := root.cmd.Execute(); err != nil {
		t.Fatalf("unexpected remove error: %v", err)
	}
	if !strings.Contains(stderr.String(), "is not managed by bin") {
		t.Fatalf("expected unmanaged warning, got: %s", stderr.String())
	}
}

func TestRemoveCleanupFailurePreservesBinaryAndConfig(t *testing.T) {
	holdNewProvider(t)
	defaultPath := setupTestConfig(t)

	trackedPath := filepath.Join(defaultPath, "tool")
	if err := os.WriteFile(trackedPath, []byte("binary"), 0o755); err != nil {
		t.Fatalf("failed creating binary file: %v", err)
	}
	if err := config.UpsertBinaries(&config.Binary{
		Path:       trackedPath,
		RemoteName: "tool",
		Version:    "1.0.0",
		Hash:       "hash",
		URL:        "docker://acme/tool:1.0.0",
		Provider:   "docker",
	}); err != nil {
		t.Fatalf("failed to seed test config: %v", err)
	}

	root := newRemoveCmd()
	newProvider = func(_, _ string) (providers.Provider, error) {
		return removeTestProvider{cleanupErr: errors.New("cleanup boom")}, nil
	}
	root.cmd.SetArgs([]string{filepath.Base(trackedPath)})

	err := root.cmd.Execute()
	if err == nil {
		t.Fatal("expected cleanup failure")
	}
	if !strings.Contains(err.Error(), "cleanup failed") {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, statErr := os.Stat(trackedPath); statErr != nil {
		t.Fatalf("expected binary to remain on disk: %v", statErr)
	}
	if _, ok := config.Get().Bins[trackedPath]; !ok {
		t.Fatalf("expected config entry %s to remain", trackedPath)
	}
}

func TestRemoveCleansOwnedCompletions(t *testing.T) {
	holdNewProvider(t)
	for _, name := range []string{"matching file", "missing file"} {
		t.Run(name, func(t *testing.T) {
			installDir := setupTestConfig(t)
			binaryPath, destination := setupOwnedCompletionRemoval(t, installDir, []byte("completion"))
			if name == "missing file" {
				if err := os.Remove(destination); err != nil {
					t.Fatal(err)
				}
			}

			root := newRemoveCmd()
			newProvider = func(string, string) (providers.Provider, error) { return removeTestProvider{}, nil }
			root.cmd.SetArgs([]string{binaryPath})
			if err := root.cmd.Execute(); err != nil {
				t.Fatalf("remove: %v", err)
			}
			if _, ok := config.Get().Bins[binaryPath]; ok {
				t.Fatalf("remove retained config entry %s", binaryPath)
			}
			if _, err := os.Lstat(destination); !os.IsNotExist(err) {
				t.Fatalf("completion file remains after remove: %v", err)
			}
		})
	}
}

func TestRemoveWarnsAndForgetsOwnershipWhenCompletionCleanupFails(t *testing.T) {
	holdNewProvider(t)
	if os.Geteuid() == 0 || runtime.GOOS == "windows" {
		t.Skip("directory permissions do not stop root, or anyone on Windows, from removing the completion")
	}
	installDir := setupTestConfig(t)
	binaryPath, destination := setupOwnedCompletionRemoval(t, installDir, []byte("completion"))
	completionDir := filepath.Dir(destination)
	if err := os.Chmod(completionDir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(completionDir, 0o700) })

	previousLogger := log.Log
	var logs bytes.Buffer
	logger := log.New(&logs)
	logger.Level = log.WarnLevel
	log.Log = logger
	t.Cleanup(func() { log.Log = previousLogger })

	root := newRemoveCmd()
	newProvider = func(string, string) (providers.Provider, error) { return removeTestProvider{}, nil }
	root.cmd.SetArgs([]string{binaryPath})
	if err := root.cmd.Execute(); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if _, ok := config.Get().Bins[binaryPath]; ok {
		t.Fatalf("remove retained config entry %s", binaryPath)
	}
	if _, err := os.Lstat(destination); err != nil {
		t.Fatalf("cleanup failure removed completion: %v", err)
	}
	if !strings.Contains(logs.String(), destination) {
		t.Fatalf("cleanup failure warning = %q", logs.String())
	}
}

func setupOwnedCompletionRemoval(t *testing.T, installDir string, contents []byte) (string, string) {
	t.Helper()
	binaryPath := filepath.Join(installDir, "tool")
	writeTestBinary(t, binaryPath)
	destination, err := completion.Destination(os.Getenv("BIN_CONFIG"), "bash", "tool")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(destination), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(destination, contents, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := config.UpsertBinaries(&config.Binary{
		Path:        binaryPath,
		RemoteName:  "tool",
		Version:     "1.0.0",
		Hash:        "hash",
		URL:         "https://example.test/tool",
		Provider:    "test",
		InstallMode: config.InstallModeBinary,
		CompletionOwnership: map[string]*config.CompletionOwnershipRecord{
			"bash": {Path: destination, SHA256: digest.Bytes(contents)},
		},
	}); err != nil {
		t.Fatal(err)
	}
	return binaryPath, destination
}

func TestRemoveMissingExplicitPathCleansConfig(t *testing.T) {
	holdNewProvider(t)
	for _, relative := range []bool{false, true} {
		t.Run(fmt.Sprint(relative), func(t *testing.T) {
			directory := setupTestConfig(t)
			path := filepath.Join(directory, "already-deleted")
			if err := config.UpsertBinaries(&config.Binary{Path: path, RemoteName: "tool", URL: "https://example.test/tool", Provider: "generic"}); err != nil {
				t.Fatal(err)
			}
			argument := path
			if relative {
				cwd, err := os.Getwd()
				if err != nil {
					t.Fatal(err)
				}
				if err := os.Chdir(directory); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() {
					if err := os.Chdir(cwd); err != nil {
						t.Errorf("restore cwd: %v", err)
					}
				})
				argument = filepath.Base(path)
			}
			root := newRemoveCmd()
			newProvider = func(string, string) (providers.Provider, error) { return removeTestProvider{}, nil }
			root.cmd.SetArgs([]string{argument})
			if err := root.cmd.Execute(); err != nil {
				t.Fatal(err)
			}
			if len(config.Get().Bins) != 0 {
				t.Fatalf("stale configuration: %#v", config.Get().Bins)
			}
		})
	}
}
