package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/MrUse77/dots-cli/pkg/installer"
	"github.com/MrUse77/dots-cli/pkg/installer/external"
	"github.com/MrUse77/dots-cli/pkg/installer/plan"
	"github.com/MrUse77/dots-cli/pkg/installer/ui"
	"github.com/spf13/cobra"
)

const hyprlandInstanceSignatureEnv = "HYPRLAND_INSTANCE_SIGNATURE"

const onlyPluginsFlag = "only"

// pluginsDependencies is the injectable boundary for the standalone plugins command.
type pluginsDependencies struct {
	out           io.Writer
	errOut        io.Writer
	input         io.Reader
	lookupEnv     func(string) (string, bool)
	buildPlan     func(selected []string) (plan.InstallationPlan, error)
	executor      ui.Executor
	programRunner ui.ProgramRunner
}

func defaultPluginsDependencies(cmd *cobra.Command) pluginsDependencies {
	out := cmd.OutOrStdout()
	errOut := cmd.ErrOrStderr()
	input := cmd.InOrStdin()
	runner := external.NewRunner(nil).WithStdio(input, out, errOut)
	return pluginsDependencies{
		out:           out,
		errOut:        errOut,
		input:         input,
		lookupEnv:     os.LookupEnv,
		buildPlan:     newHyprlandPluginsPlan,
		executor:      installer.NewExternalOnlyExecutor(runner),
		programRunner: nil,
	}
}

func newHyprlandPluginsPlan(selected []string) (plan.InstallationPlan, error) {
	actions, err := installer.HyprlandPluginActions(selected)
	if err != nil {
		return plan.InstallationPlan{}, err
	}
	return plan.NewInstallationPlanWithActions("hyprland-plugins", nil, actions)
}

func requireHyprlandInstanceSignature(lookupEnv func(string) (string, bool)) error {
	if lookupEnv == nil {
		lookupEnv = os.LookupEnv
	}
	if value, ok := lookupEnv(hyprlandInstanceSignatureEnv); !ok || value == "" {
		return errors.New("HYPRLAND_INSTANCE_SIGNATURE is not available; start Hyprland and retry with moonarch-cli plugins")
	}
	return nil
}

func runPluginsWithDeps(cmd *cobra.Command, deps pluginsDependencies, selected []string) error {
	if err := requireHyprlandInstanceSignature(deps.lookupEnv); err != nil {
		return err
	}
	if deps.buildPlan == nil {
		return errors.New("plugins command has no plan factory")
	}
	pluginPlan, err := deps.buildPlan(selected)
	if err != nil {
		return err
	}
	if deps.executor == nil {
		return errors.New("plugins command has no executor")
	}

	ctx := cmd.Context()
	if ctx == nil {
		ctx = context.Background()
	}
	rpt, aborted, err := ui.RunWithContext(ctx, pluginPlan, deps.executor, deps.input, deps.out, deps.programRunner)
	if aborted {
		if deps.out != nil {
			fmt.Fprintln(deps.out, "Plugin installation cancelled.")
		}
		return nil
	}
	if rpt != nil && deps.out != nil {
		printExecutionReport(deps.out, rpt)
	}
	return err
}

var pluginsCmd = &cobra.Command{
	Use:   "plugins",
	Short: "Install the Hyprland plugins with hyprpm",
	Long: `Install and enable the Hyprland plugins in an active session.

Start Hyprland first, then review the plan before confirming execution.

Without the --only flag all plugins in the catalog are installed (hyprbars
and split-monitor-workspaces); with --only you pick one or more, e.g.
--only hyprbars.`,
	RunE: runPlugins,
}

func runPlugins(cmd *cobra.Command, _ []string) error {
	selected, err := cmd.Flags().GetStringSlice(onlyPluginsFlag)
	if err != nil {
		return err
	}
	return runPluginsWithDeps(cmd, defaultPluginsDependencies(cmd), selected)
}

func init() {
	pluginsCmd.Flags().StringSlice(onlyPluginsFlag, nil,
		"Plugins to install. All plugins are installed by default; example: --only hyprbars or --only hyprbars,split-monitor-workspaces")
	rootCmd.AddCommand(pluginsCmd)
}
