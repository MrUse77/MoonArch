package cmd

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// themeHarness isolates one theme-selector scenario: a themes root, a fake
// HOME, a recording external-command seam and per-command failure switches that
// mirror the shell suite's HYPRCTL_FAIL / QS_FAIL / removed-qs cases.
type themeHarness struct {
	t            *testing.T
	root         string
	themes       string
	home         string
	log          []string
	hyprctlFails bool
	qsFails      bool
	qsMissing    bool
}

func newThemeHarness(t *testing.T) *themeHarness {
	t.Helper()
	root := t.TempDir()
	h := &themeHarness{
		t:      t,
		root:   root,
		themes: filepath.Join(root, "themes"),
		home:   filepath.Join(root, "home"),
	}
	for _, dir := range []string{h.themes, h.home} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("create %s: %v", dir, err)
		}
	}
	return h
}

func (h *themeHarness) makeBundle(id string) {
	h.t.Helper()
	bundle := filepath.Join(h.themes, id)
	if err := os.MkdirAll(bundle, 0o755); err != nil {
		h.t.Fatalf("create bundle %s: %v", id, err)
	}
	files := map[string]string{
		"manifest.toml":   "id = \"" + id + "\"\n",
		"hyprland.conf":   "# hyprland " + id + "\n",
		"hyprland.lua":    "return {}\n",
		"ghostty.conf":    "# ghostty " + id + "\n",
		"quickshell.json": "{\n  \"version\": 1\n}\n",
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(bundle, name), []byte(content), 0o644); err != nil {
			h.t.Fatalf("write %s/%s: %v", id, name, err)
		}
	}
}

func (h *themeHarness) setCurrent(target string) {
	h.t.Helper()
	if err := os.Symlink(target, filepath.Join(h.themes, "current")); err != nil {
		h.t.Fatalf("link current -> %s: %v", target, err)
	}
}

func (h *themeHarness) current() string {
	h.t.Helper()
	target, err := os.Readlink(filepath.Join(h.themes, "current"))
	if err != nil {
		h.t.Fatalf("read current link: %v", err)
	}
	return target
}

func (h *themeHarness) runExternal(_ context.Context, name string, args ...string) error {
	h.log = append(h.log, name+" "+strings.Join(args, " "))
	switch name {
	case "hyprctl":
		if h.hyprctlFails {
			return errors.New("hyprctl failed")
		}
	case "qs":
		if h.qsMissing || h.qsFails {
			return errors.New("qs unavailable")
		}
	}
	return nil
}

func (h *themeHarness) execute(args ...string) (string, error) {
	cmd := newThemeCommand(themeEnvironment{
		homeDir:   func() (string, error) { return h.home, nil },
		lookupEnv: func(key string) string { return map[string]string{"MOONARCH_THEMES_ROOT": h.themes}[key] },
		run:       h.runExternal,
	})
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	if args == nil {
		// A nil slice would make cobra fall back to the test binary's own
		// os.Args; an explicit empty slice means "no arguments".
		args = []string{}
	}
	cmd.SetArgs(args)
	err := cmd.Execute()
	return out.String(), err
}

func (h *themeHarness) commandLogged(entry string) bool {
	for _, logged := range h.log {
		if logged == entry {
			return true
		}
	}
	return false
}

func (h *themeHarness) logPrefix(prefix string) bool {
	for _, logged := range h.log {
		if strings.HasPrefix(logged, prefix) {
			return true
		}
	}
	return false
}

func (h *themeHarness) logCount(entry string) int {
	count := 0
	for _, logged := range h.log {
		if logged == entry {
			count++
		}
	}
	return count
}

// mustUsageFailure asserts the command failed with exit code 2 and a usage line.
func (h *themeHarness) mustUsageFailure(args ...string) {
	h.t.Helper()
	_, err := h.execute(args...)
	if err == nil {
		h.t.Fatalf("args %v unexpectedly succeeded", args)
	}
	if code := commandExitCode(err); code != 2 {
		h.t.Fatalf("args %v exit code = %d, want 2 (err: %v)", args, code, err)
	}
	if !strings.Contains(err.Error(), "usage:") {
		h.t.Fatalf("args %v error %q lacks usage text", args, err)
	}
}

