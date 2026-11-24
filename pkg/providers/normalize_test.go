package providers

import "testing"

func TestNormalizeGitHubURL(t *testing.T) {
	cases := []struct {
		name        string
		rawURL      string
		provider    string
		expectedURL string
	}{
		{
			name:        "normalizes github https repository URL",
			rawURL:      "https://github.com/foo/bar",
			expectedURL: "github.com/foo/bar",
		},
		{
			name:        "normalizes github schemeless repository URL",
			rawURL:      "github.com/foo/bar",
			expectedURL: "github.com/foo/bar",
		},
		{
			name:        "extracts release tag URL",
			rawURL:      "https://github.com/foo/bar/releases/tag/v0.24.4",
			expectedURL: "github.com/foo/bar",
		},
		{
			name:        "extracts release download URL",
			rawURL:      "https://github.com/foo/bar/releases/download/v1.2.3/tool-linux-amd64",
			expectedURL: "github.com/foo/bar",
		},
		{
			name:        "leaves non github URL unchanged",
			rawURL:      "https://gitlab.com/foo/bar",
			expectedURL: "https://gitlab.com/foo/bar",
		},
		{
			name:        "normalizes when provider forced to github",
			rawURL:      "https://example.test/foo/bar",
			provider:    "github",
			expectedURL: "github.com/foo/bar",
		},
		{
			name:        "leaves goinstall source on github unchanged",
			rawURL:      "goinstall://github.com/foo/bar/cmd/baz@v1.2.3",
			expectedURL: "goinstall://github.com/foo/bar/cmd/baz@v1.2.3",
		},
		{
			name:        "leaves docker source on github unchanged",
			rawURL:      "docker://github.com/foo/bar",
			expectedURL: "docker://github.com/foo/bar",
		},
		{
			name:        "leaves github path unchanged when goinstall is forced",
			rawURL:      "github.com/foo/bar/cmd/baz",
			provider:    "goinstall",
			expectedURL: "github.com/foo/bar/cmd/baz",
		},
		{
			name:        "leaves github path unchanged when another forge is forced",
			rawURL:      "github.com/foo/bar",
			provider:    "gitlab",
			expectedURL: "github.com/foo/bar",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			actualURL := NormalizeGitHubURL(tc.rawURL, tc.provider)

			if actualURL != tc.expectedURL {
				t.Fatalf("unexpected URL: got %q, want %q", actualURL, tc.expectedURL)
			}
		})
	}
}
