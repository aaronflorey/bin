package assets

import (
	"errors"
	"slices"
	"testing"
)

func TestResolveReleaseCandidateIsIndependentOfCandidateOrder(t *testing.T) {
	request := releaseCandidateResolutionRequest{
		Product:            "agentsview",
		Target:             ReleaseTarget{OS: []string{"darwin"}, Architecture: []string{"arm64"}},
		PackagePreferences: []ReleasePackageFormat{"zip", "tar.gz"},
	}
	candidates := []ReleaseCandidate{
		{ID: "helper.zip", Product: "helper", Target: ReleaseTarget{OS: []string{"darwin"}, Architecture: []string{"arm64"}}, Format: "zip"},
		{ID: "agentsview.tar.gz", Product: "agentsview", Target: ReleaseTarget{OS: []string{"darwin"}, Architecture: []string{"arm64"}}, Format: "tar.gz"},
		{ID: "agentsview.zip", Product: "agentsview", Target: ReleaseTarget{OS: []string{"darwin"}, Architecture: []string{"arm64"}}, Format: "zip"},
	}
	for _, ordered := range [][]ReleaseCandidate{candidates, {candidates[2], candidates[0], candidates[1]}} {
		result, err := resolveReleaseCandidate(ordered, request)
		if err != nil || result.Candidate.ID != "agentsview.zip" {
			t.Fatalf("resolveReleaseCandidate() = %#v, %v; want agentsview.zip", result, err)
		}
	}
}

func TestResolveReleaseCandidateTargetAndVariantSafety(t *testing.T) {
	request := releaseCandidateResolutionRequest{Product: "tool", Target: ReleaseTarget{
		OS: []string{"linux"}, Architecture: []string{"amd64"}, ABI: []string{"glibc"},
	}}
	candidates := []ReleaseCandidate{
		{ID: "tool-darwin", Product: "tool", Target: ReleaseTarget{OS: []string{"darwin"}, Architecture: []string{"amd64"}}},
		{ID: "tool-musl", Product: "tool", Target: ReleaseTarget{OS: []string{"linux"}, Architecture: []string{"x64"}, ABI: []string{"musl"}}},
		{ID: "tool-avx2", Product: "tool", Target: ReleaseTarget{OS: []string{"linux"}, Architecture: []string{"amd64"}, ABI: []string{"gnu"}, CPUVariant: []string{"avx2"}}},
	}
	result, err := resolveReleaseCandidate(candidates, request)
	if err != nil || result.Candidate.ID != "tool-musl" {
		t.Fatalf("static musl fallback = %#v, %v", result, err)
	}

	result, err = resolveReleaseCandidate(append(candidates, ReleaseCandidate{ID: "tool", Product: "tool", Target: ReleaseTarget{OS: []string{"linux", "linux"}, Architecture: []string{"amd64", "x86_64"}, ABI: []string{"glibc", "gnu"}}}), request)
	if err != nil || result.Candidate.ID != "tool" {
		t.Fatalf("baseline resolution = %#v, %v", result, err)
	}

	_, err = resolveReleaseCandidate([]ReleaseCandidate{{ID: "glibc", Product: "tool", Target: ReleaseTarget{OS: []string{"linux"}, Architecture: []string{"amd64"}, ABI: []string{"glibc"}}}}, releaseCandidateResolutionRequest{Product: "tool", Target: ReleaseTarget{OS: []string{"linux"}, Architecture: []string{"amd64"}, ABI: []string{"musl"}}})
	assertReleaseCandidateReason(t, err, errIncompatibleReleaseTarget, ReleaseCandidateIncompatible)
}

func TestResolveReleaseCandidateDoesNotRankEquallyEligibleCPUVariants(t *testing.T) {
	candidates := []ReleaseCandidate{
		{ID: "avx2", Product: "tool", Target: ReleaseTarget{CPUVariant: []string{"avx2"}}},
		{ID: "avx512", Product: "tool", Target: ReleaseTarget{CPUVariant: []string{"avx512"}}},
	}
	request := releaseCandidateResolutionRequest{Product: "tool", Target: ReleaseTarget{CPUVariant: []string{"avx2", "avx512"}}}
	_, err := resolveReleaseCandidate(candidates, request)
	assertReleaseCandidateReason(t, err, errAmbiguousReleaseVariant, ReleaseCandidateAmbiguousVariant)
}

