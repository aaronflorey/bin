package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/aaronflorey/bin/pkg/binfs"
	"github.com/aaronflorey/bin/pkg/config"
	"github.com/aaronflorey/bin/pkg/providers"
)

type runTestProvider struct {
	id         string
	name       string
	version    string
	content    string
	data       io.Reader
	fetchCount int
	lastFetch  providers.FetchOpts
	err        error
}

var runnableRunScript = string(sharedRunnableTestPayload)

func (p *runTestProvider) Fetch(opts *providers.FetchOpts) (*providers.File, error) {
	p.fetchCount++
	if opts != nil {
		p.lastFetch = *opts
	}
	if p.err != nil {
		return nil, p.err
	}
	data := p.data
	if data == nil {
		data = strings.NewReader(p.content)
	}
	return &providers.File{
		Data:    data,
		Name:    p.name,
		Version: p.version,
	}, nil
}

func (p *runTestProvider) GetLatestVersion() (*providers.ReleaseInfo, error) {
	return &providers.ReleaseInfo{Version: p.version, URL: "https://example.test/releases/tag/" + p.version}, nil
}

func (p *runTestProvider) Cleanup(*providers.CleanupOpts) error {
	return nil
}

func (p *runTestProvider) GetID() string {
	if p.id != "" {
		return p.id
	}
	return "github"
}

func TestParseRunTargetSingleURL(t *testing.T) {
	target, err := parseRunTarget([]string{"github.com/cli/cli"}, -1)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if target.url != "github.com/cli/cli" {
		t.Fatalf("unexpected url: %s", target.url)
	}
	if len(target.args) != 0 {
		t.Fatalf("expected no passthrough args, got %v", target.args)
	}
}

func TestRunForwardsArgsAfterDash(t *testing.T) {
	holdNewProvider(t)
	setupTestConfig(t)
	cacheDir := t.TempDir()
	provider := &runTestProvider{name: "tool", version: "1.2.3", content: runnableRunScript}
	cmd := newRunCmd()
	newProvider = func(_, _ string) (providers.Provider, error) { return provider, nil }
	cmd.userCacheDir = func() (string, error) { return cacheDir, nil }

	var gotPath string
	var gotArgs []string
	holdExecCommand(t)
	execCommand = helperExecCommand(t, 0, func(name string, args []string) {
		gotPath = name
		gotArgs = args
	})

	cmd.cmd.SetArgs([]string{"github.com/cli/cli", "--", "version", "--json"})
	if err := cmd.cmd.Execute(); err != nil {
		t.Fatalf("unexpected run command error: %v", err)
	}

	wantPath := filepath.Join(cacheDir, "bin", "tool-1.2.3")
	if gotPath != wantPath {
		t.Fatalf("unexpected executable path: got %q want %q", gotPath, wantPath)
	}
	if len(gotArgs) != 2 || gotArgs[0] != "version" || gotArgs[1] != "--json" {
		t.Fatalf("unexpected passthrough args: %v", gotArgs)
	}
	if provider.fetchCount != 1 {
		t.Fatalf("expected one fetch, got %d", provider.fetchCount)
	}
	if provider.lastFetch.Version != "" {
		t.Fatalf("expected empty requested version, got %q", provider.lastFetch.Version)
	}
	if _, err := os.Stat(wantPath); err != nil {
		t.Fatalf("expected cached binary to exist: %v", err)
	}
	if len(config.Get().Bins) != 0 {
		t.Fatalf("expected config to remain unchanged, got %d entries", len(config.Get().Bins))
	}
}

func TestRunClosesFetchedStreamAfterCaching(t *testing.T) {
	holdNewProvider(t)
	setupTestConfig(t)
	cacheDir := t.TempDir()
	stream := &trackingReadCloser{reader: strings.NewReader(runnableRunScript)}
	provider := &runTestProvider{name: "tool", version: "1.2.3", data: stream}
	cmd := newRunCmd()
	newProvider = func(_, _ string) (providers.Provider, error) { return provider, nil }
	cmd.userCacheDir = func() (string, error) { return cacheDir, nil }
	holdExecCommand(t)
	execCommand = helperExecCommand(t, 0, nil)

	cmd.cmd.SetArgs([]string{"github.com/cli/cli"})
	if err := cmd.cmd.Execute(); err != nil {
		t.Fatalf("unexpected run command error: %v", err)
	}
	if stream.closeCount != 1 {
		t.Fatalf("fetched stream closed %d times, want 1", stream.closeCount)
	}
}

