package menu

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// Result holds the user's selections after the menu completes.
type Result struct {
	Categories []Category
	Groups     []string
}

// State represents the current view.
type state int

const (
	stateCategories state = iota
	stateDetail
	stateDone
)

// Fixed strings of the direction A layout (§4 of the TUI redesign).
const (
	wordmarkText     = "MOONARCH"
	contextText      = " · Arch Linux · Hyprland · Tokyo Night"
	categoriesStatus = "space toggle · enter open · y install · q quit · ? help"
	detailStatus     = "space toggle · esc back · ? help"

	// chromeLines is the fixed cost of the frame around the list window:
	// header, rule, rule, description block, rule, status line. The
	// description block is always present so the frame height is invariant
	// under cursor movement (S6).
	chromeLines = 6
)

type tickMsg struct{}

// Model is the Bubble Tea model for the installer menu.
type Model struct {
	width        int
	height       int
	categories   []Category
	cursor       int
	detailCursor int
	state        state
	detailIdx    int
	helpOpen     bool
	result       *Result
}

// New creates a new menu model with the given categories.
func New(categories []Category) Model {
	ensurePalette()
	return Model{
		categories:   categories,
		cursor:       0,
		detailCursor: 0,
		state:        stateCategories,
	}
}

func (m Model) Init() tea.Cmd {
	return nil
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		return m, nil

	case tea.KeyMsg:
		// ctrl+c hard-quits from every screen and state (D5).
		if msg.String() == "ctrl+c" {
			m.result = &Result{}
			m.state = stateDone
			return m, tea.Quit
		}
		// ? toggles the help overlay from every screen (S9); other keys
		// are held while it is open so closing restores the frame
		// byte-identically.
		if msg.String() == "?" {
			m.helpOpen = !m.helpOpen
			return m, nil
		}
		if m.helpOpen {
			return m, nil
		}

		switch m.state {
		case stateCategories:
			return m.updateCategories(msg)
		case stateDetail:
			return m.updateDetail(msg)
		}
	}
	return m, nil
}

func (m Model) updateCategories(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "q":
		// q quits at the categories screen (D5); esc no longer does.
		m.result = &Result{}
		m.state = stateDone
		return m, tea.Quit

	case "up", "k":
		if m.cursor > 0 {
			m.cursor--
		}

	case "down", "j":
		if m.cursor < len(m.categories)-1 {
			m.cursor++
		}

	case " ":
		// Toggle entire category on/off
		cat := &m.categories[m.cursor]
		allSelected := true
		for _, pkg := range cat.Packages {
			if !pkg.Selected {
				allSelected = false
				break
			}
		}
		newVal := !allSelected
		for i := range cat.Packages {
			cat.Packages[i].Selected = newVal
		}

	case "enter", "right", "l":
		// Open the detail view
		if len(m.categories[m.cursor].Packages) > 0 {
			m.state = stateDetail
			m.detailIdx = m.cursor
			m.detailCursor = 0
		}

	case "y", "Y":
		// Confirm and finish
		m.result = &Result{
			Categories: m.categories,
			Groups:     SelectedGroups(m.categories),
		}
		m.state = stateDone
		return m, tea.Quit
	}
	// esc is deliberately unhandled here: per D5 it means back/decline the
	// current screen, and the categories screen has nothing to go back to.
	return m, nil
}

func (m *Model) updateDetail(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	cat := &m.categories[m.detailIdx]

	switch msg.String() {
	case "esc", "left", "h", "backspace":
		m.state = stateCategories
		m.detailCursor = 0
		return m, nil

	case "up", "k":
		if m.detailCursor > 0 {
			m.detailCursor--
		}

	case "down", "j":
		if m.detailCursor < len(cat.Packages)-1 {
			m.detailCursor++
		}

	case " ":
		// Toggle individual package
		pkg := &cat.Packages[m.detailCursor]
		pkg.Selected = !pkg.Selected
	}

	return m, nil
}