func TestDescribedAppImageImpliesLinuxTarget(t *testing.T) {
	candidate := describeReleaseCandidate(&Asset{Name: "tool.AppImage"}, "")
	for _, os := range []string{"darwin", "windows"} {
		_, err := resolveReleaseCandidate([]ReleaseCandidate{candidate}, releaseCandidateResolutionRequest{Product: "tool", Target: ReleaseTarget{OS: []string{os}}})
		assertReleaseCandidateReason(t, err, errIncompatibleReleaseTarget, ReleaseCandidateIncompatible)
	}
	contradictory := describeReleaseCandidate(&Asset{Name: "tool-darwin.AppImage"}, "")
	_, err := resolveReleaseCandidate([]ReleaseCandidate{contradictory}, releaseCandidateResolutionRequest{Product: "tool", Target: ReleaseTarget{OS: []string{"linux"}}})
	assertReleaseCandidateReason(t, err, errIncompatibleReleaseTarget, ReleaseCandidateIncompatible)
}

func TestResolveReleaseCandidateDeduplicatesFormatPreferences(t *testing.T) {
	candidates := []ReleaseCandidate{
		{ID: "tool.tar.gz", Product: "tool", Format: "tar.gz"},
		{ID: "tool.zip", Product: "tool", Format: "zip"},
	}
	result, err := resolveReleaseCandidate(candidates, releaseCandidateResolutionRequest{
		Product:            "tool",
		PackagePreferences: []ReleasePackageFormat{"zip", "ZIP", "tar.gz"},
	})
	if err != nil || result.Candidate.ID != "tool.zip" {
		t.Fatalf("deduplicated format preference = %#v, %v", result, err)
	}
}

func TestResolveReleaseCandidateStableFailureReasons(t *testing.T) {
	_, err := resolveReleaseCandidate(nil, releaseCandidateResolutionRequest{})
	assertReleaseCandidateReason(t, err, errNoEligibleReleaseCandidate, ReleaseCandidateNoEligible)

	_, err = resolveReleaseCandidate([]ReleaseCandidate{{ID: "tool", Product: "tool"}, {ID: "helper", Product: "helper"}}, releaseCandidateResolutionRequest{})
	assertReleaseCandidateReason(t, err, errAmbiguousReleaseProduct, ReleaseCandidateAmbiguousProduct)

	_, err = resolveReleaseCandidate([]ReleaseCandidate{{ID: "tool", Product: "tool"}}, releaseCandidateResolutionRequest{ExplicitID: "missing"})
	assertReleaseCandidateReason(t, err, nil, ReleaseCandidateInvalidSelection)

	_, err = resolveReleaseCandidate([]ReleaseCandidate{{ID: "tool", Product: "tool"}}, releaseCandidateResolutionRequest{Product: "other", ExplicitID: "tool"})
	assertReleaseCandidateReason(t, err, nil, ReleaseCandidateInvalidSelection)
}

func assertReleaseCandidateReason(t *testing.T, err, want error, reason ReleaseCandidateResolutionReason) {
	t.Helper()
	// A nil want is a reason that has no sentinel.
	if want != nil && !errors.Is(err, want) {
		t.Fatalf("error = %v, want %v", err, want)
	}
	var resolutionErr *ReleaseCandidateResolutionError
	if !errors.As(err, &resolutionErr) || resolutionErr.Reason != reason {
		t.Fatalf("resolution error = %#v, want reason %q", resolutionErr, reason)
	}
}

