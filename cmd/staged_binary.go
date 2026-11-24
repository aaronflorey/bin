package cmd

import (
	"os"

	"github.com/aaronflorey/bin/pkg/assets"
	"github.com/aaronflorey/bin/pkg/binfs"
	"github.com/aaronflorey/bin/pkg/config"
	"github.com/aaronflorey/bin/pkg/providers"
	"github.com/caarlos0/log"
)

// applyChmod applies the configured default mode, if any (none on Windows).
func applyChmod(path string) error {
	mode, ok := config.Get().DefaultMode()
	if !ok {
		return nil
	}
	return os.Chmod(path, mode)
}

// prepareStagedBinary stages the fetched executable beside path. The caller
// closes f.
func prepareStagedBinary(f *providers.File, path string, fs *binfs.FS) (*binfs.Staged, error) {
	log.Infof("Copying for %s@%s into %s", f.Name, f.Version, path)
	return fs.Stage(path, f.Data, func(stagePath string) error {
		if err := assets.ValidateRunnablePayload(stagePath, f.Name); err != nil {
			return err
		}
		// Only assign executable permissions after payload validation. A failed
		// validation leaves both the destination and config untouched.
		return applyChmod(stagePath)
	})
}
