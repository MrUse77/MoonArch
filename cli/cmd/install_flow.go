package cmd

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/MrUse77/dots-cli/pkg/installer"
	"github.com/MrUse77/dots-cli/pkg/installer/external"
	"github.com/MrUse77/dots-cli/pkg/installer/plan"
	"github.com/MrUse77/dots-cli/pkg/installer/report"
	"github.com/MrUse77/dots-cli/pkg/installer/transaction"
	"github.com/MrUse77/dots-cli/pkg/installer/ui"
	"github.com/MrUse77/dots-cli/pkg/installer/ui/menu"
	"github.com/spf13/cobra"
)

// RepositoryState is the result of a read-only repository lookup.
type RepositoryState struct {
	Root  string
	Found bool
}

// RepositoryLocator resolves the repository root without mutation or command
// execution.
type RepositoryLocator interface {
	Locate(startDir string) (RepositoryState, error)
}

// repositoryLocator implements the current lookup precedence: current-directory
// ancestry, DOTFILES_DIR, then $HOME/.cache/dotfiles.
type repositoryLocator struct{}

func (repositoryLocator) Locate(startDir string) (RepositoryState, error) {
	root, err := resolveRepositoryRoot(startDir)
	if err == nil {
		return RepositoryState{Root: root, Found: true}, nil
	}
	if errors.Is(err, ErrRepositoryNotFound) {
		return RepositoryState{Found: false}, nil
	}
	// A lookup error is neither proof of absence nor a safe basis for the
	// mutating missing-clone flow: propagate it.
	return RepositoryState{}, err
}

// PhaseExecutor runs a phase plan and returns a per-phase execution report.
type PhaseExecutor interface {
	Execute(context.Context, plan.InstallationPlan) (*report.ExecutionReport, error)
}

// MenuResult is the menu's output after the user confirms or cancels.
type MenuResult struct {
	Categories []menu.Category
	Groups     []string
	Excluded   []string
}

func printDeferredHyprlandPluginsNotice(w io.Writer, groups []string) {
	for _, group := range groups {
		if group != plan.GroupPlugins {
			continue
		}
		fmt.Fprintln(w, "")
		fmt.Fprintln(w, "Hyprland plugins were deferred.")
		fmt.Fprintln(w, "    Start Hyprland and run moonarch-cli plugins to install them.")
		return
	}
}

// MenuRunner displays the interactive menu and returns the confirmed selections.
type MenuRunner func(input io.Reader, output io.Writer, errOutput io.Writer) (*MenuResult, error)

// VendorAsker asks the GPU vendor question on input/output and returns the
// answer. It must never return a vendor without an explicit answer.
type VendorAsker func(input io.Reader, output io.Writer) (plan.GPUVendor, error)

// askGPUVendor is the production prompt. It loops until the answer maps to a
// vendor; EOF without an answer is an error, never a silent default.
func askGPUVendor(input io.Reader, output io.Writer) (plan.GPUVendor, error) {
	reader := bufio.NewReader(input)
	for {
		fmt.Fprintln(output, "")
		fmt.Fprintln(output, "Which GPU does this machine have?")
		fmt.Fprintln(output, "  1) AMD")
		fmt.Fprintln(output, "  2) NVIDIA")
		fmt.Fprintln(output, "  3) Intel")
		fmt.Fprintln(output, "  4) none")
		fmt.Fprint(output, "Answer [1-4]: ")
		line, err := reader.ReadString('\n')
		if vendor, ok := plan.ParseGPUVendor(line); ok {
			return vendor, nil
		}
		if strings.TrimSpace(line) != "" {
			fmt.Fprintf(output, "Invalid answer: %q\n", strings.TrimSpace(line))
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return "", fmt.Errorf("GPU vendor answer: input ended without an answer")
			}
			return "", fmt.Errorf("read GPU vendor: %w", err)
		}
	}
}

// resolveGPUVendor returns the vendor answer for this run: the --vendor flag
// when given, otherwise the interactive prompt. It never defaults to a vendor;
// an absent answer yields the zero value, which installs no vendor packages.
func resolveGPUVendor(deps installDependencies) (plan.GPUVendor, error) {
	if deps.vendor != "" {
		return deps.vendor, nil
	}
	if deps.askVendor == nil {
		return "", nil
	}
	return deps.askVendor(deps.input, deps.out)
}

