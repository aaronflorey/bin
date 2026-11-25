package cmd

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aaronflorey/bin/pkg/assets"
	"github.com/aaronflorey/bin/pkg/config"
	"github.com/aaronflorey/bin/pkg/providers"
	"github.com/aaronflorey/bin/pkg/systempackage"
)

func TestApplyStoredFetchBinaryKeepsPackagePathAndName(t *testing.T) {
	fetchOpts := providers.FetchOpts{}
	b := &config.Binary{
		Path:        "/tmp/bin/tool",
		RemoteName:  "tool",
		PackagePath: "tool",
	}

	if err := applyStoredFetch(b, &fetchOpts); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if fetchOpts.PackagePath != "tool" {
		t.Fatalf("expected package path to be preserved, got %q", fetchOpts.PackagePath)
	}
	if fetchOpts.PackageName != "tool" {
		t.Fatalf("expected package name to be preserved, got %q", fetchOpts.PackageName)
	}
}

func TestRequestedNameUsesPathBasenameAsProduct(t *testing.T) {
	fetchOpts := providers.FetchOpts{}
	applyRequestedName("/usr/local/bin/fff-mcp", &fetchOpts)
	if fetchOpts.PackageName != "fff-mcp" {
		t.Fatalf("unexpected package name: %q", fetchOpts.PackageName)
	}
}

func TestApplyStoredFetchSystemPackageAppliesStoredMetadata(t *testing.T) {
	fetchOpts := providers.FetchOpts{}
	b := &config.Binary{
		Path:        "/Applications/Paseo.app/Contents/MacOS/Paseo",
		RemoteName:  "Paseo",
		InstallMode: config.InstallModeSystemPackage,
		PackageType: "dmg",
		PackagePath: "Paseo.app",
	}

	if err := applyStoredFetch(b, &fetchOpts); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !slices.Equal(fetchOpts.Kinds, []assets.Kind{assets.KindSystemPackage}) {
		t.Fatalf("stored dmg must only select system packages, got kinds %v", fetchOpts.Kinds)
	}
	if fetchOpts.PackageType != "dmg" {
		t.Fatalf("expected normalized package type, got %q", fetchOpts.PackageType)
	}
	if fetchOpts.PackageName != "Paseo" {
		t.Fatalf("expected provider product name to be preserved, got %q", fetchOpts.PackageName)
	}
	if fetchOpts.PackagePath != "Paseo.app" {
		t.Fatalf("expected package path to be preserved, got %q", fetchOpts.PackagePath)
	}
}

func TestApplyStoredFetchPreservesSelectionIntentOrDerivesLegacyIntent(t *testing.T) {
	stored := &config.SelectionDescriptor{LogicalProduct: "tool", Target: &config.SelectionTarget{OS: "linux", Architecture: "amd64", ABI: "musl"}, ArchiveMember: "bin/tool"}
	fetchOpts := providers.FetchOpts{}
	if err := applyStoredFetch(&config.Binary{Path: filepath.Join(t.TempDir(), "missing"), RemoteName: "alias", SourceAsset: "tool-1.0.0-linux-amd64-musl.tar.gz", SelectionIntent: stored}, &fetchOpts); err != nil {
		t.Fatalf("applyStoredFetch() error = %v", err)
	}
	if fetchOpts.SelectionIntent == nil || fetchOpts.SelectionIntent.LogicalProduct != "tool" || fetchOpts.SelectionIntent.ArchiveMember != "bin/tool" {
		t.Fatalf("stored selection intent was not applied: %#v", fetchOpts.SelectionIntent)
	}
	fetchOpts.SelectionIntent.LogicalProduct = "changed"
	if stored.LogicalProduct != "tool" {
		t.Fatal("stored selection intent was not cloned")
	}

	fetchOpts = providers.FetchOpts{}
	legacy := &config.Binary{Path: filepath.Join(t.TempDir(), "legacy"), RemoteName: "alias", SourceAsset: "tool-1.0.0-linux-amd64-musl.tar.gz", PackagePath: "release-v1/bin/tool"}
	if err := applyStoredFetch(legacy, &fetchOpts); err != nil {
		t.Fatalf("applyStoredFetch() legacy error = %v", err)
	}
	if fetchOpts.SelectionIntent == nil || fetchOpts.SelectionIntent.ArchiveMember != "release-v1/bin/tool" {
		t.Fatalf("legacy selection intent was not derived: %#v", fetchOpts.SelectionIntent)
	}
}

