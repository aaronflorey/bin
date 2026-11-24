package assets

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestDetectLinuxLibC(t *testing.T) {
	originalStat, originalGlob := osStat, globFiles
	t.Cleanup(func() { osStat, globFiles = originalStat, originalGlob })

	t.Run("alpine prefers musl", func(t *testing.T) {
		osStat = func(name string) (fs.FileInfo, error) {
			if name == "/etc/alpine-release" {
				return nil, nil
			}
			return nil, errors.New("not found")
		}
		globFiles = func(string) ([]string, error) { return nil, errors.New("should not be called") }

		if libc := detectLinuxLibC(); libc != "musl" {
			t.Fatalf("detectLinuxLibC() = %q, want musl", libc)
		}
	})

	t.Run("musl loader marker prefers musl", func(t *testing.T) {
		osStat = func(string) (fs.FileInfo, error) { return nil, errors.New("not found") }
		globFiles = func(pattern string) ([]string, error) {
			if pattern == "/lib/ld-musl*" {
				return []string{"/lib/ld-musl-x86_64.so.1"}, nil
			}
			return nil, nil
		}

		if libc := detectLinuxLibC(); libc != "musl" {
			t.Fatalf("detectLinuxLibC() = %q, want musl", libc)
		}
	})

	t.Run("default is glibc", func(t *testing.T) {
		osStat = func(string) (fs.FileInfo, error) { return nil, errors.New("not found") }
		globFiles = func(string) ([]string, error) { return nil, nil }

		if libc := detectLinuxLibC(); libc != "glibc" {
			t.Fatalf("detectLinuxLibC() = %q, want glibc", libc)
		}
	})

	for _, loader := range []string{
		"/lib64/ld-linux-x86-64.so.2",
		"/lib/ld-linux-aarch64.so.1",
		"/lib/x86_64-linux-gnu/ld-linux-x86-64.so.2",
		"/lib/ld64.so.1",
		"/lib64/ld64.so.2",
	} {
		t.Run("glibc with musl alongside "+loader, func(t *testing.T) {
			osStat = func(string) (fs.FileInfo, error) { return nil, os.ErrNotExist }
			globFiles = func(pattern string) ([]string, error) {
				var matches []string
				for _, name := range []string{loader, "/lib/ld-musl-x86_64.so.1"} {
					matched, err := filepath.Match(pattern, name)
					if err != nil {
						return nil, err
					}
					if matched {
						matches = append(matches, name)
					}
				}
				return matches, nil
			}

			if libc := detectLinuxLibC(); libc != "glibc" {
				t.Fatalf("detectLinuxLibC() = %q, want glibc with both loaders installed", libc)
			}
		})
	}
}

func TestHostTargetUsesCanonicalNames(t *testing.T) {
	target := hostPlatform{OS: "linux", Arch: "amd64", Libc: "musl"}.target()
	if len(target.OS) != 1 || target.OS[0] != "linux" || len(target.Architecture) != 1 || target.Architecture[0] != "amd64" || len(target.ABI) != 1 || target.ABI[0] != "musl" {
		t.Fatalf("target = %+v", target)
	}
	if abi := (hostPlatform{OS: "darwin", Arch: "arm64"}).target().ABI; len(abi) != 0 {
		t.Fatalf("ABI outside Linux = %v, want none", abi)
	}
}

func TestReleaseNamesMatchHostThroughOneAliasTable(t *testing.T) {
	tests := []struct {
		name  string
		host  hostPlatform
		asset string
		want  bool
	}{
		{"32-bit ARM host takes armv7", hostPlatform{OS: "linux", Arch: "arm", Libc: "glibc"}, "tool-linux-armv7", true},
		{"32-bit ARM host takes armhf", hostPlatform{OS: "linux", Arch: "arm", Libc: "glibc"}, "tool_1.0_linux_armhf.tar.gz", true},
		{"32-bit ARM host rejects arm64", hostPlatform{OS: "linux", Arch: "arm", Libc: "glibc"}, "tool-linux-arm64", false},
		{"arm64 host rejects armv7", hostPlatform{OS: "linux", Arch: "arm64", Libc: "glibc"}, "tool-linux-armv7", false},
		{"386 host takes i686", hostPlatform{OS: "linux", Arch: "386", Libc: "glibc"}, "tool-linux-i686", true},
		{"386 host rejects x86_64", hostPlatform{OS: "linux", Arch: "386", Libc: "glibc"}, "tool-linux-x86_64", false},
		{"windows host takes win64", hostPlatform{OS: "windows", Arch: "amd64"}, "tool-win64.zip", true},
		{"darwin host takes osx", hostPlatform{OS: "darwin", Arch: "arm64"}, "tool-osx-aarch64", true},
		{"linux host rejects windows", hostPlatform{OS: "linux", Arch: "amd64", Libc: "glibc"}, "tool-windows-amd64.exe", false},
		{"conflicting OS tokens are not targets", hostPlatform{OS: "linux", Arch: "amd64", Libc: "glibc"}, "tool-linux-darwin-amd64", false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			candidate := describeReleaseCandidate(&Asset{Name: test.asset}, "tool")
			if got := candidateMatchesReleaseTarget(candidate, test.host.target()); got != test.want {
				t.Fatalf("candidateMatchesReleaseTarget(%q, %+v) = %v, want %v", test.asset, test.host, got, test.want)
			}
		})
	}
}

func TestArchiveMemberPathsMatchHostThroughOneAliasTable(t *testing.T) {
	tests := []struct {
		name     string
		host     hostPlatform
		identity string
		want     bool
	}{
		{"generic path", testLinuxAMD, "bin/tool", true},
		{"own platform directory", testLinuxAMD, "tool-1.0-linux-amd64/tool", true},
		{"other OS directory", testLinuxAMD, "tool-1.0-darwin-arm64/tool", false},
		{"other architecture directory", testLinuxAMD, "tool-1.0-linux-arm64/tool", false},
		{"386 host takes i686 directory", hostPlatform{OS: "linux", Arch: "386"}, "tool-i686/tool", true},
		{"386 host rejects x86_64 directory", hostPlatform{OS: "linux", Arch: "386"}, "tool-x86_64/tool", false},
		{"32-bit ARM host takes armv7 directory", hostPlatform{OS: "linux", Arch: "arm"}, "tool-armv7/tool", true},
		{"a path naming both platforms matches the host one", testLinuxAMD, "tool-linux-macos/tool", true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			useHost(t, test.host)
			if got := memberMatchesHost(test.identity); got != test.want {
				t.Fatalf("memberMatchesHost(%q) = %v, want %v", test.identity, got, test.want)
			}
		})
	}
}
