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
	case "ctrl+c", "esc":
		// Cancel = empty result
		m.result = &Result{}
		m.state = stateDone
		return m, tea.Quit

	case "q":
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
		// Enter detail view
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
	return m, nil
}

func (m *Model) updateDetail(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	cat := &m.categories[m.detailIdx]

	switch msg.String() {
	case "ctrl+c", "esc", "left", "h", "backspace":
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
	switch m.state {
	case stateCategories:
		return m.viewCategories()
	case stateDetail:
		return m.viewDetail()
	default:
		return ""
	}
}

func (m Model) viewCategories() string {
	cw := m.contentWidth()
	inner := boxInnerWidth(cw)

	var above strings.Builder

	// Header. The compact layout drops the box's vertical padding and the
	// static core-system note so the five default categories still fit on a
	// 24-row terminal instead of scrolling.
	if m.compact() {
		above.WriteString(compactBorderStyle.Width(cw - 2).Render(
			m.wordmark() + "\n" +
				truncate(dimmed("Arch Linux • Hyprland • Tokyo Night"), inner),
		))
		above.WriteString("\n")
	} else {
		above.WriteString(borderStyle.Width(cw - 2).Render(
			m.wordmark() + "\n" +
				truncate(subtitleStyle.Render("Arch Linux • Hyprland • Tokyo Night"), inner),
		))
		above.WriteString("\n\n")

		// Core system note
		above.WriteString(sectionStyle.Render("Core System (always installed)"))
		above.WriteString("\n")
		above.WriteString(truncate(dimmed("  zsh  stow  git  base-devel  fonts  icons  moonarch-themes"), cw))
		above.WriteString("\n\n")
	}
	above.WriteString(divider("─", cw))

	// Category list rows
	rows := make([]string, 0, len(m.categories)+1)
	cursorRow := 0
	for i, cat := range m.categories {
		cursor := "  "
		if m.cursor == i {
			cursor = pointer() + " "
		}

		allOff := true
		allOn := true
		for _, pkg := range cat.Packages {
			if pkg.Selected {
				allOff = false
			} else {
				allOn = false
			}
		}

		var check string
		if allOn {
			check = checkStyle.Render("☑")
		} else if allOff {
			check = crossStyle.Render("☐")
		} else {
			// Partial selection is the warn role, not ok: the spinner
			// reading comes from the green (owner decision D2).
			check = partialStyle.Render("◐")
		}

		title := cat.Title
		if m.cursor == i {
			title = cursorStyle.Render(title)
		}

		var row strings.Builder
		fmt.Fprintf(&row, "%s%s %s", cursor, check, title)

		// No per-row expand icon (owner decision D1): expansion is conveyed
		// by the status-line verb and indentation.
		rows = append(rows, truncate(row.String(), cw))

		// Show description for cursor item
		if m.cursor == i {
			cursorRow = len(rows) - 1
			rows = append(rows, truncate(categoryDescStyle.Render(cat.Description), cw))
		}
	}

	// Footer actions
	var below strings.Builder
	below.WriteString("\n")
	below.WriteString(divider("─", cw))
	below.WriteString("\n\n")
	selectedCount := len(SelectedGroups(m.categories))
	below.WriteString(fmt.Sprintf("  Groups selected: %d/%d\n", selectedCount, len(m.categories)))
	below.WriteString(helpStyle.Render(truncate("  ↑↓ navigate   space toggle   enter details   y confirm   esc quit", cw)))

	viewport := viewportFor(m.height, above.String(), below.String())
	body := layoutBody(above.String(), rows, cursorRow, viewport, below.String())
	return containerStyle.Render(body)
}

func (m Model) viewDetail() string {
	cat := m.categories[m.detailIdx]
	cw := m.contentWidth()
	inner := boxInnerWidth(cw)

	// Header
	var above strings.Builder
	above.WriteString(borderStyle.Width(cw - 2).Render(
		truncate(detailTitleStyle.Render(cat.Title), inner) + "\n" +
			truncate(dimmed(cat.Description), inner),
	))

	// Package list rows
	rows := make([]string, 0, len(cat.Packages)+1)
	cursorRow := 0
	for i, pkg := range cat.Packages {
		cursor := "  "
		if m.detailCursor == i {
			cursor = pointer() + " "
		}

		check := checkbox(pkg.Selected)

		name := pkg.Name
		if m.detailCursor == i {
			name = cursorStyle.Render(name)
		}

		var row strings.Builder
		fmt.Fprintf(&row, "%s%s %s", cursor, check, name)

		rows = append(rows, truncate(row.String(), cw))

		if m.detailCursor == i {
			cursorRow = len(rows) - 1
			rows = append(rows, truncate(packageDescStyle.Render(pkg.Description), cw))
		}
	}

	var below strings.Builder
	below.WriteString("\n")
	below.WriteString(divider("─", cw))
	below.WriteString("\n\n")
	below.WriteString(helpStyle.Render(truncate("  ↑↓ navigate   space toggle   esc/h back", cw)))

	viewport := viewportFor(m.height, above.String(), below.String())
	body := layoutBody(above.String(), rows, cursorRow, viewport, below.String())
	return containerStyle.Render(body)
}

// Result returns the menu selections, or nil if the user hasn't confirmed.
func (m Model) Result() *Result { return m.result }

func dimmed(s string) string {
	return lipgloss.NewStyle().Foreground(dim).Render(s)
}

// contentWidth is the shared content width for the current terminal,
// excluding the container's horizontal padding of two cells per side.
func (m Model) contentWidth() int {
	if m.width <= 0 {
		return 76
	}
	w := m.width - 4
	if w < 20 {
		w = 20
	}
	return w
}

// boxInnerWidth is the text area inside the bordered header for a given
// content width (border: 2 cells, horizontal padding: 4 cells).
func boxInnerWidth(cw int) int {
	inner := cw - 6
	if inner < 8 {
		inner = 8
	}
	return inner
}

// collapseWordmark reports whether the wordmark must collapse to a single
// MOONARCH line.
func (m Model) collapseWordmark() bool {
	return m.width < 100 || m.height < 30
}

// compact reports whether the categories view must use the reduced chrome
// (single-line wordmark, no vertical box padding, no static core-system note).
func (m Model) compact() bool {
	return m.collapseWordmark()
}

// wordmark renders the adaptive title: full block art on wide, tall
// terminals, a single MOONARCH line otherwise.
func (m Model) wordmark() string {
	if m.collapseWordmark() {
		return accentStyle().Render("MOONARCH")
	}
	return banner()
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

// viewportFor returns how many list rows fit between the fixed header and
// footer blocks for the current terminal height (two cells join the blocks
// to the list).
func viewportFor(height int, above, below string) int {
	v := height - lipgloss.Height(above) - lipgloss.Height(below) - 2
	if v < 1 {
		v = 1
	}
	return v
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

// layoutBody assembles the fixed header block, the visible list window and
// the fixed footer block.
func layoutBody(above string, rows []string, cursorRow, viewport int, below string) string {
	var b strings.Builder
	b.WriteString(above)
	b.WriteString("\n\n")
	b.WriteString(strings.Join(windowRows(rows, cursorRow, viewport), "\n"))
	b.WriteString(below)
	return b.String()
}

func divider(char string, width int) string {
	return lipgloss.NewStyle().
		Foreground(subtle).
		Render(strings.Repeat(char, width))
}

func banner() string {
	return accentStyle().Render(
		"███╗   ███╗ ██████╗  ██████╗ ███╗   ██╗ █████╗ ██████╗  ██████╗██╗  ██╗\n" +
			"████╗ ████║██╔═══██╗██╔═══██╗████╗  ██║██╔══██╗██╔══██╗██╔════╝██║  ██║\n" +
			"██╔████╔██║██║   ██║██║   ██║██╔██╗ ██║███████║██████╔╝██║     ███████║\n" +
			"██║╚██╔╝██║██║   ██║██║   ██║██║╚██╗██║██╔══██║██╔══██╗██║     ██╔══██║\n" +
			"██║ ╚═╝ ██║╚██████╔╝╚██████╔╝██║ ╚████║██║  ██║██║  ██║╚██████╗██║  ██║\n" +
			"╚═╝     ╚═╝ ╚═════╝  ╚═════╝ ╚═╝  ╚═══╝╚═╝  ╚═╝╚═╝  ╚═╝ ╚═════╝╚═╝  ╚═╝",
	)
}

func accentStyle() lipgloss.Style {
	return lipgloss.NewStyle().Foreground(accent)
}
