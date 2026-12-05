package menu

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"
)

// TestMain keeps every test off the real $HOME: the themes root points at a
// directory that does not exist, so all tests run against the embedded
// Tokyo Night fallback unless a test overrides the root itself.
func TestMain(m *testing.M) {
	os.Setenv("MOONARCH_THEMES_ROOT", filepath.Join(os.TempDir(), "moonarch-cli-test-themes-root-missing"))
	code := m.Run()
	os.Unsetenv("MOONARCH_THEMES_ROOT")
	os.Exit(code)
}

// reloadPalette forces the palette to be re-read from MOONARCH_THEMES_ROOT
// and the styles rebuilt on the next ensurePalette call. Tests only.
func reloadPalette() {
	paletteMu.Lock()
	defer paletteMu.Unlock()
	paletteLoaded.Store(false)
	loadPalette()
}

// withProfile forces a lipgloss colour profile for the test and restores
// the previous one afterwards, so degradation can be observed without a TTY.
func withProfile(t *testing.T, p termenv.Profile) {
	t.Helper()
	prev := lipgloss.DefaultRenderer().ColorProfile()
	lipgloss.SetColorProfile(p)
	t.Cleanup(func() { lipgloss.SetColorProfile(prev) })
}

// withThemeRoot points MOONARCH_THEMES_ROOT at root for the test and forces
// the palette to reload. The reload cleanup is registered before Setenv so
// teardown runs env-restore first and the reload last, leaving later tests
// on the TestMain fallback root.
func withThemeRoot(t *testing.T, root string) {
	t.Helper()
	t.Cleanup(reloadPalette)
	t.Setenv("MOONARCH_THEMES_ROOT", root)
	reloadPalette()
}

// fixtureThemeJSON is a contract-complete quickshell.json (13 tokens,
// version 1) whose accent is deliberately #ff00ff so its truecolor
// rendering (38;2;255;0;255) is unmistakable.
const fixtureThemeJSON = `{"version":1,"bg":"#1a1b26","bgDeep":"#11121a","surface":"#24283b","surfaceBright":"#292e42","text":"#c0caf5","textDim":"#707692","accent":"#ff00ff","urgent":"#f7768e","success":"#9ece6a","warning":"#e0af68","purple":"#bb9af7","cyan":"#7dcfff","gray":"#414868"}`

// writeThemeBundle creates a minimal theme bundle under root with the given
// quickshell.json and a relative current symlink, mirroring the layout the
// theme contract describes (root/<id>/ + root/current -> <id>).
func writeThemeBundle(t *testing.T, root, quickshell string) {
	t.Helper()
	dir := filepath.Join(root, "fixture")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "quickshell.json"), []byte(quickshell), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("fixture", filepath.Join(root, "current")); err != nil {
		t.Fatal(err)
	}
}

// menuLegacyGhostty is a complete legacy ghostty.conf (no quickshell.json
// in the bundle) whose palette 4 accent is #ff00ff — deliberately not
// Tokyo Night — so its truecolor form (38;2;255;0;255) is unmistakable.
const menuLegacyGhostty = `theme = Legacy Test
palette = 0=#101010
palette = 1=#aa0000
palette = 2=#00aa00
palette = 3=#aa5500
palette = 4=#ff00ff
palette = 5=#aa00aa
palette = 6=#00aaaa
palette = 7=#aaaaaa
palette = 8=#555555
palette = 9=#ff5555
palette = 10=#55ff55
palette = 11=#ffff55
palette = 12=#5555ff
palette = 13=#ff55ff
palette = 14=#55ffff
palette = 15=#eeeeee
background = #101010
foreground = #eeeeee
`

// writeMenuLegacyBundle creates a pre-1.0 bundle under root (ghostty.conf
// only, relative current symlink).
func writeMenuLegacyBundle(t *testing.T, root, ghostty string) {
	t.Helper()
	dir := filepath.Join(root, "fixture")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ghostty.conf"), []byte(ghostty), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("fixture", filepath.Join(root, "current")); err != nil {
		t.Fatal(err)
	}
}

