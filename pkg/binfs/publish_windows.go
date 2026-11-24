//go:build windows

package binfs

import "golang.org/x/sys/windows"

// renameNoReplace uses MoveFileEx without MOVEFILE_REPLACE_EXISTING, which
// fails when the destination exists.
func renameNoReplace(stagePath, destination string) error {
	stage, err := windows.UTF16PtrFromString(stagePath)
	if err != nil {
		return err
	}
	dest, err := windows.UTF16PtrFromString(destination)
	if err != nil {
		return err
	}
	return windows.MoveFileEx(stage, dest, 0)
}