// PackageReviewRunner presents the package plan for the single two-phase
// authorization and returns whether the user accepted.
type PackageReviewRunner func(
	ctx context.Context,
	p plan.InstallationPlan,
	details ui.TwoPhaseReviewDetails,
	input io.Reader,
	output io.Writer,
	run ui.ProgramRunner,
) (bool, error)

// ConfigurationDisplay renders the post-acquisition configuration plan without
// requiring input.
type ConfigurationDisplay func(output io.Writer, p plan.InstallationPlan) error

// phaseShell is the install-report phase of the mandatory Selene shell
// component. The shell tree is no longer part of the configs payload, so this
// phase lives outside the plan-driven phases in the report package.
const phaseShell report.InstallPhase = "shell"

// SeleneComponent installs the Selene shell as a mandatory component: a
// machine without a shell is not a finished install. It runs after the
// configuration phase so the tree it may replace is no longer managed by this
// edition.
type SeleneComponent interface {
	Install(ctx context.Context) (installer.SeleneOutcome, error)
}

// runSeleneStep runs the mandatory shell component and maps any failure to
// the failed outcome carrying their diagnostic verbatim. A nil component is
// treated as not wired (test harnesses leave it out); production wiring
// always supplies one.
func runSeleneStep(ctx context.Context, deps installDependencies) (installer.SeleneOutcome, error) {
	if deps.selene == nil {
		return installer.SeleneOutcome{}, nil
	}
	outcome, err := deps.selene.Install(ctx)
	if err != nil {
		return installer.SeleneOutcome{
			State: installer.SeleneFailed,
			Note:  err.Error(),
		}, err
	}
	return outcome, nil
}

// TwoPhaseReportPrinter renders the aggregate two-phase report.
type TwoPhaseReportPrinter func(io.Writer, *report.TwoPhaseExecutionReport)

// installDependencies is the injectable boundary for the install command.
// Production wiring is supplied by the default factories; tests replace the
// implementations to prove ordering and failure boundaries.
type installDependencies struct {
	out     io.Writer
	errOut  io.Writer
	input   io.Reader
	locator RepositoryLocator
	runMenu MenuRunner
	// vendor carries the --vendor flag answer; askVendor is the interactive
	// prompt used when the flag is absent. Both feed plan.Options.GPUVendor,
	// the single source of truth for the vendor group.
	vendor            plan.GPUVendor
	askVendor         VendorAsker
	reviewPackagePlan PackageReviewRunner
	displayConfigPlan ConfigurationDisplay
	packageExecutor   PhaseExecutor
	acquirer          RepositoryAcquirer
	configExecutor    PhaseExecutor
	legacyExecutor    PhaseExecutor
	packagePlanner    func() *plan.Planner
	configPlanner     func() *plan.Planner
	programRunner     ui.ProgramRunner
	runner            external.CommandRunner
	printReport       TwoPhaseReportPrinter
	selene            SeleneComponent
}

// newMenuProgram constructs the menu's Bubble Tea program. It is a variable
// so tests can capture the options the menu flow passes through the seam.
// The menu flow passes tea.WithAltScreen: interactive picking runs in the
// alternate screen and leaves no residue in the scrollback (D6(a)), while the
// review, progress and report that follow render inline in the normal screen.
var newMenuProgram ui.ProgramFactory = func(model tea.Model, input io.Reader, output io.Writer, opts ...tea.ProgramOption) (ui.TeaProgram, error) {
	all := append([]tea.ProgramOption{tea.WithInput(input), tea.WithOutput(output)}, opts...)
	return tea.NewProgram(model, all...), nil
}

