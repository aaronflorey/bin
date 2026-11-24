//go:build !windows

package binfs

// SameCommand reports whether two installed command names are the same command.
func SameCommand(installedName, requestedName string) bool {
	return installedName == requestedName
}
