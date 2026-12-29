package cmd

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Go mirror of the settings reader in home/.config/hypr/hyprland.lua
// (lines 22-170). The Lua reader turns ~/.config/moonarch/settings.toml into
// flat settings plus the warnings it records in moonarch.warnings; these
// functions derive the same warnings, with the same text and the same order,
// so `moonarch config status` reports exactly what the compositor saw.
// Parity rules: absent file or unreadable file is silent (the Lua reader
// behaves the same), a repeated key is overridden by the last one, and a
// malformed line is ignored without any warning.

// settingsWarningsForHome reads $HOME/.config/moonarch/settings.toml and
// derives the warnings the Lua reader would record. Read-only: an absent
// home, an absent file or any read error degrades to no warnings and never
// fails the status command.
func settingsWarningsForHome(home string) []string {
	if home == "" {
		return nil
	}
	path := filepath.Join(home, ".config", "moonarch", "settings.toml")
	text, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	return deriveSettingsWarnings(parseSettings(string(text)))
}

// parseSettings mirrors the Lua parse loop: flat `key = value` lines, key
// being [A-Za-z0-9_]+, surrounding whitespace trimmed, inline `#` comments
// cut only on values that do not start with a double quote, and every
// non-matching line ignored.
func parseSettings(text string) map[string]string {
	settings := make(map[string]string)
	// Lua iterates gmatch("[^\r\n]+"): non-empty runs of anything that is
	// neither \r nor \n, so CRLF and bare CR both work as separators.
	for _, line := range strings.FieldsFunc(text, func(r rune) bool { return r == '\r' || r == '\n' }) {
		key, raw, ok := parseSettingsLine(line)
		if !ok {
			continue
		}
		settings[key] = raw
	}
	return settings
}

func parseSettingsLine(line string) (key, raw string, ok bool) {
	i := 0
	for i < len(line) && isLuaSpace(line[i]) {
		i++
	}
	start := i
	for i < len(line) && isLuaWordChar(line[i]) {
		i++
	}
	if i == start {
		return "", "", false
	}
	key = line[start:i]
	for i < len(line) && isLuaSpace(line[i]) {
		i++
	}
	if i >= len(line) || line[i] != '=' {
		return "", "", false
	}
	// `%s*=%s*(.+)$` needs at least one character after the '=' (backtracking
	// a trailing whitespace run keeps exactly one char, trimmed to "").
	rest := line[i+1:]
	if rest == "" {
		return "", "", false
	}
	raw = strings.TrimFunc(rest, func(r rune) bool { return r == ' ' || r == '\t' || r == '\n' || r == '\v' || r == '\f' || r == '\r' })
	// Inline comments are cut only when the value does not start with a
	// double quote: a quoted value keeps its '#' characters.
	if !strings.HasPrefix(raw, "\"") {
		if hash := strings.IndexByte(raw, '#'); hash >= 0 {
			raw = strings.TrimRight(raw[:hash], " \t\n\v\f\r")
		}
	}
	return key, raw, true
}

func isLuaSpace(b byte) bool {
	switch b {
	case ' ', '\t', '\n', '\v', '\f', '\r':
		return true
	}
	return false
}

func isLuaWordChar(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == '_'
}

// deriveSettingsWarnings reproduces the fact() calls of hyprland.lua in file
// order, because that is the order the Lua reader records warnings in:
// workspaces_per_monitor (with its 1..64 clamp), the monitor_N loop, and
// then the remaining facts.
func deriveSettingsWarnings(settings map[string]string) []string {
	var warnings []string
	invalid := func(key, raw string) {
		warnings = append(warnings,
			fmt.Sprintf("settings.toml: invalid value for '%s' ('%s'), using the default", key, raw))
	}

	// fact("workspaces_per_monitor", 5): a number, clamped to 1..64. An
	// invalid value stays on fact()'s path (default + warning) and never
	// reaches the clamp, exactly like the Lua reader.
	if raw, ok := settings["workspaces_per_monitor"]; ok {
		if value, valid := luaTonumber(raw); !valid {
			invalid("workspaces_per_monitor", raw)
		} else if value < 1 || value > 64 {
			clamped := math.Max(1, math.Min(64, value))
			warnings = append(warnings, fmt.Sprintf(
				"settings.toml: workspaces_per_monitor = %s is out of range 1..64, clamped to %s",
				luaNumberString(value), luaNumberString(clamped)))
		}
	}

	// The monitor loop walks monitor_1, monitor_2, ... and stops at the first
	// absent key: a gap in the numbering hides every later monitor.
	for index := 1; ; index++ {
		key := fmt.Sprintf("monitor_%d", index)
		raw, ok := settings[key]
		if !ok {
			break
		}
		// fact("monitor_N", nil): the value is coerced as a string, so only
		// an empty one is invalid; the default is nil, yet the warning text
		// still says "using the default", as the Lua reader does.
		spec, valid := luaString(raw)
		if !valid {
			invalid(key, raw)
			continue
		}
		warnings = append(warnings, monitorSpecWarnings(spec)...)
	}

	checkNumber := func(key string) {
		if raw, ok := settings[key]; ok {
			if _, valid := luaTonumber(raw); !valid {
				invalid(key, raw)
			}
		}
	}
	checkString := func(key string) {
		if raw, ok := settings[key]; ok {
			if _, valid := luaString(raw); !valid {
				invalid(key, raw)
			}
		}
	}
	checkBool := func(key string) {
		if raw, ok := settings[key]; ok {
			if raw != "true" && raw != "false" {
				invalid(key, raw)
			}
		}
	}
	checkNumber("gaps_in")
	checkNumber("gaps_out")
	checkString("kb_layout")
	checkNumber("pointer_sensitivity")
	checkString("pointer_accel_profile")
	checkBool("touchpad_natural_scroll")
	checkNumber("gesture_fingers")
	return warnings
}

