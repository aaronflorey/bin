//go:build !linux && !darwin && !windows

package binfs

import (
	"fmt"
	"os"
)

func renameNoReplace(stagePath, destination string) error {
	// The staged file is a sibling of the destination, so linking it publishes
	// its inode atomically without replacing an existing destination.
	if err := os.Link(stagePath, destination); err != nil {
		return err
	}
	if err := os.Remove(stagePath); err != nil {
		return fmt.Errorf("remove published staging binary %s: %w", stagePath, err)
	}
	return nil
}
