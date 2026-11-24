package cmd

import "github.com/spf13/cobra"

const (
	spinnerAnnotation  = "bin.spinner"
	readOnlyAnnotation = "bin.read-only"
)

func annotate(cmd *cobra.Command, key string) {
	if cmd.Annotations == nil {
		cmd.Annotations = map[string]string{}
	}

	cmd.Annotations[key] = "true"
}

func enableSpinner(cmd *cobra.Command) {
	annotate(cmd, spinnerAnnotation)
}

func shouldShowSpinner(cmd *cobra.Command) bool {
	return cmd.Annotations[spinnerAnnotation] == "true"
}

// markReadOnly flags a command that must not create or modify configuration,
// default paths, caches, log files, or install state. It reads the existing
// configuration without locking it (config.LoadExisting).
func markReadOnly(cmd *cobra.Command) {
	annotate(cmd, readOnlyAnnotation)
}

func isReadOnly(cmd *cobra.Command) bool {
	return cmd.Annotations[readOnlyAnnotation] == "true"
}
