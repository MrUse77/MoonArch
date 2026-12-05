package menu

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

var (
	widths  = []int{40, 60, 80, 100, 140, 200}
	heights = []int{24, 30, 50}
)

func stripANSI(s string) string { return ansi.Strip(s) }

func keyPress(s string) tea.KeyMsg {
	switch s {
	case "up":
		return tea.KeyMsg{Type: tea.KeyUp}
	case "down":
		return tea.KeyMsg{Type: tea.KeyDown}
	case "space":
		return tea.KeyMsg{Type: tea.KeySpace}
	case "enter":
		return tea.KeyMsg{Type: tea.KeyEnter}
	case "esc":
		return tea.KeyMsg{Type: tea.KeyEsc}
	case "backspace":
		return tea.KeyMsg{Type: tea.KeyBackspace}
	default:
		return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}
	}
}

// feed builds a model, applies the window size and presses the given keys in
// order, returning the final model.
func feed(t *testing.T, cats []Category, w, h int, keys ...string) Model {
	t.Helper()
	var m tea.Model = New(cats)
	m, _ = m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	for _, k := range keys {
		m, _ = m.Update(keyPress(k))
	}
	final, ok := m.(Model)
	if !ok {
		p, ok := m.(*Model)
		if !ok {
			t.Fatalf("Update returned %T, want menu.Model", m)
		}
		final = *p
	}
	return final
}

func lineCount(s string) int {
	if s == "" {
		return 0
	}
	return strings.Count(strings.TrimRight(s, "\n"), "\n") + 1
}

func manyCategories(n int) []Category {
	cats := make([]Category, n)
	for i := range cats {
		cats[i] = Category{
			Key:         fmt.Sprintf("group-%d", i),
			Title:       fmt.Sprintf("Category %02d", i),
			Description: fmt.Sprintf("Description for category %02d.", i),
			Packages:    []Package{{Name: fmt.Sprintf("pkg-%d", i), Description: "pkg", Selected: true}},
		}
	}
	return cats
}

// S1 — for every tested terminal size, no rendered line of the categories
// view or the detail view exceeds the terminal width (ANSI stripped).
func TestS1LinesFitWidth(t *testing.T) {
	for _, w := range widths {
		for _, h := range heights {
			views := []struct{ name, out string }{
				{"categories", feed(t, DefaultCategories(), w, h).View()},
				{"detail", feed(t, DefaultCategories(), w, h, "enter").View()},
			}
			for _, v := range views {
				for i, line := range strings.Split(v.out, "\n") {
					if lw := lipgloss.Width(stripANSI(line)); lw > w {
						t.Errorf("%dx%d %s line %d: width %d > %d: %q",
							w, h, v.name, i, lw, w, stripANSI(line))
					}
				}
			}
		}
	}
}

// S2 — at height 24 the categories frame fits the screen and the list
// scrolls with the cursor row visible and the help footer rendered.
func TestS2FrameFitsHeight24(t *testing.T) {
	out := stripANSI(feed(t, DefaultCategories(), 80, 24).View())
	if got := lineCount(out); got > 24 {
		t.Errorf("categories frame at height 24: %d lines > 24", got)
	}
	if !strings.Contains(out, "↑↓ navigate") {
		t.Error("help footer missing at height 24")
	}
	if !strings.Contains(out, "Groups selected: 5/5") {
		t.Error("groups footer missing at height 24")
	}
}

func TestS2ListScrollsKeepingCursor(t *testing.T) {
	m := feed(t, manyCategories(12), 80, 24,
		"down", "down", "down", "down", "down", "down",
		"down", "down", "down", "down", "down")
	out := stripANSI(m.View())
	if got := lineCount(out); got > 24 {
		t.Errorf("scrolled frame at height 24: %d lines > 24", got)
	}
	if !strings.Contains(out, "Category 11") {
		t.Error("cursor row (Category 11) not visible after scrolling")
	}
	if strings.Contains(out, "Category 00") {
		t.Error("top of the list still visible; the list did not scroll")
	}
	if !strings.Contains(out, "↑↓ navigate") {
		t.Error("help footer missing after scrolling")
	}
}

// S3 — narrow or short terminals collapse the wordmark to MOONARCH; wide
// and tall terminals keep the 8-row block art.
func TestS2bAllDefaultCategoriesVisibleAt80x24(t *testing.T) {
	m := feed(t, DefaultCategories(), 80, 24)
	view := stripANSI(m.View())

	for _, cat := range DefaultCategories() {
		if !strings.Contains(view, cat.Title) {
			t.Errorf("80x24 hides category %q: the default menu must show all five without scrolling", cat.Title)
		}
	}

	if got := lineCount(m.View()); got > 24 {
		t.Fatalf("80x24 frame is %d lines, want at most 24", got)
	}
}

func TestS6bHelpFooterSurvivesNarrowWidths(t *testing.T) {
	for _, width := range []int{40, 60, 80} {
		categories := stripANSI(feed(t, DefaultCategories(), width, 24).View())
		if !strings.Contains(categories, "navigate") {
			t.Errorf("%dx24 categories view lost its help footer: %q", width, categories)
		}

		m := feed(t, DefaultCategories(), width, 24, "enter")
		detail := stripANSI(m.View())
		if !strings.Contains(detail, "navigate") {
			t.Errorf("%dx24 detail view lost its help footer: %q", width, detail)
		}
	}
}

