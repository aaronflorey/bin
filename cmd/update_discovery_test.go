package cmd

import (
	"fmt"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/aaronflorey/bin/pkg/config"
	"github.com/aaronflorey/bin/pkg/providers"
)

type staticProvider struct {
	id      string
	release *providers.ReleaseInfo
	history []*providers.ReleaseInfo
	err     error
}

func (s *staticProvider) Fetch(*providers.FetchOpts) (*providers.File, error) {
	return &providers.File{Data: strings.NewReader(""), Name: "tool", Version: "1.0.0"}, nil
}

func (s *staticProvider) GetLatestVersion() (*providers.ReleaseInfo, error) {
	if s.err != nil {
		return nil, s.err
	}
	return s.release, nil
}

func (s *staticProvider) Cleanup(*providers.CleanupOpts) error {
	return nil
}

func (s *staticProvider) ListReleases(limit int) ([]*providers.ReleaseInfo, error) {
	if limit > 0 && len(s.history) > limit {
		return s.history[:limit], nil
	}
	return s.history, nil
}

func (s *staticProvider) GetID() string {
	if s.id != "" {
		return s.id
	}
	return "github"
}

func TestCollectAvailableUpdatesContinueOnError(t *testing.T) {
	bins := map[string]*config.Binary{
		"/tmp/tool-a": {Path: "/tmp/tool-a", URL: "success", Version: "1.0.0", Provider: "github"},
		"/tmp/tool-b": {Path: "/tmp/tool-b", URL: "fail", Version: "1.0.0", Provider: "github"},
		"/tmp/tool-c": {Path: "/tmp/tool-c", URL: "pinned", Version: "1.0.0", Provider: "github", Pinned: true},
	}

	holdNewProvider(t)
	newProvider = func(u, _ string) (providers.Provider, error) {
		switch u {
		case "success":
			return &staticProvider{release: &providers.ReleaseInfo{Version: "1.1.0", URL: "https://example.test/tool-a"}}, nil
		case "fail":
			return &staticProvider{err: fmt.Errorf("boom")}, nil
		default:
			return nil, io.EOF
		}
	}

	updates, failures, err := collectAvailableUpdates(bins, true, 2)
	if err != nil {
		t.Fatalf("collectAvailableUpdates returned unexpected error: %v", err)
	}
	if len(updates) != 1 {
		t.Fatalf("expected 1 update, got %d", len(updates))
	}
	if updates[0].binary.Path != "/tmp/tool-a" {
		t.Fatalf("unexpected update path: %s", updates[0].binary.Path)
	}
	if len(failures) != 1 {
		t.Fatalf("expected 1 failure, got %d", len(failures))
	}
}

func TestCollectAvailableUpdatesReturnsErrorWithoutContinue(t *testing.T) {
	bins := map[string]*config.Binary{
		"/tmp/tool-a": {Path: "/tmp/tool-a", URL: "fail", Version: "1.0.0", Provider: "github"},
	}

	holdNewProvider(t)
	newProvider = func(_, _ string) (providers.Provider, error) {
		return &staticProvider{err: fmt.Errorf("boom")}, nil
	}

	_, _, err := collectAvailableUpdates(bins, false, 0)
	if err == nil {
		t.Fatal("expected collectAvailableUpdates to fail")
	}
}

func TestCollectAvailableUpdatesReturnsUpdatesInPathOrder(t *testing.T) {
	bins := map[string]*config.Binary{}
	for _, name := range []string{"e", "b", "d", "a", "c"} {
		path := "/tmp/tool-" + name
		bins[path] = &config.Binary{Path: path, URL: name, Version: "1.0.0", Provider: "github"}
	}
	holdNewProvider(t)
	newProvider = func(u, _ string) (providers.Provider, error) {
		return &staticProvider{release: &providers.ReleaseInfo{Version: "1.1.0", URL: "https://example.test/" + u}}, nil
	}

	updates, failures, err := collectAvailableUpdates(bins, true, 3)
	if err != nil || len(failures) != 0 {
		t.Fatalf("collectAvailableUpdates() = %v, %v", failures, err)
	}
	var got []string
	for _, update := range updates {
		got = append(got, update.binary.Path)
	}
	want := []string{"/tmp/tool-a", "/tmp/tool-b", "/tmp/tool-c", "/tmp/tool-d", "/tmp/tool-e"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("update order = %v, want %v", got, want)
	}
}
