package providers

import (
	"cmp"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"code.gitea.io/sdk/gitea"
	"github.com/aaronflorey/bin/pkg/assets"
	"github.com/caarlos0/log"
)

// forgeUserAgent identifies bin to Gitea-compatible APIs. Codeberg answers 403
// to Go's default User-Agent.
const forgeUserAgent = "bin"

// codeberg serves Codeberg and other Forgejo instances, which share one API.
type codeberg struct {
	id     string
	name   string
	client *gitea.Client
	owner  string
	repo   string
	tag    string
	token  string
}

func (c *codeberg) releaseLane() releaseLane[*gitea.Release] {
	return releaseLane[*gitea.Release]{
		repo:  c.owner + "/" + c.repo,
		tagOf: func(r *gitea.Release) string { return r.TagName },
		byTag: func(tag string) (*gitea.Release, error) {
			release, _, err := c.client.GetReleaseByTag(c.owner, c.repo, tag)
			return release, err
		},
		latest: c.latestRelease,
		list:   c.listReleases,
	}
}

func (c *codeberg) latestRelease() (*gitea.Release, error) {
	release, resp, err := c.client.GetLatestRelease(c.owner, c.repo)
	if resp != nil && resp.StatusCode == http.StatusNotFound {
		return nil, errNoReleases(c.owner, c.repo)
	}
	return release, err
}

func (c *codeberg) listReleases(limit int) ([]*gitea.Release, error) {
	releases, _, err := c.client.ListReleases(c.owner, c.repo, gitea.ListReleasesOptions{
		ListOptions: gitea.ListOptions{PageSize: limit},
	})
	return releases, err
}

func (c *codeberg) Fetch(opts *FetchOpts) (*File, error) {
	release, err := c.releaseLane().release(cmp.Or(opts.Version, c.tag), opts.ReleaseTagPrefix)
	if err != nil {
		return nil, err
	}
	log.Debugf("Loaded %s release %q for %s/%s with %d attachments", c.name, release.TagName, c.owner, c.repo, len(release.Attachments))

	candidates := make([]*assets.Asset, 0, len(release.Attachments))
	for _, a := range release.Attachments {
		candidates = append(candidates, &assets.Asset{Name: a.Name, URL: a.DownloadURL})
	}

	return fetchReleaseAsset(opts, releaseFetch{
		provider:    c.name,
		repo:        c.owner + "/" + c.repo,
		name:        c.repo,
		version:     release.TagName,
		publishedAt: codebergPublishedAt(release),
		candidates:  candidates,
		headers:     tokenAuthHeaders(c.token),
	})
}

func (c *codeberg) GetLatestVersion() (*ReleaseInfo, error) {
	log.Debugf("Getting latest release for %s/%s", c.owner, c.repo)
	release, err := c.latestRelease()
	if err != nil {
		return nil, err
	}
	return codebergReleaseInfo(release), nil
}

func (c *codeberg) ListReleases(limit int) ([]*ReleaseInfo, error) {
	releases, err := c.listReleases(limit)
	if err != nil {
		return nil, err
	}
	return releaseInfos(releases, codebergReleaseInfo), nil
}

func (c *codeberg) GetID() string {
	return c.id
}

func codebergPublishedAt(release *gitea.Release) *time.Time {
	published := release.PublishedAt
	if published.IsZero() {
		return nil
	}
	return &published
}

func codebergReleaseInfo(release *gitea.Release) *ReleaseInfo {
	return &ReleaseInfo{
		Version:     release.TagName,
		URL:         release.HTMLURL,
		Assets:      releaseAssetNames(release.Attachments, func(a *gitea.Attachment) string { return a.Name }),
		PublishedAt: codebergPublishedAt(release),
		Prerelease:  release.IsPrerelease,
	}
}

func newCodeberg(u *url.URL, httpClient *http.Client) (Provider, error) {
	return newForge(u, idCodeberg, "Codeberg", os.Getenv("CODEBERG_TOKEN"), httpClient)
}

// newForgejo serves any Forgejo host. It never reads CODEBERG_TOKEN, which
// would send that credential to another host.
func newForgejo(u *url.URL, httpClient *http.Client) (Provider, error) {
	hostEnvVar := "FORGEJO_TOKEN_" + strings.ReplaceAll(u.Hostname(), ".", "_")
	token := cmp.Or(os.Getenv(hostEnvVar), os.Getenv("FORGEJO_TOKEN"))
	return newForge(u, idForgejo, "Forgejo", token, httpClient)
}

// newForge builds the client without contacting the server.
func newForge(u *url.URL, id, name, token string, httpClient *http.Client) (Provider, error) {
	segments := providerPathSegments(u)
	if len(segments) < 2 {
		return nil, fmt.Errorf("error parsing %s URL %s, can't find owner and repo", name, u.String())
	}

	tag := releaseTagFromSegments(segments)

	baseURL := fmt.Sprintf("https://%s/", u.Host)

	options := []gitea.ClientOption{
		gitea.SetHTTPClient(httpClient),
		gitea.SetUserAgent(forgeUserAgent),
		// An empty version skips the SDK's server version checks.
		gitea.SetGiteaVersion(""),
	}
	if token != "" {
		options = append(options, gitea.SetToken(token))
	}
	client, err := gitea.NewClient(baseURL, options...)
	if err != nil {
		return nil, fmt.Errorf("error initializing %s client: %w", name, err)
	}

	return &codeberg{id: id, name: name, client: client, owner: segments[0], repo: segments[1], tag: tag, token: token}, nil
}
