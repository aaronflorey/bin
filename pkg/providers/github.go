package providers

import (
	"cmp"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/aaronflorey/bin/pkg/assets"
	"github.com/aaronflorey/bin/pkg/config"
	"github.com/caarlos0/log"
	"github.com/google/go-github/v80/github"
)

var runGHAuthToken = sync.OnceValues(func() ([]byte, error) {
	return exec.Command("gh", "auth", "token").Output()
})

type githubReleaseCacheKey struct {
	baseURL  string
	owner    string
	repo     string
	selector string
	auth     [sha256.Size]byte
}

type githubReleaseCacheEntry struct {
	once     sync.Once
	releases []*github.RepositoryRelease
	err      error
}

// Releases are cached for the life of the process.
var githubReleaseCache = &sync.Map{}

type gitHub struct {
	client          *github.Client
	owner           string
	repo            string
	tag             string
	token           string
	authFingerprint [sha256.Size]byte
}

func (g *gitHub) releaseLane() releaseLane[*github.RepositoryRelease] {
	return releaseLane[*github.RepositoryRelease]{
		repo:   g.owner + "/" + g.repo,
		tagOf:  (*github.RepositoryRelease).GetTagName,
		byTag:  g.releaseByTag,
		latest: g.latestRelease,
		list:   g.releases,
		// A release listing already identifies the newest release of each lane.
		cachedLane: g.cachedPrefixRelease,
	}
}

func (g *gitHub) Fetch(opts *FetchOpts) (*File, error) {
	release, err := g.releaseLane().release(cmp.Or(opts.Version, g.tag), opts.ReleaseTagPrefix)
	if err != nil {
		return nil, err
	}
	log.Debugf("Loaded GitHub release %q for %s/%s with %d assets", release.GetTagName(), g.owner, g.repo, len(release.Assets))

	candidates := make([]*assets.Asset, 0, len(release.Assets))
	for _, a := range release.Assets {
		candidates = append(candidates, &assets.Asset{Name: a.GetName(), URL: a.GetURL()})
	}

	return fetchReleaseAsset(opts, releaseFetch{
		provider:    "GitHub",
		repo:        g.owner + "/" + g.repo,
		name:        g.repo,
		version:     release.GetTagName(),
		publishedAt: release.PublishedAt.GetTime(),
		candidates:  candidates,
		headers:     tokenAuthHeaders(g.token),
		advertisedDigest: func(assetName string) checksumBindingResult {
			return githubDigestBinding(githubReleaseAsset(release.Assets, assetName))
		},
	})
}

// githubDigestBinding accepts GitHub's release-asset sha256:<hex> digest. An
// advertised digest is authoritative, so callers must not inspect manifests
// after this function reports either an expectation or a failure.
func githubDigestBinding(asset *github.ReleaseAsset) checksumBindingResult {
	if asset == nil || asset.GetDigest() == "" {
		return checksumBindingResult{}
	}

	algorithm, hash, hasSeparator := strings.Cut(asset.GetDigest(), ":")
	if !hasSeparator || algorithm == "" || hash == "" || strings.Contains(hash, ":") {
		return failedBinding(checksumParsingFailure, fmt.Errorf("GitHub asset %q has malformed digest %q", asset.GetName(), asset.GetDigest()))
	}
	if !strings.EqualFold(algorithm, "sha256") {
		return failedBinding(checksumUnsupportedAlgorithmFailure, fmt.Errorf("GitHub asset %q uses unsupported digest algorithm %q", asset.GetName(), algorithm))
	}
	if !sha256Pattern.MatchString(hash) {
		return failedBinding(checksumParsingFailure, fmt.Errorf("GitHub asset %q has malformed SHA-256 digest", asset.GetName()))
	}

	return checksumBindingResult{Expected: &expectedChecksum{Hash: strings.ToLower(hash), Source: "GitHub release asset digest"}}
}