func TestReleaseBuildVariantTreatsVersionsAndPackagingAsNotVariant(t *testing.T) {
	for name, want := range map[string]string{
		"tool_1.2.3_linux_amd64.tar.gz":                  "",
		"tool_1.2.3-beta.1_linux_amd64.tar.gz":           "",
		"tool_2.0.0rc1_linux_amd64.tar.gz":               "",
		"tool-1.2.3-rc2-linux-amd64":                     "",
		"T3-Code-0.0.46-nightly.20261007.2787-arm64.dmg": "",
		"tool-1.2.3-linux-amd64-static":                  "static",
		"tool-1.2.3-beta-linux-amd64":                    "beta",
		"tool_1.0.0_amd64.deb":                           "",
		"tool_1.0.0_amd64.flatpak":                       "",
		"tool_1.0.0_amd64.flatpack":                      "",
		"tool-1.0.0-1.x86_64.rpm":                        "",
		"Tool-1.2.3.x86_64.AppImage":                     "",
		"tool-1.0.0.x86_64.tar.gz":                       "",
		"tool-1.0-x86_64.pkg.tar.zst":                    "",
		"tool-1.0-x86_64-static.pkg.tar.zst":             "static",
	} {
		if got := describeReleaseCandidate(&Asset{Name: name}, "").Variant; got != want {
			t.Errorf("variant of %q = %q, want %q", name, got, want)
		}
	}
}

func TestIsVersionToken(t *testing.T) {
	for token, want := range map[string]bool{
		"1.2.3":                 true,
		"v2":                    true,
		"2.0.0rc1":              true,
		"beta.1":                true,
		"rc2":                   true,
		"nightly.20261007.2787": true,
		"20261007":              true,
		"0rc1":                  true,
		"preview.2":             true,
		"2fa":                   false,
		"3d":                    false,
		"7zz":                   false,
		"1password":             false,
		"beta":                  false,
		"linux":                 false,
		"v":                     false,
		"1..2":                  false,
		"":                      false,
	} {
		if got := isVersionToken(token); got != want {
			t.Errorf("isVersionToken(%q) = %v, want %v", token, got, want)
		}
	}
}

func TestSystemPackageAliasesDescribeTheSameCandidate(t *testing.T) {
	for _, name := range []string{"tool_1.0.0_amd64.flatpak", "tool_1.0.0_amd64.flatpack"} {
		candidate := describeReleaseCandidate(&Asset{Name: name}, "")
		if candidate.Format != systemPackageFormat || len(candidate.ImpliedTarget.OS) != 1 || candidate.ImpliedTarget.OS[0] != "linux" {
			t.Errorf("describeReleaseCandidate(%q) = %+v, want a Linux system package", name, candidate)
		}
	}
	dmg := describeReleaseCandidate(&Asset{Name: "tool_1.0.0_arm64.dmg"}, "")
	if len(dmg.ImpliedTarget.OS) != 1 || dmg.ImpliedTarget.OS[0] != "darwin" {
		t.Errorf("dmg implied target = %+v, want darwin", dmg.ImpliedTarget)
	}
}

func TestDigitLedNamesStayInProductAndVariant(t *testing.T) {
	for name, want := range map[string]struct{ product, variant string }{
		"tool-2fa_1.0.0_linux_amd64.tar.gz": {"tool-2fa", ""},
		"obj-3d-1.0.0-linux-amd64.tar.gz":   {"obj-3d", ""},
		"tool_1.0.0_linux_amd64_7zz.tar.gz": {"tool", "7zz"},
		"tool-2.0.0rc1-linux-amd64.tar.gz":  {"tool", ""},
		"sops-v3.9.1.linux.amd64":           {"sops", ""},
		"tool_linux_amd64_1password.tar.gz": {"tool", "1password"},
		"tool-linux-x86_64v3.tar.gz":        {"tool", "amd64v3"},
	} {
		candidate := describeReleaseCandidate(&Asset{Name: name}, "")
		if candidate.Product != want.product || candidate.Variant != want.variant {
			t.Errorf("%q = product %q variant %q, want %q %q", name, candidate.Product, candidate.Variant, want.product, want.variant)
		}
	}
}

