package cmd

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/aaronflorey/bin/pkg/assets"
	"github.com/aaronflorey/bin/pkg/config"
	"github.com/aaronflorey/bin/pkg/digest"
	"github.com/aaronflorey/bin/pkg/providers"
	"github.com/spf13/cobra"
)

type exportCmd struct {
	cmd    *cobra.Command
	format string
}

func newExportCmd() *exportCmd {
	root := &exportCmd{}
	cmd := &cobra.Command{
		Use:           "export [file]",
		Short:         "Exports locally installed binaries",
		SilenceUsage:  true,
		SilenceErrors: true,
		Args:          cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			format, err := parseOutputFormat(root.format, "json", "list", "line")
			if err != nil {
				return err
			}

			exportedBins, normalizedBins, err := buildExportBins(config.Get().Bins)
			if err != nil {
				return err
			}
			if len(normalizedBins) > 0 {
				if err := config.UpsertBinaries(normalizedBins...); err != nil {
					return err
				}
			}

			var payload bytes.Buffer
			if err := writeExportPayload(&payload, format, exportedBins); err != nil {
				return err
			}

			if len(args) == 1 {
				return os.WriteFile(args[0], payload.Bytes(), 0o644)
			}

			_, err = cmd.OutOrStdout().Write(payload.Bytes())
			return err
		},
	}

	root.cmd = cmd
	root.cmd.Flags().StringVar(&root.format, "format", "json", "Output format: json, list, or line")
	enableSpinner(root.cmd)
	return root
}

func writeExportPayload(w io.Writer, format string, exportedBins []portableBinary) error {
	if format == "json" {
		return writeJSON(w, exportedBins)
	}

	urls := make([]string, 0, len(exportedBins))
	for _, bin := range exportedBins {
		urls = append(urls, bin.URL)
	}
	separator := "\n"
	if format == "line" {
		separator = " "
	}
	_, err := fmt.Fprintln(w, strings.Join(urls, separator))
	return err
}

// buildExportBins returns the portable form of every managed binary that is
// still installed, plus the records whose stored URL or hash drifted from what
// export observed. Binaries whose file is gone are left out.
func buildExportBins(bins map[string]*config.Binary) ([]portableBinary, []*config.Binary, error) {
	exportedBins := make([]portableBinary, 0, len(bins))
	normalizedBins := make([]*config.Binary, 0)
	for _, key := range slices.Sorted(maps.Keys(bins)) {
		binCfg := bins[key]
		updatedBin := config.CloneBinary(binCfg)
		ep := binCfg.ExpandedPath()

		hash, err := digest.File(ep)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return nil, nil, err
		}

		updatedBin.URL = providers.NormalizeGitHubURL(binCfg.URL, binCfg.Provider)
		if hash != updatedBin.Hash {
			updatedBin.Hash = hash
			updatedBin.InstalledIntegrity = nil
		}
		if !binCfg.Equal(updatedBin) {
			normalizedBins = append(normalizedBins, updatedBin)
		}

		portable := newPortableBinary(filepath.Base(ep), updatedBin)
		if portable.SelectionIntent == nil {
			portable.SelectionIntent = assets.DeriveSelectionDescriptor(updatedBin)
		}
		exportedBins = append(exportedBins, portable)
	}

	return exportedBins, normalizedBins, nil
}
