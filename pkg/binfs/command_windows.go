//go:build windows

package binfs

import "strings"

// SameCommand reports whether two command names refer to the same command,
// ignoring case and a trailing .exe as Windows does.
func SameCommand(installedName, requestedName string) bool {
	installedName = strings.TrimSuffix(strings.ToLower(installedName), ".exe")
	requestedName = strings.TrimSuffix(strings.ToLower(requestedName), ".exe")
	return installedName == requestedName
}
