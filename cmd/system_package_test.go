package cmd

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/aaronflorey/bin/pkg/assets"
	"github.com/aaronflorey/bin/pkg/config"
	"github.com/aaronflorey/bin/pkg/providers"
)

type testFetchProvider struct {
	file *providers.File
}

func (p testFetchProvider) Fetch(*providers.FetchOpts) (*providers.File, error) { return p.file, nil }
func (p testFetchProvider) GetLatestVersion() (*providers.ReleaseInfo, error)   { return nil, nil }
func (p testFetchProvider) Cleanup(*providers.CleanupOpts) error                { return nil }
func (p testFetchProvider) GetID() string                                       { return "github" }

func requireDMGFixturePlatform(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("DMG app bundle fixtures require Unix executable semantics")
	}
}

func TestSystemPackagePathLooksExplicitForEitherSeparator(t *testing.T) {
	for _, path := range []string{"bin/tool", `bin\tool`} {
		if !systemPackagePathLooksExplicit(path) {
			t.Errorf("systemPackagePathLooksExplicit(%q) = false, want true", path)
		}
	}
}

func TestFindManagedBinByAliasMatchesAppBundleName(t *testing.T) {
	bins := map[string]*config.Binary{
		"/Applications/Paseo.app/Contents/MacOS/Paseo": {
			Path:        "/Applications/Paseo.app/Contents/MacOS/Paseo",
			RemoteName:  "Paseo",
			InstallMode: config.InstallModeSystemPackage,
			PackageType: "dmg",
			AppBundle:   "Paseo.app",
		},
	}

	resolved, err := findManagedBinByAlias(bins, "Paseo")
	if err != nil {
		t.Fatalf("alias lookup error: %v", err)
	}
	if resolved != "/Applications/Paseo.app/Contents/MacOS/Paseo" {
		t.Fatalf("alias lookup = %q, want persisted executable path", resolved)
	}
}