// defaultInstallDependencies wires the production command behavior.
func defaultInstallDependencies(cmd *cobra.Command) installDependencies {
	out := cmd.OutOrStdout()
	errOut := cmd.ErrOrStderr()
	input := cmd.InOrStdin()
	// The installer's own progress lines go to the same stream as the rest of
	// the command output instead of the process stdout, so they stay capturable.
	installer.SetOutput(out)
	return installDependencies{
		out:     out,
		errOut:  errOut,
		input:   input,
		locator: repositoryLocator{},
		runMenu: func(input io.Reader, output io.Writer, errOutput io.Writer) (*MenuResult, error) {
			categories := menu.DefaultCategories()
			m := menu.New(categories)
			p, err := newMenuProgram(m, input, errOutput, tea.WithAltScreen())
			if err != nil {
				return nil, fmt.Errorf("menu: %w", err)
			}
			final, err := p.Run()
			if err != nil {
				return nil, fmt.Errorf("menu: %w", err)
			}
			menuModel, ok := final.(menu.Model)
			if !ok {
				return nil, fmt.Errorf("menu: unexpected model type %T", final)
			}
			result := menuModel.Result()
			if result == nil {
				return &MenuResult{Categories: categories}, nil
			}
			return &MenuResult{
				Categories: result.Categories,
				Groups:     result.Groups,
				Excluded:   menu.ExcludedPackages(result.Categories),
			}, nil
		},
		askVendor:         askGPUVendor,
		reviewPackagePlan: ui.ReviewPackagePlanWithContext,
		displayConfigPlan: ui.DisplayConfigurationPlan,
		packageExecutor:   installer.NewExternalOnlyExecutor(external.NewRunner(nil).WithStdio(input, out, errOut)).WithProgress(out),
		acquirer:          NewRepositoryAcquirer(),
		configExecutor:    nil,
		packagePlanner:    newInstallPackagePlanner,
		configPlanner:     newInstallPlanner,
		programRunner:     nil,
		runner:            external.NewRunner(nil).WithStdio(input, out, errOut),
		printReport:       printTwoPhaseExecutionReport,
		selene:            installer.NewSeleneInstaller(external.NewRunner(nil)),
	}
}

// runInstallWithDeps selects the install route and coordinates both the
// existing-clone and missing-clone paths.
func runInstallWithDeps(cmd *cobra.Command, deps installDependencies) error {
	workingDir, err := os.Getwd()
	if err != nil {
		return fmt.Errorf("resolve working directory: %w", err)
	}
	state, err := deps.locator.Locate(workingDir)
	if err != nil {
		return fmt.Errorf("locate repository: %w", err)
	}
	vendor, err := resolveGPUVendor(deps)
	if err != nil {
		return fmt.Errorf("resolver vendor de GPU: %w", err)
	}
	if state.Found {
		return runExistingCloneInstall(cmd, deps, state.Root, vendor)
	}
	return runMissingCloneInstall(cmd, deps, vendor)
}

// runExistingCloneInstall preserves the current single-plan flow.
func runExistingCloneInstall(cmd *cobra.Command, deps installDependencies, repoRoot string, vendor plan.GPUVendor) error {
	selected, err := deps.runMenu(deps.input, deps.out, deps.errOut)
	if err != nil {
		return err
	}
	if len(selected.Groups) == 0 {
		fmt.Fprintln(deps.out, "Nothing selected. Exiting.")
		return nil
	}
	printDeferredHyprlandPluginsNotice(deps.out, selected.Groups)

	homeDir, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("resolve home directory: %w", err)
	}

	options := plan.Options{
		Mode:            "user",
		Groups:          selected.Groups,
		ExcludePackages: selected.Excluded,
		GPUVendor:       vendor,
	}
	installationPlan, err := newInstallPlanner().Build(repoRoot, homeDir, options)
	if err != nil {
		return err
	}

	if deps.legacyExecutor == nil {
		tx := transaction.New(installationPlan)
		deps.legacyExecutor = installer.NewExecutor(tx, deps.runner).WithProgress(deps.out)
	}
	rpt, aborted, err := ui.RunWithContext(cmd.Context(), installationPlan, deps.legacyExecutor, deps.input, deps.out, deps.programRunner)
	if aborted {
		fmt.Fprintln(deps.out, "Installation cancelled.")
		return nil
	}
	if rpt != nil {
		printExecutionReport(deps.out, rpt)
	}
	if err != nil {
		return err
	}
	// The shell component is mandatory and runs only after the configuration
	// phase: the tree it may replace is no longer managed at this point.
	seleneOutcome, seleneErr := runSeleneStep(cmd.Context(), deps)
	printSeleneOutcome(deps.out, seleneOutcome)
	return seleneErr
}

