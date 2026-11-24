package cmd

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/aaronflorey/bin/pkg/binfs"
	"github.com/aaronflorey/bin/pkg/config"
	"github.com/aaronflorey/bin/pkg/systempackage"
	"github.com/caarlos0/log"
)

// errNotManaged reports that a command exists but bin does not track it.
var errNotManaged = errors.New("not managed by bin")

// absExpandedPath expands and absolutizes a destination the user typed: the
// whole path is expanded, since a variable may stand for the entire
// destination. Stored paths expand only their directory (see
// config.Binary.ExpandedPath).
func absExpandedPath(path string) (string, error) {
	return filepath.Abs(os.ExpandEnv(path))
}

// sameExecutablePath is the one rule for whether two paths name the same
// install destination: equal after Abs and Clean, ignoring case on Windows.
// Links are not followed, so a symlink to a managed binary is not that binary.
func sameExecutablePath(left, right string) bool {
	left, leftErr := filepath.Abs(left)
	right, rightErr := filepath.Abs(right)
	if leftErr != nil || rightErr != nil {
		return false
	}
	if runtime.GOOS == "windows" {
		return strings.EqualFold(left, right)
	}
	return left == right
}

// lookupManagedBinary resolves a user argument to the key of one managed
// binary in the config, which is also its Path. The argument may be a path, a command name, or a stored
// alias (remote_name or app bundle). A command that exists but is not tracked
// yields errNotManaged; one that exists nowhere yields the PATH lookup error.
// An alias is consulted only when the name is not on PATH or its PATH hit is a
// mise shim standing in for the managed binary.
func lookupManagedBinary(bins map[string]*config.Binary, name string) (string, error) {
	explicit := isExplicitTargetPath(name)
	if explicit {
		absolute, err := absExpandedPath(name)
		if err != nil {
			return "", err
		}
		if managed, err := resolveManagedBinPath(bins, name, trackedAt(absolute)); managed != "" || err != nil {
			return managed, err
		}
	}

	found, lookupErr := lookPathCommand(name)
	switch {
	case lookupErr == nil:
		if managed, err := resolveManagedBinPath(bins, found, trackedAt(found)); managed != "" || err != nil {
			return managed, err
		}
		if !isMiseShim(found) {
			return "", fmt.Errorf("binary path %s is %w", found, errNotManaged)
		}
	case !explicit:
		log.Log.Debugf("binary %s not found in PATH %v", name, lookupErr)
		managed, err := resolveManagedBinPath(bins, name, func(b *config.Binary) bool {
			return binfs.SameCommand(filepath.Base(b.Path), name)
		})
		if managed != "" || err != nil {
			return managed, err
		}
	}

	alias, err := findManagedBinByAlias(bins, name)
	if alias != "" || err != nil {
		return alias, err
	}
	if lookupErr != nil {
		return "", lookupErr
	}
	return "", fmt.Errorf("binary path %s is %w", found, errNotManaged)
}

// managedBinaryAt returns the managed binary installed at a destination the
// user typed, or nil.
func managedBinaryAt(bins map[string]*config.Binary, destination string) *config.Binary {
	absolute, err := absExpandedPath(destination)
	if err != nil {
		return nil
	}
	for _, path := range slices.Sorted(maps.Keys(bins)) {
		if trackedAt(absolute)(bins[path]) {
			return bins[path]
		}
	}
	return nil
}

func trackedAt(path string) func(*config.Binary) bool {
	return func(b *config.Binary) bool {
		return sameExecutablePath(b.ExpandedPath(), path)
	}
}

func isNotFound(err error) bool {
	return errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist)
}

// resolveManagedBinPath returns the key of the one managed binary matching,
// or "" when none does. A configuration can contain more than one entry with
// the same command name, so never depend on map iteration order.
func resolveManagedBinPath(bins map[string]*config.Binary, input string, matches func(*config.Binary) bool) (string, error) {
	var found []string
	for key, bin := range bins {
		if matches(bin) {
			found = append(found, key)
		}
	}

	switch len(found) {
	case 0:
		return "", nil
	case 1:
		return found[0], nil
	}

	slices.Sort(found)
	return "", fmt.Errorf("binary %q is ambiguous; matching managed paths: %s", input, strings.Join(found, ", "))
}

// findManagedBinByAlias matches a bare name against stored remote names and
// DMG app bundle names.
func findManagedBinByAlias(bins map[string]*config.Binary, input string) (string, error) {
	target := strings.TrimSpace(input)
	if target == "" || isExplicitTargetPath(input) {
		return "", nil
	}

	return resolveManagedBinPath(bins, input, func(bin *config.Binary) bool {
		return strings.EqualFold(bin.RemoteName, target) || strings.EqualFold(systempackage.TrimAppSuffix(bin.AppBundle), target)
	})
}

// resolveManagedBinSuggestion offers a managed binary whose name starts with
// input. Exactly one candidate is confirmed interactively; otherwise the
// candidates are listed in a not-found error.
func resolveManagedBinSuggestion(bins map[string]*config.Binary, input string) (string, error) {
	if isExplicitTargetPath(input) {
		return "", nil
	}

	type candidate struct{ name, path string }
	var candidates []candidate
	target := strings.ToLower(input)
	for _, bin := range bins {
		bundle := systempackage.TrimAppSuffix(bin.AppBundle)
		base := filepath.Base(bin.Path)
		switch {
		case strings.EqualFold(bundle, input):
			candidates = append(candidates, candidate{bundle, bin.Path})
		case strings.HasPrefix(strings.ToLower(bin.RemoteName), target):
			candidates = append(candidates, candidate{bin.RemoteName, bin.Path})
		case strings.HasPrefix(strings.ToLower(base), target):
			candidates = append(candidates, candidate{base, bin.Path})
		}
	}

	if len(candidates) == 0 {
		return "", nil
	}

	slices.SortFunc(candidates, func(a, b candidate) int {
		return cmp.Or(strings.Compare(a.name, b.name), strings.Compare(a.path, b.path))
	})

	if len(candidates) == 1 {
		suggested := candidates[0]
		if isPromptInteractive() {
			if err := confirmPrompt(fmt.Sprintf("Did you mean %q?", suggested.name)); err != nil {
				return "", err
			}
			return suggested.path, nil
		}

		return "", fmt.Errorf("%w: binary %q not found in configuration; did you mean %q?", exec.ErrNotFound, input, suggested.name)
	}

	names := make([]string, len(candidates))
	for i, c := range candidates {
		names[i] = c.name
	}
	return "", fmt.Errorf("%w: binary %q not found in configuration; multiple matches: %s", exec.ErrNotFound, input, strings.Join(names, ", "))
}

// resolveBinsToProcess returns the binaries named by args, or every managed
// binary when there are none. A name that is not found anywhere is offered a
// did-you-mean suggestion.
func resolveBinsToProcess(allBins map[string]*config.Binary, args []string) (map[string]*config.Binary, error) {
	if len(args) == 0 {
		return allBins, nil
	}

	bins := map[string]*config.Binary{}
	for _, a := range args {
		path, err := lookupManagedBinary(allBins, a)
		if isNotFound(err) {
			suggested, suggestErr := resolveManagedBinSuggestion(allBins, a)
			if suggestErr != nil {
				return nil, suggestErr
			}
			if suggested == "" {
				return nil, err
			}
			path, err = suggested, nil
		}
		if err != nil {
			return nil, err
		}

		bins[path] = allBins[path]
	}
	return bins, nil
}
