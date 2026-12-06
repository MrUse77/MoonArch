package theme

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

// legacyGhostty is a complete legacy ghostty.conf fragment (palette 0–15,
// background, foreground) whose colours are deliberately NOT Tokyo Night.
// Unrelated ghostty keys (theme, cursor-color, selection-*) must be ignored.
const legacyGhostty = `theme = Rose Test
palette = 0=#101010
palette = 1=#aa0000
palette = 2=#00aa00
palette = 3=#aa5500
palette = 4=#0000aa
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
cursor-color = #0045FF
selection-background = #283457
`

// writeGhosttyInto writes a ghostty.conf into the bundle directory that
// writeBundle created under root.
func writeGhosttyInto(t *testing.T, root, ghostty string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, "fixture", "ghostty.conf"), []byte(ghostty), 0o644); err != nil {
		t.Fatal(err)
	}
}

// writeLegacyBundle creates a bundle directory with only a ghostty.conf
// (no quickshell.json) and a relative current symlink: a pre-1.0 bundle.
func writeLegacyBundle(t *testing.T, root, ghostty string) {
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

// ghosttyWant is the role mapping of legacyGhostty: dim is the documented
// textDim derivation, foreground mixed toward background at 48 %
// (0.52·238 + 0.48·16 = 131.44 → 131 = 0x83).
var ghosttyWant = Palette{
	Accent:    "#0000aa", // palette 4
	Subtle:    "#555555", // palette 8
	Highlight: "#aa00aa", // palette 5
	FG:        "#eeeeee", // foreground
	Dim:       "#838383", // mix(foreground, background, 0.48)
	OK:        "#00aa00", // palette 2
	Warn:      "#aa5500", // palette 3
	Danger:    "#aa0000", // palette 1
	Info:      "#00aaaa", // palette 6
}

// Tier 2 — a legacy bundle without quickshell.json is coloured from its
// ghostty.conf instead of falling through to the embedded palette.
func TestFallbackExposesInfoRole(t *testing.T) {
	if got := Fallback().Info; got != "#7dcfff" {
		t.Fatalf("Fallback().Info = %q, want the contract cyan token #7dcfff (docs/theme-format.md §4)", got)
	}
}

func TestGhosttyTierReadsLegacyBundle(t *testing.T) {
	root := t.TempDir()
	writeLegacyBundle(t, root, legacyGhostty)
	if got := Load(root); got != ghosttyWant {
		t.Errorf("Load = %+v, want the ghostty.conf mapping %+v", got, ghosttyWant)
	}
}

// Tier 1 wins — a bundle carrying both files is coloured from
// quickshell.json; ghostty.conf is only the legacy tier.
func TestQuickshellWinsOverGhostty(t *testing.T) {
	root := t.TempDir()
	writeBundle(t, root, validBundle) // accent #ff00ff
	writeGhosttyInto(t, root, legacyGhostty)
	quickshellWant := Palette{
		Accent: "#ff00ff", Subtle: "#414868", Highlight: "#bb9af7",
		FG: "#c0caf5", Dim: "#707692", OK: "#9ece6a", Warn: "#e0af68", Danger: "#f7768e",
		Info: "#7dcfff",
	}
	if got := Load(root); got != quickshellWant {
		t.Errorf("Load = %+v, want the quickshell.json mapping %+v", got, quickshellWant)
	}
}

// A malformed quickshell.json defers to a present, valid ghostty.conf.
func TestMalformedQuickshellDefersToGhostty(t *testing.T) {
	root := t.TempDir()
	writeBundle(t, root, `{`)
	writeGhosttyInto(t, root, legacyGhostty)
	if got := Load(root); got != ghosttyWant {
		t.Errorf("Load = %+v, want the ghostty.conf mapping %+v", got, ghosttyWant)
	}
}

// The documented fallback slots exist: accent falls back from palette 4 to
// palette 12 and highlight from palette 5 to palette 13 when the primary
// entry is missing.
func TestGhosttyFallbackSlots(t *testing.T) {
	ghostty := strings.Replace(legacyGhostty, "palette = 4=#0000aa\n", "", 1)
	ghostty = strings.Replace(ghostty, "palette = 5=#aa00aa\n", "", 1)
	root := t.TempDir()
	writeLegacyBundle(t, root, ghostty)
	got := Load(root)
	if got.Accent != "#5555ff" {
		t.Errorf("accent = %q, want the palette-12 fallback #5555ff", got.Accent)
	}
	if got.Highlight != "#ff55ff" {
		t.Errorf("highlight = %q, want the palette-13 fallback #ff55ff", got.Highlight)
	}
}

// Ghostty accepts uppercase hex; the palette is normalised to lowercase.
func TestGhosttyNormalisesCase(t *testing.T) {
	ghostty := strings.Replace(legacyGhostty, "foreground = #eeeeee", "foreground = #EEEEEE", 1)
	ghostty = strings.Replace(ghostty, "palette = 4=#0000aa", "palette = 4=#0000AA", 1)
	root := t.TempDir()
	writeLegacyBundle(t, root, ghostty)
	got := Load(root)
	if got.FG != "#eeeeee" || got.Accent != "#0000aa" {
		t.Errorf("FG = %q, accent = %q; want both normalised to lowercase", got.FG, got.Accent)
	}
}

// An incomplete or malformed ghostty.conf is not trusted: the embedded
// Tokyo Night palette applies instead of erroring.
func TestGhosttyIncompleteOrMalformedFallsBack(t *testing.T) {
	cases := map[string]string{
		"missing palette 2":           strings.Replace(legacyGhostty, "palette = 2=#00aa00\n", "", 1),
		"missing foreground":          strings.Replace(legacyGhostty, "foreground = #eeeeee\n", "", 1),
		"missing background":          strings.Replace(legacyGhostty, "background = #101010\n", "", 1),
		"malformed palette hex":       strings.Replace(legacyGhostty, "palette = 2=#00aa00", "palette = 2=#00zz00", 1),
		"short hex":                   strings.Replace(legacyGhostty, "palette = 2=#00aa00", "palette = 2=#0a0", 1),
		"palette index out of range":  strings.Replace(legacyGhostty, "palette = 9=#ff5555", "palette = 16=#ff5555", 1),
		"palette value without index": strings.Replace(legacyGhostty, "palette = 2=#00aa00", "palette = 2", 1),
	}
	for name, ghostty := range cases {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			writeLegacyBundle(t, root, ghostty)
			if got := Load(root); got != Fallback() {
				t.Errorf("Load = %+v, want the embedded fallback", got)
			}
		})
	}
}

