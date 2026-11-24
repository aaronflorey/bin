package cmd

import "github.com/aaronflorey/bin/pkg/providers"

// resolvedFetchRequest is a source argument after URL normalization, with the
// release version and lane that a release URL pins.
type resolvedFetchRequest struct {
	url              string
	requestedVersion string
	fetchOpts        providers.FetchOpts
}

// resolveFetchRequest normalizes a source URL. A release URL fixes both the
// version and its release lane.
func resolveFetchRequest(rawURL, forcedProvider string, fetchOpts providers.FetchOpts) *resolvedFetchRequest {
	normalizedURL := providers.NormalizeGitHubURL(rawURL, forcedProvider)
	requestedVersion := providers.ReleaseTagFromURL(rawURL, forcedProvider)

	if requestedVersion != "" {
		fetchOpts.Version = requestedVersion
		fetchOpts.ReleaseTagPrefix = laneFetchPrefix(requestedVersion)
	}

	return &resolvedFetchRequest{url: normalizedURL, requestedVersion: requestedVersion, fetchOpts: fetchOpts}
}
