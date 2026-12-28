package cmd

import (
	"errors"
	"slices"

	"github.com/aaronflorey/bin/pkg/assets"
	"github.com/aaronflorey/bin/pkg/config"
	"github.com/aaronflorey/bin/pkg/providers"
	"github.com/caarlos0/log"
)

const releaseHistoryPrefixLimit = 10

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

// discoverRelease returns the tag of the release an install without a version
// fetches: the provider's latest release when that has an asset for this host,
// else the newest listed release that does, preferring one the provider does
// not flag as a prerelease. It returns "" when the provider lists no releases
// or none qualifies.
func discoverRelease(url, forcedProvider string, fetchOpts providers.FetchOpts) (string, error) {
	p, err := newProvider(url, forcedProvider)
	if err != nil {
		return "", err
	}

	history, err := releaseHistory(p, releaseHistoryPrefixLimit)
	if errors.Is(err, providers.ErrReleaseHistoryUnsupported) {
		return "", nil
	}
	if err != nil {
		return "", err
	}

	// A source with only prereleases has no latest release, so a failure here
	// still leaves the history to choose from.
	latest, err := p.GetLatestVersion()
	if err != nil {
		log.Debugf("Could not get the latest release of %s: %v", url, err)
	} else if latest != nil && len(compatibleReleaseAssets(latest, fetchOpts)) > 0 {
		return latest.Version, nil
	}

	installable := slices.DeleteFunc(history, func(r *providers.ReleaseInfo) bool {
		return len(compatibleReleaseAssets(r, fetchOpts)) == 0
	})
	if len(installable) == 0 {
		log.Debugf("No release of %s has an asset for this host", url)
		return "", nil
	}
	if i := slices.IndexFunc(installable, func(r *providers.ReleaseInfo) bool { return !r.Prerelease }); i >= 0 {
		return installable[i].Version, nil
	}
	return installable[0].Version, nil
}

func compatibleReleaseAssets(release *providers.ReleaseInfo, fetchOpts providers.FetchOpts) []string {
	candidates := make([]*assets.Asset, 0, len(release.Assets))
	for _, name := range release.Assets {
		candidates = append(candidates, &assets.Asset{Name: name})
	}
	return assets.NewFilter(fetchOpts.FilterOpts()).CompatibleAssets(candidates)
}