// validBundle is a contract-complete quickshell.json (13 tokens, version 1)
// whose accent is deliberately #ff00ff so its truecolor rendering
// (38;2;255;0;255) is unmistakable.
const validBundle = `{"version":1,"bg":"#1a1b26","bgDeep":"#11121a","surface":"#24283b","surfaceBright":"#292e42","text":"#c0caf5","textDim":"#707692","accent":"#ff00ff","urgent":"#f7768e","success":"#9ece6a","warning":"#e0af68","purple":"#bb9af7","cyan":"#7dcfff","gray":"#414868"}`

// writeBundle creates a theme bundle directory with the given
// quickshell.json and a relative current symlink, mirroring the layout the
// theme contract describes (root/<id>/ + root/current -> <id>).
func writeBundle(t *testing.T, root, quickshell string) {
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

// withProfile forces a lipgloss colour profile for the test and restores
// the previous one afterwards, so degradation can be observed without a TTY.
func withProfile(t *testing.T, p termenv.Profile) {
	t.Helper()
	prev := lipgloss.DefaultRenderer().ColorProfile()
	lipgloss.SetColorProfile(p)
	t.Cleanup(func() { lipgloss.SetColorProfile(prev) })
}

func renderAccent(t *testing.T, p Palette) string {
	t.Helper()
	return lipgloss.NewStyle().Foreground(lipgloss.Color(p.Accent)).Render("x")
}

// S1 — the active bundle is read through current and mapped to roles.
func TestLoadReadsActiveBundle(t *testing.T) {
	root := t.TempDir()
	writeBundle(t, root, validBundle)

	got := Load(root)
	want := Palette{
		Accent:    "#ff00ff",
		Subtle:    "#414868",
		Highlight: "#bb9af7",
		FG:        "#c0caf5",
		Dim:       "#707692",
		OK:        "#9ece6a",
		Warn:      "#e0af68",
		Danger:    "#f7768e",
		Info:      "#7dcfff",
	}
	if got != want {
		t.Errorf("Load(root) = %+v, want %+v", got, want)
	}
}

// S1 — under forced truecolor the fixture accent renders 38;2;255;0;255.
func TestFixtureAccentTrueColor(t *testing.T) {
	root := t.TempDir()
	writeBundle(t, root, validBundle)
	p := Load(root)

	withProfile(t, termenv.TrueColor)
	out := renderAccent(t, p)
	if !strings.Contains(out, "38;2;255;0;255") {
		t.Errorf("accent #ff00ff: want truecolor sequence 38;2;255;0;255, got %q", out)
	}
}

// S1/S3 — the same palette degrades to a 256-colour and a 16-colour form
// under the forced profiles, and no truecolor sequence escapes.
func TestDegradesByProfile(t *testing.T) {
	root := t.TempDir()
	writeBundle(t, root, validBundle)
	p := Load(root)

	withProfile(t, termenv.TrueColor)
	tc := renderAccent(t, p)
	if !strings.Contains(tc, "38;2;255;0;255") {
		t.Fatalf("truecolor baseline missing: %q", tc)
	}

	withProfile(t, termenv.ANSI256)
	c256 := renderAccent(t, p)
	if strings.Contains(c256, "38;2;") {
		t.Errorf("ANSI-256: truecolor sequence escaped: %q", c256)
	}
	if !strings.Contains(c256, "38;5;") {
		t.Errorf("ANSI-256: want a 256-colour sequence, got %q", c256)
	}

	withProfile(t, termenv.ANSI)
	c16 := renderAccent(t, p)
	if strings.Contains(c16, "38;2;") || strings.Contains(c16, "38;5;") {
		t.Errorf("ANSI-16: want a 16-colour sequence, got %q", c16)
	}
	if !regexp.MustCompile(`\x1b\[(3|9)[0-7]m`).MatchString(c16) {
		t.Errorf("ANSI-16: want a 16-colour SGR sequence, got %q", c16)
	}
}

// S1 — with no themes root (empty or missing), the embedded Tokyo Night
// fallback applies and still renders under truecolor.
func TestFallbackWhenRootMissing(t *testing.T) {
	for _, root := range []string{"", filepath.Join(t.TempDir(), "nope")} {
		if got := Load(root); got != Fallback() {
			t.Errorf("Load(%q) = %+v, want the embedded fallback", root, got)
		}
	}

	withProfile(t, termenv.TrueColor)
	// termenv's uint8(f.R*255) truncation renders #7aa2f7 as 121;162;247,
	// one below the nominal 122 red channel; see the report on S1.
	if out := renderAccent(t, Fallback()); !strings.Contains(out, "38;2;121;162;247") {
		t.Errorf("fallback accent: want truecolor 38;2;121;162;247, got %q", out)
	}
}

// The embedded fallback is the Tokyo Night token set from the visual system.
func TestFallbackIsTokyoNight(t *testing.T) {
	want := Palette{
		Accent:    "#7aa2f7",
		Subtle:    "#414868",
		Highlight: "#bb9af7",
		FG:        "#c0caf5",
		Dim:       "#707692",
		OK:        "#9ece6a",
		Warn:      "#e0af68",
		Danger:    "#f7768e",
		Info:      "#7dcfff",
	}
	if got := Fallback(); got != want {
		t.Errorf("Fallback() = %+v, want %+v", got, want)
	}
}

// A bundle that fails the theme contract is not trusted: any malformed or
// incomplete quickshell.json falls back to the embedded palette instead of
// erroring.
func TestFallsBackOnUntrustworthyBundle(t *testing.T) {
	cases := map[string]string{
		"invalid json":     `{`,
		"empty file":       ``,
		"wrong version":    strings.Replace(validBundle, `"version":1`, `"version":2`, 1),
		"missing token":    strings.Replace(validBundle, `,"gray":"#414868"`, ``, 1),
		"invalid hex":      strings.Replace(validBundle, `"accent":"#ff00ff"`, `"accent":"#FF00FF"`, 1),
		"short hex":        strings.Replace(validBundle, `"accent":"#ff00ff"`, `"accent":"#fff"`, 1),
		"non-string token": strings.Replace(validBundle, `"accent":"#ff00ff"`, `"accent":7`, 1),
	}
	for name, quickshell := range cases {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			writeBundle(t, root, quickshell)
			if got := Load(root); got != Fallback() {
				t.Errorf("Load = %+v, want the embedded fallback", got)
			}
		})
	}
}

// A dangling current link (pointing at a theme that no longer exists) falls
// back instead of erroring.
func TestFallsBackOnDanglingCurrent(t *testing.T) {
	root := t.TempDir()
	if err := os.Symlink("gone", filepath.Join(root, "current")); err != nil {
		t.Fatal(err)
	}
	if got := Load(root); got != Fallback() {
		t.Errorf("Load = %+v, want the embedded fallback", got)
	}
}
