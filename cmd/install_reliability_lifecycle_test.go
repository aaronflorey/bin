package cmd

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/aaronflorey/bin/pkg/assets"
	"github.com/aaronflorey/bin/pkg/config"
	"github.com/aaronflorey/bin/pkg/digest"
	"github.com/aaronflorey/bin/pkg/spinner"
	"github.com/aaronflorey/bin/pkg/systempackage"
	"github.com/caarlos0/log"
)

type fixtureArchiveEntry struct {
	name string
	mode int64
	body []byte
}

func tarGzipFixture(t *testing.T, entries []fixtureArchiveEntry) []byte {
	t.Helper()
	var raw bytes.Buffer
	tw := tar.NewWriter(&raw)
	for _, entry := range entries {
		typeflag := byte(tar.TypeReg)
		if strings.HasSuffix(entry.name, "/") {
			typeflag = tar.TypeDir
		}
		if err := tw.WriteHeader(&tar.Header{Name: entry.name, Typeflag: typeflag, Mode: entry.mode, Size: int64(len(entry.body))}); err != nil {
			t.Fatal(err)
		}
		if len(entry.body) > 0 {
			if _, err := tw.Write(entry.body); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	var compressed bytes.Buffer
	gw := gzip.NewWriter(&compressed)
	if _, err := gw.Write(raw.Bytes()); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}
	return compressed.Bytes()
}

func tartLikeArchive(t *testing.T, version string, withApp bool) []byte {
	t.Helper()
	entries := []fixtureArchiveEntry{{name: "LICENSE", mode: 0o644, body: []byte("fixture license\n")}}
	if withApp {
		entries = append(entries, fixtureArchiveEntry{name: "tart.app/", mode: 0o755}, fixtureArchiveEntry{
			name: "tart.app/Contents/MacOS/tart", mode: 0o755,
			body: []byte("#!/bin/sh\necho " + version + "\n"),
		})
	} else {
		entries = append(entries, fixtureArchiveEntry{
			name: "tart", mode: 0o755, body: []byte("#!/bin/sh\necho " + version + "\n"),
		})
	}
	return tarGzipFixture(t, entries)
}

func setupAppBundleManager(t *testing.T) string {
	t.Helper()
	previousLookPath := systempackage.LookPath
	t.Cleanup(func() { systempackage.LookPath = previousLookPath })
	systempackage.LookPath = func(name string) (string, error) {
		if name == "ditto" {
			return name, nil
		}
		return previousLookPath(name)
	}
	previousManager := *packageManager
	t.Cleanup(func() { *packageManager = previousManager })
	applicationsDir := t.TempDir()
	packageManager.ApplicationsDir = applicationsDir
	packageManager.Exec = func(name string, args ...string) *exec.Cmd {
		if name == "ditto" {
			return exec.Command(name, args...)
		}
		return helperExecCommand(t, 0, nil)(name, args...)
	}
	return applicationsDir
}

func executeReliabilityCLI(t *testing.T, args ...string) error {
	t.Helper()
	root := newRootCmd("test", func(int) {})
	root.cmd.SetOut(io.Discard)
	root.cmd.SetErr(io.Discard)
	previousLogger := log.Log
	defer func() {
		log.Log = previousLogger
		root.closeLogFile()
		spinner.Stop()
	}()
	root.cmd.SetArgs(args)
	return root.cmd.Execute()
}

func TestGenericURLAppArchiveLifecycleThroughCLI(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("app bundle lifecycle requires macOS target selection")
	}
	setupTestConfig(t)
	holdNewProvider(t)
	newProvider = newProviderWithPolicy
	previousAllowInsecureHTTP := allowInsecureHTTP
	t.Cleanup(func() { allowInsecureHTTP = previousAllowInsecureHTTP })
	applicationsDir := setupAppBundleManager(t)

	version, includeApp := "2.42.0", true
	body := tartLikeArchive(t, version, includeApp)
	payloadRequests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			w.Header().Set("Content-Disposition", `attachment; filename="tart-`+version+`.tar.gz"`)
			return
		}
		payloadRequests++
		w.Header().Set("Content-Disposition", `attachment; filename="tart-`+version+`.tar.gz"`)
		_, _ = w.Write(body)
	}))
	t.Cleanup(server.Close)
	url := server.URL + "/download"
	trackedPath := filepath.Join(applicationsDir, "tart.app", "Contents", "MacOS", "tart")
	cli := func(args ...string) error {
		return executeReliabilityCLI(t, args...)
	}

	if err := cli("--allow-insecure-http", "install", "--package-type=app", url); err != nil {
		t.Fatalf("install: %v", err)
	}
	installed := config.Get().Bins[trackedPath]
	if installed == nil || installed.Version != version || installed.PackageType != "app" || installed.AppBundle != "tart.app" || installed.SourceAsset != "tart-2.42.0.tar.gz" {
		t.Fatalf("installed record = %+v", installed)
	}
	if got, err := os.ReadFile(trackedPath); err != nil || !bytes.Contains(got, []byte("2.42.0")) {
		t.Fatalf("installed app executable = %q, %v", got, err)
	}

	version = "2.43.0"
	body = tartLikeArchive(t, version, includeApp)
	if err := cli("--allow-insecure-http", "update", "--yes"); err != nil {
		t.Fatalf("update: %v", err)
	}
	if err := config.LoadExisting(); err != nil {
		t.Fatalf("reload config: %v", err)
	}
	updated := config.Get().Bins[trackedPath]
	if len(config.Get().Bins) != 1 || updated == nil || updated.Version != version || updated.AppBundle != "tart.app" || updated.PackageType != "app" {
		t.Fatalf("reloaded update record = %+v", config.Get().Bins)
	}
	updatedBytes, err := os.ReadFile(trackedPath)
	if err != nil || !bytes.Contains(updatedBytes, []byte("2.43.0")) {
		t.Fatalf("updated app executable = %q, %v", updatedBytes, err)
	}

	before := *updated
	beforeRejectedRequest := payloadRequests
	includeApp = false
	body = tartLikeArchive(t, version, includeApp)
	if err := cli("--allow-insecure-http", "install", "--package-type=app", url); err == nil || !strings.Contains(err.Error(), "does not contain a top-level .app bundle") {
		t.Fatal("app request accepted a CLI-only archive")
	}
	if payloadRequests != beforeRejectedRequest+1 {
		t.Fatalf("rejected app request downloads = %d, want one additional payload request", payloadRequests-beforeRejectedRequest)
	}
	if got, err := os.ReadFile(trackedPath); err != nil || !bytes.Equal(got, updatedBytes) {
		t.Fatalf("rejected app request changed the installed executable: %q, %v", got, err)
	}
	if got := config.Get().Bins[trackedPath]; got == nil || got.Version != before.Version || got.Hash != before.Hash || got.SourceAsset != before.SourceAsset {
		t.Fatalf("rejected app request changed the managed record: %+v", got)
	}

	if err := os.RemoveAll(filepath.Join(applicationsDir, "tart.app")); err != nil {
		t.Fatal(err)
	}
	includeApp = true
	body = tartLikeArchive(t, version, includeApp)
	if err := cli("--allow-insecure-http", "ensure", trackedPath); err != nil {
		t.Fatalf("ensure missing app: %v", err)
	}
	if got, err := os.ReadFile(trackedPath); err != nil || !bytes.Contains(got, []byte("2.43.0")) {
		t.Fatalf("ensured app executable = %q, %v", got, err)
	}
	if err := cli("remove", "--yes", trackedPath); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if _, err := os.Stat(filepath.Join(applicationsDir, "tart.app")); !os.IsNotExist(err) || len(config.Get().Bins) != 0 {
		t.Fatalf("remove left bundle stat=%v and records=%+v", err, config.Get().Bins)
	}
}

