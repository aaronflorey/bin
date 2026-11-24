package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/caarlos0/log"
	"github.com/gofrs/flock"
)

// withConfigLock runs fn holding an exclusive cross-process lock on a ".lock"
// file next to the config, creating the config directory when needed.
func withConfigLock(configPath string, fn func() error) (err error) {
	if err := os.MkdirAll(filepath.Dir(configPath), 0o755); err != nil {
		return err
	}

	lock := flock.New(configPath + ".lock")
	if err := lock.Lock(); err != nil {
		return err
	}
	defer func() {
		if unlockErr := lock.Unlock(); unlockErr != nil {
			err = errors.Join(err, unlockErr)
		}
	}()

	return fn()
}

// getConfigPath resolves config.json: BIN_CONFIG, then an existing legacy
// ~/.bin/config.json, then the platform's config directory, then ~/.bin.
func getConfigPath() (string, error) {
	if override := os.Getenv("BIN_CONFIG"); override != "" {
		if _, err := os.Stat(override); err != nil && !os.IsNotExist(err) {
			return "", err
		}
		return override, nil
	}

	home, homeErr := os.UserHomeDir()
	if homeErr == nil {
		legacyPath := filepath.Join(home, ".bin", "config.json")
		if _, err := os.Stat(legacyPath); !os.IsNotExist(err) {
			return legacyPath, nil
		}
	}

	if dir := userConfigDir(home); dir != "" {
		return filepath.Join(dir, "bin", "config.json"), nil
	}

	if homeErr != nil {
		return "", homeErr
	}
	return filepath.Join(home, ".bin", "config.json"), nil
}

// pickDefaultPath chooses the download directory for a config that has none,
// or whose recorded one is unusable: BIN_EXE_DIR, then the platform's
// preferred directory, then whatever chooseDir selects among the writable PATH
// directories.
func pickDefaultPath(chooseDir func(candidates []string) (string, error)) (string, error) {
	if dir := forceInstallationDir(); dir != "" {
		return dir, nil
	}
	if dir := preferredDefaultPath(); dir != "" {
		return dir, nil
	}

	candidates := writablePathDirs(os.Getenv("PATH"))
	if len(candidates) == 0 {
		log.Info("Could not find a PATH directory automatically, falling back to manual selection")
	}
	dir, err := chooseDir(candidates)
	if err != nil {
		return "", err
	}
	// The chooser may return a directory the user typed.
	if err := checkDirExistsAndWritable(dir); err != nil {
		return "", err
	}
	return dir, nil
}

// forceInstallationDir returns the directory named by BIN_EXE_DIR, creating it
// if necessary. It returns "" when the variable is unset or the directory
// cannot be created, leaving the choice to automatic detection.
func forceInstallationDir() string {
	dir := os.Getenv("BIN_EXE_DIR")
	if dir == "" {
		return ""
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		log.Debugf("Could not create BIN_EXE_DIR %s: %v", dir, err)
		return ""
	}
	return dir
}

// writablePathDirs returns the distinct writable directories of pathEnv in
// PATH order.
func writablePathDirs(pathEnv string) []string {
	log.Debugf("User PATH is [%s]", pathEnv)
	var dirs []string

	for _, dir := range filepath.SplitList(pathEnv) {
		log.Debugf("Checking path %s", dir)
		if err := checkDirExistsAndWritable(dir); err != nil {
			log.Debugf("Error [%s] checking path", err)
			continue
		}

		log.Debugf("%s seems to be a dir and writable, adding option.", dir)
		if !slices.Contains(dirs, dir) {
			dirs = append(dirs, dir)
		}
	}
	return dirs
}

// ensureDefaultPathExists recreates the cached default install directory if
// it was deleted after the first run, then verifies it is writable.
func ensureDefaultPathExists(dir string) error {
	expanded := os.ExpandEnv(dir)
	if err := os.MkdirAll(expanded, 0o755); err != nil {
		return err
	}
	return checkDirExistsAndWritable(expanded)
}

func checkDirExistsAndWritable(dir string) error {
	if fi, err := os.Stat(dir); err != nil {
		return fmt.Errorf("Error setting download path [%w]", err)
	} else if !fi.IsDir() {
		return errors.New("Download path is not a directory")
	}
	return checkDirWritable(dir)
}

func checkDirWritable(dir string) error {
	probe, err := os.CreateTemp(dir, ".bin-write-check-*")
	if err != nil {
		return err
	}
	probePath := probe.Name()
	if err := probe.Close(); err != nil {
		_ = os.Remove(probePath)
		return err
	}
	return os.Remove(probePath)
}