func TestApplyStoredFetchSystemPackageRequiresPackageType(t *testing.T) {
	err := applyStoredFetch(&config.Binary{Path: "/tmp/tool", InstallMode: config.InstallModeSystemPackage}, &providers.FetchOpts{})
	if err == nil {
		t.Fatal("expected missing package type error")
	}
}

func TestStoredBinarySafetyValidation(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "tool")
	if err := os.WriteFile(path, []byte("BSDIFF40"), 0o755); err != nil {
		t.Fatal(err)
	}
	err := applyStoredFetch(&config.Binary{Path: path, RemoteName: "tool"}, &providers.FetchOpts{})
	if err == nil || !strings.Contains(err.Error(), "remove the managed entry and reinstall") {
		t.Fatalf("unexpected legacy safety error: %v", err)
	}

	err = applyStoredFetch(&config.Binary{Path: filepath.Join(dir, "missing"), RemoteName: "tool", SourceAsset: "tool.patch"}, &providers.FetchOpts{})
	if err == nil || !strings.Contains(err.Error(), "unsafe artifact metadata") {
		t.Fatalf("unexpected delta metadata error: %v", err)
	}
}

func TestApplyStoredFetchLimitsSelectionToTheStoredKind(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing")
	for _, tc := range []struct {
		name   string
		stored config.Binary
		want   []assets.Kind
	}{
		{"binary", config.Binary{Path: missing, RemoteName: "tool"}, []assets.Kind{assets.KindBinary}},
		{"deb", config.Binary{Path: "/usr/bin/tool", InstallMode: config.InstallModeSystemPackage, PackageType: "deb"}, []assets.Kind{assets.KindSystemPackage}},
		{"app bundle", config.Binary{Path: "/Applications/Tool.app/Contents/MacOS/Tool", InstallMode: config.InstallModeSystemPackage, PackageType: "app", AppBundle: "Tool.app"}, []assets.Kind{assets.KindAppBundle}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// A preference given to a new install must not move a stored install
			// to another kind.
			fetchOpts := providers.FetchOpts{PreferSystemPackage: true}
			if err := applyStoredFetch(&tc.stored, &fetchOpts); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(fetchOpts.Kinds, tc.want) || fetchOpts.PreferSystemPackage {
				t.Fatalf("kinds = %v prefer = %t, want %v without preference", fetchOpts.Kinds, fetchOpts.PreferSystemPackage, tc.want)
			}
		})
	}
}

