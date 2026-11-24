package assets

import "testing"

func TestArchiveAssetFormatsIgnoreCase(t *testing.T) {
	for _, name := range []string{"Tool.TAR.GZ", "tool.Zip", "TOOL.tgz"} {
		if !isArchiveAsset(name) || !isMemberArchiveAsset(name) {
			t.Errorf("%q is not recognised as an archive with selectable members", name)
		}
	}
	if isArchiveAsset("Tool") || isMemberArchiveAsset("Tool.GZ") {
		t.Error("a standalone or single-file compressed asset has no members")
	}
}
