package cmd

import (
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/aaronflorey/bin/pkg/assets"
	"github.com/aaronflorey/bin/pkg/config"
	"github.com/aaronflorey/bin/pkg/providers"
)

func TestInstallRejectsNonPositiveMinAgeDays(t *testing.T) {
	cmd := newInstallCmd()
	cmd.cmd.SetArgs([]string{"--min-age-days=0", "https://example.test/acme/tool"})

	err := cmd.cmd.Execute()
	if err == nil {
		t.Fatal("expected install command to reject min-age-days=0")
	}
	if !strings.Contains(err.Error(), "--min-age-days must be a positive integer") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestInstallNewPackageFromSameSource(t *testing.T) {
	for _, systemPackage := range []bool{false, true} {
		t.Run(fmt.Sprintf("system-package=%t", systemPackage), func(t *testing.T) {
			dir := setupTestConfig(t)
			url := "https://example.test/acme/tool"
			originalFactory := newProvider
			originalRegistry := lifecycleRegistry
			t.Cleanup(func() {
				newProvider = originalFactory
				lifecycleRegistry = originalRegistry
			})
			newProvider = func(string, string) (providers.Provider, error) {
				return testFetchProvider{file: &providers.File{
					Data: strings.NewReader(testRunnablePayloadString(t)), Name: "tool", Version: "1.0.0",
				}}, nil
			}
			first := newInstallCmd()
			first.cmd.SetArgs([]string{url})
			if err := first.cmd.Execute(); err != nil {
				t.Fatal(err)
			}
			firstPath := filepath.Join(dir, "tool")
			original := config.CloneBinary(config.Get().Bins[firstPath])

			args := []string{"--new", "--non-interactive", url, "other"}
			secondPath := filepath.Join(dir, "other")
			if systemPackage {
				secondPath = filepath.Join(dir, "Other.app", "Contents", "MacOS", "Other")
				newProvider = func(string, string) (providers.Provider, error) {
					return testFetchProvider{file: &providers.File{
						Data: strings.NewReader("dmg"), Name: "Other.dmg", SourceAsset: "Other.dmg", Kind: assets.KindSystemPackage, Version: "1.0.0",
					}}, nil
				}
				strategy := lifecycleRegistry[config.InstallModeSystemPackage]
				strategy.install = func(opts installParams) (*installResult, error) {
					defer opts.fetched.file.Close()
					if opts.fetched == nil || opts.fetched.file.Kind != assets.KindSystemPackage || opts.FetchOpts.PackageType != "dmg" || opts.Force || opts.ConfigPath != "" || opts.Path != "" {
						t.Fatalf("new package reused existing install options: %+v", opts)
					}
					if opts.FetchOpts.PackagePath != "" || opts.FetchOpts.SelectionIntent != nil || opts.RequestedAppBundle != "other" {
						t.Fatalf("new package reused existing selection: %+v", opts)
					}
					config.Get().Bins[secondPath] = &config.Binary{Path: secondPath, URL: url, InstallMode: config.InstallModeSystemPackage, PackageType: "dmg"}
					return &installResult{Name: "Other", Path: secondPath, Version: "1.0.0"}, nil
				}
				lifecycleRegistry = map[string]lifecycleStrategy{config.InstallModeSystemPackage: strategy}
				args = append(args, "--prefer-system-package", "--package-type=dmg")
			}
			second := newInstallCmd()
			second.cmd.SetArgs(args)
			if err := second.cmd.Execute(); err != nil {
				t.Fatal(err)
			}
			if len(config.Get().Bins) != 2 || config.Get().Bins[secondPath] == nil {
				t.Fatalf("expected two managed packages, got %+v", config.Get().Bins)
			}
			if got := config.Get().Bins[firstPath]; got.Path != original.Path || got.Hash != original.Hash || got.RemoteName != original.RemoteName || got.InstallMode != original.InstallMode {
				t.Fatalf("first package changed: %+v", got)
			}

			if !systemPackage {
				collision := newInstallCmd()
				collision.cmd.SetArgs([]string{"--new", "--non-interactive", url, "tool"})
				if err := collision.cmd.Execute(); err == nil || !strings.Contains(err.Error(), "already exists") {
					t.Fatalf("expected destination collision, got %v", err)
				}
			}
		})
	}
}

func TestInstallCompletionFlag(t *testing.T) {
	installDir := setupTestConfig(t)
	holdNewProvider(t)

	newProvider = func(string, string) (providers.Provider, error) {
		return testFetchProvider{file: &providers.File{
			Data:    strings.NewReader(testRunnablePayloadString(t)),
			Name:    "tool",
			Version: "1.0.0",
		}}, nil
	}

	root := newInstallCmd()
	root.cmd.SetArgs([]string{"--completions=fish", "https://example.test/acme/tool"})
	if err := root.cmd.Execute(); err != nil {
		t.Fatalf("install with --completions: %v", err)
	}
	installedPath := filepath.Join(installDir, "tool")
	if installed := config.Get().Bins[installedPath]; installed == nil || installed.CompletionShell == nil || *installed.CompletionShell != "fish" {
		t.Fatalf("installed completion selection = %#v, want fish", installed)
	}

	update := newInstallCmd()
	update.cmd.SetArgs([]string{"https://example.test/acme/tool"})
	if err := update.cmd.Execute(); err != nil {
		t.Fatalf("install without --completions: %v", err)
	}
	if installed := config.Get().Bins[installedPath]; installed == nil || installed.CompletionShell == nil || *installed.CompletionShell != "fish" {
		t.Fatalf("omitted completion selection was not preserved: %#v", installed)
	}

	disable := newInstallCmd()
	disable.cmd.SetArgs([]string{"--completions=off", "https://example.test/acme/tool"})
	if err := disable.cmd.Execute(); err != nil {
		t.Fatalf("install with --completions=off: %v", err)
	}
	if installed := config.Get().Bins[installedPath]; installed == nil || installed.CompletionShell != nil {
		t.Fatalf("completion selection was not disabled: %#v", installed)
	}

	fresh := newInstallCmd()
	fresh.cmd.SetArgs([]string{"https://example.test/acme/fresh", "fresh-tool"})
	if err := fresh.cmd.Execute(); err != nil {
		t.Fatalf("fresh install without --completions: %v", err)
	}
	if installed := config.Get().Bins[filepath.Join(installDir, "fresh-tool")]; installed == nil || installed.CompletionShell != nil {
		t.Fatalf("fresh install unexpectedly selected completions: %#v", installed)
	}

	invalid := newInstallCmd()
	invalid.cmd.SetArgs([]string{"--completions=powershell", "https://example.test/acme/tool"})
	if err := invalid.cmd.Execute(); err == nil || !strings.Contains(err.Error(), `unsupported --completions "powershell"`) {
		t.Fatalf("invalid completion shell error = %v", err)
	}
}

func TestInstallRejectsUnknownPackageType(t *testing.T) {
	cmd := newInstallCmd()
	cmd.cmd.SetArgs([]string{"--package-type=msi", "https://example.test/acme/tool"})

	err := cmd.cmd.Execute()
	if err == nil {
		t.Fatal("expected install command to reject unknown package type")
	}
	if !strings.Contains(err.Error(), `unsupported --package-type "msi"`) {
		t.Fatalf("unexpected error: %v", err)
	}
}

// recordingProvider answers every fetch with file (or fetchErr) and records the
// options of each fetch.
type recordingProvider struct {
	file     *providers.File
	fetchErr error
	fetches  *[]providers.FetchOpts
}

func (p recordingProvider) Fetch(opts *providers.FetchOpts) (*providers.File, error) {
	*p.fetches = append(*p.fetches, *opts)
	return p.file, p.fetchErr
}
func (p recordingProvider) GetLatestVersion() (*providers.ReleaseInfo, error) { return nil, nil }
func (p recordingProvider) Cleanup(*providers.CleanupOpts) error              { return nil }
func (p recordingProvider) GetID() string                                     { return "github" }

// stubLifecycles replaces both lifecycles and records which ones ran.
func stubLifecycles(t *testing.T) *[]string {
	t.Helper()
	holdLifecycleRegistry(t)
	var ran []string
	lifecycleRegistry = map[string]lifecycleStrategy{}
	for _, mode := range []string{config.InstallModeBinary, config.InstallModeSystemPackage} {
		lifecycleRegistry[mode] = lifecycleStrategy{install: func(opts installParams) (*installResult, error) {
			ran = append(ran, mode)
			return &installResult{Name: "tool", Version: "1.0.0", Path: opts.Path}, nil
		}}
	}
	return &ran
}

func TestInstallSelectsOneCandidateAndRunsItsKindLifecycle(t *testing.T) {
	for _, tc := range []struct {
		name       string
		file       *providers.File
		prefer     bool
		strict     bool
		path       string
		wantMode   string
		wantKinds  []assets.Kind
		wantPath   bool
		wantPrefer bool
	}{
		{name: "binary", file: &providers.File{Name: "tool", Kind: assets.KindBinary}, wantMode: config.InstallModeBinary, wantPath: true},
		{name: "unclassified provider file is a binary", file: &providers.File{Name: "tool"}, wantMode: config.InstallModeBinary, wantPath: true},
		{name: "system package", file: &providers.File{Name: "Tool.dmg", Kind: assets.KindSystemPackage}, wantMode: config.InstallModeSystemPackage},
		{name: "app bundle", file: &providers.File{Name: "Tool.app.tar.gz", Kind: assets.KindAppBundle}, wantMode: config.InstallModeSystemPackage},
		{name: "preference reaches selection", file: &providers.File{Name: "Tool.dmg", Kind: assets.KindSystemPackage}, prefer: true, wantPrefer: true, wantMode: config.InstallModeSystemPackage},
		{name: "strict system package", file: &providers.File{Name: "Tool.dmg", Kind: assets.KindSystemPackage}, strict: true, wantKinds: assets.SystemPackageKinds, wantMode: config.InstallModeSystemPackage},
		{name: "explicit path is binary only", file: &providers.File{Name: "tool"}, path: "./tool", wantKinds: []assets.Kind{assets.KindBinary}, wantMode: config.InstallModeBinary, wantPath: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setupTestConfig(t)
			holdNewProvider(t)
			var fetches []providers.FetchOpts
			tc.file.Data = strings.NewReader("")
			tc.file.Version = "1.0.0"
			newProvider = func(string, string) (providers.Provider, error) {
				return recordingProvider{file: tc.file, fetches: &fetches}, nil
			}
			ran := stubLifecycles(t)
			var gotParams installParams
			for mode, strategy := range lifecycleRegistry {
				install := strategy.install
				lifecycleRegistry[mode] = lifecycleStrategy{install: func(opts installParams) (*installResult, error) {
					gotParams = opts
					return install(opts)
				}}
			}

			root := newInstallCmd()
			root.opts.preferSystemPackage, root.opts.systemPackage = tc.prefer, tc.strict
			if err := root.installNew(installRequest{
				target:       installTarget{url: "github.com/acme/tool", path: tc.path},
				resolved:     &resolvedFetchRequest{url: "github.com/acme/tool", fetchOpts: providers.FetchOpts{Kinds: tc.wantKinds, PreferSystemPackage: tc.prefer}},
				resolvedPath: "/install",
			}); err != nil {
				t.Fatalf("installNew() error = %v", err)
			}
			if !slices.Equal(*ran, []string{tc.wantMode}) {
				t.Fatalf("lifecycles run = %v, want only %s", *ran, tc.wantMode)
			}
			if len(fetches) != 1 {
				t.Fatalf("release fetched %d times, want one selection pass", len(fetches))
			}
			if fetches[0].PreferSystemPackage != tc.wantPrefer || !slices.Equal(fetches[0].Kinds, tc.wantKinds) {
				t.Fatalf("fetch options kinds=%v prefer=%t, want kinds=%v prefer=%t", fetches[0].Kinds, fetches[0].PreferSystemPackage, tc.wantKinds, tc.wantPrefer)
			}
			if gotParams.fetched == nil || gotParams.fetched.file != tc.file {
				t.Fatal("the lifecycle must install the release the selection pass fetched")
			}
			if hasPath := gotParams.Path != ""; hasPath != tc.wantPath || gotParams.ResolvePath != tc.wantPath {
				t.Fatalf("path=%q resolve=%t, want a destination only for binaries", gotParams.Path, gotParams.ResolvePath)
			}
		})
	}
}

