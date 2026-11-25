package systempackage

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// fakeExec runs the test binary as a stand-in child that exits with exitCode,
// calling capture first with the requested command.
func fakeExec(exitCode int, capture func(string, []string)) func(string, ...string) *exec.Cmd {
	return func(name string, args ...string) *exec.Cmd {
		if capture != nil {
			capture(name, append([]string(nil), args...))
		}
		cmd := exec.Command(os.Args[0], "-test.run=TestHelperProcess", "--", name)
		cmd.Args = append(cmd.Args, args...)
		cmd.Env = append(os.Environ(), "GO_WANT_HELPER_PROCESS=1", fmt.Sprintf("HELPER_EXIT_CODE=%d", exitCode))
		return cmd
	}
}

func TestHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_HELPER_PROCESS") != "1" {
		return
	}
	// A test that wants to see what the child received names a file to hold the
	// standard input followed by the PAGER variable.
	if record := os.Getenv("HELPER_RECORD_FILE"); record != "" {
		stdin, _ := io.ReadAll(os.Stdin)
		_ = os.WriteFile(record, append(stdin, []byte("PAGER="+os.Getenv("PAGER"))...), 0o600)
	}
	code, err := strconv.Atoi(os.Getenv("HELPER_EXIT_CODE"))
	if err != nil {
		os.Exit(2)
	}
	os.Exit(code)
}

func acceptAnyExecutable(string, string) error { return nil }

func newTestManager(t *testing.T) *Manager {
	t.Helper()
	m := NewManager(acceptAnyExecutable)
	m.ApplicationsDir = t.TempDir()
	return m
}

func TestResolveAppBundleExecutablePrefersBundleName(t *testing.T) {
	requireDMGFixturePlatform(t)
	appPath := filepath.Join(t.TempDir(), "Paseo.app")
	execDir := filepath.Join(appPath, "Contents", "MacOS")
	if err := os.MkdirAll(execDir, 0o755); err != nil {
		t.Fatalf("mkdir exec dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(execDir, "helper"), []byte("helper"), 0o755); err != nil {
		t.Fatalf("write helper: %v", err)
	}
	mainExec := filepath.Join(execDir, "Paseo")
	if err := os.WriteFile(mainExec, []byte("main"), 0o755); err != nil {
		t.Fatalf("write main executable: %v", err)
	}

	resolved, err := resolveAppBundleExecutable(appPath)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resolved != mainExec {
		t.Fatalf("unexpected executable path: got %s want %s", resolved, mainExec)
	}
}

func requireDMGFixturePlatform(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("DMG app bundle fixtures require Unix executable semantics")
	}
}

func TestResolveBundle(t *testing.T) {
	tests := []struct {
		name              string
		bundles           []string
		requestedIdentity string
		storedIdentity    string
		legacyName        string
		wantBundle        string
		wantError         string
	}{
		{
			name:              "requested identity takes precedence",
			bundles:           []string{"Fastpotify.app", "Spotify.app"},
			requestedIdentity: "spotify",
			storedIdentity:    "Fastpotify.app",
			legacyName:        "Fastpotify",
			wantBundle:        "Spotify.app",
		},
		{
			name:           "stored identity takes precedence over legacy name",
			bundles:        []string{"Fastpotify.app", "Spotify.app"},
			storedIdentity: "Spotify.app",
			legacyName:     "Fastpotify",
			wantBundle:     "Spotify.app",
		},
		{
			name:       "legacy name selects matching bundle",
			bundles:    []string{"Fastpotify.app", "Spotify.app"},
			legacyName: "Fastpotify",
			wantBundle: "Fastpotify.app",
		},
		{
			name:       "unique fallback without identity",
			bundles:    []string{"Fastpotify.app"},
			wantBundle: "Fastpotify.app",
		},
		{
			name:              "identity suffix and case are normalized",
			bundles:           []string{"Fastpotify.APP"},
			requestedIdentity: "  fAsTpOtIfY.aPp ",
			wantBundle:        "Fastpotify.APP",
		},
		{
			name:              "missing named identity does not fall back",
			bundles:           []string{"Fastpotify.app"},
			requestedIdentity: "Spotify.app",
			wantError:         "did not contain requested app bundle",
		},
		{
			name:           "missing stored identity does not fall back to legacy name",
			bundles:        []string{"Fastpotify.app"},
			storedIdentity: "Spotify.app",
			legacyName:     "Fastpotify",
			wantError:      "did not contain stored app bundle",
		},
		{
			name:      "multiple candidates without identity are ambiguous",
			bundles:   []string{"Fastpotify.app", "Spotify.app"},
			wantError: "multiple eligible app bundles",
		},
		{
			name:       "embedded helper apps are not candidates",
			bundles:    []string{"Fastpotify.app", "Fastpotify.app/Contents/Library/LoginItems/Helper.app"},
			wantBundle: "Fastpotify.app",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			for _, bundle := range tt.bundles {
				if err := os.MkdirAll(filepath.Join(root, bundle), 0o755); err != nil {
					t.Fatalf("mkdir bundle %s: %v", bundle, err)
				}
			}

			got, err := resolveBundle(root, AppIdentity{Requested: tt.requestedIdentity, Stored: tt.storedIdentity, Legacy: tt.legacyName})
			if tt.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantError) {
					t.Fatalf("resolveBundle() error = %v, want containing %q", err, tt.wantError)
				}
				return
			}
			if err != nil {
				t.Fatalf("resolveBundle() error = %v", err)
			}
			want := filepath.Join(root, tt.wantBundle)
			if got != want {
				t.Fatalf("resolveBundle() = %q, want %q", got, want)
			}
		})
	}
}

func TestResolveBundlePreservesCallerRootPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink path spelling regression is Unix-specific")
	}
	canonicalRoot := t.TempDir()
	executableDir := filepath.Join(canonicalRoot, "Fastpotify.app", "Contents", "MacOS")
	if err := os.MkdirAll(executableDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(executableDir, "Fastpotify"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	aliasRoot := filepath.Join(t.TempDir(), "mount-alias")
	if err := os.Symlink(canonicalRoot, aliasRoot); err != nil {
		t.Fatal(err)
	}

	got, err := resolveBundle(aliasRoot, AppIdentity{})
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(aliasRoot, "Fastpotify.app"); got != want {
		t.Fatalf("resolveBundle() = %q, want caller-rooted path %q", got, want)
	}
	executable, err := newTestManager(t).resolveSourceExecutable(aliasRoot, got)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(aliasRoot, "Fastpotify.app", "Contents", "MacOS", "Fastpotify"); executable != want {
		t.Fatalf("resolveSourceExecutable() = %q, want caller-rooted path %q", executable, want)
	}
}

func TestRejectCollidingIdentitiesCaseCollisions(t *testing.T) {
	candidates := []bundleCandidate{
		{name: "Fastpotify.app", identity: "fastpotify"},
		{name: "fastpotify.APP", identity: "fastpotify"},
	}
	if err := rejectCollidingIdentities(candidates); err == nil || !strings.Contains(err.Error(), "colliding app bundle identities") {
		t.Fatalf("rejectCollidingIdentities() error = %v, want collision", err)
	}
}

func TestResolveBundleIgnoresSymlinkedBundleOutsideMount(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "Fastpotify.app")
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatalf("mkdir outside bundle: %v", err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "Fastpotify.app")); err != nil {
		t.Fatalf("symlink outside bundle: %v", err)
	}

	_, err := resolveBundle(root, AppIdentity{})
	if err == nil || !strings.Contains(err.Error(), "did not contain an eligible top-level app bundle") {
		t.Fatalf("resolveBundle() error = %v, want rejected outside symlink", err)
	}
}

func TestOfferToSignUnsignedAppWithConsent(t *testing.T) {
	m := newTestManager(t)
	m.Interactive = func() bool { return true }
	m.ConfirmSign = func(string) error { return nil }
	var signed bool
	m.Exec = func(name string, args ...string) *exec.Cmd {
		exitCode := 0
		if len(args) > 0 && args[0] == "--verify" {
			exitCode = 1
		} else if name == "codesign" {
			signed = true
		}
		return fakeExec(exitCode, nil)(name, args...)
	}

	if err := m.offerToSign("/Applications/Test.app", false); err != nil {
		t.Fatal(err)
	}
	if !signed {
		t.Fatal("expected unsigned app to be signed")
	}
}

