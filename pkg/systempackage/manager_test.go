package systempackage

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

// scriptedExec answers each command with the output registered for its first
// argument-joined form and records every invocation.
func scriptedExec(t *testing.T, outputs map[string]string) (func(string, ...string) *exec.Cmd, *[][]string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("scripted package-manager output uses printf")
	}
	var calls [][]string
	return func(name string, args ...string) *exec.Cmd {
		argv := append([]string{name}, args...)
		calls = append(calls, argv)
		return exec.Command("printf", "%s", outputs[strings.Join(argv, " ")])
	}, &calls
}

func TestInstallAndUninstallUseTheTypeTable(t *testing.T) {
	tests := []struct {
		packageType   string
		wantInstall   []string
		packageID     string
		wantUninstall []string
	}{
		{"deb", []string{"dpkg", "-i", "/tmp/a.deb"}, "tool", []string{"dpkg", "-r", "tool"}},
		{"rpm", []string{"rpm", "-Uvh", "/tmp/a.deb"}, "tool", []string{"rpm", "-e", "tool"}},
		{"apk", []string{"apk", "add", "--allow-untrusted", "/tmp/a.deb"}, "tool", []string{"apk", "del", "tool"}},
		{"flatpack", []string{"flatpak", "install", "--noninteractive", "-y", "/tmp/a.deb"}, "org.example.Tool", []string{"flatpak", "uninstall", "--noninteractive", "-y", "org.example.Tool"}},
	}
	for _, tt := range tests {
		t.Run(tt.packageType, func(t *testing.T) {
			exec, calls := scriptedExec(t, nil)
			m := &Manager{Exec: exec}
			if err := m.Install(tt.packageType, "/tmp/a.deb"); err != nil {
				t.Fatal(err)
			}
			if got := (*calls)[0]; !reflect.DeepEqual(got, tt.wantInstall) {
				t.Fatalf("install command = %v, want %v", got, tt.wantInstall)
			}
		})
	}
	m := &Manager{}
	if err := m.Install("dmg", "/tmp/a.dmg"); err == nil {
		t.Fatal("Install accepted a DMG, which has its own flow")
	}
	if err := m.Install("zip", "/tmp/a.zip"); err == nil {
		t.Fatal("Install accepted an unknown type")
	}
}

