package providers

import (
	"cmp"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/aaronflorey/bin/pkg/assets"
	"github.com/caarlos0/log"
	"github.com/yuin/goldmark"
	goldast "github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
	gitlab "gitlab.com/gitlab-org/api/client-go"
)

type gitLab struct {
	client *gitlab.Client
	token  string
	owner  string
	repo   string
	tag    string
}

func (g *gitLab) projectPath() string {
	return g.owner + "/" + g.repo
}

func (g *gitLab) releaseLane() releaseLane[*gitlab.Release] {
	return releaseLane[*gitlab.Release]{
		repo:  g.projectPath(),
		tagOf: func(r *gitlab.Release) string { return r.TagName },
		byTag: func(tag string) (*gitlab.Release, error) {
			ctx, cancel := newProviderRequestContext()
			defer cancel()
			release, _, err := g.client.Releases.GetRelease(g.projectPath(), tag, gitlab.WithContext(ctx))
			return release, err
		},
		latest: g.latestRelease,
		list:   g.listReleases,
	}
}

func (g *gitLab) latestRelease() (*gitlab.Release, error) {
	ctx, cancel := newProviderRequestContext()
	defer cancel()

	release, resp, err := g.client.Releases.GetLatestRelease(g.projectPath(), gitlab.WithContext(ctx))
	if resp != nil && resp.StatusCode == http.StatusNotFound {
		return nil, errNoReleases(g.owner, g.repo)
	}
	if err != nil {
		return nil, err
	}
	if release == nil {
		return nil, fmt.Errorf("no release metadata found for %s/%s", g.owner, g.repo)
	}
	return release, nil
}

func (g *gitLab) listReleases(limit int) ([]*gitlab.Release, error) {
	ctx, cancel := newProviderRequestContext()
	defer cancel()

	releases, resp, err := g.client.Releases.ListReleases(g.projectPath(), &gitlab.ListReleasesOptions{
		ListOptions: gitlab.ListOptions{PerPage: limit},
		Sort:        gitlab.Ptr("desc"),
	}, gitlab.WithContext(ctx))
	if resp != nil && resp.StatusCode == http.StatusNotFound {
		return nil, errNoReleases(g.owner, g.repo)
	}
	return releases, err
}

func (g *gitLab) Fetch(opts *FetchOpts) (*File, error) {
	release, err := g.releaseLane().release(cmp.Or(opts.Version, g.tag), opts.ReleaseTagPrefix)
	if err != nil {
		return nil, err
	}
	log.Debugf("Loaded GitLab release %q for %s/%s", release.TagName, g.owner, g.repo)

	candidates, err := g.candidates(release)
	if err != nil {
		return nil, err
	}
	log.Debugf("Collected %d GitLab candidate assets for %s/%s", len(candidates), g.owner, g.repo)

	headers := map[string]string{}
	if g.token != "" {
		headers["PRIVATE-TOKEN"] = g.token
	}
	return fetchReleaseAsset(opts, releaseFetch{
		provider:    "GitLab",
		repo:        g.projectPath(),
		name:        g.repo,
		version:     release.TagName,
		publishedAt: gitLabPublishedAt(release),
		candidates:  candidates,
		headers:     headers,
	})
}

// candidates collects the release's downloadable files: package files, release
// asset links, and links in the release description, deduplicated by URL.
func (g *gitLab) candidates(release *gitlab.Release) ([]*assets.Asset, error) {
	projectCtx, cancel := newProviderRequestContext()
	project, _, err := g.client.Projects.GetProject(g.projectPath(), &gitlab.GetProjectOptions{}, gitlab.WithContext(projectCtx))
	cancel()
	if err != nil {
		return nil, err
	}
	projectIsPublic := g.token == "" || project.Visibility == "" || project.Visibility == gitlab.PublicVisibility
	log.Debugf("Project is public: %v", projectIsPublic)

	var candidates []*assets.Asset
	seenURLs := map[string]struct{}{}
	add := func(name, displayName, assetURL string) {
		if _, exists := seenURLs[assetURL]; exists {
			return
		}
		seenURLs[assetURL] = struct{}{}
		asset := &assets.Asset{Name: name, DisplayName: displayName, URL: assetURL}
		candidates = append(candidates, asset)
		log.Debugf("Adding %s with URL %s", asset, asset.URL)
	}

	if projectIsPublic || project.PackagesEnabled {
		if err := g.addPackageFiles(release, add); err != nil {
			return nil, err
		}
	}

	projectUploadsURL := fmt.Sprintf("%s/uploads/", project.WebURL)
	visible := func(assetURL string) bool {
		return projectIsPublic || !strings.HasPrefix(assetURL, projectUploadsURL)
	}
	for _, link := range release.Assets.Links {
		if visible(link.URL) {
			add(link.Name, fmt.Sprintf("%s (asset link)", link.Name), link.URL)
		}
	}

	node := goldmark.DefaultParser().Parse(text.NewReader([]byte(release.Description)))
	err = goldast.Walk(node, func(n goldast.Node, entering bool) (goldast.WalkStatus, error) {
		if link, ok := n.(*goldast.Link); ok && entering {
			name := string(link.Title)
			if assetURL := string(link.Destination); visible(assetURL) {
				add(name, fmt.Sprintf("%s (from release description)", name), assetURL)
			}
		}
		return goldast.WalkContinue, nil
	})
	if err != nil {
		return nil, err
	}
	return candidates, nil
}