func githubReleaseAsset(releaseAssets []*github.ReleaseAsset, name string) *github.ReleaseAsset {
	i := slices.IndexFunc(releaseAssets, func(asset *github.ReleaseAsset) bool { return asset.GetName() == name })
	if i < 0 {
		return nil
	}
	return releaseAssets[i]
}

func (g *gitHub) GetLatestVersion() (*ReleaseInfo, error) {
	log.Debugf("Getting latest release for %s/%s", g.owner, g.repo)
	release, err := g.latestRelease()
	if err != nil {
		return nil, err
	}

	return githubReleaseInfo(release), nil
}

func (g *gitHub) ListReleases(limit int) ([]*ReleaseInfo, error) {
	releases, err := g.releases(limit)
	if err != nil {
		return nil, err
	}
	return releaseInfos(releases, githubReleaseInfo), nil
}

func (g *gitHub) GetID() string {
	return idGitHub
}

func githubReleaseInfo(release *github.RepositoryRelease) *ReleaseInfo {
	if release == nil {
		return nil
	}

	return &ReleaseInfo{
		Version:     release.GetTagName(),
		URL:         release.GetHTMLURL(),
		Assets:      githubReleaseAssets(release),
		PublishedAt: release.PublishedAt.GetTime(),
		Prerelease:  release.GetPrerelease(),
	}
}

func githubReleaseAssets(release *github.RepositoryRelease) []string {
	if release == nil {
		return nil
	}
	return releaseAssetNames(release.Assets, (*github.ReleaseAsset).GetName)
}

func (g *gitHub) latestRelease() (*github.RepositoryRelease, error) {
	return g.cachedRelease("latest", "GetLatestRelease", func() (*github.RepositoryRelease, *github.Response, error) {
		ctx, cancel := newProviderRequestContext()
		defer cancel()
		return g.client.Repositories.GetLatestRelease(ctx, g.owner, g.repo)
	})
}

func (g *gitHub) releaseByTag(tag string) (*github.RepositoryRelease, error) {
	return g.cachedRelease("tag:"+tag, "GetReleaseByTag", func() (*github.RepositoryRelease, *github.Response, error) {
		ctx, cancel := newProviderRequestContext()
		defer cancel()
		return g.client.Repositories.GetReleaseByTag(ctx, g.owner, g.repo, tag)
	})
}

func (g *gitHub) releases(limit int) ([]*github.RepositoryRelease, error) {
	key := g.releaseCacheKey(fmt.Sprintf("list:%d", limit))
	return loadCachedGitHubReleases(key, func() ([]*github.RepositoryRelease, error) {
		ctx, cancel := newProviderRequestContext()
		defer cancel()

		releases, resp, err := g.client.Repositories.ListReleases(ctx, g.owner, g.repo, &github.ListOptions{PerPage: limit})
		if err != nil {
			g.logGitHubResponse(resp, err, "ListReleases")
			return nil, err
		}

		seenPrefixes := map[string]struct{}{}
		for _, release := range releases {
			g.rememberRelease("tag:"+release.GetTagName(), release)
			prefix := ReleaseLanePrefix(ReleaseTagPrefix(release.GetTagName()))
			if _, seen := seenPrefixes[prefix]; !seen {
				seenPrefixes[prefix] = struct{}{}
				g.rememberRelease("prefix:"+prefix, release)
			}
		}

		return releases, nil
	})
}

func (g *gitHub) cachedRelease(selector, operation string, load func() (*github.RepositoryRelease, *github.Response, error)) (*github.RepositoryRelease, error) {
	key := g.releaseCacheKey(selector)
	releases, err := loadCachedGitHubReleases(key, func() ([]*github.RepositoryRelease, error) {
		release, resp, err := load()
		if err != nil {
			g.logGitHubResponse(resp, err, operation)
			return nil, err
		}
		if release == nil {
			return nil, fmt.Errorf("GitHub %s returned no release for %s/%s", operation, g.owner, g.repo)
		}
		g.rememberRelease("tag:"+release.GetTagName(), release)
		return []*github.RepositoryRelease{release}, nil
	})
	if err != nil {
		return nil, err
	}
	return releases[0], nil
}

