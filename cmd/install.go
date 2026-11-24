package cmd

import (
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/aaronflorey/bin/pkg/completion"
	"github.com/aaronflorey/bin/pkg/config"
	"github.com/aaronflorey/bin/pkg/prompt"
	"github.com/aaronflorey/bin/pkg/providers"
	"github.com/aaronflorey/bin/pkg/systempackage"
	"github.com/caarlos0/log"
	"github.com/spf13/cobra"
)

type installCmd struct {
	cmd  *cobra.Command
	opts installOpts
}

type installOpts struct {
	force               bool
	newInstall          bool
	provider            string
	all                 bool
	autoSelect          string
	minAgeDays          int
	pin                 bool
	systemPackage       bool
	preferSystemPackage bool
	packageType         string
	nonInteractive      bool
	completions         string
	completionShell     *string
}

type installTarget struct {
	url  string
	path string
}

func newInstallCmd() *installCmd {
	root := &installCmd{}
	cmd := &cobra.Command{
		Use:           "install <url> [name | path] | <url>...",
		Aliases:       []string{"i"},
		Short:         "Installs the specified binary from a url",
		SilenceUsage:  true,
		SilenceErrors: true,
		Args:          cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if cmd.Flags().Changed("min-age-days") && root.opts.minAgeDays <= 0 {
				return fmt.Errorf("--min-age-days must be a positive integer")
			}
			if root.opts.packageType != "" {
				if !systempackage.IsKnownType(root.opts.packageType) {
					return fmt.Errorf("unsupported --package-type %q", root.opts.packageType)
				}
				root.opts.packageType = systempackage.NormalizeType(root.opts.packageType)
			}
			completionShell, err := selectedCompletionShell(root.opts.completions, cmd.Flags().Changed("completions"))
			if err != nil {
				return err
			}
			root.opts.completionShell = completionShell

			targets, err := parseInstallTargets(args, root.opts.systemPackage)
			if err != nil {
				return err
			}
			if !root.opts.systemPackage {
				if err := ensureInstallTargetsResolved(targets, root.opts.provider); err != nil {
					return err
				}
			}

			if err := config.RunHooks(config.PreInstall); err != nil {
				return err
			}

			for _, target := range targets {
				if err := root.installTarget(cmd, target); err != nil {
					return err
				}
			}

			return config.RunHooks(config.PostInstall)
		},
	}

	root.cmd = cmd
	enableSpinner(root.cmd)
	root.cmd.Flags().BoolVarP(&root.opts.force, "force", "f", false, "Force the installation even if the file already exists")
	root.cmd.Flags().BoolVar(&root.opts.newInstall, "new", false, "Select a new package from the source instead of updating an existing entry")
	root.cmd.Flags().BoolVarP(&root.opts.all, "all", "a", false, "Show all compatible download options (skip product scoring)")
	root.cmd.Flags().StringVarP(&root.opts.provider, "provider", "p", "", "Forces to use a specific provider")
	root.cmd.Flags().StringVarP(&root.opts.autoSelect, "select", "s", "", "Auto select installation file (skips interactive prompt)")
	root.cmd.Flags().IntVar(&root.opts.minAgeDays, "min-age-days", 0, "Require the selected release to be at least this many days old")
	root.cmd.Flags().BoolVar(&root.opts.pin, "pin", false, "Pin installed version without prompting")
	root.cmd.Flags().BoolVar(&root.opts.systemPackage, "system-package", false, "Install from compatible system package artifacts (deb, rpm, apk, flatpak, dmg on macOS)")
	root.cmd.Flags().BoolVar(&root.opts.preferSystemPackage, "prefer-system-package", false, "Prefer compatible system package artifacts before direct binaries when installing")
	root.cmd.Flags().StringVar(&root.opts.packageType, "package-type", "", "Restrict system package selection to a specific type (deb, rpm, apk, flatpak, dmg)")
	root.cmd.Flags().BoolVar(&root.opts.nonInteractive, "non-interactive", false, "Disable prompts and fail on ambiguous choices")
	root.cmd.Flags().StringVar(&root.opts.completions, "completions", "off", "Automatically refresh completions for bash, zsh, fish, or off")
	return root
}

