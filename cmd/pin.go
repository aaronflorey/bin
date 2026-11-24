package cmd

import (
	"strings"

	"github.com/aaronflorey/bin/pkg/config"
	"github.com/caarlos0/log"
	"github.com/spf13/cobra"
)

type pinCmd struct{ cmd *cobra.Command }

type unpinCmd struct{ cmd *cobra.Command }

func newPinCmd() *pinCmd {
	return &pinCmd{newSetPinnedCmd("pin", "Pins current version of the binaries", "Pinned", true)}
}

func newUnpinCmd() *unpinCmd {
	return &unpinCmd{newSetPinnedCmd("unpin", "Unpins current version of the binaries", "Unpinned", false)}
}

func newSetPinnedCmd(name, short, past string, pinned bool) *cobra.Command {
	return &cobra.Command{
		Use:           name + " [<name> | <paths...>]",
		Short:         short,
		SilenceUsage:  true,
		Args:          cobra.MinimumNArgs(1),
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := setPinned(args, pinned); err != nil {
				return err
			}
			log.Infof("%s %s", past, strings.Join(args, " "))
			return nil
		},
	}
}

// setPinned stores the pinned state of every named binary in one config write.
func setPinned(names []string, pinned bool) error {
	bins := config.Get().Bins
	updated := make([]*config.Binary, 0, len(names))
	for _, name := range names {
		path, err := lookupManagedBinary(bins, name)
		if err != nil {
			return err
		}
		binary := config.CloneBinary(bins[path])
		binary.Pinned = pinned
		updated = append(updated, binary)
	}

	return config.UpsertBinaries(updated...)
}
