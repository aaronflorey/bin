package providers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
)

type forgeRequest struct{ path, userAgent, authorization string }

// newForgeServer mimics Codeberg's User-Agent filter in front of one release of
// acme/tool, and records the requests it gets.
func newForgeServer(t *testing.T) (*httptest.Server, func() []forgeRequest) {
	t.Helper()
	var mu sync.Mutex
	var requests []forgeRequest
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		agent := r.UserAgent()
		mu.Lock()
		requests = append(requests, forgeRequest{r.URL.Path, agent, r.Header.Get("Authorization")})
		mu.Unlock()
		if agent == "" || strings.HasPrefix(agent, "Go-http-client") {
			http.Error(w, "Access denied", http.StatusForbidden)
			return
		}
		switch r.URL.Path {
		case "/api/v1/repos/acme/tool/releases/latest", "/api/v1/repos/acme/tool/releases/tags/v1.2.3":
			_ = json.NewEncoder(w).Encode(map[string]any{"tag_name": "v1.2.3"})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)

	return server, func() []forgeRequest {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(requests)
	}
}

func forgeURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func TestForgeRequestsPassUserAgentFilter(t *testing.T) {
	server, requests := newForgeServer(t)
	// The server's URL carries a port, which the API base URL must keep.
	p, err := newCodeberg(forgeURL(t, server.URL+"/acme/tool"), server.Client())
	if err != nil {
		t.Fatalf("build provider: %v", err)
	}
	if p.GetID() != idCodeberg {
		t.Fatalf("GetID() = %q, want %q", p.GetID(), idCodeberg)
	}
	if got := requests(); len(got) != 0 {
		t.Fatalf("construction contacted the server: %+v", got)
	}

	latest, err := p.GetLatestVersion()
	if err != nil || latest.Version != "v1.2.3" {
		t.Fatalf("GetLatestVersion() = %+v, %v", latest, err)
	}
	byTag, err := p.(*codeberg).releaseLane().release("v1.2.3", "")
	if err != nil || byTag.TagName != "v1.2.3" {
		t.Fatalf("release by tag = %+v, %v", byTag, err)
	}

	var paths []string
	for _, request := range requests() {
		paths = append(paths, request.path)
		if request.userAgent != forgeUserAgent {
			t.Errorf("User-Agent for %s = %q, want %q", request.path, request.userAgent, forgeUserAgent)
		}
	}
	want := []string{"/api/v1/repos/acme/tool/releases/latest", "/api/v1/repos/acme/tool/releases/tags/v1.2.3"}
	if !slices.Equal(paths, want) {
		t.Fatalf("requested %q, want %q", paths, want)
	}
}