func TestUninstallResolvesOwnerPerPackageType(t *testing.T) {
	tests := []struct {
		name    string
		pkg     Installed
		outputs map[string]string
		want    []string
	}{
		{
			name:    "deb takes the first owner before the colon",
			pkg:     Installed{Type: "deb", Path: "/usr/bin/tool"},
			outputs: map[string]string{"dpkg -S /usr/bin/tool": "tool, tool-common: /usr/bin/tool\n"},
			want:    []string{"dpkg", "-r", "tool"},
		},
		{
			name:    "rpm uses the first non-empty line",
			pkg:     Installed{Type: "rpm", Path: "/usr/bin/tool"},
			outputs: map[string]string{"rpm -qf /usr/bin/tool": "\n tool-1.0-1.x86_64\n"},
			want:    []string{"rpm", "-e", "tool-1.0-1.x86_64"},
		},
		{
			name:    "apk uses the last word",
			pkg:     Installed{Type: "apk", Path: "/usr/bin/tool"},
			outputs: map[string]string{"apk info --who-owns /usr/bin/tool": "/usr/bin/tool is owned by tool-1.0-r0\n"},
			want:    []string{"apk", "del", "tool-1.0-r0"},
		},
		{
			name:    "flatpak matches the command column",
			pkg:     Installed{Type: "flatpak", Path: "/var/lib/flatpak/exports/bin/tool", RemoteName: "tool"},
			outputs: map[string]string{"flatpak list --columns=application,command": "org.other.App\tother\norg.example.Tool\ttool\n"},
			want:    []string{"flatpak", "uninstall", "--noninteractive", "-y", "org.example.Tool"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			exec, calls := scriptedExec(t, tt.outputs)
			m := &Manager{Exec: exec}
			if err := m.Uninstall(tt.pkg); err != nil {
				t.Fatal(err)
			}
			if got := (*calls)[len(*calls)-1]; !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("uninstall command = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestUninstallRequiresPackageType(t *testing.T) {
	if err := (&Manager{}).Uninstall(Installed{Path: "/usr/bin/tool"}); err == nil || !strings.Contains(err.Error(), "missing package type") {
		t.Fatalf("Uninstall() error = %v, want missing package type", err)
	}
}

func TestStageArtifactNamesFileAfterType(t *testing.T) {
	path, err := StageArtifact("flatpack", strings.NewReader("package"))
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(path)
	if filepath.Ext(path) != ".flatpak" {
		t.Fatalf("staged path %q has extension %q, want .flatpak", path, filepath.Ext(path))
	}
	if contents, _ := os.ReadFile(path); string(contents) != "package" {
		t.Fatalf("staged bytes = %q", contents)
	}
}

type failingReader struct{ err error }

func (r failingReader) Read([]byte) (int, error) { return 0, r.err }

func TestStageArtifactRemovesFileAfterCopyFailure(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	t.Setenv("TMP", os.Getenv("TMPDIR"))
	t.Setenv("TEMP", os.Getenv("TMPDIR"))
	copyErr := errors.New("copy failed")

	path, err := StageArtifact("deb", failingReader{err: copyErr})
	if !errors.Is(err, copyErr) || path != "" {
		t.Fatalf("StageArtifact() = (%q, %v), want copy failure and no path", path, err)
	}
	if left, _ := filepath.Glob(filepath.Join(os.TempDir(), "bin-system-package-*")); len(left) != 0 {
		t.Fatalf("staged artifact was not removed: %v", left)
	}
}

func replaceLookPath(t *testing.T, lookup func(string) (string, error)) {
	t.Helper()
	original := LookPath
	LookPath = lookup
	t.Cleanup(func() { LookPath = original })
}

func TestResolveInstalledCommandPrefersNamedCommand(t *testing.T) {
	replaceLookPath(t, func(name string) (string, error) { return "/usr/bin/" + name, nil })
	m := &Manager{}
	path, name, err := m.ResolveInstalledCommand("sub/tool", nil)
	if err != nil || path != "/usr/bin/sub/tool" || name != "tool" {
		t.Fatalf("ResolveInstalledCommand() = (%q, %q, %v)", path, name, err)
	}
}

func TestResolveInstalledCommandFindsTheNewPathCommand(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("PATH executables are detected by mode bits")
	}
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	write := func(name string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write("existing")
	before := SnapshotPathCommands()
	replaceLookPath(t, func(name string) (string, error) { return filepath.Join(dir, name), nil })
	m := &Manager{}

	if _, _, err := m.ResolveInstalledCommand("", before); err == nil || !strings.Contains(err.Error(), "did not expose a new command") {
		t.Fatalf("no new command: error = %v", err)
	}
	write("added")
	path, name, err := m.ResolveInstalledCommand("", before)
	if err != nil || name != "added" || path != filepath.Join(dir, "added") {
		t.Fatalf("ResolveInstalledCommand() = (%q, %q, %v)", path, name, err)
	}
	write("another")
	if _, _, err := m.ResolveInstalledCommand("", before); err == nil || !strings.Contains(err.Error(), "added, another") {
		t.Fatalf("multiple new commands: error = %v", err)
	}
}

func TestTrimAppSuffixIgnoresCase(t *testing.T) {
	for name, want := range map[string]string{"Tool.app": "Tool", "Tool.APP": "Tool", "Tool": "Tool", ".app": "", "app": "app"} {
		if got := TrimAppSuffix(name); got != want {
			t.Errorf("TrimAppSuffix(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestPathWithinExcludesRootAndEscapes(t *testing.T) {
	root := filepath.Join(string(filepath.Separator), "apps", "Tool.app")
	for path, want := range map[string]bool{
		filepath.Join(root, "Contents", "MacOS", "Tool"): true,
		root: false,
		filepath.Join(filepath.Dir(root), "Other.app", "x"): false,
		filepath.Join(root, "..", "Tool.app.evil"):          false,
	} {
		if got := pathWithin(root, path); got != want {
			t.Errorf("pathWithin(%q, %q) = %v, want %v", root, path, got, want)
		}
	}
}
