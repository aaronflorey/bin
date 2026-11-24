//go:build !windows

package binfs

import (
	"errors"
	"os"
	"strconv"
)

// sudoRetrySupported reports whether a permission failure can be retried
// through sudo.
const sudoRetrySupported = true

// ProcessElevated reports whether the process runs as root.
func ProcessElevated() bool {
	return os.Geteuid() == 0
}

func returnFileToSudoCaller(path string) error {
	uid, err := strconv.Atoi(os.Getenv("SUDO_UID"))
	if err != nil || uid < 0 {
		return errors.New("invalid sudo caller UID")
	}
	gid, err := strconv.Atoi(os.Getenv("SUDO_GID"))
	if err != nil || gid < 0 {
		return errors.New("invalid sudo caller GID")
	}
	return os.Chown(path, uid, gid)
}