func selectedCompletionShell(value string, changed bool) (*string, error) {
	if !changed {
		return nil, nil
	}
	if value == "off" {
		disabled := ""
		return &disabled, nil
	}
	if err := completion.ValidateShell(value); err != nil {
		return nil, fmt.Errorf("unsupported --completions %q", value)
	}
	return &value, nil
}

// ensureInstallTargetsResolved refuses to install over a binary whose earlier
// publication is still awaiting recovery.
func ensureInstallTargetsResolved(targets []installTarget, forcedProvider string) error {
	bins, unresolved := config.Get().Bins, config.Get().UnresolvedTransactions
	for _, target := range targets {
		destination, err := explicitInstallDestination(target)
		if err != nil {
			return err
		}
		if destination != "" {
			for path, transaction := range unresolved {
				if sameInstallDestination(destination, path, transaction.DestinationPath) {
					if err := config.CheckBinaryResolved(path); err != nil {
						return err
					}
				}
			}
		}

		request := resolveFetchRequest(target.url, forcedProvider, providers.FetchOpts{})
		for _, path := range slices.Sorted(maps.Keys(bins)) {
			binary := bins[path]
			if binary.URL != request.url || (forcedProvider != "" && binary.Provider != forcedProvider) {
				continue
			}
			if err := checkDirectBinaryResolved(path, binary); err != nil {
				return err
			}
		}
		for path, transaction := range unresolved {
			if transaction.Intended == nil || transaction.Intended.URL != request.url {
				continue
			}
			if forcedProvider != "" && transaction.Intended.Provider != forcedProvider {
				continue
			}
			if err := config.CheckBinaryResolved(path); err != nil {
				return err
			}
		}
	}
	return nil
}

// installDestinationPath places a bare name inside the default install
// directory; an explicit path is used as given.
func installDestinationPath(defaultPath, requested string) string {
	switch {
	case requested == "":
		return defaultPath
	case isExplicitInstallDestination(requested):
		return requested
	default:
		return filepath.Join(defaultPath, requested)
	}
}

// explicitInstallDestination returns the absolute destination the user asked
// for, or "" when the target names none.
func explicitInstallDestination(target installTarget) (string, error) {
	if target.path == "" {
		return "", nil
	}
	return absExpandedPath(installDestinationPath(config.Get().DefaultPath, target.path))
}

func sameInstallDestination(destination, configPath, transactionDestination string) bool {
	for _, candidate := range []string{configPath, transactionDestination} {
		if candidate == "" {
			continue
		}
		if sameExecutablePath(config.ExpandStoredPath(candidate), destination) {
			return true
		}
	}
	return false
}

func (root *installCmd) installTarget(cmd *cobra.Command, target installTarget) error {
	log.Debugf("Preparing install target url=%q path=%q", target.url, target.path)

	resolved := resolveFetchRequest(target.url, root.opts.provider, providers.FetchOpts{
		All:            root.opts.all,
		AutoSelect:     root.opts.autoSelect,
		PackageType:    root.opts.packageType,
		NonInteractive: root.opts.nonInteractive,
	})
	log.Debugf("Resolved install request %q to %q (requested version=%q)", target.url, resolved.url, resolved.requestedVersion)

	pinVersion, err := root.shouldPin(resolved)
	if err != nil {
		return err
	}

	resolvedPath := ""
	if !root.opts.systemPackage {
		resolvedPath = installDestinationPath(config.Get().DefaultPath, target.path)
	}
	log.Debugf("Install target %q resolved to path %q (system-package=%t)", resolved.url, resolvedPath, root.opts.systemPackage)

	if resolved.requestedVersion == "" {
		prefix, err := discoverReleasePrefix(resolved, root.opts.provider, root.opts.nonInteractive)
		if err != nil {
			return err
		}
		if prefix != "" {
			resolved.fetchOpts.ReleaseTagPrefix = prefix
		}
	}

	var minAgeDays *int
	if cmd.Flags().Changed("min-age-days") {
		minAgeDays = &root.opts.minAgeDays
	}
	request := installRequest{target: target, resolved: resolved, resolvedPath: resolvedPath, pin: pinVersion, minAgeDays: minAgeDays}

	var existing *config.Binary
	if !root.opts.newInstall {
		existing = existingBinaryForInstall(config.Get().Bins, resolved.url, root.opts.provider, resolvedPath, resolved.fetchOpts.ReleaseTagPrefix)
	}
	if existing != nil {
		return root.updateExisting(request, existing)
	}
	return root.installNew(request)
}

