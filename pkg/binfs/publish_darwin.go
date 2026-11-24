//go:build darwin

package binfs

import "golang.org/x/sys/unix"

func renameNoReplace(stagePath, destination string) error {
	return unix.RenamexNp(stagePath, destination, unix.RENAME_EXCL)
}
