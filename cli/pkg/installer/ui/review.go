package ui

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/MrUse77/dots-cli/pkg/installer/plan"
	"github.com/MrUse77/dots-cli/pkg/installer/report"
)

// State describes the review lifecycle.
type State string

const (
	StateInitializing State = "initializing"
	StateReview       State = "review"
	StateExecuting    State = "executing"
	StateDone         State = "done"
	StateAborted      State = "aborted"
	StateError        State = "error"
)

// Executor is the command boundary used after explicit confirmation.
type Executor interface {
	Execute(context.Context, plan.InstallationPlan) (*report.ExecutionReport, error)
}

type PlanReadyMsg struct{ Plan plan.InstallationPlan }
type PlanFailedMsg struct{ Err error }
type ReviewRenderedMsg struct{}
type ExecutionFinishedMsg struct {
	Report *report.ExecutionReport
	Err    error
}
type ProgressMsg struct{ Text string }

// Model is the review/progress/result Bubble Tea model. Confirmation is always
// all-or-nothing; there are intentionally no per-item controls.
type Model struct {
	Plan           plan.InstallationPlan
	Executor       Executor
	State          State
	ReviewRendered bool
	Result         *report.ExecutionReport
	Err            error
	Progress       []string
	Width          int
}

// defaultReviewWidth is the assumed terminal width when no WindowSizeMsg has
// been observed (tests and injected program runners drive the model this way).
const defaultReviewWidth = 80

// continuationIndent prefixes wrapped continuation lines.
const continuationIndent = "    "

// effectiveReviewWidth resolves the rendered width for the review screens.
func effectiveReviewWidth(width int) int {
	if width <= 0 {
		return defaultReviewWidth
	}
	return width
}

// writeFingerprint renders the label and its 64-hex value on separate lines so
// the pair fits the narrowest supported terminal.
func writeFingerprint(b *strings.Builder, fingerprint string) {
	b.WriteString("Plan fingerprint:\n")
	if fingerprint != "" {
		b.WriteString(continuationIndent)
		b.WriteString(fingerprint)
		b.WriteByte('\n')
	}
}

// writeWrappedRow renders one logical row, wrapping at word boundaries and
// hard-breaking tokens longer than the available width onto continuation lines
// indented four spaces. No characters are dropped: wrapping, never truncation.
func writeWrappedRow(b *strings.Builder, width int, prefix, text string) {
	for _, line := range wrapRow(width, prefix, text) {
		b.WriteString(line)
		b.WriteByte('\n')
	}
}

// wrapRow wraps a single-line row so no rendered line exceeds width. The first
// line starts with firstPrefix; every continuation line starts with
// continuationIndent. Words are kept intact when possible; a token longer than
// the usable width is hard-broken.
func wrapRow(width int, firstPrefix, text string) []string {
	width = effectiveReviewWidth(width)
	firstAvail := width - utf8.RuneCountInString(firstPrefix)
	if firstAvail < 1 {
		firstAvail = 1
	}
	contAvail := width - utf8.RuneCountInString(continuationIndent)
	if contAvail < 1 {
		contAvail = 1
	}
	// Hard-break limit: chunks no wider than every line variant, so any chunk
	// fits on the first line and on continuation lines alike.
	limit := firstAvail
	if contAvail < limit {
		limit = contAvail
	}
	var tokens []string
	for _, word := range strings.Fields(text) {
		r := []rune(word)
		for len(r) > 0 {
			n := len(r)
			if n > limit {
				n = limit
			}
			tokens = append(tokens, string(r[:n]))
			r = r[n:]
		}
	}
	var lines []string
	var cur []string
	curLen := 0
	prefix, avail := firstPrefix, firstAvail
	for _, tok := range tokens {
		need := utf8.RuneCountInString(tok)
		if len(cur) > 0 && curLen+1+need > avail {
			lines = append(lines, prefix+strings.Join(cur, " "))
			cur, curLen = nil, 0
			prefix, avail = continuationIndent, contAvail
		}
		if len(cur) > 0 {
			curLen++
		}
		cur = append(cur, tok)
		curLen += need
	}
	lines = append(lines, strings.TrimRight(prefix+strings.Join(cur, " "), " "))
	return lines
}

func NewReviewModel(p plan.InstallationPlan, executor Executor) *Model {
	return NewReviewModelWithContext(context.Background(), p, executor)
}

func NewReviewModelWithContext(_ context.Context, p plan.InstallationPlan, executor Executor) *Model {
	return &Model{Plan: p, Executor: executor, State: StateReview}
}

func (m Model) Init() tea.Cmd {
	if m.State == StateReview {
		return acknowledgeReviewCmd()
	}
	return nil
}

func acknowledgeReviewCmd() tea.Cmd {
	return func() tea.Msg { return ReviewRenderedMsg{} }
}

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case PlanReadyMsg:
		m.Plan = msg.Plan
		m.State = StateReview
		m.ReviewRendered = false
		return m, acknowledgeReviewCmd()
	case PlanFailedMsg:
		m.State, m.Err = StateError, msg.Err
		return m, nil
	case ReviewRenderedMsg:
		if m.State == StateReview {
			m.ReviewRendered = true
		}
		return m, nil
	case ProgressMsg:
		m.Progress = append(m.Progress, msg.Text)
		return m, nil
	case ExecutionFinishedMsg:
		m.Result, m.Err = msg.Report, msg.Err
		if msg.Err != nil {
			m.State = StateError
		} else {
			m.State = StateDone
		}
		return m, nil
	case tea.KeyMsg:
		switch m.State {
		case StateReview:
			switch msg.String() {
			case "ctrl+c", "esc", "n", "N":
				m.State = StateAborted
				return m, tea.Quit
			case "enter", "y", "Y":
				if !m.ReviewRendered || m.Executor == nil {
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

func (m *Model) View() string {
	width := effectiveReviewWidth(m.Width)
	var b strings.Builder
	fmt.Fprintf(&b, "Installation plan %s\n\n", m.State)
	writeFingerprint(&b, m.Plan.Fingerprint)
	fmt.Fprintf(&b, "Managed targets: %d\n", len(m.Plan.ManagedTargets()))
	for _, target := range m.Plan.ManagedTargets() {
		writeWrappedRow(&b, width, "  - ", fmt.Sprintf("%s [%s]", target.Destination, target.Kind))
	}
	fmt.Fprintf(&b, "External actions: %d\n", len(m.Plan.ExternalActions()))
	for _, action := range m.Plan.ExternalActions() {
		warning := ""
		if action.Irreversible {
			warning = " (irreversible)"
		}
		writeWrappedRow(&b, width, "  - ", fmt.Sprintf("%s [%s]%s", action.Description, action.Classification, warning))
	}
	if m.State == StateReview && m.ReviewRendered {
		b.WriteString("\nConfirm all actions? [y/enter] yes, [n/esc] abort\n")
	}
	for _, progress := range m.Progress {
		fmt.Fprintf(&b, "\n%s", progress)
	}
	if m.Err != nil {
		fmt.Fprintf(&b, "\nError: %v\n", m.Err)
	}
	return b.String()
}

func (m Model) Aborted() bool { return m.State == StateAborted }
func (m Model) Error() error  { return m.Err }
