package cmd

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/aaronflorey/bin/pkg/assets"
	"github.com/aaronflorey/bin/pkg/config"
	"github.com/aaronflorey/bin/pkg/providers"
)

const releaseHistoryPrefixLimit = 10

type releasePrefixOption struct {
	Prefix    string
	LatestTag string
}

func (o releasePrefixOption) String() string {
	if o.Prefix == "" {
		return o.LatestTag
	}
	return fmt.Sprintf("%s (%s)", o.Prefix, o.LatestTag)
}

// fetchPrefix is the prefix a fetch request carries to stay in this lane.
func (o releasePrefixOption) fetchPrefix() string {
	return providers.ReleaseLanePrefix(o.Prefix)
}

// laneFetchPrefix is the fetch prefix of the release lane a tag belongs to.
func laneFetchPrefix(tag string) string {
	return providers.ReleaseLanePrefix(providers.ReleaseTagPrefix(tag))
}

// storedLane is the release lane a managed binary tracks, as a tag prefix.
func storedLane(b *config.Binary) string {
	return providers.EffectiveReleaseTagPrefix(b.Version, b.ReleaseTagPrefix)
}

// releaseHistory lists a provider's recent releases. It is where release lists
// enter cmd, so callers can rely on every entry being present.
func releaseHistory(p providers.Provider, limit int) ([]*providers.ReleaseInfo, error) {
	releases, err := providers.GetReleaseHistory(p, limit)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(slices.Clone(releases), func(r *providers.ReleaseInfo) bool { return r == nil }), nil
}

func discoverInstallableReleasePrefixes(url, forcedProvider string, fetchOpts providers.FetchOpts) ([]releasePrefixOption, error) {
	p, err := newProvider(url, forcedProvider)
	if err != nil {
		return nil, err
	}

	history, err := releaseHistory(p, releaseHistoryPrefixLimit)
	if err != nil {
		if errors.Is(err, providers.ErrReleaseHistoryUnsupported) {
			return nil, nil
		}
		return nil, err
	}

	options := make([]releasePrefixOption, 0)
	seen := map[string]struct{}{}
	for _, release := range history {
		prefix := providers.ReleaseTagPrefix(release.Version)
		if _, ok := seen[prefix]; ok {
			continue
		}
		if len(compatibleReleaseAssets(release, fetchOpts)) == 0 {
			continue
		}
		seen[prefix] = struct{}{}
		options = append(options, releasePrefixOption{Prefix: prefix, LatestTag: release.Version})
	}

	return options, nil
}

func compatibleReleaseAssets(release *providers.ReleaseInfo, fetchOpts providers.FetchOpts) []string {
	candidates := make([]*assets.Asset, 0, len(release.Assets))
	for _, name := range release.Assets {
		candidates = append(candidates, &assets.Asset{Name: name})
	}
	return assets.NewFilter(fetchOpts.FilterOpts()).CompatibleAssets(candidates)
}

// selectReleasePrefix returns the fetch prefix of the release lane to install.
// Several lanes need an interactive choice; without one the caller must name a
// release URL.
func selectReleasePrefix(options []releasePrefixOption, nonInteractive bool) (string, error) {
	if len(options) == 1 {
		return options[0].fetchPrefix(), nil
	}
	if nonInteractive || !isPromptInteractive() {
		lanes := make([]string, 0, len(options))
		for _, option := range options {
			lanes = append(lanes, option.LatestTag)
		}
		return "", fmt.Errorf("multiple release lanes found: %s (use an explicit release URL)", strings.Join(lanes, ", "))
	}

	labels := make([]string, 0, len(options))
	for _, option := range options {
		labels = append(labels, option.String())
	}

	selected, err := selectPrompt("Select a release lane to install:", labels)
	if err != nil {
		return "", err
	}
	return options[selected].fetchPrefix(), nil
}
