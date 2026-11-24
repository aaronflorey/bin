package cmd

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aaronflorey/bin/pkg/assets"
	"github.com/aaronflorey/bin/pkg/completion"
	"github.com/aaronflorey/bin/pkg/config"
	"github.com/aaronflorey/bin/pkg/providers"
	"github.com/caarlos0/log"
)

type fetchBinaryTestProvider struct {
	id      string
	fetchFn func(*providers.FetchOpts) (*providers.File, error)
	fetches *int
}

type trackingReadCloser struct {
	reader     io.Reader
	closeCount int
	closeErr   error
}

func (r *trackingReadCloser) Read(p []byte) (int, error) { return r.reader.Read(p) }
func (r *trackingReadCloser) Close() error {
	r.closeCount++
	return r.closeErr
}

type failingReader struct{ err error }

func (r failingReader) Read([]byte) (int, error) { return 0, r.err }

type gatedReader struct {
	reader  io.Reader
	ready   chan<- struct{}
	release <-chan struct{}
	started bool
}

func (r *gatedReader) Read(p []byte) (int, error) {
	if !r.started {
		r.started = true
		r.ready <- struct{}{}
		<-r.release
	}
	return r.reader.Read(p)
}

func (p fetchBinaryTestProvider) Fetch(opts *providers.FetchOpts) (*providers.File, error) {
	if p.fetches != nil {
		(*p.fetches)++
	}
	if p.fetchFn != nil {
		return p.fetchFn(opts)
	}
	return nil, nil
}

func (p fetchBinaryTestProvider) GetLatestVersion() (*providers.ReleaseInfo, error) { return nil, nil }
func (p fetchBinaryTestProvider) Cleanup(*providers.CleanupOpts) error              { return nil }
func (p fetchBinaryTestProvider) GetID() string                                     { return p.id }

func TestInstallBinaryPreservesArchiveMemberResolutionOutcomes(t *testing.T) {
	installDir := setupTestConfig(t)
	holdNewProvider(t)

	t.Run("accepts an interactively resolved member", func(t *testing.T) {
		newProvider = func(string, string) (providers.Provider, error) {
			return fetchBinaryTestProvider{id: "test", fetchFn: func(opts *providers.FetchOpts) (*providers.File, error) {
				if opts.NonInteractive {
					t.Fatal("interactive install unexpectedly requested non-interactive fetch")
				}
				return &providers.File{
					Data:        strings.NewReader(testRunnablePayloadString(t)),
					Name:        "tool",
					Version:     "1.0.0",
					PackagePath: "two/tool",
				}, nil
			}}, nil
		}

		path := filepath.Join(installDir, "tool")
		if _, err := installBinary(installParams{URL: "https://example.test/tool", Path: path, ConfigPath: path, LogicalName: "tool", Force: true}); err != nil {
			t.Fatalf("installBinary() error = %v", err)
		}
		if got := config.Get().Bins[path].PackagePath; got != "two/tool" {
			t.Fatalf("stored package path = %q, want selected archive member", got)
		}
	})

	t.Run("surfaces non-interactive ambiguity as typed error", func(t *testing.T) {
		resolutionErr := &assets.ArchiveMemberResolutionError{
			Reason:     assets.ArchiveMemberAmbiguous,
			Candidates: []string{"one/tool", "two/tool"},
		}
		newProvider = func(string, string) (providers.Provider, error) {
			return fetchBinaryTestProvider{id: "test", fetchFn: func(opts *providers.FetchOpts) (*providers.File, error) {
				if !opts.NonInteractive {
					t.Fatal("non-interactive install did not preserve fetch option")
				}
				return nil, resolutionErr
			}}, nil
		}

		_, err := installBinary(installParams{
			URL:         "https://example.test/tool",
			Path:        filepath.Join(installDir, "other-tool"),
			LogicalName: "tool",
			Force:       true,
			FetchOpts:   providers.FetchOpts{NonInteractive: true},
		})
		if !errors.Is(err, assets.ErrAmbiguousArchiveMember) {
			t.Fatalf("installBinary() error = %v, want typed archive ambiguity", err)
		}
		var got *assets.ArchiveMemberResolutionError
		if !errors.As(err, &got) || got.Reason != assets.ArchiveMemberAmbiguous {
			t.Fatalf("installBinary() resolution error = %#v", got)
		}
	})

	t.Run("raw payload cannot satisfy persisted member or change state", func(t *testing.T) {
		name, payload := "tool-linux-amd64", []byte("#!/bin/sh\nexit 0\n")
		if runtime.GOOS == "windows" {
			name, payload = "tool.cmd", []byte("@echo off\r\nexit /b 0\r\n")
		}
		path := filepath.Join(installDir, name)
		if err := os.WriteFile(path, payload, 0o755); err != nil {
			t.Fatal(err)
		}
		stored := &config.Binary{Path: path, RemoteName: "tool", Version: "1.0.0", URL: "https://example.test/tool", Provider: "test", SourceAsset: name, SelectionIntent: &config.SelectionDescriptor{LogicalProduct: "tool", ArchiveMember: name}}
		if err := config.UpsertBinaries(stored); err != nil {
			t.Fatal(err)
		}

		newProvider = func(string, string) (providers.Provider, error) {
			return fetchBinaryTestProvider{id: "test", fetchFn: func(opts *providers.FetchOpts) (*providers.File, error) {
				filter := assets.NewFilter(&assets.FilterOpts{NonInteractive: true, SelectionIntent: opts.SelectionIntent})
				_, err := filter.ProcessReader(name, int64(len(payload)), bytes.NewReader(payload), "")
				return nil, err
			}}, nil
		}

		_, err := installBinary(installParams{URL: stored.URL, Provider: stored.Provider, Path: path, ConfigPath: path, LogicalName: "tool", Force: true, FetchOpts: providers.FetchOpts{NonInteractive: true, SelectionIntent: config.CloneSelectionDescriptor(stored.SelectionIntent)}})
		if !errors.Is(err, assets.ErrUnavailablePersistedSelection) || !errors.Is(err, assets.ErrNoEligibleArchiveMember) {
			t.Fatalf("installBinary() error = %v", err)
		}
		contents, readErr := os.ReadFile(path)
		if readErr != nil || !bytes.Equal(contents, payload) {
			t.Fatalf("installed payload changed: %q, %v", contents, readErr)
		}
		got := config.Get().Bins[path]
		if got.Version != stored.Version || got.SourceAsset != stored.SourceAsset || got.SelectionIntent == nil || got.SelectionIntent.ArchiveMember != name {
			t.Fatalf("stored config changed: %#v", got)
		}
	})
}

