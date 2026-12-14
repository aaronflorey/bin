package cmd

import (
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/aaronflorey/bin/pkg/binfs"
	"github.com/aaronflorey/bin/pkg/config"
	"github.com/aaronflorey/bin/pkg/prompt"
	"github.com/aaronflorey/bin/pkg/providers"
	"github.com/aaronflorey/bin/pkg/spinner"
	"github.com/caarlos0/log"
	"github.com/fatih/color"
	"github.com/spf13/cobra"
)

func Execute(version string, exit func(int), args []string) {
	// The elevated filesystem helper must run before cobra and config
	// loading: it may run as root and must not read config or run hooks.
	if len(args) > 0 && args[0] == binfs.HelperCommand {
		if err := binfs.RunHelper(args[1:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			exit(1)
		}
		return
	}
	if os.Getenv("CI") != "" {
		color.NoColor = false
	}

	newRootCmd(version, exit).Execute(args)
}

func (cmd *rootCmd) Execute(args []string) {
	cmd.cmd.SetArgs(args)

	previousLogger := log.Log
	defer func() {
		log.Log = previousLogger
	}()
	defer cmd.closeLogFile()
	defer spinner.Stop()

	if defaultCommand(cmd.cmd, args) {
		if len(args) > 0 {
			fmt.Fprintf(os.Stderr, "unknown command: bin %s\n", args[0])
			cmd.exit(1)
			return
		}
		cmd.cmd.SetArgs([]string{"list"})
	}

	command, err := cmd.cmd.ExecuteC()
	if err != nil {
		code := 1
		var eerr *exitError
		if errors.As(err, &eerr) {
			code = eerr.code
		}
		if command == nil {
			command = cmd.cmd
		}
		reportCommandError(command.CommandPath(), err, code)
		log.WithError(err).Error("command failed")
		cmd.exit(code)
	}
}

func (cmd *rootCmd) closeLogFile() {
	if cmd.logWriter == nil {
		return
	}
	if err := cmd.logWriter.Close(); err != nil {
		fmt.Fprintf(os.Stderr, "could not close log file %s: %v\n", cmd.logFile, err)
	}
	cmd.logWriter = nil
}

type rootCmd struct {
	cmd     *cobra.Command
	logFile string
	verbose bool
	exit    func(int)

	logWriter *os.File
}

func newRootCmd(version string, exit func(int)) *rootCmd {
	root := &rootCmd{exit: exit}
	cmd := &cobra.Command{
		Use:           "bin",
		Short:         "Effortless binary manager",
		Version:       version,
		SilenceUsage:  true,
		SilenceErrors: true,
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			// Read-only commands are handled before configureLogger so
			// --log-file cannot create a durable log file.
			if isReadOnly(cmd) {
				if strings.TrimSpace(root.logFile) != "" {
					return fmt.Errorf("%s is read-only and cannot write --log-file", cmd.Name())
				}
				if root.verbose {
					log.SetLevel(log.DebugLevel)
				}
				// Providers read use_gh_for_github_token from the loaded config.
				// An unreadable config must not stop commands that never needed
				// it; LoadExisting leaves the defaults in place.
				if err := config.LoadExisting(); err != nil {
					log.WithError(err).Debug("could not read config for a read-only command; using defaults")
				}
				return nil
			}

			if err := root.configureLogger(); err != nil {
				return err
			}

			if root.verbose {
				log.SetLevel(log.DebugLevel)
				log.Debugf("verbose logs enabled, version: %s", version)
			}

			if err := config.CheckAndLoad(chooseDefaultDir); err != nil {
				return fmt.Errorf("error loading config file: %w", err)
			}

			if shouldShowSpinner(cmd) {
				if root.verbose {
					log.Debugf("Skipping spinner for %s because verbose logging is enabled", cmd.Name())
				} else {
					cmd.SetOut(spinner.Writer(cmd.OutOrStdout()))
					cmd.SetErr(spinner.Writer(cmd.ErrOrStderr()))
					log.Log = newSpinnerLogger(root.logWriter)
					spinner.Start()
				}
			}

			return nil
		},
	}

	cmd.PersistentFlags().StringVar(&root.logFile, "log-file", "", "Write logs to the specified file")
	cmd.PersistentFlags().BoolVar(&root.verbose, "verbose", false, "Enable verbose logging")
	cmd.PersistentFlags().BoolVar(&root.verbose, "debug", false, "Enable verbose logging")
	cmd.PersistentFlags().BoolVar(&allowInsecureHTTP, "allow-insecure-http", false, "Allow generic http:// downloads")
	cmd.AddCommand(
		newInstallCmd().cmd,
		newRunCmd().cmd,
		newEnsureCmd().cmd,
		newOutdatedCmd().cmd,
		newUpdateCmd().cmd,
		newSetConfigCmd().cmd,
		newExportCmd().cmd,
		newImportCmd().cmd,
		newPinCmd().cmd,
		newUnpinCmd().cmd,
		newMoveCmd().cmd,
		newRemoveCmd().cmd,
		newRecoverCmd().cmd,
		newListCmd().cmd,
		newPruneCmd().cmd,
		newCompletionsCmd().cmd,
		newVersionCmd(version).cmd,
		newInspectCmd().cmd,
		newSearchCmd().cmd,
		newBrowseCmd().cmd,
	)

	root.cmd = cmd
	return root
}