func (m Model) View() string {
	ensurePalette()
	if m.helpOpen {
		return m.viewHelp()
	}
	switch m.state {
	case stateCategories:
		return m.viewCategories()
	case stateDetail:
		return m.viewDetail()
	default:
		return ""
	}
}

// viewCategories renders the direction A dense list: one-line header
// (wordmark + context, groups counter right-aligned), full-width rule, the
// category rows, rule, the cursor row's description, rule, status line.
func (m Model) viewCategories() string {
	w := m.frameWidth()

	header := headerLine(
		accentStyle().Render(wordmarkText)+dimmed(contextText),
		infoStyle.Render(fmt.Sprintf("Groups selected: %d/%d",
			len(SelectedGroups(m.categories)), len(m.categories))),
		w,
	)

	rows := make([]string, 0, len(m.categories))
	for i, cat := range m.categories {
		on, total := categoryCounts(cat)
		label := cat.Title
		if m.cursor == i {
			label = cursorStyle.Render(label)
		}
		rows = append(rows, listRow(m.cursor == i, stateGlyph(on, total), label,
			infoStyle.Render(fmt.Sprintf("%d/%d", on, total)), w))
	}

	return renderFrame(w, m.height, header, rows, m.cursor,
		dimmed(m.categories[m.cursor].Description), dimmed(categoriesStatus))
}

// viewDetail renders the package list under the same system: one-line
// header with the category title and its count, package rows, description
// block, status line.
func (m Model) viewDetail() string {
	w := m.frameWidth()
	cat := m.categories[m.detailIdx]
	on, total := categoryCounts(cat)

	header := headerLine(
		accentStyle().Render(cat.Title),
		infoStyle.Render(fmt.Sprintf("%d/%d", on, total)),
		w,
	)

	rows := make([]string, 0, len(cat.Packages))
	for i, pkg := range cat.Packages {
		label := pkg.Name
		if m.detailCursor == i {
			label = cursorStyle.Render(label)
		}
		rows = append(rows, listRow(m.detailCursor == i, checkbox(pkg.Selected), label, "", w))
	}

	return renderFrame(w, m.height, header, rows, m.detailCursor,
		dimmed(cat.Packages[m.detailCursor].Description), dimmed(detailStatus))
}

// viewHelp renders the ? overlay: the only rounded frame of the redesign
// (§3.5), listing the keys of the current screen.
func (m Model) viewHelp() string {
	w := m.frameWidth()

	lines := append([]string{fgStyle.Render("Keys")}, helpKeys(m.state)...)
	inner := w - 4 // border + padding
	if inner < 8 {
		inner = 8
	}
	content := make([]string, len(lines))
	for i, line := range lines {
		content[i] = truncate(line, inner)
	}

	return helpFrameStyle.Width(inner).Render(strings.Join(content, "\n"))
}

// helpKeys lists the keys of the given screen, one meaning per key (D5).
func helpKeys(s state) []string {
	common := []string{
		"  up/down · j/k         move",
		"  ctrl+c                hard quit",
		"  ?                     close help",
	}
	if s == stateDetail {
		return append([]string{
			"  space                 toggle package",
			"  esc · h · backspace   back to categories",
		}, common...)
	}
	return append([]string{
		"  space                 toggle category",
		"  enter                 open packages",
		"  y                     install",
		"  q                     quit",
	}, common...)
}

// Result returns the menu selections, or nil if the user hasn't confirmed.
func (m Model) Result() *Result { return m.result }

func dimmed(s string) string {
	return lipgloss.NewStyle().Foreground(dim).Render(s)
}

// frameWidth is the shared width for the current terminal. The direction A
// frame has no container padding: rules span the full terminal width.
func (m Model) frameWidth() int {
	if m.width <= 0 {
		return 80
	}
	if m.width < 20 {
		return 20
	}
	return m.width
}