func TestInstallBinaryPersistsResolvedSelectionIntent(t *testing.T) {
	installDir := setupTestConfig(t)
	holdNewProvider(t)
	intent := &config.SelectionDescriptor{LogicalProduct: "tool-cli", Target: &config.SelectionTarget{OS: "linux", Architecture: "amd64", ABI: "musl"}, ArchiveMember: "bin/tool"}
	newProvider = func(string, string) (providers.Provider, error) {
		return fetchBinaryTestProvider{id: "test", fetchFn: func(*providers.FetchOpts) (*providers.File, error) {
			return &providers.File{Data: strings.NewReader(testRunnablePayloadString(t)), Name: "tool", Version: "2.0.0", ReleaseTagPrefix: "nightly-", SourceAsset: "tool-cli-v2.0.0-linux-amd64-musl.tar.gz", PackagePath: "tool-v2/bin/tool", SelectionIntent: intent}, nil
		}}, nil
	}

	path := filepath.Join(installDir, "alias")
	if _, err := installBinary(installParams{URL: "https://example.test/tool", Path: path, ConfigPath: path, LogicalName: "alias", Force: true, Pinned: true, FetchOpts: providers.FetchOpts{ReleaseTagPrefix: "nightly-"}}); err != nil {
		t.Fatalf("installBinary() error = %v", err)
	}
	installed := config.Get().Bins[path]
	if installed.RemoteName != "alias" || !installed.Pinned || installed.ReleaseTagPrefix != "nightly-" || installed.SourceAsset != "tool-cli-v2.0.0-linux-amd64-musl.tar.gz" || installed.PackagePath != "tool-v2/bin/tool" {
		t.Fatalf("install metadata changed meaning: %#v", installed)
	}
	if installed.SelectionIntent == nil || installed.SelectionIntent.LogicalProduct != "tool-cli" || installed.SelectionIntent.ArchiveMember != "bin/tool" {
		t.Fatalf("selection intent was not persisted: %#v", installed.SelectionIntent)
	}
}

func TestInstallBinaryRefreshesOptedInCompletionsAfterCommit(t *testing.T) {
	t.Run("publishes bundled completion after binary commit", func(t *testing.T) {
		installDir := setupTestConfig(t)
		target := filepath.Join(installDir, "tool")
		shell := "bash"
		originalFactory := newProvider
		originalCommit := commitBinaryTransaction
		t.Cleanup(func() {
			newProvider = originalFactory
			commitBinaryTransaction = originalCommit
		})

		newProvider = func(string, string) (providers.Provider, error) {
			return fetchBinaryTestProvider{id: "test", fetchFn: func(opts *providers.FetchOpts) (*providers.File, error) {
				if opts.BundledCompletionShell != shell || opts.BundledCompletionCommand != "tool" {
					t.Fatalf("bundled completion fetch request = (%q, %q)", opts.BundledCompletionShell, opts.BundledCompletionCommand)
				}
				return &providers.File{Name: "tool", Version: "1.0.0", Data: strings.NewReader(runnableRunScript), BundledCompletion: []byte("bundled completion")}, nil
			}}, nil
		}
		destination, err := completion.Destination(os.Getenv("BIN_CONFIG"), shell, "tool")
		if err != nil {
			t.Fatal(err)
		}
		commitBinaryTransaction = func(transaction config.BinaryTransaction) error {
			if _, err := os.Lstat(destination); !os.IsNotExist(err) {
				t.Fatalf("completion was published before the binary commit: %v", err)
			}
			return originalCommit(transaction)
		}

		if _, err := installBinary(installParams{URL: "https://example.test/tool", Path: target, ConfigPath: target, LogicalName: "tool", Force: true, CompletionShell: &shell}); err != nil {
			t.Fatalf("installBinary: %v", err)
		}
		assertCompletionContent(t, shell, "tool", "bundled completion")
	})

	t.Run("falls back after unusable bundled completion and warns", func(t *testing.T) {
		requirePOSIXShellFixture(t)
		installDir := setupTestConfig(t)
		target := filepath.Join(installDir, "tool")
		shell := "bash"
		originalFactory := newProvider
		previousLogger := log.Log
		var logs bytes.Buffer
		logger := log.New(&logs)
		logger.Level = log.WarnLevel
		newProvider = func(string, string) (providers.Provider, error) {
			return fetchBinaryTestProvider{id: "test", fetchFn: func(*providers.FetchOpts) (*providers.File, error) {
				return &providers.File{Name: "tool", Version: "1.0.0", Data: strings.NewReader("#!/bin/sh\nprintf native\n"), BundledCompletion: []byte{0}}, nil
			}}, nil
		}
		notElevated(t)
		log.Log = logger
		t.Cleanup(func() {
			newProvider = originalFactory
			log.Log = previousLogger
		})

		if _, err := installBinary(installParams{URL: "https://example.test/tool", Path: target, ConfigPath: target, LogicalName: "tool", Force: true, CompletionShell: &shell}); err != nil {
			t.Fatalf("installBinary: %v", err)
		}
		assertCompletionContent(t, shell, "tool", "native")
		if !strings.Contains(logs.String(), "Could not publish bundled bash completion") {
			t.Fatalf("completion fallback did not warn: %q", logs.String())
		}
	})
}

