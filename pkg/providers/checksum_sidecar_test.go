package providers

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/aaronflorey/bin/pkg/assets"
)

// A ".sha" sidecar does not say which hash it holds, so it is neither a
// checksum candidate nor a reason to abort the install.
func TestShaSidecarIsNotAChecksumCandidate(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		http.NotFound(w, r)
	}))
	defer server.Close()

	binding := checksumBindingForAsset("tool_linux_amd64", []*assets.Asset{
		{Name: "tool_linux_amd64", URL: server.URL + "/tool"},
		{Name: "tool_linux_amd64.sha", URL: server.URL + "/sidecar"},
	}, nil)
	if binding.Failure != nil || binding.Expected != nil {
		t.Fatalf("binding = %#v, want none", binding)
	}
	if requests != 0 {
		t.Fatalf("fetched %d checksum files, want none", requests)
	}
	if !assets.IsKnownNonRunnableName("tool_linux_amd64.sha") {
		t.Fatal(".sha sidecar can be installed as a binary")
	}
}
