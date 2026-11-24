package cmd

import (
	"maps"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/aaronflorey/bin/pkg/binfs"
	"github.com/aaronflorey/bin/pkg/config"
	"github.com/caarlos0/log"
)

// lookPathCommand resolves a command on PATH; tests replace it.
var lookPathCommand = exec.LookPath

type miseTakeover struct {
	configPath string
	tracked    string
	command    string
	shim       string
}

// reconcileMiseTakeovers forgets direct binaries whose command now resolves
// to a mise shim. It deliberately leaves the old executable and completions
// untouched: this is ownership reconciliation, not an uninstall.
func reconcileMiseTakeovers(bins map[string]*config.Binary, dryRun bool) (map[string]*config.Binary, error) {
	takeovers := findMiseTakeovers(bins)
	if len(takeovers) == 0 {
		return bins, nil
	}

	if !dryRun {
		paths := make([]string, 0, len(takeovers))
		for _, takeover := range takeovers {
			paths = append(paths, takeover.configPath)
		}
		if err := config.RemoveBinariesLocked(paths, nil); err != nil {
			return nil, err
		}
	}

	remaining := maps.Clone(bins)
	for _, takeover := range takeovers {
		delete(remaining, takeover.configPath)
		if dryRun {
			log.Warnf("%s resolves to mise shim %s; stale bin registry entry for %s would be removed", takeover.command, takeover.shim, takeover.tracked)
		} else {
			log.Warnf("%s resolves to mise shim %s; removed stale bin registry entry for %s", takeover.command, takeover.shim, takeover.tracked)
		}
	}
	return remaining, nil
}

func findMiseTakeovers(bins map[string]*config.Binary) []miseTakeover {
	takeovers := make([]miseTakeover, 0)
	for _, configPath := range slices.Sorted(maps.Keys(bins)) {
		binary := bins[configPath]
		if binary.IsSystemPackage() {
			continue
		}
		tracked := binary.ExpandedPath()
		command := filepath.Base(tracked)
		if tracked == "" || command == "." || command == string(filepath.Separator) {
			continue
		}
		resolved, err := lookPathCommand(command)
		if err != nil || sameExecutablePath(resolved, tracked) || !isMiseShim(resolved) {
			continue
		}
		takeovers = append(takeovers, miseTakeover{
			configPath: configPath,
			tracked:    tracked,
			command:    command,
			shim:       resolved,
		})
	}
	return takeovers
}

func isMiseShim(path string) bool {
	cleaned := filepath.Clean(path)
	shimDir := filepath.Dir(cleaned)
	if strings.EqualFold(filepath.Base(shimDir), "shims") && strings.EqualFold(filepath.Base(filepath.Dir(shimDir)), "mise") {
		return true
	}

	shimTarget, err := filepath.EvalSymlinks(cleaned)
	if err != nil || !binfs.SameCommand(filepath.Base(shimTarget), "mise") {
		return false
	}
	misePath, err := lookPathCommand("mise")
	if err != nil {
		return false
	}
	miseTarget, err := filepath.EvalSymlinks(misePath)
	return err == nil && sameExecutablePath(shimTarget, miseTarget)
}