func TestInstallSystemPackageDMGTracksInstalledAppBundle(t *testing.T) {
	requireDMGFixturePlatform(t)
	setupTestConfig(t)

	originalManager := *packageManager
	originalProviderFactory := newProvider
	packageManager.ApplicationsDir = t.TempDir()
	defer func() {
		*packageManager = originalManager
		newProvider = originalProviderFactory
	}()

	stream := &trackingReadCloser{reader: bytes.NewReader([]byte("fake dmg"))}
	newProvider = func(string, string) (providers.Provider, error) {
		return fetchBinaryTestProvider{id: "test", fetchFn: func(opts *providers.FetchOpts) (*providers.File, error) {
			if opts.BundledCompletionShell != "" || opts.BundledCompletionCommand != "" {
				t.Fatalf("system package requested managed completion: (%q, %q)", opts.BundledCompletionShell, opts.BundledCompletionCommand)
			}
			return &providers.File{
				Data:        stream,
				Name:        "Paseo-0.1.64-arm64.dmg",
				Version:     "0.1.64",
				PackagePath: "Paseo.app",
				DownloadIntegrity: &config.IntegrityRecord{
					Algorithm: "sha256", Expected: "release-digest", Observed: "release-digest",
					Source: "Paseo-0.1.64-arm64.dmg.sha256", Scope: "download", Result: "verified",
				},
			}, nil
		}}, nil
	}

	packageManager.Exec = helperExecCommand(t, 0, func(name string, args []string) {
		switch {
		case name == "hdiutil" && len(args) >= 6 && args[0] == "attach":
			mountPoint := args[4]
			execDir := filepath.Join(mountPoint, "Paseo.app", "Contents", "MacOS")
			if err := os.MkdirAll(execDir, 0o755); err != nil {
				t.Fatalf("mkdir exec dir: %v", err)
			}
			if err := os.WriteFile(filepath.Join(execDir, "Paseo"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
				t.Fatalf("write app executable: %v", err)
			}
			siblingExecDir := filepath.Join(mountPoint, "Paseo Helper.app", "Contents", "MacOS")
			if err := os.MkdirAll(siblingExecDir, 0o755); err != nil {
				t.Fatalf("mkdir sibling exec dir: %v", err)
			}
			if err := os.WriteFile(filepath.Join(siblingExecDir, "Paseo Helper"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
				t.Fatalf("write sibling executable: %v", err)
			}
		case name == "ditto" && len(args) == 2:
			if err := copyDir(args[0], args[1]); err != nil {
				t.Fatalf("copy bundle: %v", err)
			}
		}
	})

	shell := "bash"
	res, err := installSystemPackage(installParams{
		URL:                "https://github.com/getpaseo/paseo/releases/tag/v0.1.64",
		RequestedAppBundle: "Paseo",
		CompletionShell:    &shell,
		FetchOpts: providers.FetchOpts{
			Kinds:       assets.SystemPackageKinds,
			PackageType: "dmg",
			PackageName: "Paseo",
		},
	})
	if err != nil {
		t.Fatalf("unexpected install error: %v", err)
	}
	if res.Name != "Paseo" {
		t.Fatalf("unexpected install result name: %s", res.Name)
	}
	if res.Path == "" {
		t.Fatal("expected tracked path")
	}

	binCfg, ok := config.Get().Bins[res.Path]
	if !ok {
		t.Fatalf("expected config entry for %s", res.Path)
	}
	if binCfg.AppBundle != "Paseo.app" {
		t.Fatalf("unexpected app bundle: %s", binCfg.AppBundle)
	}
	if binCfg.PackageType != "dmg" {
		t.Fatalf("unexpected package type: %s", binCfg.PackageType)
	}
	if binCfg.DownloadIntegrity == nil || binCfg.DownloadIntegrity.Algorithm != "sha256" || binCfg.DownloadIntegrity.Expected != "release-digest" || binCfg.DownloadIntegrity.Observed != "release-digest" || binCfg.DownloadIntegrity.Source != "Paseo-0.1.64-arm64.dmg.sha256" || binCfg.DownloadIntegrity.Scope != "download" || binCfg.DownloadIntegrity.Result != "verified" {
		t.Fatalf("download integrity was not persisted: %#v", binCfg.DownloadIntegrity)
	}
	if binCfg.InstalledIntegrity != nil {
		t.Fatalf("package-manager install asserted installed-byte integrity: %#v", binCfg.InstalledIntegrity)
	}
	if binCfg.CompletionShell != nil {
		t.Fatalf("system package persisted completion policy: %#v", binCfg)
	}
	if !strings.HasSuffix(binCfg.Path, "/Paseo.app/Contents/MacOS/Paseo") {
		t.Fatalf("unexpected tracked path: %s", binCfg.Path)
	}
	if _, err := os.Stat(filepath.Join(packageManager.ApplicationsDir, "Paseo.app", "Contents", "MacOS", "Paseo")); err != nil {
		t.Fatalf("expected installed app executable: %v", err)
	}
	if stream.closeCount != 1 {
		t.Fatalf("fetched stream closed %d times, want 1", stream.closeCount)
	}
}

func TestInstallSystemPackageDMGReinstallUsesStoredBundleOverSibling(t *testing.T) {
	requireDMGFixturePlatform(t)
	setupTestConfig(t)
	originalManager := *packageManager
	originalProviderFactory := newProvider
	packageManager.ApplicationsDir = t.TempDir()
	t.Cleanup(func() {
		*packageManager = originalManager
		newProvider = originalProviderFactory
	})

	trackedPath := filepath.Join(packageManager.ApplicationsDir, "Fastpotify.app", "Contents", "MacOS", "Fastpotify-bin")
	shell := "bash"
	if err := config.UpsertBinaries(&config.Binary{
		Path: trackedPath, RemoteName: "spotify", Version: "1.0.0", Hash: "old", URL: "https://example.test/spotify", Provider: "github",
		InstallMode: config.InstallModeSystemPackage, PackageType: "dmg", AppBundle: "Fastpotify.app", PackagePath: "spotify.dmg", CompletionShell: &shell,
	}); err != nil {
		t.Fatal(err)
	}

	newProvider = func(string, string) (providers.Provider, error) {
		return fetchBinaryTestProvider{id: "github", fetchFn: func(opts *providers.FetchOpts) (*providers.File, error) {
			if opts.PackageName != "spotify" {
				t.Fatalf("provider product = %q, want spotify", opts.PackageName)
			}
			return &providers.File{Data: bytes.NewReader([]byte("fake dmg")), Name: "spotify.dmg", Version: "2.0.0", PackagePath: "spotify.dmg"}, nil
		}}, nil
	}

	siblingPath := filepath.Join(packageManager.ApplicationsDir, "Spotifast.app")
	sentinel := filepath.Join(siblingPath, "sentinel")
	if err := os.MkdirAll(siblingPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sentinel, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	var copiedBundle string
	packageManager.Exec = helperExecCommand(t, 0, func(name string, args []string) {
		switch {
		case name == "hdiutil" && len(args) >= 6 && args[0] == "attach":
			mountPoint := args[4]
			for _, app := range []struct{ name, executable string }{{"Fastpotify.app", "Fastpotify-bin"}, {"Spotifast.app", "Spotifast"}} {
				execDir := filepath.Join(mountPoint, app.name, "Contents", "MacOS")
				if err := os.MkdirAll(execDir, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(execDir, app.executable), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
					t.Fatal(err)
				}
			}
		case name == "ditto" && len(args) == 2:
			copiedBundle = filepath.Base(args[0])
			if err := copyDir(args[0], args[1]); err != nil {
				t.Fatal(err)
			}
		}
	})

	res, err := installSystemPackage(installParams{
		URL: "https://example.test/spotify", Path: trackedPath, ConfigPath: trackedPath, Force: true,
		LogicalName: "spotify", AppBundle: "Fastpotify.app",
		FetchOpts: providers.FetchOpts{Kinds: assets.SystemPackageKinds, PackageType: "dmg", PackageName: "spotify"},
	})
	if err != nil {
		t.Fatalf("reinstall error: %v", err)
	}
	if copiedBundle != "Fastpotify.app" || res.Path != trackedPath {
		t.Fatalf("reinstall copied %q to %q, want Fastpotify at persisted path", copiedBundle, res.Path)
	}
	if _, err := os.Stat(sentinel); err != nil {
		t.Fatalf("reinstall touched sibling app: %v", err)
	}
	if persisted := config.Get().Bins[trackedPath]; persisted.CompletionShell == nil || *persisted.CompletionShell != shell {
		t.Fatalf("system package reinstall did not preserve local completion state: %#v", persisted)
	}
}

func TestInstallSystemPackageClosesFetchedStreamBeforeStaging(t *testing.T) {
	setupTestConfig(t)
	stream := &trackingReadCloser{reader: strings.NewReader("package")}
	previousFactory := newProvider
	newProvider = func(string, string) (providers.Provider, error) {
		return testFetchProvider{file: &providers.File{Name: "unsupported.txt", Version: "1.0.0", Data: stream}}, nil
	}
	t.Cleanup(func() { newProvider = previousFactory })

	_, err := installSystemPackage(installParams{URL: "https://example.test/package"})
	if err == nil {
		t.Fatal("expected unsupported package failure")
	}
	if stream.closeCount != 1 {
		t.Fatalf("fetched stream closed %d times, want 1", stream.closeCount)
	}
}

func copyDir(src, dst string) error {
	return filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		targetPath := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(targetPath, info.Mode())
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(targetPath, data, info.Mode())
	})
}

func TestInstallSystemPackageCloseFailureRemovesStagedArtifactBeforeInstalling(t *testing.T) {
	setupTestConfig(t)
	closeErr := errors.New("close failed")
	stream := &trackingReadCloser{reader: strings.NewReader("package"), closeErr: closeErr}
	previousFactory := newProvider
	originalManager := *packageManager
	newProvider = func(string, string) (providers.Provider, error) {
		return testFetchProvider{file: &providers.File{Name: "tool.deb", Version: "1.0.0", Data: stream}}, nil
	}
	var commands []string
	packageManager.Exec = helperExecCommand(t, 0, func(name string, _ []string) { commands = append(commands, name) })
	t.Cleanup(func() {
		newProvider = previousFactory
		*packageManager = originalManager
	})
	before, _ := filepath.Glob(filepath.Join(os.TempDir(), "bin-system-package-*"))

	_, err := installSystemPackage(installParams{URL: "https://example.test/package"})
	if !errors.Is(err, closeErr) {
		t.Fatalf("installSystemPackage() error = %v, want %v", err, closeErr)
	}
	if len(commands) != 0 {
		t.Fatalf("package manager ran after a failed stream close: %v", commands)
	}
	if after, _ := filepath.Glob(filepath.Join(os.TempDir(), "bin-system-package-*")); len(after) != len(before) {
		t.Fatalf("staged artifact was not removed: before %v, after %v", before, after)
	}
}
