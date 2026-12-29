package providers

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/aaronflorey/bin/pkg/assets"
)

type servedAsset struct {
	name    string
	payload []byte
	digest  string
}

// fetchServedRelease fetches from a GitHub release holding served and returns
// the names of the assets downloaded, in order.
func fetchServedRelease(t *testing.T, served []servedAsset, opts *FetchOpts) (*File, []string, error) {
	t.Helper()
	resetGitHubReleaseCache(t)
	var requested []string
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/repos/acme/tool/releases/latest" {
			list := make([]map[string]string, 0, len(served))
			for _, a := range served {
				list = append(list, map[string]string{"name": a.name, "url": server.URL + "/" + a.name, "digest": a.digest})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"tag_name": "v1.2.3", "assets": list})
			return
		}
		name := strings.TrimPrefix(r.URL.Path, "/")
		i := slices.IndexFunc(served, func(a servedAsset) bool { return a.name == name })
		if i < 0 {
			http.NotFound(w, r)
			return
		}
		requested = append(requested, name)
		_, _ = w.Write(served[i].payload)
	}))
	t.Cleanup(server.Close)

	file, err := newTestGitHubProvider(t, server.URL, "acme", "tool", "").Fetch(opts)
	return file, requested, err
}

// The names below are listed in the order selection ranks them.
func unrunnableAsset(t *testing.T, extension string) servedAsset {
	return servedAsset{
		name:    platformFixtureName("tool-linux-amd64"+extension, "tool-windows-amd64"+extension),
		payload: genericTar(t, "tool", []byte("not executable")),
	}
}

func runnableAsset(t *testing.T) servedAsset {
	return servedAsset{
		name:    platformFixtureName("tool-linux-amd64.zip", "tool-windows-amd64.zip"),
		payload: buildProviderZip(t, "tool"+genericScriptExtension(), string(genericRunnablePayload(t))),
	}
}

func TestFetchTriesNextAssetWhenNothingRunnable(t *testing.T) {
	dud, good := unrunnableAsset(t, ".tar.gz"), runnableAsset(t)

	file, requested, err := fetchServedRelease(t, []servedAsset{good, dud}, &FetchOpts{NonInteractive: true})
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	t.Cleanup(func() { _ = file.Close() })
	if want := []string{dud.name, good.name}; !slices.Equal(requested, want) {
		t.Fatalf("requested = %v, want %v", requested, want)
	}
	if file.SourceAsset != good.name {
		t.Fatalf("SourceAsset = %q, want %q", file.SourceAsset, good.name)
	}
}

func TestFetchDoesNotReplaceAsset(t *testing.T) {
	dud, good := unrunnableAsset(t, ".tar.gz"), runnableAsset(t)
	mismatched := dud
	mismatched.digest = "sha256:" + strings.Repeat("a", 64)

	tests := []struct {
		name    string
		first   servedAsset
		opts    FetchOpts
		wantErr error
	}{
		{name: "checksum mismatch", first: mismatched, opts: FetchOpts{NonInteractive: true}, wantErr: assets.ErrChecksumMismatch},
		{name: "explicitly selected", first: dud, opts: FetchOpts{AutoSelect: dud.name}, wantErr: assets.ErrNoCompatibleFiles},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, requested, err := fetchServedRelease(t, []servedAsset{tt.first, good}, &tt.opts)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("Fetch error = %v, want %v", err, tt.wantErr)
			}
			if want := []string{tt.first.name}; !slices.Equal(requested, want) {
				t.Fatalf("requested = %v, want %v", requested, want)
			}
		})
	}
}

func TestFetchReturnsFirstErrorAfterThreeUnrunnableAssets(t *testing.T) {
	served := []servedAsset{unrunnableAsset(t, ".tar.gz"), unrunnableAsset(t, ".tar.xz"), unrunnableAsset(t, ".gz"), unrunnableAsset(t, ".zip")}

	_, requested, err := fetchServedRelease(t, served, &FetchOpts{NonInteractive: true})
	if want := []string{served[0].name, served[1].name, served[2].name}; !slices.Equal(requested, want) {
		t.Fatalf("requested = %v, want %v", requested, want)
	}
	evidence := assets.EvidenceFromError(err)
	if evidence == nil || evidence.Release.Selected != served[0].name {
		t.Fatalf("Fetch error = %v (evidence %+v), want the failure of %q", err, evidence, served[0].name)
	}
}
