package cmd

import (
	"maps"
	"slices"

	"github.com/aaronflorey/bin/pkg/completion"
	"github.com/aaronflorey/bin/pkg/config"
	"github.com/caarlos0/log"
	"github.com/spf13/cobra"
)

type pruneCmd struct {
	cmd   *cobra.Command
	force bool
}

func newPruneCmd() *pruneCmd {
	root := &pruneCmd{}
	cmd := &cobra.Command{
		Use:           "prune",
		Short:         "Prunes binaries that no longer exist in the system",
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			bins := config.Get().Bins

			pathsToDel := []string{}
			for _, key := range slices.Sorted(maps.Keys(bins)) {
				b := bins[key]
				if ep := b.ExpandedPath(); pathMissing(ep) {
					log.Infof("%s not found removing", ep)
					pathsToDel = append(pathsToDel, b.Path)
				}
			}

			if len(pathsToDel) == 0 {
				return nil
			}

			if !root.force {
				if err := confirmPrompt("The following paths will be removed. Continue?"); err != nil {
					return err
				}
			}

			return config.RemoveBinariesLocked(pathsToDel, completion.Cleanup)
		},
	}

	root.cmd = cmd
	enableSpinner(root.cmd)
	root.cmd.Flags().BoolVarP(&root.force, "force", "f", false, "Bypass confirmation prompt")
	return root
}
