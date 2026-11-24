package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
)

func assertConfigFileMode(t *testing.T, configPath string) {
	t.Helper()

	if runtime.GOOS == "windows" {
		t.Skip("permission bits are not stable on Windows")
	}

	info, err := os.Stat(configPath)
	if err != nil {
		t.Fatalf("failed to stat config file: %v", err)
	}

	if got := info.Mode().Perm(); got != configFileMode {
		t.Fatalf("expected config file mode %04o, got %04o", configFileMode, got)
	}
}

func TestCheckAndLoadAllowsFreshBINCONFIGPath(t *testing.T) {
	t.Cleanup(func() {
		cfg = config{}
	})

	configPath := filepath.Join(t.TempDir(), "nested", "config.json")
	defaultPath := filepath.Join(t.TempDir(), "bin")
	t.Setenv("BIN_CONFIG", configPath)
	t.Setenv("BIN_EXE_DIR", defaultPath)

	if err := CheckAndLoad(nil); err != nil {
		t.Fatalf("CheckAndLoad returned error: %v", err)
	}

	if cfg.DefaultPath != defaultPath {
		t.Fatalf("expected default path %q, got %q", defaultPath, cfg.DefaultPath)
	}
	if cfg.Bins == nil {
		t.Fatal("expected bins map to be initialized")
	}
	if _, err := os.Stat(configPath); err != nil {
		t.Fatalf("expected config file to be created: %v", err)
	}
	assertConfigFileMode(t, configPath)

	raw, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("failed to read config file: %v", err)
	}

	var persisted config
	if err := json.Unmarshal(raw, &persisted); err != nil {
		t.Fatalf("expected valid config json, got error: %v", err)
	}
	if persisted.DefaultPath != defaultPath {
		t.Fatalf("expected persisted default path %q, got %q", defaultPath, persisted.DefaultPath)
	}
}

func TestBinaryIntegrityRecordsLoadAndCloneWithoutMigration(t *testing.T) {
	t.Cleanup(func() { cfg = config{} })

	configPath := filepath.Join(t.TempDir(), "config.json")
	defaultPath := t.TempDir()
	t.Setenv("BIN_CONFIG", configPath)
	t.Setenv("BIN_EXE_DIR", defaultPath)
	oldConfig := fmt.Sprintf(`{"default_path":%q,"bins":{"/tmp/old":{"path":"/tmp/old","remote_name":"old","version":"1.0.0","hash":"old-hash","url":"https://example.test/old","provider":"generic"}}}`, defaultPath)
	if err := os.WriteFile(configPath, []byte(oldConfig), 0o600); err != nil {
		t.Fatalf("write old config: %v", err)
	}
	if err := CheckAndLoad(nil); err != nil {
		t.Fatalf("load old config: %v", err)
	}
	if got := cfg.Bins["/tmp/old"]; got == nil || got.DownloadIntegrity != nil || got.InstalledIntegrity != nil {
		t.Fatalf("old config integrity fields = %#v, want nil", got)
	}

	bin := &Binary{
		Path: "/tmp/new", Hash: "installed-sha", DownloadIntegrity: &IntegrityRecord{Algorithm: "sha256", Scope: "download", Result: "verified"},
		InstalledIntegrity: &IntegrityRecord{Algorithm: "sha256", Observed: "installed-sha", Scope: "installed", Result: "verified"},
	}
	if err := UpsertBinaries(bin); err != nil {
		t.Fatalf("upsert binary: %v", err)
	}
	bin.DownloadIntegrity.Result = "changed"
	bin.InstalledIntegrity.Observed = "changed"
	stored := cfg.Bins[bin.Path]
	if stored.DownloadIntegrity.Result != "verified" || stored.InstalledIntegrity.Observed != "installed-sha" {
		t.Fatalf("upsert retained caller-owned integrity pointers: %#v", stored)
	}

	if err := CheckAndLoad(nil); err != nil {
		t.Fatalf("reload config: %v", err)
	}
	stored = cfg.Bins[bin.Path]
	if stored.DownloadIntegrity == nil || stored.InstalledIntegrity == nil || stored.InstalledIntegrity.Observed != "installed-sha" {
		t.Fatalf("integrity records did not round trip: %#v", stored)
	}
}

func TestBinarySelectionIntentLoadsClonesAndPersists(t *testing.T) {
	t.Cleanup(func() { cfg = config{} })

	configPath := filepath.Join(t.TempDir(), "config.json")
	defaultPath := t.TempDir()
	t.Setenv("BIN_CONFIG", configPath)
	t.Setenv("BIN_EXE_DIR", defaultPath)
	oldConfig := fmt.Sprintf(`{"default_path":%q,"bins":{"/tmp/old":{"path":"/tmp/old","remote_name":"old","version":"1.0.0","hash":"old-hash","url":"https://example.test/old","provider":"generic"}}}`, defaultPath)
	if err := os.WriteFile(configPath, []byte(oldConfig), 0o600); err != nil {
		t.Fatalf("write old config: %v", err)
	}
	if err := CheckAndLoad(nil); err != nil {
		t.Fatalf("load old config: %v", err)
	}
	if got := cfg.Bins["/tmp/old"]; got == nil || got.SelectionIntent != nil {
		t.Fatalf("old config selection intent = %#v, want nil", got)
	}

	variant := "static"
	bin := &Binary{
		Path: "/tmp/new",
		SelectionIntent: &SelectionDescriptor{
			LogicalProduct: "tool",
			Target:         &SelectionTarget{OS: "linux", Architecture: "amd64", ABI: "gnu", CPUVariant: "avx2"},
			ArchiveMember:  "tool/bin/tool",
			Variant:        &variant,
		},
	}
	clone := CloneBinary(bin)
	clone.SelectionIntent.Target.CPUVariant = "baseline"
	*clone.SelectionIntent.Variant = "other"
	if *bin.SelectionIntent.Variant != "static" {
		t.Fatal("clone mutated source build variant")
	}
	if bin.SelectionIntent.Target.CPUVariant != "avx2" {
		t.Fatalf("clone mutated source selection intent: %#v", bin.SelectionIntent)
	}
	if err := UpsertBinaries(bin); err != nil {
		t.Fatalf("upsert binary: %v", err)
	}
	bin.SelectionIntent.ArchiveMember = "changed/tool"
	stored := cfg.Bins[bin.Path]
	if stored.SelectionIntent == nil || stored.SelectionIntent.ArchiveMember != "tool/bin/tool" {
		t.Fatalf("upsert retained caller-owned selection intent: %#v", stored)
	}

	if err := CheckAndLoad(nil); err != nil {
		t.Fatalf("reload config: %v", err)
	}
	stored = cfg.Bins[bin.Path]
	if stored.SelectionIntent == nil || stored.SelectionIntent.LogicalProduct != "tool" ||
		stored.SelectionIntent.Target == nil || stored.SelectionIntent.Target.OS != "linux" ||
		stored.SelectionIntent.Target.Architecture != "amd64" || stored.SelectionIntent.Target.ABI != "gnu" ||
		stored.SelectionIntent.Target.CPUVariant != "avx2" ||
		stored.SelectionIntent.Variant == nil || *stored.SelectionIntent.Variant != "static" ||
		stored.SelectionIntent.ArchiveMember != "tool/bin/tool" {
		t.Fatalf("selection intent did not round trip: %#v", stored)
	}
}