// S1, tier 2 end to end — with MOONARCH_THEMES_ROOT at a legacy bundle
// without quickshell.json, the menu is coloured from ghostty.conf: accent
// cells render the palette-4 truecolor form, not the embedded fallback.
func TestS1LegacyGhosttyBundleColorsMenu(t *testing.T) {
	root := t.TempDir()
	writeMenuLegacyBundle(t, root, menuLegacyGhostty)
	withThemeRoot(t, root)
	withProfile(t, termenv.TrueColor)

	out := feed(t, DefaultCategories(), 80, 24).View()
	if !strings.Contains(out, "38;2;255;0;255") {
		t.Errorf("legacy ghostty accent: want 38;2;255;0;255 in categories view, got %q", out)
	}
	if strings.Contains(out, "38;2;121;162;247") {
		t.Error("menu is still coloured from the embedded Tokyo Night fallback")
	}
}

// S1 — with MOONARCH_THEMES_ROOT at a fixture bundle whose quickshell.json
// declares accent #ff00ff, accent-styled cells render SGR
// 38;2;255;0;255 under the forced truecolor profile.
func TestS1FixtureThemeAccentTrueColor(t *testing.T) {
	root := t.TempDir()
	writeThemeBundle(t, root, fixtureThemeJSON)
	withThemeRoot(t, root)
	withProfile(t, termenv.TrueColor)

	out := feed(t, DefaultCategories(), 80, 24).View()
	if !strings.Contains(out, "38;2;255;0;255") {
		t.Errorf("fixture accent #ff00ff: want 38;2;255;0;255 in categories view, got %q", out)
	}
}

// S1 — with no themes root present, the embedded Tokyo Night fallback
// applies: accent cells render the #7aa2f7 truecolor form.
func TestS1FallbackAccentTrueColor(t *testing.T) {
	withThemeRoot(t, filepath.Join(t.TempDir(), "missing"))
	withProfile(t, termenv.TrueColor)

	out := feed(t, DefaultCategories(), 80, 24).View()
	// termenv's uint8(f.R*255) truncation renders #7aa2f7 as 121;162;247,
	// one below the nominal 122 red channel; see the report on S1.
	if !strings.Contains(out, "38;2;121;162;247") {
		t.Errorf("fallback accent #7aa2f7: want 38;2;121;162;247 in categories view, got %q", out)
	}
}

// S2 — no rendered line of the menu surfaces paints a background at any
// tested size; the terminal owns its background.
func TestS2NoPaintedBackground(t *testing.T) {
	withProfile(t, termenv.TrueColor)
	for _, size := range [][2]int{{40, 20}, {80, 24}, {120, 40}} {
		views := []struct{ name, out string }{
			{"categories", feed(t, DefaultCategories(), size[0], size[1]).View()},
			{"detail", feed(t, DefaultCategories(), size[0], size[1], "enter").View()},
		}
		for _, v := range views {
			if strings.Contains(v.out, "48;2;") || strings.Contains(v.out, "48;5;") {
				t.Errorf("%dx%d %s paints a background", size[0], size[1], v.name)
			}
		}
	}
}

// S3 — with the profile forced to ANSI-256 and to ANSI-16, no truecolor
// sequence escapes, each profile still emits its own colour form, and no
// line exceeds 80 columns.
func TestS3NoTruecolorUnderDegradedProfiles(t *testing.T) {
	for _, p := range []termenv.Profile{termenv.ANSI256, termenv.ANSI} {
		withProfile(t, p)
		out := feed(t, DefaultCategories(), 80, 24).View()
		if strings.Contains(out, "38;2;") {
			t.Errorf("profile %v: truecolor sequence escaped", p)
		}
		switch p {
		case termenv.ANSI256:
			if !strings.Contains(out, "38;5;") {
				t.Errorf("profile %v: want a 256-colour sequence, got %q", p, out)
			}
		case termenv.ANSI:
			if strings.Contains(out, "38;5;") {
				t.Errorf("profile %v: 256-colour sequence escaped", p)
			}
			if !regexp.MustCompile(`\x1b\[(3|9)[0-7]m`).MatchString(out) {
				t.Errorf("profile %v: want a 16-colour SGR sequence, got %q", p, out)
			}
		}
		for i, line := range strings.Split(out, "\n") {
			if lw := lipgloss.Width(stripANSI(line)); lw > 80 {
				t.Errorf("profile %v: line %d width %d > 80: %q", p, i, lw, stripANSI(line))
			}
		}
	}
}