// mustThemeFailure asserts the exact operational message and exit code 1.
func (h *themeHarness) mustThemeFailure(want string, args ...string) {
	h.t.Helper()
	_, err := h.execute(args...)
	if err == nil {
		h.t.Fatalf("args %v unexpectedly succeeded", args)
	}
	if err.Error() != want {
		h.t.Fatalf("args %v error = %q, want %q", args, err, want)
	}
	if code := commandExitCode(err); code != 1 {
		h.t.Fatalf("args %v exit code = %d, want 1", args, code)
	}
}

// bundleDigests returns a stable digest per file under the given bundle dirs so
// tests can assert that applying a theme never mutates bundle contents.
func bundleDigests(t *testing.T, themes string, ids ...string) string {
	t.Helper()
	var parts []string
	for _, id := range ids {
		entries, err := os.ReadDir(filepath.Join(themes, id))
		if err != nil {
			t.Fatalf("read bundle %s: %v", id, err)
		}
		var names []string
		for _, entry := range entries {
			names = append(names, entry.Name())
		}
		sort.Strings(names)
		for _, name := range names {
			content, err := os.ReadFile(filepath.Join(themes, id, name))
			if err != nil {
				t.Fatalf("read %s/%s: %v", id, name, err)
			}
			sum := sha256.Sum256(content)
			parts = append(parts, id+"/"+name+"="+hex.EncodeToString(sum[:]))
		}
	}
	return strings.Join(parts, "\n")
}

func TestThemeListPrintsSortedValidIDsWithoutSideEffects(t *testing.T) {
	h := newThemeHarness(t)
	h.makeBundle("tokyo-night")
	h.makeBundle("alpha")
	if err := os.MkdirAll(filepath.Join(h.themes, "Bad"), 0o755); err != nil {
		t.Fatalf("create invalid bundle dir: %v", err)
	}
	h.setCurrent("tokyo-night")

	out, err := h.execute("--list")
	if err != nil {
		t.Fatalf("--list error = %v", err)
	}
	if want := "alpha\ntokyo-night\n"; out != want {
		t.Errorf("--list output = %q, want %q", out, want)
	}
	if h.current() != "tokyo-night" {
		t.Errorf("current = %q, want tokyo-night", h.current())
	}
	if len(h.log) != 0 {
		t.Errorf("--list invoked external commands: %v", h.log)
	}
}

func TestThemeListSucceedsWhenTrailingEntryIsNotValidBundle(t *testing.T) {
	h := newThemeHarness(t)
	h.makeBundle("alpha")
	h.setCurrent("alpha")

	out, err := h.execute("--list")
	if err != nil {
		t.Fatalf("--list error = %v", err)
	}
	if want := "alpha\n"; out != want {
		t.Errorf("--list output = %q, want %q", out, want)
	}
}

func TestThemeListSucceedsWithInvalidCurrent(t *testing.T) {
	h := newThemeHarness(t)
	h.makeBundle("alpha")
	if err := os.WriteFile(filepath.Join(h.themes, "current"), []byte("not a link\n"), 0o644); err != nil {
		t.Fatalf("write invalid current: %v", err)
	}

	out, err := h.execute("--list")
	if err != nil {
		t.Fatalf("--list with invalid current error = %v", err)
	}
	if want := "alpha\n"; out != want {
		t.Errorf("--list output = %q, want %q", out, want)
	}
	if len(h.log) != 0 {
		t.Errorf("--list invoked external commands: %v", h.log)
	}
}

func TestThemeDamagedPriorBundleIsInvalidCurrent(t *testing.T) {
	h := newThemeHarness(t)
	h.makeBundle("tokyo-night")
	h.makeBundle("alpha")
	h.setCurrent("tokyo-night")
	if err := os.Remove(filepath.Join(h.themes, "tokyo-night", "ghostty.conf")); err != nil {
		t.Fatalf("damage prior bundle: %v", err)
	}

	h.mustThemeFailure("MoonArch current link is invalid", "alpha")
	if got := h.current(); got != "tokyo-night" {
		t.Errorf("current = %q, want tokyo-night", got)
	}
	if len(h.log) != 0 {
		t.Errorf("invalid current must not run reload commands: %v", h.log)
	}
}