func TestInstallDoesNotRetryInAnotherModeOnCompatibilityError(t *testing.T) {
	setupTestConfig(t)
	holdNewProvider(t)
	var fetches []providers.FetchOpts
	newProvider = func(string, string) (providers.Provider, error) {
		return recordingProvider{fetchErr: fmt.Errorf("%w: nothing for this host", assets.ErrNoCompatibleFiles), fetches: &fetches}, nil
	}
	ran := stubLifecycles(t)

	err := newInstallCmd().installTarget(newInstallCmd().cmd, installTarget{url: "github.com/acme/tool", path: "Tool"})
	if !errors.Is(err, assets.ErrNoCompatibleFiles) {
		t.Fatalf("error = %v, want the compatibility error", err)
	}
	if len(fetches) != 1 || len(*ran) != 0 {
		t.Fatalf("fetches = %d, lifecycles run = %v; a failed selection must not be retried in another mode", len(fetches), *ran)
	}
}

func TestInstallReturnsLifecycleErrors(t *testing.T) {
	setupTestConfig(t)
	holdNewProvider(t)
	var fetches []providers.FetchOpts
	newProvider = func(string, string) (providers.Provider, error) {
		return recordingProvider{file: &providers.File{Data: strings.NewReader(""), Name: "tool", Version: "1.0.0"}, fetches: &fetches}, nil
	}
	holdLifecycleRegistry(t)
	fatalErr := errors.New("boom")
	lifecycleRegistry = map[string]lifecycleStrategy{
		config.InstallModeBinary: {install: func(installParams) (*installResult, error) { return nil, fatalErr }},
	}

	err := newInstallCmd().installTarget(newInstallCmd().cmd, installTarget{url: "github.com/acme/tool", path: "Tool"})
	if !errors.Is(err, fatalErr) {
		t.Fatalf("expected fatal error, got %v", err)
	}
}