func TestWasmTargetDoesNotBecomeASeparateProduct(t *testing.T) {
	useHost(t, testDarwinARM)
	candidate := describeReleaseCandidate(&Asset{Name: "nvim-wasm-emscripten.zip"}, "")
	if candidate.Product != "nvim" || !slices.Equal(candidate.Target.Architecture, []string{"wasm"}) {
		t.Fatalf("candidate = %+v, want nvim for wasm target", candidate)
	}

	selected, err := NewFilter(&FilterOpts{NonInteractive: true}).FilterAssets("neovim", []*Asset{
		{Name: "nvim-wasm-emscripten.zip"},
		{Name: "nvim-macos-arm64.tar.gz"},
	})
	if err != nil || selected.Name != "nvim-macos-arm64.tar.gz" {
		t.Fatalf("FilterAssets() = %+v, %v; want the macOS release", selected, err)
	}
}

func TestSplitArm64TokenMatchesArm64WithoutMatchingArm32(t *testing.T) {
	useHost(t, testDarwinARM)
	arm64 := describeReleaseCandidate(&Asset{Name: "LocalSend-CLI-1.19.1-macos-arm-64.tar.gz"}, "")
	if !slices.Equal(arm64.Target.Architecture, []string{"arm64"}) {
		t.Fatalf("arm-64 architecture = %v, want arm64", arm64.Target.Architecture)
	}
	if !candidateMatchesReleaseTarget(arm64, host().target()) {
		t.Fatal("arm-64 candidate should match Darwin arm64")
	}
	arm32 := describeReleaseCandidate(&Asset{Name: "tool-macos-arm-32.tar.gz"}, "")
	if candidateMatchesReleaseTarget(arm32, host().target()) {
		t.Fatalf("arm-32 candidate architecture %v must not match Darwin arm64", arm32.Target.Architecture)
	}
	x86 := describeReleaseCandidate(&Asset{Name: "tool-linux-x86-64.tar.gz"}, "")
	if !slices.Equal(x86.Target.Architecture, []string{"amd64"}) {
		t.Fatalf("x86-64 architecture = %v, want amd64", x86.Target.Architecture)
	}
}

func TestArchitectureFollowedByAlphanumericsIsNoArchitecture(t *testing.T) {
	candidate := describeReleaseCandidate(&Asset{Name: "tool-linux-x86_64v3.tar.gz"}, "")
	if len(candidate.Target.Architecture) != 0 {
		t.Fatalf("architectures = %v, want none", candidate.Target.Architecture)
	}
}

func TestARMHostPrefersPlainArmOverRevisions(t *testing.T) {
	useHost(t, hostPlatform{OS: "linux", Arch: "arm", Libc: "glibc"})

	ripgrep := []*Asset{
		{Name: "ripgrep-14.1.0-aarch64-unknown-linux-gnu.tar.gz"},
		{Name: "ripgrep-14.1.0-arm-unknown-linux-gnueabihf.tar.gz"},
		{Name: "ripgrep-14.1.0-armv7-unknown-linux-gnueabihf.tar.gz"},
		{Name: "ripgrep-14.1.0-armv7-unknown-linux-musleabi.tar.gz"},
		{Name: "ripgrep-14.1.0-armv7-unknown-linux-musleabihf.tar.gz"},
		{Name: "ripgrep-14.1.0-i686-unknown-linux-gnu.tar.gz"},
		{Name: "ripgrep-14.1.0-x86_64-unknown-linux-musl.tar.gz"},
	}
	got, err := NewFilter(&FilterOpts{NonInteractive: true}).FilterAssets("ripgrep", ripgrep)
	if err != nil || got.Name != "ripgrep-14.1.0-arm-unknown-linux-gnueabihf.tar.gz" {
		t.Fatalf("FilterAssets() = %v, %v; want the plain arm build", got, err)
	}

	revisionsOnly := []*Asset{{Name: "tool-linux-armv6.tar.gz"}, {Name: "tool-linux-armv7.tar.gz"}}
	got, err = NewFilter(&FilterOpts{NonInteractive: true}).FilterAssets("tool", revisionsOnly)
	if err != nil || got.Name != "tool-linux-armv6.tar.gz" {
		t.Fatalf("armv6 and armv7 builds only: FilterAssets() = %v, %v; want the armv6 build", got, err)
	}
}
