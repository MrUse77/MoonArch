package ui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/MrUse77/dots-cli/pkg/installer/plan"
	"github.com/MrUse77/dots-cli/pkg/installer/report"
	"github.com/MrUse77/dots-cli/pkg/installer/ui/theme"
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
	helpOpen       bool
}

// defaultReviewWidth is the assumed terminal width when no WindowSizeMsg has
// been observed (tests and injected program runners drive the model this way).
const defaultReviewWidth = 80

// continuationIndent prefixes wrapped continuation lines.
const continuationIndent = "    "

// reviewRowIndent prefixes the first line of a detail row: the one-cell left
// margin plus one nesting level (§3.1 of the TUI redesign).
const reviewRowIndent = "   "

// reviewStatus is the review screens' single status line, in the same format
// as the menu's (S7).
const reviewStatus = "enter confirm · esc abort · ? help"

// The visual system of the review screens, mirroring the menu's role mapping
// (menu/styles.go): every colour is a role resolved from the active MoonArch
// theme bundle by theme.Load, foreground-only. Resolved once per process so
// View() does no per-frame loading; loading never fails (theme.Load falls
// back to the embedded Tokyo Night palette).
var (
	reviewStylesOnce sync.Once

	reviewTitleStyle   lipgloss.Style // accent: screen titles
	reviewSectionStyle lipgloss.Style // dim: section labels, kind/classification
	reviewMarkerStyle  lipgloss.Style // danger: the ! irreversibility marker
	reviewStatusStyle  lipgloss.Style // dim: the status line
	reviewFGStyle      lipgloss.Style // fg: primary labels (help overlay)
	reviewRuleStyle    lipgloss.Style // rule role (gray token): ─ rules
	reviewErrorStyle   lipgloss.Style // danger: error lines
	reviewHelpFrame    lipgloss.Style // accent rounded frame: the ? overlay
)

// ensureReviewStyles resolves the palette once per process and rebuilds the
// review styles from it.
func ensureReviewStyles() {
	reviewStylesOnce.Do(func() {
		p := theme.Load(reviewThemeRoot())
		reviewTitleStyle = lipgloss.NewStyle().Foreground(lipgloss.Color(p.Accent))
		reviewSectionStyle = lipgloss.NewStyle().Foreground(lipgloss.Color(p.Dim))
		reviewMarkerStyle = lipgloss.NewStyle().Foreground(lipgloss.Color(p.Danger)).Bold(true)
		reviewStatusStyle = lipgloss.NewStyle().Foreground(lipgloss.Color(p.Dim))
		reviewFGStyle = lipgloss.NewStyle().Foreground(lipgloss.Color(p.FG))
		reviewRuleStyle = lipgloss.NewStyle().Foreground(lipgloss.Color(p.Subtle))
		reviewErrorStyle = lipgloss.NewStyle().Foreground(lipgloss.Color(p.Danger))
		reviewHelpFrame = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color(p.Accent)).
			Padding(0, 1)
	})
}

// reviewThemeRoot resolves the MoonArch themes root exactly like the menu
// does: MOONARCH_THEMES_ROOT when set, otherwise the default per-user root.
func reviewThemeRoot() string {
	if root := os.Getenv("MOONARCH_THEMES_ROOT"); root != "" {
		return root
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".local", "share", "moonarch", "themes")
}

// reviewHeader renders one header line with a one-cell margin: the screen
// title on the left, an optional fact right-aligned to the last column. The
// left part is truncated (never wrapped) when the two do not fit together.
func reviewHeader(w int, left, right string) string {
	lw, rw := lipgloss.Width(left), lipgloss.Width(right)
	if lw+rw <= w {
		return left + strings.Repeat(" ", w-lw-rw) + right
	}
	if avail := w - rw - 1; avail >= 1 {
		return truncate(left, avail) + " " + right
	}
	return truncate(left, w)
}

// reviewRule renders a full-width ─ rule in the rule role (§3.5).
func reviewRule(w int) string {
	if w < 1 {
		w = 1
	}
	return reviewRuleStyle.Render(strings.Repeat("─", w))
}

// truncate cuts s to at most width cells, ANSI-aware, appending an ellipsis
// when the text is cut so lines never wrap inside the frame.
func truncate(s string, width int) string {
	if width <= 0 {
		return ""
	}
	if lipgloss.Width(s) <= width {
		return s
	}
	return ansi.Truncate(s, width, "…")
}

// cellSeg is one styled run of a row's right-aligned value block (§3.6: at
// most one optional right-aligned value per row).
type cellSeg struct {
	text  string         // plain text; measuring operates on this
	style lipgloss.Style // applied at render time
}

// cellGroup is an atomic run of segments: it renders on one line and is
// never split across lines, so the ! marker always stays with its label.
type cellGroup []cellSeg

// cellBlock is the right-hand value block of a row: ordered atomic groups,
// normally rendered together on one line.
type cellBlock []cellGroup

