package cmd

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/aaronflorey/bin/pkg/config"
	"github.com/fatih/color"
	"github.com/spf13/cobra"
)

func formatInstallMode(b *config.Binary) string {
	mode := config.EffectiveInstallMode(b.InstallMode)
	if b.IsSystemPackage() && b.PackageType != "" {
		return mode + ":" + b.PackageType
	}
	return mode
}

func listRowVersion(b *config.Binary) string {
	if b.Pinned {
		return "*" + b.Version
	}
	return b.Version
}

// pathMissing reports whether nothing exists at path. Other stat failures are
// not "missing": acting on them could discard a binary that is still there.
func pathMissing(path string) bool {
	_, err := os.Stat(path)
	return errors.Is(err, fs.ErrNotExist)
}

func writeList(out io.Writer, bins map[string]*config.Binary) error {
	var table bytes.Buffer
	columns := tabwriter.NewWriter(&table, 0, 0, 2, ' ', 0)
	fmt.Fprintln(columns, "Path\tVersion\tURL\tMode\tStatus")
	for _, key := range slices.Sorted(maps.Keys(bins)) {
		b := bins[key]
		p := b.ExpandedPath()
		// The last column is not padded, so colour cannot skew the layout.
		status := color.GreenString("OK")
		if pathMissing(p) {
			status = color.RedString("missing %s", p)
		}
		fmt.Fprintf(columns, "%s\t%s\t%s\t%s\t%s\n", p, listRowVersion(b), b.URL, formatInstallMode(b), status)
	}
	if err := columns.Flush(); err != nil {
		return err
	}

	header, rows, _ := strings.Cut(table.String(), "\n")
	header = color.New(color.FgMagenta, color.Italic).Sprint(header)
	_, err := fmt.Fprintf(out, "\n%s\n%s\n", header, rows)
	return err
}

type listCmd struct {
	cmd    *cobra.Command
	format string
}

type listedBinary struct {
	Path        string `json:"path"`
	Version     string `json:"version"`
	URL         string `json:"url"`
	Status      string `json:"status"`
	Pinned      bool   `json:"pinned"`
	InstallMode string `json:"install_mode"`
	PackageType string `json:"package_type,omitempty"`
	AppBundle   string `json:"app_bundle,omitempty"`
	Provider    string `json:"provider,omitempty"`
	RemoteName  string `json:"remote_name,omitempty"`
	SourceAsset string `json:"source_asset,omitempty"`
}

func listEntries(bins map[string]*config.Binary) []listedBinary {
	entries := make([]listedBinary, 0, len(bins))
	for _, path := range slices.Sorted(maps.Keys(bins)) {
		bin := bins[path]
		expandedPath := bin.ExpandedPath()
		status := "ok"
		if pathMissing(expandedPath) {
			status = "missing"
		}
		entries = append(entries, listedBinary{
			Path:        expandedPath,
			Version:     bin.Version,
			URL:         bin.URL,
			Status:      status,
			Pinned:      bin.Pinned,
			InstallMode: config.EffectiveInstallMode(bin.InstallMode),
			PackageType: bin.PackageType,
			AppBundle:   bin.AppBundle,
			Provider:    bin.Provider,
			RemoteName:  bin.RemoteName,
			SourceAsset: bin.SourceAsset,
		})
	}

	return entries
}

func newListCmd() *listCmd {
	root := &listCmd{}
	cmd := &cobra.Command{
		Use:           "list",
		Aliases:       []string{"ls"},
		Short:         "List binaries managed by bin",
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			format, err := parseOutputFormat(root.format, "table", "json")
			if err != nil {
				return err
			}
			if format == "json" {
				return writeJSON(cmd.OutOrStdout(), listEntries(config.Get().Bins))
			}
			return writeList(cmd.OutOrStdout(), config.Get().Bins)
		},
	}

	root.cmd = cmd
	root.cmd.Flags().StringVar(&root.format, "format", "table", "Output format: table or json")
	return root
}
