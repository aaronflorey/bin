package assets

import (
	"cmp"
	"slices"
	"strings"
	"testing"
)

// kensakuRelease is the asset list of yid/kensaku v1.0.20, a Tauri app that
// ships a CLI, installers and app bundles for every platform.
var kensakuRelease = []string{
	"install.ps1", "install.sh",
	"kensaku-1.0.20-1.x86_64.rpm",
	"kensaku-cli-linux-x86_64", "kensaku-cli-macos-aarch64", "kensaku-cli-macos-universal",
	"kensaku-cli-windows-aarch64.exe", "kensaku-cli-windows-x86_64.exe",
	"kensaku-portable-1.0.20-arm64.zip", "kensaku-portable-1.0.20-x64.zip",
	"kensaku.app.tar.gz", "kensaku.app.tar.gz.sig",
	"kensaku_1.0.20_amd64.AppImage", "kensaku_1.0.20_amd64.AppImage.sig", "kensaku_1.0.20_amd64.deb",
	"kensaku_1.0.20_arm64-setup.exe", "kensaku_1.0.20_arm64-setup.exe.sig", "kensaku_1.0.20_arm64_en-US.msi",
	"kensaku_1.0.20_universal.dmg",
	"kensaku_1.0.20_x64-setup.exe", "kensaku_1.0.20_x64-setup.exe.sig", "kensaku_1.0.20_x64_en-US.msi",
	"latest.json", "SHA256SUMS",
}

func kensakuAssets() []*Asset {
	list := make([]*Asset, 0, len(kensakuRelease))
	for _, name := range kensakuRelease {
		list = append(list, &Asset{Name: name})
	}
	return list
}

func TestKensakuReleaseSelectsAcrossKinds(t *testing.T) {
	tests := []struct {
		name     string
		host     hostPlatform
		managers []string
		// all lists every compatible candidate with its kind, as --all prompts.
		all []string
		// defaultPick is the asset a plain install selects.
		defaultPick string
		// preferredPick is the asset --prefer-system-package selects; empty
		// means the choice is the plain install's.
		preferredPick string
		// preferredAmbiguous marks several system packages that tie, so the
		// non-interactive choice is refused.
		preferredAmbiguous bool
	}{
		{
			name: "darwin/arm64", host: testDarwinARM, managers: []string{"dmg", "app"},
			all: []string{
				"install.ps1", "install.sh", "kensaku-cli-macos-aarch64", "kensaku-cli-macos-universal",
				"kensaku-portable-1.0.20-arm64.zip", "kensaku.app.tar.gz (app bundle)", "kensaku_1.0.20_universal.dmg (system package: dmg)",
			},
			defaultPick:   "kensaku-cli-macos-aarch64",
			preferredPick: "kensaku_1.0.20_universal.dmg",
		},
		{
			name: "linux/amd64", host: testLinuxAMD, managers: []string{"deb", "rpm"},
			all: []string{
				"install.ps1", "install.sh", "kensaku-1.0.20-1.x86_64.rpm (system package: rpm)", "kensaku-cli-linux-x86_64",
				"kensaku-portable-1.0.20-x64.zip", "kensaku_1.0.20_amd64.AppImage", "kensaku_1.0.20_amd64.deb (system package: deb)",
			},
			defaultPick:        "kensaku-cli-linux-x86_64",
			preferredAmbiguous: true,
		},
		{
			name: "windows/amd64", host: testWindowsAMD,
			all: []string{
				"install.ps1", "install.sh", "kensaku-cli-windows-x86_64.exe", "kensaku-portable-1.0.20-x64.zip", "kensaku_1.0.20_x64-setup.exe",
			},
			defaultPick: "kensaku-cli-windows-x86_64.exe",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			useHost(t, tt.host)
			usePackageManagers(t, tt.managers...)

			t.Run("all lists every compatible kind", func(t *testing.T) {
				var offered []string
				stubSelection(t, func(_ string, options []string) (int, error) {
					offered = options
					return 0, nil
				})
				if _, err := NewFilter(&FilterOpts{SkipScoring: true}).FilterAssets("kensaku", kensakuAssets()); err != nil {
					t.Fatal(err)
				}
				if !slices.Equal(offered, tt.all) {
					t.Fatalf("--all offered %q, want %q", offered, tt.all)
				}
			})

			t.Run("default pick", func(t *testing.T) {
				assertPick(t, &FilterOpts{NonInteractive: true}, tt.defaultPick)
			})

			t.Run("prefer system package", func(t *testing.T) {
				want := cmp.Or(tt.preferredPick, tt.defaultPick)
				if tt.preferredAmbiguous {
					want = ""
				}
				assertPick(t, &FilterOpts{NonInteractive: true, PreferSystemPackage: true}, want)
			})
		})
	}
}

// assertPick checks the one asset a non-interactive selection chooses, or that
// the choice is refused as ambiguous when want is empty.
func assertPick(t *testing.T, opts *FilterOpts, want string) {
	t.Helper()
	got, err := NewFilter(opts).FilterAssets("kensaku", kensakuAssets())
	if want == "" {
		if err == nil || !strings.Contains(err.Error(), "multiple matches") {
			t.Fatalf("selected %+v, %v; want an ambiguity error", got, err)
		}
		return
	}
	if err != nil || got.Name != want {
		t.Fatalf("selected %+v, %v; want %s", got, err, want)
	}
}