func TestRunClosesFetchedStreamAfterCachePathFailure(t *testing.T) {
	holdNewProvider(t)
	setupTestConfig(t)
	stream := &trackingReadCloser{reader: strings.NewReader(runnableRunScript)}
	provider := &runTestProvider{name: "../tool", version: "1.2.3", data: stream}
	cmd := newRunCmd()
	newProvider = func(_, _ string) (providers.Provider, error) { return provider, nil }
	cmd.userCacheDir = func() (string, error) { return t.TempDir(), nil }

	cmd.cmd.SetArgs([]string{"github.com/cli/cli"})
	if err := cmd.cmd.Execute(); err == nil {
		t.Fatal("expected cache-path failure")
	}
	if stream.closeCount != 1 {
		t.Fatalf("fetched stream closed %d times, want 1", stream.closeCount)
	}
}

func TestRunForwardsArgsWithoutDashAfterURL(t *testing.T) {
	holdNewProvider(t)
	setupTestConfig(t)
	cacheDir := t.TempDir()
	provider := &runTestProvider{name: "tool", version: "1.2.3", content: runnableRunScript}
	cmd := newRunCmd()
	newProvider = func(_, _ string) (providers.Provider, error) { return provider, nil }
	cmd.userCacheDir = func() (string, error) { return cacheDir, nil }

	var gotArgs []string
	holdExecCommand(t)
	execCommand = helperExecCommand(t, 0, func(name string, args []string) {
		gotArgs = args
	})

	cmd.cmd.SetArgs([]string{"github.com/cli/cli", "-markdown", "--compact"})
	if err := cmd.cmd.Execute(); err != nil {
		t.Fatalf("unexpected run command error: %v", err)
	}

	if len(gotArgs) != 2 || gotArgs[0] != "-markdown" || gotArgs[1] != "--compact" {
		t.Fatalf("unexpected passthrough args: %v", gotArgs)
	}
}

func TestRunReusesCachedExecutableWhenVersionAlreadyExists(t *testing.T) {
	holdNewProvider(t)
	setupTestConfig(t)
	cacheDir := t.TempDir()
	provider := &runTestProvider{name: "tool", version: "1.0.0", content: runnableRunScript}
	cmd := newRunCmd()
	newProvider = func(_, _ string) (providers.Provider, error) { return provider, nil }
	cmd.userCacheDir = func() (string, error) { return cacheDir, nil }
	holdExecCommand(t)
	execCommand = helperExecCommand(t, 0, nil)

	cachePath := filepath.Join(cacheDir, "bin", "tool-1.0.0")
	if err := os.MkdirAll(filepath.Dir(cachePath), 0o755); err != nil {
		t.Fatalf("mkdir cache dir: %v", err)
	}
	if err := os.WriteFile(cachePath, []byte(runnableRunScript), 0o755); err != nil {
		t.Fatalf("seed cache file: %v", err)
	}

	cmd.cmd.SetArgs([]string{"github.com/cli/cli"})
	if err := cmd.cmd.Execute(); err != nil {
		t.Fatalf("unexpected run command error: %v", err)
	}

	raw, err := os.ReadFile(cachePath)
	if err != nil {
		t.Fatalf("read cache file: %v", err)
	}
	if string(raw) != runnableRunScript {
		t.Fatalf("expected cached binary to be reused, got %q", string(raw))
	}
}

func TestRunSkipsFetchWhenIndexedCacheExists(t *testing.T) {
	holdNewProvider(t)
	setupTestConfig(t)
	cacheDir := t.TempDir()
	provider := &runTestProvider{name: "tool", version: "1.0.0", content: runnableRunScript}
	cmd := newRunCmd()
	newProvider = func(_, _ string) (providers.Provider, error) { return provider, nil }
	cmd.userCacheDir = func() (string, error) { return cacheDir, nil }

	cachePath := filepath.Join(cacheDir, "bin", "tool-1.0.0")
	if err := os.MkdirAll(filepath.Dir(cachePath), 0o755); err != nil {
		t.Fatalf("mkdir cache dir: %v", err)
	}
	if err := os.WriteFile(cachePath, []byte(runnableRunScript), 0o755); err != nil {
		t.Fatalf("seed cache file: %v", err)
	}

	resolved := resolveFetchRequest("github.com/cli/cli", "", providers.FetchOpts{})
	recordRunCache(t, cacheDir, resolved.url, provider.version, cachePath)

	var gotPath string
	holdExecCommand(t)
	execCommand = helperExecCommand(t, 0, func(name string, args []string) {
		gotPath = name
	})

	cmd.cmd.SetArgs([]string{"github.com/cli/cli"})
	if err := cmd.cmd.Execute(); err != nil {
		t.Fatalf("unexpected run command error: %v", err)
	}

	if provider.fetchCount != 0 {
		t.Fatalf("expected no fetch when indexed cache exists, got %d", provider.fetchCount)
	}
	if gotPath != cachePath {
		t.Fatalf("unexpected executable path: got %q want %q", gotPath, cachePath)
	}
}

