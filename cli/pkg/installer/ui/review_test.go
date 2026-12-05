package ui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/MrUse77/dots-cli/pkg/installer/plan"
	"github.com/MrUse77/dots-cli/pkg/installer/report"
)

// TestMain keeps every test off the real $HOME: the themes root points at a
// directory that does not exist, so all review styles resolve from the
// embedded Tokyo Night fallback (same pattern as the menu tests).
func TestMain(m *testing.M) {
	os.Setenv("MOONARCH_THEMES_ROOT", filepath.Join(os.TempDir(), "moonarch-cli-test-themes-root-missing"))
	code := m.Run()
	os.Unsetenv("MOONARCH_THEMES_ROOT")
	os.Exit(code)
}

// withProfile forces a lipgloss colour profile for the test and restores
// the previous one afterwards, so role colours can be observed without a TTY.
func withProfile(t *testing.T, p termenv.Profile) {
	t.Helper()
	prev := lipgloss.DefaultRenderer().ColorProfile()
	lipgloss.SetColorProfile(p)
	t.Cleanup(func() { lipgloss.SetColorProfile(prev) })
}

func viewLineCount(s string) int {
	if s == "" {
		return 0
	}
	return strings.Count(strings.TrimRight(s, "\n"), "\n") + 1
}

type fakeExecutor struct {
	calls      int
	got        plan.InstallationPlan
	gotContext context.Context
	err        error
	result     *report.ExecutionReport
	started    chan struct{}
	cancelled  chan struct{}
	beforeCall func()
}

func (f *fakeExecutor) Execute(ctx context.Context, p plan.InstallationPlan) (*report.ExecutionReport, error) {
	if f.beforeCall != nil {
		f.beforeCall()
	}
	f.calls++
	f.got = p
	f.gotContext = ctx
	if f.started != nil {
		close(f.started)
	}
	if f.cancelled != nil {
		<-ctx.Done()
		close(f.cancelled)
		return f.result, f.err
	}
	if f.result != nil {
		return f.result, f.err
	}
	return &report.ExecutionReport{Fingerprint: p.Fingerprint}, f.err
}

