package providers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/oauth2"
)

const providerRequestTimeout = 30 * time.Second

// maxMetadataBytes bounds JSON metadata responses (release indexes, tag pages).
const maxMetadataBytes = 4 << 20

// newProviderHTTPClient returns the client for API and metadata requests, which
// are expected to finish within providerRequestTimeout.
func newProviderHTTPClient() *http.Client {
	return &http.Client{Timeout: providerRequestTimeout}
}

func newProviderOAuthHTTPClient(token string) *http.Client {
	client := newProviderHTTPClient()
	client.Transport = &oauth2.Transport{
		Source: oauth2.StaticTokenSource(&oauth2.Token{AccessToken: token}),
		Base:   http.DefaultTransport,
	}
	return client
}

func newProviderRequestContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), providerRequestTimeout)
}

// getBounded performs a GET and returns the body of a 2xx response, failing
// when it is larger than limit bytes.
func getBounded(client *http.Client, rawURL string, headers map[string]string, limit int64) ([]byte, error) {
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode > 299 {
		snippet := string(body[:min(len(body), 200)])
		return nil, fmt.Errorf("unexpected status %d from %s: %s", resp.StatusCode, rawURL, snippet)
	}
	if int64(len(body)) > limit {
		return nil, fmt.Errorf("response from %s exceeds %d bytes", rawURL, limit)
	}
	return body, nil
}

func getJSON(client *http.Client, rawURL string, out any) error {
	body, err := getBounded(client, rawURL, nil, maxMetadataBytes)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("decoding %s: %w", rawURL, err)
	}
	return nil
}

func providerPathSegments(u *url.URL) []string {
	return strings.FieldsFunc(u.Path, func(r rune) bool { return r == '/' })
}

func hostIsOrSubdomain(host, target string) bool {
	host = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	target = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(target)), ".")
	if host == "" || target == "" {
		return false
	}
	return host == target || strings.HasSuffix(host, "."+target)
}

// ReleaseTagFromURL returns the release tag a GitHub, GitLab, Codeberg or
// Forgejo URL points at, or "" when source names no release or another provider handles it.
func ReleaseTagFromURL(source, forced string) string {
	id, u, err := detect(source, forced)
	if err != nil || u == nil {
		return ""
	}
	switch id {
	case idGitLab:
		return gitLabReleaseTagFromSegments(providerPathSegments(u))
	case idGitHub, idCodeberg, idForgejo:
		return releaseTagFromSegments(providerPathSegments(u))
	}
	return ""
}

// ReleaseInstallURL returns the URL that installs release when passed to
// `bin install`. GitLab release metadata does not carry an installable URL, so
// it is built from source, keeping its host and query.
func ReleaseInstallURL(providerID, source string, release *ReleaseInfo) (string, error) {
	if providerID == idGitLab {
		return gitLabReleaseURL(source, release.Version)
	}
	if release.URL == "" {
		return "", errors.New("the provider returned none")
	}
	return release.URL, nil
}

func gitLabReleaseURL(source, tag string) (string, error) {
	u, err := parseSourceURL(source)
	if err != nil {
		return "", err
	}
	segments := providerPathSegments(u)
	if u.Host == "" || len(segments) < 2 || tag == "" {
		return "", fmt.Errorf("source or release metadata is missing the GitLab host, project or tag")
	}

	u.Path = "/" + strings.Join(segments[:2], "/") + "/-/releases/" + tag
	u.RawPath = ""
	return u.String(), nil
}

func releaseTagFromSegments(segments []string) string {
	for i := 0; i+2 < len(segments); i++ {
		if segments[i] != "releases" {
			continue
		}
		if segments[i+1] == "tag" {
			return strings.Join(segments[i+2:], "/")
		}
		if segments[i+1] == "download" {
			end := len(segments)
			if end > i+3 {
				end-- // The last segment names the release asset.
			}
			return strings.Join(segments[i+2:end], "/")
		}
	}
	return ""
}

func gitLabReleaseTagFromSegments(segments []string) string {
	for i := 0; i+1 < len(segments); i++ {
		if segments[i] == "releases" {
			return strings.Join(segments[i+1:], "/")
		}
	}
	return ""
}