func TestS3AdaptiveWordmark(t *testing.T) {
	cases := []struct {
		w, h      int
		collapsed bool
	}{
		{40, 24, true}, {40, 50, true}, {60, 50, true}, {80, 24, true},
		{99, 30, true}, {100, 24, true}, {200, 24, true},
		{100, 30, false}, {140, 50, false}, {200, 50, false},
	}
	for _, tc := range cases {
		out := stripANSI(feed(t, DefaultCategories(), tc.w, tc.h).View())
		if tc.collapsed {
			if !strings.Contains(out, "MOONARCH") {
				t.Errorf("%dx%d: want collapsed MOONARCH wordmark", tc.w, tc.h)
			}
			if strings.Contains(out, "█") {
				t.Errorf("%dx%d: block art should be collapsed", tc.w, tc.h)
			}
		} else if !strings.Contains(out, "███") {
			t.Errorf("%dx%d: want full block art wordmark", tc.w, tc.h)
		}
	}
}

// S4 — long descriptions, titles and package rows are truncated with …
// instead of wrapping or breaking the frame.
func TestS4TruncatesOverflowingContent(t *testing.T) {
	cats := []Category{{
		Key:         "big",
		Title:       "An extremely long category title that cannot possibly fit inside a forty column terminal window",
		Description: "A very long description line that is far wider than the available content area and must be cut",
		Packages: []Package{{
			Name:        "a-very-long-package-name-that-overflows",
			Description: "A package description that goes on and on well past the width of a narrow terminal",
			Selected:    true,
		}},
	}}

	categoriesOut := stripANSI(feed(t, cats, 40, 50).View())
	if !strings.Contains(categoriesOut, "…") {
		t.Error("categories view: long content not truncated with …")
	}
	if !strings.Contains(categoriesOut, "An extremely long") {
		t.Error("categories view: long title dropped instead of truncated")
	}

	detailOut := stripANSI(feed(t, cats, 40, 50, "enter").View())
	if !strings.Contains(detailOut, "…") {
		t.Error("detail view: long content not truncated with …")
	}
	if !strings.Contains(detailOut, "a-very-lon") {
		t.Error("detail view: long package name dropped instead of truncated")
	}
}

// S5 — the ─ dividers and the bordered header share one content width.
func TestS5SharedContentWidth(t *testing.T) {
	for _, name := range []string{"categories", "detail"} {
		var out string
		if name == "categories" {
			out = feed(t, DefaultCategories(), 80, 50).View()
		} else {
			out = feed(t, DefaultCategories(), 80, 50, "enter").View()
		}
		divLen, boxLen := 0, 0
		for _, line := range strings.Split(out, "\n") {
			trimmed := strings.TrimSpace(stripANSI(line))
			if trimmed == "" {
				continue
			}
			switch {
			case strings.Trim(trimmed, "─") == "":
				divLen = utf8.RuneCountInString(trimmed)
			case strings.HasPrefix(trimmed, "╭") && strings.HasSuffix(trimmed, "╮"):
				boxLen = utf8.RuneCountInString(trimmed)
			}
		}
		if divLen == 0 || boxLen == 0 {
			t.Fatalf("%s view: missing divider or bordered header", name)
		}
		if divLen != boxLen {
			t.Errorf("%s view: divider width %d != header box width %d", name, divLen, boxLen)
		}
	}
}

// S6 — keys, glyphs, the groups counter and the help footers stay as they are.
func TestS6PreservedBehavior(t *testing.T) {
	out := stripANSI(feed(t, DefaultCategories(), 80, 50).View())
	if !strings.Contains(out, "☑") || !strings.Contains(out, "◐") {
		t.Error("want ☑ and ◐ glyphs in categories view")
	}
	if !strings.Contains(out, "Groups selected: 5/5") {
		t.Error("want 'Groups selected: 5/5' in categories view")
	}

	// space toggles the whole category twice: Dev (cursor 1) is partially
	// selected, so two toggles turn it fully off.
	toggled := stripANSI(feed(t, DefaultCategories(), 80, 50, "down", "space", "space").View())
	if !strings.Contains(toggled, "☐") {
		t.Error("want ☐ after toggling a category off")
	}
	if !strings.Contains(toggled, "Groups selected: 4/5") {
		t.Error("want 'Groups selected: 4/5' after deselecting Dev")
	}

	// Cursor movement keys.
	if m := feed(t, DefaultCategories(), 80, 50, "down", "down"); m.cursor != 2 {
		t.Errorf("down/j: cursor = %d, want 2", m.cursor)
	}
	if m := feed(t, DefaultCategories(), 80, 50, "down", "down", "up"); m.cursor != 1 {
		t.Errorf("up/k: cursor = %d, want 1", m.cursor)
	}

	// enter / esc / h / backspace navigation.
	if m := feed(t, DefaultCategories(), 80, 50, "enter"); m.state != stateDetail {
		t.Error("enter: want detail view")
	}
	if m := feed(t, DefaultCategories(), 80, 50, "enter", "esc"); m.state != stateCategories {
		t.Error("esc: want categories view")
	}
	if m := feed(t, DefaultCategories(), 80, 50, "enter", "h"); m.state != stateCategories {
		t.Error("h: want categories view")
	}
	if m := feed(t, DefaultCategories(), 80, 50, "enter", "backspace"); m.state != stateCategories {
		t.Error("backspace: want categories view")
	}

	// y confirms; esc cancels with an empty result.
	confirmed := feed(t, DefaultCategories(), 80, 50, "y")
	if confirmed.result == nil || len(confirmed.result.Groups) != 5 {
		t.Errorf("y: want 5 selected groups, got %+v", confirmed.result)
	}
	canceled := feed(t, DefaultCategories(), 80, 50, "esc")
	if canceled.result == nil || len(canceled.result.Groups) != 0 {
		t.Error("esc: want empty cancel result")
	}

	// Help footers.
	if out := stripANSI(feed(t, DefaultCategories(), 80, 50, "enter").View()); !strings.Contains(out, "esc/h back") {
		t.Error("detail view: help footer missing")
	}
}