func TestUninstallRemovesDMGAppBundle(t *testing.T) {
	m := newTestManager(t)
	bundlePath := filepath.Join(m.ApplicationsDir, "Paseo.app")
	if err := os.MkdirAll(bundlePath, 0o755); err != nil {
		t.Fatalf("mkdir bundle: %v", err)
	}

	err := m.Uninstall(Installed{
		Path:      filepath.Join(bundlePath, "Contents", "MacOS", "Paseo"),
		Type:      TypeDMG,
		AppBundle: "Paseo.app",
	})
	if err != nil {
		t.Fatalf("unexpected uninstall error: %v", err)
	}
	if _, err := os.Stat(bundlePath); !os.IsNotExist(err) {
		t.Fatalf("expected app bundle to be removed, stat err=%v", err)
	}
}

func TestUninstallDoesNotRemoveMismatchedDMGBundle(t *testing.T) {
	m := newTestManager(t)
	fastpotify := filepath.Join(m.ApplicationsDir, "Fastpotify.app")
	spotifast := filepath.Join(m.ApplicationsDir, "Spotifast.app")
	for _, bundle := range []string{fastpotify, spotifast} {
		if err := os.MkdirAll(bundle, 0o755); err != nil {
			t.Fatalf("mkdir bundle: %v", err)
		}
	}

	err := m.Uninstall(Installed{
		Path:      filepath.Join(fastpotify, "Contents", "MacOS", "Fastpotify-bin"),
		Type:      TypeDMG,
		AppBundle: "Spotifast.app",
	})
	if err == nil || !strings.Contains(err.Error(), "does not belong") {
		t.Fatalf("Uninstall() error = %v, want path/bundle mismatch", err)
	}
	for _, bundle := range []string{fastpotify, spotifast} {
		if _, err := os.Stat(bundle); err != nil {
			t.Fatalf("unexpected bundle removal for %s: %v", bundle, err)
		}
	}
}

func TestUninstallRejectsMalformedDMGBundleMetadata(t *testing.T) {
	tests := []struct {
		name       string
		bundleName string
		outside    bool
	}{
		{name: "parent component", bundleName: "..", outside: true},
		{name: "separator", bundleName: "../outside.app", outside: true},
		{name: "backslash separator", bundleName: `..\outside.app`, outside: true},
		{name: "absolute", bundleName: "/outside.app", outside: true},
		{name: "invalid suffix", bundleName: "outside", outside: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			m := NewManager(acceptAnyExecutable)
			m.ApplicationsDir = filepath.Join(root, "Applications")

			protectedPath := filepath.Join(m.ApplicationsDir, "outside")
			if tt.outside {
				protectedPath = filepath.Join(root, "outside.app")
			}
			if err := os.MkdirAll(filepath.Join(protectedPath, "Contents", "MacOS"), 0o755); err != nil {
				t.Fatalf("create protected bundle: %v", err)
			}

			err := m.Uninstall(Installed{
				Path:      filepath.Join(protectedPath, "Contents", "MacOS", "tool"),
				Type:      TypeDMG,
				AppBundle: tt.bundleName,
			})
			if err == nil || !strings.Contains(err.Error(), "invalid app bundle metadata") {
				t.Fatalf("Uninstall() error = %v, want invalid metadata", err)
			}
			if _, err := os.Stat(protectedPath); err != nil {
				t.Fatalf("malformed metadata removed protected path %s: %v", protectedPath, err)
			}
		})
	}
}

func TestInstallDMGRejectsInvalidSourceBeforeCopyOrSigning(t *testing.T) {
	requireDMGFixturePlatform(t)
	m := newTestManager(t)
	m.ValidateExecutable = func(string, string) error { return errors.New("not runnable") }

	existingBundle := filepath.Join(m.ApplicationsDir, "Fastpotify.app")
	if err := os.MkdirAll(existingBundle, 0o755); err != nil {
		t.Fatalf("create existing bundle: %v", err)
	}
	sentinel := filepath.Join(existingBundle, "sentinel")
	if err := os.WriteFile(sentinel, []byte("keep"), 0o644); err != nil {
		t.Fatalf("write sentinel: %v", err)
	}

	var commands []string
	m.Exec = fakeExec(0, func(name string, args []string) {
		commands = append(commands, name)
		if name != "hdiutil" || len(args) < 6 || args[0] != "attach" {
			return
		}
		execDir := filepath.Join(args[4], "Fastpotify.app", "Contents", "MacOS")
		if err := os.MkdirAll(execDir, 0o755); err != nil {
			t.Fatalf("create source bundle: %v", err)
		}
		if err := os.WriteFile(filepath.Join(execDir, "Fastpotify"), []byte("not runnable"), 0o755); err != nil {
			t.Fatalf("create invalid source executable: %v", err)
		}
	})

	_, err := m.InstallDMG("fixture.dmg", AppIdentity{Requested: "Fastpotify"}, true)
	if err == nil || !strings.Contains(err.Error(), "invalid executable") {
		t.Fatalf("InstallDMG() error = %v, want invalid source executable error", err)
	}
	if strings.Contains(strings.Join(commands, ","), "ditto") || strings.Contains(strings.Join(commands, ","), "codesign") {
		t.Fatalf("invalid source invoked copy or signing commands: %v", commands)
	}
	if _, err := os.Stat(sentinel); err != nil {
		t.Fatalf("existing target was changed: %v", err)
	}
}

