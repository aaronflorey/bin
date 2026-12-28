package assets

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/caarlos0/log"
)

// aliasTable maps every spelling of one platform fact (OS, architecture, ABI,
// CPU variant) to its canonical name. The tables below record every spelling
// except the digit-suffixed OS spellings (isPlatformToken) and the vendor
// parts of target triples (isTripleFillerToken).
type aliasTable struct {
	canonical map[string]string
	tokens    []string
}

type aliasGroup struct {
	canonical string
	aliases   []string
}

func newAliasTable(groups ...aliasGroup) aliasTable {
	table := aliasTable{canonical: make(map[string]string)}
	for _, group := range groups {
		table.canonical[group.canonical] = group.canonical
		table.tokens = append(table.tokens, group.canonical)
		for _, alias := range group.aliases {
			table.canonical[alias] = group.canonical
			table.tokens = append(table.tokens, alias)
		}
	}
	return table
}

// normalize returns the canonical spelling of value, or its lowercased form
// when the table does not know it.
func (t aliasTable) normalize(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	if canonical, ok := t.canonical[value]; ok {
		return canonical
	}
	return value
}

func (t aliasTable) knows(token string) bool {
	_, ok := t.canonical[token]
	return ok
}

// armRevisions are the architecture spellings that name a revision of 32-bit
// ARM rather than another spelling of the whole architecture.
var armRevisions = []string{"armv6", "armv6l", "armv7", "armv7l", "armhf", "armel"}

var (
	osTable = newAliasTable(
		aliasGroup{"darwin", []string{"macos", "macosx", "osx", "mac", "apple"}},
		aliasGroup{"linux", []string{"linux32", "linux64", "manylinux"}},
		aliasGroup{"windows", []string{"win", "win32", "win64"}},
		aliasGroup{"android", nil},
		aliasGroup{"freebsd", nil},
		aliasGroup{"openbsd", nil},
		aliasGroup{"netbsd", nil},
		aliasGroup{"dragonfly", nil},
	)
	// 32-bit ARM revisions fold into "arm": release names use them for
	// artifacts that run on any 32-bit ARM host, which Go reports as GOARCH=arm.
	archTable = newAliasTable(
		aliasGroup{"amd64", []string{"x86_64", "x86-64", "x64", "64bit"}},
		aliasGroup{"arm64", []string{"aarch64", "arm-64", "arm_64"}},
		aliasGroup{"386", []string{"i386", "i586", "i686", "x86", "32bit"}},
		aliasGroup{"arm", armRevisions},
		aliasGroup{"ppc64", []string{"powerpc64"}},
		aliasGroup{"ppc64le", []string{"powerpc64le"}},
		aliasGroup{"powerpc", nil},
		aliasGroup{"s390x", nil},
		aliasGroup{"riscv64", []string{"riscv64gc"}},
		aliasGroup{"wasm", []string{"wasm32", "wasm64"}},
		aliasGroup{"mips", nil},
		aliasGroup{"mipsle", []string{"mipsel"}},
		aliasGroup{"mips64", nil},
		aliasGroup{"mips64le", []string{"mips64el"}},
		aliasGroup{"loong64", []string{"loongarch64"}},
	)
	abiTable = newAliasTable(
		aliasGroup{"glibc", []string{"gnu", "gnueabi", "gnueabihf"}},
		aliasGroup{"musl", []string{"musleabi", "musleabihf"}},
	)
	cpuVariantTable = newAliasTable(
		aliasGroup{"avx512", nil},
		aliasGroup{"avx2", nil},
		aliasGroup{"avx", nil},
		aliasGroup{"neon", nil},
	)
)

func canonicalOS(value string) string           { return osTable.normalize(value) }
func canonicalArchitecture(value string) string { return archTable.normalize(value) }
func canonicalABI(value string) string          { return abiTable.normalize(value) }
func canonicalCPUVariant(value string) string   { return cpuVariantTable.normalize(value) }
func canonicalProduct(value string) string      { return strings.ToLower(strings.TrimSpace(value)) }

// isPlatformToken reports whether a lowercase filename token names a target
// fact, as opposed to a product or version.
func isPlatformToken(token string) bool {
	for _, prefix := range []string{"linux", "win"} {
		if rest, ok := strings.CutPrefix(token, prefix); ok && isAllDigits(rest) {
			return true
		}
	}
	return osTable.knows(token) || archTable.knows(token) || abiTable.knows(token) || cpuVariantTable.knows(token)
}

// isTripleFillerToken reports whether token describes a target without stating
// a fact a table owns: the vendor or ABI part of a target triple
// (x86_64-unknown-linux-gnu, aarch64-pc-windows-msvc), or "universal" for a
// build that runs on every architecture of its operating system.
func isTripleFillerToken(token string) bool {
	return token == "unknown" || token == "pc" || token == "msvc" || token == "universal"
}

func isAllDigits(s string) bool {
	return s != "" && !strings.ContainsFunc(s, func(r rune) bool { return r < '0' || r > '9' })
}

// containsDelimitedToken reports whether token appears in candidate bounded by
// non-alphanumeric characters or the string ends.
func containsDelimitedToken(candidate, token string) bool {
	candidate, token = strings.ToLower(candidate), strings.ToLower(token)
	if token == "" {
		return false
	}
	for start := 0; ; {
		index := strings.Index(candidate[start:], token)
		if index < 0 {
			return false
		}
		index += start
		end := index + len(token)
		if (index == 0 || !isAlphaNumeric(candidate[index-1])) && (end == len(candidate) || !isAlphaNumeric(candidate[end])) {
			return true
		}
		start = index + 1
	}
}

func isAlphaNumeric(ch byte) bool {
	return (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9')
}

// hostPlatform describes the machine bin runs on in canonical spellings. Libc
// is empty outside Linux.
type hostPlatform struct {
	OS, Arch, Libc string
}

// host is replaced by tests that need a fixed platform.
var host = sync.OnceValue(detectHost)

func detectHost() hostPlatform {
	platform := hostPlatform{OS: canonicalOS(runtime.GOOS), Arch: canonicalArchitecture(runtime.GOARCH)}
	if platform.OS == "linux" {
		platform.Libc = detectLinuxLibC()
	}
	return platform
}

// target returns the host as release-selection constraints.
func (h hostPlatform) target() ReleaseTarget {
	target := ReleaseTarget{OS: []string{h.OS}, Architecture: []string{h.Arch}}
	if h.Libc != "" {
		target.ABI = []string{h.Libc}
	}
	return target
}

func (h hostPlatform) isWindows() bool { return h.OS == "windows" }

var (
	osStat    = os.Stat
	globFiles = filepath.Glob
)

// detectLinuxLibC reports "musl" or "glibc". A musl loader installed alongside
// glibc does not make the host musl-only, so glibc loaders win.
func detectLinuxLibC() string {
	if _, err := osStat("/etc/alpine-release"); err == nil {
		return "musl"
	}

	for _, pattern := range []string{
		"/lib/ld-linux*.so*", "/lib64/ld-linux*.so*", "/lib/*/ld-linux*.so*",
		"/lib/ld64.so*", "/lib64/ld64.so*", "/lib/*/ld64.so*",
	} {
		if matches, err := globFiles(pattern); err == nil && len(matches) > 0 {
			return "glibc"
		}
	}

	for _, pattern := range []string{"/lib/ld-musl*", "/lib64/ld-musl*"} {
		if matches, err := globFiles(pattern); err == nil && len(matches) > 0 {
			return "musl"
		}
	}

	log.Debugf("No musl markers found, defaulting to glibc")
	return "glibc"
}
