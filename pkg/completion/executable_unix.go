//go:build !windows

package completion

import "os"

func executableFileAllowed(info os.FileInfo) bool {
	return info.Mode().Perm()&0o111 != 0
}