func TestCompletionOwnershipClonesAndSurvivesOrdinaryUpdates(t *testing.T) {
	configPath, binDir := setupTransactionConfig(t)
	path := filepath.Join(binDir, "tool")
	shell := "bash"
	ownership := map[string]*CompletionOwnershipRecord{
		"bash": {Path: filepath.Join(filepath.Dir(configPath), "completions", "bash", "tool"), SHA256: "bash-hash"},
		"zsh":  {Path: filepath.Join(filepath.Dir(configPath), "completions", "zsh", "_tool"), SHA256: "zsh-hash"},
	}
	initial := &Binary{Path: path, Version: "1.0.0", CompletionShell: &shell, CompletionOwnership: ownership}
	clone := CloneBinary(initial)
	*clone.CompletionShell = "fish"
	clone.CompletionOwnership["bash"].SHA256 = "changed"
	delete(clone.CompletionOwnership, "zsh")
	if *initial.CompletionShell != "bash" || initial.CompletionOwnership["bash"].SHA256 != "bash-hash" || initial.CompletionOwnership["zsh"] == nil {
		t.Fatalf("clone mutated source completion settings: %#v", initial)
	}
	if err := UpsertBinaries(initial); err != nil {
		t.Fatalf("seed binary: %v", err)
	}

	if err := UpsertBinaries(&Binary{Path: path, Version: "2.0.0"}); err != nil {
		t.Fatalf("update binary: %v", err)
	}
	if got := cfg.Bins[path]; got == nil || got.Version != "2.0.0" || got.CompletionShell == nil || *got.CompletionShell != "bash" || got.CompletionOwnership["bash"].SHA256 != "bash-hash" || got.CompletionOwnership["zsh"].SHA256 != "zsh-hash" {
		t.Fatalf("upsert discarded local completion settings: %#v", got)
	}

	if err := CommitBinaryTransaction(BinaryTransaction{
		Cleanup:                 func() error { return nil },
		DestinationPath:         path,
		ReserveRollbackArtifact: reserveRollback(path, "completion-owner"),
		ID:                      "completion-owner", Intended: &Binary{Path: path, Version: "3.0.0"},
		Publish:  func() error { return nil },
		Rollback: func() error { return nil },
	}); err != nil {
		t.Fatalf("transaction update: %v", err)
	}
	if got := cfg.Bins[path]; got == nil || got.Version != "3.0.0" || got.CompletionShell == nil || *got.CompletionShell != "bash" || got.CompletionOwnership["bash"].SHA256 != "bash-hash" || got.CompletionOwnership["zsh"].SHA256 != "zsh-hash" {
		t.Fatalf("transaction discarded local completion settings: %#v", got)
	}

	off := ""
	if err := UpsertBinaries(&Binary{Path: path, Version: "4.0.0", CompletionShell: &off}); err != nil {
		t.Fatalf("disable automatic completions: %v", err)
	}
	if got := cfg.Bins[path]; got == nil || got.CompletionShell != nil {
		t.Fatalf("explicit off did not clear local completion shell: %#v", got)
	}

	cfg = config{}
	if err := CheckAndLoad(nil); err != nil {
		t.Fatalf("reload config: %v", err)
	}
	if got := cfg.Bins[path]; got == nil || got.CompletionShell != nil || got.CompletionOwnership["bash"].Path != ownership["bash"].Path || got.CompletionOwnership["zsh"].SHA256 != "zsh-hash" {
		t.Fatalf("local completion settings did not persist: %#v", got)
	}
}

func TestCheckAndLoadDoesNotRewriteExistingConfigWithoutDefaultPath(t *testing.T) {
	t.Cleanup(func() {
		cfg = config{}
	})

	configPath := filepath.Join(t.TempDir(), "config.json")
	defaultPath := filepath.Join(t.TempDir(), "bin")
	t.Setenv("BIN_CONFIG", configPath)
	t.Setenv("BIN_EXE_DIR", defaultPath)

	if err := os.WriteFile(configPath, []byte("{}\n"), 0o644); err != nil {
		t.Fatalf("failed to seed config file: %v", err)
	}

	beforeInfo, err := os.Stat(configPath)
	if err != nil {
		t.Fatalf("failed to stat seeded config file: %v", err)
	}

	if err := CheckAndLoad(nil); err != nil {
		t.Fatalf("CheckAndLoad returned error: %v", err)
	}

	if cfg.DefaultPath != defaultPath {
		t.Fatalf("expected in-memory default path %q, got %q", defaultPath, cfg.DefaultPath)
	}

	raw, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("failed to read config file: %v", err)
	}
	if got := string(raw); got != "{}\n" {
		t.Fatalf("expected existing config to remain unchanged, got %q", got)
	}

	afterInfo, err := os.Stat(configPath)
	if err != nil {
		t.Fatalf("failed to stat config file after load: %v", err)
	}

	if runtime.GOOS != "windows" && afterInfo.Mode().Perm() != beforeInfo.Mode().Perm() {
		t.Fatalf("expected config mode to remain %04o, got %04o", beforeInfo.Mode().Perm(), afterInfo.Mode().Perm())
	}
}

