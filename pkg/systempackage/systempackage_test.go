package systempackage

import (
	"os/exec"
	"testing"
)

func TestDetectType(t *testing.T) {
	tests := []struct {
		name string
		want string
		ok   bool
	}{
		{name: "tool.flatpak", want: "flatpak", ok: true},
		{name: "tool.flatpack", want: "flatpak", ok: true},
		{name: "tool.deb", want: "deb", ok: true},
		{name: "tool.rpm", want: "rpm", ok: true},
		{name: "tool.apk", want: "apk", ok: true},
		{name: "tool.dmg", want: "dmg", ok: true},
		{name: "tool.tar.gz", want: "", ok: false},
	}

	for _, tt := range tests {
		got, ok := DetectType(tt.name)
		if got != tt.want || ok != tt.ok {
			t.Fatalf("DetectType(%q) = (%q, %v), want (%q, %v)", tt.name, got, ok, tt.want, tt.ok)
		}
	}
}

func TestNormalizeType(t *testing.T) {
	if got := NormalizeType(" flatpack "); got != "flatpak" {
		t.Fatalf("unexpected normalized type: %q", got)
	}
	if got := NormalizeType(" DMG "); got != "dmg" {
		t.Fatalf("unexpected normalized type: %q", got)
	}
}

func TestIsKnownType(t *testing.T) {
	if !IsKnownType(" DMG ") {
		t.Fatal("expected dmg to be recognized")
	}
	if IsKnownType("msi") {
		t.Fatal("did not expect msi to be recognized")
	}
}

func TestRecognisedButUninstallablePackages(t *testing.T) {
	for name, wantOS := range map[string]string{
		"tool.msi":                    "windows",
		"tool-1.0-x86_64.pkg.tar.gz":  "linux",
		"tool-1.0-x86_64.pkg.tar.zst": "linux",
		"tool.deb":                    "linux",
		"tool.tar.gz":                 "",
	} {
		if got := FileOS(name); got != wantOS {
			t.Errorf("FileOS(%q) = %q, want %q", name, got, wantOS)
		}
	}
	for _, name := range []string{"tool.msi", "tool-1.0-x86_64.pkg.tar.gz"} {
		if packageType, ok := DetectType(name); ok {
			t.Errorf("DetectType(%q) = %q, want no installable type", name, packageType)
		}
	}
}

func TestManagerAvailableLooksUpTheTypesManager(t *testing.T) {
	original := LookPath
	t.Cleanup(func() { LookPath = original })

	var looked []string
	LookPath = func(file string) (string, error) {
		looked = append(looked, file)
		if file == "dpkg" {
			return "/usr/bin/dpkg", nil
		}
		return "", exec.ErrNotFound
	}

	if !ManagerAvailable("deb") {
		t.Error("deb should be available when dpkg is on PATH")
	}
	if ManagerAvailable("rpm") {
		t.Error("rpm should be unavailable when its manager is missing")
	}
	if ManagerAvailable("zip") {
		t.Error("an unknown type has no manager")
	}
	if len(looked) != 2 {
		t.Errorf("looked up %v, want only the deb and rpm managers", looked)
	}
}