// monitorSpecWarnings validates one "output, mode, position[, scale][, ...]"
// spec the way monitor_rule() does: at least 3 comma-separated fields with
// the first three non-empty, an optional scale that — when the field is
// present — must be numeric and positive; any fields after the scale keep
// the rule but are reported. The spec in the warnings is the value as
// written, not the trimmed field list.
func monitorSpecWarnings(spec string) []string {
	// Splitting on "," yields one field per comma; the appended comma only
	// guarantees the last field (even an empty one) is emitted, so Go's extra
	// trailing element after it is dropped — gmatch never emits a field with
	// no comma in front of it.
	fields := strings.Split(spec+",", ",")
	fields = fields[:len(fields)-1]
	for i := range fields {
		fields[i] = strings.TrimFunc(fields[i], func(r rune) bool { return r == ' ' || r == '\t' || r == '\n' || r == '\v' || r == '\f' || r == '\r' })
	}
	hasScale := len(fields) >= 4
	scale, scaleValid := 1.0, true
	if hasScale {
		scale, scaleValid = luaTonumber(fields[3])
	}
	invalid := len(fields) < 3 ||
		fields[0] == "" || fields[1] == "" || fields[2] == "" ||
		(hasScale && (fields[3] == "" || !scaleValid || scale <= 0))
	if invalid {
		return []string{
			fmt.Sprintf("settings.toml: invalid monitor spec '%s', monitor ignored", spec),
		}
	}
	if len(fields) > 4 {
		return []string{
			fmt.Sprintf("settings.toml: monitor spec '%s' carries fields after the scale; "+
				"they stay in your file but are not applied by the Lua config", spec),
		}
	}
	return nil
}

// luaTonumber mirrors Lua's tonumber() for the values this file holds: a
// decimal float (optionally signed, with dot and exponent) or a hex numeral,
// with surrounding whitespace tolerated and out-of-range values overflowing
// to ±Inf like C's strtod underneath Lua. Strings that name infinities or
// NaN are rejected, as Lua rejects any candidate containing 'n'/'N'.
func luaTonumber(raw string) (float64, bool) {
	s := strings.TrimSpace(raw)
	// Lua rejects any candidate containing 'n'/'N' (inf, nan) and, unlike
	// Go's ParseFloat, never accepts '_' separators inside a numeral.
	if s == "" || strings.ContainsAny(s, "nN") || strings.Contains(s, "_") {
		return 0, false
	}
	// A leading sign is part of the numeral for both decimal and hex forms,
	// but it must sit right before the digits, as C's strtod requires.
	sign := 1.0
	if s[0] == '+' || s[0] == '-' {
		if s[0] == '-' {
			sign = -1
		}
		s = s[1:]
		if s == "" {
			return 0, false
		}
	}
	if value, err := strconv.ParseFloat(s, 64); err == nil {
		return sign * value, true
	} else if numErr, isNumErr := err.(*strconv.NumError); isNumErr && numErr.Err == strconv.ErrRange {
		return sign * value, true
	}
	// Go's ParseFloat only accepts hex numerals with a 'p' exponent; C's
	// strtod (and Lua) also accepts plain hex like "0x1A".
	if len(s) > 2 && (s[:2] == "0x" || s[:2] == "0X") {
		if value, ok := parseHexFloat(s[2:]); ok {
			return sign * value, true
		}
	}
	return 0, false
}

func parseHexFloat(digits string) (float64, bool) {
	intPart := digits
	fracPart := ""
	if dot := strings.IndexByte(digits, '.'); dot >= 0 {
		if strings.IndexByte(digits[dot+1:], '.') >= 0 {
			return 0, false
		}
		intPart, fracPart = digits[:dot], digits[dot+1:]
	}
	if intPart == "" && fracPart == "" {
		return 0, false
	}
	value := 0.0
	for _, part := range []string{intPart, fracPart} {
		for i := 0; i < len(part); i++ {
			d, ok := hexDigit(part[i])
			if !ok {
				return 0, false
			}
			value = value*16 + d
		}
	}
	return value, true
}

func hexDigit(b byte) (float64, bool) {
	switch {
	case b >= '0' && b <= '9':
		return float64(b - '0'), true
	case b >= 'a' && b <= 'f':
		return float64(b-'a') + 10, true
	case b >= 'A' && b <= 'F':
		return float64(b-'A') + 10, true
	}
	return 0, false
}

// luaString mirrors fact()'s string coercion: symmetric single or double
// quotes are stripped (the outermost pair, greedy like Lua's `(.*)`), and an
// empty result — a value made only of two quote characters — is invalid.
func luaString(raw string) (string, bool) {
	value := raw
	if len(raw) >= 2 && raw[0] == '"' && raw[len(raw)-1] == '"' {
		value = raw[1 : len(raw)-1]
	} else if len(raw) >= 2 && raw[0] == '\'' && raw[len(raw)-1] == '\'' {
		value = raw[1 : len(raw)-1]
	}
	if value == "" {
		return "", false
	}
	return value, true
}

// luaNumberString renders a Lua number the way the reader concatenates it:
// integral values lose the decimal part ("10", not "10.0") and everything
// else uses Lua's %.14g.
func luaNumberString(value float64) string {
	switch {
	case math.IsInf(value, 1):
		return "inf"
	case math.IsInf(value, -1):
		return "-inf"
	case value == math.Trunc(value) && math.Abs(value) < 1e15:
		return strconv.FormatInt(int64(value), 10)
	default:
		return strconv.FormatFloat(value, 'g', 14, 64)
	}
}
