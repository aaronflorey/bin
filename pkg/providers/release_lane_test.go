package providers

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	gitlab "gitlab.com/gitlab-org/api/client-go"
)

func TestReleaseLanePrefersTagThenPrefixThenLatest(t *testing.T) {
	var calls []string
	lane := releaseLane[string]{
		repo:  "acme/tool",
		tagOf: func(tag string) string { return tag },
		byTag: func(tag string) (string, error) {
			calls = append(calls, "tag:"+tag)
			return tag, nil
		},
		latest: func() (string, error) {
			calls = append(calls, "latest")
			return "latest-release", nil
		},
		list: func(int) ([]string, error) {
			calls = append(calls, "list")
			return []string{"tool-v2.0.0", "v1.5.0", "v1.4.0"}, nil
		},
	}

	for _, test := range []struct {
		name, tag, prefix, want string
		wantCalls               []string
	}{
		{"explicit tag wins over prefix", "v1.0.0", "tool-v", "v1.0.0", []string{"tag:v1.0.0"}},
		{"prefix picks newest in lane", "", "tool-v", "tool-v2.0.0", []string{"list"}},
		{"prefix lane without the other tags", "", "v", "v1.5.0", []string{"list"}},
		{"latest without tag or prefix", "", "", "latest-release", []string{"latest"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			calls = nil
			got, err := lane.release(test.tag, test.prefix)
			if err != nil || got != test.want || !slices.Equal(calls, test.wantCalls) {
				t.Fatalf("release = %q, %v with calls %v; want %q with calls %v", got, err, calls, test.want, test.wantCalls)
			}
		})
	}

	if _, err := lane.release("", "missing-"); !errors.Is(err, ErrNoReleaseInLane) || !strings.Contains(err.Error(), "does not have a release with prefix") {
		t.Fatalf("missing prefix lane error = %v", err)
	}

	lane.list = nil
	calls = nil
	if got, err := lane.release("", "tool-v"); err != nil || got != "latest-release" {
		t.Fatalf("provider without release history = %q, %v; want latest release", got, err)
	}
}

func TestHashiCorpLatestIgnoresPrereleasesAndComparesNumerically(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"versions": map[string]any{
			"1.9.0":        map[string]any{"version": "1.9.0"},
			"1.10.0":       map[string]any{"version": "1.10.0"},
			"1.11.0-rc1":   map[string]any{"version": "1.11.0-rc1"},
			"1.11.0+ent":   map[string]any{"version": "1.11.0+ent"},
			"not-a-semver": map[string]any{"version": "not-a-semver"},
		}})
	}))
	defer server.Close()

	baseURL, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	release, err := (&hashiCorp{client: server.Client(), repo: "tool", baseURL: baseURL}).GetLatestVersion()
	if err != nil || release.Version != "1.10.0" {
		t.Fatalf("latest = %+v, %v; want 1.10.0", release, err)
	}
}

// GitLab omits X-Total-Pages on large listings; paging has to follow the
// next-page header instead.
func TestGitLabCandidatesFollowPackageFilePagesWithoutTotalPages(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/projects/acme/tool"):
			_ = json.NewEncoder(w).Encode(map[string]any{"visibility": "public", "web_url": "https://gitlab.test/acme/tool"})
		case strings.HasSuffix(r.URL.Path, "/projects/acme/tool/packages"):
			_ = json.NewEncoder(w).Encode([]map[string]any{{"id": 7, "name": "tool", "version": "1.0.0", "package_type": "generic"}})
		case strings.HasSuffix(r.URL.Path, "/packages/7/package_files"):
			if r.URL.Query().Get("page") == "2" {
				_ = json.NewEncoder(w).Encode([]map[string]any{{"file_name": "tool_linux_arm64"}})
				return
			}
			w.Header().Set("X-Next-Page", "2")
			_ = json.NewEncoder(w).Encode([]map[string]any{{"file_name": "tool_linux_amd64"}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client, err := gitlab.NewClient("", gitlab.WithBaseURL(server.URL+"/api/v4/"), gitlab.WithHTTPClient(server.Client()))
	if err != nil {
		t.Fatal(err)
	}
	g := &gitLab{client: client, owner: "acme", repo: "tool"}
	candidates, err := g.candidates(&gitlab.Release{TagName: "v1.0.0"})
	if err != nil {
		t.Fatalf("candidates: %v", err)
	}

	var names []string
	for _, candidate := range candidates {
		names = append(names, candidate.Name)
	}
	if !slices.Equal(names, []string{"tool_linux_amd64", "tool_linux_arm64"}) {
		t.Fatalf("candidates = %v", names)
	}
}
