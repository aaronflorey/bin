package cmd

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/aaronflorey/bin/pkg/prompt"
	"github.com/aaronflorey/bin/pkg/providers"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

const browseReleaseHistoryLimit = 20

type browseCmd struct {
	cmd           *cobra.Command
	opts          browseOpts
	isInteractive func(io.Writer) bool
	selectRelease func(string, []string) (int, error)
}

type browseOpts struct {
	provider       string
	version        string
	nonInteractive bool
}

func newBrowseCmd() *browseCmd {
	root := &browseCmd{
		isInteractive: browseOutputIsInteractive,
		selectRelease: prompt.Select,
	}
	cmd := &cobra.Command{
		Use:   "browse <source>",
		Short: "Browse recent compatible release assets without installing",
		Long: "Browse recent releases from a provider with release-history support. Asset compatibility " +
			"is based on release metadata and the current platform; payloads are not downloaded or validated. " +
			"Use the printed `bin install` command to install a release.",
		Args:          cobra.ExactArgs(1),
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE:          root.run,
	}
	root.cmd = cmd
	markReadOnly(cmd)
	cmd.Flags().StringVarP(&root.opts.provider, "provider", "p", "", "Force a provider (github, gitlab, codeberg, or forgejo)")
	cmd.Flags().StringVar(&root.opts.version, "version", "", "Show this release tag from the recent history")
	cmd.Flags().BoolVar(&root.opts.nonInteractive, "non-interactive", false, "List recent releases without prompting")
	return root
}

func (root *browseCmd) run(cmd *cobra.Command, args []string) error {
	source := strings.TrimSpace(args[0])
	if effect := providers.SideEffect(source, root.opts.provider); effect != "" {
		return fmt.Errorf("browse does not support this source: %s", effect)
	}

	resolved := resolveFetchRequest(source, root.opts.provider, providers.FetchOpts{NonInteractive: true})

	provider, err := newProvider(resolved.url, root.opts.provider)
	if err != nil {
		return err
	}

	releases, err := releaseHistory(provider, browseReleaseHistoryLimit)
	if err != nil {
		if errors.Is(err, providers.ErrReleaseHistoryUnsupported) {
			return fmt.Errorf("browse requires release history: %w", err)
		}
		return err
	}

	requestedVersion := resolved.requestedVersion
	if root.opts.version != "" {
		if requestedVersion != "" && root.opts.version != requestedVersion {
			return fmt.Errorf("--version %q conflicts with release URL tag %q", root.opts.version, requestedVersion)
		}
		requestedVersion = root.opts.version
	}

	if requestedVersion != "" {
		release := findBrowseRelease(releases, requestedVersion)
		if release == nil {
			return fmt.Errorf("release tag %q was not found in the most recent %d releases", requestedVersion, browseReleaseHistoryLimit)
		}
		return writeBrowseReleases(cmd.OutOrStdout(), source, []*providers.ReleaseInfo{release}, resolved.fetchOpts, provider.GetID(), root.opts.provider)
	}

	if len(releases) == 0 {
		_, err := fmt.Fprintf(cmd.OutOrStdout(), "No releases found for %s.\n", source)
		return err
	}

	if root.opts.nonInteractive || !root.isInteractive(cmd.OutOrStdout()) {
		return writeBrowseReleases(cmd.OutOrStdout(), source, releases, resolved.fetchOpts, provider.GetID(), root.opts.provider)
	}

	release, err := root.chooseRelease(releases)
	if err != nil {
		return err
	}
	return writeBrowseReleases(cmd.OutOrStdout(), source, []*providers.ReleaseInfo{release}, resolved.fetchOpts, provider.GetID(), root.opts.provider)
}

func browseOutputIsInteractive(output io.Writer) bool {
	file, ok := output.(*os.File)
	return ok && isPromptInteractive() && term.IsTerminal(int(file.Fd()))
}

func findBrowseRelease(releases []*providers.ReleaseInfo, version string) *providers.ReleaseInfo {
	i := slices.IndexFunc(releases, func(release *providers.ReleaseInfo) bool {
		return release.Version == version
	})
	if i < 0 {
		return nil
	}
	return releases[i]
}

func (root *browseCmd) chooseRelease(releases []*providers.ReleaseInfo) (*providers.ReleaseInfo, error) {
	labels := make([]string, 0, len(releases))
	for _, release := range releases {
		labels = append(labels, release.Version)
	}

	selected, err := root.selectRelease("Select a release to browse:", labels)
	if err != nil {
		return nil, err
	}
	return releases[selected], nil
}

// writeBrowseReleases renders the report into a buffer first, so a release
// without a usable install URL fails before anything is written.
func writeBrowseReleases(w io.Writer, source string, releases []*providers.ReleaseInfo, fetchOpts providers.FetchOpts, providerID, forcedProvider string) error {
	var out bytes.Buffer
	fmt.Fprintf(&out, "Recent releases for %s (asset compatibility is metadata-only; payloads are not validated):\n", source)

	for _, release := range releases {
		compatibleAssets := compatibleReleaseAssets(release, fetchOpts)
		installURL := release.URL
		if len(compatibleAssets) > 0 {
			var err error
			installURL, err = providers.ReleaseInstallURL(providerID, source, release)
			if err != nil {
				return fmt.Errorf("release tag %q has no usable release URL for install guidance: %w", release.Version, err)
			}
		}

		fmt.Fprintf(&out, "\nRelease %q", release.Version)
		if release.PublishedAt != nil {
			fmt.Fprintf(&out, " (published %s)", release.PublishedAt.Format("2006-01-02"))
		}
		fmt.Fprintln(&out, ":")

		if len(compatibleAssets) == 0 {
			fmt.Fprintln(&out, "  No metadata-compatible assets for the current platform.")
			continue
		}
		for _, asset := range compatibleAssets {
			command := fmt.Sprintf("bin install %s --select %s", shellQuote(installURL), shellQuote(asset))
			if forcedProvider != "" {
				command += " --provider " + shellQuote(forcedProvider)
			}
			fmt.Fprintf(&out, "  %s\n  Install (POSIX shell): %s\n", asset, command)
		}
	}

	if _, err := w.Write(out.Bytes()); err != nil {
		return fmt.Errorf("write browse output: %w", err)
	}
	return nil
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'"
}
