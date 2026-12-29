package cmd

import (
	"errors"
	"fmt"
	"os"

	"github.com/MrUse77/dots-cli/pkg/release"
	"github.com/spf13/cobra"
)

var rootCmd = &cobra.Command{
	Use:   "moonarch-cli",
	Short: "Moonarch CLI - dotfiles manager",
	Long:  `A robust Go CLI to manage dotfiles and apply themes dynamically.`,
}

func Execute() {
	if err := rootCmd.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(commandExitCode(err))
	}
}

func commandExitCode(err error) int {
	var themeUsage themeUsageError
	if errors.As(err, &themeUsage) {
		return 2
	}
	if errors.Is(err, release.ErrIndeterminateJournal) {
		return 2
	}
	return 1
}
