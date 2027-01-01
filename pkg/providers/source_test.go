package providers

import (
	"errors"
	"strings"
	"testing"
)

func TestDetectChoosesProviderFromSource(t *testing.T) {
	for _, test := range []struct {
		name, source, forced, want string
	}{
		{"github host", "github.com/acme/tool", "", idGitHub},
		{"github subdomain with scheme", "HTTPS://www.github.com/acme/tool", "", idGitHub},
		{"gitlab", "https://gitlab.com/acme/tool", "", idGitLab},
		{"codeberg", "codeberg.org/acme/tool", "", idCodeberg},
		{"forgejo", "code.forgejo.org/acme/tool", "", idForgejo},
		{"forced forgejo on unknown host", "https://git.example.test/acme/tool", idForgejo, idForgejo},
		{"unforced self-hosted forge", "https://git.example.test/acme/tool", "", idGeneric},
		{"hashicorp", "https://releases.hashicorp.com/terraform", "", idHashiCorp},
		{"unknown https host", "https://downloads.example.test/tool", "", idGeneric},
		{"plain http host", "http://downloads.example.test/tool", "", idGeneric},
		{"similar hostname", "https://notgithub.com/acme/tool", "", idGeneric},
		{"forced forge on unknown host", "https://git.example.test/acme/tool", idGitLab, idGitLab},
		{"forced generic on forge host", "github.com/acme/tool", idGeneric, idGeneric},
		{"forced forge beats another forge host", "github.com/acme/tool", idGitLab, idGitLab},
		{"forced goinstall beats forge host", "github.com/acme/tool/cmd/x", idGoInstall, idGoInstall},
		{"forced docker beats goinstall scheme", "goinstall://example.test/tool", idDocker, idDocker},
		{"docker scheme", "docker://alpine", "", idDocker},
		{"docker scheme any case", "Docker://alpine", "", idDocker},
		{"forced docker", "alpine", idDocker, idDocker},
		{"goinstall scheme", "goinstall://example.test/tool", "", idGoInstall},
		{"forced goinstall", "example.test/tool", idGoInstall, idGoInstall},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, _, err := detect(test.source, test.forced)
			if err != nil || got != test.want {
				t.Fatalf("detect(%q, %q) = %q, %v; want %q", test.source, test.forced, got, err, test.want)
			}
		})
	}
}

func TestDetectRejectsUnknownForcedProvider(t *testing.T) {
	if id, _, err := detect("github.com/acme/tool", "githb"); err == nil {
		t.Fatalf("detect accepted a misspelled provider as %q", id)
	}
	if KnownID("githb") || !KnownID(idHashiCorp) || KnownID("") {
		t.Fatal("KnownID disagrees with the provider table")
	}
}

func TestValidateURLRejectsOnlyGenericPlainHTTP(t *testing.T) {
	for _, test := range []struct {
		source, forced  string
		allow, rejected bool
	}{
		{"http://downloads.example.test/tool", "", false, true},
		{"http://downloads.example.test/tool", "generic", false, true},
		{"http://downloads.example.test/tool", "", true, false},
		{"http://github.com/acme/tool", "", false, false},
		{"http://git.example.test/acme/tool", "gitlab", false, false},
		{"https://downloads.example.test/tool", "", false, false},
	} {
		err := ValidateURL(test.source, test.forced, test.allow)
		if got := errors.Is(err, ErrInsecureHTTP); got != test.rejected || (err != nil) != test.rejected {
			t.Errorf("ValidateURL(%q, %q, %v) = %v, want rejected=%v", test.source, test.forced, test.allow, err, test.rejected)
		}
	}
}

func TestDetectRejectsNonHTTPSchemes(t *testing.T) {
	if id, _, err := detect("ftp://downloads.example.test/tool", ""); err == nil {
		t.Fatalf("detect accepted an ftp source as %q", id)
	}
}

