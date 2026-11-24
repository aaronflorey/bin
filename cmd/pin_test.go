package cmd

import (
	"path/filepath"
	"testing"

	"github.com/aaronflorey/bin/pkg/config"
)

func seedPinTargets(t *testing.T) (string, string) {
	t.Helper()
	dir := setupTestConfig(t)
	first, second := filepath.Join(dir, "first"), filepath.Join(dir, "second")
	for _, binary := range []*config.Binary{
		{Path: first, RemoteName: "first-remote", Version: "1.0.0"},
		{Path: second, RemoteName: "second", Version: "2.0.0", Pinned: true},
	} {
		if err := config.UpsertBinaries(binary); err != nil {
			t.Fatal(err)
		}
	}
	return first, second
}

func TestPinAcceptsRemoteNameAndPath(t *testing.T) {
	first, second := seedPinTargets(t)

	cmd := newPinCmd().cmd
	cmd.SetArgs([]string{"first-remote", first})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("pin: %v", err)
	}
	if !config.Get().Bins[first].Pinned {
		t.Fatal("pin by remote_name did not pin the entry")
	}
	if config.Get().Bins[second].Version != "2.0.0" {
		t.Fatal("pin changed an unrelated entry")
	}
}

func TestUnpinClearsPinnedFlag(t *testing.T) {
	_, second := seedPinTargets(t)

	cmd := newUnpinCmd().cmd
	cmd.SetArgs([]string{second})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("unpin: %v", err)
	}
	if config.Get().Bins[second].Pinned {
		t.Fatal("unpin left the entry pinned")
	}
}

func TestPinChangesNothingWhenAnyTargetIsUnknown(t *testing.T) {
	first, _ := seedPinTargets(t)
	t.Setenv("PATH", t.TempDir())

	cmd := newPinCmd().cmd
	cmd.SetArgs([]string{first, "not-a-managed-binary"})
	if err := cmd.Execute(); err == nil {
		t.Fatal("expected an error for the unknown target")
	}
	if config.Get().Bins[first].Pinned {
		t.Fatal("a failed pin still pinned the valid target")
	}
}