func groupWidth(g cellGroup) int {
	n := 0
	for _, seg := range g {
		n += utf8.RuneCountInString(seg.text)
	}
	return n
}

func renderGroup(g cellGroup) string {
	var out strings.Builder
	for _, seg := range g {
		out.WriteString(seg.style.Render(seg.text))
	}
	return out.String()
}

func groupText(g cellGroup) string {
	var out strings.Builder
	for _, seg := range g {
		out.WriteString(seg.text)
	}
	return out.String()
}

// blockWidth returns the plain width of a value block rendered on one line.
func blockWidth(block cellBlock) int {
	n := 0
	for _, g := range block {
		n += groupWidth(g)
	}
	return n
}

// renderBlock renders a value block on one line.
func renderBlock(block cellBlock) string {
	var out strings.Builder
	for _, g := range block {
		out.WriteString(renderGroup(g))
	}
	return out.String()
}

// actionCell builds the value block of an external-action row: the
// classification in the dim role and, for irreversible actions, the single
// `!` marker in the danger role together with its label as one atomic group
// (S11; the marker replaces the old "(irreversible)" prose).
func actionCell(a plan.ExternalAction) cellBlock {
	classification := cellGroup{{text: a.Classification, style: reviewSectionStyle}}
	if !a.Irreversible {
		return cellBlock{classification}
	}
	return cellBlock{classification, cellGroup{
		{text: "  "},
		{text: "!", style: reviewMarkerStyle},
		{text: " irreversible", style: reviewSectionStyle},
	}}
}

// reviewItem is one detail row of a section list.
type reviewItem struct {
	text string    // the wrapped left text (destination or description)
	cell cellBlock // the right-aligned value block
}

// reviewRows renders one section's detail rows sharing one reserved value
// column (§3.6): the block keeps the same width on every row of the list and
// never wraps; the left text wraps inside the remaining width with the
// four-space continuation rule, continuation lines carrying no value block.
// When the reserved column cannot fit beside any text it collapses whole to
// the next line, its groups unsplit, so the ! marker never leaves its label.
// Nothing is ever truncated.
func reviewRows(w int, items []reviewItem) []string {
	blockW := 0
	for _, it := range items {
		if bw := blockWidth(it.cell); bw > blockW {
			blockW = bw
		}
	}
	indent := utf8.RuneCountInString(reviewRowIndent)
	cont := utf8.RuneCountInString(continuationIndent)
	const gap = 2
	// The column is reserved beside the text only when the text keeps at
	// least one column; otherwise it collapses to the next line as a whole.
	reserved := blockW > 0 && blockW+gap <= w-indent-1
	textFirst := w - indent
	if reserved {
		textFirst = w - indent - gap - blockW
	}
	var out []string
	for _, it := range items {
		lines := wrapText(it.text, textFirst, w-cont)
		row := make([]string, 0, len(lines)+1)
		row = append(row, reviewRowIndent+lines[0])
		for _, line := range lines[1:] {
			row = append(row, continuationIndent+line)
		}
		if bw := blockWidth(it.cell); bw > 0 {
			if reserved {
				pad := w - lipgloss.Width(row[0]) - bw
				row[0] += strings.Repeat(" ", pad) + renderBlock(it.cell)
			} else {
				row = append(row, placeBlock(w, it.cell)...)
			}
		}
		out = append(out, row...)
	}
	return out
}

// placeBlock lays a value block out on continuation lines when the reserved
// column cannot fit beside the row text. Groups are atomic: the ! marker is
// never split from its label. Only a group wider than a whole continuation
// line (unreachable for real classifications) is hard-broken, never
// truncated.
func placeBlock(w int, block cellBlock) []string {
	avail := w - utf8.RuneCountInString(continuationIndent)
	var out []string
	for _, g := range block {
		if groupWidth(g) <= avail {
			out = append(out, continuationIndent+renderGroup(g))
			continue
		}
		for _, line := range wrapText(groupText(g), avail, avail) {
			out = append(out, continuationIndent+reviewSectionStyle.Render(line))
		}
	}
	return out
}

// writeLabelValue renders a field label and its value on separate lines so
// the pair fits the narrowest supported terminal; the value wraps at the
// four-space continuation indent and is never truncated.
func writeLabelValue(b *strings.Builder, width int, label, value string) {
	b.WriteString(label)
	b.WriteByte('\n')
	if value != "" {
		for _, line := range wrapRow(width, continuationIndent, value) {
			b.WriteString(line)
			b.WriteByte('\n')
		}
	}
}

// reviewHelpKeys lists the review screens' keys, one meaning per key (S8).
func reviewHelpKeys() []string {
	return []string{
		"  y · enter             confirm",
		"  n · esc               abort",
		"  ctrl+c                hard quit",
		"  ?                     close help",
	}
}

