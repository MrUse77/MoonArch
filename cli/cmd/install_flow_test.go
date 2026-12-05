package cmd

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/MrUse77/dots-cli/pkg/installer/external"
	"github.com/MrUse77/dots-cli/pkg/installer/plan"
	"github.com/MrUse77/dots-cli/pkg/installer/report"
	"github.com/MrUse77/dots-cli/pkg/installer/transaction"
	"github.com/MrUse77/dots-cli/pkg/installer/ui"
	"github.com/MrUse77/dots-cli/pkg/installer/ui/menu"
	"github.com/spf13/cobra"
)

// eventLog records named orchestration events with their position so tests can
// assert ordering and absence of pre-acceptance mutations.
type eventLog struct {
	events []string
}

func (e *eventLog) record(name string) {
	e.events = append(e.events, name)
}

func (e *eventLog) index(name string) int {
	for i, event := range e.events {
		if event == name {
			return i
		}
	}
	return -1
}

func (e *eventLog) before(a, b string) bool {
	ai, bi := e.index(a), e.index(b)
	return ai >= 0 && bi >= 0 && ai < bi
}

func (e *eventLog) contains(name string) bool {
	return e.index(name) >= 0
}

type fakeExternalRunner struct {
	log *eventLog
}

func (f *fakeExternalRunner) Run(ctx context.Context, action plan.ExternalAction) error {
	f.log.record("external:" + action.Description)
	return nil
}

// stubTeaProgram is a ui.TeaProgram stub whose Run returns a prepared final
// model without touching a terminal.
type stubTeaProgram struct{ final tea.Model }

func (s stubTeaProgram) Run() (tea.Model, error) { return s.final, nil }

// recordingReviewExecutor records the plan handed to Execute and returns a
// non-nil report, so ui.Run's post-confirmation path completes without a
// terminal.
type recordingReviewExecutor struct {
	executed plan.InstallationPlan
}

func (e *recordingReviewExecutor) Execute(_ context.Context, p plan.InstallationPlan) (*report.ExecutionReport, error) {
	e.executed = p
	return &report.ExecutionReport{}, nil
}

// optionStartupOptions applies a program option to a zero tea.Program and
// returns the resulting startup option bits, read reflectively because
// bubbletea keeps them unexported.
func optionStartupOptions(opt tea.ProgramOption) int64 {
	var p tea.Program
	opt(&p)
	return reflect.ValueOf(&p).Elem().FieldByName("startupOptions").Int()
}

// hasAltScreenOption reports whether any captured program option has the same
// effect as tea.WithAltScreen. The comparison is effect-based: comparing
// function pointers is unreliable because the compiler may inline
// tea.WithAltScreen separately at each call site, yielding different code
// pointers for the same option.
func hasAltScreenOption(opts []tea.ProgramOption) bool {
	want := optionStartupOptions(tea.WithAltScreen())
	for _, opt := range opts {
		if optionStartupOptions(opt) == want {
			return true
		}
	}
	return false
}

// TestMenuProgramIsConstructedWithAltScreen proves the alt-screen boundary's
// menu half (S13, D6(a)): the categories/detail menu runs in the alternate
// screen, so interactive picking leaves no residue in the scrollback.
func TestMenuProgramIsConstructedWithAltScreen(t *testing.T) {
	var captured []tea.ProgramOption
	original := newMenuProgram
	newMenuProgram = func(model tea.Model, input io.Reader, output io.Writer, opts ...tea.ProgramOption) (ui.TeaProgram, error) {
		captured = opts
		return stubTeaProgram{final: model}, nil
	}
	defer func() { newMenuProgram = original }()

	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	deps := defaultInstallDependencies(cmd)
	result, err := deps.runMenu(strings.NewReader(""), &bytes.Buffer{}, &bytes.Buffer{})
	if err != nil {
		t.Fatalf("runMenu error = %v", err)
	}
	if result == nil {
		t.Fatal("runMenu result = nil")
	}
	if !hasAltScreenOption(captured) {
		t.Fatalf("menu program constructed with %d options, none is tea.WithAltScreen", len(captured))
	}
}

// TestReviewProgramIsConstructedWithoutAltScreen proves the alt-screen
// boundary's review half (S13, D6(a)): the review program renders inline in
// the normal screen so the authorization transcript stays in the scrollback.
// The seam observes the options the review flow passes to the program
// factory; the executor only runs after the program has returned.
func TestReviewProgramIsConstructedWithoutAltScreen(t *testing.T) {
	var captured []tea.ProgramOption
	original := ui.NewReviewProgram
	ui.NewReviewProgram = func(model tea.Model, _ io.Reader, _ io.Writer, opts ...tea.ProgramOption) (ui.TeaProgram, error) {
		captured = opts
		review, ok := model.(*ui.Model)
		if !ok {
			return stubTeaProgram{final: model}, nil
		}
		m2, _ := review.Update(ui.ReviewRenderedMsg{})
		m3, _ := m2.Update(tea.KeyMsg{Type: tea.KeyEnter})
		return stubTeaProgram{final: m3}, nil
	}
	defer func() { ui.NewReviewProgram = original }()

	reviewPlan, err := plan.NewInstallationPlanWithActions("run-1", nil, []plan.ExternalAction{{Description: "probe", Command: plan.CommandSpec{Name: "true"}}})
	if err != nil {
		t.Fatal(err)
	}
	executor := &recordingReviewExecutor{}
	var out bytes.Buffer
	rpt, aborted, err := ui.Run(context.Background(), reviewPlan, executor, strings.NewReader(""), &out, nil)
	if err != nil {
		t.Fatalf("ui.Run error = %v", err)
	}
	if aborted {
		t.Fatal("aborted = true, want false")
	}
	if rpt == nil {
		t.Fatal("report = nil, want the executor's report")
	}
	if got := len(executor.executed.ExternalActions()); got != 1 {
		t.Fatalf("executor received %d external actions, want the reviewed plan's 1", got)
	}
	if hasAltScreenOption(captured) {
		t.Fatal("review program constructed with tea.WithAltScreen, want inline (no alt-screen)")
	}
}

