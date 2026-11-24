package cmd

import (
	"fmt"
	"io"

	"github.com/aaronflorey/bin/pkg/config"
	"github.com/spf13/cobra"
)

type outdatedCmd struct {
	cmd    *cobra.Command
	format string
}

type outdatedBin struct {
	Path           string `json:"path"`
	CurrentVersion string `json:"current_version"`
	LatestVersion  string `json:"latest_version"`
	URL            string `json:"url"`
}

func newOutdatedCmd() *outdatedCmd {
	root := &outdatedCmd{}
	cmd := &cobra.Command{
		Use:           "outdated [binary_path]",
		Short:         "Lists binaries that have updates available",
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			format, err := parseOutputFormat(root.format, "text", "json")
			if err != nil {
				return err
			}

			binsToProcess, err := resolveBinsToProcess(config.Get().Bins, args)
			if err != nil {
				return err
			}

			updates, _, err := collectAvailableUpdates(binsToProcess, false, defaultUpdateParallelism)
			if err != nil {
				return err
			}

			if format == "json" {
				outdated := make([]outdatedBin, 0, len(updates))
				for _, u := range updates {
					outdated = append(outdated, outdatedBin{
						Path:           u.binary.Path,
						CurrentVersion: u.binary.Version,
						LatestVersion:  u.release.Version,
						URL:            u.release.URL,
					})
				}
				return writeJSON(cmd.OutOrStdout(), outdated)
			}
			return writeOutdatedText(cmd.OutOrStdout(), updates)
		},
	}

	root.cmd = cmd
	enableSpinner(root.cmd)
	root.cmd.Flags().StringVar(&root.format, "format", "text", "Output format: text|json")
	return root
}

func writeOutdatedText(w io.Writer, updates []availableUpdate) error {
	if len(updates) == 0 {
		_, err := fmt.Fprintln(w, "All binaries are up to date")
		return err
	}

	for _, update := range updates {
		if _, err := fmt.Fprintf(w, "• %s\n", formatUpdateLine(update)); err != nil {
			return err
		}
	}
	return nil
}
