package cmd

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MrUse77/dots-cli/pkg/release"
)

// The Go reader must mirror the Lua reader in home/.config/hypr/hyprland.lua
// (lines 22-170) line by line: same parsing rules, same coercion, same
// warning strings in the same order.

func TestParseSettings_InlineCommentsOnlyOnUnquotedValues(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		line string
		want string
	}{
		{"plain value", "gaps_in = 12", "12"},
		{"inline comment with spaces", "gaps_in = 12 # roomier", "12"},
		{"inline comment glued", "gaps_in = 12#roomier", "12"},
		{"double-quoted keeps # inside", `kb_layout = "us, # latam"`, `"us, # latam"`},
		{"double-quoted unterminated keeps #", `kb_layout = "us # latam`, `"us # latam`},
		{"single-quoted gets comment stripped", "kb_layout = 'flat' # nice", "'flat'"},
		{"value that is only a comment", "gaps_in = # nothing", ""},
		{"hash first in unquoted value", "gaps_in = #12", ""},
	}
	for _, tt := range tests {
		got := parseSettings(tt.line)
		if len(got) != 1 {
			t.Fatalf("%s: parseSettings(%q) = %#v, want one setting", tt.name, tt.line, got)
		}
		for key, value := range got {
			if value != tt.want {
				t.Fatalf("%s: parseSettings(%q) = %s=%q, want %q", tt.name, tt.line, key, value, tt.want)
			}
		}
	}
}

func TestParseSettings_MalformedLinesIgnoredAndLastKeyWins(t *testing.T) {
	t.Parallel()

	text := strings.Join([]string{
		"# full line comment",
		"",
		"   ",
		"no value",           // no '='
		"= novalue",          // no key
		"nokey =",            // '=' with nothing after
		"two words = 1",      // key broken by space
		"gaps_in = 1",        // repeated key...
		"gaps_in = 2",        // ...last wins
		"kb_layout = \"de\"", // valid line must survive
	}, "\n")
	got := parseSettings(text)
	if got["gaps_in"] != "2" {
		t.Fatalf("repeated key: parseSettings = %#v, want last value 2", got)
	}
	if got["kb_layout"] != `"de"` {
		t.Fatalf("valid line: parseSettings = %#v, want kb_layout", got)
	}
	if len(got) != 2 {
		t.Fatalf("malformed lines must be ignored: parseSettings = %#v, want 2 settings", got)
	}
}

func TestParseSettings_CRLFAndIndentedLines(t *testing.T) {
	t.Parallel()

	got := parseSettings("gaps_in = abc\r\n\tgaps_out = xyz  \r\n")
	if got["gaps_in"] != "abc" || got["gaps_out"] != "xyz" {
		t.Fatalf("CRLF parse = %#v", got)
	}
}

func TestLuaTonumber_MatchesLuaSemantics(t *testing.T) {
	t.Parallel()

	tests := []struct {
		raw   string
		want  float64
		valid bool
	}{
		{"10", 10, true},
		{"-3.5", -3.5, true},
		{"0.5", 0.5, true},
		{"+2", 2, true},
		{"1e2", 100, true},
		{"0x1A", 26, true},
		{"0x1p4", 16, true},
		{"-0x10", -16, true},
		{".5", 0.5, true},
		{"5.", 5, true},
		{"0x", 0, false},
		{"1e", 0, false},
		{"", 0, false},
		{"abc", 0, false},
		{"12abc", 0, false},
		{"1_0", 0, false},
		{"inf", 0, false},
		{"nan", 0, false},
		{"true", 0, false},
	}
	for _, tt := range tests {
		got, valid := luaTonumber(tt.raw)
		if valid != tt.valid || (valid && got != tt.want) {
			t.Fatalf("luaTonumber(%q) = (%v, %v), want (%v, %v)", tt.raw, got, valid, tt.want, tt.valid)
		}
	}
}