type githubAppFixture struct {
	archive         []byte
	digest          string
	payloadRequests int
}

func (f *githubAppFixture) RoundTrip(req *http.Request) (*http.Response, error) {
	release := fmt.Sprintf(`{"tag_name":"2.43.0","html_url":"https://github.com/openai/tart/releases/tag/2.43.0","assets":[{"name":"tart.tar.gz","url":"https://api.github.com/repos/openai/tart/releases/assets/4242","digest":"sha256:%s"}]}`, f.digest)
	switch req.URL.Path {
	case "/repos/openai/tart/releases/latest", "/repos/openai/tart/releases/tags/2.43.0":
		return githubFixtureResponse(req, []byte(release), "application/json"), nil
	case "/repos/openai/tart/releases":
		return githubFixtureResponse(req, []byte("["+release+"]"), "application/json"), nil
	}
	if req.URL.Path == "/repos/openai/tart/releases/assets/4242" {
		f.payloadRequests++
		return githubFixtureResponse(req, f.archive, "application/octet-stream"), nil
	}
	return nil, fmt.Errorf("unexpected GitHub fixture request %s %s", req.Method, req.URL.Path)
}

func githubFixtureResponse(req *http.Request, body []byte, contentType string) *http.Response {
	return &http.Response{
		StatusCode:    http.StatusOK,
		ContentLength: int64(len(body)),
		Body:          io.NopCloser(bytes.NewReader(body)),
		Header:        http.Header{"Content-Type": []string{contentType}},
		Request:       req,
	}
}