func TestRequestedKinds(t *testing.T) {
	for _, tc := range []struct {
		name   string
		strict bool
		path   string
		want   []assets.Kind
	}{
		{"every kind competes by default", false, "", nil},
		{"a plain command name leaves every kind", false, "tool", nil},
		{"explicit path is binary only", false, "./bin/tool", []assets.Kind{assets.KindBinary}},
		{"strict system package filters to system kinds", true, "tool", assets.SystemPackageKinds},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := requestedKinds(tc.strict, tc.path); !slices.Equal(got, tc.want) {
				t.Fatalf("requestedKinds() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestIsCompatibilityError(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{"no compatible files", fmt.Errorf("%w: nope", assets.ErrNoCompatibleFiles), true},
		{"system package incompatibility", systempackage.NewCompatibilityError("wrong type"), true},
		{"generic failure", fmt.Errorf("boom"), false},
		{"archive member failure", fmt.Errorf("%w: %w", assets.ErrNoCompatibleFiles, &assets.ArchiveMemberResolutionError{Reason: assets.ArchiveMemberNoEligible}), false},
	} {
		if got := isCompatibilityError(tc.err); got != tc.want {
			t.Errorf("%s: isCompatibilityError() = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestCompressedStandaloneUpdateDropsOldFilename(t *testing.T) {
	binary := &config.Binary{Path: filepath.Join(t.TempDir(), "restic.bz2"), RemoteName: "restic.bz2", SourceAsset: "restic_0.16.0_linux_amd64.bz2", PackagePath: "restic_0.16.0_linux_amd64.bz2"}
	var opts providers.FetchOpts
	if err := applyStoredFetch(binary, &opts); err != nil {
		t.Fatal(err)
	}
	if opts.PackagePath != "" || opts.SelectionIntent == nil || opts.SelectionIntent.ArchiveMember != "" {
		t.Fatalf("stale compressed filename retained: %#v", opts)
	}
}

func TestStoredInstallOptsReinstallsFromStoredMetadata(t *testing.T) {
	binary := &config.Binary{
		Path: "$HOME/bin/tool", RemoteName: "alias", Provider: "gitlab", AppBundle: "Tool.app",
		InstallMode: config.InstallModeBinary,
	}
	opts := storedInstallParams(binary, "https://example.test/release", providers.FetchOpts{Version: "2.0.0"})

	if opts.URL != "https://example.test/release" || opts.Provider != "gitlab" || opts.LogicalName != "alias" || opts.AppBundle != "Tool.app" {
		t.Fatalf("stored identity not carried over: %+v", opts)
	}
	if opts.Path != binary.Path || opts.ConfigPath != binary.Path {
		t.Fatalf("path = %q, config path = %q; want the stored path, unexpanded, for both", opts.Path, opts.ConfigPath)
	}
	if !opts.Force || !opts.ResolvePath || !opts.AllowProviderFallback {
		t.Fatalf("direct binary reinstall must force, resolve its path and allow provider fallback: %+v", opts)
	}

	binary.InstallMode = config.InstallModeSystemPackage
	binary.Provider = ""
	opts = storedInstallParams(binary, "https://example.test/release", providers.FetchOpts{})
	if opts.ResolvePath || opts.AllowProviderFallback {
		t.Fatalf("system package without a stored provider resolves no path and has no fallback: %+v", opts)
	}
}

func TestReinstallStoredRetriesLegacyPackagePathOnce(t *testing.T) {
	stale := fmt.Errorf("%w: gone", assets.ErrNoEligibleArchiveMember)
	for _, tc := range []struct {
		name         string
		mode         string
		intent       *config.SelectionDescriptor
		wantAttempts int
	}{
		{name: "legacy binary record retries", mode: config.InstallModeBinary, wantAttempts: 2},
		{name: "record with selection intent keeps its path", mode: config.InstallModeBinary, intent: &config.SelectionDescriptor{LogicalProduct: "tool"}, wantAttempts: 1},
		{name: "system package keeps its path", mode: config.InstallModeSystemPackage, wantAttempts: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			holdLifecycleRegistry(t)
			var paths []string
			install := func(opts installParams) (*installResult, error) {
				paths = append(paths, opts.FetchOpts.PackagePath)
				if opts.FetchOpts.PackagePath != "" {
					return nil, stale
				}
				return &installResult{Version: "2.0.0"}, nil
			}
			lifecycleRegistry = map[string]lifecycleStrategy{tc.mode: {install: install}}

			b := &config.Binary{Path: filepath.Join(t.TempDir(), "tool"), InstallMode: tc.mode}
			opts := installParams{FetchOpts: providers.FetchOpts{PackagePath: "old/tool", SelectionIntent: tc.intent}}
			res, err := reinstallStored(b, opts)

			if len(paths) != tc.wantAttempts {
				t.Fatalf("install attempts with package paths %q, want %d", paths, tc.wantAttempts)
			}
			if tc.wantAttempts == 2 && (err != nil || res.Version != "2.0.0") {
				t.Fatalf("retry result = %v, %v", res, err)
			}
			if tc.wantAttempts == 1 && !errors.Is(err, assets.ErrNoEligibleArchiveMember) {
				t.Fatalf("error = %v, want the original failure", err)
			}
		})
	}
}

func TestEnsureReleaseAgeDistinguishesTooNewFromUnknownDate(t *testing.T) {
	recent := time.Now().Add(-24 * time.Hour)
	old := time.Now().AddDate(0, 0, -30)

	if err := ensureReleaseAge("github", "1.0.0", &old, 7); err != nil {
		t.Fatalf("old release rejected: %v", err)
	}
	if err := ensureReleaseAge("github", "1.0.0", nil, 0); err != nil {
		t.Fatalf("no minimum age must accept an unknown date: %v", err)
	}
	if err := ensureReleaseAge("github", "1.0.0", &recent, 7); !errors.Is(err, errReleaseTooNew) || !strings.Contains(err.Error(), "requires at least 7 days") {
		t.Fatalf("recent release error = %v, want errReleaseTooNew", err)
	}
	if err := ensureReleaseAge("docker", "1.0.0", nil, 7); !errors.Is(err, errReleaseAgeUnknown) || !strings.Contains(err.Error(), "does not expose release publication time") {
		t.Fatalf("unknown date error = %v, want errReleaseAgeUnknown", err)
	}
}