func stubSelection(t *testing.T, choose func(string, []string) (int, error)) {
	t.Helper()
	previousSelect, previousInteractive := selectOption, isInteractive
	t.Cleanup(func() { selectOption, isInteractive = previousSelect, previousInteractive })
	selectOption = choose
	isInteractive = func() bool { return true }
}

func TestKindsLimitTheCandidates(t *testing.T) {
	useHost(t, testDarwinARM)
	usePackageManagers(t, "dmg", "app")

	tests := []struct {
		name string
		opts FilterOpts
		want string
	}{
		{"binary only ignores a preferred system package", FilterOpts{Kinds: []Kind{KindBinary}, PreferSystemPackage: true}, "kensaku-cli-macos-aarch64"},
		{"system kinds skip the binary", FilterOpts{Kinds: SystemPackageKinds}, "kensaku_1.0.20_universal.dmg"},
		{"app bundle only", FilterOpts{Kinds: []Kind{KindAppBundle}}, "kensaku.app.tar.gz"},
		{"package type restricts system candidates", FilterOpts{Kinds: SystemPackageKinds, PackageType: "app"}, "kensaku.app.tar.gz"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opts := tt.opts
			opts.NonInteractive = true
			assertPick(t, &opts, tt.want)
		})
	}
}

func TestExplicitAppTypeRequiresAndFindsAnAppArchive(t *testing.T) {
	useHost(t, testDarwinARM)
	usePackageManagers(t, "app")
	assets := []*Asset{
		{Name: "kensaku-cli-macos-aarch64"},
		{Name: "kensaku.tar.gz"},
	}
	selected, err := NewFilter(&FilterOpts{PackageType: "app", NonInteractive: true}).FilterAssets("kensaku", assets)
	if err != nil || selected.Name != "kensaku.tar.gz" {
		t.Fatalf("FilterAssets() = %+v, %v; want generic app archive", selected, err)
	}

	useHost(t, testLinuxAMD)
	_, err = NewFilter(&FilterOpts{PackageType: "app", NonInteractive: true}).FilterAssets("kensaku", assets)
	if err == nil || !strings.Contains(err.Error(), "compatible files") {
		t.Fatalf("FilterAssets() on Linux = %v, want no compatible app candidate", err)
	}
}

func TestExplicitAppTypePrefersNamedAppArchiveToGenericArchive(t *testing.T) {
	useHost(t, testDarwinARM)
	usePackageManagers(t, "app")
	selected, err := NewFilter(&FilterOpts{PackageType: "app", NonInteractive: true}).FilterAssets("kensaku", []*Asset{
		{Name: "kensaku.tar.gz"},
		{Name: "kensaku.app.tar.gz"},
	})
	if err != nil || selected.Name != "kensaku.app.tar.gz" {
		t.Fatalf("FilterAssets() = %+v, %v; want named app archive", selected, err)
	}
}

func TestSystemPackagesNeedTheirManager(t *testing.T) {
	useHost(t, testDarwinARM)
	usePackageManagers(t) // no package manager at all

	assertPick(t, &FilterOpts{NonInteractive: true, PreferSystemPackage: true}, "kensaku-cli-macos-aarch64")

	_, err := NewFilter(&FilterOpts{NonInteractive: true, Kinds: SystemPackageKinds}).FilterAssets("kensaku", kensakuAssets())
	if err == nil || !strings.Contains(err.Error(), "Could not find any compatible files") {
		t.Fatalf("system kinds without a package manager error = %v, want no compatible files", err)
	}
}

func TestAppBundleArchivesAreOnlyCompatibleWithMacOS(t *testing.T) {
	useHost(t, testLinuxAMD)
	usePackageManagers(t, "app")

	_, err := NewFilter(&FilterOpts{NonInteractive: true, Kinds: []Kind{KindAppBundle}}).FilterAssets("kensaku", kensakuAssets())
	if err == nil || !strings.Contains(err.Error(), "Could not find any compatible files") {
		t.Fatalf("app bundle on linux error = %v, want no compatible files", err)
	}
}

func TestKindOfAndLabel(t *testing.T) {
	tests := []struct {
		name  string
		kind  Kind
		label string
	}{
		{"tool-linux-amd64.tar.gz", KindBinary, "tool-linux-amd64.tar.gz"},
		{"tool_1.0_universal.dmg", KindSystemPackage, "tool_1.0_universal.dmg (system package: dmg)"},
		{"tool_1.0_amd64.deb", KindSystemPackage, "tool_1.0_amd64.deb (system package: deb)"},
		{"Tool.app.zip", KindAppBundle, "Tool.app.zip (app bundle)"},
		{"tool.app.tgz", KindAppBundle, "tool.app.tgz (app bundle)"},
		{"tool.tar.gz", KindBinary, "tool.tar.gz"},
	}
	for _, tt := range tests {
		if got := KindOf(tt.name); got != tt.kind {
			t.Errorf("KindOf(%q) = %q, want %q", tt.name, got, tt.kind)
		}
		if got := Label(tt.name); got != tt.label {
			t.Errorf("Label(%q) = %q, want %q", tt.name, got, tt.label)
		}
	}
}