func TestThemeHelpListsInvocations(t *testing.T) {
	h := newThemeHarness(t)
	out, err := h.execute("--help")
	if err != nil {
		t.Fatalf("--help error = %v", err)
	}
	for _, want := range []string{"Usage:", "--list", "--apply"} {
		if !strings.Contains(out, want) {
			t.Errorf("--help output %q lacks %q", out, want)
		}
	}
}

func TestThemeErrorPrecedenceMatchesShellSelector(t *testing.T) {
	// The original script rejected more than two tokens as usage before
	// validating current, and reported --apply/unknown/positional usage errors
	// only after current validated. Pin that order with a damaged current link.
	cases := []struct {
		name       string
		args       []string
		wantErr    string
		wantExit   int
		wantReload bool
	}{
		{name: "more than two tokens is usage before current validation", args: []string{"alpha", "beta", "gamma"}, wantErr: "usage:", wantExit: 2},
		{name: "bare --apply validates current first", args: []string{"--apply"}, wantErr: "MoonArch current link is invalid", wantExit: 1},
		{name: "positional with --list validates current first", args: []string{"foo", "--list"}, wantErr: "MoonArch current link is invalid", wantExit: 1},
		{name: "unknown option validates current first", args: []string{"--unknown"}, wantErr: "MoonArch current link is invalid", wantExit: 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newThemeHarness(t)
			h.makeBundle("tokyo-night")
			h.setCurrent("tokyo-night")
			if err := os.Remove(filepath.Join(h.themes, "tokyo-night", "ghostty.conf")); err != nil {
				t.Fatalf("damage current bundle: %v", err)
			}

			_, err := h.execute(tc.args...)
			if err == nil {
				t.Fatalf("args %v unexpectedly succeeded", tc.args)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("args %v error = %q, want containing %q", tc.args, err, tc.wantErr)
			}
			if code := commandExitCode(err); code != tc.wantExit {
				t.Fatalf("args %v exit code = %d, want %d", tc.args, code, tc.wantExit)
			}
			if len(h.log) != 0 {
				t.Errorf("args %v invoked external commands: %v", tc.args, h.log)
			}
		})
	}
}

func TestThemeRootErrorPrecedesMalformedUsage(t *testing.T) {
	h := newThemeHarness(t)
	h.themes = filepath.Join(h.root, "missing-themes")

	h.mustThemeFailure("MoonArch themes root is unavailable: "+h.themes, "--unknown")
}

func TestThemeApplyFlagSwitchesAndRefreshesSelene(t *testing.T) {
	h := newThemeHarness(t)
	h.makeBundle("tokyo-night")
	h.makeBundle("alpha")
	h.setCurrent("tokyo-night")

	if _, err := h.execute("--apply", "alpha"); err != nil {
		t.Fatalf("--apply alpha error = %v", err)
	}
	if h.current() != "alpha" {
		t.Errorf("current = %q, want alpha", h.current())
	}
	if !h.commandLogged("qs -c selene ipc call selene themeReload") {
		t.Errorf("log = %v, want Selene reload argv", h.log)
	}
}

func TestThemePositionalApplySurvivesSeleneRefreshFailure(t *testing.T) {
	h := newThemeHarness(t)
	h.makeBundle("tokyo-night")
	h.makeBundle("alpha")
	h.setCurrent("tokyo-night")
	h.qsFails = true

	if _, err := h.execute("alpha"); err != nil {
		t.Fatalf("positional apply error = %v", err)
	}
	if h.current() != "alpha" {
		t.Errorf("current = %q, want alpha", h.current())
	}
	if !h.commandLogged("qs -c selene ipc call selene themeReload") {
		t.Errorf("log = %v, want Selene reload argv", h.log)
	}
}