func TestInstallBinarySkipsAutomaticCompletionsWhenOffRenamedOrFailed(t *testing.T) {
	requirePOSIXShellFixture(t)

	off := ""
	for name, completionShell := range map[string]*string{"fresh default": nil, "off": &off} {
		t.Run(name+" does no completion work", func(t *testing.T) {
			installDir := setupTestConfig(t)
			target := filepath.Join(installDir, "tool")
			marker := filepath.Join(t.TempDir(), "generated")
			originalFactory := newProvider
			newProvider = func(string, string) (providers.Provider, error) {
				return fetchBinaryTestProvider{id: "test", fetchFn: func(opts *providers.FetchOpts) (*providers.File, error) {
					if opts.BundledCompletionShell != "" || opts.BundledCompletionCommand != "" {
						t.Fatalf("%s install requested bundled completion: %#v", name, opts)
					}
					return &providers.File{Name: "tool", Version: "1.0.0", Data: strings.NewReader("#!/bin/sh\n[ \"$1\" = completion ] && touch '" + marker + "'\n"), BundledCompletion: []byte("ignored")}, nil
				}}, nil
			}
			t.Cleanup(func() { newProvider = originalFactory })

			if _, err := installBinary(installParams{URL: "https://example.test/tool", Path: target, ConfigPath: target, LogicalName: "tool", Force: true, CompletionShell: completionShell}); err != nil {
				t.Fatalf("installBinary: %v", err)
			}
			if _, err := os.Stat(marker); !os.IsNotExist(err) {
				t.Fatalf("%s install generated a completion: %v", name, err)
			}
			if installed := config.Get().Bins[target]; installed == nil || installed.CompletionShell != nil || installed.CompletionOwnership != nil {
				t.Fatalf("%s install saved completion state: %#v", name, installed)
			}
		})
	}

	t.Run("renamed command skips bundled and native completion", func(t *testing.T) {
		installDir := setupTestConfig(t)
		target := filepath.Join(installDir, "alias")
		marker := filepath.Join(t.TempDir(), "generated")
		shell := "fish"
		originalFactory := newProvider
		newProvider = func(string, string) (providers.Provider, error) {
			return fetchBinaryTestProvider{id: "test", fetchFn: func(opts *providers.FetchOpts) (*providers.File, error) {
				if opts.BundledCompletionCommand != "alias" {
					t.Fatalf("renamed install bundled command = %q, want alias", opts.BundledCompletionCommand)
				}
				return &providers.File{Name: "upstream", Version: "1.0.0", Data: strings.NewReader("#!/bin/sh\n[ \"$1\" = completion ] && touch '" + marker + "'\n"), BundledCompletion: []byte("bundled")}, nil
			}}, nil
		}
		t.Cleanup(func() { newProvider = originalFactory })

		if _, err := installBinary(installParams{URL: "https://example.test/upstream", Path: target, ConfigPath: target, LogicalName: "alias", Force: true, CompletionShell: &shell}); err != nil {
			t.Fatalf("installBinary: %v", err)
		}
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Fatalf("renamed install generated a completion: %v", err)
		}
		destination, err := completion.Destination(os.Getenv("BIN_CONFIG"), shell, "alias")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := os.Lstat(destination); !os.IsNotExist(err) {
			t.Fatalf("renamed install published a completion: %v", err)
		}
	})

	t.Run("fresh URL command mismatch skips bundled completion but generates native", func(t *testing.T) {
		installDir := setupTestConfig(t)
		marker := filepath.Join(t.TempDir(), "generated")
		shell := "fish"
		originalFactory := newProvider
		newProvider = func(string, string) (providers.Provider, error) {
			return fetchBinaryTestProvider{id: "test", fetchFn: func(opts *providers.FetchOpts) (*providers.File, error) {
				if opts.BundledCompletionCommand != "project" {
					t.Fatalf("fresh install bundled command = %q, want project", opts.BundledCompletionCommand)
				}
				return &providers.File{Name: "tool", Version: "1.0.0", Data: strings.NewReader("#!/bin/sh\n[ \"$1\" = completion ] && { touch '" + marker + "'; printf native; }\n"), BundledCompletion: []byte("wrong completion")}, nil
			}}, nil
		}
		t.Cleanup(func() { newProvider = originalFactory })

		if _, err := installBinary(installParams{URL: "https://example.test/acme/project", Path: installDir, ResolvePath: true, Force: true, CompletionShell: &shell}); err != nil {
			t.Fatalf("installBinary: %v", err)
		}
		if _, err := os.Stat(marker); err != nil {
			t.Fatalf("fresh mismatched install did not generate a native completion: %v", err)
		}
		assertCompletionContent(t, shell, "tool", "native")
	})

	t.Run("failed install does not publish or save completion ownership", func(t *testing.T) {
		installDir := setupTestConfig(t)
		target := filepath.Join(installDir, "tool")
		shell := "bash"
		originalFactory := newProvider
		originalCommit := commitBinaryTransaction
		newProvider = func(string, string) (providers.Provider, error) {
			return fetchBinaryTestProvider{id: "test", fetchFn: func(*providers.FetchOpts) (*providers.File, error) {
				return &providers.File{Name: "tool", Version: "1.0.0", Data: strings.NewReader(runnableRunScript), BundledCompletion: []byte("bundled")}, nil
			}}, nil
		}
		commitBinaryTransaction = func(config.BinaryTransaction) error { return errors.New("commit failed") }
		t.Cleanup(func() {
			newProvider = originalFactory
			commitBinaryTransaction = originalCommit
		})

		if _, err := installBinary(installParams{URL: "https://example.test/tool", Path: target, ConfigPath: target, LogicalName: "tool", Force: true, CompletionShell: &shell}); err == nil || !strings.Contains(err.Error(), "commit failed") {
			t.Fatalf("installBinary error = %v, want commit failure", err)
		}
		if installed := config.Get().Bins[target]; installed != nil {
			t.Fatalf("failed install saved completion state: %#v", installed)
		}
		destination, err := completion.Destination(os.Getenv("BIN_CONFIG"), shell, "tool")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := os.Lstat(destination); !os.IsNotExist(err) {
			t.Fatalf("failed install published a completion: %v", err)
		}
	})
}

func TestProviderFallbackDoesNotDiscardUnavailableStoredSelection(t *testing.T) {
	for _, reason := range []assets.PersistedSelectionReason{
		assets.PersistedSelectionTarget,
		assets.PersistedSelectionVariant,
		assets.PersistedSelectionMember,
	} {
		t.Run(string(reason), func(t *testing.T) {
			holdNewProvider(t)
			fallbackFetches := 0
			newProvider = func(_ string, forcedProvider string) (providers.Provider, error) {
				if forcedProvider == "" {
					return fetchBinaryTestProvider{id: "fallback", fetches: &fallbackFetches}, nil
				}
				return fetchBinaryTestProvider{id: "stored", fetchFn: func(*providers.FetchOpts) (*providers.File, error) {
					return nil, &assets.PersistedSelectionError{Reason: reason, Selection: "stored"}
				}}, nil
			}
			_, _, err := fetchBinary("https://example.test/tool", "github", providers.FetchOpts{SelectionIntent: &config.SelectionDescriptor{LogicalProduct: "tool"}}, true)
			if !errors.Is(err, assets.ErrUnavailablePersistedSelection) {
				t.Fatalf("fetchBinary() error = %v", err)
			}
			if fallbackFetches != 0 {
				t.Fatalf("fallback fetched %d times after unavailable stored selection", fallbackFetches)
			}
		})
	}
}

