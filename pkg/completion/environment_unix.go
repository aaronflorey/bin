//go:build !windows

package completion

func generatorEnvironment(workDir string) []string {
	return []string{
		"HOME=" + workDir,
		"PATH=/usr/bin:/bin",
		"TMPDIR=" + workDir,
		"LANG=C",
		"LC_ALL=C",
	}
}