func TestThemeApplyDoesNotRequireQuickshell(t *testing.T) {
	h := newThemeHarness(t)
	h.makeBundle("tokyo-night")
	h.makeBundle("alpha")
	h.setCurrent("tokyo-night")
	h.qsMissing = true

	if _, err := h.execute("--apply", "alpha"); err != nil {
		t.Fatalf("--apply without Quickshell error = %v", err)
	}
	if h.current() != "alpha" {
		t.Errorf("current = %q, want alpha", h.current())
	}
}

func TestThemeMalformedArgumentsExitTwoWithUsage(t *testing.T) {
	cases := [][]string{
		{"--list", "extra"},
		{"--apply"},
		{"--apply", "alpha", "extra"},
		{"--apply", "--unknown"},
		{"alpha", "beta"},
		{"--unknown"},
	}
	for _, args := range cases {
		h := newThemeHarness(t)
		h.makeBundle("alpha")
		h.mustUsageFailure(args...)
	}
}

func TestThemeInvalidIDsAreRejected(t *testing.T) {
	h := newThemeHarness(t)
	h.makeBundle("tokyo-night")
	h.setCurrent("tokyo-night")

	h.mustThemeFailure("MoonArch theme is invalid: ../escape", "../escape")
	if h.current() != "tokyo-night" {
		t.Errorf("current = %q, want tokyo-night", h.current())
	}
}

func TestThemeInvalidThemesRootMessage(t *testing.T) {
	h := newThemeHarness(t)
	h.themes = filepath.Join(h.root, "missing-themes")

	h.mustThemeFailure("MoonArch themes root is unavailable: "+h.themes, "tokyo-night")
}

func TestThemeRejectsBrokenBundlesAndPreservesCurrent(t *testing.T) {
	cases := []struct {
		name   string
		damage func(t *testing.T, h *themeHarness, bundle string)
	}{
		{
			name: "missing manifest",
			damage: func(t *testing.T, _ *themeHarness, bundle string) {
				t.Helper()
				if err := os.Remove(filepath.Join(bundle, "manifest.toml")); err != nil {
					t.Fatalf("remove manifest: %v", err)
				}
			},
		},
		{
			name: "mismatched manifest",
			damage: func(t *testing.T, _ *themeHarness, bundle string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(bundle, "manifest.toml"), []byte("id = \"wrong\"\n"), 0o644); err != nil {
					t.Fatalf("rewrite manifest: %v", err)
				}
			},
		},
		{
			name: "missing ghostty fragment",
			damage: func(t *testing.T, _ *themeHarness, bundle string) {
				t.Helper()
				if err := os.Remove(filepath.Join(bundle, "ghostty.conf")); err != nil {
					t.Fatalf("remove ghostty.conf: %v", err)
				}
			},
		},
		{
			name: "missing hyprland lua fragment",
			damage: func(t *testing.T, _ *themeHarness, bundle string) {
				t.Helper()
				if err := os.Remove(filepath.Join(bundle, "hyprland.lua")); err != nil {
					t.Fatalf("remove hyprland.lua: %v", err)
				}
			},
		},
		{
			name: "missing quickshell fragment",
			damage: func(t *testing.T, _ *themeHarness, bundle string) {
				t.Helper()
				if err := os.Remove(filepath.Join(bundle, "quickshell.json")); err != nil {
					t.Fatalf("remove quickshell.json: %v", err)
				}
			},
		},
		{
			name: "missing hyprland fragment",
			damage: func(t *testing.T, _ *themeHarness, bundle string) {
				t.Helper()
				if err := os.Remove(filepath.Join(bundle, "hyprland.conf")); err != nil {
					t.Fatalf("remove hyprland.conf: %v", err)
				}
			},
		},
		{
			name: "escaped hyprland fragment symlink",
			damage: func(t *testing.T, h *themeHarness, bundle string) {
				t.Helper()
				outside := filepath.Join(h.root, "outside.conf")
				if err := os.WriteFile(outside, []byte("outside\n"), 0o644); err != nil {
					t.Fatalf("write outside fragment: %v", err)
				}
				if err := os.Remove(filepath.Join(bundle, "hyprland.conf")); err != nil {
					t.Fatalf("remove hyprland.conf: %v", err)
				}
				if err := os.Symlink(outside, filepath.Join(bundle, "hyprland.conf")); err != nil {
					t.Fatalf("link outside hyprland.conf: %v", err)
				}
			},
		},
		{
			name: "escaped hyprland lua symlink",
			damage: func(t *testing.T, h *themeHarness, bundle string) {
				t.Helper()
				outside := filepath.Join(h.root, "outside.lua")
				if err := os.WriteFile(outside, []byte("return {}\n"), 0o644); err != nil {
					t.Fatalf("write outside fragment: %v", err)
				}
				if err := os.Remove(filepath.Join(bundle, "hyprland.lua")); err != nil {
					t.Fatalf("remove hyprland.lua: %v", err)
				}
				if err := os.Symlink(outside, filepath.Join(bundle, "hyprland.lua")); err != nil {
					t.Fatalf("link outside hyprland.lua: %v", err)
				}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newThemeHarness(t)
			h.makeBundle("tokyo-night")
			h.makeBundle("alpha")
			h.setCurrent("tokyo-night")
			tc.damage(t, h, filepath.Join(h.themes, "alpha"))

			h.mustThemeFailure("MoonArch theme is invalid: alpha", "alpha")
			if h.current() != "tokyo-night" {
				t.Errorf("current = %q, want tokyo-night", h.current())
			}
		})
	}
}