func TestLuaStringCoercion_StripSymmetricQuotesOnly(t *testing.T) {
	t.Parallel()

	tests := []struct {
		raw   string
		want  string
		valid bool
	}{
		{"flat", "flat", true},
		{`"us,latam"`, "us,latam", true},
		{"'flat'", "flat", true},
		{`"a" "b"`, `a" "b`, true}, // greedy: outermost quotes stripped
		{`"a"b"`, `a"b`, true},
		{`"abc`, `"abc`, true}, // unterminated quote stays part of the value
		{`"`, `"`, true},
		{`""`, "", false}, // quoted empty string is invalid
		{"''", "", false}, // so is a single-quoted empty string
		{"", "", false},
	}
	for _, tt := range tests {
		got, valid := luaString(tt.raw)
		if valid != tt.valid || (valid && got != tt.want) {
			t.Fatalf("luaString(%q) = (%q, %v), want (%q, %v)", tt.raw, got, valid, tt.want, tt.valid)
		}
	}
}

func TestDeriveSettingsWarnings_InvalidValuesExactTextAndOrder(t *testing.T) {
	t.Parallel()

	// hyprland.lua calls fact() in this order: workspaces_per_monitor, the
	// monitor_N loop, then gaps_in, gaps_out, kb_layout, pointer_sensitivity,
	// pointer_accel_profile, touchpad_natural_scroll, gesture_fingers.
	settings := parseSettings(strings.Join([]string{
		"workspaces_per_monitor = zero",
		"monitor_1 = \"DP-1, preferred, auto, 1\"",
		"gaps_in = abc",
		"gaps_out = many",
		"kb_layout = \"\"",
		"pointer_sensitivity = high",
		"pointer_accel_profile = ''",
		"touchpad_natural_scroll = maybe",
		"gesture_fingers = 3.5f",
	}, "\n"))
	want := []string{
		"settings.toml: invalid value for 'workspaces_per_monitor' ('zero'), using the default",
		"settings.toml: invalid value for 'gaps_in' ('abc'), using the default",
		"settings.toml: invalid value for 'gaps_out' ('many'), using the default",
		"settings.toml: invalid value for 'kb_layout' ('\"\"'), using the default",
		"settings.toml: invalid value for 'pointer_sensitivity' ('high'), using the default",
		// raw '' inside the quoted ('...') slot renders as four apostrophes.
		"settings.toml: invalid value for 'pointer_accel_profile' ('" + "''" + "'), using the default",
		"settings.toml: invalid value for 'touchpad_natural_scroll' ('maybe'), using the default",
		"settings.toml: invalid value for 'gesture_fingers' ('3.5f'), using the default",
	}
	got := deriveSettingsWarnings(settings)
	if len(got) != len(want) {
		t.Fatalf("warnings = %#v, want %d warnings", got, len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("warning %d = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestDeriveSettingsWarnings_ValidValuesAreSilent(t *testing.T) {
	t.Parallel()

	settings := parseSettings(strings.Join([]string{
		"gaps_in = 12",
		"gaps_out = 24 # roomier",
		"workspaces_per_monitor = 8",
		"kb_layout = \"de,ch\"",
		"touchpad_natural_scroll = true",
		"pointer_sensitivity = -0.5",
		"pointer_accel_profile = \"adaptive\"",
		"gesture_fingers = 4",
		"monitor_1 = \"DP-1, 2560x1440@144, 0x0, 1\"",
		"monitor_2 = \"HDMI-A-1, preferred, auto, 1.25\"",
	}, "\n"))
	if got := deriveSettingsWarnings(settings); len(got) != 0 {
		t.Fatalf("valid settings produced warnings: %#v", got)
	}
}

func TestDeriveSettingsWarnings_WorkspacesPerMonitorClamp(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		raw  string
		want []string
	}{
		{"zero clamps to 1", "0", []string{
			"settings.toml: workspaces_per_monitor = 0 is out of range 1..64, clamped to 1",
		}},
		{"huge clamps to 64", "200000", []string{
			"settings.toml: workspaces_per_monitor = 200000 is out of range 1..64, clamped to 64",
		}},
		{"fraction below 1 clamps to 1", "0.5", []string{
			"settings.toml: workspaces_per_monitor = 0.5 is out of range 1..64, clamped to 1",
		}},
		{"negative clamps to 1", "-3", []string{
			"settings.toml: workspaces_per_monitor = -3 is out of range 1..64, clamped to 1",
		}},
		{"in-range stays silent", "3", nil},
		{"range edges stay silent", "64", nil},
		{"non-numeric is invalid, never clamped", "zero", []string{
			"settings.toml: invalid value for 'workspaces_per_monitor' ('zero'), using the default",
		}},
	}
	for _, tt := range tests {
		settings := parseSettings("workspaces_per_monitor = " + tt.raw)
		got := deriveSettingsWarnings(settings)
		if len(got) != len(tt.want) {
			t.Fatalf("%s: warnings = %#v, want %#v", tt.name, got, tt.want)
		}
		for i := range tt.want {
			if got[i] != tt.want[i] {
				t.Fatalf("%s: warning %d = %q, want %q", tt.name, i, got[i], tt.want[i])
			}
		}
	}
}

func TestDeriveSettingsWarnings_MonitorLoopStopsAtFirstMissingIndex(t *testing.T) {
	t.Parallel()

	// monitor_2 missing: the loop never reaches monitor_3, however invalid.
	settings := parseSettings(strings.Join([]string{
		"monitor_1 = \"DP-1, preferred, auto, 1\"",
		"monitor_3 = \"bogus\"",
	}, "\n"))
	if got := deriveSettingsWarnings(settings); len(got) != 0 {
		t.Fatalf("gap in numbering must stop the loop: %#v", got)
	}

	// monitor_1 missing: the loop never starts.
	settings = parseSettings("monitor_2 = \"bogus\"")
	if got := deriveSettingsWarnings(settings); len(got) != 0 {
		t.Fatalf("loop without monitor_1 must not start: %#v", got)
	}
}

func TestDeriveSettingsWarnings_MonitorSpecValidation(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		spec string
		want []string
	}{
		{"valid spec is silent", `"DP-1, preferred, auto, 1"`, nil},
		{"three fields are enough", `"DP-1, preferred, auto"`, nil},
		{"too few fields", `"DP-1, preferred"`, []string{
			"settings.toml: invalid monitor spec 'DP-1, preferred', monitor ignored",
		}},
		// The warning names the spec as the Lua reader coerced it: quotes
		// stripped, everything else verbatim.
		{"empty output", `"DP-1, , auto, 1"`, []string{
			"settings.toml: invalid monitor spec 'DP-1, , auto, 1', monitor ignored",
		}},
		{"empty position", `"DP-1, preferred, , 1"`, []string{
			"settings.toml: invalid monitor spec 'DP-1, preferred, , 1', monitor ignored",
		}},
		{"non-numeric scale", `"DP-1, preferred, auto, abc"`, []string{
			"settings.toml: invalid monitor spec 'DP-1, preferred, auto, abc', monitor ignored",
		}},
		{"zero scale", `"DP-1, preferred, auto, 0"`, []string{
			"settings.toml: invalid monitor spec 'DP-1, preferred, auto, 0', monitor ignored",
		}},
		{"empty scale field", `"DP-1, preferred, auto, , "`, []string{
			"settings.toml: invalid monitor spec 'DP-1, preferred, auto, , ', monitor ignored",
		}},
		{"extra fields after scale are reported, not dropped", `"DP-1, preferred, auto, 1, transform, 1"`, []string{
			"settings.toml: monitor spec 'DP-1, preferred, auto, 1, transform, 1' carries fields after the scale; they stay in your file but are not applied by the Lua config",
		}},
		{"invalid spec wins over extra fields", `"DP-1, preferred, auto, abc, transform"`, []string{
			"settings.toml: invalid monitor spec 'DP-1, preferred, auto, abc, transform', monitor ignored",
		}},
	}
	for _, tt := range tests {
		settings := parseSettings("monitor_1 = " + tt.spec)
		got := deriveSettingsWarnings(settings)
		if len(got) != len(tt.want) {
			t.Fatalf("%s: warnings = %#v, want %#v", tt.name, got, tt.want)
		}
		for i := range tt.want {
			if got[i] != tt.want[i] {
				t.Fatalf("%s: warning %d = %q, want %q", tt.name, i, got[i], tt.want[i])
			}
		}
	}
}

func TestDeriveSettingsWarnings_MonitorFactEmptyValueWarnsAsInvalidValue(t *testing.T) {
	t.Parallel()

	// monitor_N = "" is a present key whose value fails the string coercion:
	// the warning is fact()'s invalid-value one (with the raw value as
	// written), and the loop keeps walking to monitor_2, which is then
	// rejected as a spec. The raw in the warning keeps the written quotes.
	settings := parseSettings("monitor_1 = \"\"\nmonitor_2 = \"DP-1\"")
	want := []string{
		"settings.toml: invalid value for 'monitor_1' ('\"\"'), using the default",
		"settings.toml: invalid monitor spec 'DP-1', monitor ignored",
	}
	got := deriveSettingsWarnings(settings)
	if len(got) != len(want) {
		t.Fatalf("warnings = %#v, want %#v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("warning %d = %q, want %q", i, got[i], want[i])
		}
	}
}

// Fixtures executed by the real Lua reader (hyprland.lua lines 32-162 plus
// its later fact() calls, run with lua 5.4); the expected warnings below are
// the observed Lua output, pinned so the Go reader cannot drift.
func TestDeriveSettingsWarnings_MatchesLuaReaderFixtures(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		settings string
		want     []string
	}{
		{"inline comments", strings.Join([]string{
			"gaps_in = 12 # roomier",
			"gaps_out = 5#glued",
			`kb_layout = "a # b"`,
			"pointer_accel_profile = 'x # y' # c",
			"pointer_sensitivity = #only",
		}, "\n"), []string{
			"settings.toml: invalid value for 'pointer_sensitivity' (''), using the default",
		}},
		{"number forms", strings.Join([]string{
			"gaps_in = 0x1A",
			"gaps_out = 1e2",
			"pointer_sensitivity = +7",
			"gesture_fingers = -3",
			"touchpad_natural_scroll = true",
			"workspaces_per_monitor = 1_0",
			`kb_layout = " 12 "`,
		}, "\n"), []string{
			"settings.toml: invalid value for 'workspaces_per_monitor' ('1_0'), using the default",
		}},
		{"overflowing number clamps as inf", "workspaces_per_monitor = 1e999", []string{
			"settings.toml: workspaces_per_monitor = inf is out of range 1..64, clamped to 64",
		}},
		{"inf and nan are invalid numbers, True is not a boolean", strings.Join([]string{
			"gaps_in = .5",
			"gaps_out = 5.",
			"pointer_sensitivity = inf",
			"gesture_fingers = nan",
			"kb_layout = unterminated",
		}, "\n"), []string{
			"settings.toml: invalid value for 'pointer_sensitivity' ('inf'), using the default",
			"settings.toml: invalid value for 'gesture_fingers' ('nan'), using the default",
		}},
		{"greedy quotes and literal booleans", strings.Join([]string{
			"touchpad_natural_scroll = True",
			"gaps_in = 1",
			`kb_layout = "a" "b"`,
			`pointer_accel_profile = "a"b"`,
			"gesture_fingers = ''",
			`workspaces_per_monitor = ""`,
		}, "\n"), []string{
			"settings.toml: invalid value for 'workspaces_per_monitor' ('\"\"'), using the default",
			"settings.toml: invalid value for 'touchpad_natural_scroll' ('True'), using the default",
			"settings.toml: invalid value for 'gesture_fingers' ('" + "''" + "'), using the default",
		}},
		{"clamp edges", "workspaces_per_monitor = 65", []string{
			"settings.toml: workspaces_per_monitor = 65 is out of range 1..64, clamped to 64",
		}},
		{"clamp fraction", "workspaces_per_monitor = 0.5", []string{
			"settings.toml: workspaces_per_monitor = 0.5 is out of range 1..64, clamped to 1",
		}},
		{"clamp negative", "workspaces_per_monitor = -2", []string{
			"settings.toml: workspaces_per_monitor = -2 is out of range 1..64, clamped to 1",
		}},
		{"monitor spec with trailing comma is invalid", strings.Join([]string{
			`monitor_1 = "a, b, c, 2, extra"`,
			`monitor_2 = "a, b, c,"`,
			`monitor_3 = " , b, c"`,
		}, "\n"), []string{
			"settings.toml: monitor spec 'a, b, c, 2, extra' carries fields after the scale; they stay in your file but are not applied by the Lua config",
			"settings.toml: invalid monitor spec 'a, b, c,', monitor ignored",
			"settings.toml: invalid monitor spec ' , b, c', monitor ignored",
		}},
		{"loop continues after a fact-invalid monitor", strings.Join([]string{
			`monitor_1 = "DP-1, preferred, auto, 1"`,
			`monitor_2 = ""`,
			`monitor_3 = "bogus"`,
		}, "\n"), []string{
			"settings.toml: invalid value for 'monitor_2' ('\"\"'), using the default",
			"settings.toml: invalid monitor spec 'bogus', monitor ignored",
		}},
		{"numbers do not strip quotes", `pointer_sensitivity = "0.5"`, []string{
			"settings.toml: invalid value for 'pointer_sensitivity' ('\"0.5\"'), using the default",
		}},
		{"key without value is ignored", "monitor_1 =", nil},
	}
	for _, tt := range tests {
		got := deriveSettingsWarnings(parseSettings(tt.settings))
		if len(got) != len(tt.want) {
			t.Fatalf("%s: warnings = %#v, want %#v", tt.name, got, tt.want)
		}
		for i := range tt.want {
			if got[i] != tt.want[i] {
				t.Fatalf("%s: warning %d = %q, want %q", tt.name, i, got[i], tt.want[i])
			}
		}
	}
}

