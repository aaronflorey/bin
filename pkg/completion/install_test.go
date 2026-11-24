package completion

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aaronflorey/bin/pkg/config"
	"github.com/aaronflorey/bin/pkg/digest"
	"github.com/caarlos0/log"
)

func TestFilenameFollowsEachShellsConvention(t *testing.T) {
	for shell, want := range map[string]string{"bash": "tool", "zsh": "_tool", "fish": "tool.fish"} {
		got, err := Filename(shell, "tool")
		if err != nil || got != want {
			t.Errorf("Filename(%q, tool) = (%q, %v), want %q", shell, got, err, want)
		}
	}
}

func TestFilenameRejectsUnknownShellAndUnsafeCommand(t *testing.T) {
	if _, err := Filename("powershell", "tool"); err == nil || !strings.Contains(err.Error(), "unsupported shell") {
		t.Fatalf("unknown shell error = %v", err)
	}
	for _, command := range []string{"", "..", "../tool", `a\b`, "con"} {
		if _, err := Filename("bash", command); err == nil {
			t.Errorf("Filename(bash, %q) accepted an unsafe command", command)
		}
	}
	if err := ValidateShell("zsh"); err != nil {
		t.Errorf("ValidateShell(zsh) = %v", err)
	}
}

// installFixture is a managed generator script whose output is its body's printf.
func installFixture(t *testing.T, body string) (string, string) {
	t.Helper()
	requirePOSIXShellFixture(t)
	notElevated(t)
	directory := setupTestConfig(t)
	path := filepath.Join(directory, "tool")
	contents := []byte("#!/bin/sh\n" + body + "\n")
	if err := os.WriteFile(path, contents, 0o755); err != nil {
		t.Fatal(err)
	}
	hash := fmt.Sprintf("%x", sha256.Sum256(contents))
	if err := config.UpsertBinaries(&config.Binary{Path: path, RemoteName: "tool", Hash: hash, InstallMode: config.InstallModeBinary}); err != nil {
		t.Fatal(err)
	}
	return path, hash
}

