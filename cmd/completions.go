package cmd

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/aaronflorey/bin/pkg/completion"
	"github.com/aaronflorey/bin/pkg/config"
	"github.com/aaronflorey/bin/pkg/digest"
	"github.com/aaronflorey/bin/pkg/providers"
	"github.com/caarlos0/log"
	"github.com/spf13/cobra"
)

type completionsCmd struct {
	cmd *cobra.Command
}

type completionSyncCmd struct {
	cmd *cobra.Command
}

func newCompletionsCmd() *completionsCmd {
	root := &completionsCmd{}
	cmd := &cobra.Command{
		Use:           "completions",
		Short:         "Manage completions for binaries installed by bin",
		SilenceUsage:  true,
		SilenceErrors: true,
	}

	root.cmd = cmd
	cmd.AddCommand(newCompletionSyncCmd().cmd)
	return root
}

func newCompletionSyncCmd() *completionSyncCmd {
	root := &completionSyncCmd{}
	cmd := &cobra.Command{
		Use:           "sync <binary> <shell> [-- <generator-args...>]",
		Short:         "Install or refresh one managed binary completion",
		SilenceUsage:  true,
		SilenceErrors: true,
		Args: func(cmd *cobra.Command, args []string) error {
			_, _, _, err := parseCompletionSyncArgs(args, cmd.ArgsLenAtDash())
			return err
		},
		RunE: root.run,
	}

	root.cmd = cmd
	return root
}

func (root *completionSyncCmd) run(cmd *cobra.Command, args []string) error {
	binaryInput, shell, generatorArgs, err := parseCompletionSyncArgs(args, cmd.ArgsLenAtDash())
	if err != nil {
		return err
	}

	binaryPath, err := lookupManagedBinary(config.Get().Bins, binaryInput)
	if err != nil {
		return err
	}
	binary, err := config.GetBinary(binaryPath)
	if err != nil {
		return err
	}

	var bundled completion.BundledSource
	if bundledCompletionFetchEligible(binary) {
		bundled = func() ([]byte, error) { return fetchBundledCompletion(binary, shell, completion.Command(binary)) }
	}
	destination, err := completion.Install(binaryPath, shell, bundled, generatorArgs)
	if err != nil {
		return err
	}
	writeCompletionSetupGuidance(cmd, shell, destination)
	return nil
}

// bundledCompletionFetchEligible keeps sync from repeating providers whose
// fetch operation pulls an image or runs a local build. Other managed sources
// use their ordinary provider construction and fetch path.
func bundledCompletionFetchEligible(binary *config.Binary) bool {
	source := strings.TrimSpace(binary.URL)
	return source != "" && providers.SideEffect(source, binary.Provider) == ""
}

// fetchBundledCompletion refetches an HTTP-managed artifact using the same
// stored selection that lifecycle operations use. It returns the bundled script
// only when the fetched executable is the one installed, and nil when the
// release has none.
func fetchBundledCompletion(binary *config.Binary, shell, command string) ([]byte, error) {
	fetchOpts := providers.FetchOpts{
		Version:                  binary.Version,
		BundledCompletionShell:   shell,
		BundledCompletionCommand: command,
	}
	if err := applyStoredFetch(binary, &fetchOpts); err != nil {
		return nil, err
	}

	provider, err := newProvider(binary.URL, binary.Provider)
	if err != nil {
		return nil, err
	}
	file, err := provider.Fetch(&fetchOpts)
	if err != nil {
		return nil, err
	}
	if file == nil {
		return nil, errors.New("provider returned no fetched binary")
	}
	if len(file.BundledCompletion) == 0 {
		return nil, file.Close()
	}
	if file.Data == nil {
		return nil, errors.Join(errors.New("provider returned bundled completion without executable bytes"), file.Close())
	}

	fetchedHash, hashErr := digest.Reader(file.Data)
	if err := errors.Join(hashErr, file.Close()); err != nil {
		return nil, err
	}
	if !digest.Matches(fetchedHash, binary.Hash) {
		log.Debugf("Ignoring bundled completion: the fetched executable differs from the installed %s", binary.Path)
		return nil, nil
	}
	return file.BundledCompletion, nil
}

func parseCompletionSyncArgs(args []string, argsLenAtDash int) (string, string, []string, error) {
	commandArgs := args
	var generatorArgs []string
	if argsLenAtDash >= 0 {
		commandArgs = args[:argsLenAtDash]
		generatorArgs = slices.Clone(args[argsLenAtDash:])
	}
	if len(commandArgs) != 2 {
		return "", "", nil, fmt.Errorf("completions sync requires exactly one binary and one shell")
	}
	if err := completion.ValidateShell(commandArgs[1]); err != nil {
		return "", "", nil, err
	}
	return commandArgs[0], commandArgs[1], generatorArgs, nil
}

func writeCompletionSetupGuidance(cmd *cobra.Command, shell, destination string) {
	directory := filepath.Dir(destination)
	fmt.Fprintf(cmd.OutOrStdout(), "Installed completion: %s\n", destination)
	switch shell {
	case "bash":
		fmt.Fprintf(cmd.OutOrStdout(), "Bash: source this file, or add %s to your existing completion setup.\n", directory)
	case "zsh":
		fmt.Fprintf(cmd.OutOrStdout(), "Zsh: add %s to fpath before running compinit.\n", directory)
	case "fish":
		fmt.Fprintf(cmd.OutOrStdout(), "Fish: add %s to fish_complete_path.\n", directory)
	}
}