func TestUpsertBinaryPersistsValidConfig(t *testing.T) {
	t.Cleanup(func() {
		cfg = config{}
	})

	configPath := filepath.Join(t.TempDir(), "config.json")
	defaultPath := filepath.Join(t.TempDir(), "bin")
	t.Setenv("BIN_CONFIG", configPath)
	t.Setenv("BIN_EXE_DIR", defaultPath)

	if err := CheckAndLoad(nil); err != nil {
		t.Fatalf("CheckAndLoad returned error: %v", err)
	}

	binary := &Binary{
		Path:    filepath.Join(defaultPath, "tool"),
		Version: "1.2.3",
		URL:     "https://example.test/tool",
	}
	if err := UpsertBinaries(binary); err != nil {
		t.Fatalf("UpsertBinary returned error: %v", err)
	}
	assertConfigFileMode(t, configPath)

	raw, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("failed to read config file: %v", err)
	}

	var persisted config
	if err := json.Unmarshal(raw, &persisted); err != nil {
		t.Fatalf("expected valid config json, got error: %v", err)
	}
	if got := persisted.Bins[binary.Path]; got == nil || got.Version != binary.Version {
		t.Fatalf("expected persisted binary %+v, got %+v", binary, got)
	}
}

func TestSetRewritesExistingConfigOnExplicitMutation(t *testing.T) {
	t.Cleanup(func() {
		cfg = config{}
	})

	configPath := filepath.Join(t.TempDir(), "config.json")
	updatedPath := filepath.Join(t.TempDir(), "bin")
	t.Setenv("BIN_CONFIG", configPath)

	if err := os.WriteFile(configPath, []byte("{}\n"), 0o644); err != nil {
		t.Fatalf("failed to seed config file: %v", err)
	}

	if err := Set("default_path", updatedPath); err != nil {
		t.Fatalf("Set returned error: %v", err)
	}

	assertConfigFileMode(t, configPath)

	raw, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("failed to read config file: %v", err)
	}

	var persisted config
	if err := json.Unmarshal(raw, &persisted); err != nil {
		t.Fatalf("expected valid config json, got error: %v", err)
	}
	if persisted.DefaultPath != updatedPath {
		t.Fatalf("expected persisted default path %q, got %q", updatedPath, persisted.DefaultPath)
	}
}

func TestUpsertBinaryReloadsLatestOnDiskState(t *testing.T) {
	t.Cleanup(func() {
		cfg = config{}
	})

	configPath := filepath.Join(t.TempDir(), "config.json")
	defaultPath := filepath.Join(t.TempDir(), "bin")
	t.Setenv("BIN_CONFIG", configPath)
	t.Setenv("BIN_EXE_DIR", defaultPath)

	if err := CheckAndLoad(nil); err != nil {
		t.Fatalf("CheckAndLoad returned error: %v", err)
	}

	stale := config{
		DefaultPath: defaultPath,
		Bins: map[string]*Binary{
			filepath.Join(defaultPath, "from-disk"): {
				Path:    filepath.Join(defaultPath, "from-disk"),
				Version: "1.0.0",
				URL:     "https://example.test/from-disk",
			},
		},
	}
	raw, err := json.Marshal(stale)
	if err != nil {
		t.Fatalf("failed to marshal stale config: %v", err)
	}
	if err := os.WriteFile(configPath, raw, 0o644); err != nil {
		t.Fatalf("failed to overwrite config: %v", err)
	}

	newBinary := &Binary{
		Path:    filepath.Join(defaultPath, "new-binary"),
		Version: "2.0.0",
		URL:     "https://example.test/new-binary",
	}
	if err := UpsertBinaries(newBinary); err != nil {
		t.Fatalf("UpsertBinary returned error: %v", err)
	}
	assertConfigFileMode(t, configPath)

	persistedRaw, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("failed to read config file: %v", err)
	}

	var persisted config
	if err := json.Unmarshal(persistedRaw, &persisted); err != nil {
		t.Fatalf("expected valid config json, got error: %v", err)
	}
	if persisted.Bins[filepath.Join(defaultPath, "from-disk")] == nil {
		t.Fatal("expected on-disk binary to be preserved")
	}
	if persisted.Bins[newBinary.Path] == nil {
		t.Fatal("expected new binary to be persisted")
	}
}

func TestCheckAndLoadUsesXDGConfigHome(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("XDG config path is Unix-specific")
	}

	t.Cleanup(func() {
		cfg = config{}
	})

	homeDir := t.TempDir()
	xdgDir := filepath.Join(t.TempDir(), "xdg")
	defaultPath := filepath.Join(t.TempDir(), "bin")
	if err := os.MkdirAll(xdgDir, 0o755); err != nil {
		t.Fatalf("failed to create XDG config dir: %v", err)
	}

	t.Setenv("HOME", homeDir)
	t.Setenv("XDG_CONFIG_HOME", xdgDir)
	t.Setenv("BIN_EXE_DIR", defaultPath)
	t.Setenv("BIN_CONFIG", "")

	if err := CheckAndLoad(nil); err != nil {
		t.Fatalf("CheckAndLoad returned error: %v", err)
	}

	configPath := filepath.Join(xdgDir, "bin", "config.json")
	if _, err := os.Stat(configPath); err != nil {
		t.Fatalf("expected config file at XDG path: %v", err)
	}
}

func TestRunHooksRunsOnlyHooksOfTheRequestedType(t *testing.T) {
	t.Cleanup(func() {
		cfg = config{}
	})

	marker := filepath.Join(t.TempDir(), "ran")
	touch := func(name string) RunHook {
		return RunHook{Command: os.Args[0], Args: []string{"-test.run=TestConfigHookHelperProcess", "--", "touch", marker + "-" + name}}
	}
	pre, post := touch("pre"), touch("post")
	pre.Type, post.Type = PreInstall, PostInstall
	cfg.Hooks = []RunHook{pre, post}

	if err := RunHooks(PreInstall); err != nil {
		t.Fatalf("RunHooks: %v", err)
	}
	if _, err := os.Stat(marker + "-pre"); err != nil {
		t.Fatalf("pre-install hook did not run: %v", err)
	}
	if _, err := os.Stat(marker + "-post"); !os.IsNotExist(err) {
		t.Fatalf("post-install hook ran for pre-install: %v", err)
	}
}

