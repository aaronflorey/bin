package completion

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/aaronflorey/bin/pkg/config"
)

func TestRunGeneratorRefusesWhileElevated(t *testing.T) {
	requirePOSIXShellFixture(t)
	marker := filepath.Join(t.TempDir(), "ran")
	original := elevated
	elevated = func() bool { return true }
	t.Cleanup(func() { elevated = original })

	_, err := runGenerator(completionTestScript(t, "touch '"+marker+"'"), nil)
	if err == nil || !strings.Contains(err.Error(), "elevated") {
		t.Fatalf("runGenerator error = %v, want elevated refusal", err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("generator ran while elevated: %v", err)
	}
}

func TestRunGeneratorBoundsStderr(t *testing.T) {
	requirePOSIXShellFixture(t)
	notElevated(t)

	_, err := runGenerator(completionTestScript(t, `head -c 70000 /dev/zero >&2; printf ok`), nil)
	if err == nil || !strings.Contains(err.Error(), "stderr") {
		t.Fatalf("runGenerator error = %v, want stderr limit", err)
	}
}

func TestRunGeneratorAcceptsOutputAtLimit(t *testing.T) {
	requirePOSIXShellFixture(t)
	notElevated(t)

	output, err := runGenerator(completionTestScript(t, `head -c 1048576 /dev/zero | tr '\0' a`), nil)
	if err != nil || len(output) != MaxBytes {
		t.Fatalf("output length = %d, err = %v, want %d", len(output), err, MaxBytes)
	}
}

func TestValidateText(t *testing.T) {
	for name, content := range map[string][]byte{
		"empty":     nil,
		"too large": []byte(strings.Repeat("a", MaxBytes+1)),
		"NUL byte":  []byte("complete\x00"),
		"not UTF-8": {0xff, 0xfe},
	} {
		if err := ValidateText(content); err == nil {
			t.Errorf("%s: ValidateText accepted unusable content", name)
		}
	}
	for name, content := range map[string][]byte{
		"at limit": []byte(strings.Repeat("a", MaxBytes)),
		"unicode":  []byte("complete -c tool # ü"),
	} {
		if err := ValidateText(content); err != nil {
			t.Errorf("%s: ValidateText = %v", name, err)
		}
	}
}

func TestBundledPathMatchesEachShellsLayout(t *testing.T) {
	for _, test := range []struct {
		shell string
		parts []string
		want  bool
	}{
		{"bash", []string{"tool.bash"}, true},
		{"bash", []string{"bash", "tool"}, true},
		{"bash", []string{"tool"}, false},
		{"bash", []string{"zsh", "tool"}, false},
		{"zsh", []string{"_tool"}, true},
		{"zsh", []string{"tool.zsh"}, false},
		{"fish", []string{"tool.fish"}, true},
		{"fish", []string{"sub", "tool.fish"}, false},
		{"fish", []string{"other.fish"}, false},
		{"powershell", []string{"tool.ps1"}, false},
	} {
		if got := BundledPath(test.parts, test.shell, "tool"); got != test.want {
			t.Errorf("BundledPath(%v, %s) = %v, want %v", test.parts, test.shell, got, test.want)
		}
	}
}

func TestInstallDefaultGenerationRefusesRenamedCommand(t *testing.T) {
	path, _ := installFixture(t, `printf '%s' "$1"`)
	binary, err := config.GetBinary(path)
	if err != nil {
		t.Fatal(err)
	}
	binary.RemoteName = "upstream-name"
	if err := config.UpsertBinaries(binary); err != nil {
		t.Fatal(err)
	}

	if _, err := Install(path, "bash", nil, nil); err == nil || !strings.Contains(err.Error(), "renamed command") {
		t.Fatalf("default generation error = %v, want renamed command refusal", err)
	}
	if _, err := Install(path, "bash", nil, []string{"explicit"}); err != nil {
		t.Fatalf("explicit generator args should still run: %v", err)
	}
}

func TestInstallRefusesUnexecutableOrNonRegularBinary(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX permission and symlink semantics")
	}
	t.Run("not executable", func(t *testing.T) {
		path, _ := installFixture(t, "printf native")
		if err := os.Chmod(path, 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := Install(path, "bash", nil, nil); err == nil || !strings.Contains(err.Error(), "not executable") {
			t.Fatalf("Install error = %v, want not executable", err)
		}
	})
	t.Run("symlink", func(t *testing.T) {
		path, _ := installFixture(t, "printf native")
		real := path + ".real"
		if err := os.Rename(path, real); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(real, path); err != nil {
			t.Fatal(err)
		}
		if _, err := Install(path, "bash", nil, nil); err == nil || !strings.Contains(err.Error(), "symlink") {
			t.Fatalf("Install error = %v, want symlink refusal", err)
		}
	})
}

func TestPublishRefusesExistingFileNotOwnedByBinary(t *testing.T) {
	defaultPath := setupTestConfig(t)
	binaryPath, hash := setupPublicationBinary(t, defaultPath)
	destination, err := Destination(os.Getenv("BIN_CONFIG"), "bash", "tool")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(destination), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(destination, []byte("user's own completion"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := publishFor(t, binaryPath, hash, "bash", "tool", []byte("completion")); err == nil {
		t.Fatal("publication replaced a file bin never published")
	}
	assertFileContent(t, destination, "user's own completion")
	if config.Get().Bins[binaryPath].CompletionOwnership != nil {
		t.Fatal("rejected publication recorded ownership")
	}
}

func TestPublishRejectsUnusableContentBeforeTouchingDisk(t *testing.T) {
	defaultPath := setupTestConfig(t)
	binaryPath, hash := setupPublicationBinary(t, defaultPath)

	if _, err := publishFor(t, binaryPath, hash, "bash", "tool", []byte("bad\x00")); err == nil {
		t.Fatal("publication accepted non-text content")
	}
	destination, _ := Destination(os.Getenv("BIN_CONFIG"), "bash", "tool")
	if _, err := os.Lstat(filepath.Dir(destination)); !os.IsNotExist(err) {
		t.Fatalf("rejected content created completion directories: %v", err)
	}
}
