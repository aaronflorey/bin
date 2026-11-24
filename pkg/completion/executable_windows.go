//go:build windows

package completion

import "os"

// Windows has no execute bit, so any regular file may be executable.
func executableFileAllowed(os.FileInfo) bool {
	return true
}