func TestThemeRejectsNonSymlinkCurrent(t *testing.T) {
	h := newThemeHarness(t)
	h.makeBundle("tokyo-night")
	if err := os.WriteFile(filepath.Join(h.themes, "current"), []byte("not a link\n"), 0o644); err != nil {
		t.Fatalf("write current file: %v", err)
	}

	h.mustThemeFailure("MoonArch current link is invalid", "tokyo-night")
	if _, err := os.Stat(filepath.Join(h.themes, "current")); err != nil {
		t.Errorf("non-symlink current was mutated: %v", err)
	}
}

func TestThemeRejectsAbsoluteCurrent(t *testing.T) {
	h := newThemeHarness(t)
	h.makeBundle("tokyo-night")
	absolute := filepath.Join(h.themes, "tokyo-night")
	h.setCurrent(absolute)

	h.mustThemeFailure("MoonArch current link is invalid", "tokyo-night")
	if got := h.current(); got != absolute {
		t.Errorf("current = %q, want %q", got, absolute)
	}
}

func TestThemeNoArgsDelegatesToSelenePicker(t *testing.T) {
	h := newThemeHarness(t)
	h.makeBundle("tokyo-night")
	h.setCurrent("tokyo-night")

	if _, err := h.execute(); err != nil {
		t.Fatalf("bare theme error = %v", err)
	}
	if h.current() != "tokyo-night" {
		t.Errorf("current = %q, want tokyo-night", h.current())
	}
	if !h.commandLogged("qs -c selene ipc call selene openThemes") {
		t.Errorf("log = %v, want Selene picker argv", h.log)
	}
	for _, prefix := range []string{"hyprctl", "pgrep", "pkill"} {
		if h.logPrefix(prefix) {
			t.Errorf("log = %v, picker delegation must not run %s", h.log, prefix)
		}
	}
}

func TestThemePickerUnavailableNamesListAndApply(t *testing.T) {
	h := newThemeHarness(t)
	h.makeBundle("tokyo-night")
	h.setCurrent("tokyo-night")
	h.qsFails = true

	h.mustThemeFailure("Selene theme picker is unavailable; use --list and --apply <theme-id> to change the theme")
	if h.current() != "tokyo-night" {
		t.Errorf("current = %q, want tokyo-night", h.current())
	}
	for _, prefix := range []string{"hyprctl", "pgrep", "pkill"} {
		if h.logPrefix(prefix) {
			t.Errorf("log = %v, failed picker must not run %s", h.log, prefix)
		}
	}
}