// S4/D1 — the identical per-row ▶ is gone everywhere, → never renders on
// the menu screens, and the cursor › renders exactly once per screen.
func TestS4RowGlyphsCleanedUp(t *testing.T) {
	categories := stripANSI(feed(t, DefaultCategories(), 80, 24).View())
	if strings.Contains(categories, "▶") {
		t.Error("categories view still renders the per-row ▶")
	}
	if strings.Contains(categories, "→") {
		t.Error("categories view renders →")
	}
	if got := strings.Count(categories, "›"); got != 1 {
		t.Errorf("categories view renders › %d times, want exactly 1", got)
	}

	detail := stripANSI(feed(t, DefaultCategories(), 80, 24, "enter").View())
	if strings.Contains(detail, "▶") {
		t.Error("detail view still renders the per-row ▶")
	}
	if strings.Contains(detail, "→") {
		t.Error("detail view renders →")
	}
	if got := strings.Count(detail, "›"); got != 1 {
		t.Errorf("detail view renders › %d times, want exactly 1", got)
	}
}

// S4/D2 — the ◐ glyph renders in the warn role, not in the ok colour that
// made it read as a spinner.
func TestS4PartialGlyphUsesWarn(t *testing.T) {
	withProfile(t, termenv.TrueColor)

	out := feed(t, DefaultCategories(), 80, 24).View()
	const warnSeq = "38;2;224;175;104" // Tokyo Night warning #e0af68
	const okSeq = "38;2;158;206;105"   // Tokyo Night success #9ece6a (termenv truncates 106 → 105)
	found := false
	for _, line := range strings.Split(out, "\n") {
		if !strings.Contains(stripANSI(line), "◐") {
			continue
		}
		found = true
		if !strings.Contains(line, warnSeq) {
			t.Errorf("◐ row not rendered with the warn colour: %q", line)
		}
		if strings.Contains(line, okSeq) {
			t.Errorf("◐ row still rendered with the ok colour: %q", line)
		}
	}
	if !found {
		t.Fatal("no partially selected row (◐) rendered; Development Tools is 6/8 by default")
	}
}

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
	case "ctrl+c":
		return tea.KeyMsg{Type: tea.KeyCtrlC}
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
// scrolls with the cursor row visible and the status line rendered.
func TestS2FrameFitsHeight24(t *testing.T) {
	out := stripANSI(feed(t, DefaultCategories(), 80, 24).View())
	if got := lineCount(out); got > 24 {
		t.Errorf("categories frame at height 24: %d lines > 24", got)
	}
	if !strings.Contains(out, "space toggle") {
		t.Error("status line missing at height 24")
	}
	if !strings.Contains(out, "Groups selected: 5/5") {
		t.Error("groups counter missing at height 24")
	}
}