func confirmProgramRunner(model tea.Model, input io.Reader, output io.Writer) (tea.Model, error) {
	switch m := model.(type) {
	case *ui.Model:
		m2, _ := m.Update(ui.ReviewRenderedMsg{})
		m3, _ := m2.Update(tea.KeyMsg{Type: tea.KeyEnter})
		return m3, nil
	case *ui.PackageReviewModel:
		m2, _ := m.Update(ui.ReviewRenderedMsg{})
		m3, _ := m2.Update(tea.KeyMsg{Type: tea.KeyEnter})
		return m3, nil
	default:
		return model, nil
	}
}

func newFakeLocator(found bool, root string, err error) RepositoryLocator {
	return &fakeLocator{found: found, root: root, err: err}
}

type fakeLocator struct {
	found bool
	root  string
	err   error
}

func (f *fakeLocator) Locate(startDir string) (RepositoryState, error) {
	return RepositoryState{Found: f.found, Root: f.root}, f.err
}

func newFakeMenuRunner(log *eventLog, result *MenuResult, err error) MenuRunner {
	return func(input io.Reader, output io.Writer, errOutput io.Writer) (*MenuResult, error) {
		log.record("menu")
		return result, err
	}
}

func newFakePackageReviewRunner(log *eventLog, accept bool, err error) PackageReviewRunner {
	return func(ctx context.Context, p plan.InstallationPlan, details ui.TwoPhaseReviewDetails, input io.Reader, output io.Writer, run ui.ProgramRunner) (bool, error) {
		log.record("review")
		return accept, err
	}
}

func newFakeConfigurationDisplay(log *eventLog, err error) ConfigurationDisplay {
	return func(output io.Writer, p plan.InstallationPlan) error {
		log.record("display-config")
		return err
	}
}

func newFakePhaseExecutor(log *eventLog, name string, rpt *report.ExecutionReport, err error) PhaseExecutor {
	return &fakePhaseExecutor{log: log, name: name, report: rpt, err: err}
}

type fakePhaseExecutor struct {
	log    *eventLog
	name   string
	report *report.ExecutionReport
	err    error
}

func (f *fakePhaseExecutor) Execute(ctx context.Context, p plan.InstallationPlan) (*report.ExecutionReport, error) {
	f.log.record(f.name)
	return f.report, f.err
}

func newFakeAcquirer(log *eventLog, acq RepositoryAcquisition, err error) RepositoryAcquirer {
	return &fakeAcquirer{log: log, acq: acq, err: err}
}

type fakeAcquirer struct {
	log *eventLog
	acq RepositoryAcquisition
	err error
}

func (f *fakeAcquirer) Acquire(ctx context.Context, request RepositoryRequest, output io.Writer) (RepositoryAcquisition, error) {
	f.log.record("acquire")
	return f.acq, f.err
}

func newFakeReportPrinter(log *eventLog, captured **report.TwoPhaseExecutionReport) TwoPhaseReportPrinter {
	return func(w io.Writer, r *report.TwoPhaseExecutionReport) {
		log.record("print-report")
		if captured != nil {
			*captured = r
		}
	}
}

type fakePhaseCatalog struct {
	pkgActions []plan.ExternalAction
	cfgActions []plan.ExternalAction
	err        error
}

func (f *fakePhaseCatalog) ExternalActions(repoRoot, homeDir string, opts plan.Options) ([]plan.ExternalAction, error) {
	return nil, f.err
}

func (f *fakePhaseCatalog) PackageActions(homeDir string, opts plan.Options) ([]plan.ExternalAction, error) {
	return append([]plan.ExternalAction(nil), f.pkgActions...), f.err
}

func (f *fakePhaseCatalog) ConfigurationActions(repoRoot, homeDir string, opts plan.Options, managedTargets []plan.Target) ([]plan.ExternalAction, error) {
	return append([]plan.ExternalAction(nil), f.cfgActions...), f.err
}

func fakePlanner(pkgActions, cfgActions []plan.ExternalAction, cfgTargets []plan.Target) *plan.Planner {
	catalog := &fakePhaseCatalog{pkgActions: pkgActions, cfgActions: cfgActions}
	disc := &fakeTargetDiscoverer{targets: cfgTargets}
	return plan.New(
		plan.WithCatalog(catalog),
		plan.WithDiscoverer(disc),
	)
}

type fakeTargetDiscoverer struct {
	targets []plan.Target
}

func (f *fakeTargetDiscoverer) Discover(repoRoot, homeDir string, opts plan.Options) ([]plan.Target, error) {
	return append([]plan.Target(nil), f.targets...), nil
}

type fixedRunIDSource struct{}

func (fixedRunIDSource) Generate(_ interface{}) string { return "run-1" }

