package ui

import (
	"context"
	"errors"
	"fmt"
	"io"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/MrUse77/dots-cli/pkg/installer/plan"
	"github.com/MrUse77/dots-cli/pkg/installer/report"
)

// ProgramRunner is injectable so command composition tests never require a terminal.
type ProgramRunner func(tea.Model, io.Reader, io.Writer) (tea.Model, error)

// TeaProgram is the subset of *tea.Program the injectable program factories
// need: run the program to completion and return the final model. Tests
// substitute implementations so the alt-screen boundary never requires a
// terminal.
type TeaProgram interface {
	Run() (tea.Model, error)
}

// ProgramFactory builds a Bubble Tea program from a model, the stdio wiring
// and any additional options the caller chose. It is the option-observing
// seam behind the alt-screen boundary: the caller decides which options the
// program is constructed with, and tests replace the factory to capture them
// without a terminal.
type ProgramFactory func(model tea.Model, input io.Reader, output io.Writer, opts ...tea.ProgramOption) (TeaProgram, error)

// NewReviewProgram constructs the review program. It is a variable so tests
// can capture the options the review flow passes through the seam. The review
// renders inline in the normal screen (D6(a)): the review flow passes no
// options, and this factory adds only stdio wiring — never tea.WithAltScreen.
var NewReviewProgram ProgramFactory = func(model tea.Model, input io.Reader, output io.Writer, opts ...tea.ProgramOption) (TeaProgram, error) {
	all := append([]tea.ProgramOption{tea.WithInput(input), tea.WithOutput(output)}, opts...)
	return tea.NewProgram(model, all...), nil
}

var ErrUnexpectedModel = errors.New("installer UI returned an unexpected model")

// Run presents a reviewed plan and executes it only after explicit confirmation.
// The returned aborted flag distinguishes a deliberate decline from a failure.
func Run(ctx context.Context, p plan.InstallationPlan, executor Executor, input io.Reader, output io.Writer, run ProgramRunner) (*report.ExecutionReport, bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	model := NewReviewModelWithContext(ctx, p, executor)
	if run == nil {
		run = func(model tea.Model, input io.Reader, output io.Writer) (tea.Model, error) {
			p, err := NewReviewProgram(model, input, output)
			if err != nil {
				return nil, err
			}
			return p.Run()
		}
	}
	finished, err := run(model, input, output)
	if err != nil {
		return nil, false, err
	}
	result, ok := finished.(*Model)
	if !ok || result == nil {
		return nil, false, fmt.Errorf("%w: %T", ErrUnexpectedModel, finished)
	}
	if result.Aborted() {
		return nil, true, nil
	}
	if result.State == StateExecuting {
		if output != nil {
			fmt.Fprintln(output, "Execution started.")
		}
		rpt, err := executor.Execute(ctx, p)
		return rpt, false, err
	}
	if result.Error() != nil {
		return result.Result, false, result.Error()
	}
	return result.Result, false, nil
}

// RunWithContext preserves cancellation for callers; the executor receives the
// supplied context after Bubble Tea terminates.
func RunWithContext(ctx context.Context, p plan.InstallationPlan, executor Executor, input io.Reader, output io.Writer, run ProgramRunner) (*report.ExecutionReport, bool, error) {
	return Run(ctx, p, executor, input, output, run)
}