func TestRunHooksReturnsCommandOutputAndExitError(t *testing.T) {
	t.Cleanup(func() {
		cfg = config{}
	})

	cfg.Hooks = []RunHook{{
		Type:    PreInstall,
		Command: os.Args[0],
		Args:    []string{"-test.run=TestConfigHookHelperProcess", "--", "fail"},
	}}

	err := RunHooks(PreInstall)
	if err == nil {
		t.Fatal("expected RunHooks to fail")
	}
	if !strings.Contains(err.Error(), "hook failure output") {
		t.Fatalf("expected hook output in error, got: %v", err)
	}
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 7 {
		t.Fatalf("expected the hook's exit error to stay inspectable, got: %v", err)
	}
}

func TestConfigHookHelperProcess(t *testing.T) {
	args := os.Args
	for i, arg := range args {
		if arg == "--" && i+1 < len(args) {
			if args[i+1] == "fail" {
				fmt.Fprint(os.Stderr, "hook failure output")
				os.Exit(7)
			}
			if args[i+1] == "touch" && i+2 < len(args) {
				if err := os.WriteFile(args[i+2], nil, 0o600); err != nil {
					os.Exit(1)
				}
			}
			break
		}
	}
}

func TestCheckAndLoadUseGHAuth(t *testing.T) {
	for name, test := range map[string]struct {
		content string
		want    bool
	}{
		"absent key defaults to true": {content: "{}\n", want: true},
		"explicit false stays false":  {content: `{"use_gh_for_github_token": false}` + "\n", want: false},
		"explicit true":               {content: `{"use_gh_for_github_token": true}` + "\n", want: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Cleanup(func() { cfg = config{} })

			configPath := filepath.Join(t.TempDir(), "config.json")
			t.Setenv("BIN_CONFIG", configPath)
			t.Setenv("BIN_EXE_DIR", filepath.Join(t.TempDir(), "bin"))
			if err := os.WriteFile(configPath, []byte(test.content), 0o644); err != nil {
				t.Fatalf("failed to seed config file: %v", err)
			}

			if err := CheckAndLoad(nil); err != nil {
				t.Fatalf("CheckAndLoad returned error: %v", err)
			}
			if cfg.UseGHAuth != test.want {
				t.Fatalf("UseGHAuth = %v, want %v", cfg.UseGHAuth, test.want)
			}
		})
	}
}

func setupTransactionConfig(t *testing.T) (string, string) {
	t.Helper()

	cfg = config{}
	t.Cleanup(func() { cfg = config{} })
	configPath := filepath.Join(t.TempDir(), "config.json")
	binDir := t.TempDir()
	t.Setenv("BIN_CONFIG", configPath)
	t.Setenv("BIN_EXE_DIR", binDir)
	if err := CheckAndLoad(nil); err != nil {
		t.Fatalf("CheckAndLoad: %v", err)
	}
	return configPath, binDir
}

func TestCommitBinaryTransactionReloadsAndMergesCurrentConfig(t *testing.T) {
	configPath, binDir := setupTransactionConfig(t)
	diskBinary := &Binary{Path: filepath.Join(binDir, "from-disk"), Version: "1.0.0"}
	seed := config{DefaultPath: binDir, Bins: map[string]*Binary{diskBinary.Path: diskBinary}}
	raw, err := json.Marshal(seed)
	if err != nil {
		t.Fatalf("marshal seed config: %v", err)
	}
	if err := os.WriteFile(configPath, raw, configFileMode); err != nil {
		t.Fatalf("write seed config: %v", err)
	}

	intended := &Binary{Path: filepath.Join(binDir, "new"), Version: "2.0.0"}
	if err := CommitBinaryTransaction(BinaryTransaction{
		Cleanup:                 func() error { return nil },
		DestinationPath:         intended.Path,
		ReserveRollbackArtifact: reserveRollback(intended.Path, "transaction-new"),
		ID:                      "transaction-new", Intended: intended,
		Publish:  func() error { return nil },
		Rollback: func() error { return nil },
	}); err != nil {
		t.Fatalf("CommitBinaryTransaction: %v", err)
	}

	var persisted config
	persistedRaw, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read persisted config: %v", err)
	}
	if err := json.Unmarshal(persistedRaw, &persisted); err != nil {
		t.Fatalf("unmarshal persisted config: %v", err)
	}
	if persisted.Bins[diskBinary.Path] == nil || persisted.Bins[intended.Path] == nil {
		t.Fatalf("transaction discarded unrelated state: %#v", persisted.Bins)
	}
	if got, err := GetBinary(intended.Path); err != nil || got == nil || got.Version != intended.Version {
		t.Fatalf("in-memory config not synchronized: binary=%#v err=%v", got, err)
	}
}

func TestCommitBinaryTransactionKeepsConcurrentDifferentBinaries(t *testing.T) {
	_, binDir := setupTransactionConfig(t)
	paths := []string{filepath.Join(binDir, "one"), filepath.Join(binDir, "two")}
	errs := make(chan error, len(paths))
	var group sync.WaitGroup
	for _, path := range paths {
		group.Add(1)
		go func(path string) {
			defer group.Done()
			errs <- CommitBinaryTransaction(BinaryTransaction{
				Cleanup:                 func() error { return nil },
				DestinationPath:         path,
				ReserveRollbackArtifact: reserveRollback(path, filepath.Base(path)),
				ID:                      filepath.Base(path), Intended: &Binary{Path: path, Version: "1.0.0"},
				Publish:  func() error { return nil },
				Rollback: func() error { return nil },
			})
		}(path)
	}
	group.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent transaction: %v", err)
		}
	}
	for _, path := range paths {
		if got, err := GetBinary(path); err != nil || got == nil {
			t.Fatalf("transaction for %q missing: binary=%#v err=%v", path, got, err)
		}
	}
}

