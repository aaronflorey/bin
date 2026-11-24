package assets

import (
	"testing"

	"github.com/aaronflorey/bin/pkg/config"
)

// Descriptors recorded by the released version must keep resolving the next
// release of the same asset, even where this version spells the product or
// variant of that name differently.
func TestReleasedStoredDescriptorResolvesNextRelease(t *testing.T) {
	linuxAMD := &config.SelectionTarget{OS: "linux", Architecture: "amd64"}
	empty, dottedPlatform := "", "linux.amd64"
	flatpak, joinedVersion, joinedVersionShellcheck, twoFA, threeD := "amd64.flatpak", "v3.9.1.linux.amd64", "v0.10.0.linux.amd64", "2fa", "3d"
	for _, test := range []struct {
		previous, next string
		stored         config.SelectionDescriptor
		host           hostPlatform
		systemPackage  bool
	}{
		{"tool-1.0.0-1.x86_64.rpm", "tool-1.1.0-1.x86_64.rpm", config.SelectionDescriptor{LogicalProduct: "tool", Target: linuxAMD, Variant: &empty}, testLinuxAMD, true},
		{"Tool-1.2.3.x86_64.AppImage", "Tool-1.2.4.x86_64.AppImage", config.SelectionDescriptor{LogicalProduct: "tool", Target: linuxAMD, Variant: &empty}, testLinuxAMD, false},
		{"tool-1.0.0.x86_64.tar.gz", "tool-1.1.0.x86_64.tar.gz", config.SelectionDescriptor{LogicalProduct: "tool", Target: linuxAMD, Variant: &empty}, testLinuxAMD, false},
		{"tool_1.0.0_linux.x86_64.tar.gz", "tool_1.1.0_linux.x86_64.tar.gz", config.SelectionDescriptor{LogicalProduct: "tool", Target: linuxAMD, Variant: &dottedPlatform}, testLinuxAMD, false},
		{"tool.tar.gz", "tool.tar.gz", config.SelectionDescriptor{LogicalProduct: "tool-tar-gz", Variant: &empty}, testLinuxAMD, false},
		{"tool.zip", "tool.zip", config.SelectionDescriptor{LogicalProduct: "tool-zip", Variant: &empty}, testLinuxAMD, false},
		{"tool-static.tar.gz", "tool-static.tar.gz", config.SelectionDescriptor{LogicalProduct: "tool-static-tar-gz", Variant: &empty}, testLinuxAMD, false},
		{"tool_1.0.0_linux_amd64.flatpak", "tool_1.1.0_linux_amd64.flatpak", config.SelectionDescriptor{LogicalProduct: "tool", Target: linuxAMD, Variant: &flatpak}, testLinuxAMD, true},
		{"sops-v3.9.1.linux.amd64", "sops-v3.10.0.linux.amd64", config.SelectionDescriptor{LogicalProduct: "sops", Target: linuxAMD, Variant: &joinedVersion}, testLinuxAMD, false},
		{"shellcheck-v0.10.0.linux.x86_64.tar.xz", "shellcheck-v0.11.0.linux.x86_64.tar.xz", config.SelectionDescriptor{LogicalProduct: "shellcheck", Target: linuxAMD, Variant: &joinedVersionShellcheck}, testLinuxAMD, false},
		{"tool-2fa_1.0.0_linux_amd64.tar.gz", "tool-2fa_1.1.0_linux_amd64.tar.gz", config.SelectionDescriptor{LogicalProduct: "tool", Target: linuxAMD, Variant: &twoFA}, testLinuxAMD, false},
		{"obj-3d-1.0.0-linux-amd64.tar.gz", "obj-3d-1.1.0-linux-amd64.tar.gz", config.SelectionDescriptor{LogicalProduct: "obj", Target: linuxAMD, Variant: &threeD}, testLinuxAMD, false},
		{"tool.exe", "tool.exe", config.SelectionDescriptor{LogicalProduct: "tool-exe", Target: &config.SelectionTarget{OS: "windows"}, Variant: &empty}, testWindowsAMD, false},
	} {
		t.Run(test.previous, func(t *testing.T) {
			useHost(t, test.host)
			usePackageManagers(t, "rpm", "flatpak")
			descriptor := StoredSelectionDescriptor(&config.Binary{SourceAsset: test.previous, SelectionIntent: &test.stored})
			filter := NewFilter(&FilterOpts{NonInteractive: true, SystemPackage: test.systemPackage, SelectionIntent: descriptor})
			selected, err := filter.FilterAssets("tool", []*Asset{{Name: test.next}})
			if err != nil || selected.Name != test.next {
				t.Fatalf("next release = %#v, %v (descriptor %#v)", selected, err, descriptor)
			}
		})
	}
}
