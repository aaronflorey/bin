package cmd

import (
	"errors"
	"fmt"
	"runtime"
	"testing"

	"github.com/aaronflorey/bin/pkg/config"
	"github.com/aaronflorey/bin/pkg/providers"
)

func TestDiscoverRelease(t *testing.T) {
	compatible := []string{fmt.Sprintf("tool_%s_%s.tar.gz", runtime.GOOS, runtime.GOARCH)}
	incompatible := []string{"tool_plan9_mips.tar.gz"}

	tests := []struct {
		name     string
		provider providers.Provider
		want     string
	}{
		{
			name: "latest release wins over newer prerelease lanes",
			provider: &staticProvider{
				release: &providers.ReleaseInfo{Version: "v1.6.1", Assets: compatible},
				history: []*providers.ReleaseInfo{
					{Version: "v1.7.0-rc1", Assets: compatible, Prerelease: true},
					{Version: "v1.6.1", Assets: compatible},
					{Version: "0.6.0", Assets: compatible},
				},
			},
			want: "v1.6.1",
		},
		{
			name: "latest release without a host asset falls back to the newest stable one with one",
			provider: &staticProvider{
				release: &providers.ReleaseInfo{Version: "v2.0.0", Assets: incompatible},
				history: []*providers.ReleaseInfo{
					{Version: "v2.1.0-rc.1", Assets: compatible, Prerelease: true},
					{Version: "v2.0.0", Assets: incompatible},
					{Version: "1.9.0", Assets: compatible},
					{Version: "pi-v1.0.0", Assets: compatible},
				},
			},
			want: "1.9.0",
		},
		{
			name: "only prereleases",
			provider: &staticProvider{
				err: errors.New("no latest release"),
				history: []*providers.ReleaseInfo{
					{Version: "v3.0.0-rc.1", Assets: compatible, Prerelease: true},
					{Version: "v3.0.0-beta.1", Assets: compatible, Prerelease: true},
				},
			},
			want: "v3.0.0-rc.1",
		},
		{
			name: "no release has a host asset",
			provider: &staticProvider{
				history: []*providers.ReleaseInfo{{Version: "v1.0.0", Assets: incompatible}},
			},
		},
		{
			name:     "provider without release history",
			provider: testFetchProvider{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			holdNewProvider(t)
			newProvider = func(_, _ string) (providers.Provider, error) { return tt.provider, nil }

			got, err := discoverRelease("github.com/acme/tool", "github", providers.FetchOpts{NonInteractive: true})
			if err != nil || got != tt.want {
				t.Fatalf("discoverRelease() = %q, %v; want %q", got, err, tt.want)
			}
		})
	}
}

func TestExistingBinaryForInstallMatchesReleaseTagPrefix(t *testing.T) {
	bins := map[string]*config.Binary{
		"/tmp/tool":    {Path: "/tmp/tool", URL: "github.com/acme/tool", ReleaseTagPrefix: "v"},
		"/tmp/tool-pi": {Path: "/tmp/tool-pi", URL: "github.com/acme/tool", ReleaseTagPrefix: "pi-v"},
	}

	matched := existingBinaryForInstall(bins, "github.com/acme/tool", "", "", "pi-v")
	if matched == nil || matched.Path != "/tmp/tool-pi" {
		t.Fatalf("unexpected match: %+v", matched)
	}
}

func TestExistingBinaryForInstallMatchesEffectiveStoredReleaseLane(t *testing.T) {
	bins := map[string]*config.Binary{
		"/tmp/tool-nightly": {
			Path:             "/tmp/tool-nightly",
			URL:              "github.com/acme/tool",
			Version:          "v2.18.0-a734383d-nightly",
			ReleaseTagPrefix: "v",
		},
	}

	matched := existingBinaryForInstall(bins, "github.com/acme/tool", "", "", "nightly")
	if matched == nil || matched.Path != "/tmp/tool-nightly" {
		t.Fatalf("unexpected match: %+v", matched)
	}
}

func TestExistingBinaryForInstallMatchesEffectiveStoredReleaseLaneWithEmptyLegacyPrefix(t *testing.T) {
	bins := map[string]*config.Binary{
		"/tmp/tool-rc": {
			Path:             "/tmp/tool-rc",
			URL:              "github.com/acme/tool",
			Version:          "1.2.3-rc.1",
			ReleaseTagPrefix: "",
		},
	}

	matched := existingBinaryForInstall(bins, "github.com/acme/tool", "", "", "rc")
	if matched == nil || matched.Path != "/tmp/tool-rc" {
		t.Fatalf("unexpected match: %+v", matched)
	}
}

func TestExistingBinaryForInstallKeepsPrefixedPrereleaseOnOwnLane(t *testing.T) {
	bins := map[string]*config.Binary{
		"/tmp/tool-bare-rc": {
			Path:             "/tmp/tool-bare-rc",
			URL:              "github.com/acme/tool",
			Version:          "1.2.3-rc.1",
			ReleaseTagPrefix: "",
		},
		"/tmp/tool-v-rc": {
			Path:             "/tmp/tool-v-rc",
			URL:              "github.com/acme/tool",
			Version:          "v1.2.3-rc.1",
			ReleaseTagPrefix: "v-rc",
		},
		"/tmp/tool-pi-v-rc": {
			Path:             "/tmp/tool-pi-v-rc",
			URL:              "github.com/acme/tool",
			Version:          "pi-v1.2.3-rc.1",
			ReleaseTagPrefix: "pi-v",
		},
	}

	matched := existingBinaryForInstall(bins, "github.com/acme/tool", "", "", "pi-v-rc")
	if matched == nil || matched.Path != "/tmp/tool-pi-v-rc" {
		t.Fatalf("unexpected match: %+v", matched)
	}

	if got := existingBinaryForInstall(bins, "github.com/acme/tool", "", "", "v-rc"); got == nil || got.Path != "/tmp/tool-v-rc" {
		t.Fatalf("unexpected v-rc match: %+v", got)
	}
	if got := existingBinaryForInstall(bins, "github.com/acme/tool", "", "", "rc"); got == nil || got.Path != "/tmp/tool-bare-rc" {
		t.Fatalf("unexpected rc match: %+v", got)
	}
}