func TestInstallIgnoresReleaseLaneDiscoveryWhenHistoryUnsupported(t *testing.T) {
	setupTestConfig(t)
	root := newInstallCmd()

	originalRegistry := lifecycleRegistry
	originalProviderFactory := newProvider
	defer func() {
		lifecycleRegistry = originalRegistry
		newProvider = originalProviderFactory
	}()

	newProvider = func(string, string) (providers.Provider, error) {
		return testFetchProvider{file: &providers.File{Data: strings.NewReader(""), Name: "tool", Version: "1.0.0"}}, nil
	}

	attempts := 0
	lifecycleRegistry = map[string]lifecycleStrategy{
		config.InstallModeBinary: {
			install: func(opts installParams) (*installResult, error) {
				attempts++
				return &installResult{Name: "tool", Version: "1.0.0", Path: opts.Path}, nil
			},
		},
		config.InstallModeSystemPackage: originalRegistry[config.InstallModeSystemPackage],
	}

	err := root.installTarget(root.cmd, installTarget{url: "github.com/acme/tool", path: "Tool"})
	if err != nil {
		t.Fatalf("unexpected install error: %v", err)
	}
	if attempts != 1 {
		t.Fatalf("expected one install attempt, got %d", attempts)
	}
}

func TestInstallExistingManagedBinaryReleaseLanePrecedence(t *testing.T) {
	compatibleAsset := fmt.Sprintf("tool_%s_%s.tar.gz", runtime.GOOS, runtime.GOARCH)
	tests := []struct {
		name           string
		installMode    string
		packageType    string
		newProvider    func() providers.Provider
		wantPrefix     string
		wantSystemPack bool
	}{
		{
			name:        "binary uses the single discovered bare lane",
			installMode: config.InstallModeBinary,
			newProvider: func() providers.Provider {
				return &staticProvider{history: []*providers.ReleaseInfo{{
					Version: "1.1.0",
					Assets:  []string{compatibleAsset},
				}}}
			},
			wantPrefix: providers.BareReleaseTagPrefix,
		},
		{
			name:        "system package uses the single discovered bare lane",
			installMode: config.InstallModeSystemPackage,
			packageType: "dmg",
			newProvider: func() providers.Provider {
				return &staticProvider{history: []*providers.ReleaseInfo{{
					Version: "1.1.0",
					Assets:  []string{compatibleAsset},
				}}}
			},
			wantPrefix:     providers.BareReleaseTagPrefix,
			wantSystemPack: true,
		},
		{
			name:        "binary keeps stored lane when no lane is discovered",
			installMode: config.InstallModeBinary,
			newProvider: func() providers.Provider {
				return &staticProvider{}
			},
			wantPrefix: "v",
		},
		{
			name:           "system package keeps stored lane when history is unsupported",
			installMode:    config.InstallModeSystemPackage,
			packageType:    "dmg",
			newProvider:    func() providers.Provider { return testFetchProvider{} },
			wantPrefix:     "v",
			wantSystemPack: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			defaultPath := setupTestConfig(t)
			existingPath := filepath.Join(defaultPath, "tool")
			config.Get().Bins[existingPath] = &config.Binary{
				Path:             existingPath,
				RemoteName:       "tool",
				URL:              "github.com/acme/tool",
				Version:          "v1.0.0",
				InstallMode:      tt.installMode,
				PackageType:      tt.packageType,
				PackagePath:      "nested/tool",
				ReleaseTagPrefix: "v",
			}

			originalRegistry := lifecycleRegistry
			originalProviderFactory := newProvider
			defer func() {
				lifecycleRegistry = originalRegistry
				newProvider = originalProviderFactory
			}()

			newProvider = func(string, string) (providers.Provider, error) {
				return tt.newProvider(), nil
			}

			registry := make(map[string]lifecycleStrategy, len(originalRegistry))
			for mode, strategy := range originalRegistry {
				registry[mode] = strategy
			}
			strategy := registry[tt.installMode]
			var got providers.FetchOpts
			strategy.install = func(opts installParams) (*installResult, error) {
				got = opts.FetchOpts
				return &installResult{Name: "tool", Version: "1.1.0", Path: existingPath}, nil
			}
			registry[tt.installMode] = strategy
			lifecycleRegistry = registry

			root := newInstallCmd()
			if err := root.installTarget(root.cmd, installTarget{url: "github.com/acme/tool", path: existingPath}); err != nil {
				t.Fatalf("unexpected install error: %v", err)
			}
			if got.ReleaseTagPrefix != tt.wantPrefix {
				t.Fatalf("unexpected release tag prefix: got %q, want %q", got.ReleaseTagPrefix, tt.wantPrefix)
			}
			if got.PackagePath != "nested/tool" {
				t.Fatalf("stored package path was not preserved: %q", got.PackagePath)
			}
			wantKinds := []assets.Kind{assets.KindBinary}
			if tt.wantSystemPack {
				wantKinds = []assets.Kind{assets.KindSystemPackage}
			}
			if !slices.Equal(got.Kinds, wantKinds) {
				t.Fatalf("unexpected fetch kinds: got %v, want %v", got.Kinds, wantKinds)
			}
			if tt.wantSystemPack && got.PackageType != tt.packageType {
				t.Fatalf("stored package type was not preserved: got %q, want %q", got.PackageType, tt.packageType)
			}
		})
	}
}

