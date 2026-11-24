package binfs

import (
	"fmt"
	"os"
)

// PublishStaged moves stagePath to destination, which must not be a symlink.
// With overwrite it replaces an existing destination atomically; without it
// an existing destination is left untouched and an error is returned.
func PublishStaged(stagePath, destination string, overwrite bool) error {
	if err := rejectDestinationSymlink(destination); err != nil {
		return err
	}
	if overwrite {
		// os.Rename already replaces atomically on every platform; on Windows
		// it uses MOVEFILE_REPLACE_EXISTING.
		return os.Rename(stagePath, destination)
	}
	if err := renameNoReplace(stagePath, destination); err != nil {
		return fmt.Errorf("publish %s without overwriting %s: %w", stagePath, destination, err)
	}
	return nil
}

// rejectDestinationSymlink refuses a destination that is a symlink, so a
// replacement never lands through a link planted at the install path.
func rejectDestinationSymlink(destination string) error {
	info, err := os.Lstat(destination)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("refusing to replace symlink destination %s", destination)
	}
	return nil
}
