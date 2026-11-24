package cmd

import (
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/aaronflorey/bin/pkg/config"
	"github.com/aaronflorey/bin/pkg/prompt"
	"github.com/aaronflorey/bin/pkg/providers"
	"github.com/caarlos0/log"
	"github.com/fatih/color"
	"github.com/hashicorp/go-version"
	"github.com/spf13/cobra"
)

type updateCmd struct {
	cmd         *cobra.Command
	opts        updateOpts
	selectItems updateSelectionFunc
}

// errSomeUpdatesFailed exits with code 4 after failures were reported.
var errSomeUpdatesFailed = wrapErrorWithCode(errors.New("some updates failed"), 4)

type updateSelectionFunc func([]availableUpdate) ([]availableUpdate, error)

type updateOpts struct {
	yesToUpdate     bool
	dryRun          bool
	all             bool
	autoSelect      string
	parallelism     int
	skipPathCheck   bool
	continueOnError bool
}

func newUpdateCmd() *updateCmd {
	root := &updateCmd{selectItems: selectUpdatesForInteractiveSession}
	cmd := &cobra.Command{
		Use:           "update [binary_path]",
		Aliases:       []string{"u"},
		Short:         "Updates one or multiple binaries managed by bin",
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg := config.Get()
			binsToProcess, explicitVersion, err := resolveUpdateTargets(cfg.Bins, args)
			if err != nil {
				return err
			}
			if root.opts.autoSelect != "" && len(binsToProcess) != 1 {
				return fmt.Errorf("--select requires exactly one update target")
			}
			binsToProcess, err = reconcileMiseTakeovers(binsToProcess, root.opts.dryRun)
			if err != nil {
				return err
			}
			if len(binsToProcess) == 0 {
				return nil
			}

			var updates []availableUpdate
			updateFailures := map[*config.Binary]error{}
			alreadyReportedFailures := map[*config.Binary]bool{}
			for _, path := range slices.Sorted(maps.Keys(binsToProcess)) {
				binary := binsToProcess[path]
				if err := checkDirectBinaryResolved(path, binary); err != nil {
					if !root.opts.continueOnError {
						return err
					}
					updateFailures[binary] = wrapUpdateFailure(binary, err)
					delete(binsToProcess, path)
				}
			}

			if explicitVersion != "" {
				updates = collectExplicitVersionUpdates(binsToProcess, explicitVersion)
			} else {
				var discoveryFailures map[*config.Binary]error
				updates, discoveryFailures, err = collectAvailableUpdates(binsToProcess, root.opts.continueOnError, root.opts.parallelism)
				if err != nil {
					return err
				}
				maps.Copy(updateFailures, discoveryFailures)
			}

			if len(args) == 0 && explicitVersion == "" && !root.opts.yesToUpdate && !root.opts.dryRun && len(updates) > 0 {
				updates, err = root.selectItems(updates)
				if err != nil {
					return err
				}
				if len(updates) == 0 {
					warnFailures(updateFailures, nil)
					log.Infof("No binaries selected for update")
					if len(updateFailures) > 0 {
						return errSomeUpdatesFailed
					}
					return nil
				}
			}

			if len(updates) == 0 && len(updateFailures) == 0 {
				log.Infof("All binaries are up to date")
				return nil
			}
			if len(updates) == 0 {
				warnFailures(updateFailures, nil)
				return errSomeUpdatesFailed
			}

			for _, update := range updates {
				log.Info(formatUpdateLine(update))
			}

			if root.opts.dryRun {
				return wrapErrorWithCode(fmt.Errorf("Updates found, exit (dry-run mode)."), 3)
			}

			if !root.opts.yesToUpdate {
				if !isPromptInteractive() {
					return fmt.Errorf("update requires --yes or --dry-run in non-interactive mode")
				}

				warnFailures(updateFailures, nil)
				for b := range updateFailures {
					alreadyReportedFailures[b] = true
				}

				if err := confirmPrompt("Do you want to continue?"); err != nil {
					return err
				}
			}

			if err := config.RunHooks(config.PreUpdate); err != nil {
				return err
			}

			for _, update := range updates {
				b := update.binary
				res, err := root.applyUpdate(update)
				if err != nil {
					if root.opts.continueOnError {
						updateFailures[b] = err
						continue
					}
					return err
				}

				log.Infof("Done updating %s to %s", b.ExpandedPath(), color.GreenString(res.Version))
			}
			warnFailures(updateFailures, alreadyReportedFailures)

			if err := config.RunHooks(config.PostUpdate); err != nil {
				return err
			}

			if len(updateFailures) > 0 {
				return errSomeUpdatesFailed
			}

			return nil
		},
	}

	root.cmd = cmd
	enableSpinner(root.cmd)
	root.cmd.Flags().BoolVarP(&root.opts.dryRun, "dry-run", "", false, "Only show status, don't prompt for update")
	root.cmd.Flags().BoolVarP(&root.opts.yesToUpdate, "yes", "y", false, "Assume yes to update prompt")
	root.cmd.Flags().BoolVarP(&root.opts.all, "all", "a", false, "Show all possible download options (skip scoring & filtering)")
	root.cmd.Flags().StringVarP(&root.opts.autoSelect, "select", "s", "", "Select one release asset for a single update target")
	root.cmd.Flags().IntVarP(&root.opts.parallelism, "parallelism", "p", defaultUpdateParallelism, "Maximum number of binaries to check for updates concurrently")
	root.cmd.Flags().BoolVarP(&root.opts.skipPathCheck, "skip-path-check", "", false, "Skips path checking when looking into packages")
	root.cmd.Flags().BoolVarP(&root.opts.continueOnError, "continue-on-error", "c", true, "Continues to update next package if an error is encountered")
	return root
}

