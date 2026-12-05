package menu

import (
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"

	"github.com/MrUse77/dots-cli/pkg/installer/ui/theme"
	"github.com/charmbracelet/lipgloss"
)

// Colour roles, not raw colours: every value below comes from the palette
// resolved from the active MoonArch theme bundle (see themeRoot). Roles are
// foreground-only by design — the TUI never paints a background, so there
// is deliberately no bg role.
var (
	accent    lipgloss.Color // accent token: wordmark, titles, focus border
	subtle    lipgloss.Color // gray token: rules and dividers
	highlight lipgloss.Color // purple token: the cursor row
	fg        lipgloss.Color // text token: titles, labels, primary text
	dim       lipgloss.Color // textDim token: descriptions, section labels
	ok        lipgloss.Color // success token: ☑, ✓
	warn      lipgloss.Color // warning token: ◐
	danger    lipgloss.Color // urgent token: ☐, ✗
)

// Layout styles. Rebuilt from the palette by buildStyles.
var (
	// Layout
	containerStyle lipgloss.Style

	borderStyle = lipgloss.NewStyle()

	compactBorderStyle = lipgloss.NewStyle()

	titleStyle lipgloss.Style

	subtitleStyle lipgloss.Style

	sectionStyle lipgloss.Style

	// Category list items
	categorySelectedStyle   lipgloss.Style
	categoryUnselectedStyle lipgloss.Style
	categoryTitleStyle      = lipgloss.NewStyle()
	categoryDescStyle       lipgloss.Style

	checkStyle   lipgloss.Style
	partialStyle lipgloss.Style
	crossStyle   lipgloss.Style

	cursorStyle lipgloss.Style

	// Detail view
	detailTitleStyle lipgloss.Style

	packageSelectedStyle   lipgloss.Style
	packageUnselectedStyle lipgloss.Style
	packageDescStyle       lipgloss.Style

	helpStyle lipgloss.Style

	dividerStyle lipgloss.Style
)

// buildStyles binds every colour role to a palette value and rebuilds the
// styles that embed them.
func buildStyles(p theme.Palette) {
	accent = lipgloss.Color(p.Accent)
	subtle = lipgloss.Color(p.Subtle)
	highlight = lipgloss.Color(p.Highlight)
	fg = lipgloss.Color(p.FG)
	dim = lipgloss.Color(p.Dim)
	ok = lipgloss.Color(p.OK)
	warn = lipgloss.Color(p.Warn)
	danger = lipgloss.Color(p.Danger)

	containerStyle = lipgloss.NewStyle().
		Padding(0, 2)

	borderStyle = lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(accent).
		Padding(1, 2)

	compactBorderStyle = lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(accent).
		Padding(0, 2)

	titleStyle = lipgloss.NewStyle().
		Foreground(accent).
		Bold(true).
		MarginBottom(1)

	subtitleStyle = lipgloss.NewStyle().
		Foreground(dim).
		MarginBottom(1)

	sectionStyle = lipgloss.NewStyle().
		Foreground(dim).
		MarginTop(1).
		MarginBottom(0)

	// Category list items
	categorySelectedStyle = lipgloss.NewStyle().
		Foreground(fg).
		PaddingLeft(1)

	categoryUnselectedStyle = lipgloss.NewStyle().
		Foreground(dim).
		PaddingLeft(1)

	categoryDescStyle = lipgloss.NewStyle().
		Foreground(dim).
		PaddingLeft(4)

	checkStyle = lipgloss.NewStyle().
		Foreground(ok).
		Bold(true)

	partialStyle = lipgloss.NewStyle().
		Foreground(warn).
		Bold(true)

	crossStyle = lipgloss.NewStyle().
		Foreground(danger).
		Bold(true)

	cursorStyle = lipgloss.NewStyle().
		Foreground(highlight).
		Bold(true)

	// Detail view
	detailTitleStyle = lipgloss.NewStyle().
		Foreground(accent).
		Bold(true).
		MarginBottom(1)

	packageSelectedStyle = lipgloss.NewStyle().
		Foreground(fg).
		PaddingLeft(1)

	packageUnselectedStyle = lipgloss.NewStyle().
		Foreground(dim).
		PaddingLeft(1)

	packageDescStyle = lipgloss.NewStyle().
		Foreground(dim).
		PaddingLeft(2)

	helpStyle = lipgloss.NewStyle().
		Foreground(dim).
		MarginTop(1)

	dividerStyle = lipgloss.NewStyle().
		Foreground(subtle)
}

var (
	paletteLoaded atomic.Bool
	paletteMu     sync.Mutex
	palette       theme.Palette
)

// ensurePalette resolves the colour palette once per process and rebuilds
// every style from it. The loader runs on the first menu construction or
// render and never again: afterwards this is an atomic check with no I/O,
// so View() does no per-frame loading.
func ensurePalette() {
	if paletteLoaded.Load() {
		return
	}
	paletteMu.Lock()
	defer paletteMu.Unlock()
	if paletteLoaded.Load() {
		return
	}
	loadPalette()
}

// loadPalette reads the active theme and rebuilds the styles from it.
// Callers must hold paletteMu. Loading never fails the installer:
// theme.Load falls back to the embedded Tokyo Night palette.
func loadPalette() {
	palette = theme.Load(themeRoot())
	buildStyles(palette)
	paletteLoaded.Store(true)
}

// themeRoot resolves the MoonArch themes root: MOONARCH_THEMES_ROOT when
// set, otherwise ~/.local/share/moonarch/themes. An empty result makes
// theme.Load fall back to the embedded palette.
func themeRoot() string {
	if root := os.Getenv("MOONARCH_THEMES_ROOT"); root != "" {
		return root
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".local", "share", "moonarch", "themes")
}

func checkbox(selected bool) string {
	if selected {
		return checkStyle.Render("☑")
	}
	return crossStyle.Render("☐")
}

// pointer renders the cursor glyph: exactly one per screen (§3.3 of the
// TUI redesign; → is reserved for execution progress lines).
func pointer() string {
	return cursorStyle.Render("›")
}
