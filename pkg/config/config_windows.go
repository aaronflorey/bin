package config

import "os"

// defaultChmod is empty: Windows has no executable bit to set.
const defaultChmod = ""

// userConfigDir returns %APPDATA% when it exists.
func userConfigDir(string) string {
	appData := os.Getenv("APPDATA")
	if _, err := os.Stat(appData); !os.IsNotExist(err) {
		return appData
	}
	return ""
}

// preferredDefaultPath has no Windows equivalent of ~/.local/bin.
func preferredDefaultPath() string {
	return ""
}
