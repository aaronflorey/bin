package cmd

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aaronflorey/bin/pkg/binfs"
	"github.com/aaronflorey/bin/pkg/config"
	"github.com/caarlos0/log"
	"github.com/spf13/cobra"
)

func TestResolveManagedBinPathRejectsAmbiguousNames(t *testing.T) {
	paths := []string{filepath.Join(t.TempDir(), "rg"), filepath.Join(t.TempDir(), "rg")}
	bins := map[string]*config.Binary{
		paths[0]: {Path: paths[0]},
		paths[1]: {Path: paths[1]},
	}

	_, err := resolveManagedBinPath(bins, "rg", func(bin *config.Binary) bool {
		return binfs.SameCommand(filepath.Base(bin.Path), "rg")
	})
	if err == nil {
		t.Fatal("expected ambiguous managed-name error")
	}
	if !strings.Contains(err.Error(), "ambiguous") || !strings.Contains(err.Error(), paths[0]) || !strings.Contains(err.Error(), paths[1]) {
		t.Fatalf("unexpected ambiguity error: %v", err)
	}
}

func TestReadOnlyCommandsRejectLogFile(t *testing.T) {
	for _, command := range []string{"version", "search", "inspect", "browse"} {
		t.Run(command, func(t *testing.T) {
			logPath := filepath.Join(t.TempDir(), "bin.log")
			exitCode := -1
			root := newRootCmd("test", func(code int) { exitCode = code })
			root.cmd.SetOut(&bytes.Buffer{})
			root.Execute([]string{command, "--log-file", logPath, "source"})

			if exitCode != 1 {
				t.Fatalf("exit code = %d, want 1", exitCode)
			}
			if _, err := os.Stat(logPath); !os.IsNotExist(err) {
				t.Fatalf("read-only %s created the log file (stat error %v)", command, err)
			}
		})
	}
}

func TestReadOnlyCommandsReadConfigWithoutCreatingIt(t *testing.T) {
	setupTestConfig(t) // restores the shared in-memory config afterwards
	t.Cleanup(func() { _ = config.LoadExisting() })

	configPath := filepath.Join(t.TempDir(), "config.json")
	t.Setenv("BIN_CONFIG", configPath)
	run := func() {
		root := newRootCmd("test", func(int) {})
		root.cmd.SetOut(&bytes.Buffer{})
		root.Execute([]string{"version"})
	}

	run()
	if !config.Get().UseGHAuth {
		t.Fatal("absent config did not give the read-only command the gh-auth default")
	}
	if _, err := os.Stat(configPath); !os.IsNotExist(err) {
		t.Fatalf("read-only command created the config (stat error %v)", err)
	}

	if err := os.WriteFile(configPath, []byte(`{"use_gh_for_github_token": false}`), 0o600); err != nil {
		t.Fatal(err)
	}
	run()
	if config.Get().UseGHAuth {
		t.Fatal("read-only command ignored use_gh_for_github_token=false")
	}
}

func TestRootHasVerboseFlag(t *testing.T) {
	root := newRootCmd("test", func(int) {})

	if root.cmd.PersistentFlags().Lookup("verbose") == nil {
		t.Fatal("expected --verbose flag to be registered")
	}
	if root.cmd.PersistentFlags().Lookup("debug") == nil {
		t.Fatal("expected --debug flag alias to remain registered")
	}
	if root.cmd.PersistentFlags().Lookup("log-file") == nil {
		t.Fatal("expected --log-file flag to be registered")
	}
}

func TestRootVerboseSkipsSpinner(t *testing.T) {
	setupTestConfig(t)

	root := newRootCmd("test", func(int) {})

	var stdout bytes.Buffer
	root.cmd.SetOut(&stdout)
	root.cmd.SetErr(&stdout)

	var outType string
	var errType string
	trace := &cobra.Command{
		Use: "trace",
		RunE: func(cmd *cobra.Command, args []string) error {
			outType = fmt.Sprintf("%T", cmd.OutOrStdout())
			errType = fmt.Sprintf("%T", cmd.ErrOrStderr())
			return nil
		},
	}
	enableSpinner(trace)
	root.cmd.AddCommand(trace)

	previousLogger := log.Log
	var logs bytes.Buffer
	logger := log.New(&logs)
	log.Log = logger
	defer func() {
		log.Log = previousLogger
	}()

	root.Execute([]string{"--verbose", "trace"})

	if strings.Contains(outType, "stopWriter") {
		t.Fatalf("expected verbose mode to skip spinner stdout wrapper, got %q", outType)
	}
	if strings.Contains(errType, "stopWriter") {
		t.Fatalf("expected verbose mode to skip spinner stderr wrapper, got %q", errType)
	}
	if logger.Level != log.DebugLevel {
		t.Fatalf("expected verbose mode to enable debug level logging")
	}
	if !strings.Contains(logs.String(), "verbose logs enabled") {
		t.Fatalf("expected verbose startup log, got %q", logs.String())
	}
	if !strings.Contains(logs.String(), "Skipping spinner for trace because verbose logging is enabled") {
		t.Fatalf("expected verbose spinner skip log, got %q", logs.String())
	}
	if outType != "*bytes.Buffer" {
		t.Fatalf("unexpected stdout writer type: %q", outType)
	}
	if errType != "*bytes.Buffer" {
		t.Fatalf("unexpected stderr writer type: %q", errType)
	}
}

func TestRootLogFileCapturesVerboseLogs(t *testing.T) {
	setupTestConfig(t)

	root := newRootCmd("test", func(int) {})

	var stdout bytes.Buffer
	root.cmd.SetOut(&stdout)
	root.cmd.SetErr(&stdout)

	trace := &cobra.Command{
		Use: "trace",
		RunE: func(cmd *cobra.Command, args []string) error {
			log.Debug("trace command ran")
			return nil
		},
	}
	enableSpinner(trace)
	root.cmd.AddCommand(trace)

	logPath := filepath.Join(t.TempDir(), "bin.log")
	root.Execute([]string{"--verbose", "--log-file", logPath, "trace"})

	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("failed to read log file: %v", err)
	}

	logs := string(raw)
	if !strings.Contains(logs, "verbose logs enabled, version: test") {
		t.Fatalf("expected verbose startup log in file, got %q", logs)
	}
	if !strings.Contains(logs, "Skipping spinner for trace because verbose logging is enabled") {
		t.Fatalf("expected spinner skip log in file, got %q", logs)
	}
	if !strings.Contains(logs, "trace command ran") {
		t.Fatalf("expected command log in file, got %q", logs)
	}
}
