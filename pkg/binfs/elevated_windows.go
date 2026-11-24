//go:build windows

package binfs

import (
	"errors"

	"golang.org/x/sys/windows"
)

const sudoRetrySupported = false

// ProcessElevated reports whether the process token is elevated.
func ProcessElevated() bool {
	return windows.GetCurrentProcessToken().IsElevated()
}

func returnFileToSudoCaller(string) error {
	return errors.New("sudo filesystem retries are unavailable on Windows")
}