func TestAbsExpandedPath(t *testing.T) {
	homeDir := t.TempDir()
	workDir := t.TempDir()
	t.Setenv("HOME", homeDir)

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	defer func() {
		if err := os.Chdir(prevWD); err != nil {
			t.Fatalf("restore cwd: %v", err)
		}
	}()

	if err := os.Chdir(workDir); err != nil {
		t.Fatalf("chdir: %v", err)
	}

	got, err := absExpandedPath("$HOME/.local/bin/tool")
	if err != nil {
		t.Fatalf("absExpandedPath: %v", err)
	}

	want := filepath.Join(homeDir, ".local", "bin", "tool")
	if got != want {
		t.Fatalf("unexpected expanded path: got %q, want %q", got, want)
	}
}

func TestExistingConfigBinaryMatchesExpandedPath(t *testing.T) {
	homeDir := t.TempDir()
	workDir := t.TempDir()
	t.Setenv("HOME", homeDir)

	prevWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	defer func() {
		if err := os.Chdir(prevWD); err != nil {
			t.Fatalf("restore cwd: %v", err)
		}
	}()

	if err := os.Chdir(workDir); err != nil {
		t.Fatalf("chdir: %v", err)
	}

	expandedPath := filepath.Join(homeDir, ".local", "bin", "tool")
	prevBins := config.Get().Bins
	config.Get().Bins = map[string]*config.Binary{
		expandedPath: {Path: expandedPath, RemoteName: "tool"},
	}
	defer func() {
		config.Get().Bins = prevBins
	}()

	got := existingConfigBinary(installParams{Path: "$HOME/.local/bin/tool"})
	if got == nil {
		t.Fatal("expected existingConfigBinary to match expanded path")
	}
	if got.Path != expandedPath {
		t.Fatalf("unexpected binary path: got %q, want %q", got.Path, expandedPath)
	}
}

func TestEnsureCachedBinaryRejectsInvalidPayloads(t *testing.T) {
	for name, payload := range map[string]string{"html": "<html>download error</html>", "delta": "BSDIFF40"} {
		t.Run(name, func(t *testing.T) {
			missing := filepath.Join(t.TempDir(), "new-tool")
			err := ensureCachedBinary(&providers.File{Data: strings.NewReader(payload), Name: "new-tool"}, missing)
			if !errors.Is(err, assets.ErrNotRunnablePayload) {
				t.Fatalf("ensureCachedBinary() error = %v, want ErrNotRunnablePayload", err)
			}
			if _, statErr := os.Lstat(missing); !os.IsNotExist(statErr) {
				t.Fatalf("expected failed install target to be absent, got err=%v", statErr)
			}
			assertNoStagedBinary(t, missing)
		})
	}
}

func TestEnsureCachedBinaryPublishesRunnableBytesAndCleansStage(t *testing.T) {
	target := filepath.Join(t.TempDir(), "tool")
	payload := testRunnablePayloadString(t)

	if err := ensureCachedBinary(&providers.File{Data: strings.NewReader(payload), Name: "tool"}, target); err != nil {
		t.Fatalf("ensureCachedBinary() error = %v", err)
	}
	contents, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(contents) != payload {
		t.Fatalf("installed bytes = %q, want %q", contents, payload)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(target)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o755 {
			t.Fatalf("installed mode = %o, want 755", info.Mode().Perm())
		}
	}
	assertNoStagedBinary(t, target)
}

func TestEnsureCachedBinaryConcurrentPublishesOneCandidate(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" && runtime.GOOS != "windows" {
		t.Skip("non-overwriting publication is platform-specific")
	}
	dir := t.TempDir()
	target := filepath.Join(dir, "tool")
	payloads := []string{testRunnablePayloadString(t), testRunnablePayloadString(t)}
	start := make(chan struct{})
	staged := make(chan struct{}, len(payloads))
	release := make(chan struct{})
	errs := make(chan error, len(payloads))
	var wg sync.WaitGroup
	for _, payload := range payloads {
		wg.Add(1)
		go func(payload string) {
			defer wg.Done()
			<-start
			errs <- ensureCachedBinary(&providers.File{Data: &gatedReader{reader: strings.NewReader(payload), ready: staged, release: release}, Name: "tool"}, target)
		}(payload)
	}
	close(start)
	for range payloads {
		<-staged
	}
	close(release)
	wg.Wait()
	close(errs)

	successes := 0
	for err := range errs {
		if err == nil {
			successes++
		}
	}
	if successes != 1 {
		t.Fatalf("successful publications = %d, want 1", successes)
	}
	contents, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(contents) != payloads[0] && string(contents) != payloads[1] {
		t.Fatalf("destination contains unexpected bytes %q", contents)
	}
	assertNoStagedBinary(t, target)
}

// installOver installs data as name over target with --force semantics.
func installOver(t *testing.T, target, name string, data io.Reader) error {
	t.Helper()
	holdNewProvider(t)
	newProvider = func(string, string) (providers.Provider, error) {
		return fetchBinaryTestProvider{id: "test", fetchFn: func(*providers.FetchOpts) (*providers.File, error) {
			return &providers.File{Name: name, Version: "2.0.0", Data: data}, nil
		}}, nil
	}
	_, err := installBinary(installParams{URL: "https://example.test/tool", Provider: "test", Path: target, LogicalName: name, Force: true})
	return err
}

func TestInstallCloseFailurePreservesExistingFileAndCleansStage(t *testing.T) {
	setupTestConfig(t)
	target := filepath.Join(t.TempDir(), "tool")
	if err := os.WriteFile(target, []byte("existing"), 0o755); err != nil {
		t.Fatal(err)
	}
	stream := &trackingReadCloser{reader: strings.NewReader(runnableRunScript), closeErr: errors.New("close failed")}

	err := installOver(t, target, "tool", stream)
	if err == nil || !strings.Contains(err.Error(), "close failed") {
		t.Fatalf("installBinary() error = %v, want close failure", err)
	}
	if stream.closeCount != 1 {
		t.Fatalf("fetched stream closed %d times, want 1", stream.closeCount)
	}
	contents, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(contents) != "existing" {
		t.Fatalf("destination was replaced with %q", contents)
	}
	assertNoStagedBinary(t, target)
}