func TestGitHubGenericAppArchiveCLIInstall(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("app bundle lifecycle requires macOS target selection")
	}
	setupTestConfig(t)
	holdNewProvider(t)
	newProvider = newProviderWithPolicy
	t.Setenv("GITHUB_TOKEN", "fixture-token")
	t.Setenv("GITHUB_AUTH_TOKEN", "")
	applicationsDir := setupAppBundleManager(t)
	archive := tartLikeArchive(t, "2.43.0", true)
	archiveDigest := digest.Bytes(archive)
	fixture := &githubAppFixture{archive: archive, digest: archiveDigest}
	previousDefaultTransport := http.DefaultTransport
	http.DefaultTransport = fixture
	t.Cleanup(func() { http.DefaultTransport = previousDefaultTransport })
	previousDownloadClient := assets.DownloadClient
	assets.DownloadClient = &http.Client{Transport: fixture}
	t.Cleanup(func() { assets.DownloadClient = previousDownloadClient })
	previousAllowInsecureHTTP := allowInsecureHTTP
	t.Cleanup(func() { allowInsecureHTTP = previousAllowInsecureHTTP })

	if err := executeReliabilityCLI(t, "i", "https://github.com/openai/tart", "--package-type=app"); err != nil {
		t.Fatalf("install: %v", err)
	}
	executablePath := filepath.Join(applicationsDir, "tart.app", "Contents", "MacOS", "tart")
	if fixture.payloadRequests != 1 {
		t.Fatalf("payload requests = %d, want one", fixture.payloadRequests)
	}
	if err := config.LoadExisting(); err != nil {
		t.Fatalf("reload config: %v", err)
	}
	installed := config.Get().Bins[executablePath]
	if installed == nil || installed.URL != "github.com/openai/tart" || installed.Provider != "github" || installed.Version != "2.43.0" || installed.PackageType != "app" || installed.AppBundle != "tart.app" || installed.SourceAsset != "tart.tar.gz" || installed.DownloadIntegrity == nil || installed.DownloadIntegrity.Expected != fixture.digest || installed.DownloadIntegrity.Result != "verified" || !installed.IsSystemPackage() {
		t.Fatalf("persisted install record = %+v", installed)
	}
	if err := assets.ValidateRunnablePayload(executablePath, "tart"); err != nil {
		t.Fatalf("installed app executable: %v", err)
	}
}
