package providers

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/aaronflorey/bin/pkg/spinner"
	"github.com/caarlos0/log"
	"github.com/distribution/reference"
	"github.com/docker/docker/api/types/image"
	"github.com/docker/docker/client"
	"github.com/docker/docker/pkg/jsonmessage"
	"github.com/hashicorp/go-version"
)

const (
	dockerHubDomain  = "docker.io"
	dockerHubTagsURL = "https://registry.hub.docker.com/v2/repositories/%s/tags?page_size=100"
)

// dockerImagePattern keeps image names and tags safe to embed in the wrapper
// script's shell or batch command line.
var dockerImagePattern = regexp.MustCompile(`^[A-Za-z0-9._:/-]+$`)

type docker struct {
	client    *client.Client
	repo, tag string
}

type dockerHubTag struct {
	Name        string    `json:"name"`
	LastUpdated time.Time `json:"last_updated"`
}

type dockerHubTagResponse struct {
	Next    string         `json:"next"`
	Results []dockerHubTag `json:"results"`
}

func (d *docker) Fetch(opts *FetchOpts) (*File, error) {
	tag := cmp.Or(opts.Version, d.tag)
	log.Infof("Pulling docker image %s:%s", d.repo, tag)

	// Pulls stream for as long as the image takes to download, so they are not
	// bound by the metadata request timeout.
	out, err := d.client.ImageCreate(context.Background(), fmt.Sprintf("%s:%s", d.repo, tag), image.CreateOptions{})
	if err != nil {
		return nil, err
	}
	defer out.Close()

	err = jsonmessage.DisplayJSONMessagesStream(out, spinner.Writer(os.Stderr), os.Stdout.Fd(), false, nil)
	if err != nil {
		return nil, err
	}

	name := getImageName(d.repo)
	return &File{
		Data:        strings.NewReader(dockerWrapperScript(d.repo, tag)),
		Name:        name,
		SourceAsset: name,
		Version:     tag,
	}, nil
}

func (d *docker) GetLatestVersion() (*ReleaseInfo, error) {
	hubRepo, err := dockerHubRepoPath(d.repo)
	if err != nil {
		log.Debugf("Not checking for newer tags of %s:%s: %v", d.repo, d.tag, err)
		return &ReleaseInfo{
			Version: d.tag,
			URL:     fmt.Sprintf("docker://%s:%s", d.repo, d.tag),
		}, nil
	}

	tags, err := getDockerHubTags(hubRepo)
	if err != nil {
		return nil, err
	}

	latestTag, publishedAt := latestDockerTag(d.tag, tags)

	return &ReleaseInfo{
		Version:     latestTag,
		URL:         fmt.Sprintf("docker://%s:%s", d.repo, latestTag),
		PublishedAt: publishedAt,
	}, nil
}

func (d *docker) Cleanup(opts *CleanupOpts) error {
	ref := fmt.Sprintf("%s:%s", d.repo, cmp.Or(opts.Version, d.tag))
	ctx, cancel := newProviderRequestContext()
	defer cancel()

	_, err := d.client.ImageRemove(ctx, ref, image.RemoveOptions{PruneChildren: true})
	return err
}

func (d *docker) GetID() string {
	return idDocker
}

func newDocker(imageURL string) (Provider, error) {
	repo, tag, err := parseImage(imageURL)
	if err != nil {
		return nil, err
	}

	c, err := client.NewClientWithOpts(client.FromEnv)
	if err != nil {
		return nil, err
	}

	return &docker{repo: repo, tag: tag, client: c}, nil
}

func getDockerHubTags(repo string) ([]dockerHubTag, error) {
	httpClient := newProviderHTTPClient()
	next := fmt.Sprintf(dockerHubTagsURL, repo)
	tags := []dockerHubTag{}

	for next != "" {
		var payload dockerHubTagResponse
		if err := getJSON(httpClient, next, &payload); err != nil {
			return nil, fmt.Errorf("failed to query docker tags: %w", err)
		}
		tags = append(tags, payload.Results...)
		next = payload.Next
	}

	return tags, nil
}

// latestDockerTag returns the highest version-like tag when it is newer than
// current, falling back to "latest" when no tag parses as a version.
func latestDockerTag(current string, tags []dockerHubTag) (string, *time.Time) {
	latestTag := current
	latestTime := tagPublishedAt(current, tags)

	var latestVersion *version.Version
	if currentVersion, err := version.NewVersion(current); err == nil {
		latestVersion = currentVersion
	}

	for _, tag := range tags {
		candidate, err := version.NewVersion(tag.Name)
		if err != nil {
			continue
		}

		if latestVersion == nil || candidate.GreaterThan(latestVersion) {
			latestVersion = candidate
			latestTag = tag.Name
			t := tag.LastUpdated
			latestTime = &t
		}
	}

	if latestVersion == nil {
		if published := tagPublishedAt("latest", tags); published != nil {
			return "latest", published
		}
	}
	return latestTag, latestTime
}

// dockerHubRepoPath returns the Docker Hub repository path of repo, or an
// error for images on other registries, whose tags cannot be listed.
func dockerHubRepoPath(repo string) (string, error) {
	named, err := reference.ParseNormalizedNamed(repo)
	if err != nil {
		return "", fmt.Errorf("invalid docker repository %q: %w", repo, err)
	}
	if domain := reference.Domain(named); domain != dockerHubDomain {
		return "", fmt.Errorf("docker registry %q is not supported for tag discovery", domain)
	}
	return reference.Path(named), nil
}

func tagPublishedAt(name string, tags []dockerHubTag) *time.Time {
	for _, tag := range tags {
		if tag.Name == name {
			t := tag.LastUpdated
			return &t
		}
	}
	return nil
}

// parseImage splits an image reference into repository and tag, defaulting the
// tag to "latest". Docker Hub repositories keep their "library/" namespace.
func parseImage(imageURL string) (repo, tag string, err error) {
	named, err := reference.ParseNormalizedNamed(imageURL)
	if err != nil {
		return "", "", fmt.Errorf("invalid docker image %q: %w", imageURL, err)
	}
	if _, ok := named.(reference.Digested); ok {
		return "", "", fmt.Errorf("docker image %q: digests are not supported, use a tag", imageURL)
	}
	tagged := reference.TagNameOnly(named).(reference.Tagged)

	repo = named.Name()
	if reference.Domain(named) == dockerHubDomain {
		repo = reference.Path(named)
	}
	tag = tagged.Tag()
	if !dockerImagePattern.MatchString(repo) || !dockerImagePattern.MatchString(tag) {
		return "", "", fmt.Errorf("invalid docker image %q", imageURL)
	}
	return repo, tag, nil
}

func dockerWrapperScript(repo, tag string) string {
	tpl := os.Getenv("BIN_DOCKER_RUN_TEMPLATE")
	if strings.TrimSpace(tpl) == "" {
		tpl = defaultDockerRunTemplate
	}
	return fmt.Sprintf(tpl, repo, tag)
}

func getImageName(repo string) string {
	return path.Base(repo) + dockerWrapperSuffix
}
