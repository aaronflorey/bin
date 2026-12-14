package assets

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aaronflorey/bin/pkg/config"
)

func TestResolveArchiveMemberDeterministicIdentityOrder(t *testing.T) {
	useHost(t, testLinuxAMD)

	for _, names := range [][]string{
		{"helpers/tool", "tool", "tool-v2/bin/tool", "tool-v2/tool"},
		{"tool-v2/tool", "tool-v2/bin/tool", "tool", "helpers/tool"},
	} {
		inventory := resolverInventory(t, names...)
		entry, err := resolveArchiveMember(inventory, archiveMemberResolutionRequest{
			packagePath: "tool-v1/bin/tool",
			logicalName: "tool",
		})
		if err != nil {
			t.Fatal(err)
		}
		if entry.identity != "tool" {
			t.Fatalf("resolved %q, want exact logical identity tool", entry.identity)
		}

		entry, err = resolveArchiveMember(inventory, archiveMemberResolutionRequest{
			packagePath: "tool-v1/bin/tool",
			logicalName: "missing",
		})
		if err != nil {
			t.Fatal(err)
		}
		if entry.identity != "tool-v2/bin/tool" {
			t.Fatalf("resolved %q, want narrowly normalized wrapper identity", entry.identity)
		}

		entry, err = resolveArchiveMember(resolverInventory(t, "helpers-2/tool", "tool-v2/bin/tool"), archiveMemberResolutionRequest{
			packagePath: "tool-v1/bin/tool",
			logicalName: "missing",
		})
		if err != nil || entry.identity != "tool-v2/bin/tool" {
			t.Fatalf("resolve with helper wrapper = %v, %v; want tool-v2/bin/tool", entry, err)
		}
	}
}

func TestArchiveMemberUsesSelectedProductWhenRepositoryAliasDoesNotMatch(t *testing.T) {
	useHost(t, testDarwinARM)
	filter := NewFilter(&FilterOpts{})
	filter.repoName = "nushell"
	filter.selectionIntent = &config.SelectionDescriptor{LogicalProduct: "nu"}
	entry, err := filter.resolveReleaseArchiveMember(resolverInventory(t, "nu", "nu_plugin_show"))
	if err != nil || entry.identity != "nu" {
		t.Fatalf("resolveReleaseArchiveMember() = %+v, %v; want exact nu product member", entry, err)
	}
}

func TestArchiveMemberSelectedProductFallbackPreservesConflictingBasenames(t *testing.T) {
	useHost(t, testDarwinARM)
	filter := NewFilter(&FilterOpts{})
	filter.repoName = "nushell"
	filter.selectionIntent = &config.SelectionDescriptor{LogicalProduct: "nu"}
	_, err := filter.resolveReleaseArchiveMember(resolverInventory(t, "bin/nu", "plugins/nu", "nu_plugin_show"))
	if !errors.Is(err, ErrAmbiguousArchiveMember) {
		t.Fatalf("resolveReleaseArchiveMember() error = %v, want ambiguity", err)
	}
}

func TestArchiveMemberRepositoryBasenameMatchPrecedesSelectedProduct(t *testing.T) {
	useHost(t, testDarwinARM)
	filter := NewFilter(&FilterOpts{})
	filter.repoName = "nushell"
	filter.selectionIntent = &config.SelectionDescriptor{LogicalProduct: "nu"}
	entry, err := filter.resolveReleaseArchiveMember(resolverInventory(t, "dist/nushell", "dist/nu/nu"))
	if err != nil || entry.identity != "dist/nushell" {
		t.Fatalf("resolveReleaseArchiveMember() = %+v, %v; want repository basename", entry, err)
	}
}

func TestArchiveMemberDuplicateRepositoryBasenamesRemainAmbiguous(t *testing.T) {
	useHost(t, testDarwinARM)
	filter := NewFilter(&FilterOpts{})
	filter.repoName = "nushell"
	filter.selectionIntent = &config.SelectionDescriptor{LogicalProduct: "nu"}
	_, err := filter.resolveReleaseArchiveMember(resolverInventory(t, "dist-a/nushell", "dist-b/nushell", "dist/nu/nu"))
	if !errors.Is(err, ErrAmbiguousArchiveMember) {
		t.Fatalf("resolveReleaseArchiveMember() error = %v, want repository basename ambiguity", err)
	}
}

func TestArchiveMemberProductFallbackDoesNotOverrideExplicitAsset(t *testing.T) {
	useHost(t, testDarwinARM)
	filter := NewFilter(&FilterOpts{AutoSelect: "nu.tar.gz"})
	filter.repoName = "nushell"
	filter.selectionIntent = &config.SelectionDescriptor{LogicalProduct: "nu"}
	_, err := filter.resolveReleaseArchiveMember(resolverInventory(t, "nu", "nu_plugin_show"))
	if !errors.Is(err, ErrAmbiguousArchiveMember) {
		t.Fatalf("resolveReleaseArchiveMember() error = %v, want ambiguity with explicit asset", err)
	}
}

