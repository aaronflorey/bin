package providers

import (
	"cmp"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"

	"github.com/aaronflorey/bin/pkg/assets"
	"github.com/caarlos0/log"
	"github.com/hashicorp/go-version"
)

var releasesBaseURL = &url.URL{Scheme: "https", Host: "releases.hashicorp.com"}

type hashiCorpBuild struct {
	Filename string `json:"filename"`
	URL      string `json:"url"`
}

type hashiCorpRelease struct {
	Version string           `json:"version"`
	Builds  []hashiCorpBuild `json:"builds"`
}

type hashiCorpRepo struct {
	Versions map[string]hashiCorpRelease `json:"versions"`
}

type hashiCorp struct {
	client  *http.Client
	repo    string
	tag     string
	baseURL *url.URL
}

func (g *hashiCorp) indexURL(parts ...string) string {
	return g.baseURL.JoinPath(append(parts, "index.json")...).String()
}

func (g *hashiCorp) getRelease(version string) (*hashiCorpRelease, error) {
	var release hashiCorpRelease
	if err := getJSON(g.client, g.indexURL(g.repo, version), &release); err != nil {
		return nil, err
	}
	return &release, nil
}

func (g *hashiCorp) listReleases() (*hashiCorpRepo, error) {
	var repo hashiCorpRepo
	if err := getJSON(g.client, g.indexURL(g.repo), &repo); err != nil {
		return nil, err
	}
	return &repo, nil
}

func (g *hashiCorp) GetID() string {
	return idHashiCorp
}

func (g *hashiCorp) Fetch(opts *FetchOpts) (*File, error) {
	lane := releaseLane[*hashiCorpRelease]{
		repo:  g.repo,
		tagOf: func(r *hashiCorpRelease) string { return r.Version },
		byTag: g.getRelease,
		latest: func() (*hashiCorpRelease, error) {
			latest, err := g.latestVersion()
			if err != nil {
				return nil, err
			}
			return g.getRelease(latest)
		},
	}
	release, err := lane.release(cmp.Or(opts.Version, g.tag), opts.ReleaseTagPrefix)
	if err != nil {
		return nil, err
	}
	log.Debugf("Loaded HashiCorp release %q for %s with %d builds", release.Version, g.repo, len(release.Builds))

	candidates := make([]*assets.Asset, 0, len(release.Builds))
	for _, build := range release.Builds {
		candidates = append(candidates, &assets.Asset{Name: build.Filename, URL: build.URL})
	}

	return fetchReleaseAsset(opts, releaseFetch{
		provider:   "HashiCorp",
		repo:       g.repo,
		name:       g.repo,
		version:    release.Version,
		candidates: candidates,
	})
}

// latestVersion returns the highest stable semantic version in the repo index.
func (g *hashiCorp) latestVersion() (string, error) {
	repo, err := g.listReleases()
	if err != nil {
		return "", err
	}
	if len(repo.Versions) == 0 {
		return "", fmt.Errorf("no releases found for %s", g.repo)
	}

	var stable []*version.Version
	for _, raw := range slices.Sorted(maps.Keys(repo.Versions)) {
		parsed, err := version.NewSemver(raw)
		if err != nil {
			log.Debugf("unable to parse %q as a semantic version: %+v", raw, err)
			continue
		}
		if parsed.Prerelease() == "" && parsed.Metadata() == "" {
			stable = append(stable, parsed)
		}
	}
	if len(stable) == 0 {
		return "", fmt.Errorf("no semver versions found for %s", g.repo)
	}
	return slices.MaxFunc(stable, (*version.Version).Compare).Original(), nil
}

func (g *hashiCorp) GetLatestVersion() (*ReleaseInfo, error) {
	log.Debugf("Getting latest release for %s", g.repo)

	latest, err := g.latestVersion()
	if err != nil {
		return nil, err
	}

	return &ReleaseInfo{
		Version: latest,
		URL:     g.indexURL(g.repo, latest),
	}, nil
}

func newHashiCorp(u *url.URL) (Provider, error) {
	segments := providerPathSegments(u)
	if len(segments) == 0 {
		return nil, fmt.Errorf("error parsing HashiCorp releases URL %s, can't find repo", u.String())
	}

	var tag string
	if len(segments) > 1 {
		tag = segments[1]
	}

	return &hashiCorp{client: newProviderHTTPClient(), repo: segments[0], tag: tag, baseURL: releasesBaseURL}, nil
}
