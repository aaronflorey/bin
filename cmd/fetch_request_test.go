package cmd

import (
	"testing"

	"github.com/aaronflorey/bin/pkg/providers"
)

func TestResolveFetchRequestTreatsEveryForgeReleaseURLAsExplicit(t *testing.T) {
	for _, tc := range []struct {
		url, wantURL, wantVersion string
	}{
		{"github.com/acme/tool/releases/tag/1.2.3", "github.com/acme/tool", "1.2.3"},
		{"https://github.com/o/r/releases/tag/v2.0.0", "github.com/o/r", "v2.0.0"},
		{"https://codeberg.org/o/r/releases/tag/v2.0.0", "https://codeberg.org/o/r/releases/tag/v2.0.0", "v2.0.0"},
		{"https://gitlab.com/o/r/-/releases/v2.0.0", "https://gitlab.com/o/r/-/releases/v2.0.0", "v2.0.0"},
		{"https://example.test/o/r/releases/tag/v2.0.0", "https://example.test/o/r/releases/tag/v2.0.0", ""},
		{"https://codeberg.org/o/r", "https://codeberg.org/o/r", ""},
	} {
		got := resolveFetchRequest(tc.url, "", providers.FetchOpts{})
		if got.url != tc.wantURL || got.requestedVersion != tc.wantVersion || got.fetchOpts.Version != tc.wantVersion {
			t.Errorf("resolveFetchRequest(%q) = url %q version %q (fetch %q), want url %q version %q", tc.url, got.url, got.requestedVersion, got.fetchOpts.Version, tc.wantURL, tc.wantVersion)
		}
		if tc.wantVersion != "" && got.fetchOpts.ReleaseTagPrefix == "" {
			t.Errorf("resolveFetchRequest(%q) did not fix the release lane", tc.url)
		}
		if tc.wantVersion == "1.2.3" && got.fetchOpts.ReleaseTagPrefix != providers.BareReleaseTagPrefix {
			t.Errorf("resolveFetchRequest(%q) prefix = %q, want the explicit bare lane", tc.url, got.fetchOpts.ReleaseTagPrefix)
		}
	}
}