// addPackageFiles adds the files of the project packages published for the
// release tag. A forbidden package listing is treated as having no packages.
func (g *gitLab) addPackageFiles(release *gitlab.Release, add func(name, displayName, assetURL string)) error {
	projectPath := g.projectPath()
	packagesCtx, cancel := newProviderRequestContext()
	packages, resp, err := g.client.Packages.ListProjectPackages(projectPath, &gitlab.ListProjectPackagesOptions{
		OrderBy: gitlab.Ptr("version"),
		Sort:    gitlab.Ptr("desc"),
	}, gitlab.WithContext(packagesCtx))
	cancel()
	if err != nil && (resp == nil || resp.StatusCode != http.StatusForbidden) {
		return err
	}

	tagVersion := strings.TrimPrefix(release.TagName, "v")
	for _, pkg := range packages {
		if strings.TrimPrefix(pkg.Version, "v") != tagVersion {
			continue
		}
		files, err := gitlab.ScanAndCollect(func(page gitlab.PaginationOptionFunc) ([]*gitlab.PackageFile, *gitlab.Response, error) {
			ctx, cancel := newProviderRequestContext()
			defer cancel()
			return g.client.Packages.ListPackageFiles(projectPath, pkg.ID, &gitlab.ListPackageFilesOptions{}, page, gitlab.WithContext(ctx))
		})
		if err != nil {
			return err
		}
		for _, file := range files {
			assetURL := fmt.Sprintf("%sprojects/%s/packages/%s/%s/%s/%s",
				g.client.BaseURL().String(),
				url.PathEscape(projectPath),
				pkg.PackageType,
				pkg.Name,
				pkg.Version,
				file.FileName,
			)
			add(file.FileName, fmt.Sprintf("%s (%s package)", file.FileName, pkg.PackageType), assetURL)
		}
	}
	return nil
}

func (g *gitLab) GetID() string {
	return idGitLab
}

func (g *gitLab) GetLatestVersion() (*ReleaseInfo, error) {
	log.Debugf("Getting latest release for %s/%s", g.owner, g.repo)
	release, err := g.latestRelease()
	if err != nil {
		return nil, err
	}
	return gitLabReleaseInfo(release), nil
}

func (g *gitLab) ListReleases(limit int) ([]*ReleaseInfo, error) {
	releases, err := g.listReleases(limit)
	if err != nil {
		return nil, err
	}
	return releaseInfos(releases, gitLabReleaseInfo), nil
}

func gitLabPublishedAt(release *gitlab.Release) *time.Time {
	if release.ReleasedAt != nil {
		return release.ReleasedAt
	}
	return release.CreatedAt
}

func gitLabReleaseInfo(release *gitlab.Release) *ReleaseInfo {
	url := release.Links.Self
	if url == "" {
		url = release.TagPath
	}

	return &ReleaseInfo{
		Version:     release.TagName,
		URL:         url,
		Assets:      releaseAssetNames(release.Assets.Links, func(link *gitlab.ReleaseLink) string { return link.Name }),
		PublishedAt: gitLabPublishedAt(release),
	}
}

func newGitLab(u *url.URL) (Provider, error) {
	segments := providerPathSegments(u)
	if len(segments) < 2 {
		return nil, fmt.Errorf("error parsing GitLab URL %s, can't find owner and repo", u.String())
	}

	tag := gitLabReleaseTagFromSegments(segments)

	token := os.Getenv("GITLAB_TOKEN")
	hostnameSpecificEnvVarName := fmt.Sprintf("GITLAB_TOKEN_%s", strings.ReplaceAll(u.Hostname(), `.`, "_"))
	hostnameSpecificToken := os.Getenv(hostnameSpecificEnvVarName)
	if hostnameSpecificToken != "" {
		token = hostnameSpecificToken
	}
	client, err := gitlab.NewClient(token,
		gitlab.WithBaseURL(fmt.Sprintf("https://%s/api/v4", u.Hostname())),
		gitlab.WithHTTPClient(newProviderHTTPClient()),
	)
	if err != nil {
		return nil, err
	}
	return &gitLab{client: client, token: token, owner: segments[0], repo: segments[1], tag: tag}, nil
}