// installRequest is one install target after URL, destination, release lane
// and pin decisions are made.
type installRequest struct {
	target       installTarget
	resolved     *resolvedFetchRequest
	resolvedPath string
	pin          bool
	minAgeDays   *int
}

// shouldPin reports whether the installed version is pinned: when --pin is
// given, or when the user confirms pinning the version of a release URL.
func (root *installCmd) shouldPin(resolved *resolvedFetchRequest) (bool, error) {
	if root.opts.pin {
		return true, nil
	}
	if resolved.requestedVersion == "" {
		return false, nil
	}
	if root.opts.nonInteractive {
		log.Debugf("Skipping pin prompt for %s in non-interactive mode", resolved.requestedVersion)
		return false, nil
	}
	if !isPromptInteractive() {
		return false, nil
	}

	err := confirmPrompt(fmt.Sprintf("Detected release URL for version %s. Do you want to pin this version?", resolved.requestedVersion))
	if errors.Is(err, prompt.ErrAborted) {
		return false, nil
	}
	return err == nil, err
}

// discoverReleasePrefix picks the release lane to install from the lanes the
// source publishes. It returns "" when lane discovery found nothing.
func discoverReleasePrefix(resolved *resolvedFetchRequest, forcedProvider string, nonInteractive bool) (string, error) {
	options, err := discoverInstallableReleasePrefixes(resolved.url, forcedProvider, resolved.fetchOpts)
	if err != nil {
		return "", err
	}
	if len(options) == 0 {
		return "", nil
	}
	return selectReleasePrefix(options, nonInteractive)
}

// updateExisting reinstalls the managed binary this request resolved to.
func (root *installCmd) updateExisting(request installRequest, existing *config.Binary) error {
	resolved := request.resolved
	log.Debugf("Found existing managed binary for %q at %s", resolved.url, existing.Path)
	log.Infof("Binary already exists in config (%s). Updating it instead", existing.Path)

	fetchOpts := resolved.fetchOpts
	requestedReleaseTagPrefix := fetchOpts.ReleaseTagPrefix
	if err := applyStoredFetch(existing, &fetchOpts); err != nil {
		return err
	}
	// Preserve stored asset metadata, but let an explicit release URL or a
	// lane discovered for this install request select the release lane.
	if strings.TrimSpace(requestedReleaseTagPrefix) != "" {
		fetchOpts.ReleaseTagPrefix = requestedReleaseTagPrefix
	}

	opts := storedInstallParams(existing, resolved.url, fetchOpts)
	opts.Provider = root.opts.provider
	opts.AllowProviderFallback = false
	opts.Pinned = request.pin
	opts.MinAgeDays = request.minAgeDays
	opts.CompletionShell = root.opts.completionShell
	if root.opts.systemPackage {
		opts.FetchOpts.PackageName = request.target.path
		opts.RequestedAppBundle = request.target.path
		logSystemPackageSelected(opts.FetchOpts.PackageType, request.target.path)
	}

	res, err := reinstallStored(existing, opts)
	if err != nil {
		log.WithError(err).Debugf("Failed to update existing install for %q", resolved.url)
		return err
	}

	log.Infof("Done updating %s %s", res.Name, res.Version)
	return nil
}