func TestCommitBinaryTransactionSerializesSameBinaryPublication(t *testing.T) {
	_, binDir := setupTransactionConfig(t)
	path := filepath.Join(binDir, "tool")
	entered := make(chan struct{}, 2)
	release := make(chan struct{})
	errs := make(chan error, 2)
	for _, version := range []string{"1.0.0", "2.0.0"} {
		go func(version string) {
			errs <- CommitBinaryTransaction(BinaryTransaction{
				Cleanup:                 func() error { return nil },
				DestinationPath:         path,
				ReserveRollbackArtifact: reserveRollback(path, version),
				ID:                      version, Intended: &Binary{Path: path, Version: version},
				Publish: func() error {
					entered <- struct{}{}
					<-release
					return nil
				},
				Rollback: func() error { return nil },
			})
		}(version)
	}
	<-entered
	select {
	case <-entered:
		t.Fatal("same-path publication callbacks ran concurrently")
	default:
	}
	close(release)
	<-entered
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatalf("same-path transaction: %v", err)
		}
	}
}

func TestCommitBinaryTransactionConfigFailureRestoresPublishedExecutableAndRecord(t *testing.T) {
	_, binDir := setupTransactionConfig(t)
	path := filepath.Join(binDir, "tool")
	if err := os.WriteFile(path, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	previous := &Binary{Path: path, Version: "1.0.0", Hash: "old-hash"}
	if err := UpsertBinaries(previous); err != nil {
		t.Fatal(err)
	}
	backup := path + ".rollback"
	originalWrite := writeConfig
	writeConfig = func(string, config) error { return errors.New("config write failed") }
	t.Cleanup(func() { writeConfig = originalWrite })

	err := CommitBinaryTransaction(BinaryTransaction{
		Cleanup:                 func() error { return nil },
		DestinationPath:         path,
		ReserveRollbackArtifact: reserveRollback(path, "restore-old"),
		ID:                      "restore-old", Intended: &Binary{Path: path, Version: "2.0.0", Hash: "new-hash"},
		Publish: func() error {
			if err := os.Rename(path, backup); err != nil {
				return err
			}
			return os.WriteFile(path, []byte("new"), 0o755)
		},
		Rollback: func() error {
			if err := os.Remove(path); err != nil {
				return err
			}
			return os.Rename(backup, path)
		},
	})
	if err == nil || !strings.Contains(err.Error(), "config write failed") {
		t.Fatalf("transaction error = %v, want config write failure", err)
	}
	contents, err := os.ReadFile(path)
	if err != nil || string(contents) != "old" {
		t.Fatalf("executable after rollback = %q, err=%v", contents, err)
	}
	stored, err := GetBinary(path)
	if err != nil || stored == nil || stored.Version != previous.Version || stored.Hash != previous.Hash {
		t.Fatalf("record after rollback = %#v, err=%v", stored, err)
	}
}

func TestUnresolvedBinaryTransactionBlocksSameKeyAndPersists(t *testing.T) {
	configPath, binDir := setupTransactionConfig(t)
	path := filepath.Join(binDir, "tool")
	writeErr := errors.New("write failed")
	originalWrite := writeConfig
	writes := 0
	writeConfig = func(path string, current config) error {
		writes++
		if writes == 1 {
			return writeErr
		}
		return originalWrite(path, current)
	}
	t.Cleanup(func() { writeConfig = originalWrite })

	err := CommitBinaryTransaction(BinaryTransaction{
		Cleanup: func() error { return nil },
		ID:      "owner-a", Intended: &Binary{Path: path, Version: "2.0.0"}, DestinationPath: path,
		ReserveRollbackArtifact: func() (string, error) { return filepath.Join(binDir, "tool.rollback-owner-a"), nil },
		Publish:                 func() error { return nil },
		Rollback:                func() error { return errors.New("rollback failed") },
	})
	if !errors.Is(err, writeErr) {
		t.Fatalf("transaction error = %v, want config write failure", err)
	}
	if _, err := GetBinary(path); !errors.Is(err, ErrBinaryRecoveryRequired) {
		t.Fatalf("GetBinary error = %v, want unresolved state", err)
	}

	called := false
	err = CommitBinaryTransaction(BinaryTransaction{
		Cleanup:                 func() error { return nil },
		DestinationPath:         path,
		ReserveRollbackArtifact: reserveRollback(path, "owner-b"),
		ID:                      "owner-b", Intended: &Binary{Path: path, Version: "3.0.0"},
		Publish:  func() error { called = true; return nil },
		Rollback: func() error { return nil },
	})
	if !errors.Is(err, ErrBinaryRecoveryRequired) || called {
		t.Fatalf("same-key transaction error=%v publish-called=%t", err, called)
	}

	persistedRaw, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read persisted config: %v", err)
	}
	var persisted config
	if err := json.Unmarshal(persistedRaw, &persisted); err != nil {
		t.Fatalf("unmarshal persisted config: %v", err)
	}
	if state := persisted.UnresolvedTransactions[path]; state == nil || state.ID != "owner-a" || state.ArtifactPath == "" || state.Intended.Version != "2.0.0" {
		t.Fatalf("persisted unresolved state = %#v", state)
	}
	cfg = config{}
	if err := CheckAndLoad(nil); err != nil {
		t.Fatalf("CheckAndLoad must leave reconciliation available: %v", err)
	}
	if _, err := GetBinary(path); !errors.Is(err, ErrBinaryRecoveryRequired) {
		t.Fatalf("reloaded unresolved record error = %v", err)
	}
}