func TestS2ListScrollsKeepingCursor(t *testing.T) {
	// The fixed chrome (header, three rules, description, status) costs six
	// lines, so the 80x24 viewport shows 18 rows: 24 categories overflow it.
	keys := make([]string, 23)
	for i := range keys {
		keys[i] = "down"
	}
	m := feed(t, manyCategories(24), 80, 24, keys...)
	out := stripANSI(m.View())
	if got := lineCount(m.View()); got > 24 {
		t.Errorf("scrolled frame at height 24: %d lines > 24", got)
	}
	if !strings.Contains(out, "Category 23") {
		t.Error("cursor row (Category 23) not visible after scrolling")
	}
	if strings.Contains(out, "Category 00") {
		t.Error("top of the list still visible; the list did not scroll")
	}
	if !strings.Contains(out, "space toggle") {
		t.Error("status line missing after scrolling")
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

// S17/S6b — the status line survives narrow widths, truncated if needed.
func TestS6bHelpFooterSurvivesNarrowWidths(t *testing.T) {
	for _, width := range []int{40, 60, 80} {
		categories := stripANSI(feed(t, DefaultCategories(), width, 24).View())
		if !strings.Contains(categories, "space toggle") {
			t.Errorf("%dx24 categories view lost its status line: %q", width, categories)
		}

		m := feed(t, DefaultCategories(), width, 24, "enter")
		detail := stripANSI(m.View())
		if !strings.Contains(detail, "space toggle") {
			t.Errorf("%dx24 detail view lost its status line: %q", width, detail)
		}
	}
}

// S3, rewritten for direction A — the block-art banner and the bordered
// header box are gone at every size: the header is one line starting with
// the MOONARCH wordmark, and on wide terminals it carries the full context.
func TestS3HeaderWordmarkDirectionA(t *testing.T) {
	for _, tc := range []struct{ w, h int }{
		{40, 24}, {40, 50}, {60, 50}, {80, 24},
		{99, 30}, {100, 24}, {100, 30}, {140, 50}, {200, 50},
	} {
		out := stripANSI(feed(t, DefaultCategories(), tc.w, tc.h).View())
		if !strings.Contains(out, "MOONARCH") {
			t.Errorf("%dx%d: wordmark MOONARCH missing from the header", tc.w, tc.h)
		}
		if strings.Contains(out, "█") {
			t.Errorf("%dx%d: block-art banner still renders", tc.w, tc.h)
		}
		if strings.Contains(out, "╭") || strings.Contains(out, "╰") {
			t.Errorf("%dx%d: bordered header box still renders", tc.w, tc.h)
		}
		if tc.w >= 80 && !strings.Contains(out, "Arch Linux · Hyprland · Tokyo Night") {
			t.Errorf("%dx%d: header context missing", tc.w, tc.h)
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

// S5/§3.5 — the header box is gone: exactly three full-width ─ rules per
// screen (below the header, below the list, below the description) and no
// rounded frame outside the ? help overlay.
func TestS5RulesFullWidth(t *testing.T) {
	for _, w := range []int{40, 80, 120} {
		for _, name := range []string{"categories", "detail"} {
			var out string
			if name == "categories" {
				out = feed(t, DefaultCategories(), w, 50).View()
			} else {
				out = feed(t, DefaultCategories(), w, 50, "enter").View()
			}
			rules := 0
			for i, line := range strings.Split(out, "\n") {
				s := stripANSI(line)
				if s == "" || strings.Trim(s, "─") != "" {
					if strings.Contains(s, "╭") || strings.Contains(s, "╰") {
						t.Errorf("%dx%d %s line %d: rounded frame outside the help overlay: %q", w, 50, name, i, s)
					}
					continue
				}
				rules++
				if got := utf8.RuneCountInString(s); got != w {
					t.Errorf("%dx%d %s line %d: rule is %d cells, want exactly the terminal width %d", w, 50, name, i, got, w)
				}
			}
			if rules != 3 {
				t.Errorf("%dx%d %s: %d rules, want exactly 3", w, 50, name, rules)
			}
		}
	}
}

// S8/D5 — one meaning per key: space toggles, enter opens, esc/h/backspace
// go back, y confirms, q quits at categories, ctrl+c hard-quits anywhere,
// and esc no longer quits at categories.
func TestS8KeySemanticsDirectionA(t *testing.T) {
	// Glyphs and the counter stay.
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

	// enter opens the detail; esc/h/backspace go back.
	if m := feed(t, DefaultCategories(), 80, 50, "enter"); m.state != stateDetail {
		t.Error("enter: want detail view")
	}
	for _, k := range []string{"esc", "h", "backspace"} {
		if m := feed(t, DefaultCategories(), 80, 50, "enter", k); m.state != stateCategories {
			t.Errorf("%s from detail: want categories view", k)
		}
	}

	// y confirms.
	confirmed := feed(t, DefaultCategories(), 80, 50, "y")
	if confirmed.result == nil || len(confirmed.result.Groups) != 5 {
		t.Errorf("y: want 5 selected groups, got %+v", confirmed.result)
	}

	// q quits at the categories screen with an empty (cancel) result.
	q := feed(t, DefaultCategories(), 80, 50, "q")
	if q.state != stateDone || q.result == nil || len(q.result.Groups) != 0 {
		t.Errorf("q: want quit with empty result, got state %v result %+v", q.state, q.result)
	}

	// esc at categories is no longer a quit (D5): the state is unchanged and
	// no result is produced.
	esc := feed(t, DefaultCategories(), 80, 50, "esc")
	if esc.state != stateCategories || esc.result != nil {
		t.Errorf("esc at categories: want a no-op, got state %v result %+v", esc.state, esc.result)
	}

	// ctrl+c hard-quits from both screens with an empty result.
	for _, keys := range [][]string{{"ctrl+c"}, {"enter", "ctrl+c"}} {
		m := feed(t, DefaultCategories(), 80, 50, keys...)
		if m.state != stateDone || m.result == nil || len(m.result.Groups) != 0 {
			t.Errorf("ctrl+c after %v: want quit with empty result, got state %v result %+v", keys, m.state, m.result)
		}
	}
}

// S7 — exactly one header line with the groups counter and exactly one
// status line per interactive screen.
func TestS7OneHeaderOneStatus(t *testing.T) {
	cats := stripANSI(feed(t, DefaultCategories(), 80, 24).View())
	if got := strings.Count(cats, "Groups selected: 5/5"); got != 1 {
		t.Errorf("categories: 'Groups selected: 5/5' renders %d times, want exactly 1", got)
	}
	if got := strings.Count(cats, "space toggle · enter open · y install · q quit · ? help"); got != 1 {
		t.Errorf("categories: status line renders %d times, want exactly 1", got)
	}

	detail := stripANSI(feed(t, DefaultCategories(), 80, 24, "enter").View())
	if got := strings.Count(detail, "space toggle · esc back · ? help"); got != 1 {
		t.Errorf("detail: status line renders %d times, want exactly 1", got)
	}
}

// T2 — the direction A acceptance shape at 80x24 (§4, direction A mockup):
// header + rule, five rows with right-aligned real counts, rule, description
// block, rule, status line.
func TestT2MockupShapeAt80x24(t *testing.T) {
	out := stripANSI(feed(t, DefaultCategories(), 80, 24).View())
	lines := strings.Split(out, "\n")
	if got := len(lines); got != 11 {
		t.Fatalf("80x24 categories frame is %d lines, want the mockup's 11", got)
	}

	for _, idx := range []int{1, 7, 9} {
		if lines[idx] != strings.Repeat("─", 80) {
			t.Errorf("line %d is not a full-width rule: %q", idx, lines[idx])
		}
	}

	// Header: wordmark + context left, groups counter right-aligned.
	if !strings.HasPrefix(lines[0], "MOONARCH · Arch Linux · Hyprland · Tokyo Night") {
		t.Errorf("header left is not wordmark + context: %q", lines[0])
	}
	if !strings.HasSuffix(lines[0], "Groups selected: 5/5") {
		t.Errorf("header right is not the groups counter: %q", lines[0])
	}

	// Rows: cursor slot, state glyph, title, count right-aligned to column 80.
	wantCounts := []string{"10/10", "6/8", "8/8", "4/4", "2/2"}
	wantTitles := []string{"Hyprland Desktop Environment", "Development Tools", "CLI Utilities", "Theming & Appearance", "Hyprland Plugins (hyprpm)"}
	for i, want := range wantCounts {
		row := lines[2+i]
		if !strings.HasPrefix(row, " ") || !strings.Contains(row, wantTitles[i]) {
			t.Errorf("row %d: want margin + slot + %q, got %q", i, wantTitles[i], row)
		}
		if !strings.HasSuffix(row, want) {
			t.Errorf("row %d: count %q not right-aligned (row %q)", i, want, row)
		}
		if got := utf8.RuneCountInString(row); got != 80 {
			t.Errorf("row %d: %d cells, want 80", i, got)
		}
	}
	if !strings.HasPrefix(lines[2], " › ☑ Hyprland Desktop Environment") {
		t.Errorf("cursor row is not ' › ☑ <title>': %q", lines[2])
	}
	// Non-cursor rows indent by the cursor slot. Development Tools is 6/8,
	// so under D2 it renders ◐ where the mockup printed ☑.
	wantGlyphs := []string{"◐", "☑", "☑", "☑"}
	for i, want := range wantGlyphs {
		if !strings.HasPrefix(lines[3+i], "   "+want) {
			t.Errorf("row %d: non-cursor rows must indent by the cursor slot: %q", i+1, lines[3+i])
		}
	}

	// Description block: the cursor row's description, between two rules.
	if !strings.HasPrefix(lines[8], " Window manager, status bar, launcher, notifications, and desktop integration.") {
		t.Errorf("description block wrong: %q", lines[8])
	}

	// Status line.
	if !strings.HasPrefix(lines[10], " space toggle · enter open · y install · q quit · ? help") {
		t.Errorf("status line wrong: %q", lines[10])
	}
}

// T2/S6 — the frame line count is identical whether the cursor sits on the
// first row or the last, and whether a category is toggled or not; same for
// the detail view.
func TestS6FrameInvariantUnderCursorAndToggles(t *testing.T) {
	base := lineCount(feed(t, DefaultCategories(), 80, 24).View())
	for _, keys := range [][]string{
		{"down"},
		{"down", "down", "down", "down"},
		{"down", "space"},
		{"down", "space", "space", "up", "up"},
	} {
		got := lineCount(feed(t, DefaultCategories(), 80, 24, keys...).View())
		if got != base {
			t.Errorf("after %v: frame is %d lines, want the invariant %d", keys, got, base)
		}
	}

	detailBase := lineCount(feed(t, DefaultCategories(), 80, 24, "enter").View())
	for _, keys := range [][]string{
		{"down"},
		{"down", "down", "down", "down", "down", "down", "down", "down", "down"},
		{"down", "space"},
	} {
		full := append([]string{"enter"}, keys...)
		got := lineCount(feed(t, DefaultCategories(), 80, 24, full...).View())
		if got != detailBase {
			t.Errorf("detail after %v: frame is %d lines, want the invariant %d", keys, got, detailBase)
		}
	}
}

// T2 — the detail view follows the same system at 80x24: one-line header
// with the category title and its count, state-glyph rows, description
// block, status line.
func TestT2DetailViewAt80x24(t *testing.T) {
	out := stripANSI(feed(t, DefaultCategories(), 80, 24, "enter").View())
	lines := strings.Split(out, "\n")
	if got := len(lines); got != 16 { // 6 chrome lines + 10 packages
		t.Fatalf("80x24 detail frame is %d lines, want 16", got)
	}
	if !strings.HasPrefix(lines[0], "Hyprland Desktop Environment") {
		t.Errorf("detail header left is not the category title: %q", lines[0])
	}
	if !strings.HasSuffix(lines[0], "10/10") {
		t.Errorf("detail header right is not the category count: %q", lines[0])
	}
	for _, idx := range []int{1, 12, 14} {
		if lines[idx] != strings.Repeat("─", 80) {
			t.Errorf("detail line %d is not a full-width rule: %q", idx, lines[idx])
		}
	}
	if !strings.HasPrefix(lines[2], " › ☑ hyprland") {
		t.Errorf("detail cursor row wrong: %q", lines[2])
	}
	for i := 1; i < 10; i++ {
		if !strings.HasPrefix(lines[2+i], "   ☑") {
			t.Errorf("detail row %d: non-cursor rows must indent by the cursor slot: %q", i, lines[2+i])
		}
	}
	if !strings.HasPrefix(lines[13], " Dynamic tiling Wayland compositor") {
		t.Errorf("detail description block wrong: %q", lines[13])
	}
	if !strings.HasPrefix(lines[15], " space toggle · esc back · ? help") {
		t.Errorf("detail status line wrong: %q", lines[15])
	}
}

// S9 — ? opens the only framed surface, a rounded frame listing the keys of
// the current screen; pressing ? again restores the previous frame
// byte-identically (raw and ANSI-stripped).
func TestS9HelpOverlayRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		name       string
		openKeys   []string
		wantSubstr string
	}{
		{"categories", nil, "toggle category"},
		{"detail", []string{"enter"}, "back to categories"},
	} {
		before := feed(t, DefaultCategories(), 80, 24, tc.openKeys...).View()
		openKeys := append(append([]string{}, tc.openKeys...), "?")
		open := feed(t, DefaultCategories(), 80, 24, openKeys...).View()
		if !strings.Contains(open, "╭") || !strings.Contains(open, "╰") {
			t.Errorf("%s: help overlay is not a rounded frame: %q", tc.name, stripANSI(open))
		}
		if !strings.Contains(stripANSI(open), tc.wantSubstr) {
			t.Errorf("%s: help overlay does not list the screen's keys (%q): %q", tc.name, tc.wantSubstr, stripANSI(open))
		}
		if got := lineCount(open); got > 24 {
			t.Errorf("%s: help overlay is %d lines > 24", tc.name, got)
		}
		for i, line := range strings.Split(open, "\n") {
			if lw := lipgloss.Width(stripANSI(line)); lw > 80 {
				t.Errorf("%s: overlay line %d width %d > 80", tc.name, i, lw)
			}
		}
		closeKeys := append(openKeys, "?")
		after := feed(t, DefaultCategories(), 80, 24, closeKeys...).View()
		if after != before {
			t.Errorf("%s: closing the overlay changed the frame byte-wise:\nwant %q\ngot  %q", tc.name, before, after)
		}
		if stripANSI(after) != stripANSI(before) {
			t.Errorf("%s: closing the overlay changed the stripped frame", tc.name)
		}
	}
}