// allowInsecureHTTP is bound to --allow-insecure-http and read by
// newProviderWithPolicy.
var allowInsecureHTTP bool

// newProvider is how every command builds a provider; tests replace it.
var newProvider = newProviderWithPolicy

func chooseDefaultDir(candidates []string) (string, error) {
	return prompt.SelectOrEnter("Pick a default download dir: ", candidates)
}

func newProviderWithPolicy(u, provider string) (providers.Provider, error) {
	if err := providers.ValidateURL(u, provider, allowInsecureHTTP); err != nil {
		return nil, err
	}
	return providers.New(u, provider)
}

// configureLogger sends logs to --log-file, replacing the default logger.
func (cmd *rootCmd) configureLogger() error {
	path := strings.TrimSpace(cmd.logFile)
	if path == "" {
		return nil
	}

	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}

	cmd.logWriter = file
	logger := log.New(file)
	copyLoggerSettings(logger, log.Log)
	log.Log = logger
	return nil
}

// newSpinnerLogger writes to stderr through the spinner writer, so a log line
// clears the spinner first, and also to extra when set. Colour is detected on
// the real stderr, and extra gets its own detection so a file stays plain.
func newSpinnerLogger(extra *os.File) log.Interface {
	logger := log.New(os.Stderr)
	logger.Writer.Forward = spinner.Writer(logger.Writer.Forward)
	if extra != nil {
		logger.Writer.Forward = io.MultiWriter(logger.Writer.Forward, log.New(extra).Writer)
	}

	copyLoggerSettings(logger, log.Log)
	return logger
}

func copyLoggerSettings(dst *log.Logger, src log.Interface) {
	if previous, ok := src.(*log.Logger); ok {
		dst.Level = previous.Level
		dst.Padding = previous.Padding
	}
}

func defaultCommand(cmd *cobra.Command, args []string) bool {
	// A command other than root means the user chose one.
	xmd, _, _ := cmd.Find(args)
	if xmd != cmd {
		return false
	}

	// Cobra's built-in completion command.
	// ref: https://github.com/kubernetes/kubectl/blob/04af20f5a9d2b56d910a36fec84f21164df65d32/pkg/cmd/cmd.go#L132
	if len(args) > 0 &&
		(args[0] == "completion" ||
			args[0] == cobra.ShellCompRequestCmd ||
			args[0] == cobra.ShellCompNoDescRequestCmd) {
		return false
	}

	if len(args) == 0 {
		return true
	}

	// Standalone flags handled by the root command itself; anything else is
	// an unknown command.
	return !slices.Contains([]string{"-h", "--help", "-v", "--version", "help"}, args[0])
}
