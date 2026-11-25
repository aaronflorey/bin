package systempackage

import (
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"
)

var ErrIncompatible = errors.New("incompatible system package")

// packageType describes one kind of package file. The table below records each
// type's suffixes, operating system and manager commands; the install flows
// that differ per type (flatpak and DMG identifiers) branch on the type name.
type packageType struct {
	// suffixes are the lowercase filename endings of the type, including
	// misspellings that are accepted as aliases.
	suffixes []string
	// aliases are other spellings of the type name.
	aliases []string
	// os is the canonical operating system the package installs on.
	os string
	// tool is the package-manager executable that must be on PATH. A type
	// without one is recognised but bin cannot install it.
	tool string
	// install and uninstall are the command prefixes that take the artifact
	// path or the installed package identifier as their last argument. A type
	// without them (dmg) is handled by its own flow.
	install, uninstall []string
	// owner is the command prefix that takes an installed file's path and
	// prints the package that owns it; parseOwner extracts the identifier.
	// Types without one (flatpak, dmg, app) resolve their own identifier.
	owner      []string
	parseOwner func(output string) string
	// bundle marks a type whose install copies a macOS app bundle into the
	// applications directory instead of running a package manager.
	bundle bool
}

// TypeDMG is the macOS disk image type, which has its own install flow.
const TypeDMG = "dmg"

// TypeApp is an archive holding a macOS app bundle ("tool.app.tar.gz"). It is
// installed like the bundle of a disk image.
const TypeApp = "app"

const typeFlatpak = "flatpak"

var packageTypes = map[string]packageType{
	"apk": {suffixes: []string{".apk"}, os: "linux", tool: "apk",
		install: []string{"apk", "add", "--allow-untrusted"}, uninstall: []string{"apk", "del"},
		owner: []string{"apk", "info", "--who-owns"}, parseOwner: func(output string) string {
			line := firstLine(output)
			if idx := strings.LastIndex(line, " "); idx > 0 {
				return strings.TrimSpace(line[idx+1:])
			}
			return line
		}},
	"deb": {suffixes: []string{".deb"}, os: "linux", tool: "dpkg",
		install: []string{"dpkg", "-i"}, uninstall: []string{"dpkg", "-r"},
		owner: []string{"dpkg", "-S"}, parseOwner: func(output string) string {
			owner, _, _ := strings.Cut(firstLine(output), ":")
			owner, _, _ = strings.Cut(strings.TrimSpace(owner), ",")
			return owner
		}},
	TypeDMG: {suffixes: []string{".dmg"}, os: "darwin", tool: "hdiutil", bundle: true},
	TypeApp: {suffixes: []string{".app.tar.gz", ".app.tgz", ".app.zip"}, os: "darwin", tool: "ditto", bundle: true},
	typeFlatpak: {suffixes: []string{".flatpak", ".flatpack"}, aliases: []string{"flatpack"}, os: "linux", tool: "flatpak",
		install:   []string{"flatpak", "install", "--noninteractive", "-y"},
		uninstall: []string{"flatpak", "uninstall", "--noninteractive", "-y"}},
	"rpm": {suffixes: []string{".rpm"}, os: "linux", tool: "rpm",
		install: []string{"rpm", "-Uvh"}, uninstall: []string{"rpm", "-e"},
		owner: []string{"rpm", "-qf"}, parseOwner: firstLine},
	// Recognised so that they are never installed as a binary.
	"msi":    {suffixes: []string{".msi"}, os: "windows"},
	"pacman": {suffixes: []string{".pkg.tar", ".pkg.tar.gz", ".pkg.tar.xz", ".pkg.tar.zst", ".pkg.tar.bz2"}, os: "linux"},
}

// NormalizeType lowercases a package type name and resolves its aliases, such
// as the "flatpack" misspelling of "flatpak".
func NormalizeType(name string) string {
	normalized := strings.ToLower(strings.TrimSpace(name))
	for typeName, info := range packageTypes {
		if slices.Contains(info.aliases, normalized) {
			return typeName
		}
	}
	return normalized
}

// lookupType returns the table entry of a package type name or alias.
func lookupType(name string) (packageType, bool) {
	info, ok := packageTypes[NormalizeType(name)]
	return info, ok
}

// matchFile returns the type whose suffix ends filename.
func matchFile(filename string) (string, packageType, bool) {
	lower := strings.ToLower(filename)
	for typeName, info := range packageTypes {
		if slices.ContainsFunc(info.suffixes, func(suffix string) bool { return strings.HasSuffix(lower, suffix) }) {
			return typeName, info, true
		}
	}
	return "", packageType{}, false
}

// DetectType returns the installable package type a filename names.
func DetectType(filename string) (string, bool) {
	typeName, info, ok := matchFile(filename)
	return typeName, ok && info.tool != ""
}

// FileOS returns the operating system a package file installs on, or "" when
// filename is not a package file. Unlike DetectType it also recognises
// packages bin cannot install.
func FileOS(filename string) string {
	_, info, _ := matchFile(filename)
	return info.os
}

// Suffixes returns every filename suffix that identifies a package file.
func Suffixes() []string {
	var suffixes []string
	for _, info := range packageTypes {
		suffixes = append(suffixes, info.suffixes...)
	}
	slices.Sort(suffixes)
	return suffixes
}

// LookPath resolves a command on PATH. Tests replace it.
var LookPath = exec.LookPath

// ManagerAvailable reports whether the package manager of a package type is on
// PATH.
func ManagerAvailable(packageType string) bool {
	info, _ := lookupType(packageType)
	if info.tool == "" {
		return false
	}
	_, err := LookPath(info.tool)
	return err == nil
}

// IsBundleType reports whether packageType installs a macOS app bundle into the
// applications directory.
func IsBundleType(packageType string) bool {
	info, _ := lookupType(packageType)
	return info.bundle
}

// IsKnownType reports whether packageType names an installable package type.
func IsKnownType(packageType string) bool {
	info, ok := lookupType(packageType)
	return ok && info.tool != ""
}

// NewCompatibilityError returns an ErrIncompatible with a formatted reason.
func NewCompatibilityError(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrIncompatible, fmt.Sprintf(format, args...))
}