func TestThemeDirectApplySwitchesAtomicallyWithFixedCommands(t *testing.T) {
	h := newThemeHarness(t)
	h.makeBundle("tokyo-night")
	h.makeBundle("alpha")
	h.setCurrent("tokyo-night")
	before := bundleDigests(t, h.themes, "tokyo-night", "alpha")

	if _, err := h.execute("alpha"); err != nil {
		t.Fatalf("apply alpha error = %v", err)
	}
	if h.current() != "alpha" {
		t.Errorf("current = %q, want alpha", h.current())
	}
	if after := bundleDigests(t, h.themes, "tokyo-night", "alpha"); after != before {
		t.Errorf("bundle contents changed during apply")
	}
	if !h.commandLogged("hyprctl reload") {
		t.Errorf("log = %v, want hyprctl reload", h.log)
	}
	if !h.commandLogged("qs -c selene ipc call selene themeReload") {
		t.Errorf("log = %v, want Selene reload argv", h.log)
	}
	for _, forbidden := range []string{"pgrep", "pkill", "ghostty"} {
		if h.logPrefix(forbidden) || strings.Contains(strings.Join(h.log, "\n"), forbidden) {
			t.Errorf("log = %v, must not invoke %s", h.log, forbidden)
		}
	}
	if entries, err := filepath.Glob(filepath.Join(h.themes, ".current*")); err != nil {
		t.Fatalf("glob temp links: %v", err)
	} else if len(entries) != 0 {
		t.Errorf("atomic switch left temporary links: %v", entries)
	}
}

func TestThemeReloadFailureRestoresPriorLink(t *testing.T) {
	h := newThemeHarness(t)
	h.makeBundle("tokyo-night")
	h.makeBundle("alpha")
	h.setCurrent("tokyo-night")
	h.hyprctlFails = true

	h.mustThemeFailure("MoonArch theme reload failed; restored the previous theme", "alpha")
	if h.current() != "tokyo-night" {
		t.Errorf("current = %q, want tokyo-night", h.current())
	}
	if got := h.logCount("hyprctl reload"); got != 2 {
		t.Errorf("hyprctl reload count = %d, want 2 (log: %v)", got, h.log)
	}
	if got := h.logCount("qs -c selene ipc call selene themeReload"); got != 1 {
		t.Errorf("Selene reload count = %d, want 1 (log: %v)", got, h.log)
	}
}

func TestThemeReloadFailureWithoutPriorCurrentRemovesCurrent(t *testing.T) {
	h := newThemeHarness(t)
	h.makeBundle("tokyo-night")
	h.makeBundle("alpha")
	h.hyprctlFails = true

	h.mustThemeFailure("MoonArch theme reload failed; restored the previous theme", "alpha")
	if _, err := os.Lstat(filepath.Join(h.themes, "current")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("current still exists after failed first apply: %v", err)
	}
}

func TestThemeDefaultRootFallsBackToHome(t *testing.T) {
	h := newThemeHarness(t)
	defaultThemes := filepath.Join(h.home, ".local", "share", "moonarch", "themes")
	h.themes = defaultThemes
	h.makeBundle("tokyo-night")

	cmd := newThemeCommand(themeEnvironment{
		homeDir:   func() (string, error) { return h.home, nil },
		lookupEnv: func(string) string { return "" },
		run:       h.runExternal,
	})
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"--list"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("--list with default root error = %v", err)
	}
	if want := "tokyo-night\n"; out.String() != want {
		t.Errorf("--list output = %q, want %q", out.String(), want)
	}
}

