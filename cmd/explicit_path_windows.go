//go:build windows

package cmd

import (
	"path/filepath"
	"strings"
)

// isExplicitTargetPath recognizes relative and absolute Windows paths.
// filepath.VolumeName also covers drive-relative targets such as C:tools\bin,
// which do not require a separator.
func isExplicitTargetPath(path string) bool {
	return filepath.VolumeName(path) != "" || strings.ContainsAny(path, `/\`)
}

func isExplicitInstallDestination(path string) bool {
	return isExplicitTargetPath(path)
}