func TestSettingsWarningsForHome_SilentWithoutFileOrReadableContent(t *testing.T) {
	t.Parallel()

	if got := settingsWarningsForHome(""); got != nil {
		t.Fatalf("absent home must report no warnings, got %#v", got)
	}
	home := t.TempDir()
	if got := settingsWarningsForHome(home); got != nil {
		t.Fatalf("absent file must report no warnings, got %#v", got)
	}
	dir := filepath.Join(home, ".config", "moonarch")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "settings.toml"), []byte("gaps_in = abc\n"), 0o644); err != nil {
		t.Fatalf("write settings: %v", err)
	}
	want := []string{"settings.toml: invalid value for 'gaps_in' ('abc'), using the default"}
	if got := settingsWarningsForHome(home); len(got) != 1 || got[0] != want[0] {
		t.Fatalf("warnings = %#v, want %#v", got, want)
	}
	// An unreadable settings file degrades to no warnings, never an error.
	if err := os.Remove(filepath.Join(dir, "settings.toml")); err != nil {
		t.Fatalf("remove settings: %v", err)
	}
	if err := os.Mkdir(filepath.Join(dir, "settings.toml"), 0o755); err != nil {
		t.Fatalf("mkdir settings: %v", err)
	}
	if got := settingsWarningsForHome(home); got != nil {
		t.Fatalf("unreadable file must report no warnings, got %#v", got)
	}
}