func TestInstallRejectsSymlinkDestination(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation requires privileges on Windows")
	}
	setupTestConfig(t)
	dir := t.TempDir()
	target := filepath.Join(dir, "tool")
	linkedTarget := filepath.Join(dir, "linked-tool")
	if err := os.WriteFile(linkedTarget, []byte("existing"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(linkedTarget, target); err != nil {
		t.Fatal(err)
	}

	err := installOver(t, target, "tool", strings.NewReader(runnableRunScript))
	if err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("installBinary() error = %v, want symlink rejection", err)
	}
	contents, err := os.ReadFile(linkedTarget)
	if err != nil {
		t.Fatal(err)
	}
	if string(contents) != "existing" {
		t.Fatalf("symlink target was changed to %q", contents)
	}
	assertNoStagedBinary(t, target)
}

func assertNoStagedBinary(t *testing.T, destination string) {
	t.Helper()
	staged, err := filepath.Glob(destination + ".tmp-*")
	if err != nil {
		t.Fatal(err)
	}
	if len(staged) != 0 {
		t.Fatalf("staged binaries were not cleaned up: %v", staged)
	}
}

func TestInstallInvalidPayloadPreservesPriorBinaryAndMetadata(t *testing.T) {
	installDir := setupTestConfig(t)
	target := filepath.Join(installDir, "tool")
	if err := os.WriteFile(target, []byte("existing"), 0o755); err != nil {
		t.Fatal(err)
	}
	prior := &config.Binary{Path: target, RemoteName: "tool", Version: "1.0.0", Hash: "prior-hash", URL: "https://example.test/tool", Provider: "test",
		InstalledIntegrity: &config.IntegrityRecord{Algorithm: "sha256", Observed: "prior-hash", Scope: "installed", Result: "verified"}}
	if err := config.UpsertBinaries(prior); err != nil {
		t.Fatal(err)
	}

	previousFactory := newProvider
	newProvider = func(string, string) (providers.Provider, error) {
		return fetchBinaryTestProvider{id: "test", fetchFn: func(*providers.FetchOpts) (*providers.File, error) {
			return &providers.File{Name: "tool", Version: "2.0.0", Data: strings.NewReader("<html>download error</html>")}, nil
		}}, nil
	}
	t.Cleanup(func() { newProvider = previousFactory })

	if _, err := installBinary(installParams{URL: prior.URL, Provider: prior.Provider, Path: target, ConfigPath: target, LogicalName: "tool", Force: true}); err == nil {
		t.Fatal("expected invalid payload failure")
	}
	contents, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(contents) != "existing" {
		t.Fatalf("installed bytes changed after invalid payload: %q", contents)
	}
	stored := config.Get().Bins[target]
	if stored.Version != prior.Version || stored.Hash != prior.Hash || stored.InstalledIntegrity == nil || stored.InstalledIntegrity.Result != "verified" {
		t.Fatalf("prior integrity metadata changed after invalid payload: %#v", stored)
	}
}

func TestInstallPublicationFailurePreservesPriorMetadata(t *testing.T) {
	installDir := setupTestConfig(t)
	target := filepath.Join(installDir, "tool")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	prior := &config.Binary{Path: target, RemoteName: "tool", Version: "1.0.0", Hash: "prior-hash", URL: "https://example.test/tool", Provider: "test",
		InstalledIntegrity: &config.IntegrityRecord{Algorithm: "sha256", Observed: "prior-hash", Scope: "installed", Result: "verified"}}
	if err := config.UpsertBinaries(prior); err != nil {
		t.Fatal(err)
	}

	previousFactory := newProvider
	newProvider = func(string, string) (providers.Provider, error) {
		return fetchBinaryTestProvider{id: "test", fetchFn: func(*providers.FetchOpts) (*providers.File, error) {
			return &providers.File{Name: "tool", Version: "2.0.0", Data: strings.NewReader(runnableRunScript)}, nil
		}}, nil
	}
	t.Cleanup(func() { newProvider = previousFactory })

	if _, err := installBinary(installParams{URL: prior.URL, Provider: prior.Provider, Path: target, ConfigPath: target, LogicalName: "tool", Force: true}); err == nil {
		t.Fatal("expected publication failure")
	}
	stored := config.Get().Bins[target]
	if stored == nil || stored.Version != prior.Version || stored.Hash != prior.Hash || stored.InstalledIntegrity == nil || stored.InstalledIntegrity.Result != "verified" {
		t.Fatalf("prior metadata changed after publication failure: %#v", stored)
	}
	info, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if !info.IsDir() {
		t.Fatal("publication replaced the existing destination")
	}
	assertNoStagedBinary(t, target)
}

