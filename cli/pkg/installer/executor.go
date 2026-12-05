package installer

import (
	"context"
	"errors"
	"io"

	"github.com/MrUse77/dots-cli/pkg/installer/external"
	"github.com/MrUse77/dots-cli/pkg/installer/plan"
	"github.com/MrUse77/dots-cli/pkg/installer/report"
)

// ManagedExecutor is the recoverable managed-filesystem execution seam.
type ManagedExecutor interface {
	Execute() (*report.ExecutionReport, error)
}

// Executor commits managed targets before running any reviewed external action.
// External failures are reported without rolling back the managed transaction.
type Executor struct {
	managed  ManagedExecutor
	runner   external.CommandRunner
	progress io.Writer
}

// NewExecutor constructs an executor with injectable managed and external seams.
func NewExecutor(managed ManagedExecutor, runner external.CommandRunner) *Executor {
	return &Executor{managed: managed, runner: runner}
}

// WithProgress configures the writer that receives one line per phase start
// and end during Execute. With no writer configured nothing is printed.
func (e *Executor) WithProgress(w io.Writer) *Executor {
	e.progress = w
	return e
}

// Execute runs the managed transaction first, then external actions in the
// reviewed order stored in the plan. It stops at the first external failure.
func (e *Executor) Execute(ctx context.Context, p plan.InstallationPlan) (*report.ExecutionReport, error) {
	progress := newProgressReporter(e.progress)
	progress.managedStart()
	rpt, err := e.managed.Execute()
	if rpt == nil {
		rpt = &report.ExecutionReport{Fingerprint: p.Fingerprint}
	}
	if err != nil {
		if rpt.PrimaryCause == nil {
			rpt.PrimaryCause = err
		}
		progress.managedFail(err.Error())
		return rpt, err
	}
	progress.managedEnd()

	rpt = executeExternalActions(ctx, e.runner, p, rpt, progress)
	if rpt.PrimaryCause != nil {
		return rpt, rpt.PrimaryCause
	}
	return rpt, nil
}

// ExternalOnlyExecutor executes reviewed external actions without a managed
// transaction. It never constructs or calls a managed executor.
type ExternalOnlyExecutor struct {
	runner   external.CommandRunner
	progress io.Writer
}

// NewExternalOnlyExecutor constructs an executor that runs only external actions.
func NewExternalOnlyExecutor(runner external.CommandRunner) *ExternalOnlyExecutor {
	return &ExternalOnlyExecutor{runner: runner}
}

// WithProgress configures the writer that receives one line per external
// action start and end during Execute. With no writer configured nothing is
// printed.
func (e *ExternalOnlyExecutor) WithProgress(w io.Writer) *ExternalOnlyExecutor {
	e.progress = w
	return e
}

// Execute validates the plan has no managed targets and runs its external
// actions in the reviewed order. It stops at the first external failure.
func (e *ExternalOnlyExecutor) Execute(ctx context.Context, p plan.InstallationPlan) (*report.ExecutionReport, error) {
	if len(p.ManagedTargets()) != 0 {
		return nil, errors.New("external-only executor cannot execute managed targets")
	}
	rpt := &report.ExecutionReport{Fingerprint: p.Fingerprint}
	rpt = executeExternalActions(ctx, e.runner, p, rpt, newProgressReporter(e.progress))
	if rpt.PrimaryCause != nil {
		return rpt, rpt.PrimaryCause
	}
	return rpt, nil
}

// executeExternalActions runs the plan's external actions and records outcomes.
// It mutates the supplied report and returns it for convenience. Progress
// lines go to the supplied reporter, which may be silent.
func executeExternalActions(ctx context.Context, runner external.CommandRunner, p plan.InstallationPlan, rpt *report.ExecutionReport, progress progressReporter) *report.ExecutionReport {
	actions := p.ExternalActions()
	total := len(actions)
	for i, action := range actions {
		num := i + 1
		progress.externalStart(num, total, action.Description)
		if err := runner.Run(ctx, action); err != nil {
			progress.externalFail(num, total, action.Description, err.Error())
			rpt.ExternalActions = append(rpt.ExternalActions,
				report.ActionOutcome{Description: action.Description, Status: report.ActionFailed, Error: err})
			for _, skipped := range actions[i+1:] {
				rpt.ExternalActions = append(rpt.ExternalActions,
					report.ActionOutcome{Description: skipped.Description, Status: report.ActionSkipped})
			}
			rpt.PrimaryCause = err
			return rpt
		}
		progress.externalEnd(num, total, action.Description)
		rpt.ExternalActions = append(rpt.ExternalActions,
			report.ActionOutcome{Description: action.Description, Status: report.ActionCompleted})
	}
	return rpt
}