func testReviewPlan(t *testing.T) plan.InstallationPlan {
	t.Helper()
	p, err := plan.NewInstallationPlanWithActions("run-1", []plan.Target{{
		Source: "/repo/.zshrc", Destination: "/home/user/.zshrc", Kind: plan.CopyFile,
	}}, []plan.ExternalAction{{
		Description: "install packages", Classification: "privileged", Irreversible: true,
	}})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func updateReview(t *testing.T, m *Model, msg tea.Msg) *Model {
	t.Helper()
	updated, _ := m.Update(msg)
	return updated.(*Model)
}

var ansiSequence = regexp.MustCompile(`\x1b\[[0-9;]*[a-zA-Z]`)

func stripANSI(s string) string { return ansiSequence.ReplaceAllString(s, "") }

func lineWidth(line string) int { return utf8.RuneCountInString(stripANSI(line)) }

// unwrap reconstitutes logical text from wrapped rendering: it strips ANSI
// sequences, joins lines and collapses runs of whitespace into single spaces.
func unwrap(s string) string {
	return strings.Join(strings.Fields(stripANSI(s)), " ")
}

// squash removes all whitespace so hard-wrapped tokens can still be matched.
func squash(s string) string {
	var b strings.Builder
	for _, r := range stripANSI(s) {
		if !unicode.IsSpace(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func assertLinesFit(t *testing.T, label string, view string, width int) {
	t.Helper()
	for i, line := range strings.Split(view, "\n") {
		if w := lineWidth(line); w > width {
			t.Errorf("%s: line %d is %d columns (> %d): %q", label, i, w, width, line)
		}
	}
}

// styledReviewPlan exercises the visual system's alignment and roles: three
// managed targets with two kinds, one irreversible privileged action and one
// reversible filesystem action.
func styledReviewPlan(t *testing.T) plan.InstallationPlan {
	t.Helper()
	p, err := plan.NewInstallationPlanWithActions("styled-review", []plan.Target{
		{Source: "/repo/.zshrc", Destination: "/home/user/.zshrc", Kind: plan.CopyFile},
		{Source: "/repo/hypr", Destination: "/home/user/.config/hypr", Kind: plan.CopyTree},
		{Source: "/repo/bin", Destination: "/home/user/.local/bin", Kind: plan.CopyTree},
	}, []plan.ExternalAction{
		{Description: "install packages", Classification: "privileged", Irreversible: true},
		{Description: "refresh font caches", Classification: "filesystem", Irreversible: false},
	})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// longActionDescription is a real string from this project's plan output:
// the package installation action's description.
const longActionDescription = "install packages: hyprland waybar kitty zsh fzf bat eza ripgrep fd"

// longActionPlan pairs that long description with a short reversible action
// so the section list pins the shared reserved value column.
func longActionPlan(t *testing.T) plan.InstallationPlan {
	t.Helper()
	p, err := plan.NewInstallationPlanWithActions("long-action", []plan.Target{
		{Source: "/repo/.zshrc", Destination: "/home/user/.zshrc", Kind: plan.CopyFile},
	}, []plan.ExternalAction{
		{Description: longActionDescription, Classification: "privileged", Irreversible: true},
		{Description: "refresh font caches", Classification: "filesystem", Irreversible: false},
	})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// assertReservedColumn pins the reserved value column of a detail row: the
// right-aligned cell ends on the row's first line at the full width, the
// continuation lines are indented exactly four spaces and carry no part of
// the value block, the logical text survives wrapping without loss, no line
// exceeds width, and the ! marker is never split from its label. When
// mustWrap is set the row must actually wrap (long content).
func assertReservedColumn(t *testing.T, label, view string, width int, cell, text string, mustWrap bool) {
	t.Helper()
	lines := strings.Split(stripANSI(view), "\n")

	for i, line := range lines {
		if strings.Contains(line, "!") && !strings.Contains(line, "! irreversible") {
			t.Errorf("%s at %d columns: line %d splits the ! marker from its label: %q", label, width, i, line)
		}
	}

	row := -1
	for i, line := range lines {
		if strings.HasSuffix(line, cell) {
			row = i
			break
		}
	}
	if row < 0 {
		t.Fatalf("%s at %d columns: no row ends with the value block %q:\n%s", label, width, cell, stripANSI(view))
	}
	first := lines[row]
	if got := lineWidth(first); got != width {
		t.Errorf("%s at %d columns: row first line is %d cells, want the value block right-aligned to the full width: %q", label, width, got, first)
	}
	head := strings.TrimSpace(strings.TrimSuffix(first, cell))
	if !strings.HasPrefix(text, head) {
		t.Errorf("%s at %d columns: row first line is not the text's first fragment: %q (text %q)", label, width, head, text)
	}

	var conts []string
	for i := row + 1; i < len(lines) && strings.HasPrefix(lines[i], "    "); i++ {
		conts = append(conts, strings.TrimPrefix(lines[i], "    "))
	}
	if mustWrap && len(conts) == 0 {
		t.Fatalf("%s at %d columns: long row did not wrap onto four-space continuations:\n%s", label, width, stripANSI(view))
	}
	for _, cont := range conts {
		if strings.Contains(cont, cell) || strings.Contains(cont, "!") {
			t.Errorf("%s at %d columns: continuation line carries part of the value block: %q", label, width, cont)
		}
	}
	logical := head + " " + strings.Join(conts, " ")
	if !strings.Contains(squash(logical), squash(text)) {
		t.Errorf("%s at %d columns: wrapping dropped part of the text:\nwant %q\nrow: %q", label, width, squash(text), squash(logical))
	}
}

func widthTestPlan(t *testing.T) plan.InstallationPlan {
	t.Helper()
	p, err := plan.NewInstallationPlanWithActions("width-test", []plan.Target{{
		Source:      "/repo/hyprland.conf",
		Destination: "/home/user/.config/hyprland/hyprland-with-an-extremely-long-single-token-destination-path-without-any-spaces.conf",
		Kind:        plan.CopyFile,
	}}, []plan.ExternalAction{{
		Description:    "enable systemd user units and install packages for a very long external action description that definitely exceeds the eighty column terminal width",
		Classification: "privileged",
		Irreversible:   true,
	}})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestReviewModel_ViewFitsTerminalWidth(t *testing.T) {
	p := widthTestPlan(t)
	for _, tc := range []struct {
		name   string
		width  int
		msgSet bool
	}{
		{"default 80 when no size message arrives", 80, false},
		{"80 columns", 80, true},
		{"100 columns", 100, true},
		{"120 columns", 120, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := NewReviewModel(p, &fakeExecutor{})
			m = updateReview(t, m, PlanReadyMsg{Plan: p})
			m = updateReview(t, m, ReviewRenderedMsg{})
			if tc.msgSet {
				m = updateReview(t, m, tea.WindowSizeMsg{Width: tc.width, Height: 24})
			}
			assertLinesFit(t, tc.name, m.View(), tc.width)
		})
	}
}

func TestReviewModel_FingerprintLabelAndValueOnSeparateLines(t *testing.T) {
	p := widthTestPlan(t)
	m := NewReviewModel(p, &fakeExecutor{})
	m = updateReview(t, m, PlanReadyMsg{Plan: p})
	m = updateReview(t, m, ReviewRenderedMsg{})
	lines := strings.Split(m.View(), "\n")
	found := false
	for _, line := range lines {
		if strings.Contains(line, "Plan fingerprint") && strings.Contains(line, p.Fingerprint) {
			t.Fatalf("fingerprint label and 64-hex value share a line: %q", line)
		}
		if strings.Contains(line, p.Fingerprint) {
			found = true
			if w := lineWidth(line); w > 80 {
				t.Errorf("fingerprint value line is %d columns (> 80)", w)
			}
		}
	}
	if !found {
		t.Fatal("fingerprint value missing from view")
	}
}

func TestReviewModel_WrappingDropsNoInformation(t *testing.T) {
	p := widthTestPlan(t)
	for _, width := range []int{80, 100, 120} {
		m := NewReviewModel(p, &fakeExecutor{})
		m = updateReview(t, m, PlanReadyMsg{Plan: p})
		m = updateReview(t, m, ReviewRenderedMsg{})
		m = updateReview(t, m, tea.WindowSizeMsg{Width: width, Height: 24})
		view := m.View()
		// The kind/classification stay right-aligned on each row's first line
		// while the long path and description wrap; the logical text must
		// survive without loss (assertReservedColumn).
		assertReservedColumn(t, fmt.Sprintf("width %d destination", width), view, width, "copy-file", widthTestDestination, true)
		assertReservedColumn(t, fmt.Sprintf("width %d description", width), view, width, "privileged  ! irreversible", widthTestDescription, true)
	}
}

// The right-hand value block is a reserved column set: it keeps the same
// width on every row of the list and never wraps. A long action description
// wraps inside the remaining width with four-space continuations that carry
// no value block, and the ! marker stays with its label on the row's first
// line. At 40 columns the reserved column is narrower; it never splits
// mid-marker.
func TestS11LongActionDescriptionKeepsReservedValueColumn(t *testing.T) {
	for _, width := range []int{80, 40} {
		t.Run(fmt.Sprintf("%d columns", width), func(t *testing.T) {
			p := longActionPlan(t)
			m := NewReviewModel(p, &fakeExecutor{})
			m = updateReview(t, m, PlanReadyMsg{Plan: p})
			m = updateReview(t, m, ReviewRenderedMsg{})
			m = updateReview(t, m, tea.WindowSizeMsg{Width: width, Height: 24})
			view := m.View()
			assertLinesFit(t, fmt.Sprintf("plan review at %d columns", width), view, width)
			assertReservedColumn(t, "plan review", view, width, "privileged  ! irreversible", longActionDescription, true)
			// The short row shares the list's reserved column: its value is
			// right-aligned to the same edge.
			assertReservedColumn(t, "plan review", view, width, "filesystem", "refresh font caches", false)
		})
	}
}

// A long target path behaves the same: the kind value stays right-aligned on
// the first line while the path wraps with four-space continuations.
func TestS11LongTargetPathKeepsReservedKindColumn(t *testing.T) {
	p := widthTestPlan(t)
	for _, width := range []int{80, 40} {
		t.Run(fmt.Sprintf("%d columns", width), func(t *testing.T) {
			m := NewReviewModel(p, &fakeExecutor{})
			m = updateReview(t, m, PlanReadyMsg{Plan: p})
			m = updateReview(t, m, ReviewRenderedMsg{})
			m = updateReview(t, m, tea.WindowSizeMsg{Width: width, Height: 24})
			view := m.View()
			assertLinesFit(t, fmt.Sprintf("plan review at %d columns", width), view, width)
			assertReservedColumn(t, "plan review", view, width, "copy-file", widthTestDestination, true)
		})
	}
}

func TestReviewModel_ExecutionStartedIsPrintedByRunNotView(t *testing.T) {
	m := NewReviewModel(testReviewPlan(t), &fakeExecutor{})
	m = updateReview(t, m, PlanReadyMsg{Plan: m.Plan})
	m = updateReview(t, m, ReviewRenderedMsg{})
	m = updateReview(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.State != StateExecuting {
		t.Fatalf("state = %s, want executing", m.State)
	}
	if strings.Contains(m.View(), "Execution started") {
		t.Fatal("View() must not render Execution started; ui/run.go prints it after the program ends")
	}
}

func TestReviewModel_RequiresExplicitRenderedEventBeforeConfirmation(t *testing.T) {
	p := testReviewPlan(t)
	executor := &fakeExecutor{}
	m := NewReviewModel(p, executor)
	m = updateReview(t, m, PlanReadyMsg{Plan: p})
	if m.ReviewRendered {
		t.Fatal("View and plan delivery must not acknowledge rendering")
	}
	_ = m.View()
	m = updateReview(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.State != StateReview || executor.calls != 0 {
		t.Fatalf("confirmation before render must be ignored: state=%s calls=%d", m.State, executor.calls)
	}
	m = updateReview(t, m, ReviewRenderedMsg{})
	m = updateReview(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.State != StateExecuting || executor.calls != 0 {
		t.Fatalf("confirmation should terminate the TUI without execution: state=%s calls=%d", m.State, executor.calls)
	}
}

func TestReviewModel_PreBuiltPlanStartsReviewAndAcknowledgesThroughInitCommand(t *testing.T) {
	m := NewReviewModel(testReviewPlan(t), &fakeExecutor{})
	if m.State != StateReview {
		t.Fatalf("prebuilt plan state=%s, want review", m.State)
	}
	cmd := m.Init()
	if cmd == nil || cmd() != (ReviewRenderedMsg{}) {
		t.Fatal("Init must provide the render acknowledgement event")
	}
}

func TestRunPassesCallerContextToExecutor(t *testing.T) {
	ctx := context.WithValue(context.Background(), contextKey("caller"), "present")
	executor := &fakeExecutor{}
	run := func(model tea.Model, _ io.Reader, _ io.Writer) (tea.Model, error) {
		m := model.(*Model)
		m = updateReview(t, m, ReviewRenderedMsg{})
		updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
		return updated, nil
	}

	_, _, err := Run(ctx, testReviewPlan(t), executor, nil, nil, run)
	if err != nil || executor.gotContext.Value(contextKey("caller")) != "present" {
		t.Fatalf("executor context = %v, err = %v", executor.gotContext, err)
	}
}

func TestRunReportsExecutionStartedBeforeInvokingExecutor(t *testing.T) {
	var output bytes.Buffer
	executor := &fakeExecutor{beforeCall: func() {
		if !strings.Contains(output.String(), "Execution started") {
			t.Fatal("executor started before execution feedback was emitted")
		}
	}}
	run := func(model tea.Model, _ io.Reader, _ io.Writer) (tea.Model, error) {
		m := model.(*Model)
		m = updateReview(t, m, ReviewRenderedMsg{})
		updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
		return updated, nil
	}

	_, aborted, err := Run(context.Background(), testReviewPlan(t), executor, nil, &output, run)
	if aborted || err != nil {
		t.Fatalf("Run() = aborted %v, err %v", aborted, err)
	}
	if !strings.Contains(output.String(), "Execution started") {
		t.Fatalf("execution feedback = %q, want execution-start message", output.String())
	}
}

func TestRunTerminatesTUIBeforeInvokingExecutor(t *testing.T) {
	wantReport := &report.ExecutionReport{Fingerprint: "completed-run"}
	executor := &fakeExecutor{result: wantReport}
	tuiTerminated := false
	run := func(model tea.Model, _ io.Reader, _ io.Writer) (tea.Model, error) {
		m := model.(*Model)
		m = updateReview(t, m, ReviewRenderedMsg{})
		updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
		m = updated.(*Model)
		if executor.calls != 0 {
			t.Fatal("executor ran before the TUI terminated")
		}
		tuiTerminated = true
		return m, nil
	}

	gotReport, aborted, err := Run(context.Background(), testReviewPlan(t), executor, nil, nil, run)
	if !tuiTerminated || executor.calls != 1 || gotReport != wantReport || aborted || err != nil {
		t.Fatalf("Run() = terminated %v, calls %d, report %v, aborted %v, err %v", tuiTerminated, executor.calls, gotReport, aborted, err)
	}
}

func TestRunAbortDoesNotInvokeExecutor(t *testing.T) {
	executor := &fakeExecutor{}
	run := func(model tea.Model, _ io.Reader, _ io.Writer) (tea.Model, error) {
		m := model.(*Model)
		m = updateReview(t, m, ReviewRenderedMsg{})
		updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyEscape})
		return updated, nil
	}

	gotReport, aborted, err := Run(context.Background(), testReviewPlan(t), executor, nil, nil, run)
	if executor.calls != 0 || gotReport != nil || !aborted || err != nil {
		t.Fatalf("Run() = calls %d, report %v, aborted %v, err %v", executor.calls, gotReport, aborted, err)
	}
}

func TestRunPreservesExecutorReportAndErrorAfterTUITerminates(t *testing.T) {
	wantReport := &report.ExecutionReport{Fingerprint: "partial-run"}
	wantErr := errors.New("external action failed")
	executor := &fakeExecutor{result: wantReport, err: wantErr}
	run := func(model tea.Model, _ io.Reader, _ io.Writer) (tea.Model, error) {
		m := model.(*Model)
		m = updateReview(t, m, ReviewRenderedMsg{})
		updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
		return updated, nil
	}

	gotReport, aborted, err := Run(context.Background(), testReviewPlan(t), executor, nil, nil, run)
	if executor.calls != 1 || gotReport != wantReport || aborted || !errors.Is(err, wantErr) {
		t.Fatalf("Run() = calls %d, report %v, aborted %v, err %v; want calls 1, report %v, aborted false, err %v", executor.calls, gotReport, aborted, err, wantReport, wantErr)
	}
}

func TestRunRejectsUnexpectedProgramModel(t *testing.T) {
	_, _, err := Run(context.Background(), testReviewPlan(t), &fakeExecutor{}, nil, nil,
		func(tea.Model, io.Reader, io.Writer) (tea.Model, error) { return structModel{}, nil })
	if !errors.Is(err, ErrUnexpectedModel) {
		t.Fatalf("err=%v, want ErrUnexpectedModel", err)
	}
}

type contextKey string

type structModel struct{}

func (structModel) Init() tea.Cmd                       { return nil }
func (structModel) Update(tea.Msg) (tea.Model, tea.Cmd) { return structModel{}, nil }
func (structModel) View() string                        { return "" }

func TestReviewModel_DeclineEscapeAndCtrlCAbortWithoutExecution(t *testing.T) {
	for _, key := range []tea.KeyType{tea.KeyEscape, tea.KeyCtrlC} {
		t.Run(key.String(), func(t *testing.T) {
			executor := &fakeExecutor{}
			m := NewReviewModel(testReviewPlan(t), executor)
			m = updateReview(t, m, PlanReadyMsg{Plan: m.Plan})
			m = updateReview(t, m, ReviewRenderedMsg{})
			m = updateReview(t, m, tea.KeyMsg{Type: key})
			if !m.Aborted() || executor.calls != 0 {
				t.Fatalf("state=%s calls=%d, want aborted without execution", m.State, executor.calls)
			}
		})
	}
}

func TestReviewModel_ProseSentencesFitEightyColumns(t *testing.T) {
	m := NewReviewModel(testReviewPlan(t), &fakeExecutor{})
	m = updateReview(t, m, PlanReadyMsg{Plan: m.Plan})
	m = updateReview(t, m, ReviewRenderedMsg{})
	m = updateReview(t, m, tea.WindowSizeMsg{Width: 80, Height: 24})
	assertLinesFit(t, "plan review prose", m.View(), 80)
}

func TestReviewModel_PreservesPlanFingerprintAndRendersClassifications(t *testing.T) {
	p := testReviewPlan(t)
	m := NewReviewModel(p, &fakeExecutor{})
	m = updateReview(t, m, PlanReadyMsg{Plan: p})
	m = updateReview(t, m, ReviewRenderedMsg{})
	view := m.View()
	for _, want := range []string{".zshrc", "install packages", "privileged", "irreversible", p.Fingerprint, "enter confirm"} {
		if !contains(view, want) {
			t.Errorf("View() missing %q:\n%s", want, view)
		}
	}
	if contains(view, "toggle") {
		t.Error("review must not expose per-item toggles")
	}
}

// S10 — the plan review title is "Plan review", rendered exactly once, and
// no lifecycle state is interpolated into it; "review review" never renders.
func TestS10PlanReviewTitleRendersOnceWithoutState(t *testing.T) {
	for _, state := range []struct {
		name  string
		setup func(*Model) *Model
	}{
		{"review", func(m *Model) *Model {
			return updateReview(t, m, ReviewRenderedMsg{})
		}},
		{"executing", func(m *Model) *Model {
			m = updateReview(t, m, ReviewRenderedMsg{})
			return updateReview(t, m, tea.KeyMsg{Type: tea.KeyEnter})
		}},
		{"aborted", func(m *Model) *Model {
			m = updateReview(t, m, ReviewRenderedMsg{})
			return updateReview(t, m, tea.KeyMsg{Type: tea.KeyEscape})
		}},
		{"error", func(m *Model) *Model {
			return updateReview(t, m, PlanFailedMsg{Err: errors.New("cannot read plan")})
		}},
	} {
		t.Run(state.name, func(t *testing.T) {
			m := NewReviewModel(testReviewPlan(t), &fakeExecutor{})
			m = updateReview(t, m, PlanReadyMsg{Plan: m.Plan})
			m = state.setup(m)
			view := m.View()
			if got := strings.Count(view, "Plan review"); got != 1 {
				t.Errorf("title 'Plan review' renders %d times, want exactly 1: %q", got, stripANSI(view))
			}
			if strings.Contains(view, "review review") {
				t.Error("view renders the duplicated title 'review review'")
			}
		})
	}
}

// S11 — sections and kind/classification values render in the dim role, and
// each irreversible action carries the single `!` marker in the danger
// colour; the "(irreversible)" prose is gone and nothing marks reversible
// actions.
func TestS11ReviewSectionsAndIrreversibilityMarker(t *testing.T) {
	withProfile(t, termenv.TrueColor)
	p := styledReviewPlan(t)
	m := NewReviewModel(p, &fakeExecutor{})
	m = updateReview(t, m, PlanReadyMsg{Plan: p})
	m = updateReview(t, m, ReviewRenderedMsg{})
	view := m.View()

	const dimSeq = "38;2;112;118;146"    // Tokyo Night textDim #707692
	const dangerSeq = "38;2;247;118;142" // Tokyo Night urgent #f7768e

	for _, section := range []string{"Managed targets (3)", "External actions (2)"} {
		found := false
		for _, line := range strings.Split(view, "\n") {
			if strings.Contains(stripANSI(line), section) {
				found = true
				if !strings.Contains(line, dimSeq) {
					t.Errorf("section %q not rendered in the dim role: %q", section, line)
				}
			}
		}
		if !found {
			t.Fatalf("section %q missing from view:\n%s", section, stripANSI(view))
		}
	}

	var targetLine, dangerLine, reversibleLine string
	for _, line := range strings.Split(view, "\n") {
		plain := stripANSI(line)
		switch {
		case strings.Contains(plain, "/home/user/.zshrc"):
			targetLine = line
		case strings.Contains(plain, "install packages"):
			dangerLine = line
		case strings.Contains(plain, "refresh font caches"):
			reversibleLine = line
		}
	}
	if targetLine == "" || dangerLine == "" || reversibleLine == "" {
		t.Fatalf("rows missing from view:\n%s", stripANSI(view))
	}

	if !strings.Contains(stripANSI(targetLine), "copy-file") {
		t.Errorf("target row lost its kind: %q", stripANSI(targetLine))
	}
	if !strings.Contains(targetLine, dimSeq) {
		t.Errorf("kind value not rendered in the dim role: %q", targetLine)
	}

	if !strings.Contains(stripANSI(dangerLine), "! irreversible") {
		t.Errorf("irreversible action lacks the '! irreversible' marker: %q", stripANSI(dangerLine))
	}
	if !strings.Contains(dangerLine, dangerSeq) {
		t.Errorf("irreversible marker not rendered in the danger colour: %q", dangerLine)
	}
	if !strings.Contains(dangerLine, dimSeq) {
		t.Errorf("classification value not rendered in the dim role: %q", dangerLine)
	}

	if strings.Contains(stripANSI(reversibleLine), "irreversible") {
		t.Errorf("reversible action renders an irreversibility marker: %q", stripANSI(reversibleLine))
	}
	if strings.Contains(reversibleLine, dangerSeq) {
		t.Errorf("reversible action row painted in the danger colour: %q", reversibleLine)
	}

	if strings.Contains(stripANSI(view), "(irreversible)") {
		t.Error("the (irreversible) prose still renders")
	}
}

// S12 — each fact renders exactly once: the fingerprint label, both section
// labels and every destination path appear once on the screen.
func TestS12EachFactRendersOnce(t *testing.T) {
	p := styledReviewPlan(t)
	m := NewReviewModel(p, &fakeExecutor{})
	m = updateReview(t, m, PlanReadyMsg{Plan: p})
	m = updateReview(t, m, ReviewRenderedMsg{})
	view := stripANSI(m.View())
	for _, fact := range []string{
		"Plan fingerprint:", "Managed targets (3)", "External actions (2)",
		"/home/user/.zshrc", "/home/user/.config/hypr", "/home/user/.local/bin",
	} {
		if got := strings.Count(view, fact); got != 1 {
			t.Errorf("%q renders %d times, want exactly 1:\n%s", fact, got, view)
		}
	}
}

// S7/S8 — the review screens render exactly one status line in the menu's
// format, it survives 40 columns (truncated safely), and the old
// "[y/enter] yes, [n/esc] abort" prompt prose is gone.
func TestS7ReviewStatusLine(t *testing.T) {
	p := styledReviewPlan(t)
	m := NewReviewModel(p, &fakeExecutor{})
	m = updateReview(t, m, PlanReadyMsg{Plan: p})
	m = updateReview(t, m, ReviewRenderedMsg{})
	m = updateReview(t, m, tea.WindowSizeMsg{Width: 80, Height: 24})
	view := stripANSI(m.View())
	if got := strings.Count(view, "enter confirm · esc abort · ? help"); got != 1 {
		t.Errorf("status line renders %d times, want exactly 1:\n%s", got, view)
	}
	if strings.Contains(view, "Confirm all actions") {
		t.Error("the old confirmation prompt prose still renders")
	}

	m = updateReview(t, m, tea.WindowSizeMsg{Width: 40, Height: 24})
	narrow := m.View()
	if !strings.Contains(stripANSI(narrow), "enter confirm") {
		t.Error("status line lost at 40 columns")
	}
	assertLinesFit(t, "plan review at 40 columns", narrow, 40)
}

// S9 — ? opens the only rounded frame, listing the review keys; other keys
// are held while it is open (ctrl+c still aborts), and pressing ? again
// restores the previous view byte-identically.
func TestS9ReviewHelpOverlayRoundTrip(t *testing.T) {
	// Update has a pointer receiver, so each key-sequence branch starts from
	// a freshly rendered model.
	base := func() *Model {
		m := NewReviewModel(testReviewPlan(t), &fakeExecutor{})
		m = updateReview(t, m, PlanReadyMsg{Plan: m.Plan})
		return updateReview(t, m, ReviewRenderedMsg{})
	}
	opened := func() *Model {
		return updateReview(t, base(), tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'?'}})
	}
	question := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'?'}}
	before := base().View()

	openView := opened().View()
	if !strings.Contains(openView, "╭") || !strings.Contains(openView, "╰") {
		t.Errorf("help overlay is not a rounded frame: %q", stripANSI(openView))
	}
	for _, want := range []string{"confirm", "abort", "close help"} {
		if !strings.Contains(stripANSI(openView), want) {
			t.Errorf("help overlay missing key %q:\n%s", want, stripANSI(openView))
		}
	}
	assertLinesFit(t, "help overlay", openView, 80)
	if got := viewLineCount(openView); got > 24 {
		t.Errorf("help overlay is %d lines > 24", got)
	}

	// esc is held while the overlay is open; ctrl+c still aborts (S8).
	held := updateReview(t, opened(), tea.KeyMsg{Type: tea.KeyEscape})
	if held.State != StateReview {
		t.Errorf("esc while the overlay is open changed state to %s", held.State)
	}
	declined := updateReview(t, opened(), tea.KeyMsg{Type: tea.KeyCtrlC})
	if !declined.Aborted() {
		t.Error("ctrl+c must still abort while the overlay is open")
	}

	after := updateReview(t, opened(), question)
	if after.View() != before {
		t.Errorf("closing the overlay changed the view byte-wise:\nwant %q\ngot  %q", before, after.View())
	}
	if stripANSI(after.View()) != stripANSI(before) {
		t.Error("closing the overlay changed the stripped view")
	}
}

func TestReviewModel_PlanFailureIsTerminalError(t *testing.T) {
	m := NewReviewModel(testReviewPlan(t), &fakeExecutor{})
	m = updateReview(t, m, PlanFailedMsg{Err: errors.New("cannot read plan")})
	if m.State != StateError || m.Error() == nil || m.ReviewRendered {
		t.Fatalf("unexpected failed-plan state: %+v", m)
	}
}

func contains(s, want string) bool {
	for i := 0; i+len(want) <= len(s); i++ {
		if s[i:i+len(want)] == want {
			return true
		}
	}
	return false
}