func TestRunCachePathRejectsProviderNameOutsideCache(t *testing.T) {
	cacheDir := t.TempDir()

	_, err := testRunCache(t, cacheDir).pathFor("../../escape", "1.0.0")
	if err == nil {
		t.Fatal("expected unsafe provider name to be rejected")
	}
}

func TestRunCacheVersionComponentsDoNotCollide(t *testing.T) {
	cacheDir := t.TempDir()
	cache := testRunCache(t, cacheDir)
	unsafeVersion := "a/b"
	literalVersion := "v-YS9i"

	unsafePath, err := cache.pathFor("tool", unsafeVersion)
	if err != nil {
		t.Fatalf("unsafe version cache path: %v", err)
	}
	literalPath, err := cache.pathFor("tool", literalVersion)
	if err != nil {
		t.Fatalf("literal version cache path: %v", err)
	}
	if unsafePath == literalPath {
		t.Fatalf("versions %q and %q share cache path %q", unsafeVersion, literalVersion, unsafePath)
	}

	for _, path := range []string{unsafePath, literalPath} {
		relativePath, err := filepath.Rel(filepath.Join(cacheDir, "bin"), path)
		if err != nil || relativePath == ".." || strings.HasPrefix(relativePath, ".."+string(filepath.Separator)) || filepath.Dir(relativePath) != "." {
			t.Fatalf("cache path escaped cache directory: %q", path)
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("mkdir cache dir: %v", err)
		}
		if err := os.WriteFile(path, []byte(runnableRunScript), 0o755); err != nil {
			t.Fatalf("seed cache file: %v", err)
		}
	}

	const url = "https://example.test/tool"
	cache.record(url, unsafeVersion, unsafePath)
	cache.record(url, literalVersion, literalPath)
	for version, wantPath := range map[string]string{unsafeVersion: unsafePath, literalVersion: literalPath} {
		gotPath, ok := cache.lookup(url, version)
		if !ok || gotPath != wantPath {
			t.Fatalf("unexpected cache lookup for version %q: got (%q, %t), want %q", version, gotPath, ok, wantPath)
		}
	}
}

func TestRunEncodesReleaseLaneVersionInCacheFilename(t *testing.T) {
	holdNewProvider(t)
	setupTestConfig(t)
	cacheDir := t.TempDir()
	version := "release/1.0\\stable"
	provider := &runTestProvider{name: "tool", version: version, content: runnableRunScript}
	cmd := newRunCmd()
	newProvider = func(_, _ string) (providers.Provider, error) { return provider, nil }
	cmd.userCacheDir = func() (string, error) { return cacheDir, nil }
	holdExecCommand(t)
	execCommand = helperExecCommand(t, 0, nil)

	cmd.cmd.SetArgs([]string{"github.com/cli/cli"})
	if err := cmd.cmd.Execute(); err != nil {
		t.Fatalf("unexpected first run command error: %v", err)
	}

	cachePath, err := testRunCache(t, cacheDir).pathFor(provider.name, version)
	if err != nil {
		t.Fatalf("cache path: %v", err)
	}
	relativePath, err := filepath.Rel(filepath.Join(cacheDir, "bin"), cachePath)
	if err != nil || relativePath == ".." || strings.HasPrefix(relativePath, ".."+string(filepath.Separator)) || filepath.Dir(relativePath) != "." {
		t.Fatalf("cache path escaped cache directory: %q", cachePath)
	}
	if err := binfs.ValidatePortableName(filepath.Base(cachePath)); err != nil {
		t.Fatalf("cache filename is not portable: %v", err)
	}
	if _, err := os.Stat(cachePath); err != nil {
		t.Fatalf("expected contained cache file: %v", err)
	}

	resolved := resolveFetchRequest("github.com/cli/cli", "", providers.FetchOpts{})
	if got, _ := testRunCache(t, cacheDir).lookup(resolved.url, version); got != cachePath {
		t.Fatalf("cache index lost version identity: got path %q", got)
	}

	cmd.cmd.SetArgs([]string{"github.com/cli/cli"})
	if err := cmd.cmd.Execute(); err != nil {
		t.Fatalf("unexpected cached run command error: %v", err)
	}
	if provider.fetchCount != 1 {
		t.Fatalf("expected indexed cache reuse, got %d fetches", provider.fetchCount)
	}
}