func newSettingsStatusRuntime(t *testing.T, home string) *configRuntime {
	t.Helper()
	return newConfigRuntime(configRuntimeDependencies{
		paths: configPaths{
			home:      home,
			lock:      "/state/lock",
			state:     "/state/state.json",
			artifacts: filepath.Join(t.TempDir(), "artifacts"),
		},
		lock:    &stubConfigLock{},
		journal: &stubConfigJournal{outcome: release.JournalOutcomeCommitted},
		readState: func(string) (*release.State, error) {
			return nil, os.ErrNotExist
		},
	})
}

func TestConfigStatus_ReportsSettingsWarningsInTextAndJSON(t *testing.T) {
	t.Parallel()

	home := t.TempDir()
	dir := filepath.Join(home, ".config", "moonarch")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "settings.toml"),
		[]byte("gaps_in = abc\nworkspaces_per_monitor = 200000\n"), 0o644); err != nil {
		t.Fatalf("write settings: %v", err)
	}
	operations := newSettingsStatusRuntime(t, home)

	var out bytes.Buffer
	if err := operations.Status(t.Context(), &out, configStatusRequest{}); err != nil {
		t.Fatalf("status with invalid settings must not fail: %v", err)
	}
	for _, want := range []string{
		"warning: settings.toml: invalid value for 'gaps_in' ('abc'), using the default",
		"warning: settings.toml: workspaces_per_monitor = 200000 is out of range 1..64, clamped to 64",
	} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("text output %q does not contain %q", out.String(), want)
		}
	}

	var jsonOut bytes.Buffer
	if err := operations.Status(t.Context(), &jsonOut, configStatusRequest{JSON: true}); err != nil {
		t.Fatalf("status JSON: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(jsonOut.Bytes(), &got); err != nil {
		t.Fatalf("decode status JSON %q: %v", jsonOut.String(), err)
	}
	raw, ok := got["settings_warnings"]
	if !ok {
		t.Fatalf("status JSON %q has no settings_warnings", jsonOut.String())
	}
	warnings, ok := raw.([]any)
	if !ok || len(warnings) != 2 {
		t.Fatalf("settings_warnings = %#v, want two warnings", raw)
	}
	// Order mirrors the Lua reader: workspaces_per_monitor first, then the
	// remaining facts (gaps_in).
	want := []string{
		"settings.toml: workspaces_per_monitor = 200000 is out of range 1..64, clamped to 64",
		"settings.toml: invalid value for 'gaps_in' ('abc'), using the default",
	}
	for i := range want {
		if warnings[i] != want[i] {
			t.Fatalf("settings_warnings[%d] = %v, want %q", i, warnings[i], want[i])
		}
	}
}

