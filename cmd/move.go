package cmd

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/aaronflorey/bin/pkg/binfs"
	"github.com/aaronflorey/bin/pkg/config"
	"github.com/caarlos0/log"
	"github.com/spf13/cobra"
)

type moveCmd struct{ cmd *cobra.Command }

func newMoveCmd() *moveCmd {
	return &moveCmd{&cobra.Command{
		Use:           "move <name | path> <directory | path>",
		Aliases:       []string{"mv"},
		Short:         "Moves a managed binary to another location",
		SilenceUsage:  true,
		Args:          cobra.ExactArgs(2),
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return moveBinary(config.Get().Bins, args[0], args[1])
		},
	}}
}

// moveBinary relocates one managed direct binary and re-keys its record. The
// new file is published before the record changes and the old file is removed
// last, so a failure never leaves the record pointing at a missing file.
func moveBinary(bins map[string]*config.Binary, name, target string) error {
	key, err := lookupManagedBinary(bins, name)
	if err != nil {
		return err
	}
	binary := bins[key]
	if binary.IsSystemPackage() {
		return fmt.Errorf("%s is installed as a system package and cannot be moved", key)
	}
	if err := config.CheckBinaryResolved(key); err != nil {
		return err
	}

	source := binary.ExpandedPath()
	destination, err := moveDestination(target, source)
	if err != nil {
		return err
	}
	if sameExecutablePath(source, destination) {
		return fmt.Errorf("%s is already installed at %s", name, destination)
	}
	if managedBinaryAt(bins, destination) != nil {
		return fmt.Errorf("%s is already managed by bin", destination)
	}
	if _, err := os.Lstat(destination); err == nil {
		return fmt.Errorf("%s already exists", destination)
	}

	info, err := os.Stat(source)
	if err != nil {
		return fmt.Errorf("cannot move %s: %w", name, err)
	}
	file, err := os.Open(source)
	if err != nil {
		return err
	}
	fs := binfs.New(false)
	staged, err := fs.Stage(destination, file, func(stagePath string) error {
		return os.Chmod(stagePath, info.Mode().Perm())
	})
	// Windows cannot remove the source below while it is open.
	_ = file.Close()
	if err != nil {
		return fmt.Errorf("error moving binary: %w", err)
	}
	defer staged.Discard()

	publication := binfs.NewPublication(staged, destination, false)
	if err := publication.Publish(); err != nil {
		return err
	}
	if err := config.MoveBinary(key, destination); err != nil {
		return errors.Join(err, publication.Rollback())
	}
	if err := fs.Remove(source); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("moved to %s but could not remove %s: %w", destination, source, err)
	}

	log.Infof("Moved %s to %s", source, destination)
	return nil
}

// moveDestination resolves target to a file path. A directory, either existing
// or written with a trailing separator, receives the binary under its current
// filename; anything else is the full destination path.
func moveDestination(target, source string) (string, error) {
	if strings.TrimSpace(target) == "" {
		return "", errors.New("destination must not be empty")
	}
	destination, err := absExpandedPath(target)
	if err != nil {
		return "", err
	}
	info, statErr := os.Stat(destination)
	if (statErr == nil && info.IsDir()) || os.IsPathSeparator(target[len(target)-1]) {
		destination = filepath.Join(destination, filepath.Base(source))
	}
	if err := binfs.ValidatePortableName(filepath.Base(destination)); err != nil {
		return "", fmt.Errorf("invalid destination %q: %w", destination, err)
	}
	return destination, nil
}
