//go:build windows

package completion

import (
	"os"
	"path/filepath"
)

func generatorEnvironment(workDir string) []string {
	environment := []string{
		"HOME=" + workDir,
		"TMPDIR=" + workDir,
		"LANG=C",
		"LC_ALL=C",
	}
	// Without SystemRoot there is no trusted system directory to put on PATH;
	// a relative entry would resolve inside the working directory.
	if systemRoot := os.Getenv("SystemRoot"); systemRoot != "" {
		environment = append(environment, "PATH="+filepath.Join(systemRoot, "System32"), "SystemRoot="+systemRoot, "TEMP="+workDir, "TMP="+workDir)
	}
	return environment
}