func TestExistingBinaryForInstallMatchesURLOrRequestedPath(t *testing.T) {
	bins := map[string]*config.Binary{
		"/tmp/tool": {Path: "/tmp/tool", URL: "https://example.test/acme/tool", Provider: "github"},
	}
	for _, tc := range []struct{ name, url, path string }{
		{"same URL", "https://example.test/acme/tool", ""},
		{"requested path of another source", "https://example.test/other", "/tmp/tool"},
	} {
		if existingBinaryForInstall(bins, tc.url, "", tc.path, "") == nil {
			t.Errorf("%s: expected the managed binary to be found", tc.name)
		}
	}
	if existingBinaryForInstall(bins, "https://example.test/other", "", "/tmp/elsewhere", "") != nil {
		t.Error("a different URL and path must not match")
	}
}

func TestParseInstallTargets(t *testing.T) {
	for _, tc := range []struct {
		name     string
		args     []string
		wantURLs []string
		wantPath string
	}{
		{"single URL", []string{"github.com/cli/cli"}, []string{"github.com/cli/cli"}, ""},
		{"URL with destination path", []string{"github.com/cli/cli", "./bin/gh"}, []string{"github.com/cli/cli"}, "./bin/gh"},
		{"several URLs", []string{"github.com/cli/cli", "github.com/sharkdp/fd", "docker://hashicorp/terraform:light"}, []string{"github.com/cli/cli", "github.com/sharkdp/fd", "docker://hashicorp/terraform:light"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			targets, err := parseInstallTargets(tc.args, false)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			var urls []string
			for _, target := range targets {
				urls = append(urls, target.url)
				if target.path != tc.wantPath {
					t.Fatalf("target %+v path, want %q", target, tc.wantPath)
				}
			}
			if !slices.Equal(urls, tc.wantURLs) {
				t.Fatalf("target URLs = %v, want %v", urls, tc.wantURLs)
			}
		})
	}
}

func TestParseInstallTargetsRejectsMixedMultiArgs(t *testing.T) {
	_, err := parseInstallTargets([]string{"github.com/cli/cli", "github.com/sharkdp/fd", "./bin/custom"}, false)
	if err == nil {
		t.Fatal("expected parseInstallTargets to reject non-url argument in multi-url mode")
	}
	if !strings.Contains(err.Error(), "all arguments must be URLs") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestParseInstallTargetsSystemPackageRejectsFilesystemPath(t *testing.T) {
	_, err := parseInstallTargets([]string{"github.com/cli/cli", "./bin/gh"}, true)
	if err == nil {
		t.Fatal("expected parseInstallTargets to reject filesystem path in --system-package mode")
	}
	if !strings.Contains(err.Error(), "does not accept filesystem paths") {
		t.Fatalf("unexpected error: %v", err)
	}
}