func (g *gitHub) rememberRelease(selector string, release *github.RepositoryRelease) {
	if release == nil {
		return
	}
	entry := &githubReleaseCacheEntry{}
	entry.once.Do(func() {
		entry.releases = []*github.RepositoryRelease{release}
	})
	githubReleaseCache.LoadOrStore(g.releaseCacheKey(selector), entry)
}

func (g *gitHub) releaseCacheKey(selector string) githubReleaseCacheKey {
	baseURL := ""
	if g.client != nil && g.client.BaseURL != nil {
		baseURL = g.client.BaseURL.String()
	}
	return githubReleaseCacheKey{
		baseURL:  baseURL,
		owner:    strings.ToLower(g.owner),
		repo:     strings.ToLower(g.repo),
		selector: selector,
		auth:     g.authFingerprint,
	}
}

func (g *gitHub) cachedPrefixRelease(prefix string) (*github.RepositoryRelease, bool) {
	value, ok := githubReleaseCache.Load(g.releaseCacheKey("prefix:" + strings.TrimSpace(prefix)))
	if !ok {
		return nil, false
	}
	entry := value.(*githubReleaseCacheEntry)
	if entry.err != nil || len(entry.releases) == 0 {
		return nil, false
	}
	return entry.releases[0], true
}

func loadCachedGitHubReleases(key githubReleaseCacheKey, load func() ([]*github.RepositoryRelease, error)) ([]*github.RepositoryRelease, error) {
	value, _ := githubReleaseCache.LoadOrStore(key, &githubReleaseCacheEntry{})
	entry := value.(*githubReleaseCacheEntry)
	entry.once.Do(func() {
		entry.releases, entry.err = load()
		if entry.err != nil {
			githubReleaseCache.Delete(key)
		}
	})
	return entry.releases, entry.err
}

func newGitHubClient() (*github.Client, string, [sha256.Size]byte, error) {
	token := os.Getenv("GITHUB_AUTH_TOKEN")
	tokenSource := ""
	if len(token) == 0 {
		token = os.Getenv("GITHUB_TOKEN")
		if len(token) > 0 {
			tokenSource = "GITHUB_TOKEN"
		}
	} else {
		tokenSource = "GITHUB_AUTH_TOKEN"
	}

	gbu := os.Getenv("GHES_BASE_URL")
	guu := os.Getenv("GHES_UPLOAD_URL")
	gau := os.Getenv("GHES_AUTH_TOKEN")
	ghesConfigured := len(gbu) > 0 && len(guu) > 0 && len(gau) > 0

	if token == "" && !ghesConfigured && config.Get().UseGHAuth {
		log.Debugf("GitHub token config: use_gh_for_github_token is enabled, attempting gh CLI token lookup")
		if out, err := runGHAuthToken(); err == nil {
			token = strings.TrimSpace(string(out))
			if token != "" {
				tokenSource = "gh CLI (gh auth token)"
				log.Debugf("GitHub token acquired from gh CLI")
			} else {
				log.Debugf("gh auth token returned an empty token")
			}
		} else {
			log.Debugf("Could not get GitHub token from gh CLI: %v", err)
		}
	} else if token == "" && !ghesConfigured && !config.Get().UseGHAuth {
		log.Debugf("GitHub token config: use_gh_for_github_token is disabled; gh CLI token lookup skipped")
	}

	if ghesConfigured {
		log.Debugf("GitHub token source: GHES_AUTH_TOKEN (base=%q upload=%q)", gbu, guu)
	} else if token != "" {
		log.Debugf("GitHub token source: %s", tokenSource)
	} else {
		log.Warnf("No GitHub token found (GITHUB_AUTH_TOKEN, GITHUB_TOKEN, or gh CLI via use_gh_for_github_token); using anonymous requests which are rate-limited to 60/hour. See `bin set-config use_gh_for_github_token true`")
	}

	tc := newProviderHTTPClient()

	if ghesConfigured {
		tc = newProviderOAuthHTTPClient(gau)
	} else if token != "" {
		tc = newProviderOAuthHTTPClient(token)
	}

	var client *github.Client
	var err error

	if ghesConfigured {
		if client, err = github.NewClient(tc).WithEnterpriseURLs(gbu, guu); err != nil {
			return nil, "", [sha256.Size]byte{}, fmt.Errorf("error initializing GHES client: %w", err)
		}
	} else {
		client = github.NewClient(tc)
	}

	effectiveToken := token
	if ghesConfigured {
		effectiveToken = gau
	}

	return client, token, sha256.Sum256([]byte(effectiveToken)), nil
}