func TestInstallBinaryConfigFailureAfterPublicationRestoresPriorState(t *testing.T) {
	installDir := setupTestConfig(t)
	target := filepath.Join(installDir, "tool")
	if err := os.WriteFile(target, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	prior := &config.Binary{Path: target, RemoteName: "tool", Version: "1.0.0", Hash: "old-hash", URL: "https://example.test/tool", Provider: "test"}
	if err := config.UpsertBinaries(prior); err != nil {
		t.Fatal(err)
	}
	previousFactory, previousCommit := newProvider, commitBinaryTransaction
	newProvider = func(string, string) (providers.Provider, error) {
		return fetchBinaryTestProvider{id: "test", fetchFn: func(*providers.FetchOpts) (*providers.File, error) {
			return &providers.File{Name: "tool", Version: "2.0.0", Data: strings.NewReader(runnableRunScript)}, nil
		}}, nil
	}
	commitBinaryTransaction = func(transaction config.BinaryTransaction) error {
		if _, err := transaction.ReserveRollbackArtifact(); err != nil {
			return err
		}
		if err := transaction.Publish(); err != nil {
			return err
		}
		if err := transaction.Rollback(); err != nil {
			return err
		}
		return errors.New("config write failed")
	}
	t.Cleanup(func() { newProvider, commitBinaryTransaction = previousFactory, previousCommit })
	if _, err := installBinary(installParams{URL: prior.URL, Provider: prior.Provider, Path: target, ConfigPath: target, LogicalName: "tool", Force: true}); err == nil {
		t.Fatal("install succeeded despite config failure")
	}
	contents, err := os.ReadFile(target)
	if err != nil || string(contents) != "old" {
		t.Fatalf("published bytes were not rolled back: %q err=%v", contents, err)
	}
	if stored := config.Get().Bins[target]; stored == nil || stored.Version != prior.Version {
		t.Fatalf("prior record changed: %#v", stored)
	}
}

func TestInstallBinaryOverwritesTransactionallyAndCleansRollbackMaterial(t *testing.T) {
	installDir := setupTestConfig(t)
	target := filepath.Join(installDir, "tool")
	if err := os.WriteFile(target, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := config.UpsertBinaries(&config.Binary{Path: target, RemoteName: "tool", Version: "1.0.0", Hash: "old-hash"}); err != nil {
		t.Fatal(err)
	}

	previousFactory := newProvider
	newProvider = func(string, string) (providers.Provider, error) {
		return fetchBinaryTestProvider{id: "test", fetchFn: func(*providers.FetchOpts) (*providers.File, error) {
			return &providers.File{Name: "tool", Version: "2.0.0", Data: strings.NewReader(runnableRunScript)}, nil
		}}, nil
	}
	t.Cleanup(func() { newProvider = previousFactory })

	if _, err := installBinary(installParams{URL: "https://example.test/tool", Provider: "test", Path: target, ConfigPath: target, LogicalName: "tool", Force: true}); err != nil {
		t.Fatalf("installBinary: %v", err)
	}
	contents, err := os.ReadFile(target)
	if err != nil || string(contents) != runnableRunScript {
		t.Fatalf("installed executable = %q, err=%v", contents, err)
	}
	stored := config.Get().Bins[target]
	if stored == nil || stored.Version != "2.0.0" {
		t.Fatalf("stored record = %#v", stored)
	}
	rollback, err := filepath.Glob(target + ".rollback-*")
	if err != nil || len(rollback) != 0 {
		t.Fatalf("rollback material was not cleaned: %v, err=%v", rollback, err)
	}
}

func TestInstallBinaryPersistsScopedIntegrityRecords(t *testing.T) {
	installDir := setupTestConfig(t)
	installedHash := fmt.Sprintf("%x", sha256.Sum256([]byte(runnableRunScript)))
	previousFactory := newProvider
	newProvider = func(string, string) (providers.Provider, error) {
		return fetchBinaryTestProvider{id: "test", fetchFn: func(*providers.FetchOpts) (*providers.File, error) {
			return &providers.File{
				Name: "tool", Version: "1.0.0", Data: strings.NewReader(runnableRunScript),
				DownloadIntegrity:  &config.IntegrityRecord{Algorithm: "sha256", Expected: "download", Observed: "download", Source: "release", Scope: "download", Result: "verified"},
				InstalledIntegrity: &config.IntegrityRecord{Algorithm: "sha256", Expected: installedHash, Observed: installedHash, Source: "release", Scope: "installed", Result: "verified"},
			}, nil
		}}, nil
	}
	t.Cleanup(func() { newProvider = previousFactory })

	if _, err := installBinary(installParams{URL: "https://example.test/tool", Path: installDir, ResolvePath: true}); err != nil {
		t.Fatalf("installBinary: %v", err)
	}
	stored := config.Get().Bins[filepath.Join(installDir, "tool")]
	if stored == nil || stored.Hash != installedHash || stored.DownloadIntegrity == nil || stored.InstalledIntegrity == nil || stored.InstalledIntegrity.Observed != stored.Hash {
		t.Fatalf("stored integrity metadata = %#v", stored)
	}
}

func TestCheckFinalPathErrorsWhenExistingWithoutForce(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "tool")
	if err := os.WriteFile(target, []byte("hello"), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	_, _, err := checkFinalPath(target, "ignored", false, false)
	if err == nil {
		t.Fatal("expected checkFinalPath to fail when file already exists")
	}
}

func TestCheckFinalPathNeverPromptsWhenNonInteractive(t *testing.T) {
	target := filepath.Join(t.TempDir(), "tool")
	if err := os.WriteFile(target, []byte("hello"), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}
	previousInteractive, previousConfirm := isPromptInteractive, confirmPrompt
	t.Cleanup(func() { isPromptInteractive, confirmPrompt = previousInteractive, previousConfirm })
	isPromptInteractive = func() bool { return true }
	confirmPrompt = func(string) error {
		t.Fatal("--non-interactive must not prompt to overwrite")
		return nil
	}

	_, _, err := checkFinalPath(target, "ignored", false, true)
	if err == nil || !strings.Contains(err.Error(), "use --force to overwrite") {
		t.Fatalf("checkFinalPath() error = %v, want --force guidance", err)
	}
}

func TestCheckFinalPathAllowsOverwriteWhenForced(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "tool")
	if err := os.WriteFile(target, []byte("hello"), 0o644); err != nil {
		t.Fatalf("write file: %v", err)
	}

	finalPath, overwrite, err := checkFinalPath(target, "ignored", true, false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if finalPath != target {
		t.Fatalf("unexpected final path: %s", finalPath)
	}
	if !overwrite {
		t.Fatal("expected overwrite to remain enabled")
	}
}

func TestCheckFinalPathKeepsOverwriteDisabledForNewPath(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "tool")

	finalPath, overwrite, err := checkFinalPath(target, "ignored", false, false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if finalPath != target {
		t.Fatalf("unexpected final path: %s", finalPath)
	}
	if overwrite {
		t.Fatal("expected overwrite to stay disabled")
	}
}

func TestCheckFinalPathExpandsOnlyExplicitDestination(t *testing.T) {
	homeDir := t.TempDir()
	installDir := filepath.Join(homeDir, "bin")
	if err := os.Mkdir(installDir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", homeDir)
	t.Setenv("REMOTE_NAME", "outside/tool")

	path, _, err := checkFinalPath(os.ExpandEnv("$HOME/bin"), "$REMOTE_NAME", false, false)
	if err != nil {
		t.Fatalf("checkFinalPath returned error: %v", err)
	}
	want := filepath.Join(installDir, "$REMOTE_NAME")
	if path != want {
		t.Fatalf("unexpected path: got %q, want %q", path, want)
	}
}

func TestInstallBinaryRejectsUnsafeProviderNameWithAlias(t *testing.T) {
	installDir := setupTestConfig(t)
	previousFactory := newProvider
	newProvider = func(string, string) (providers.Provider, error) {
		return fetchBinaryTestProvider{
			id: "test",
			fetchFn: func(*providers.FetchOpts) (*providers.File, error) {
				return &providers.File{Name: "tool_1.2.3...", Version: "1.2.3", Data: strings.NewReader("payload")}, nil
			},
		}, nil
	}
	t.Cleanup(func() { newProvider = previousFactory })

	_, err := installBinary(installParams{
		URL:         "https://example.test/tool",
		Path:        installDir,
		LogicalName: "user-alias",
		ResolvePath: true,
	})
	if err == nil {
		t.Fatal("installBinary accepted an unsafe provider name")
	}
	if _, statErr := os.Stat(filepath.Join(installDir, "user-alias")); !os.IsNotExist(statErr) {
		t.Fatalf("unexpected destination after rejected provider name: %v", statErr)
	}
}

func TestInstallBinaryKeepsProviderEnvironmentSyntaxLiteral(t *testing.T) {
	setupTestConfig(t)
	homeDir := t.TempDir()
	installDir := filepath.Join(homeDir, "bin")
	if err := os.Mkdir(installDir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", homeDir)
	// SanitizeName lowercases provider names, so this is the environment name
	// present in the final provider-derived component.
	t.Setenv("remote_name", "outside/tool")

	previousFactory := newProvider
	newProvider = func(string, string) (providers.Provider, error) {
		return fetchBinaryTestProvider{
			id: "test",
			fetchFn: func(*providers.FetchOpts) (*providers.File, error) {
				return &providers.File{Name: "$REMOTE_NAME", Version: "1.2.3", Data: strings.NewReader(testRunnablePayloadString(t))}, nil
			},
		}, nil
	}
	t.Cleanup(func() { newProvider = previousFactory })

	result, err := installBinary(installParams{
		URL:         "https://example.test/tool",
		Path:        "$HOME/bin",
		ResolvePath: true,
	})
	if err != nil {
		t.Fatalf("installBinary returned error: %v", err)
	}
	want := filepath.Join(installDir, "$remote_name")
	if result.Path != want {
		t.Fatalf("unexpected installed path: got %q, want %q", result.Path, want)
	}
	if _, err := os.Stat(want); err != nil {
		t.Fatalf("literal provider name was not installed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(installDir, "outside", "tool")); !os.IsNotExist(err) {
		t.Fatalf("provider environment syntax expanded into a path: %v", err)
	}
}

func TestInstallBinaryExpandsDestinationWithoutPathResolution(t *testing.T) {
	setupTestConfig(t)
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)

	previousFactory := newProvider
	newProvider = func(string, string) (providers.Provider, error) {
		return fetchBinaryTestProvider{
			id: "test",
			fetchFn: func(*providers.FetchOpts) (*providers.File, error) {
				return &providers.File{Name: "tool", Version: "1.2.3", Data: strings.NewReader(testRunnablePayloadString(t))}, nil
			},
		}, nil
	}
	t.Cleanup(func() { newProvider = previousFactory })

	path := "$HOME/bin/tool"
	if _, err := installBinary(installParams{URL: "https://example.test/tool", Path: path, ResolvePath: false}); err != nil {
		t.Fatalf("installBinary returned error: %v", err)
	}
	if _, err := os.Stat(filepath.Join(homeDir, "bin", "tool")); err != nil {
		t.Fatalf("expanded destination was not installed: %v", err)
	}
}

func TestInstallBinaryClosesFetchedStream(t *testing.T) {
	now := time.Now()
	minAgeDays := 1
	for _, tc := range []struct {
		name    string
		reader  io.Reader
		file    func(*trackingReadCloser) *providers.File
		params  func(dir string) installParams
		wantErr bool
	}{
		{
			name:   "minimum age failure",
			reader: strings.NewReader(runnableRunScript),
			file: func(stream *trackingReadCloser) *providers.File {
				return &providers.File{Name: "tool", Version: "1.0.0", PublishedAt: &now, Data: stream}
			},
			params: func(dir string) installParams {
				return installParams{Path: dir, ResolvePath: true, MinAgeDays: &minAgeDays}
			},
			wantErr: true,
		},
		{
			name:    "destination resolution failure",
			reader:  strings.NewReader(runnableRunScript),
			params:  func(string) installParams { return installParams{Path: "\x00", ResolvePath: true} },
			wantErr: true,
		},
		{
			name:    "copy failure",
			reader:  failingReader{err: errors.New("read failed")},
			params:  func(dir string) installParams { return installParams{Path: dir, ResolvePath: true} },
			wantErr: true,
		},
		{
			name:   "success",
			reader: strings.NewReader(runnableRunScript),
			params: func(dir string) installParams { return installParams{Path: dir, ResolvePath: true} },
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			installDir := setupTestConfig(t)
			stream := &trackingReadCloser{reader: tc.reader}
			file := &providers.File{Name: "tool", Version: "1.0.0", Data: stream}
			if tc.file != nil {
				file = tc.file(stream)
			}
			holdNewProvider(t)
			newProvider = func(string, string) (providers.Provider, error) {
				return fetchBinaryTestProvider{id: "test", fetchFn: func(*providers.FetchOpts) (*providers.File, error) { return file, nil }}, nil
			}

			params := tc.params(installDir)
			params.URL = "https://example.test/tool"
			_, err := installBinary(params)
			if (err != nil) != tc.wantErr {
				t.Fatalf("installBinary() error = %v, want error = %t", err, tc.wantErr)
			}
			if stream.closeCount != 1 {
				t.Fatalf("fetched stream closed %d times, want 1", stream.closeCount)
			}
		})
	}
}

func TestFindManagedDuplicateByHash(t *testing.T) {
	bins := map[string]*config.Binary{
		"/tmp/tool-a": {Path: "/tmp/tool-a", Hash: "abc"},
		"/tmp/tool-b": {Path: "/tmp/tool-b", Hash: "def"},
		"/tmp/tool-c": {Path: "/tmp/tool-c", Hash: "abc"},
	}

	duplicatePath, ok := findManagedDuplicateByHash(bins, "/tmp/tool-a", "abc")
	if !ok {
		t.Fatal("expected duplicate hash to be found")
	}
	if duplicatePath != "/tmp/tool-c" {
		t.Fatalf("unexpected duplicate path: %s", duplicatePath)
	}
}

func TestFindManagedBinByAliasRejectsAmbiguousMatches(t *testing.T) {
	paths := []string{"/tmp/tool-a", "/tmp/tool-b"}
	_, err := findManagedBinByAlias(map[string]*config.Binary{
		paths[1]: {Path: paths[1], AppBundle: "Tool.app"},
		paths[0]: {Path: paths[0], RemoteName: "tool"},
	}, "tool")
	if err == nil {
		t.Fatal("expected ambiguous alias error")
	}
	if !strings.Contains(err.Error(), "ambiguous") || !strings.Contains(err.Error(), paths[0]) || !strings.Contains(err.Error(), paths[1]) {
		t.Fatalf("unexpected ambiguity error: %v", err)
	}
}

func TestResolveManagedBinSuggestionNonInteractive(t *testing.T) {
	previousInteractive := isPromptInteractive
	previousConfirm := confirmPrompt
	isPromptInteractive = func() bool { return false }
	confirmPrompt = func(_ string) error { return nil }
	defer func() {
		isPromptInteractive = previousInteractive
		confirmPrompt = previousConfirm
	}()

	_, err := resolveManagedBinSuggestion(map[string]*config.Binary{
		"/tmp/unison": {Path: "/tmp/unison"},
	}, "uni")
	if err == nil {
		t.Fatal("expected suggestion error")
	}
	if !errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("expected not found error, got: %v", err)
	}
	if !strings.Contains(err.Error(), `did you mean "unison"`) {
		t.Fatalf("unexpected suggestion error: %v", err)
	}
}

func TestResolveManagedBinSuggestionInteractiveAcceptsMatch(t *testing.T) {
	previousInteractive := isPromptInteractive
	previousConfirm := confirmPrompt
	isPromptInteractive = func() bool { return true }
	prompted := ""
	confirmPrompt = func(message string) error {
		prompted = message
		return nil
	}
	defer func() {
		isPromptInteractive = previousInteractive
		confirmPrompt = previousConfirm
	}()

	path, err := resolveManagedBinSuggestion(map[string]*config.Binary{
		"/tmp/unison": {Path: "/tmp/unison"},
	}, "uni")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if path != "/tmp/unison" {
		t.Fatalf("unexpected suggested path: %s", path)
	}
	if prompted != `Did you mean "unison"?` {
		t.Fatalf("unexpected prompt message: %s", prompted)
	}
}

func TestResolveManagedBinSuggestionAmbiguous(t *testing.T) {
	previousInteractive := isPromptInteractive
	previousConfirm := confirmPrompt
	isPromptInteractive = func() bool { return false }
	confirmPrompt = func(_ string) error { return nil }
	defer func() {
		isPromptInteractive = previousInteractive
		confirmPrompt = previousConfirm
	}()

	_, err := resolveManagedBinSuggestion(map[string]*config.Binary{
		"/tmp/unicode": {Path: "/tmp/unicode"},
		"/tmp/unison":  {Path: "/tmp/unison"},
	}, "uni")
	if err == nil {
		t.Fatal("expected ambiguous suggestion error")
	}
	if !errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("expected not found error, got: %v", err)
	}
	if !strings.Contains(err.Error(), "multiple matches: unicode, unison") {
		t.Fatalf("unexpected error message: %v", err)
	}
}

func TestResolveBinsToProcessUsesAcceptedSuggestion(t *testing.T) {
	setupTestConfig(t)
	path := filepath.Join(t.TempDir(), "unison")
	if err := config.UpsertBinaries(&config.Binary{Path: path, URL: "https://example.test/acme/unison", Version: "1.0.0"}); err != nil {
		t.Fatalf("failed to seed binary: %v", err)
	}

	previousInteractive := isPromptInteractive
	previousConfirm := confirmPrompt
	isPromptInteractive = func() bool { return true }
	confirmPrompt = func(_ string) error { return nil }
	defer func() {
		isPromptInteractive = previousInteractive
		confirmPrompt = previousConfirm
	}()

	bins, err := resolveBinsToProcess(config.Get().Bins, []string{"uni"})
	if err != nil {
		t.Fatalf("unexpected resolve error: %v", err)
	}
	if len(bins) != 1 {
		t.Fatalf("expected one resolved binary, got %d", len(bins))
	}
	if _, ok := bins[path]; !ok {
		t.Fatalf("expected resolved path %q", path)
	}
}

func TestFetchBinarySkipsNoOpProviderFallbackRetry(t *testing.T) {
	previousLogger := log.Log
	var logs bytes.Buffer
	logger := log.New(&logs)
	logger.Level = log.DebugLevel
	log.Log = logger
	defer func() {
		log.Log = previousLogger
	}()

	fetchCount := 0
	newProviderCalls := 0
	holdNewProvider(t)
	newProvider = func(_ string, forcedProvider string) (providers.Provider, error) {
		newProviderCalls++
		return fetchBinaryTestProvider{
			id:      "github",
			fetches: &fetchCount,
			fetchFn: func(*providers.FetchOpts) (*providers.File, error) {
				return nil, fmt.Errorf("%w: no linux asset", assets.ErrNoCompatibleFiles)
			},
		}, nil
	}

	provider, file, err := fetchBinary("https://example.test/owner/repo", "github", providers.FetchOpts{}, true)
	if !errors.Is(err, assets.ErrNoCompatibleFiles) {
		t.Fatalf("expected original compatibility error, got provider=%v file=%v err=%v", provider, file, err)
	}
	if provider != nil || file != nil {
		t.Fatalf("expected no provider or file on no-op fallback, got provider=%v file=%v", provider, file)
	}
	if fetchCount != 1 {
		t.Fatalf("expected exactly one fetch attempt, got %d", fetchCount)
	}
	if newProviderCalls != 2 {
		t.Fatalf("expected provider auto-detection lookup after forced provider failure, got %d calls", newProviderCalls)
	}
	if strings.Contains(logs.String(), "retrying with auto-detection") {
		t.Fatalf("expected no fallback retry warning when auto-detection resolves same provider, got %q", logs.String())
	}
}
