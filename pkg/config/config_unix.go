//go:build !windows

package config

import (
	"os"
	"path/filepath"

	"github.com/caarlos0/log"
)

// defaultChmod applies to installed binaries when config.json sets none.
const defaultChmod = "0755"

// userConfigDir returns XDG_CONFIG_HOME, or ~/.config, when it exists. On
// macOS this is deliberately not os.UserConfigDir (~/Library/Application
// Support): existing configs live under ~/.config/bin there.
func userConfigDir(home string) string {
	xdgConfigHome := os.Getenv("XDG_CONFIG_HOME")
	if _, err := os.Stat(xdgConfigHome); !os.IsNotExist(err) {
		return xdgConfigHome
	}

	if home == "" {
		return ""
	}
	xdgDefault := filepath.Join(home, ".config")
	if _, err := os.Stat(xdgDefault); !os.IsNotExist(err) {
		return xdgDefault
	}
	return ""
}

// preferredDefaultPath returns ~/.local/bin, created if needed, or "" when it
// cannot be used.
func preferredDefaultPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		log.Debugf("Could not prepare ~/.local/bin: %v", err)
		return ""
	}
	dir := filepath.Join(home, ".local", "bin")
	if err := ensureDefaultPathExists(dir); err != nil {
		log.Debugf("Could not prepare ~/.local/bin: %v", err)
		return ""
	}
	return dir
}
