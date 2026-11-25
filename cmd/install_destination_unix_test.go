//go:build !windows

package cmd

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/aaronflorey/bin/pkg/config"
	"github.com/aaronflorey/bin/pkg/providers"
)

func TestUnixInstallDestinationWithBackslashUsesDefaultPath(t *testing.T) {
	defaultPath := setupTestConfig(t)
	requestedName := `tool\alias`

	originalRegistry := lifecycleRegistry
	originalProviderFactory := newProvider
	t.Cleanup(func() {
		lifecycleRegistry = originalRegistry
		newProvider = originalProviderFactory
	})
	newProvider = func(string, string) (providers.Provider, error) {
		return testFetchProvider{file: &providers.File{Data: strings.NewReader(""), Name: "tool", Version: "1.0.0"}}, nil
	}

	registry := make(map[string]lifecycleStrategy, len(originalRegistry))
	for mode, strategy := range originalRegistry {
		registry[mode] = strategy
	}
	var got installParams
	binaryStrategy := registry[config.InstallModeBinary]
	binaryStrategy.install = func(opts installParams) (*installResult, error) {
		got = opts
		return &installResult{Name: requestedName, Version: "1.0.0", Path: opts.Path}, nil
	}
	registry[config.InstallModeBinary] = binaryStrategy
	lifecycleRegistry = registry

	root := newInstallCmd()
	if err := root.installTarget(root.cmd, installTarget{url: "github.com/acme/tool", path: requestedName}); err != nil {
		t.Fatalf("installTarget() error = %v", err)
	}
	want := filepath.Join(defaultPath, requestedName)
	if got.Path != want {
		t.Fatalf("install path = %q, want %q", got.Path, want)
	}
}