func TestRunInstallWithDeps_RoutesExistingCloneToLegacyFlow(t *testing.T) {
	log := &eventLog{}
	var captured *report.TwoPhaseExecutionReport
	repo := t.TempDir()
	if err := os.Mkdir(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "home", ".local", "bin", "moonarch"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "home", ".local", "share", "moonarch", "themes"), 0o755); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	deps := installDependencies{
		out:               &out,
		errOut:            &bytes.Buffer{},
		input:             &bytes.Buffer{},
		locator:           newFakeLocator(true, repo, nil),
		runMenu:           newFakeMenuRunner(log, &MenuResult{Groups: []string{plan.GroupCLI}}, nil),
		reviewPackagePlan: newFakePackageReviewRunner(log, true, nil),
		displayConfigPlan: newFakeConfigurationDisplay(log, nil),
		packageExecutor:   newFakePhaseExecutor(log, "package-exec", &report.ExecutionReport{}, nil),
		acquirer:          newFakeAcquirer(log, RepositoryAcquisition{}, nil),
		configExecutor:    newFakePhaseExecutor(log, "config-exec", &report.ExecutionReport{}, nil),
		legacyExecutor:    newFakePhaseExecutor(log, "legacy-exec", &report.ExecutionReport{}, nil),
		printReport:       newFakeReportPrinter(log, &captured),
		packagePlanner:    func() *plan.Planner { return fakePlanner(nil, nil, nil) },
		configPlanner:     func() *plan.Planner { return fakePlanner(nil, nil, nil) },
		runner:            &fakeExternalRunner{log: log},
		programRunner:     confirmProgramRunner,
	}

	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	if err := runInstallWithDeps(cmd, deps); err != nil {
		t.Fatalf("runInstallWithDeps error = %v", err)
	}
	if !log.contains("menu") {
		t.Fatal("legacy flow did not run menu")
	}
	if log.contains("review") {
		t.Fatal("legacy flow should not run two-phase package review")
	}
	if !log.contains("legacy-exec") {
		t.Fatal("legacy flow did not execute single-plan")
	}
	if captured != nil {
		t.Fatal("legacy flow should not print aggregate report")
	}
	// D4 (S16): the Installation Summary box is removed — the menu carries the
	// selection and the plan review lists the concrete targets right after, so
	// the flow prints nothing between menu confirm and authorization.
	for _, banned := range []string{"Installation Summary", "Targets to link/copy", "System actions:"} {
		if strings.Contains(out.String(), banned) {
			t.Errorf("legacy flow still prints the removed summary box fragment %q: %q", banned, out.String())
		}
	}
}

