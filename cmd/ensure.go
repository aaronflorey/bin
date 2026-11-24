package cmd

import (
	"maps"
	"os"
	"slices"

	"github.com/aaronflorey/bin/pkg/config"
	"github.com/aaronflorey/bin/pkg/digest"
	"github.com/aaronflorey/bin/pkg/providers"
	"github.com/caarlos0/log"
	"github.com/fatih/color"
	"github.com/spf13/cobra"
)

type ensureCmd struct {
	cmd *cobra.Command
}

func newEnsureCmd() *ensureCmd {
	root := &ensureCmd{}
	cmd := &cobra.Command{
		Use:           "ensure [binary_path]...",
		Aliases:       []string{"e"},
		Short:         "Ensures that all binaries listed in the configuration are present",
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runEnsure(args)
		},
	}

	root.cmd = cmd
	enableSpinner(root.cmd)
	return root
}

func runEnsure(args []string) error {
	binsToProcess, err := resolveBinsToProcess(config.Get().Bins, args)
	if err != nil {
		return err
	}
	binsToProcess, err = reconcileMiseTakeovers(binsToProcess, false)
	if err != nil {
		return err
	}
	if len(binsToProcess) == 0 {
		return nil
	}
	if err := ensureDirectBinariesResolved(binsToProcess); err != nil {
		return err
	}

	for _, path := range slices.Sorted(maps.Keys(binsToProcess)) {
		if err := ensureBinary(binsToProcess[path]); err != nil {
			return err
		}
	}
	return nil
}

// ensureBinary reinstalls a managed binary that is missing or whose bytes no
// longer match the recorded hash.
func ensureBinary(binCfg *config.Binary) error {
	ep := binCfg.ExpandedPath()

	_, statErr := os.Stat(ep)
	if statErr == nil {
		if !binCfg.IsSystemPackage() {
			if err := validateStoredBinaryForReuse(binCfg); err != nil {
				return err
			}
		}
		hash, err := digest.File(ep)
		if err != nil {
			return err
		}
		if digest.Matches(hash, binCfg.Hash) {
			return nil
		}

		log.Infof("%s hash does not match with config's, re-installing", ep)
	} else if !os.IsNotExist(statErr) {
		return statErr
	}

	fetchOpts := providers.FetchOpts{Version: binCfg.Version}
	if err := applyStoredFetch(binCfg, &fetchOpts); err != nil {
		return err
	}

	res, err := reinstallStored(binCfg, storedInstallParams(binCfg, binCfg.URL, fetchOpts))
	if err != nil {
		return err
	}
	log.Infof("Done ensuring %s to %s", ep, color.GreenString(res.Version))
	return nil
}