// installNew installs a source that has no managed entry yet, trying each
// install mode in order and falling back only on compatibility failures.
func (root *installCmd) installNew(request installRequest) error {
	target, resolved := request.target, request.resolved
	modes := requestedInstallModes(root.opts.systemPackage, root.opts.preferSystemPackage, target.path)
	for idx, mode := range modes {
		strategy := lifecycleForMode(mode)
		fetchOpts := resolved.fetchOpts
		strategy.applyRequestFetch(target.path, &fetchOpts)

		requestedAppBundle := ""
		if mode == config.InstallModeSystemPackage {
			logSystemPackageSelected(fetchOpts.PackageType, target.path)
			requestedAppBundle = target.path
		}

		directBinary := mode == config.InstallModeBinary
		attemptPath := ""
		if directBinary {
			attemptPath = request.resolvedPath
		}
		log.Debugf("Attempting %q install for %q (path=%q, provider=%q, packageType=%q, release-prefix=%q)", mode, resolved.url, attemptPath, root.opts.provider, fetchOpts.PackageType, fetchOpts.ReleaseTagPrefix)

		res, err := strategy.install(installParams{
			URL:                resolved.url,
			Provider:           root.opts.provider,
			Path:               attemptPath,
			Force:              root.opts.force,
			Pinned:             request.pin,
			MinAgeDays:         request.minAgeDays,
			FetchOpts:          fetchOpts,
			ResolvePath:        directBinary,
			LogicalName:        requestedLogicalName(target.path),
			RequestedAppBundle: requestedAppBundle,
			CompletionShell:    root.opts.completionShell,
		})
		if err == nil {
			log.Infof("Done installing %s %s", res.Name, res.Version)
			return nil
		}
		log.WithError(err).Debugf("Install mode %q failed for %q", mode, resolved.url)
		if idx == len(modes)-1 || !isCompatibilityError(err) {
			return err
		}
		log.Warnf("Install mode %q did not yield a compatible asset for %s, trying %q", mode, resolved.url, modes[idx+1])
	}
	return nil
}

func requestedLogicalName(requestedPath string) string {
	if requestedPath == "" {
		return ""
	}
	return filepath.Base(requestedPath)
}

func parseInstallTargets(args []string, systemPackage bool) ([]installTarget, error) {
	if len(args) == 1 {
		return []installTarget{{url: args[0]}}, nil
	}

	if len(args) == 2 && !providers.LooksLikeURL(args[1]) {
		if systemPackage && systemPackagePathLooksExplicit(args[1]) {
			return nil, fmt.Errorf("--system-package does not accept filesystem paths; optional second argument must be a command name")
		}
		return []installTarget{{url: args[0], path: args[1]}}, nil
	}

	targets := make([]installTarget, 0, len(args))
	for _, arg := range args {
		if !providers.LooksLikeURL(arg) {
			return nil, fmt.Errorf("when installing multiple binaries, all arguments must be URLs; got %q", arg)
		}
		targets = append(targets, installTarget{url: arg})
	}

	return targets, nil
}

func existingBinaryForInstall(bins map[string]*config.Binary, normalizedURL, forcedProvider, requestedPath, requestedReleaseTagPrefix string) *config.Binary {
	if requestedPath != "" {
		if b := managedBinaryAt(bins, requestedPath); b != nil {
			return b
		}
	}

	var matched *config.Binary
	for _, b := range bins {
		if b.URL != normalizedURL {
			continue
		}
		if forcedProvider != "" && b.Provider != forcedProvider {
			continue
		}
		effectiveStoredPrefix := storedLane(b)
		if strings.TrimSpace(requestedReleaseTagPrefix) != strings.TrimSpace(effectiveStoredPrefix) {
			continue
		}
		if matched != nil {
			return nil
		}
		matched = b
	}

	return matched
}
