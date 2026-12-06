// Package theme loads the installer's colour palette from the active
// MoonArch theme bundle and exposes it as colour roles, not raw colours.
//
// The theme bundle format is the frozen public contract documented in
// docs/theme-format.md (1.0.0): the themes root is
// ~/.local/share/moonarch/themes (overridable with MOONARCH_THEMES_ROOT,
// resolved by the caller), `current` is a relative symlink to the active
// theme id, and quickshell.json carries the 13 `#rrggbb` tokens.
//
// Loading follows docs/theme-format.md §5 precedence, read once at startup:
//
//  1. `current/quickshell.json` — the 13 contract tokens, priority total.
//  2. `current/ghostty.conf` — legacy pre-1.0 bundles without
//     quickshell.json; the fragment carries the complete 0–15 palette plus
//     background/foreground, mapped to roles by a stated rule (see
//     parseGhostty).
//  3. The embedded Tokyo Night palette, so startup is guaranteed.
//
// Loading never fails the installer: any missing root, dangling current
// link, or malformed/untrustworthy file falls through to the next tier and
// finally to the embedded Tokyo Night palette. Colour degradation
// (truecolor → 256 → 16) is delegated to lipgloss, which converts the hex
// roles against the detected terminal profile; no own quantizer is
// implemented here.
package theme

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// Palette maps the installer's colour roles to hex values. It is
// foreground-only by design: the TUI never paints a background, so there is
// deliberately no bg role.
type Palette struct {
	Accent    string // accent token: wordmark, screen titles, focus border
	Subtle    string // gray token: rules and dividers
	Highlight string // purple token: the cursor row
	FG        string // text token: titles, labels, primary text
	Dim       string // textDim token: descriptions, section labels
	OK        string // success token: ☑, ✓, completed statuses
	Warn      string // warning token: ◐ partial selection, irreversibility
	Danger    string // urgent token: ☐, ✗, errors
	Info      string // cyan token: informational values such as counts
}

