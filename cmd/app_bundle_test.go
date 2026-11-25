package cmd

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/aaronflorey/bin/pkg/assets"
	"github.com/aaronflorey/bin/pkg/config"
	"github.com/aaronflorey/bin/pkg/providers"
)

// appArchive is a release "Tool.app.tar.gz" whose executable prints version.
func appArchive(t *testing.T, version string) []byte {
	t.Helper()
	var tarball bytes.Buffer
	tw := tar.NewWriter(&tarball)
	script := "#!/bin/sh\necho " + version + "\n"
	for _, header := range []*tar.Header{
		{Name: "Tool.app/", Typeflag: tar.TypeDir, Mode: 0o755},
		{Name: "Tool.app/Contents/MacOS/Tool", Typeflag: tar.TypeReg, Mode: 0o755, Size: int64(len(script))},
	} {
		if err := tw.WriteHeader(header); err != nil {
			t.Fatal(err)
		}
		if header.Typeflag == tar.TypeReg {
			if _, err := tw.Write([]byte(script)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	var compressed bytes.Buffer
	gw := gzip.NewWriter(&compressed)
	if _, err := gw.Write(tarball.Bytes()); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}
	return compressed.Bytes()
}

// useAppBundleRelease serves Tool.app.tar.gz at version from the provider and
// installs bundles into a temporary applications directory, recording the
// fetch options and the bundle copies the installer makes.
func useAppBundleRelease(t *testing.T, version *string) (fetches *[]providers.FetchOpts, copies *[]string) {
	t.Helper()
	requireDMGFixturePlatform(t)
	holdNewProvider(t)
	originalManager := *packageManager
	t.Cleanup(func() { *packageManager = originalManager })
	packageManager.ApplicationsDir = t.TempDir()

	fetches, copies = &[]providers.FetchOpts{}, &[]string{}
	newProvider = func(string, string) (providers.Provider, error) {
		return fetchBinaryTestProvider{id: "github", fetchFn: func(opts *providers.FetchOpts) (*providers.File, error) {
			*fetches = append(*fetches, *opts)
			return &providers.File{
				Data: bytes.NewReader(appArchive(t, *version)), Name: "Tool.app.tar.gz", SourceAsset: "Tool.app.tar.gz",
				Kind: assets.KindAppBundle, Version: *version,
			}, nil
		}}, nil
	}
	packageManager.Exec = helperExecCommand(t, 0, func(name string, args []string) {
		if name == "ditto" && len(args) == 2 {
			*copies = append(*copies, filepath.Base(args[0]))
			if err := os.RemoveAll(args[1]); err != nil {
				t.Fatal(err)
			}
			if err := copyDir(args[0], args[1]); err != nil {
				t.Fatal(err)
			}
		}
	})
	return fetches, copies
}

func TestInstallAppBundleArchiveThenUpdateAndRemove(t *testing.T) {
	setupTestConfig(t)
	version := "1.0.0"
	fetches, copies := useAppBundleRelease(t, &version)
	url := "github.com/acme/tool"
	trackedPath := filepath.Join(packageManager.ApplicationsDir, "Tool.app", "Contents", "MacOS", "Tool")

	root := newInstallCmd()
	if err := root.installTarget(root.cmd, installTarget{url: url}); err != nil {
		t.Fatalf("install error = %v", err)
	}
	installed := config.Get().Bins[trackedPath]
	if installed == nil {
		t.Fatalf("app bundle was not tracked at %s: %+v", trackedPath, config.Get().Bins)
	}
	if installed.InstallMode != config.InstallModeSystemPackage || installed.PackageType != "app" || installed.AppBundle != "Tool.app" || installed.Version != "1.0.0" || installed.SourceAsset != "Tool.app.tar.gz" {
		t.Fatalf("persisted install = %+v, want a system-package app bundle record", installed)
	}
	if len(*fetches) != 1 || len((*fetches)[0].Kinds) != 0 {
		t.Fatalf("install fetched %d times with kinds %v, want one pass over every kind", len(*fetches), (*fetches)[0].Kinds)
	}

	version = "2.0.0"
	update := newInstallCmd()
	if err := update.installTarget(update.cmd, installTarget{url: url}); err != nil {
		t.Fatalf("update error = %v", err)
	}
	if len(*fetches) != 2 || !slices.Equal((*fetches)[1].Kinds, []assets.Kind{assets.KindAppBundle}) || (*fetches)[1].PackageType != "app" {
		t.Fatalf("update fetches = %+v, want a second fetch limited to the stored app bundle kind", *fetches)
	}
	updated := config.Get().Bins[trackedPath]
	if len(config.Get().Bins) != 1 || updated == nil || updated.Version != "2.0.0" || updated.AppBundle != "Tool.app" || updated.PackageType != "app" {
		t.Fatalf("after update: %+v", config.Get().Bins)
	}
	if !slices.Equal(*copies, []string{"Tool.app", "Tool.app"}) {
		t.Fatalf("bundle copies = %v, want the bundle installed and then replaced", *copies)
	}
	if content, err := os.ReadFile(trackedPath); err != nil || !bytes.Contains(content, []byte("2.0.0")) {
		t.Fatalf("installed executable = %q, %v; want the updated release", content, err)
	}

	remove := newRemoveCmd()
	remove.cmd.SetArgs([]string{"--yes", trackedPath})
	if err := remove.cmd.Execute(); err != nil {
		t.Fatalf("remove error = %v", err)
	}
	if _, err := os.Stat(filepath.Join(packageManager.ApplicationsDir, "Tool.app")); !os.IsNotExist(err) {
		t.Fatalf("app bundle still installed after remove: %v", err)
	}
	if len(config.Get().Bins) != 0 {
		t.Fatalf("record not removed: %+v", config.Get().Bins)
	}
}

func TestInstallAppBundleArchiveRejectsArchiveWithoutBundle(t *testing.T) {
	setupTestConfig(t)
	version := "1.0.0"
	useAppBundleRelease(t, &version)
	// A release that serves a plain archive under an app bundle name must fail
	// without touching the applications directory.
	newProvider = func(string, string) (providers.Provider, error) {
		return fetchBinaryTestProvider{id: "github", fetchFn: func(*providers.FetchOpts) (*providers.File, error) {
			return &providers.File{Data: bytes.NewReader([]byte("not an archive")), Name: "Tool.app.tar.gz", Kind: assets.KindAppBundle, Version: "1.0.0"}, nil
		}}, nil
	}

	root := newInstallCmd()
	if err := root.installTarget(root.cmd, installTarget{url: "github.com/acme/tool"}); err == nil {
		t.Fatal("expected the bogus app archive to be rejected")
	}
	if entries, _ := os.ReadDir(packageManager.ApplicationsDir); len(entries) != 0 || len(config.Get().Bins) != 0 {
		t.Fatalf("a rejected archive left %v installed and %+v tracked", entries, config.Get().Bins)
	}
}
