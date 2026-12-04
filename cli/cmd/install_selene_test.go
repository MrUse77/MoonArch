package cmd

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MrUse77/dots-cli/pkg/installer"
	"github.com/MrUse77/dots-cli/pkg/installer/plan"
	"github.com/MrUse77/dots-cli/pkg/installer/report"
	"github.com/spf13/cobra"
)

// fakeSeleneComponent records the mandatory shell component step in the event
// log and answers with the configured outcome and error.
type fakeSeleneComponent struct {
	log     *eventLog
	outcome installer.SeleneOutcome
	err     error
}

func (f *fakeSeleneComponent) Install(ctx context.Context) (installer.SeleneOutcome, error) {
	f.log.record("selene")
	return f.outcome, f.err
}

// newSeleneFlowDeps builds the missing-clone two-phase harness with a fake
// shell component so tests can prove ordering and failure boundaries.
func newSeleneFlowDeps(t *testing.T, log *eventLog, selene SeleneComponent) installDependencies {
	t.Helper()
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
	return installDependencies{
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
		printReport:       newFakeReportPrinter(log, nil),
		packagePlanner:    func() *plan.Planner { return newPlannerWithPlan(pkgPlan) },
		configPlanner:     func() *plan.Planner { return newPlannerWithPlan(cfgPlan) },
		runner:            &fakeExternalRunner{log: log},
		programRunner:     confirmProgramRunner,
		selene:            selene,
	}
}

func TestRunInstallWithDeps_SeleneRunsAfterConfigurationPhase(t *testing.T) {
	log := &eventLog{}
	selene := &fakeSeleneComponent{log: log, outcome: installer.SeleneOutcome{
		State:         installer.SeleneInstalled,
		Destination:   "/dest",
		Version:       "v1.2.3",
		MarkerPresent: true,
		MarkerVersion: "v1.2.3",
	}}
	deps := newSeleneFlowDeps(t, log, selene)
	deps.out.(*bytes.Buffer).Reset()
	deps.errOut.(*bytes.Buffer).Reset()

	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	if err := runInstallWithDeps(cmd, deps); err != nil {
		t.Fatalf("runInstallWithDeps error = %v", err)
	}
	if !log.contains("selene") {
		t.Fatalf("the shell component step did not run: %v", log.events)
	}
	if !log.before("config-exec", "selene") {
		t.Fatalf("the shell component must run after the configuration phase: %v", log.events)
	}
	if !log.before("selene", "print-report") {
		t.Fatalf("the shell component must run before the aggregate report is rendered: %v", log.events)
	}
	if got := deps.out.(*bytes.Buffer).String(); !strings.Contains(got, "v1.2.3") {
		t.Fatalf("the installed shell version must be reported: %q", got)
	}
}

func TestRunInstallWithDeps_SeleneFailureFailsInstallWithTheirDiagnostic(t *testing.T) {
	log := &eventLog{}
	theirs := "Selene: quickshell no está instalado o es anterior a 0.3.2\n"
	selene := &fakeSeleneComponent{log: log, err: errors.New("install.sh de Selene falló con exit 1:\n" + theirs)}
	deps := newSeleneFlowDeps(t, log, selene)
	deps.out.(*bytes.Buffer).Reset()
	deps.errOut.(*bytes.Buffer).Reset()

	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	err := runInstallWithDeps(cmd, deps)
	if err == nil {
		t.Fatal("a machine without a shell is not a finished install: expected failure")
	}
	if !strings.Contains(err.Error(), theirs) {
		t.Fatalf("their diagnostic must pass through: %v", err)
	}
	if got := deps.out.(*bytes.Buffer).String(); !strings.Contains(got, "Shell component (Selene): failed") {
		t.Fatalf("the failed step must be reported: %q", got)
	}
}

func TestRunInstallWithDeps_SeleneFailureDoesNotUndoConfigurationOutcome(t *testing.T) {
	log := &eventLog{}
	selene := &fakeSeleneComponent{log: log, err: errors.New("boom")}
	deps := newSeleneFlowDeps(t, log, selene)

	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	if err := runInstallWithDeps(cmd, deps); err == nil {
		t.Fatal("expected the shell failure to fail the install")
	}
}

func TestRunInstallWithDeps_SeleneSkippedWhenConfigurationFailed(t *testing.T) {
	log := &eventLog{}
	selene := &fakeSeleneComponent{log: log}
	deps := newSeleneFlowDeps(t, log, selene)
	deps.configExecutor = newFakePhaseExecutor(log, "config-exec", &report.ExecutionReport{}, errors.New("stow conflict"))
	deps.out.(*bytes.Buffer).Reset()
	deps.errOut.(*bytes.Buffer).Reset()

	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	if err := runInstallWithDeps(cmd, deps); err == nil {
		t.Fatal("expected the configuration failure to fail the install")
	}
	if log.contains("selene") {
		t.Fatalf("the shell component must not run after a failed configuration phase: %v", log.events)
	}
	if got := deps.out.(*bytes.Buffer).String(); !strings.Contains(got, "Shell component (Selene): skipped") {
		t.Fatalf("the skipped step must be reported: %q", got)
	}
}

func TestRunInstallWithDeps_LegacyFlowRunsSeleneAfterPlan(t *testing.T) {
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
	selene := &fakeSeleneComponent{log: log, outcome: installer.SeleneOutcome{
		State:   installer.SeleneInstalled,
		Version: "v1.2.3",
	}}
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
		selene:            selene,
	}
	deps.out.(*bytes.Buffer).Reset()
	deps.errOut.(*bytes.Buffer).Reset()

	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	if err := runInstallWithDeps(cmd, deps); err != nil {
		t.Fatalf("runInstallWithDeps error = %v", err)
	}
	if !log.before("legacy-exec", "selene") {
		t.Fatalf("the shell component must run after the configuration phase: %v", log.events)
	}
	if got := deps.out.(*bytes.Buffer).String(); !strings.Contains(got, "v1.2.3") {
		t.Fatalf("the installed shell version must be reported: %q", got)
	}
}

func TestRunInstallWithDeps_SeleneMarkerObservationsAreReported(t *testing.T) {
	log := &eventLog{}
	warning := "el árbol instalado no declara el marcador de dueñez"
	selene := &fakeSeleneComponent{log: log, outcome: installer.SeleneOutcome{
		State:      installer.SeleneInstalled,
		Version:    "v1.2.3",
		MarkerNote: warning,
	}}
	deps := newSeleneFlowDeps(t, log, selene)
	deps.out.(*bytes.Buffer).Reset()
	deps.errOut.(*bytes.Buffer).Reset()

	cmd := &cobra.Command{}
	cmd.SetContext(context.Background())
	if err := runInstallWithDeps(cmd, deps); err != nil {
		t.Fatalf("a missing marker must not fail the install: %v", err)
	}
	if got := deps.out.(*bytes.Buffer).String(); !strings.Contains(got, warning) {
		t.Fatalf("the marker warning must be reported: %q", got)
	}
}