func TestConfigStatus_SettingsWarningsAbsentWithoutFileOrWarnings(t *testing.T) {
	t.Parallel()

	home := t.TempDir()
	// Valid, warning-free settings file: the JSON must stay unchanged.
	dir := filepath.Join(home, ".config", "moonarch")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "settings.toml"), []byte("gaps_in = 12\n"), 0o644); err != nil {
		t.Fatalf("write settings: %v", err)
	}
	operations := newSettingsStatusRuntime(t, home)
	var out bytes.Buffer
	if err := operations.Status(t.Context(), &out, configStatusRequest{JSON: true}); err != nil {
		t.Fatalf("status: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("decode status JSON %q: %v", out.String(), err)
	}
	if _, ok := got["settings_warnings"]; ok {
		t.Fatalf("warning-free settings must omit settings_warnings: %q", out.String())
	}

	// No settings file at all: same silence, and the command still succeeds.
	operations = newSettingsStatusRuntime(t, t.TempDir())
	out.Reset()
	if err := operations.Status(t.Context(), &out, configStatusRequest{JSON: true}); err != nil {
		t.Fatalf("status without settings file: %v", err)
	}
	got = nil
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("decode status JSON %q: %v", out.String(), err)
	}
	if _, ok := got["settings_warnings"]; ok {
		t.Fatalf("absent settings file must omit settings_warnings: %q", out.String())
	}

	// Absent home in configPaths (existing tests do this): still works.
	operations = newConfigRuntime(configRuntimeDependencies{
		paths:   configPaths{lock: "/state/lock", state: "/state/state.json", artifacts: filepath.Join(t.TempDir(), "artifacts")},
		lock:    &stubConfigLock{},
		journal: &stubConfigJournal{outcome: release.JournalOutcomeCommitted},
		readState: func(string) (*release.State, error) {
			return nil, os.ErrNotExist
		},
	})
	out.Reset()
	if err := operations.Status(t.Context(), &out, configStatusRequest{}); err != nil {
		t.Fatalf("status without home: %v", err)
	}
	if strings.Contains(out.String(), "warning: settings.toml:") {
		t.Fatalf("status without home must not report settings warnings: %q", out.String())
	}
}

func TestConfigStatus_SettingsFileIsReadOnly(t *testing.T) {
	t.Parallel()

	home := t.TempDir()
	dir := filepath.Join(home, ".config", "moonarch")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	settings := filepath.Join(dir, "settings.toml")
	content := []byte("gaps_in = abc\nmonitor_1 = \"DP-1\"\n")
	if err := os.WriteFile(settings, content, 0o644); err != nil {
		t.Fatalf("write settings: %v", err)
	}
	operations := newSettingsStatusRuntime(t, home)
	var out bytes.Buffer
	if err := operations.Status(t.Context(), &out, configStatusRequest{JSON: true}); err != nil {
		t.Fatalf("status: %v", err)
	}
	after, err := os.ReadFile(settings)
	if err != nil {
		t.Fatalf("read settings after status: %v", err)
	}
	if string(after) != string(content) {
		t.Fatalf("status modified settings.toml: %q -> %q", content, after)
	}
}