func TestResolveArchiveMemberBasenameAndDepthSafety(t *testing.T) {
	useHost(t, testLinuxAMD)

	t.Run("unique basename fallback", func(t *testing.T) {
		entry, err := resolveArchiveMember(resolverInventory(t, "bin/tool", "helpers/install"), archiveMemberResolutionRequest{logicalName: "tool"})
		if err != nil || entry.identity != "bin/tool" {
			t.Fatalf("resolve = %v, %v; want bin/tool", entry, err)
		}
	})

	t.Run("duplicate basename is ambiguous", func(t *testing.T) {
		_, err := resolveArchiveMember(resolverInventory(t, "helpers/tool", "bin/tool"), archiveMemberResolutionRequest{logicalName: "tool"})
		assertArchiveResolutionReason(t, err, ErrAmbiguousArchiveMember, ArchiveMemberAmbiguous)
		var resolutionErr *ArchiveMemberResolutionError
		if !errors.As(err, &resolutionErr) || strings.Join(resolutionErr.Candidates, ",") != "bin/tool,helpers/tool" {
			t.Fatalf("candidates = %#v, want sorted archive members", resolutionErr)
		}
	})

	t.Run("depth cannot displace stored identity", func(t *testing.T) {
		entry, err := resolveArchiveMember(resolverInventory(t, "tool", "deep/helpers/tool"), archiveMemberResolutionRequest{packagePath: "deep/helpers/tool", logicalName: "tool"})
		if err != nil || entry.identity != "deep/helpers/tool" {
			t.Fatalf("resolve = %v, %v; want stored deep identity", entry, err)
		}
	})

	t.Run("nested archive scope remains identity-bearing", func(t *testing.T) {
		_, err := resolveArchiveMember(resolverInventory(t, "release-v2.zip!/tool", "other-v2.zip!/tool"), archiveMemberResolutionRequest{logicalName: "tool"})
		assertArchiveResolutionReason(t, err, ErrAmbiguousArchiveMember, ArchiveMemberAmbiguous)
	})
}

func TestResolveArchiveMemberExplicitSelectionValidation(t *testing.T) {
	useHost(t, testLinuxAMD)

	inventory := resolverInventory(t, "tool", "tool-windows", "not-runnable")
	inventory.entries[0].class = artifactEntryCompletion
	inventory.entries[1].targetCompatible = false
	inventory.entries[2].runnable = false

	entry, err := resolveArchiveMember(resolverInventory(t, "bin/tool"), archiveMemberResolutionRequest{explicit: `bin\tool`})
	if err != nil || entry.identity != "bin/tool" {
		t.Fatalf("explicit normalized selection = %v, %v", entry, err)
	}

	_, err = resolveArchiveMember(inventory, archiveMemberResolutionRequest{explicit: "../tool"})
	assertArchiveResolutionReason(t, err, ErrInvalidArchiveMemberSelection, ArchiveMemberInvalidSelection)

	_, err = resolveArchiveMember(inventory, archiveMemberResolutionRequest{explicit: "missing"})
	assertArchiveResolutionReason(t, err, ErrInvalidArchiveMemberSelection, ArchiveMemberInvalidSelection)

	_, err = resolveArchiveMember(inventory, archiveMemberResolutionRequest{explicit: "tool"})
	assertArchiveResolutionReason(t, err, nil, ArchiveMemberIncompatibleSelection)

	_, err = resolveArchiveMember(inventory, archiveMemberResolutionRequest{explicit: "tool-windows"})
	assertArchiveResolutionReason(t, err, nil, ArchiveMemberIncompatibleSelection)

	_, err = resolveArchiveMember(inventory, archiveMemberResolutionRequest{explicit: "not-runnable"})
	assertArchiveResolutionReason(t, err, nil, ArchiveMemberIncompatibleSelection)

	_, err = resolveArchiveMember(inventory, archiveMemberResolutionRequest{explicitSelection: true})
	assertArchiveResolutionReason(t, err, ErrInvalidArchiveMemberSelection, ArchiveMemberInvalidSelection)
}

func TestResolveArchiveMemberNoEligible(t *testing.T) {
	useHost(t, testLinuxAMD)

	inventory := resolverInventory(t, "tool")
	inventory.entries[0].class = artifactEntryIgnored
	_, err := resolveArchiveMember(inventory, archiveMemberResolutionRequest{logicalName: "tool"})
	assertArchiveResolutionReason(t, err, ErrNoEligibleArchiveMember, ArchiveMemberNoEligible)
}

