package cmd

import (
	"testing"

	"github.com/aaronflorey/bin/pkg/providers"
)

// The prompt and process seams are package variables; each helper restores the
// previous value when the test ends.

func stubInteractive(t *testing.T, interactive bool) {
	t.Helper()
	previous := isPromptInteractive
	t.Cleanup(func() { isPromptInteractive = previous })
	isPromptInteractive = func() bool { return interactive }
}

func stubConfirm(t *testing.T, confirm func(string) error) {
	t.Helper()
	previous := confirmPrompt
	t.Cleanup(func() { confirmPrompt = previous })
	confirmPrompt = confirm
}

func holdExecCommand(t *testing.T) {
	t.Helper()
	previous := execCommand
	t.Cleanup(func() { execCommand = previous })
}

func holdNewProvider(t *testing.T) {
	t.Helper()
	previous := newProvider
	t.Cleanup(func() { newProvider = previous })
}

// holdLifecycleRegistry restores the lifecycle registry when the test ends and
// returns the registry in place before the test.
func holdLifecycleRegistry(t *testing.T) map[string]lifecycleStrategy {
	t.Helper()
	previous := lifecycleRegistry
	t.Cleanup(func() { lifecycleRegistry = previous })
	return previous
}

// stubHistorylessProvider answers every source with a provider that has no
// release history, so release lane discovery finds nothing.
func stubHistorylessProvider(t *testing.T) {
	t.Helper()
	holdNewProvider(t)
	newProvider = func(string, string) (providers.Provider, error) { return testFetchProvider{}, nil }
}