func TestSideEffectAndCleanupFollowProviderDetection(t *testing.T) {
	for _, test := range []struct {
		source, forced string
		effect         bool
		cleanup        bool
	}{
		{"docker://alpine", "", true, true},
		{" DOCKER://alpine ", "", true, true},
		{"alpine", "docker", true, true},
		{"goinstall://example.test/tool", "", true, false},
		{"example.test/tool", "goinstall", true, false},
		{"github.com/acme/tool", "", false, false},
		{"https://example.test/tool", "generic", false, false},
	} {
		if got := SideEffect(test.source, test.forced) != ""; got != test.effect {
			t.Errorf("SideEffect(%q, %q) effectful = %v, want %v", test.source, test.forced, got, test.effect)
		}
		if got := NeedsCleanup(strings.TrimSpace(test.source), test.forced); got != test.cleanup {
			t.Errorf("NeedsCleanup(%q, %q) = %v, want %v", test.source, test.forced, got, test.cleanup)
		}
	}
}

func TestLooksLikeURL(t *testing.T) {
	for input, want := range map[string]bool{
		"https://example.test/tool":        true,
		"docker://alpine":                  true,
		"github.com/acme/tool":             true,
		"GitLab.com/acme/tool":             true,
		"releases.hashicorp.com/terraform": true,
		"code.forgejo.org/acme/tool":       true,
		"tool":                             false,
		"./tool":                           false,
		"github.com":                       false,
	} {
		if got := LooksLikeURL(input); got != want {
			t.Errorf("LooksLikeURL(%q) = %v, want %v", input, got, want)
		}
	}
}

func TestReleaseTagFromURL(t *testing.T) {
	for _, test := range []struct{ source, provider, want string }{
		{"https://github.com/acme/tool/releases/tag/v1.2.3", idGitHub, "v1.2.3"},
		{"github.com/acme/tool/releases/download/v1.2.3/tool.tar.gz", idGitHub, "v1.2.3"},
		{"https://codeberg.org/acme/tool/releases/tag/feature/x", idCodeberg, "feature/x"},
		{"https://code.forgejo.org/acme/tool/releases/tag/v1.2.3", "", "v1.2.3"},
		{"git.example.test/acme/tool/releases/download/v1.2.3/tool.tar.gz", idForgejo, "v1.2.3"},
		{"https://gitlab.com/acme/tool/-/releases/v2.0?channel=stable", idGitLab, "v2.0"},
		{"https://gitlab.com/acme/tool", idGitLab, ""},
		{"https://github.com/acme/tool", idGitHub, ""},
	} {
		if got := ReleaseTagFromURL(test.source, test.provider); got != test.want {
			t.Errorf("ReleaseTagFromURL(%q, %q) = %q, want %q", test.source, test.provider, got, test.want)
		}
	}
}

func TestReleaseInstallURL(t *testing.T) {
	release := &ReleaseInfo{Version: "v1.2.3", URL: "/-/tags/v1.2.3"}

	gitlabURL, err := ReleaseInstallURL(idGitLab, "https://example.com/acme/tool?source=private", release)
	if err != nil || gitlabURL != "https://example.com/acme/tool/-/releases/v1.2.3?source=private" {
		t.Fatalf("GitLab install URL = %q, %v", gitlabURL, err)
	}

	githubURL, err := ReleaseInstallURL(idGitHub, "github.com/acme/tool", &ReleaseInfo{Version: "v1", URL: "https://github.com/acme/tool/releases/tag/v1"})
	if err != nil || githubURL != "https://github.com/acme/tool/releases/tag/v1" {
		t.Fatalf("GitHub install URL = %q, %v", githubURL, err)
	}

	if _, err := ReleaseInstallURL(idGitHub, "github.com/acme/tool", &ReleaseInfo{Version: "v1"}); err == nil {
		t.Fatal("release without URL produced an install URL")
	}
	if _, err := ReleaseInstallURL(idGitLab, "https://example.com/tool", release); err == nil {
		t.Fatal("GitLab source without a project produced an install URL")
	}
}
