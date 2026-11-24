//go:build linux

package binfs

import "golang.org/x/sys/unix"

func renameNoReplace(stagePath, destination string) error {
	return unix.Renameat2(unix.AT_FDCWD, stagePath, unix.AT_FDCWD, destination, unix.RENAME_NOREPLACE)
}