func newGitHub(u *url.URL) (Provider, error) {
	segments := providerPathSegments(u)
	if len(segments) < 2 {
		return nil, fmt.Errorf("error parsing GitHub URL %s, can't find owner and repo", u.String())
	}

	tag := releaseTagFromSegments(segments)
	client, token, authFingerprint, err := newGitHubClient()
	if err != nil {
		return nil, err
	}

	return &gitHub{
		client:          client,
		owner:           segments[0],
		repo:            segments[1],
		tag:             tag,
		token:           token,
		authFingerprint: authFingerprint,
	}, nil
}

// logGitHubResponse logs the HTTP status and rate-limit state for a GitHub API
// response. It is safe to call with a nil resp. When err is a known GitHub
// error type (*github.RateLimitError or *github.ErrorResponse), the response
// status and message are logged at warn level so rate-limit and auth problems
// are visible even without --debug.
func (g *gitHub) logGitHubResponse(resp *github.Response, err error, operation string) {
	authed := g.token != ""
	if resp == nil || resp.Response == nil {
		if err != nil {
			log.WithError(err).Warnf("GitHub %s failed for %s/%s (authenticated=%t) with no response", operation, g.owner, g.repo, authed)
		}
		return
	}

	status := resp.StatusCode
	rate := resp.Rate
	rateSummary := fmt.Sprintf("rate %d/%d remaining, resets %s", rate.Remaining, rate.Limit, formatRateResetTime(rate.Reset.Time))

	if err != nil {
		var rateLimitErr *github.RateLimitError
		var errorResp *github.ErrorResponse
		switch {
		case errors.As(err, &rateLimitErr):
			log.Warnf("GitHub %s for %s/%s returned rate-limit error %d (authenticated=%t): %s. %s",
				operation, g.owner, g.repo, status, authed, rateLimitErr.Message, rateSummary)
		case errors.As(err, &errorResp):
			log.Warnf("GitHub %s for %s/%s failed with status %d (authenticated=%t): %s. %s",
				operation, g.owner, g.repo, status, authed, errorResp.Message, rateSummary)
		default:
			log.WithError(err).Warnf("GitHub %s for %s/%s failed with status %d (authenticated=%t). %s",
				operation, g.owner, g.repo, status, authed, rateSummary)
		}
		return
	}

	log.Debugf("GitHub %s for %s/%s: status %d (authenticated=%t). %s", operation, g.owner, g.repo, status, authed, rateSummary)
	if rate.Remaining <= 5 && rate.Limit > 0 {
		log.Warnf("GitHub rate limit almost exhausted for %s/%s: %d/%d remaining, resets %s (authenticated=%t)",
			g.owner, g.repo, rate.Remaining, rate.Limit, formatRateResetTime(rate.Reset.Time), authed)
	}
}

func formatRateResetTime(t time.Time) string {
	if t.IsZero() {
		return "unknown"
	}
	return t.Local().Format("15:04:05 MST")
}