func TestRunAutomaticallyPrunesOldCacheVersionsForURL(t *testing.T) {
	holdNewProvider(t)
	setupTestConfig(t)
	cacheDir := t.TempDir()
	provider := &runTestProvider{name: "tool", version: "1.1.0", content: runnableRunScript}
	cmd := newRunCmd()
	newProvider = func(_, _ string) (providers.Provider, error) { return provider, nil }
	cmd.userCacheDir = func() (string, error) { return cacheDir, nil }
	holdExecCommand(t)
	execCommand = helperExecCommand(t, 0, nil)

	resolved := resolveFetchRequest("github.com/cli/cli", "", providers.FetchOpts{})

	currentPath := filepath.Join(cacheDir, "bin", "tool-1.1.0")
	oldPath := filepath.Join(cacheDir, "bin", "tool-1.0.0")
	if err := os.MkdirAll(filepath.Dir(currentPath), 0o755); err != nil {
		t.Fatalf("mkdir cache dir: %v", err)
	}
	if err := os.WriteFile(currentPath, []byte(runnableRunScript), 0o755); err != nil {
		t.Fatalf("seed current cache file: %v", err)
	}
	if err := os.WriteFile(oldPath, []byte(runnableRunScript), 0o755); err != nil {
		t.Fatalf("seed old cache file: %v", err)
	}

	recordRunCache(t, cacheDir, resolved.url, "1.1.0", currentPath)
	recordRunCache(t, cacheDir, resolved.url, "1.0.0", oldPath)

	cmd.cmd.SetArgs([]string{"github.com/cli/cli"})
	if err := cmd.cmd.Execute(); err != nil {
		t.Fatalf("unexpected run command error: %v", err)
	}

	if _, err := os.Stat(oldPath); !os.IsNotExist(err) {
		t.Fatalf("expected old cache file to be removed, got err=%v", err)
	}
	if _, err := os.Stat(currentPath); err != nil {
		t.Fatalf("expected current cache file to remain: %v", err)
	}

	index := testRunCache(t, cacheDir).index[resolved.url]
	if _, ok := index["1.0.0"]; ok {
		t.Fatalf("expected old cache index entry to be removed")
	}
	if _, ok := index["1.1.0"]; !ok {
		t.Fatalf("expected current cache index entry to remain")
	}
}

func TestRunDoesNotUpdateConfig(t *testing.T) {
	holdNewProvider(t)
	setupTestConfig(t)
	cacheDir := t.TempDir()
	provider := &runTestProvider{name: "tool", version: "1.0.0", content: runnableRunScript}
	cmd := newRunCmd()
	newProvider = func(_, _ string) (providers.Provider, error) { return provider, nil }
	cmd.userCacheDir = func() (string, error) { return cacheDir, nil }
	holdExecCommand(t)
	execCommand = helperExecCommand(t, 0, nil)

	configPath := os.Getenv("BIN_CONFIG")
	before, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read config before run: %v", err)
	}

	cmd.cmd.SetArgs([]string{"github.com/cli/cli"})
	if err := cmd.cmd.Execute(); err != nil {
		t.Fatalf("unexpected run command error: %v", err)
	}

	after, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read config after run: %v", err)
	}
	if string(after) != string(before) {
		t.Fatal("expected run command to leave config.json unchanged")
	}
	if len(config.Get().Bins) != 0 {
		t.Fatalf("expected config bins to remain empty, got %d entries", len(config.Get().Bins))
	}
}

func TestRunReturnsChildExitCode(t *testing.T) {
	holdNewProvider(t)
	setupTestConfig(t)
	cacheDir := t.TempDir()
	provider := &runTestProvider{name: "tool", version: "1.0.0", content: runnableRunScript}
	cmd := newRunCmd()
	newProvider = func(_, _ string) (providers.Provider, error) { return provider, nil }
	cmd.userCacheDir = func() (string, error) { return cacheDir, nil }
	holdExecCommand(t)
	execCommand = helperExecCommand(t, 17, nil)

	cmd.cmd.SetArgs([]string{"github.com/cli/cli"})
	err := cmd.cmd.Execute()
	if err == nil {
		t.Fatal("expected run command to return an exit error")
	}

	exitErr, ok := err.(*exitError)
	if !ok {
		t.Fatalf("expected exitError, got %T", err)
	}
	if exitErr.code != 17 {
		t.Fatalf("unexpected exit code: got %d want 17", exitErr.code)
	}
}

