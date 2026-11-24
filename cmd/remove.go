package cmd

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/aaronflorey/bin/pkg/binfs"
	"github.com/aaronflorey/bin/pkg/completion"
	"github.com/aaronflorey/bin/pkg/config"
	"github.com/aaronflorey/bin/pkg/prompt"
	"github.com/aaronflorey/bin/pkg/providers"
	"github.com/caarlos0/log"
	"github.com/spf13/cobra"
)

type removeCmd struct {
	cmd           *cobra.Command
	yes           bool
	selectTargets func(string, []prompt.MultiSelectOption) ([]string, error)
}

type removeTarget struct {
	configPath string
	deletePath string
	binary     *config.Binary
}

func newRemoveCmd() *removeCmd {
	root := &removeCmd{selectTargets: prompt.SelectMultiple}
	cmd := &cobra.Command{
		Use:           "remove [<name> | <paths...>]",
		Aliases:       []string{"rm", "r", "uninstall"},
		Short:         "Removes binaries managed by bin",
		SilenceUsage:  true,
		Args:          cobra.ArbitraryArgs,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			targets, err := root.resolveTargets(cmd, config.Get().Bins, args)
			if err != nil {
				return err
			}

			if len(targets) == 0 {
				return nil
			}
			selected := make(map[string]*config.Binary, len(targets))
			for _, target := range targets {
				selected[target.configPath] = target.binary
			}
			selected, err = reconcileMiseTakeovers(selected, false)
			if err != nil {
				return err
			}
			targets = slices.DeleteFunc(targets, func(target removeTarget) bool {
				_, ok := selected[target.configPath]
				return !ok
			})
			if len(targets) == 0 {
				return nil
			}
			if err := ensureDirectBinariesResolved(selected); err != nil {
				return err
			}

			if err := config.RunHooks(config.PreRemove); err != nil {
				return err
			}

			for _, target := range targets {
				if target.binary.IsSystemPackage() {
					if err := root.removeSystemPackage(target); err != nil {
						return err
					}
					continue
				}
				if err := root.removeDirectBinary(target); err != nil {
					return err
				}
			}

			return config.RunHooks(config.PostRemove)
		},
	}

	root.cmd = cmd
	root.cmd.Flags().BoolVarP(&root.yes, "yes", "y", false, "Assume yes for system package uninstall confirmation")
	enableSpinner(root.cmd)
	return root
}

func (root *removeCmd) removeSystemPackage(target removeTarget) error {
	if !root.yes {
		if !isPromptInteractive() {
			return fmt.Errorf("system-package removal requires --yes in non-interactive mode")
		}
		if err := confirmPrompt(fmt.Sprintf("Uninstall system package backing %s?", target.binary.Path)); err != nil {
			return err
		}
	}

	if err := uninstallSystemPackage(target.binary); err != nil {
		return err
	}
	return config.RemoveBinariesLocked([]string{target.configPath}, nil)
}

func (root *removeCmd) removeDirectBinary(target removeTarget) error {
	if providers.NeedsCleanup(target.binary.URL, target.binary.Provider) {
		p, err := newProvider(target.binary.URL, target.binary.Provider)
		if err != nil {
			log.Warnf("could not initialize provider cleanup for %s: %v", target.binary.Path, err)
		} else if cleaner, ok := p.(providers.CleanupProvider); ok {
			if err := cleaner.Cleanup(&providers.CleanupOpts{Version: target.binary.Version}); err != nil {
				return fmt.Errorf("cleanup failed for %s: %w", target.binary.Path, err)
			}
		}
	}

	if err := binfs.New(false).Remove(target.deletePath); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("error removing path %s: %w", target.deletePath, err)
	}

	return config.RemoveBinariesLocked([]string{target.configPath}, completion.Cleanup)
}

func (root *removeCmd) resolveTargets(cmd *cobra.Command, bins map[string]*config.Binary, args []string) ([]removeTarget, error) {
	if len(args) == 0 {
		if len(bins) == 0 {
			return nil, nil
		}

		if !isPromptInteractive() {
			return nil, fmt.Errorf("remove without arguments requires an interactive terminal")
		}

		selected, err := root.selectTargets("Select binaries to remove", makeRemoveSelectionOptions(bins))
		if err != nil {
			return nil, err
		}

		return removeTargetsForPaths(bins, selected), nil
	}

	// Unlike update, an argument that is not found or not managed is skipped
	// with a warning, so one typo does not stop the rest from being removed.
	var selected []string
	for _, arg := range args {
		path, err := lookupManagedBinary(bins, arg)
		switch {
		case errors.Is(err, errNotManaged):
			fmt.Fprintf(cmd.ErrOrStderr(), "binary %s is not managed by bin, skipping\n", arg)
		case isNotFound(err):
			fmt.Fprintf(cmd.ErrOrStderr(), "binary %s not found in PATH, skipping\n", arg)
		case err != nil:
			return nil, err
		default:
			selected = append(selected, path)
		}
	}

	return removeTargetsForPaths(bins, selected), nil
}

func makeRemoveSelectionOptions(bins map[string]*config.Binary) []prompt.MultiSelectOption {
	options := make([]prompt.MultiSelectOption, 0, len(bins))
	for _, p := range slices.Sorted(maps.Keys(bins)) {
		b := bins[p]
		expanded := b.ExpandedPath()
		label := fmt.Sprintf("%s (%s)", filepath.Base(expanded), expanded)
		if b.IsSystemPackage() {
			label += " [system-package]"
		}

		options = append(options, prompt.MultiSelectOption{Label: label, Value: p})
	}

	return options
}

// removeTargetsForPaths returns one target per distinct managed config path,
// in the order given.
func removeTargetsForPaths(bins map[string]*config.Binary, configPaths []string) []removeTarget {
	targets := make([]removeTarget, 0, len(configPaths))
	seen := map[string]struct{}{}

	for _, configPath := range configPaths {
		bin, ok := bins[configPath]
		if !ok {
			continue
		}
		if _, duplicate := seen[configPath]; duplicate {
			continue
		}

		seen[configPath] = struct{}{}
		targets = append(targets, removeTarget{
			configPath: configPath,
			deletePath: bin.ExpandedPath(),
			binary:     bin,
		})
	}

	return targets
}
