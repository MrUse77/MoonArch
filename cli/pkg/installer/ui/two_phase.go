package ui

import (
	"context"
	"fmt"
	"io"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/MrUse77/dots-cli/pkg/installer/plan"
)

// TwoPhaseReviewDetails carries the repository information disclosed during the
// single package-plan review. The URL is intentionally not rendered because
// it may contain credentials.
type TwoPhaseReviewDetails struct {
	RepositoryDestination string
	RepositoryRef         string
}

// PackageReviewModel is a Bubble Tea model that presents the package-phase plan
// for the single authorization required by the two-phase route. It has no
// executor; the caller runs the phase after the model returns accepted.
type PackageReviewModel struct {
	Plan           plan.InstallationPlan
	Details        TwoPhaseReviewDetails
	State          State
	ReviewRendered bool
	Width          int
	helpOpen       bool
}

// NewPackageReviewModel creates a package review model for the two-phase route.
func NewPackageReviewModel(p plan.InstallationPlan, details TwoPhaseReviewDetails) *PackageReviewModel {
	return NewPackageReviewModelWithContext(context.Background(), p, details)
}

// NewPackageReviewModelWithContext creates a package review model with a context.
func NewPackageReviewModelWithContext(_ context.Context, p plan.InstallationPlan, details TwoPhaseReviewDetails) *PackageReviewModel {
	return &PackageReviewModel{Plan: p, Details: details, State: StateReview}
}

func (m PackageReviewModel) Init() tea.Cmd {
	if m.State == StateReview {
		return acknowledgeReviewCmd()
	}
	return nil
}

func (m *PackageReviewModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case PlanReadyMsg:
		m.Plan = msg.Plan
		m.State = StateReview
		m.ReviewRendered = false
		return m, acknowledgeReviewCmd()
	case ReviewRenderedMsg:
		if m.State == StateReview {
			m.ReviewRendered = true
		}
		return m, nil
	case tea.KeyMsg:
		if m.State == StateReview {
			// ctrl+c declines from every state, help open or not (S8).
			if msg.String() == "ctrl+c" {
				m.State = StateAborted
				return m, tea.Quit
			}
			// ? toggles the help overlay (S9); other keys are held while it
			// is open so closing restores the view byte-identically.
			if msg.String() == "?" {
				m.helpOpen = !m.helpOpen
				return m, nil
			}
			if m.helpOpen {
				return m, nil
			}
			switch msg.String() {
			case "esc", "n", "N":
				m.State = StateAborted
				return m, tea.Quit
			case "enter", "y", "Y":
				if !m.ReviewRendered {
					return m, nil
				}
				m.State = StateExecuting
				return m, tea.Quit
			}
		}
	case tea.WindowSizeMsg:
		if msg.Width > 0 {
			m.Width = msg.Width
		}
		return m, nil
	}
	return m, nil
}

var packageReviewProse = []string{
	"The exact managed targets will be discovered after the repository is acquired.",
	"Accepting authorizes the package phase, repository acquisition, and configuration phase.",
	"Automatic rollback applies only to managed targets, not package effects or the clone.",
}

