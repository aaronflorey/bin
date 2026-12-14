package assets

import (
	"slices"
	"testing"
)

func TestChecksumSidecarsOfAnyAlgorithmAreNotCandidates(t *testing.T) {
	useHost(t, testLinuxAMD)

	for _, suffix := range []string{".md5sum", ".sha1sum", ".sha1", ".md5", ".sha512sum", ".sha256"} {
		got, err := NewFilter(&FilterOpts{NonInteractive: true}).FilterAssets("tool", []*Asset{
			{Name: "tool_linux_amd64"},
			{Name: "tool_linux_amd64" + suffix},
		})
		if err != nil || got.Name != "tool_linux_amd64" {
			t.Fatalf("with %s sidecar: FilterAssets() = %v, %v; want the binary", suffix, got, err)
		}
	}
}

func TestPackageFilesAreNotBinaries(t *testing.T) {
	useHost(t, testLinuxAMD)

	for _, name := range []string{
		"tool-1.0-x86_64.pkg.tar.gz", "tool-1.0-x86_64.pkg.tar.zst", "tool-1.0-x86_64.pkg.tar",
		"tool_1.0_windows_amd64.msi", "tool-1.0-py3-none-any.whl", "tool_1.0_amd64.deb",
		"tool-aarch64-apple-darwin.pkg",
	} {
		if !looksLikePackageArtifact(name) {
			t.Errorf("looksLikePackageArtifact(%q) = false", name)
		}
		if got := filterInstallableAssets(&FilterOpts{Kinds: []Kind{KindBinary}}, []*Asset{{Name: name}}); len(got) != 0 {
			t.Errorf("binary mode kept package file %q", name)
		}
	}
	if candidate := describeReleaseCandidate(&Asset{Name: "tool-1.0-x86_64.pkg.tar.gz"}, ""); candidate.Format != systemPackageFormat {
		t.Errorf("pkg.tar.gz format = %q, want %q", candidate.Format, systemPackageFormat)
	}
}

func TestArchitectureTokenX86_64IsOneToken(t *testing.T) {
	for name, want := range map[string][]string{
		"tool-x86_64-linux":  {"amd64"},
		"tool_x86_64.tar.gz": {"amd64"},
		"tool-x86-linux":     {"386"},
		"tool-i386-x86_64":   {"amd64", "386"},
	} {
		got := namedTargetFacts(name, archTable)
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("architectures of %q = %v, want %v", name, got, want)
		}
	}
}

func TestNamesContainingSHA256AreNotChecksumFiles(t *testing.T) {
	useHost(t, testLinuxAMD)

	for _, name := range []string{"sha256tree_linux_amd64", "tool-sha256-linux-amd64"} {
		if IsKnownNonRunnableName(name) || IsChecksumFile(name) {
			t.Errorf("%q was classified as a checksum file", name)
		}
		got, err := NewFilter(&FilterOpts{NonInteractive: true}).FilterAssets("tool", []*Asset{{Name: name}})
		if err != nil || got.Name != name {
			t.Errorf("FilterAssets(%q) = %v, %v; want the binary", name, got, err)
		}
	}
	for _, name := range []string{"sha256.sum", "tool_linux_amd64.sha256.txt", "tool.sha256", "SHA256SUMS", "tool_linux_amd64.sha256sum"} {
		if !IsKnownNonRunnableName(name) || !IsChecksumFile(name) {
			t.Errorf("%q was not classified as a checksum file", name)
		}
	}
}