// fallback is the embedded Tokyo Night token set (docs/theme-format.md §4,
// values from the shipped tokyo-night bundle). It guarantees a usable
// palette even on a machine with no themes installed.
var fallback = Palette{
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

// Fallback returns the embedded Tokyo Night palette.
func Fallback() Palette { return fallback }

// hexColor matches the contract's lowercase six-digit hex form.
var hexColor = regexp.MustCompile(`^#[0-9a-f]{6}$`)

// Load resolves the palette for the active theme bundle under root by the
// §5 precedence: quickshell.json, then ghostty.conf, then the embedded
// Tokyo Night fallback. The caller resolves the themes root (env/home).
// Load never returns an error and never fails the installer because of a
// theme.
//
// Token-level validation is what the TUI needs to trust a source (for
// quickshell.json: version 1 plus the 13 contract tokens in valid #rrggbb
// form). Full bundle validation (manifest, fragments, realpath containment)
// stays the theme selector's job per docs/theme-format.md §2.
func Load(root string) Palette {
	if root == "" {
		return Fallback()
	}
	if p, err := loadQuickshell(root); err == nil {
		return p
	}
	if p, err := loadGhostty(root); err == nil {
		return p
	}
	return Fallback()
}

func loadQuickshell(root string) (Palette, error) {
	if root == "" {
		return Palette{}, errors.New("theme: empty themes root")
	}
	data, err := os.ReadFile(filepath.Join(root, "current", "quickshell.json"))
	if err != nil {
		return Palette{}, err
	}
	return parseQuickshell(data)
}

func parseQuickshell(data []byte) (Palette, error) {

	var doc struct {
		Version       int    `json:"version"`
		BG            string `json:"bg"`
		BGDeep        string `json:"bgDeep"`
		Surface       string `json:"surface"`
		SurfaceBright string `json:"surfaceBright"`
		Text          string `json:"text"`
		TextDim       string `json:"textDim"`
		Accent        string `json:"accent"`
		Urgent        string `json:"urgent"`
		Success       string `json:"success"`
		Warning       string `json:"warning"`
		Purple        string `json:"purple"`
		Cyan          string `json:"cyan"`
		Gray          string `json:"gray"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return Palette{}, err
	}
	if doc.Version != 1 {
		return Palette{}, fmt.Errorf("theme: unsupported version %d", doc.Version)
	}
	for name, value := range map[string]string{
		"bg":            doc.BG,
		"bgDeep":        doc.BGDeep,
		"surface":       doc.Surface,
		"surfaceBright": doc.SurfaceBright,
		"text":          doc.Text,
		"textDim":       doc.TextDim,
		"accent":        doc.Accent,
		"urgent":        doc.Urgent,
		"success":       doc.Success,
		"warning":       doc.Warning,
		"purple":        doc.Purple,
		"cyan":          doc.Cyan,
		"gray":          doc.Gray,
	} {
		if !hexColor.MatchString(value) {
			return Palette{}, fmt.Errorf("theme: token %s: %q is not a valid #rrggbb colour", name, value)
		}
	}

	return Palette{
		Accent:    doc.Accent,
		Subtle:    doc.Gray,
		Highlight: doc.Purple,
		FG:        doc.Text,
		Dim:       doc.TextDim,
		OK:        doc.Success,
		Warn:      doc.Warning,
		Danger:    doc.Urgent,
		Info:      doc.Cyan,
	}, nil
}

// loadGhostty is tier 2: legacy pre-1.0 bundles carry no quickshell.json,
// but their ghostty.conf fragment (docs/theme-format.md §3) carries the
// complete terminal palette plus background/foreground. It is mapped to
// the same colour roles with the stated rule in parseGhostty.
func loadGhostty(root string) (Palette, error) {
	data, err := os.ReadFile(filepath.Join(root, "current", "ghostty.conf"))
	if err != nil {
		return Palette{}, err
	}
	return parseGhostty(string(data))
}

// textDimMix is the weight of the background when deriving the dim role,
// mirroring the documented textDim relation of docs/theme-format.md §4
// ("textDim = mezcla text con bg al 48 %") for bundles that follow it.
const textDimMix = 0.48

// parseGhostty parses a ghostty.conf fragment into colour roles. The
// mapping rule, stated (not implied):
//
//	fg         = foreground
//	dim        = mix(foreground, background, textDimMix) — the documented
//	             textDim derivation, applied to the sources this tier has
//	subtle     = palette 8 (bright black; equals the Tokyo Night gray token)
//	accent     = palette 4, falling back to palette 12
//	highlight  = palette 5, falling back to palette 13
//	ok         = palette 2
//	warn       = palette 3
//	danger     = palette 1
//
// For the shipped Tokyo Night fragment this reproduces every quickshell
// token the roles consume except dim (which is derived, not stored).
//
// Trustworthiness: foreground, background and palettes 1, 2, 3, 8 must be
// present and valid hex, plus one of palette {4, 12} and one of palette
// {5, 13}; the palette index must be 0–15. Any malformed or missing
// required entry makes the whole file untrusted → the caller falls back.
// Ghostty hex is case-insensitive and normalised to lowercase. Duplicate
// keys take the last occurrence, as ghostty itself does. Every other ghostty
// setting (theme, cursor-color, selection-*, …) is ignored.
func parseGhostty(conf string) (Palette, error) {
	palette := map[int]string{}
	foreground, background := "", ""

	for _, raw := range strings.Split(conf, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue // blank line or comment
		}
		key, value, found := strings.Cut(line, "=")
		if !found {
			continue // not a key = value line
		}
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		switch key {
		case "foreground":
			foreground = value
		case "background":
			background = value
		case "palette":
			index, hex, ok := strings.Cut(value, "=")
			if !ok {
				return Palette{}, fmt.Errorf("theme: ghostty palette entry %q has no index=#rrggbb form", value)
			}
			n, err := strconv.Atoi(strings.TrimSpace(index))
			if err != nil || n < 0 || n > 15 {
				return Palette{}, fmt.Errorf("theme: ghostty palette index %q out of range 0–15", index)
			}
			if _, ok := normaliseHex(strings.TrimSpace(hex)); !ok {
				return Palette{}, fmt.Errorf("theme: ghostty palette %d: %q is not a valid hex colour", n, hex)
			}
			palette[n] = strings.TrimSpace(hex)
		default:
			// Any other ghostty setting is ignored.
		}
	}

	fg, ok := normaliseHex(foreground)
	if !ok {
		return Palette{}, fmt.Errorf("theme: ghostty foreground %q is not a valid hex colour", foreground)
	}
	bg, ok := normaliseHex(background)
	if !ok {
		return Palette{}, fmt.Errorf("theme: ghostty background %q is not a valid hex colour", background)
	}
	for _, i := range []int{1, 2, 3, 8} {
		if _, present := palette[i]; !present {
			return Palette{}, fmt.Errorf("theme: ghostty palette %d missing", i)
		}
	}
	accent, ok := firstPalette(palette, 4, 12)
	if !ok {
		return Palette{}, errors.New("theme: ghostty palette 4/12 missing")
	}
	info, ok := firstPalette(palette, 6, 14)
	if !ok {
		return Palette{}, errors.New("theme: ghostty palette 6/14 missing")
	}
	highlight, ok := firstPalette(palette, 5, 13)
	if !ok {
		return Palette{}, errors.New("theme: ghostty palette 5/13 missing")
	}

	subtle, ok := normaliseHex(palette[8])
	if !ok {
		return Palette{}, errors.New("theme: ghostty palette 8 invalid")
	}
	dim, err := mixHex(fg, bg, textDimMix)
	if err != nil {
		return Palette{}, err
	}

	okWarn, _ := normaliseHex(palette[3])
	okDanger, _ := normaliseHex(palette[1])
	okOK, _ := normaliseHex(palette[2])
	return Palette{
		Accent:    accent,
		Subtle:    subtle,
		Highlight: highlight,
		FG:        fg,
		Dim:       dim,
		OK:        okOK,
		Warn:      okWarn,
		Danger:    okDanger,
		Info:      info,
	}, nil
}

// firstPalette returns the first present palette entry among choices.
func firstPalette(palette map[int]string, choices ...int) (string, bool) {
	for _, i := range choices {
		if v, present := palette[i]; present {
			hex, ok := normaliseHex(v)
			if !ok {
				return "", false
			}
			return hex, true
		}
	}
	return "", false
}

// normaliseHex lowercases a hex colour and validates it as #rrggbb.
// Ghostty accepts uppercase hex; the palette is normalised to the
// contract's lowercase form. The bool is an ok-style success flag.
func normaliseHex(v string) (string, bool) {
	v = strings.ToLower(v)
	if hexColor.MatchString(v) {
		return v, true
	}
	return "", false
}

// mixHex blends a toward b by t (t is the weight of b), rounding each
// channel to nearest, and returns the lowercase hex form.
func mixHex(a, b string, t float64) (string, error) {
	av, ok := normaliseHex(a)
	if !ok {
		return "", fmt.Errorf("theme: mix: %q is not a valid hex colour", a)
	}
	bv, ok := normaliseHex(b)
	if !ok {
		return "", fmt.Errorf("theme: mix: %q is not a valid hex colour", b)
	}
	out := "#"
	for i := 0; i < 3; i++ {
		ca, err := strconv.ParseUint(av[1+2*i:3+2*i], 16, 32)
		if err != nil {
			return "", err
		}
		cb, err := strconv.ParseUint(bv[1+2*i:3+2*i], 16, 32)
		if err != nil {
			return "", err
		}
		v := math.Round(float64(ca)*(1-t) + float64(cb)*t)
		out += fmt.Sprintf("%02x", int(v))
	}
	return out, nil
}