// applyUpdate installs one discovered update. Its errors name the binary.
func (root *updateCmd) applyUpdate(update availableUpdate) (*installResult, error) {
	b := update.binary
	fetchOpts := providers.FetchOpts{
		All:           root.opts.all,
		AutoSelect:    root.opts.autoSelect,
		SkipPathCheck: root.opts.skipPathCheck,
		Version:       update.release.Version,
	}
	if err := applyStoredFetch(b, &fetchOpts); err != nil {
		return nil, wrapUpdateFailure(b, err)
	}

	res, err := reinstallStored(b, storedInstallParams(b, update.release.URL, fetchOpts))
	if err != nil {
		if b.IsSystemPackage() && isCompatibilityError(err) {
			err = fmt.Errorf("latest release no longer exposes a compatible %s package: %w", b.PackageType, err)
		}
		return nil, wrapUpdateFailure(b, err)
	}
	return res, nil
}

func wrapUpdateFailure(b *config.Binary, err error) error {
	return fmt.Errorf("update failed for %s: %w", b.Path, err)
}

func warnFailures(failures map[*config.Binary]error, reported map[*config.Binary]bool) {
	for b, err := range failures {
		if !reported[b] {
			log.Warnf("%v", err)
		}
	}
}

// formatUpdateLine renders "path old -> new (url)" for update and outdated.
func formatUpdateLine(update availableUpdate) string {
	return fmt.Sprintf(
		"%s %s -> %s (%s)",
		update.binary.Path,
		color.YellowString(update.binary.Version),
		color.GreenString(update.release.Version),
		update.release.URL,
	)
}

// isNewerVersion reports whether candidate should replace current. Versions
// that do not parse as semantic versions are compared as opaque strings, so
// any different value counts as newer.
func isNewerVersion(current, candidate string) bool {
	if current == candidate {
		return false
	}

	currentVersion, currentErr := version.NewVersion(current)
	candidateVersion, candidateErr := version.NewVersion(candidate)
	if currentErr != nil || candidateErr != nil {
		return true
	}
	return candidateVersion.GreaterThan(currentVersion)
}

// getLatestVersion returns the release a binary should update to, or nil when
// it is current, its lane has no release, or the newest release is younger
// than its minimum age.
func getLatestVersion(b *config.Binary, p providers.Provider) (*providers.ReleaseInfo, error) {
	log.Debugf("Checking updates for %s", b.Path)
	releaseInfo, err := providers.LatestInLane(p, storedLane(b))
	if errors.Is(err, providers.ErrNoReleaseInLane) {
		log.Debugf("No release in the lane of %s: %v", b.Path, err)
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("Error checking updates for %s, %w", b.Path, err)
	}

	if err := ensureReleaseAge(p.GetID(), releaseInfo.Version, releaseInfo.PublishedAt, b.MinAgeDays); err != nil {
		if errors.Is(err, errReleaseTooNew) {
			log.Infof("Skipping %s update to %s because it is newer than the configured %d day minimum age", b.Path, releaseInfo.Version, b.MinAgeDays)
			return nil, nil
		}
		return nil, fmt.Errorf("Error checking updates for %s, %w", b.Path, err)
	}

	if !isNewerVersion(b.Version, releaseInfo.Version) {
		return nil, nil
	}

	log.Debugf("Found new version %s for %s at %s", releaseInfo.Version, b.Path, releaseInfo.URL)
	return releaseInfo, nil
}

func resolveUpdateTargets(allBins map[string]*config.Binary, args []string) (map[string]*config.Binary, string, error) {
	if len(args) != 1 || !providers.LooksLikeURL(args[0]) {
		bins, err := resolveBinsToProcess(allBins, args)
		return bins, "", err
	}

	resolved := resolveFetchRequest(args[0], "", providers.FetchOpts{})

	bins := map[string]*config.Binary{}
	for path, b := range allBins {
		if b.URL == resolved.url || b.URL == args[0] {
			bins[path] = b
		}
	}
	if len(bins) == 0 {
		return nil, "", fmt.Errorf("binary with url %q not found in configuration", args[0])
	}

	return bins, resolved.requestedVersion, nil
}

func collectExplicitVersionUpdates(bins map[string]*config.Binary, explicitVersion string) []availableUpdate {
	updates := []availableUpdate{}
	for _, p := range slices.Sorted(maps.Keys(bins)) {
		b := bins[p]
		if !isNewerVersion(b.Version, explicitVersion) {
			continue
		}

		updates = append(updates, availableUpdate{
			binary:  b,
			release: &providers.ReleaseInfo{Version: explicitVersion, URL: b.URL},
		})
	}

	return updates
}

func selectUpdatesForInteractiveSession(updates []availableUpdate) ([]availableUpdate, error) {
	if len(updates) == 0 || !isPromptInteractive() {
		return updates, nil
	}

	options := make([]prompt.MultiSelectOption, 0, len(updates))
	for _, update := range updates {
		options = append(options, prompt.MultiSelectOption{
			Value: update.binary.Path,
			Label: fmt.Sprintf("%s (%s -> %s)", update.binary.Path, update.binary.Version, update.release.Version),
		})
	}

	selectedPaths, err := selectMultiplePrompt("Select binaries to update", options)
	if err != nil {
		return nil, err
	}

	return slices.DeleteFunc(updates, func(update availableUpdate) bool {
		return !slices.Contains(selectedPaths, update.binary.Path)
	}), nil
}
