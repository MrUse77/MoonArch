package cmd

import (
	"fmt"
	"runtime"

	"github.com/spf13/cobra"
)

// Version is the CLI version. It is injected at build time with:
//
//	go build -ldflags "-X github.com/MrUse77/dots-cli/cmd.Version=v0.1.0"
var Version = "dev"

// BuildCommit is the source commit of the binary. It follows the same
// build-time injection convention as Version:
//
//	go build -ldflags "-X github.com/MrUse77/dots-cli/cmd.BuildCommit=$(git rev-parse HEAD)"
//
// When it is not injected (development builds, `go install`), it keeps the
// explicit "unknown" default: state.json then records that the commit of the
// binary is unknown instead of inventing one.
var BuildCommit = "unknown"

var versionCmd = &cobra.Command{
	Use:   "version",
	Short: "Muestra la versión del CLI",
	RunE:  runVersion,
}

func runVersion(cmd *cobra.Command, _ []string) error {
	fmt.Fprintf(cmd.OutOrStdout(), "moonarch %s (%s/%s)\n", Version, runtime.GOOS, runtime.GOARCH)
	return nil
}

func init() {
	rootCmd.AddCommand(versionCmd)
}