func TestRunInstallWithDeps_RoutesMissingCloneToTwoPhaseFlow(t *testing.T) {
	log := &eventLog{}
	var captured *report.TwoPhaseExecutionReport
	acqRoot := t.TempDir()

	home := t.TempDir()
	pkgPlan, err := plan.NewInstallationPlanWithActions("run-1", nil, []plan.ExternalAction{{Description: "base tools", Command: plan.CommandSpec{Name: "true"}}})
	if err != nil {
		t.Fatal(err)
	}
	cfgPlan, err := plan.NewInstallationPlanWithActions("run-1",
		[]plan.Target{{Source: filepath.Join(acqRoot, "home", ".zshrc"), Destination: filepath.Join(home, ".zshrc"), Kind: plan.CopyFile}},
		[]plan.ExternalAction{{Description: "zsh dir", Command: plan.CommandSpec{Name: "true"}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(acqRoot, "home"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(acqRoot, "home", ".zshrc"), []byte("zsh"), 0o644); err != nil {
		t.Fatal(err)
	}

	deps := installDependencies{
		out:               &bytes.Buffer{},
		errOut:            &bytes.Buffer{},
		input:             &bytes.Buffer{},
		locator:           newFakeLocator(false, "", nil),
		runMenu:           newFakeMenuRunner(log, &MenuResult{Groups: []string{plan.GroupCLI}}, nil),
		reviewPackagePlan: newFakePackageReviewRunner(log, true, nil),
		displayConfigPlan: newFakeConfigurationDisplay(log, nil),
		packageExecutor:   newFakePhaseExecutor(log, "package-exec", &report.ExecutionReport{}, nil),
		acquirer:          newFakeAcquirer(log, RepositoryAcquisition{Root: acqRoot, Destination: filepath.Join(home, ".cache", "dotfiles"), Ref: "main"}, nil),
		configExecutor:    newFakePhaseExecutor(log, "config-exec", &report.ExecutionReport{}, nil),
		legacyExecutor:    newFakePhaseExecutor(log, "legacy-exec", &report.ExecutionReport{}, nil),
		printReport:       newFakeReportPrinter(log, &captured),
		packagePlanner:    func() *plan.Planner { return newPlannerWithPlan(pkgPlan) },
		configPlanner:     func() *plan.Planner { return newPlannerWithPlan(cfgPlan) },
		runner:            &fakeExternalRunner{log: log},
		programRunner:     confirmProgramRunner,
	}

	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	if err := runInstallWithDeps(cmd, deps); err != nil {
		t.Fatalf("runInstallWithDeps error = %v", err)
	}
	if !log.contains("menu") || !log.contains("review") || !log.contains("package-exec") || !log.contains("acquire") || !log.contains("display-config") || !log.contains("config-exec") || !log.contains("print-report") {
		t.Fatalf("missing expected events: %v", log.events)
	}
	if captured == nil || captured.Outcome != report.OutcomeCompleted {
		t.Fatalf("unexpected aggregate report: %+v", captured)
	}
}

func TestRunInstallWithDeps_RouteIsReevaluatedPerInvocation(t *testing.T) {
	log := &eventLog{}
	repo := t.TempDir()
	if err := os.Mkdir(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "home", ".local", "bin", "moonarch"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "home", ".local", "share", "moonarch", "themes"), 0o755); err != nil {
		t.Fatal(err)
	}

	// First invocation finds repo.
	deps := installDependencies{
		out:               &bytes.Buffer{},
		errOut:            &bytes.Buffer{},
		input:             &bytes.Buffer{},
		locator:           newFakeLocator(true, repo, nil),
		runMenu:           newFakeMenuRunner(log, &MenuResult{Groups: []string{plan.GroupCLI}}, nil),
		reviewPackagePlan: newFakePackageReviewRunner(log, true, nil),
		displayConfigPlan: newFakeConfigurationDisplay(log, nil),
		packageExecutor:   newFakePhaseExecutor(log, "package-exec", &report.ExecutionReport{}, nil),
		acquirer:          newFakeAcquirer(log, RepositoryAcquisition{}, nil),
		configExecutor:    newFakePhaseExecutor(log, "config-exec", &report.ExecutionReport{}, nil),
		legacyExecutor:    newFakePhaseExecutor(log, "legacy-exec", &report.ExecutionReport{}, nil),
		printReport:       newFakeReportPrinter(log, nil),
		packagePlanner:    func() *plan.Planner { return fakePlanner(nil, nil, nil) },
		configPlanner:     func() *plan.Planner { return fakePlanner(nil, nil, nil) },
		runner:            &fakeExternalRunner{log: log},
		programRunner:     confirmProgramRunner,
	}
	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	if err := runInstallWithDeps(cmd, deps); err != nil {
		t.Fatalf("first invocation error = %v", err)
	}
	if log.contains("review") {
		t.Fatal("first invocation should not use two-phase review")
	}

	// Second invocation loses repo.
	log.events = nil
	deps.locator = newFakeLocator(false, "", nil)
	deps.acquirer = newFakeAcquirer(log, RepositoryAcquisition{Root: t.TempDir()}, nil)
	if err := runInstallWithDeps(cmd, deps); err != nil {
		t.Fatalf("second invocation error = %v", err)
	}
	if !log.contains("review") {
		t.Fatal("second invocation should use two-phase review")
	}
}

func TestRunInstallWithDeps_PackageFailureStopsBeforeAcquisition(t *testing.T) {
	log := &eventLog{}
	var captured *report.TwoPhaseExecutionReport
	deps := installDependencies{
		out:               &bytes.Buffer{},
		errOut:            &bytes.Buffer{},
		input:             &bytes.Buffer{},
		locator:           newFakeLocator(false, "", nil),
		runMenu:           newFakeMenuRunner(log, &MenuResult{Groups: []string{plan.GroupCLI}}, nil),
		reviewPackagePlan: newFakePackageReviewRunner(log, true, nil),
		displayConfigPlan: newFakeConfigurationDisplay(log, nil),
		packageExecutor:   newFakePhaseExecutor(log, "package-exec", &report.ExecutionReport{ExternalActions: []report.ActionOutcome{{Description: "base tools", Status: report.ActionFailed}}}, errors.New("package failed")),
		acquirer:          newFakeAcquirer(log, RepositoryAcquisition{}, nil),
		configExecutor:    newFakePhaseExecutor(log, "config-exec", &report.ExecutionReport{}, nil),
		legacyExecutor:    newFakePhaseExecutor(log, "legacy-exec", &report.ExecutionReport{}, nil),
		printReport:       newFakeReportPrinter(log, &captured),
		packagePlanner:    func() *plan.Planner { return fakePlanner([]plan.ExternalAction{{Description: "base tools"}}, nil, nil) },
		configPlanner:     func() *plan.Planner { return fakePlanner(nil, nil, nil) },
		runner:            &fakeExternalRunner{log: log},
		programRunner:     confirmProgramRunner,
	}
	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	if err := runInstallWithDeps(cmd, deps); err == nil {
		t.Fatal("expected package failure")
	}
	if log.contains("acquire") || log.contains("display-config") || log.contains("config-exec") {
		t.Fatalf("phases after package failure ran: %v", log.events)
	}
	if captured == nil || captured.PrimaryFailedPhase != report.PhasePackage {
		t.Fatalf("unexpected primary failed phase: %+v", captured)
	}
}

func TestRunInstallWithDeps_AcquisitionFailureStopsBeforeConfiguration(t *testing.T) {
	log := &eventLog{}
	var captured *report.TwoPhaseExecutionReport
	deps := installDependencies{
		out:               &bytes.Buffer{},
		errOut:            &bytes.Buffer{},
		input:             &bytes.Buffer{},
		locator:           newFakeLocator(false, "", nil),
		runMenu:           newFakeMenuRunner(log, &MenuResult{Groups: []string{plan.GroupCLI}}, nil),
		reviewPackagePlan: newFakePackageReviewRunner(log, true, nil),
		displayConfigPlan: newFakeConfigurationDisplay(log, nil),
		packageExecutor:   newFakePhaseExecutor(log, "package-exec", &report.ExecutionReport{}, nil),
		acquirer:          newFakeAcquirer(log, RepositoryAcquisition{}, errors.New("network unreachable")),
		configExecutor:    newFakePhaseExecutor(log, "config-exec", &report.ExecutionReport{}, nil),
		legacyExecutor:    newFakePhaseExecutor(log, "legacy-exec", &report.ExecutionReport{}, nil),
		printReport:       newFakeReportPrinter(log, &captured),
		packagePlanner:    func() *plan.Planner { return fakePlanner([]plan.ExternalAction{{Description: "base tools"}}, nil, nil) },
		configPlanner:     func() *plan.Planner { return fakePlanner(nil, nil, nil) },
		runner:            &fakeExternalRunner{log: log},
		programRunner:     confirmProgramRunner,
	}
	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	if err := runInstallWithDeps(cmd, deps); err == nil {
		t.Fatal("expected acquisition failure")
	}
	if log.contains("display-config") || log.contains("config-exec") {
		t.Fatalf("configuration phases ran after acquisition failure: %v", log.events)
	}
	if captured == nil || captured.PrimaryFailedPhase != report.PhaseRepository {
		t.Fatalf("unexpected primary failed phase: %+v", captured)
	}
	if captured.Configuration.TransactionState != report.TransactionNotStarted {
		t.Fatalf("transaction should not start: %+v", captured.Configuration)
	}
}

func TestRunInstallWithDeps_DeclineLeavesSystemUnchanged(t *testing.T) {
	log := &eventLog{}
	deps := installDependencies{
		out:               &bytes.Buffer{},
		errOut:            &bytes.Buffer{},
		input:             &bytes.Buffer{},
		locator:           newFakeLocator(false, "", nil),
		runMenu:           newFakeMenuRunner(log, &MenuResult{Groups: []string{plan.GroupCLI}}, nil),
		reviewPackagePlan: newFakePackageReviewRunner(log, false, nil),
		displayConfigPlan: newFakeConfigurationDisplay(log, nil),
		packageExecutor:   newFakePhaseExecutor(log, "package-exec", &report.ExecutionReport{}, nil),
		acquirer:          newFakeAcquirer(log, RepositoryAcquisition{}, nil),
		configExecutor:    newFakePhaseExecutor(log, "config-exec", &report.ExecutionReport{}, nil),
		legacyExecutor:    newFakePhaseExecutor(log, "legacy-exec", &report.ExecutionReport{}, nil),
		printReport:       newFakeReportPrinter(log, nil),
		packagePlanner:    func() *plan.Planner { return fakePlanner(nil, nil, nil) },
		configPlanner:     func() *plan.Planner { return fakePlanner(nil, nil, nil) },
		runner:            &fakeExternalRunner{log: log},
		programRunner:     confirmProgramRunner,
	}
	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	if err := runInstallWithDeps(cmd, deps); err != nil {
		t.Fatalf("runInstallWithDeps error = %v", err)
	}
	for _, forbidden := range []string{"package-exec", "acquire", "display-config", "config-exec"} {
		if log.contains(forbidden) {
			t.Fatalf("decline caused %s: %v", forbidden, log.events)
		}
	}
}

func TestRunInstallWithDeps_MenuAndReviewBeforeAnyMutation(t *testing.T) {
	log := &eventLog{}
	acqRoot := t.TempDir()
	home := t.TempDir()
	pkgPlan, err := plan.NewInstallationPlanWithActions("run-1", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	cfgPlan, err := plan.NewInstallationPlanWithActions("run-1",
		[]plan.Target{{Source: filepath.Join(acqRoot, "home", ".zshrc"), Destination: filepath.Join(home, ".zshrc"), Kind: plan.CopyFile}},
		nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(acqRoot, "home"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(acqRoot, "home", ".zshrc"), []byte("zsh"), 0o644); err != nil {
		t.Fatal(err)
	}
	deps := installDependencies{
		out:               &bytes.Buffer{},
		errOut:            &bytes.Buffer{},
		input:             &bytes.Buffer{},
		locator:           newFakeLocator(false, "", nil),
		runMenu:           newFakeMenuRunner(log, &MenuResult{Groups: []string{plan.GroupCLI}}, nil),
		reviewPackagePlan: newFakePackageReviewRunner(log, true, nil),
		displayConfigPlan: newFakeConfigurationDisplay(log, nil),
		packageExecutor:   newFakePhaseExecutor(log, "package-exec", &report.ExecutionReport{}, nil),
		acquirer:          newFakeAcquirer(log, RepositoryAcquisition{Root: acqRoot, Destination: filepath.Join(home, ".cache", "dotfiles")}, nil),
		configExecutor:    newFakePhaseExecutor(log, "config-exec", &report.ExecutionReport{}, nil),
		legacyExecutor:    newFakePhaseExecutor(log, "legacy-exec", &report.ExecutionReport{}, nil),
		printReport:       newFakeReportPrinter(log, nil),
		packagePlanner:    func() *plan.Planner { return newPlannerWithPlan(pkgPlan) },
		configPlanner:     func() *plan.Planner { return newPlannerWithPlan(cfgPlan) },
		runner:            &fakeExternalRunner{log: log},
		programRunner:     confirmProgramRunner,
	}
	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	if err := runInstallWithDeps(cmd, deps); err != nil {
		t.Fatalf("runInstallWithDeps error = %v", err)
	}
	if !log.before("menu", "review") {
		t.Fatalf("menu not before review: %v", log.events)
	}
	if !log.before("review", "package-exec") {
		t.Fatalf("review not before package execution: %v", log.events)
	}
	if !log.before("package-exec", "acquire") {
		t.Fatalf("package execution not before acquisition: %v", log.events)
	}
	if !log.before("acquire", "display-config") {
		t.Fatalf("acquisition not before configuration display: %v", log.events)
	}
	if !log.before("display-config", "config-exec") {
		t.Fatalf("configuration display not before config execution: %v", log.events)
	}
}

func TestRunInstallWithDeps_ConfigurationWithManagedTargetsRunsTransaction(t *testing.T) {
	log := &eventLog{}
	var captured *report.TwoPhaseExecutionReport
	acqRoot := t.TempDir()
	home := t.TempDir()
	// This test drives the production transaction path, whose backup root is
	// derived from the flow's homeDir (os.UserHomeDir). Isolate HOME so the
	// transaction never writes backups into the real user home.
	t.Setenv("HOME", home)

	pkgPlan, err := plan.NewInstallationPlanWithActions("run-1", nil, []plan.ExternalAction{{Description: "base tools", Command: plan.CommandSpec{Name: "true"}}})
	if err != nil {
		t.Fatal(err)
	}
	cfgPlan, err := plan.NewInstallationPlanWithActions("run-1", []plan.Target{{
		Source: filepath.Join(acqRoot, "home", ".zshrc"), Destination: filepath.Join(home, ".zshrc"), Kind: plan.CopyFile,
	}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(acqRoot, "home"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(acqRoot, "home", ".zshrc"), []byte("zsh"), 0o644); err != nil {
		t.Fatal(err)
	}

	out := &bytes.Buffer{}
	deps := installDependencies{
		out:               out,
		errOut:            &bytes.Buffer{},
		input:             &bytes.Buffer{},
		locator:           newFakeLocator(false, "", nil),
		runMenu:           newFakeMenuRunner(log, &MenuResult{Groups: []string{plan.GroupCLI}}, nil),
		reviewPackagePlan: newFakePackageReviewRunner(log, true, nil),
		displayConfigPlan: newFakeConfigurationDisplay(log, nil),
		packageExecutor:   newFakePhaseExecutor(log, "package-exec", &report.ExecutionReport{}, nil),
		acquirer:          newFakeAcquirer(log, RepositoryAcquisition{Root: acqRoot, Destination: "/dst", Ref: "main"}, nil),
		configExecutor:    nil, // force production transaction path
		printReport:       newFakeReportPrinter(log, &captured),
		packagePlanner:    func() *plan.Planner { return newPlannerWithPlan(pkgPlan) },
		configPlanner:     func() *plan.Planner { return newPlannerWithPlan(cfgPlan) },
		runner:            &fakeExternalRunner{log: log},
		programRunner:     confirmProgramRunner,
	}
	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	if err := runInstallWithDeps(cmd, deps); err != nil {
		t.Fatalf("runInstallWithDeps error = %v", err)
	}
	if captured == nil || captured.Configuration.TransactionState != report.TransactionCompleted {
		t.Fatalf("expected completed transaction: %+v", captured)
	}
	if captured.Configuration.InventoryPath == "" {
		t.Fatal("expected inventory path")
	}
	if !strings.HasPrefix(captured.Configuration.InventoryPath, home) {
		t.Fatalf("inventory path %q escaped the isolated test HOME %q", captured.Configuration.InventoryPath, home)
	}
	// S8 wiring: the production construction site injects the caller's output
	// writer, so the managed phase reports its boundaries on deps.out.
	want := "→ managed targets\n✓ managed targets\n"
	if !strings.Contains(out.String(), want) {
		t.Fatalf("output missing managed progress %q: %q", want, out.String())
	}
}

func TestRunInstallWithDeps_ConfigurationWithNoManagedTargetsUsesExternalOnlyExecutor(t *testing.T) {
	log := &eventLog{}
	var captured *report.TwoPhaseExecutionReport
	acqRoot := t.TempDir()

	deps := installDependencies{
		out:               &bytes.Buffer{},
		errOut:            &bytes.Buffer{},
		input:             &bytes.Buffer{},
		locator:           newFakeLocator(false, "", nil),
		runMenu:           newFakeMenuRunner(log, &MenuResult{Groups: []string{plan.GroupCLI}}, nil),
		reviewPackagePlan: newFakePackageReviewRunner(log, true, nil),
		displayConfigPlan: newFakeConfigurationDisplay(log, nil),
		packageExecutor:   newFakePhaseExecutor(log, "package-exec", &report.ExecutionReport{}, nil),
		acquirer:          newFakeAcquirer(log, RepositoryAcquisition{Root: acqRoot}, nil),
		configExecutor:    newFakePhaseExecutor(log, "config-exec", &report.ExecutionReport{}, nil),
		legacyExecutor:    newFakePhaseExecutor(log, "legacy-exec", &report.ExecutionReport{}, nil),
		printReport:       newFakeReportPrinter(log, &captured),
		packagePlanner:    func() *plan.Planner { return fakePlanner(nil, nil, nil) },
		configPlanner:     func() *plan.Planner { return fakePlanner(nil, []plan.ExternalAction{{Description: "zsh dir"}}, nil) },
		runner:            &fakeExternalRunner{log: log},
		programRunner:     confirmProgramRunner,
	}
	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	if err := runInstallWithDeps(cmd, deps); err != nil {
		t.Fatalf("runInstallWithDeps error = %v", err)
	}
	if captured == nil || captured.Configuration.TransactionState != report.TransactionNotRequired {
		t.Fatalf("expected not-required transaction: %+v", captured)
	}
}

func TestRunInstallWithDeps_PreflightNonRepositoryFailsWithoutMutation(t *testing.T) {
	log := &eventLog{}
	home := t.TempDir()
	conflict := filepath.Join(home, ".cache", "dotfiles")
	if err := os.MkdirAll(conflict, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(conflict, "not-git"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("DOTFILES_DIR", "")

	deps := installDependencies{
		out:               &bytes.Buffer{},
		errOut:            &bytes.Buffer{},
		input:             &bytes.Buffer{},
		locator:           newFakeLocator(false, "", nil),
		runMenu:           newFakeMenuRunner(log, &MenuResult{Groups: []string{plan.GroupCLI}}, nil),
		reviewPackagePlan: newFakePackageReviewRunner(log, true, nil),
		displayConfigPlan: newFakeConfigurationDisplay(log, nil),
		packageExecutor:   newFakePhaseExecutor(log, "package-exec", &report.ExecutionReport{}, nil),
		acquirer:          newFakeAcquirer(log, RepositoryAcquisition{}, nil),
		configExecutor:    newFakePhaseExecutor(log, "config-exec", &report.ExecutionReport{}, nil),
		legacyExecutor:    newFakePhaseExecutor(log, "legacy-exec", &report.ExecutionReport{}, nil),
		printReport:       newFakeReportPrinter(log, nil),
		packagePlanner:    func() *plan.Planner { return fakePlanner(nil, nil, nil) },
		configPlanner:     func() *plan.Planner { return fakePlanner(nil, nil, nil) },
		runner:            &fakeExternalRunner{log: log},
		programRunner:     confirmProgramRunner,
	}
	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	err := runInstallWithDeps(cmd, deps)
	if err == nil || !strings.Contains(err.Error(), "ya existe pero no es un clon") {
		t.Fatalf("expected preflight error, got %v", err)
	}
	if log.contains("package-exec") || log.contains("acquire") {
		t.Fatalf("mutation occurred during preflight failure: %v", log.events)
	}
}

func TestRunInstallWithDeps_ContextCancelledBeforeConfigurationProducesNoTransaction(t *testing.T) {
	log := &eventLog{}
	var captured *report.TwoPhaseExecutionReport
	acqRoot := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())

	deps := installDependencies{
		out:               &bytes.Buffer{},
		errOut:            &bytes.Buffer{},
		input:             &bytes.Buffer{},
		locator:           newFakeLocator(false, "", nil),
		runMenu:           newFakeMenuRunner(log, &MenuResult{Groups: []string{plan.GroupCLI}}, nil),
		reviewPackagePlan: newFakePackageReviewRunner(log, true, nil),
		displayConfigPlan: func(output io.Writer, p plan.InstallationPlan) error {
			log.record("display-config")
			cancel()
			return nil
		},
		packageExecutor: newFakePhaseExecutor(log, "package-exec", &report.ExecutionReport{}, nil),
		acquirer:        newFakeAcquirer(log, RepositoryAcquisition{Root: acqRoot}, nil),
		configExecutor:  newFakePhaseExecutor(log, "config-exec", &report.ExecutionReport{}, nil),
		legacyExecutor:  newFakePhaseExecutor(log, "legacy-exec", &report.ExecutionReport{}, nil),
		printReport:     newFakeReportPrinter(log, &captured),
		packagePlanner:  func() *plan.Planner { return fakePlanner(nil, nil, nil) },
		configPlanner:   func() *plan.Planner { return fakePlanner(nil, nil, nil) },
		runner:          &fakeExternalRunner{log: log},
		programRunner:   confirmProgramRunner,
	}
	cmd := &cobra.Command{}
	cmd.SetContext(ctx)
	if err := runInstallWithDeps(cmd, deps); err == nil {
		t.Fatal("expected cancellation error")
	}
	if log.contains("config-exec") {
		t.Fatalf("config execution ran after cancellation: %v", log.events)
	}
	if captured == nil || captured.Configuration.TransactionState != report.TransactionNotStarted {
		t.Fatalf("expected no transaction: %+v", captured)
	}
}

func TestRunInstallWithDeps_DefaultDependenciesAreProduction(t *testing.T) {
	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	deps := defaultInstallDependencies(cmd)
	if deps.locator == nil {
		t.Fatal("missing locator")
	}
	if deps.runMenu == nil {
		t.Fatal("missing menu runner")
	}
	if deps.reviewPackagePlan == nil {
		t.Fatal("missing review runner")
	}
	if deps.packageExecutor == nil {
		t.Fatal("missing package executor")
	}
	if deps.acquirer == nil {
		t.Fatal("missing acquirer")
	}
	if deps.packagePlanner == nil {
		t.Fatal("missing package planner")
	}
	if deps.configPlanner == nil {
		t.Fatal("missing config planner")
	}
}

func TestNewInstallPackagePlanner_DoesNotCallDetectPowerProfiles(t *testing.T) {
	binDir := t.TempDir()
	marker := filepath.Join(binDir, "systemctl-called")
	if err := os.WriteFile(filepath.Join(binDir, "systemctl"), []byte("#!/bin/sh\ntouch "+marker+"\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(binDir, "paru"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir)

	planner := newInstallPackagePlanner()
	actions, err := planner.Catalog.(plan.PhaseActionCatalog).PackageActions(t.TempDir(), plan.Options{})
	if err != nil {
		t.Fatalf("PackageActions error = %v", err)
	}
	for _, a := range actions {
		if strings.Contains(a.Description, "power profiles") {
			t.Errorf("package actions contain power-profile action: %v", a.Description)
		}
	}
	if _, statErr := os.Stat(marker); statErr == nil {
		t.Fatal("package planner called systemctl before acceptance")
	}
}

// newPlannerWithPlan returns a planner that produces a fixed plan. It is useful
// for end-to-end tests that need deterministic phase plans backed by real
// source files.
func newPlannerWithPlan(p plan.InstallationPlan) *plan.Planner {
	return plan.New(
		plan.WithCatalog(&fixedPlanCatalog{plan: p}),
		plan.WithDiscoverer(&fixedPlanDiscoverer{plan: p}),
		plan.WithStateReader(&fixedStateReader{}),
	)
}

type fixedPlanCatalog struct {
	plan plan.InstallationPlan
}

func (f *fixedPlanCatalog) ExternalActions(repoRoot, homeDir string, opts plan.Options) ([]plan.ExternalAction, error) {
	return f.plan.ExternalActions(), nil
}

func (f *fixedPlanCatalog) PackageActions(homeDir string, opts plan.Options) ([]plan.ExternalAction, error) {
	return f.plan.ExternalActions(), nil
}

func (f *fixedPlanCatalog) ConfigurationActions(repoRoot, homeDir string, opts plan.Options, managedTargets []plan.Target) ([]plan.ExternalAction, error) {
	return f.plan.ExternalActions(), nil
}

type fixedPlanDiscoverer struct {
	plan plan.InstallationPlan
}

func (f *fixedPlanDiscoverer) Discover(repoRoot, homeDir string, opts plan.Options) ([]plan.Target, error) {
	return f.plan.ManagedTargets(), nil
}

type fixedStateReader struct{}

func (fixedStateReader) Read(path string) (plan.PreState, error) {
	return plan.PreState{Type: plan.StateAbsent}, nil
}

// Ensure the transaction import is used by tests that exercise the real
// transaction path.
var _ = transaction.New(plan.InstallationPlan{})
var _ = external.NewRunner(nil)
var _ = menu.Category{}
var _ = tea.KeyMsg{}

func TestRepositoryLocator_PropagatesLookupErrors(t *testing.T) {
	// A start directory that is a regular file is not a repository, but the
	// lookup failure is a real error, not proof of absence: it must propagate
	// so the missing-clone (mutating) flow never runs on lookup errors.
	notADir := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(notADir, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	loc := repositoryLocator{}
	if _, err := loc.Locate(notADir); err == nil {
		t.Fatal("Locate() error = nil, want propagation of the lookup error")
	}
}

func TestRepositoryLocator_AbsenceIsNotAnError(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("DOTFILES_DIR", "")

	loc := repositoryLocator{}
	state, err := loc.Locate(t.TempDir())
	if err != nil {
		t.Fatalf("Locate() error = %v, want nil for absence", err)
	}
	if state.Found {
		t.Error("Found = true, want false when no repository exists anywhere")
	}
}

func TestPrintDeferredHyprlandPluginsNotice(t *testing.T) {
	var out bytes.Buffer
	printDeferredHyprlandPluginsNotice(&out, []string{plan.GroupPlugins})
	for _, want := range []string{"Hyprland", "moonarch-cli plugins", "Hyprland plugins were deferred.", "    Start Hyprland and run moonarch-cli plugins to install them."} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("deferred notice missing %q: %s", want, out.String())
		}
	}
	// S14: the notice is plain English text; the emoji and the old Spanish
	// wording render nowhere.
	for _, banned := range []string{"⚠", "Los plugins", "Iniciá", "diferidos"} {
		if strings.Contains(out.String(), banned) {
			t.Errorf("deferred notice still contains %q: %s", banned, out.String())
		}
	}

	out.Reset()
	printDeferredHyprlandPluginsNotice(&out, []string{plan.GroupCLI})
	if out.Len() != 0 {
		t.Fatalf("notice for non-plugin selection = %q, want empty", out.String())
	}
}

// S14: the vendor prompt renders in English and reports the invalid answer
// before re-prompting. The loop behaviour (invalid answer re-prompts, valid
// answer accepted) is exercised by TestAskGPUVendor_Answers; this test pins
// the rendered screen strings.
func TestAskGPUVendor_PromptStrings(t *testing.T) {
	out := &bytes.Buffer{}
	vendor, err := askGPUVendor(strings.NewReader("banana\nintel\n"), out)
	if err != nil {
		t.Fatalf("askGPUVendor error = %v", err)
	}
	if vendor != plan.GPUVendorIntel {
		t.Errorf("vendor = %q, want %q", vendor, plan.GPUVendorIntel)
	}
	for _, want := range []string{
		"Which GPU does this machine have?",
		"  1) AMD",
		"  2) NVIDIA",
		"  3) Intel",
		"  4) none",
		"Answer [1-4]: ",
		`Invalid answer: "banana"`,
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("vendor prompt missing %q: %s", want, out.String())
		}
	}
	// The prompt is asked twice: once before the invalid answer, once after
	// the re-prompt.
	if got := strings.Count(out.String(), "Which GPU does this machine have?"); got != 2 {
		t.Errorf("prompt asked %d times, want 2 (invalid answer re-prompts): %s", got, out.String())
	}
	for _, banned := range []string{"¿", "ninguna", "Respuesta"} {
		if strings.Contains(out.String(), banned) {
			t.Errorf("vendor prompt still contains %q: %s", banned, out.String())
		}
	}
}

// The prompt never invents an answer: a blank line followed by EOF is an
// error, not a silent default, and the error is reported in English.
func TestAskGPUVendor_BlankInputThenEOFIsError(t *testing.T) {
	out := &bytes.Buffer{}
	vendor, err := askGPUVendor(strings.NewReader("\n"), out)
	if err == nil {
		t.Fatalf("blank input returned vendor %q instead of an error", vendor)
	}
	if vendor != "" {
		t.Errorf("blank input returned vendor %q", vendor)
	}
	if !strings.Contains(err.Error(), "input ended without an answer") {
		t.Errorf("EOF error does not state the missing answer: %v", err)
	}
}