func TestResolveArchiveMemberUsesRecordedEligibility(t *testing.T) {
	useHost(t, testLinuxAMD)

	inventory := resolverInventory(t, "tool")
	if err := os.Remove(inventory.entries[0].stagedPath); err != nil {
		t.Fatal(err)
	}
	entry, err := resolveArchiveMember(inventory, archiveMemberResolutionRequest{logicalName: "tool"})
	if err != nil || entry.identity != "tool" {
		t.Fatalf("resolve after staged file removal = %v, %v", entry, err)
	}
}

func TestNormalizeArchiveMemberVersionWrapperRealWorldLayouts(t *testing.T) {
	for _, test := range []struct {
		identity string
		want     string
	}{
		{"tool-v1/bin/tool", "bin/tool"},
		{"gum_2.0.1_Darwin_arm64/gum", "gum"},
		{"gum_2.0.2_Darwin_arm64/gum", "gum"},
		{"jsonschema-16.10.0-darwin-arm64/bin/jsonschema", "bin/jsonschema"},
		{"jsonschema-16.12.0-linux-x86_64/bin/jsonschema", "bin/jsonschema"},
		{"llmfit-v1.1.15-aarch64-apple-darwin/llmfit", "llmfit"},
		{"mago-1.49.0-aarch64-apple-darwin/mago", "mago"},
		{"mise-v2026.9.16-macos-arm64/bin/mise", "bin/mise"},
		{"druk/1.31.0/bin/druk", "bin/druk"},
		{"druk/1.36.0/bin/druk", "bin/druk"},
		{"tool-v2-helper/bin/tool", "tool-v2-helper/bin/tool"},
		{"tool-v2-debug/bin/tool", "tool-v2-debug/bin/tool"},
		{"tool-v2-enterprise/bin/tool", "tool-v2-enterprise/bin/tool"},
		{"tool-v2-linux-helper/bin/tool", "tool-v2-linux-helper/bin/tool"},
		{"tool-v/bin/tool", "tool-v/bin/tool"},
		{"tool-v2./bin/tool", "tool-v2./bin/tool"},
		{"other-v2-linux/bin/tool", "other-v2-linux/bin/tool"},
		{"other/1.0.0/bin/tool", "other/1.0.0/bin/tool"},
		{"tool/debug/bin/tool", "tool/debug/bin/tool"},
		{"mise/bin/mise", "mise/bin/mise"},
		{"initial/tool", "initial/tool"},
		{"tool-helper/bin/tool", "tool-helper/bin/tool"},
		{"release-v2.zip!/bin/tool", "release-v2.zip!/bin/tool"},
	} {
		if got := normalizeArchiveMemberVersionWrapper(test.identity); got != test.want {
			t.Errorf("normalizeArchiveMemberVersionWrapper(%q) = %q, want %q", test.identity, got, test.want)
		}
	}
}

func TestNormalizeArtifactMemberIdentityDropsArchiveRoot(t *testing.T) {
	identity, err := normalizeArtifactMemberIdentity("./goose")
	if err != nil || identity != "goose" {
		t.Fatalf("normalizeArtifactMemberIdentity(%q) = %q, %v", "./goose", identity, err)
	}
	for _, root := range []string{"./", ".\\"} {
		if _, err := normalizeArtifactMemberIdentity(root); !errors.Is(err, errArchiveRootMember) {
			t.Fatalf("normalizeArtifactMemberIdentity(%q) error = %v, want errArchiveRootMember", root, err)
		}
	}
	if _, err := normalizeArtifactMemberIdentity("../tool"); err == nil || errors.Is(err, errArchiveRootMember) {
		t.Fatalf("parent traversal error = %v, want invalid archive member", err)
	}
}

func resolverInventory(t *testing.T, names ...string) *artifactInventory {
	t.Helper()
	inventory := newArtifactInventory()
	for _, name := range names {
		if _, err := inventory.add("", name, artifactEntryExecutable, false); err != nil {
			t.Fatal(err)
		}
		stagedPath := filepath.Join(t.TempDir(), filepath.Base(name))
		if err := os.WriteFile(stagedPath, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		inventory.entries[len(inventory.entries)-1].stagedPath = stagedPath
		inventory.entries[len(inventory.entries)-1].targetCompatible = true
		inventory.entries[len(inventory.entries)-1].runnable = true
		inventory.entries[len(inventory.entries)-1].archiveMember = true
	}
	return inventory
}

func assertArchiveResolutionReason(t *testing.T, err, want error, reason ArchiveMemberResolutionReason) {
	t.Helper()
	// A nil want is a reason that has no sentinel.
	if want != nil && !errors.Is(err, want) {
		t.Fatalf("error = %v, want %v", err, want)
	}
	var resolutionErr *ArchiveMemberResolutionError
	if !errors.As(err, &resolutionErr) || resolutionErr.Reason != reason {
		t.Fatalf("resolution error = %#v, want reason %q", resolutionErr, reason)
	}
}