// headerLine renders one header line: left content, right-aligned fact
// ending at the last column. The left part is truncated (never wrapped)
// when the two do not fit together.
func headerLine(left, right string, w int) string {
	lw, rw := lipgloss.Width(left), lipgloss.Width(right)
	if lw+rw <= w {
		return left + strings.Repeat(" ", w-lw-rw) + right
	}
	if avail := w - rw - 1; avail >= 1 {
		return truncate(left, avail) + " " + right
	}
	return truncate(left, w)
}

// rule renders a full-width ─ rule in the rule role (§3.5).
func rule(width int) string {
	if width < 1 {
		width = 1
	}
	return lipgloss.NewStyle().
		Foreground(subtle).
		Render(strings.Repeat("─", width))
}

// renderFrame assembles the fixed chrome and the windowed list: header,
// rule, rows, rule, description, rule, status. The description is always
// present and exactly one line, so the frame height depends only on the
// list window, never on the cursor position (S6).
func renderFrame(w, h int, header string, rows []string, cursorRow int, desc, status string) string {
	viewport := h - chromeLines
	if viewport < 1 {
		viewport = 1
	}

	var b strings.Builder
	b.WriteString(header)
	b.WriteString("\n")
	b.WriteString(rule(w))
	b.WriteString("\n")
	b.WriteString(strings.Join(windowRows(rows, cursorRow, viewport), "\n"))
	b.WriteString("\n")
	b.WriteString(rule(w))
	b.WriteString("\n")
	b.WriteString(" " + truncate(desc, w-1))
	b.WriteString("\n")
	b.WriteString(rule(w))
	b.WriteString("\n")
	b.WriteString(" " + truncate(status, w-1))
	return b.String()
}

// listRow renders one row per the §3.6 row rule: cursor slot, one state
// glyph, the label, and an optional right-aligned value ending at the last
// column. The label is truncated with …, never wrapped.
func listRow(cursor bool, glyph, label, right string, w int) string {
	prefix := "   " // one-cell margin + empty cursor slot
	if cursor {
		prefix = " " + pointer() + " "
	}

	rw := 0
	if right != "" {
		rw = lipgloss.Width(right)
	}
	avail := w - lipgloss.Width(prefix) - 2 - rw // 2 = glyph + space
	if avail < 1 {
		avail = 1
	}

	row := prefix + glyph + " " + truncate(label, avail)
	if right != "" {
		if pad := w - lipgloss.Width(row) - rw; pad > 0 {
			row += strings.Repeat(" ", pad)
		}
		row += right
	}
	return row
}

// stateGlyph renders the tri-state marker: ☑ all selected, ☐ none, ◐
// some (the warn role, owner decision D2).
func stateGlyph(on, total int) string {
	switch {
	case total == 0 || on == 0:
		return crossStyle.Render("☐")
	case on == total:
		return checkStyle.Render("☑")
	default:
		return partialStyle.Render("◐")
	}
}

// categoryCounts returns how many of the category's packages are selected
// and the total, for the right-aligned n/m count.
func categoryCounts(cat Category) (on, total int) {
	total = len(cat.Packages)
	for _, pkg := range cat.Packages {
		if pkg.Selected {
			on++
		}
	}
	return on, total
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

// windowRows returns the visible slice of rows, scrolling so that the cursor
// row always stays inside the viewport.
func windowRows(rows []string, cursorRow, viewport int) []string {
	if len(rows) == 0 {
		return nil
	}
	if viewport > len(rows) {
		viewport = len(rows)
	}
	if viewport < 1 {
		viewport = 1
	}
	offset := 0
	if cursorRow >= offset+viewport {
		offset = cursorRow - viewport + 1
	}
	if cursorRow < offset {
		offset = cursorRow
	}
	if max := len(rows) - viewport; offset > max {
		offset = max
	}
	if offset < 0 {
		offset = 0
	}
	return rows[offset : offset+viewport]
}

func accentStyle() lipgloss.Style {
	return lipgloss.NewStyle().Foreground(accent)
}