func helperExecCommand(t *testing.T, exitCode int, capture func(string, []string)) func(string, ...string) *exec.Cmd {
	t.Helper()

	return func(name string, args ...string) *exec.Cmd {
		if capture != nil {
			capture(name, append([]string(nil), args...))
		}

		cmd := exec.Command(os.Args[0], "-test.run=TestRunHelperProcess", "--", name)
		cmd.Args = append(cmd.Args, args...)
		cmd.Env = append(os.Environ(),
			"GO_WANT_RUN_HELPER_PROCESS=1",
			fmt.Sprintf("RUN_HELPER_EXIT_CODE=%d", exitCode),
		)
		return cmd
	}
}

func TestRunHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_RUN_HELPER_PROCESS") != "1" {
		return
	}

	code, err := strconv.Atoi(os.Getenv("RUN_HELPER_EXIT_CODE"))
	if err != nil {
		fmt.Fprint(os.Stderr, err)
		os.Exit(2)
	}
	os.Exit(code)
}

func testRunCache(t *testing.T, userCacheDir string) *runCache {
	t.Helper()
	cache, err := loadRunCache(filepath.Join(userCacheDir, "bin"))
	if err != nil {
		t.Fatalf("load run cache: %v", err)
	}
	return cache
}

func recordRunCache(t *testing.T, userCacheDir, url, version, path string) {
	t.Helper()
	cache := testRunCache(t, userCacheDir)
	cache.record(url, version, path)
	if err := cache.save(); err != nil {
		t.Fatalf("save run cache: %v", err)
	}
}

// The on-disk index maps "url|version" to a path, whatever the in-memory shape.
func TestRunCacheIndexStaysFlatOnDisk(t *testing.T) {
	cacheDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cacheDir, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	flat := `{"https://example.test/a?x=b|c|1.0.0": "/cache/a-1.0.0", "https://example.test/tool|2.0.0": "/cache/tool-2.0.0"}`
	if err := os.WriteFile(filepath.Join(cacheDir, "bin", "run-index.json"), []byte(flat), 0o644); err != nil {
		t.Fatal(err)
	}

	cache := testRunCache(t, cacheDir)
	if got := cache.index["https://example.test/a?x=b|c"]["1.0.0"]; got != "/cache/a-1.0.0" {
		t.Fatalf("url containing a separator: got %q", got)
	}
	if got := cache.index["https://example.test/tool"]["2.0.0"]; got != "/cache/tool-2.0.0" {
		t.Fatalf("loaded entry: got %q", got)
	}

	cache.record("https://example.test/tool", "3.0.0", "/cache/tool-3.0.0")
	if err := cache.save(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(cacheDir, "bin", "run-index.json"))
	if err != nil {
		t.Fatal(err)
	}
	var onDisk map[string]string
	if err := json.Unmarshal(raw, &onDisk); err != nil {
		t.Fatalf("saved index is not a flat map: %v", err)
	}
	if onDisk["https://example.test/tool|3.0.0"] != "/cache/tool-3.0.0" || onDisk["https://example.test/a?x=b|c|1.0.0"] != "/cache/a-1.0.0" {
		t.Fatalf("saved index = %v", onDisk)
	}
}

// Pruning one URL must not touch another URL that merely shares its prefix.
func TestRunCachePruneKeepsUnrelatedURLs(t *testing.T) {
	dir := t.TempDir()
	other := filepath.Join(dir, "other-1.0.0")
	stale := filepath.Join(dir, "tool-1.0.0")
	current := filepath.Join(dir, "tool-2.0.0")
	for _, path := range []string{other, stale, current} {
		if err := os.WriteFile(path, []byte("x"), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	cache := &runCache{dir: dir, index: map[string]map[string]string{}}
	cache.record("https://example.test/tool", "1.0.0", stale)
	cache.record("https://example.test/tool", "2.0.0", current)
	cache.record("https://example.test/tool|b", "1.0.0", other)

	if err := cache.pruneOthers("https://example.test/tool", "2.0.0", current); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("stale version not removed: %v", err)
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatalf("unrelated URL's cache file removed: %v", err)
	}
	if _, ok := cache.index["https://example.test/tool|b"]["1.0.0"]; !ok {
		t.Fatal("unrelated URL's index entry removed")
	}
}
