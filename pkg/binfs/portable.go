package binfs

import (
	"fmt"
	"path/filepath"
	"strings"
	"unicode"
)

// ValidatePortableName reports whether name is a single filename component
// that is valid on every supported platform.
func ValidatePortableName(name string) error {
	if name == "" || name == "." || name == ".." {
		return fmt.Errorf("invalid filename %q", name)
	}
	if filepath.IsAbs(name) || strings.Contains(name, "/") || strings.ContainsRune(name, '\\') || HasWindowsDrivePrefix(name) {
		return fmt.Errorf("invalid filename %q", name)
	}
	if strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") || hasNonPortableWindowsFilenameChars(name) || isWindowsReservedBaseName(name) {
		return fmt.Errorf("invalid filename %q", name)
	}
	return nil
}

func hasNonPortableWindowsFilenameChars(name string) bool {
	return strings.ContainsFunc(name, func(r rune) bool {
		return unicode.IsControl(r) || strings.ContainsRune(`<>:"|?*`, r)
	})
}

func isWindowsReservedBaseName(name string) bool {
	base, _, _ := strings.Cut(name, ".")
	base = strings.ToUpper(base)
	if base == "CON" || base == "PRN" || base == "AUX" || base == "NUL" {
		return true
	}
	return len(base) == 4 && (strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT")) && base[3] >= '1' && base[3] <= '9'
}

// HasWindowsDrivePrefix reports whether name starts with a drive letter and colon.
func HasWindowsDrivePrefix(name string) bool {
	if len(name) < 2 || name[1] != ':' {
		return false
	}
	drive := name[0]
	return (drive >= 'a' && drive <= 'z') || (drive >= 'A' && drive <= 'Z')
}
