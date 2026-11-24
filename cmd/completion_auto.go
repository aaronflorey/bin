package cmd

import (
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/aaronflorey/bin/pkg/binfs"
	"github.com/aaronflorey/bin/pkg/completion"
	"github.com/aaronflorey/bin/pkg/config"
	"github.com/aaronflorey/bin/pkg/providers"
	"github.com/caarlos0/log"
)

// automaticCompletionFetchRequest returns the one bundled script request that
// can be made while fetching this artifact. A fresh artifact's executable name
// is unavailable until after Fetch, so the request uses the intended installed
// command. Bundled publication is skipped unless that command and the fetched
// executable both match the installed executable; native fallback only needs
// the fetched executable to match.
func automaticCompletionFetchRequest(opts installParams, destination string, existing *config.Binary) (string, string) {
	shell := selectedAutomaticCompletionShell(opts.CompletionShell, existing)
	if shell == "" {
		return "", ""
	}

	command := knownInstallCommand(opts, destination)
	if command == "" {
		command = completionCommandFromURL(opts.URL)
	}
	if _, err := completion.Filename(shell, command); err != nil {
		return "", ""
	}
	return shell, command
}

func selectedAutomaticCompletionShell(requested *string, existing *config.Binary) string {
	if requested != nil {
		return *requested
	}
	if existing != nil && existing.CompletionShell != nil {
		return *existing.CompletionShell
	}
	return ""
}

// knownInstallCommand names the command a destination installs, when the
// destination is a file rather than a directory to place the logical name in.
func knownInstallCommand(opts installParams, destination string) string {
	if opts.Path != "" {
		if !opts.ResolvePath {
			return filepath.Base(destination)
		}
		if info, err := os.Stat(destination); err == nil && !info.IsDir() {
			return filepath.Base(destination)
		}
	}
	return opts.LogicalName
}

func completionCommandFromURL(source string) string {
	parsed, err := url.Parse(source)
	if err != nil {
		return ""
	}
	return filepath.Base(strings.TrimSuffix(parsed.Path, "/"))
}

// refreshAutomaticCompletion is deliberately best-effort. It runs only after
// the executable and its managed record have committed, so a completion
// failure can never affect the binary lifecycle result.
func refreshAutomaticCompletion(configPath string, fetched *providers.File, requestedCommand string) {
	binary, err := config.GetBinary(configPath)
	if err == nil && binary == nil {
		err = errors.New("binary is not managed")
	}
	if err != nil {
		log.Warnf("Could not load completion metadata for %s: %v", configPath, err)
		return
	}
	if binary.CompletionShell == nil || *binary.CompletionShell == "" {
		return
	}

	shell := *binary.CompletionShell
	command := completion.Command(binary)
	if fetched == nil || !binfs.SameCommand(fetched.Name, command) {
		log.Debugf("Skipping automatic completion for renamed command %q", command)
		return
	}

	var bundled completion.BundledSource
	switch {
	case len(fetched.BundledCompletion) == 0:
	case binfs.SameCommand(requestedCommand, command):
		bundled = func() ([]byte, error) { return fetched.BundledCompletion, nil }
	default:
		log.Debugf("Skipping bundled completion requested for %q because installed command is %q", requestedCommand, command)
	}
	if _, err := completion.Install(configPath, shell, bundled, nil); err != nil {
		log.Warnf("Could not refresh %s completion for %s: %v", shell, command, err)
	}
}