func TestInstallDMGAcceptsEmbeddedLicenseNonInteractively(t *testing.T) {
	requireDMGFixturePlatform(t)
	m := newTestManager(t)
	record := filepath.Join(t.TempDir(), "attach-input")
	var attachArgs []string
	m.Exec = func(name string, args ...string) *exec.Cmd {
		cmd := fakeExec(0, nil)(name, args...)
		if name == "hdiutil" && args[0] == "attach" {
			attachArgs = args
			cmd.Env = append(cmd.Env, "HELPER_RECORD_FILE="+record)
		}
		return cmd
	}

	// The fake mount is empty, so the install stops after the attach.
	_, err := m.InstallDMG("fixture.dmg", AppIdentity{}, true)
	if err == nil || !strings.Contains(err.Error(), "did not contain an eligible top-level app bundle") {
		t.Fatalf("InstallDMG() error = %v, want the empty image to be rejected after mounting", err)
	}
	for _, flag := range []string{"-nobrowse", "-readonly", "-mountpoint"} {
		if !slices.Contains(attachArgs, flag) {
			t.Errorf("hdiutil attach args %v lack %s", attachArgs, flag)
		}
	}
	received, err := os.ReadFile(record)
	if err != nil {
		t.Fatalf("hdiutil attach did not run: %v", err)
	}
	if want := "Y\nPAGER=cat"; string(received) != want {
		t.Errorf("hdiutil attach received stdin and PAGER %q, want %q: the license must be accepted on stdin without waiting on a pager", received, want)
	}
}

func TestInstallAppBundleCopiesExtractedBundle(t *testing.T) {
	requireDMGFixturePlatform(t)
	m := newTestManager(t)
	extracted := t.TempDir()
	execDir := filepath.Join(extracted, "Tool.app", "Contents", "MacOS")
	if err := os.MkdirAll(execDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(execDir, "Tool"), []byte("bin"), 0o755); err != nil {
		t.Fatal(err)
	}

	var commands []string
	m.Exec = fakeExec(0, func(name string, args []string) {
		commands = append(commands, name)
		if name == "ditto" {
			if err := os.MkdirAll(args[1], 0o755); err != nil {
				t.Fatal(err)
			}
		}
	})

	app, err := m.InstallAppBundle(extracted, AppIdentity{}, true)
	if err != nil {
		t.Fatal(err)
	}
	wantExecutable := filepath.Join(m.ApplicationsDir, "Tool.app", "Contents", "MacOS", "Tool")
	if app.BundleName != "Tool.app" || app.ExecutablePath != wantExecutable || app.Name() != "Tool" {
		t.Fatalf("InstallAppBundle() = %+v, want Tool.app at %s", app, wantExecutable)
	}
	if slices.Contains(commands, "hdiutil") {
		t.Fatalf("an extracted bundle must not be mounted: %v", commands)
	}
	if !slices.Contains(commands, "ditto") {
		t.Fatalf("the bundle was not copied: %v", commands)
	}
}

func TestUninstallRemovesAppArchiveBundle(t *testing.T) {
	m := newTestManager(t)
	bundlePath := filepath.Join(m.ApplicationsDir, "Tool.app")
	if err := os.MkdirAll(bundlePath, 0o755); err != nil {
		t.Fatal(err)
	}
	err := m.Uninstall(Installed{Path: filepath.Join(bundlePath, "Contents", "MacOS", "Tool"), Type: TypeApp, AppBundle: "Tool.app"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(bundlePath); !os.IsNotExist(err) {
		t.Fatalf("app bundle still present: %v", err)
	}
}