func installedCompletion(t *testing.T, shell string) string {
	t.Helper()
	destination, err := Destination(os.Getenv("BIN_CONFIG"), shell, "tool")
	if err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(destination)
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

func TestInstallPublishesBundledScriptWithoutRunningTheBinary(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "ran")
	target, _ := installFixture(t, "touch '"+marker+"'")

	_, err := Install(target, "bash", func() ([]byte, error) { return []byte("bundled"), nil }, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := installedCompletion(t, "bash"); got != "bundled" {
		t.Fatalf("completion = %q, want bundled script", got)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("binary ran although a bundled script was published: %v", err)
	}
}

func TestInstallFallsBackToNativeWhenBundledIsMissingOrUnusable(t *testing.T) {
	for name, script := range map[string][]byte{"missing": nil, "not text": {0}} {
		t.Run(name, func(t *testing.T) {
			target, _ := installFixture(t, "printf native")
			var logs bytes.Buffer
			previous := log.Log
			logger := log.New(&logs)
			logger.Level = log.WarnLevel
			log.Log = logger
			t.Cleanup(func() { log.Log = previous })

			if _, err := Install(target, "bash", func() ([]byte, error) { return script, nil }, nil); err != nil {
				t.Fatal(err)
			}
			if got := installedCompletion(t, "bash"); got != "native" {
				t.Fatalf("completion = %q, want native", got)
			}
			if warned := strings.Contains(logs.String(), "Could not publish bundled bash completion"); warned != (name == "not text") {
				t.Fatalf("fallback warning = %v for %s: %q", warned, name, logs.String())
			}
		})
	}
}

func TestInstallBundledSourceFailureDoesNotFallBack(t *testing.T) {
	target, _ := installFixture(t, "printf native")
	fetchErr := errors.New("fetch failed")

	_, err := Install(target, "bash", func() ([]byte, error) { return nil, fetchErr }, nil)
	if !errors.Is(err, fetchErr) {
		t.Fatalf("Install error = %v, want fetch failure", err)
	}
	destination, _ := Destination(os.Getenv("BIN_CONFIG"), "bash", "tool")
	if _, err := os.Lstat(destination); !os.IsNotExist(err) {
		t.Fatalf("completion was written after fetch failure: %v", err)
	}
}

func TestInstallExplicitGeneratorArgsSkipBundledSource(t *testing.T) {
	target, _ := installFixture(t, `printf 'args:%s' "$1"`)
	called := false

	_, err := Install(target, "bash", func() ([]byte, error) { called = true; return []byte("bundled"), nil }, []string{"custom"})
	if err != nil {
		t.Fatal(err)
	}
	if called || installedCompletion(t, "bash") != "args:custom" {
		t.Fatalf("bundled source called = %v, completion = %q", called, installedCompletion(t, "bash"))
	}
}

func TestInstallRefusesChangedBinaryBeforeAskingForBundledScript(t *testing.T) {
	target, _ := installFixture(t, "printf native")
	if err := os.WriteFile(target, []byte("#!/bin/sh\nprintf changed\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	_, err := Install(target, "bash", func() ([]byte, error) {
		t.Fatal("bundled source was asked for although the binary changed")
		return nil, nil
	}, nil)
	if err == nil || !strings.Contains(err.Error(), "has changed") {
		t.Fatalf("Install error = %v, want changed binary", err)
	}
}

func TestInstallRejectsUnusableGeneratorOutput(t *testing.T) {
	for name, body := range map[string]string{"empty": `exit 0`, "not text": `printf '\377'`} {
		t.Run(name, func(t *testing.T) {
			target, _ := installFixture(t, body)
			if _, err := Install(target, "bash", nil, nil); err == nil {
				t.Fatal("Install published unusable generator output")
			}
			destination, _ := Destination(os.Getenv("BIN_CONFIG"), "bash", "tool")
			if _, err := os.Lstat(destination); !os.IsNotExist(err) {
				t.Fatalf("completion was written: %v", err)
			}
		})
	}
}

func TestInstallRejectsNonDirectOrUnmanagedBinary(t *testing.T) {
	directory := setupTestConfig(t)
	path := filepath.Join(directory, "tool")
	if _, err := Install(path, "bash", nil, nil); err == nil || !strings.Contains(err.Error(), "not managed") {
		t.Fatalf("unmanaged binary error = %v", err)
	}
	if err := config.UpsertBinaries(&config.Binary{Path: path, Hash: "hash", InstallMode: config.InstallModeSystemPackage}); err != nil {
		t.Fatal(err)
	}
	if _, err := Install(path, "bash", nil, nil); err == nil || !strings.Contains(err.Error(), "not a direct binary") {
		t.Fatalf("system package error = %v", err)
	}
}

// ownedCompletion publishes a completion for a managed binary and returns the
// binary record (as stored) and the completion path.
func ownedCompletion(t *testing.T) (*config.Binary, string) {
	t.Helper()
	directory := setupTestConfig(t)
	path, hash := setupPublicationBinary(t, directory)
	destination, err := publishFor(t, path, hash, "bash", "tool", []byte("completion"))
	if err != nil {
		t.Fatal(err)
	}
	binary, err := config.GetBinary(path)
	if err != nil {
		t.Fatal(err)
	}
	return binary, destination
}

func captureWarnings(t *testing.T) *bytes.Buffer {
	t.Helper()
	var logs bytes.Buffer
	previous := log.Log
	logger := log.New(&logs)
	logger.Level = log.WarnLevel
	log.Log = logger
	t.Cleanup(func() { log.Log = previous })
	return &logs
}

func TestCleanupRemovesOnlyUnmodifiedOwnedCompletions(t *testing.T) {
	binary, destination := ownedCompletion(t)
	Cleanup(os.Getenv("BIN_CONFIG"), binary, nil)
	if _, err := os.Lstat(destination); !os.IsNotExist(err) {
		t.Fatalf("owned completion remains: %v", err)
	}

	binary, destination = ownedCompletion(t)
	if err := os.WriteFile(destination, []byte("user change"), 0o600); err != nil {
		t.Fatal(err)
	}
	logs := captureWarnings(t)
	Cleanup(os.Getenv("BIN_CONFIG"), binary, nil)
	assertFileContent(t, destination, "user change")
	if !strings.Contains(logs.String(), "was modified") {
		t.Fatalf("modified completion warning = %q", logs.String())
	}
}

func TestCleanupToleratesMissingFile(t *testing.T) {
	binary, destination := ownedCompletion(t)
	if err := os.Remove(destination); err != nil {
		t.Fatal(err)
	}
	logs := captureWarnings(t)
	Cleanup(os.Getenv("BIN_CONFIG"), binary, nil)
	if logs.Len() != 0 {
		t.Fatalf("missing completion warned: %q", logs.String())
	}
}

func TestCleanupWarnsWhenRemovalFails(t *testing.T) {
	binary, destination := ownedCompletion(t)
	original := removeFile
	removeFile = func(string) error { return errors.New("completion cleanup boom") }
	t.Cleanup(func() { removeFile = original })
	logs := captureWarnings(t)

	Cleanup(os.Getenv("BIN_CONFIG"), binary, nil)
	if _, err := os.Lstat(destination); err != nil {
		t.Fatalf("failed cleanup removed the file: %v", err)
	}
	if !strings.Contains(logs.String(), destination) || !strings.Contains(logs.String(), "completion cleanup boom") {
		t.Fatalf("cleanup failure warning = %q", logs.String())
	}
}

func TestCleanupPreservesNoncanonicalOwnershipPath(t *testing.T) {
	binary, _ := ownedCompletion(t)
	outside := filepath.Join(t.TempDir(), "outside-completion")
	if err := os.WriteFile(outside, []byte("completion"), 0o600); err != nil {
		t.Fatal(err)
	}
	binary.CompletionOwnership["bash"] = &config.CompletionOwnershipRecord{Path: outside, SHA256: digest.Bytes([]byte("completion"))}
	logs := captureWarnings(t)

	Cleanup(os.Getenv("BIN_CONFIG"), binary, nil)
	assertFileContent(t, outside, "completion")
	if !strings.Contains(logs.String(), "canonical managed destination") {
		t.Fatalf("noncanonical ownership warning = %q", logs.String())
	}
}

func TestCleanupIgnoresSystemPackages(t *testing.T) {
	binary, destination := ownedCompletion(t)
	binary.InstallMode = config.InstallModeSystemPackage
	Cleanup(os.Getenv("BIN_CONFIG"), binary, nil)
	assertFileContent(t, destination, "completion")
}