// reviewHelpView renders the ? overlay: the only rounded frame of the
// redesign (§3.5), listing the keys of the review screens (S9).
func reviewHelpView(w int) string {
	lines := append([]string{reviewFGStyle.Render("Keys")}, reviewHelpKeys()...)
	inner := w - 4 // border + padding
	if inner < 8 {
		inner = 8
	}
	content := make([]string, len(lines))
	for i, line := range lines {
		content[i] = truncate(line, inner)
	}
	return reviewHelpFrame.Width(inner).Render(strings.Join(content, "\n"))
}

// effectiveReviewWidth resolves the rendered width for the review screens.
func effectiveReviewWidth(width int) int {
	if width <= 0 {
		return defaultReviewWidth
	}
	return width
}

// writeFingerprint renders the label and its 64-hex value on separate lines so
// the pair fits the narrowest supported terminal.
func writeFingerprint(b *strings.Builder, width int, fingerprint string) {
	writeLabelValue(b, width, " Plan fingerprint:", fingerprint)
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

// wrapText wraps text so no rendered line exceeds its budget: the first line
// holds at most firstAvail columns, every continuation line at most contAvail.
// Words are kept intact whenever some line can hold them; a token longer than
// every budget is hard-broken, filling each line before breaking. Wrapping,
// never truncation.
func wrapText(text string, firstAvail, contAvail int) []string {
	if firstAvail < 1 {
		firstAvail = 1
	}
	if contAvail < 1 {
		contAvail = 1
	}
	limit := firstAvail
	if contAvail > limit {
		limit = contAvail
	}
	var lines []string
	var cur []string
	curLen := 0
	avail := firstAvail
	flush := func() {
		lines = append(lines, strings.Join(cur, " "))
		cur, curLen = nil, 0
		avail = contAvail
	}
	for _, word := range strings.Fields(text) {
		r := []rune(word)
		wordLen := len(r)
		for len(r) > 0 {
			n := len(r)
			if n > limit {
				n = limit
			}
			if curLen > 0 && curLen+1+n > avail {
				flush()
				continue
			}
			if curLen == 0 && n > avail {
				if wordLen <= contAvail && avail != contAvail {
					// The whole token fits a continuation line: move it
					// there intact instead of splitting it. The current
					// line stays (empty) so line numbering holds.
					flush()
					continue
				}
				// The token must be broken anyway: fill this line first.
				n = avail
			}
			if len(cur) > 0 {
				curLen++
			}
			cur = append(cur, string(r[:n]))
			curLen += n
			r = r[n:]
		}
	}
	lines = append(lines, strings.TrimRight(strings.Join(cur, " "), " "))
	return lines
}

// wrapRow wraps a single-line row so no rendered line exceeds width. The first
// line starts with firstPrefix; every continuation line starts with
// continuationIndent. Words are kept intact when possible; a token longer than
// the usable width is hard-broken.
func wrapRow(width int, firstPrefix, text string) []string {
	width = effectiveReviewWidth(width)
	lines := wrapText(text,
		width-utf8.RuneCountInString(firstPrefix),
		width-utf8.RuneCountInString(continuationIndent))
	lines[0] = firstPrefix + lines[0]
	for i := 1; i < len(lines); i++ {
		lines[i] = continuationIndent + lines[i]
	}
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
		if m.State == StateReview {
			// ctrl+c aborts from every state, help open or not (S8).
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

// View renders the review screen in the redesign's visual system: a one-line
// header with the fixed title (S10: no lifecycle state is interpolated), a
// rule, the managed targets and external actions as aligned detail rows with
// section labels in the dim role, a rule, the fingerprint as label plus value
// lines, and the single status line at the bottom (S7). Execution progress
// and errors keep rendering as a transcript below the frame.
func (m *Model) View() string {
	ensureReviewStyles()
	if m.helpOpen {
		return reviewHelpView(effectiveReviewWidth(m.Width))
	}
	w := effectiveReviewWidth(m.Width)
	var b strings.Builder
	b.WriteString(reviewHeader(w, reviewTitleStyle.Render(" Plan review"), ""))
	b.WriteByte('\n')
	b.WriteString(reviewRule(w))
	b.WriteByte('\n')

	targets := m.Plan.ManagedTargets()
	b.WriteString(reviewSectionStyle.Render(fmt.Sprintf(" Managed targets (%d)", len(targets))))
	b.WriteByte('\n')
	targetItems := make([]reviewItem, 0, len(targets))
	for _, target := range targets {
		targetItems = append(targetItems, reviewItem{
			text: target.Destination,
			cell: cellBlock{cellGroup{{text: string(target.Kind), style: reviewSectionStyle}}},
		})
	}
	for _, line := range reviewRows(w, targetItems) {
		b.WriteString(line)
		b.WriteByte('\n')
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
	for _, progress := range m.Progress {
		fmt.Fprintf(&b, "\n%s", progress)
	}
	if m.Err != nil {
		fmt.Fprintf(&b, "\n%s\n", reviewErrorStyle.Render(fmt.Sprintf("Error: %v", m.Err)))
	}
	return b.String()
}

func (m Model) Aborted() bool { return m.State == StateAborted }
func (m Model) Error() error  { return m.Err }
