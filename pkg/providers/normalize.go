package providers

import (
	"fmt"
	"strings"
)

// NormalizeGitHubURL rewrites a source handled by the GitHub provider to
// github.com/owner/repo. Any other source, including a docker or goinstall
// source that happens to be hosted on github.com, is returned unchanged.
func NormalizeGitHubURL(rawURL, provider string) string {
	if strings.TrimSpace(rawURL) == "" {
		return rawURL
	}

	id, u, err := detect(rawURL, provider)
	if err != nil || id != idGitHub {
		return rawURL
	}

	segments := providerPathSegments(u)
	if len(segments) < 2 {
		return rawURL
	}
	return fmt.Sprintf("github.com/%s/%s", segments[0], segments[1])
}