// runMissingCloneInstall coordinates the two-phase route. Menu choices are made
// read-only; package execution and repository acquisition happen only after the
// single authorization; configuration is built from the acquired repository and
// displayed before the managed transaction runs.
func runMissingCloneInstall(cmd *cobra.Command, deps installDependencies, vendor plan.GPUVendor) error {
	selected, err := deps.runMenu(deps.input, deps.out, deps.errOut)
	if err != nil {
		return err
	}
	if len(selected.Groups) == 0 {
		fmt.Fprintln(deps.out, "Nothing selected. Exiting.")
		return nil
	}
	printDeferredHyprlandPluginsNotice(deps.out, selected.Groups)

	request, err := BuildRepositoryRequest()
	if err != nil {
		return err
	}
	if err := PreflightRepositoryDestination(request.Destination); err != nil {
		return err
	}

	homeDir, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("resolve home directory: %w", err)
	}

	options := plan.Options{
		Mode:            "user",
		Groups:          selected.Groups,
		ExcludePackages: selected.Excluded,
		GPUVendor:       vendor,
	}
	planner := deps.packagePlanner()
	run := planner.StartRun(options)

	pkgPlan, err := planner.BuildPackage(run, homeDir)
	if err != nil {
		return err
	}

	accepted, err := deps.reviewPackagePlan(
		cmd.Context(),
		pkgPlan,
		ui.TwoPhaseReviewDetails{
			RepositoryDestination: request.Destination,
			RepositoryRef:         request.Ref,
		},
		deps.input,
		deps.out,
		deps.programRunner,
	)
	if err != nil {
		return err
	}
	if !accepted {
		fmt.Fprintln(deps.out, "Installation cancelled.")
		return nil
	}

	aggregate := &report.TwoPhaseExecutionReport{
		RunID: run.RunID,
	}

	pkgReport, err := deps.packageExecutor.Execute(cmd.Context(), pkgPlan)
	if pkgReport != nil {
		aggregate.Package = report.PhaseExecution{
			State:           report.PhaseCompleted,
			PlanFingerprint: pkgPlan.Fingerprint,
			Report:          pkgReport,
		}
		if err != nil {
			aggregate.Package.State = report.PhaseFailed
		}
	} else if err != nil {
		aggregate.Package = report.PhaseExecution{
			State:           report.PhaseFailed,
			PlanFingerprint: pkgPlan.Fingerprint,
		}
	}
	if err != nil {
		aggregate.Outcome = report.OutcomeIncomplete
		aggregate.PrimaryFailedPhase = report.PhasePackage
		aggregate.Repository.State = report.PhaseNotStarted
		aggregate.Configuration.TransactionState = report.TransactionNotStarted
		deps.printReport(deps.out, aggregate)
		return err
	}

	acq, err := deps.acquirer.Acquire(cmd.Context(), request, deps.out)
	if err != nil {
		aggregate.Repository = report.RepositoryExecution{
			State:       report.PhaseFailed,
			Destination: request.Destination,
			Ref:         request.Ref,
			Cause:       err,
		}
		aggregate.Outcome = report.OutcomeIncomplete
		aggregate.PrimaryFailedPhase = report.PhaseRepository
		aggregate.Configuration.TransactionState = report.TransactionNotStarted
		deps.printReport(deps.out, aggregate)
		return err
	}
	aggregate.Repository = report.RepositoryExecution{
		State:       report.PhaseCompleted,
		Destination: acq.Destination,
		Ref:         acq.Ref,
	}

	cfgPlanner := deps.configPlanner()
	cfgPlan, err := cfgPlanner.BuildConfiguration(run, acq.Root, homeDir)
	if err != nil {
		aggregate.Configuration = report.ConfigurationExecution{
			PhaseExecution:   report.PhaseExecution{State: report.PhaseFailed, PlanFingerprint: ""},
			TransactionState: report.TransactionNotStarted,
		}
		aggregate.Outcome = report.OutcomeIncomplete
		aggregate.PrimaryFailedPhase = report.PhaseConfiguration
		deps.printReport(deps.out, aggregate)
		return err
	}

	if err := deps.displayConfigPlan(deps.out, cfgPlan); err != nil {
		return err
	}
	if err := cmd.Context().Err(); err != nil {
		aggregate.Configuration = report.ConfigurationExecution{
			PhaseExecution:   report.PhaseExecution{State: report.PhaseCancelled, PlanFingerprint: cfgPlan.Fingerprint},
			TransactionState: report.TransactionNotStarted,
		}
		aggregate.Outcome = report.OutcomeCancelled
		deps.printReport(deps.out, aggregate)
		return err
	}

	var cfgReport *report.ExecutionReport
	if len(cfgPlan.ManagedTargets()) == 0 {
		executor := installer.NewExternalOnlyExecutor(deps.runner).WithProgress(deps.out)
		cfgReport, err = executor.Execute(cmd.Context(), cfgPlan)
		aggregate.Configuration = report.ConfigurationExecution{
			PhaseExecution:   report.PhaseExecution{State: report.PhaseCompleted, PlanFingerprint: cfgPlan.Fingerprint, Report: cfgReport},
			TransactionState: report.TransactionNotRequired,
		}
		if err != nil {
			aggregate.Configuration.State = report.PhaseFailed
			aggregate.Outcome = report.OutcomeIncomplete
			aggregate.PrimaryFailedPhase = report.PhaseConfiguration
		}
	} else {
		if deps.configExecutor == nil {
			tx := transaction.New(cfgPlan)
			deps.configExecutor = installer.NewExecutor(tx, external.NewRunner(nil).WithStdio(deps.input, deps.out, deps.errOut)).WithProgress(deps.out)
		}
		cfgReport, err = deps.configExecutor.Execute(cmd.Context(), cfgPlan)
		aggregate.Configuration = report.ConfigurationExecution{
			PhaseExecution:   report.PhaseExecution{State: report.PhaseCompleted, PlanFingerprint: cfgPlan.Fingerprint, Report: cfgReport},
			TransactionState: report.TransactionCompleted,
		}
		if cfgReport != nil && cfgReport.InventoryPath != "" {
			aggregate.Configuration.InventoryPath = cfgReport.InventoryPath
		}
		if err != nil {
			aggregate.Configuration.State = report.PhaseFailed
			aggregate.Outcome = report.OutcomeIncomplete
			aggregate.PrimaryFailedPhase = report.PhaseConfiguration
		}
	}

	// The shell component is mandatory and runs only when the configuration
	// phase completed: the tree it may replace is no longer managed at this
	// point. A failure fails the install; a skipped step is reported with the
	// reason.
	var seleneOutcome installer.SeleneOutcome
	if err == nil && cfgReport != nil {
		seleneOutcome, err = runSeleneStep(cmd.Context(), deps)
		if err != nil {
			aggregate.Outcome = report.OutcomeIncomplete
			aggregate.PrimaryFailedPhase = phaseShell
		}
	} else {
		seleneOutcome = installer.SeleneOutcome{
			State: installer.SeleneSkipped,
			Note:  "the configuration phase did not complete; the shell step did not run",
		}
	}

	if aggregate.Outcome == "" {
		aggregate.Outcome = report.OutcomeCompleted
	}
	deps.printReport(deps.out, aggregate)
	printSeleneOutcome(deps.out, seleneOutcome)
	return err
}

// runInstall is the Cobra entry point. It delegates to runInstallWithDeps with
// production dependencies, pre-validating the --vendor flag answer.
func runInstall(cmd *cobra.Command, _ []string) error {
	deps := defaultInstallDependencies(cmd)
	if raw, _ := cmd.Flags().GetString("vendor"); raw != "" {
		vendor, ok := plan.ParseGPUVendor(raw)
		if !ok {
			return fmt.Errorf("invalid --vendor %q: valid values are amd, nvidia, intel, none", raw)
		}
		deps.vendor = vendor
	}
	return runInstallWithDeps(cmd, deps)
}

// newInstallPackagePlanner returns a planner for the repository-independent
// package phase. It deliberately does not invoke DetectPowerProfiles so no
// system command runs before the user accepts the plan.
func newInstallPackagePlanner() *plan.Planner {
	return plan.New(
		plan.WithCatalog(installer.NewActionCatalogWithParu(installer.DetectParu())),
	)
}