func TestRecoverBinaryTransactionUsesOwnedHashEvidence(t *testing.T) {
	configPath, binDir := setupTransactionConfig(t)
	path := filepath.Join(binDir, "tool")
	backup := path + ".rollback-owner"
	if err := os.WriteFile(path, []byte("new"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(backup, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	oldHash, _, err := transactionFileHash(backup)
	if err != nil {
		t.Fatal(err)
	}
	newHash, _, err := transactionFileHash(path)
	if err != nil {
		t.Fatal(err)
	}
	previous := &Binary{Path: path, Version: "1.0.0", Hash: oldHash}
	intended := &Binary{Path: path, Version: "2.0.0", Hash: newHash}
	loaded := config{DefaultPath: binDir, Bins: map[string]*Binary{path: previous}, UnresolvedTransactions: map[string]*UnresolvedBinaryTransaction{path: {ID: "owner", DestinationPath: path, ArtifactPath: backup, Previous: previous, Intended: intended}}}
	if err := writeConfig(configPath, loaded); err != nil {
		t.Fatal(err)
	}
	if err := writeTransactionJournal(configPath, path, loaded.UnresolvedTransactions[path]); err != nil {
		t.Fatal(err)
	}
	cfg = config{}
	if err := CheckAndLoad(nil); err != nil {
		t.Fatal(err)
	}
	if err := RecoverBinaryTransaction(path); err != nil {
		t.Fatal(err)
	}
	cfg = config{}
	if err := CheckAndLoad(nil); err != nil {
		t.Fatal(err)
	}
	if got, err := GetBinary(path); err != nil || got == nil || got.Version != intended.Version {
		t.Fatalf("recovered binary = %#v, err=%v", got, err)
	}
	if _, err := os.Stat(backup); !os.IsNotExist(err) {
		t.Fatalf("owned backup remains: %v", err)
	}
}

func TestRecoverBinaryTransactionRestoresPreviousOrRemovesUnpublishedNewInstall(t *testing.T) {
	t.Run("restore previous backup", func(t *testing.T) {
		configPath, binDir := setupTransactionConfig(t)
		path := filepath.Join(binDir, "tool")
		backup := path + ".rollback-owner"
		if err := os.WriteFile(backup, []byte("old"), 0o755); err != nil {
			t.Fatal(err)
		}
		oldHash, _, err := transactionFileHash(backup)
		if err != nil {
			t.Fatal(err)
		}
		previous := &Binary{Path: path, Version: "1.0.0", Hash: oldHash}
		seedRecoveryTransaction(t, configPath, binDir, path, &UnresolvedBinaryTransaction{ID: "owner", DestinationPath: path, ArtifactPath: backup, Previous: previous, Intended: &Binary{Path: path, Version: "2.0.0", Hash: "new-hash"}}, previous)
		if err := RecoverBinaryTransaction(path); err != nil {
			t.Fatal(err)
		}
		cfg = config{}
		if err := CheckAndLoad(nil); err != nil {
			t.Fatal(err)
		}
		if got, err := GetBinary(path); err != nil || got == nil || got.Version != previous.Version {
			t.Fatalf("recovered record = %#v err=%v", got, err)
		}
		if _, err := os.Stat(backup); !os.IsNotExist(err) {
			t.Fatalf("owned backup remains: %v", err)
		}
	})

	t.Run("new install was never published", func(t *testing.T) {
		configPath, binDir := setupTransactionConfig(t)
		path := filepath.Join(binDir, "tool")
		unresolved := &UnresolvedBinaryTransaction{ID: "owner", DestinationPath: path, Intended: &Binary{Path: path, Version: "1.0.0", Hash: "new-hash"}}
		seedRecoveryTransaction(t, configPath, binDir, path, unresolved, nil)
		if err := RecoverBinaryTransaction(path); err != nil {
			t.Fatal(err)
		}
		cfg = config{}
		if err := CheckAndLoad(nil); err != nil {
			t.Fatal(err)
		}
		if got, err := GetBinary(path); err != nil || got != nil {
			t.Fatalf("unpublished new install persisted: %#v err=%v", got, err)
		}
		if _, ok := cfg.UnresolvedTransactions[path]; ok {
			t.Fatal("unpublished new install remained unresolved")
		}
	})
}

func seedRecoveryTransaction(t *testing.T, configPath, binDir, path string, unresolved *UnresolvedBinaryTransaction, current *Binary) {
	t.Helper()
	loaded := config{DefaultPath: binDir, Bins: map[string]*Binary{}, UnresolvedTransactions: map[string]*UnresolvedBinaryTransaction{path: unresolved}}
	if current != nil {
		loaded.Bins[path] = current
	}
	if err := writeConfig(configPath, loaded); err != nil {
		t.Fatal(err)
	}
	if err := writeTransactionJournal(configPath, path, unresolved); err != nil {
		t.Fatal(err)
	}
	cfg = config{}
	if err := CheckAndLoad(nil); err != nil {
		t.Fatal(err)
	}
}

func TestCommitBinaryTransactionCleanupFailureKeepsRecoveryState(t *testing.T) {
	configPath, binDir := setupTransactionConfig(t)
	path := filepath.Join(binDir, "tool")
	intended := &Binary{Path: path, Version: "2.0.0"}
	transactionID := "intent-owner"
	backup := path + ".rollback-" + transactionID
	err := CommitBinaryTransaction(BinaryTransaction{
		ID: transactionID, Intended: intended, DestinationPath: path,
		ReserveRollbackArtifact: func() (string, error) { return backup, nil },
		Publish: func() error {
			if _, err := os.Stat(transactionJournalPath(configPath, transactionID)); err != nil {
				t.Fatalf("publish started without durable intent journal: %v", err)
			}
			data, err := os.ReadFile(transactionJournalPath(configPath, transactionID))
			if err != nil {
				t.Fatal(err)
			}
			var journal transactionJournal
			if err := json.Unmarshal(data, &journal); err != nil || journal.Unresolved.ArtifactPath != backup {
				t.Fatalf("intent journal did not reserve owned backup: %#v err=%v", journal, err)
			}
			return nil
		},
		Rollback: func() error { return nil },
		Cleanup:  func() error { return errors.New("backup cleanup failed") },
	})
	if err == nil || !strings.Contains(err.Error(), "backup cleanup failed") {
		t.Fatalf("commit error = %v, want cleanup failure", err)
	}
	if _, err := os.Stat(transactionJournalPath(configPath, transactionID)); err != nil {
		t.Fatalf("cleanup failure unexpectedly removed journal: %v", err)
	}
	cfg = config{}
	if err := CheckAndLoad(nil); err != nil {
		t.Fatal(err)
	}
	if _, err := GetBinary(path); !errors.Is(err, ErrBinaryRecoveryRequired) {
		t.Fatalf("cleanup failure left ordinary state usable: %v", err)
	}
}

func TestCommitBinaryTransactionRejectsUnsafeJournalOwner(t *testing.T) {
	_, binDir := setupTransactionConfig(t)
	err := CommitBinaryTransaction(BinaryTransaction{
		Cleanup:                 func() error { return nil },
		DestinationPath:         filepath.Join(binDir, "tool"),
		ReserveRollbackArtifact: reserveRollback(filepath.Join(binDir, "tool"), "outside"),
		ID:                      "../outside",
		Intended:                &Binary{Path: filepath.Join(binDir, "tool")},
		Publish:                 func() error { return nil },
		Rollback:                func() error { return nil },
	})
	if err == nil || !strings.Contains(err.Error(), "invalid binary transaction owner") {
		t.Fatalf("transaction error = %v, want unsafe owner rejection", err)
	}
}

func TestUseGHAuthFalseSurvivesWriteAndReload(t *testing.T) {
	t.Cleanup(func() { cfg = config{} })

	configPath := filepath.Join(t.TempDir(), "config.json")
	t.Setenv("BIN_CONFIG", configPath)
	t.Setenv("BIN_EXE_DIR", t.TempDir())
	if err := CheckAndLoad(nil); err != nil {
		t.Fatalf("CheckAndLoad: %v", err)
	}

	if err := Set("use_gh_for_github_token", "false"); err != nil {
		t.Fatalf("Set: %v", err)
	}
	// An unrelated write must not turn the stored false back into the default.
	if err := UpsertBinaries(&Binary{Path: filepath.Join(t.TempDir(), "tool")}); err != nil {
		t.Fatalf("UpsertBinaries: %v", err)
	}

	cfg = config{}
	if err := CheckAndLoad(nil); err != nil {
		t.Fatalf("reload: %v", err)
	}
	if cfg.UseGHAuth {
		t.Fatal("use_gh_for_github_token=false was lost on reload")
	}
}

func TestSetRejectsUnknownKeyAndBadBoolean(t *testing.T) {
	t.Cleanup(func() { cfg = config{} })
	t.Setenv("BIN_CONFIG", filepath.Join(t.TempDir(), "config.json"))

	if err := Set("nope", "x"); !errors.Is(err, ErrInvalidConfigKey) {
		t.Fatalf("unknown key error = %v, want ErrInvalidConfigKey", err)
	}
	if err := Set("use_gh_for_github_token", "maybe"); err == nil || errors.Is(err, ErrInvalidConfigKey) {
		t.Fatalf("bad boolean error = %v, want a value error", err)
	}
	if got := ValidKeys(); !slices.Equal(got, []string{"default_path", "use_gh_for_github_token"}) {
		t.Fatalf("ValidKeys = %v", got)
	}
}

func TestCheckAndLoadTreatsWhitespaceOnlyFileAsEmpty(t *testing.T) {
	t.Cleanup(func() { cfg = config{} })

	configPath := filepath.Join(t.TempDir(), "config.json")
	t.Setenv("BIN_CONFIG", configPath)
	t.Setenv("BIN_EXE_DIR", t.TempDir())
	if err := os.WriteFile(configPath, []byte(" \n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := CheckAndLoad(nil); err != nil {
		t.Fatalf("CheckAndLoad: %v", err)
	}
	if cfg.Bins == nil || !cfg.UseGHAuth {
		t.Fatalf("whitespace-only config did not load as empty defaults: %#v", cfg)
	}
}

func TestWriteThroughSymlinkedConfigKeepsLinkAndMode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation needs privileges on Windows")
	}
	t.Cleanup(func() { cfg = config{} })

	dir := t.TempDir()
	target := filepath.Join(dir, "dotfiles-config.json")
	link := filepath.Join(dir, "config.json")
	if err := os.WriteFile(target, []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BIN_CONFIG", link)

	if err := Set("default_path", dir); err != nil {
		t.Fatalf("Set: %v", err)
	}

	info, err := os.Lstat(link)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("config.json is no longer a symlink: %v, err=%v", info, err)
	}
	assertConfigFileMode(t, target)
	raw, err := os.ReadFile(target)
	if err != nil || !strings.Contains(string(raw), dir) {
		t.Fatalf("symlink target not updated: %q err=%v", raw, err)
	}
}

func TestBinaryEqualIgnoresMachineLocalCompletionFields(t *testing.T) {
	shell := "bash"
	variant := "static"
	base := &Binary{Path: "/bin/tool", Version: "1.0.0", SelectionIntent: &SelectionDescriptor{Variant: &variant, Target: &SelectionTarget{OS: "linux"}}, DownloadIntegrity: &IntegrityRecord{Result: "verified"}}

	local := CloneBinary(base)
	local.CompletionShell = &shell
	local.CompletionOwnership = map[string]*CompletionOwnershipRecord{"bash": {Path: "/c", SHA256: "x"}}
	if !base.Equal(local) || !local.Equal(base) {
		t.Fatal("completion settings made equal records differ")
	}
	if !(*Binary)(nil).Equal(nil) || base.Equal(nil) {
		t.Fatal("nil records must equal only nil")
	}

	other := CloneBinary(base)
	otherVariant := "gnu"
	other.SelectionIntent.Variant = &otherVariant
	if base.Equal(other) {
		t.Fatal("a nested selection difference was ignored")
	}
	other = CloneBinary(base)
	other.DownloadIntegrity.Result = "failed"
	if base.Equal(other) {
		t.Fatal("a nested integrity difference was ignored")
	}
}

func TestCloneBinaryDoesNotShareNestedValues(t *testing.T) {
	newOriginal := func() *Binary {
		shell := "zsh"
		variant := "static"
		return &Binary{
			Path: "/bin/tool", MinAgeDays: 3, CompletionShell: &shell,
			SelectionIntent:     &SelectionDescriptor{Variant: &variant, Target: &SelectionTarget{OS: "linux"}},
			InstalledIntegrity:  &IntegrityRecord{Result: "verified"},
			CompletionOwnership: map[string]*CompletionOwnershipRecord{"zsh": {Path: "/c"}},
		}
	}
	original := newOriginal()
	clone := CloneBinary(original)
	if clone.MinAgeDays != 3 {
		t.Fatalf("scalar field not copied: %#v", clone)
	}

	*clone.CompletionShell = "bash"
	*clone.SelectionIntent.Variant = "gnu"
	clone.SelectionIntent.Target.OS = "darwin"
	clone.InstalledIntegrity.Result = "failed"
	clone.CompletionOwnership["zsh"].Path = "/other"
	if !reflect.DeepEqual(original, newOriginal()) {
		t.Fatalf("mutating the clone changed the original: %#v", original)
	}
}

func TestPickDefaultPathOffersWritablePathDirsInOrderAndValidatesChoice(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the unavailable ~/.local/bin setup is Unix-specific")
	}

	home := t.TempDir()
	// A file where ~/.local should be keeps the preferred directory unavailable.
	if err := os.WriteFile(filepath.Join(home, ".local"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("BIN_EXE_DIR", "")

	first, second := t.TempDir(), t.TempDir()
	notDir := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(notDir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", strings.Join([]string{first, notDir, filepath.Join(first, "missing"), second, first}, string(filepath.ListSeparator)))

	var offered []string
	got, err := pickDefaultPath(func(candidates []string) (string, error) {
		offered = candidates
		return candidates[1], nil
	})
	if err != nil {
		t.Fatalf("pickDefaultPath: %v", err)
	}
	if want := []string{first, second}; !slices.Equal(offered, want) {
		t.Fatalf("offered candidates = %v, want %v", offered, want)
	}
	if got != second {
		t.Fatalf("picked %q, want %q", got, second)
	}

	if _, err := pickDefaultPath(func([]string) (string, error) { return notDir, nil }); err == nil {
		t.Fatal("a chosen path that is not a directory was accepted")
	}
	chooseErr := errors.New("aborted")
	if _, err := pickDefaultPath(func([]string) (string, error) { return "", chooseErr }); !errors.Is(err, chooseErr) {
		t.Fatalf("chooser error = %v, want it returned", err)
	}
}

func TestCheckDirExistsAndWritableRejectsFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := checkDirExistsAndWritable(file); err == nil {
		t.Fatal("a regular file was accepted as a download directory")
	}
}

func TestRecoverBinaryTransactionIgnoresLocalCompletionChanges(t *testing.T) {
	configPath, binDir := setupTransactionConfig(t)
	path := filepath.Join(binDir, "tool")
	if err := os.WriteFile(path, []byte("new"), 0o755); err != nil {
		t.Fatal(err)
	}
	newHash, _, err := transactionFileHash(path)
	if err != nil {
		t.Fatal(err)
	}
	intended := &Binary{Path: path, Version: "2.0.0", Hash: newHash}
	shell := "bash"
	current := CloneBinary(intended)
	current.CompletionShell = &shell
	seedRecoveryTransaction(t, configPath, binDir, path, &UnresolvedBinaryTransaction{ID: "owner", DestinationPath: path, Intended: intended}, current)

	if err := RecoverBinaryTransaction(path); err != nil {
		t.Fatalf("recovery rejected a record that only gained a local completion shell: %v", err)
	}
}

func TestTransactionJournalLifecycle(t *testing.T) {
	configPath, binDir := setupTransactionConfig(t)
	path := filepath.Join(binDir, "tool")
	journalPath := transactionJournalPath(configPath, "owner")

	err := CommitBinaryTransaction(BinaryTransaction{
		Cleanup:                 func() error { return nil },
		DestinationPath:         path,
		ReserveRollbackArtifact: reserveRollback(path, "owner"),
		ID:                      "owner", Intended: &Binary{Path: path, Version: "1.0.0"},
		Publish:  func() error { return nil },
		Rollback: func() error { return nil },
	})
	if err != nil {
		t.Fatalf("CommitBinaryTransaction: %v", err)
	}
	if _, err := os.Stat(journalPath); !os.IsNotExist(err) {
		t.Fatalf("journal remains after a confirmed commit: %v", err)
	}

	publishErr := errors.New("publish failed")
	err = CommitBinaryTransaction(BinaryTransaction{
		Cleanup:                 func() error { return nil },
		DestinationPath:         path,
		ReserveRollbackArtifact: reserveRollback(path, "owner"),
		ID:                      "owner", Intended: &Binary{Path: path, Version: "2.0.0"},
		Publish:  func() error { return publishErr },
		Rollback: func() error { return nil },
	})
	if !errors.Is(err, publishErr) {
		t.Fatalf("error = %v, want publish failure", err)
	}
	if _, err := os.Stat(journalPath); !os.IsNotExist(err) {
		t.Fatalf("journal remains after a confirmed rollback: %v", err)
	}
	if got, err := GetBinary(path); err != nil || got == nil || got.Version != "1.0.0" {
		t.Fatalf("record after confirmed rollback = %#v, err=%v", got, err)
	}
}

func TestLoadReadsJournalsWrittenWithState(t *testing.T) {
	configPath, binDir := setupTransactionConfig(t)
	path := filepath.Join(binDir, "tool")
	legacy := fmt.Sprintf(`{"path":%q,"state":"committed","unresolved":{"id":"legacy","destination_path":%q,"intended":{"path":%q}}}`, path, path, path)
	if err := os.WriteFile(transactionJournalPath(configPath, "legacy"), []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg = config{}
	if err := CheckAndLoad(nil); err != nil {
		t.Fatalf("CheckAndLoad: %v", err)
	}
	if _, err := GetBinary(path); !errors.Is(err, ErrBinaryRecoveryRequired) {
		t.Fatalf("legacy journal not loaded as unresolved: %v", err)
	}
}

// reserveRollback names a rollback artifact the way the installer's backup
// helper does: the destination plus ".rollback-" and a unique suffix.
func reserveRollback(path, id string) func() (string, error) {
	return func() (string, error) { return path + ".rollback-" + id, nil }
}