func TestThemeRepositoryConsumersBindToCurrentTheme(t *testing.T) {
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}
	hyprland := readTestFile(t, filepath.Join(repoRoot, "home", ".config", "hypr", "hyprland.lua"))
	for _, want := range []string{
		`local theme_path = os.getenv("HOME") .. "/.local/share/moonarch/themes/current/hyprland.lua"`,
		"pcall(dofile, theme_path)",
		"hl.config(theme_config)",
		`hl.bind(mainMod .. " + SHIFT + T", hl.dsp.exec_cmd(seleneIpc .. "openThemes"))`,
		"qs -c selene",
	} {
		if !strings.Contains(hyprland, want) {
			t.Errorf("hyprland.lua lacks %q", want)
		}
	}

	autostart := autostartBlock(hyprland)
	if autostart == "" {
		t.Fatal("hyprland.lua has no hyprland.start autostart block")
	}
	for _, retired := range []string{"waybar", "dunst", "eww"} {
		if regexp.MustCompile(`(?i)\b` + retired + `\b`).MatchString(autostart) {
			t.Errorf("autostart block references retired %s", retired)
		}
	}
	if !regexp.MustCompile(`hl\.exec_cmd\("pgrep -x hypridle[^"]*\|\| hypridle`).MatchString(autostart) {
		t.Error("autostart block does not launch hypridle behind a pgrep liveness guard")
	}

	excludes := submoduleDirectories(t, repoRoot)
	sweepRetiredReferences(t, filepath.Join(repoRoot, "home"), excludes)

	ghostty := readTestFile(t, filepath.Join(repoRoot, "home", ".config", "ghostty", "config"))
	if !linePresent(ghostty, `config-file = "~/.local/share/moonarch/themes/current/ghostty.conf"`) {
		t.Error("ghostty config does not import the current theme")
	}
	ghosttyClean := readTestFile(t, filepath.Join(repoRoot, "home", ".config", "ghostty", "config-clean"))
	for _, line := range strings.Split(ghosttyClean, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "config-file") && strings.Contains(line, "=") {
			t.Errorf("ghostty config-clean overrides config-file: %q", line)
		}
	}
}

func readTestFile(t *testing.T, path string) string {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(content)
}

func linePresent(content, want string) bool {
	for _, line := range strings.Split(content, "\n") {
		if line == want {
			return true
		}
	}
	return false
}

// autostartBlock returns the text of the hl.on("hyprland.start", ...) block up
// to the terminating "end)" line, matching the retired-stack assertions.
func autostartBlock(hyprland string) string {
	lines := strings.Split(hyprland, "\n")
	start := -1
	for i, line := range lines {
		if strings.Contains(line, `hl.on("hyprland.start"`) {
			start = i
			break
		}
	}
	if start < 0 {
		return ""
	}
	var block []string
	for _, line := range lines[start:] {
		block = append(block, line)
		if strings.HasPrefix(line, "end)") {
			break
		}
	}
	return strings.Join(block, "\n")
}

// submoduleDirectories returns the basename of every submodule path declared in
// .gitmodules so the retired-stack sweep skips vendored worktrees.
func submoduleDirectories(t *testing.T, repoRoot string) map[string]bool {
	t.Helper()
	content := readTestFile(t, filepath.Join(repoRoot, ".gitmodules"))
	dirs := map[string]bool{}
	for _, line := range strings.Split(content, "\n") {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "path = ") {
			continue
		}
		path := strings.TrimSpace(strings.TrimPrefix(trimmed, "path = "))
		if path != "" {
			dirs[filepath.Base(path)] = true
		}
	}
	return dirs
}

// sweepRetiredReferences mirrors the shell suite's grep sweep over home/:
// case-insensitive substring eww/dunst and word rofi, skipping binary files and
// submodule directories.
func sweepRetiredReferences(t *testing.T, home string, excludes map[string]bool) {
	t.Helper()
	ewwDunst := regexp.MustCompile(`(?i)eww|dunst`)
	rofi := regexp.MustCompile(`(?i)\brofi\b`)
	err := filepath.WalkDir(home, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			if path != home && excludes[entry.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.Type()&os.ModeSymlink != 0 {
			// grep -rI ignores symlinks it cannot read as files, such as the
			// themes root's current link pointing at a bundle directory.
			target, statErr := os.Stat(path)
			if statErr != nil || !target.Mode().IsRegular() {
				return nil
			}
		} else if !entry.Type().IsRegular() {
			return nil
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if bytes.IndexByte(content, 0) >= 0 {
			return nil
		}
		text := string(content)
		if ewwDunst.MatchString(text) {
			t.Errorf("%s still references a retired widget host or notification daemon", path)
		}
		if rofi.MatchString(text) {
			t.Errorf("%s still references the retired Rofi launcher", path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("sweep home/: %v", err)
	}
}