// View renders the package-phase authorization screen in the same visual
// system as the plan review: a one-line header with the fixed title
// "Package phase review" (S10: the lifecycle state is never interpolated —
// issue #201), repository details as label plus value lines, the disclosure
// prose, the external actions as aligned rows with the `!` marker, and the
// single status line at the bottom (S7).
func (m *PackageReviewModel) View() string {
	ensureReviewStyles()
	if m.helpOpen {
		return reviewHelpView(effectiveReviewWidth(m.Width))
	}
	w := effectiveReviewWidth(m.Width)
	var b strings.Builder
	b.WriteString(reviewHeader(w, reviewTitleStyle.Render(" Package phase review"), ""))
	b.WriteByte('\n')
	b.WriteString(reviewRule(w))
	b.WriteByte('\n')
	writeLabelValue(&b, w, reviewSectionStyle.Render(" Repository destination:"), m.Details.RepositoryDestination)
	writeLabelValue(&b, w, reviewSectionStyle.Render(" Repository ref:"), m.Details.RepositoryRef)
	b.WriteByte('\n')
	for _, sentence := range packageReviewProse {
		writeWrappedRow(&b, w, " ", sentence)
	}
	b.WriteByte('\n')
	actions := m.Plan.ExternalActions()
	b.WriteString(reviewSectionStyle.Render(fmt.Sprintf(" External actions (%d)", len(actions))))
	b.WriteByte('\n')
	actionItems := make([]reviewItem, 0, len(actions))
	for _, action := range actions {
		actionItems = append(actionItems, reviewItem{text: action.Description, cell: actionCell(action)})
	}
	for _, line := range reviewRows(w, actionItems) {
		b.WriteString(line)
		b.WriteByte('\n')
	}
	b.WriteString(reviewRule(w))
	b.WriteByte('\n')
	writeFingerprint(&b, w, m.Plan.Fingerprint)
	if m.State == StateReview {
		b.WriteString(reviewStatusStyle.Render(" " + truncate(reviewStatus, w-1)))
		b.WriteByte('\n')
	}
	if m.State == StateExecuting {
		b.WriteString("\nAccepted. Continuing with package execution.\n")
	}
	return b.String()
}

// Accepted reports whether the user accepted the package phase.
func (m PackageReviewModel) Accepted() bool { return m.State == StateExecuting }

// Aborted reports whether the user declined or cancelled the review.
func (m PackageReviewModel) Aborted() bool { return m.State == StateAborted }

// ReviewPackagePlanWithContext presents the package plan and repository details
// for the single consent required by the two-phase route. It returns accepted
// true when the user confirms, and it never invokes an executor.
func ReviewPackagePlanWithContext(
	ctx context.Context,
	p plan.InstallationPlan,
	details TwoPhaseReviewDetails,
	input io.Reader,
	output io.Writer,
	run ProgramRunner,
) (bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	model := NewPackageReviewModelWithContext(ctx, p, details)
	if run == nil {
		run = func(model tea.Model, input io.Reader, output io.Writer) (tea.Model, error) {
			return tea.NewProgram(model, tea.WithInput(input), tea.WithOutput(output)).Run()
		}
	}
	finished, err := run(model, input, output)
	if err != nil {
		return false, err
	}
	result, ok := finished.(*PackageReviewModel)
	if !ok || result == nil {
		return false, fmt.Errorf("%w: %T", ErrUnexpectedModel, finished)
	}
	if result.Aborted() {
		return false, nil
	}
	return result.Accepted(), nil
}

// DisplayConfigurationPlan renders the concrete configuration plan after the
// repository has been acquired. It is output-only: it takes no input, issues
// no confirmation prompt, and performs no execution.
func DisplayConfigurationPlan(output io.Writer, p plan.InstallationPlan) error {
	var b strings.Builder
	fmt.Fprintf(&b, "Configuration phase\n\n")
	writeFingerprint(&b, defaultReviewWidth, p.Fingerprint)
	fmt.Fprintf(&b, "Managed targets: %d\n", len(p.ManagedTargets()))
	for _, target := range p.ManagedTargets() {
		writeWrappedRow(&b, defaultReviewWidth, "  - ", fmt.Sprintf("%s [%s]", target.Destination, target.Kind))
	}
	fmt.Fprintf(&b, "External actions: %d\n", len(p.ExternalActions()))
	for _, action := range p.ExternalActions() {
		warning := ""
		if action.Irreversible {
			warning = " (irreversible)"
		}
		writeWrappedRow(&b, defaultReviewWidth, "  - ", fmt.Sprintf("%s [%s]%s", action.Description, action.Classification, warning))
	}
	fmt.Fprintln(&b)
	writeWrappedRow(&b, defaultReviewWidth, "", "Authorization was already granted; configuration execution will start now.")
	_, err := output.Write([]byte(b.String()))
	return err
}
