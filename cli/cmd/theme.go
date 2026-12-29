package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/spf13/cobra"
)

const (
	themePickerUnavailableMessage = "Selene theme picker is unavailable; use --list and --apply <theme-id> to change the theme"
	themesRootUnavailableMessage  = "MoonArch themes root is unavailable: %s"
	currentLinkInvalidMessage     = "MoonArch current link is invalid"
	themeInvalidMessage           = "MoonArch theme is invalid: %s"
	themeReloadFailedMessage      = "MoonArch theme reload failed; restored the previous theme"
)

// themeIDPattern mirrors the shell selector's id_pattern: lowercase
// alphanumeric ids that may contain inner dashes.
var themeIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

var themeRequiredFiles = []string{"hyprland.conf", "hyprland.lua", "ghostty.conf", "quickshell.json"}

// themeUsageError signals a malformed theme subcommand invocation: it prints
// the usage line and exits with status 2.
type themeUsageError struct{}

func (themeUsageError) Error() string {
	return "usage: moonarch theme [--list | --apply theme-id | theme-id]"
}

// themeEnvironment is the injectable seam of the theme subcommand: the home
// directory lookup, the environment lookup and the external command runner
// used for Hyprland and Quickshell integration.
type themeEnvironment struct {
	homeDir   func() (string, error)
	lookupEnv func(string) string
	run       func(ctx context.Context, name string, args ...string) error
}

func newThemeEnvironment() themeEnvironment {
	return themeEnvironment{
		homeDir:   os.UserHomeDir,
		lookupEnv: os.Getenv,
		run: func(ctx context.Context, name string, args ...string) error {
			return exec.CommandContext(ctx, name, args...).Run()
		},
	}
}

var themeCmd = newThemeCommand(newThemeEnvironment())

func init() {
	rootCmd.AddCommand(themeCmd)
}

func newThemeCommand(env themeEnvironment) *cobra.Command {
	cmd := &cobra.Command{
		Use:                "theme [--list | --apply theme-id | theme-id]",
		Short:              "List, apply or pick MoonArch themes",
		Long:               "List valid MoonArch theme ids with --list, apply one by id (positionally or with --apply), or open the Selene theme picker with no arguments.",
		Args:               cobra.ArbitraryArgs,
		DisableFlagParsing: true,
		SilenceErrors:      true,
		SilenceUsage:       true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runTheme(cmd, args, env)
		},
	}
	return cmd
}

func runTheme(cmd *cobra.Command, args []string, env themeEnvironment) error {
	if len(args) == 1 && (args[0] == "-h" || args[0] == "--help") {
		return cmd.Help()
	}
	root, err := resolveThemesRoot(env)
	if err != nil {
		return err
	}

	// Argument dispatch mirrors the shell selector token for token, including
	// error precedence: more than two tokens is a usage error before current is
	// validated, --list runs before current is validated, and every other
	// malformed form is reported only after current validates.
	if len(args) > 2 {
		return themeUsageError{}
	}
	if len(args) >= 1 && args[0] == "--list" {
		if len(args) != 1 {
			return themeUsageError{}
		}
		return listThemes(cmd, root)
	}
	prior, err := validateCurrentTheme(root)
	if err != nil {
		return err
	}

	switch {
	case len(args) >= 1 && args[0] == "--apply":
		if len(args) != 2 || strings.HasPrefix(args[1], "-") {
			return themeUsageError{}
		}
		return applyTheme(cmd, root, prior, args[1], env)
	case len(args) == 1:
		if strings.HasPrefix(args[0], "-") {
			return themeUsageError{}
		}
		return applyTheme(cmd, root, prior, args[0], env)
	case len(args) == 0:
		if err := env.run(cmd.Context(), "qs", "-c", "selene", "ipc", "call", "selene", "openThemes"); err != nil {
			return errors.New(themePickerUnavailableMessage)
		}
		return nil
	default:
		return themeUsageError{}
	}
}

// resolveThemesRoot resolves the configured themes root the way the shell
// selector did: MOONARCH_THEMES_ROOT when set, else
// $HOME/.local/share/moonarch/themes, and it must resolve to an existing
// directory. The reported path is always the raw path as configured.
func resolveThemesRoot(env themeEnvironment) (string, error) {
	raw := env.lookupEnv("MOONARCH_THEMES_ROOT")
	if raw == "" {
		home, err := env.homeDir()
		if err != nil {
			return "", fmt.Errorf("resolve MoonArch themes root: %w", err)
		}
		raw = filepath.Join(home, ".local", "share", "moonarch", "themes")
	}
	abs, err := filepath.Abs(raw)
	if err != nil {
		return "", fmt.Errorf(themesRootUnavailableMessage, raw)
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", fmt.Errorf(themesRootUnavailableMessage, raw)
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf(themesRootUnavailableMessage, raw)
	}
	return resolved, nil
}

// validateCurrentTheme validates the current link: it may be absent,
// otherwise it must be a symlink whose target is a relative valid theme id
// with a valid bundle behind it. It returns the prior id (empty when the link
// is absent).
func validateCurrentTheme(root string) (string, error) {
	currentPath := filepath.Join(root, "current")
	info, err := os.Lstat(currentPath)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", errors.New(currentLinkInvalidMessage)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		return "", errors.New(currentLinkInvalidMessage)
	}
	target, err := os.Readlink(currentPath)
	if err != nil {
		return "", errors.New(currentLinkInvalidMessage)
	}
	if filepath.IsAbs(target) || !themeIDPattern.MatchString(target) {
		return "", errors.New(currentLinkInvalidMessage)
	}
	if !validateThemeBundle(root, target) {
		return "", errors.New(currentLinkInvalidMessage)
	}
	return target, nil
}

// listThemes prints every theme id whose bundle validates, one per line,
// sorted, with no side effects.
func listThemes(cmd *cobra.Command, root string) error {
	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	var ids []string
	for _, entry := range entries {
		info, statErr := os.Stat(filepath.Join(root, entry.Name()))
		if statErr != nil || !info.IsDir() {
			continue
		}
		if validateThemeBundle(root, entry.Name()) {
			ids = append(ids, entry.Name())
		}
	}
	sort.Strings(ids)
	for _, id := range ids {
		fmt.Fprintln(cmd.OutOrStdout(), id)
	}
	return nil
}

// applyTheme validates the bundle, atomically replaces the current link and
// reloads the consumers. A required Hyprland reload failure restores the
// previous link (or removes it when there was none) before running a
// best-effort refresh and reporting the failure.
func applyTheme(cmd *cobra.Command, root, prior, id string, env themeEnvironment) error {
	if !validateThemeBundle(root, id) {
		return fmt.Errorf(themeInvalidMessage, id)
	}
	currentPath := filepath.Join(root, "current")
	if err := rewriteThemeLink(currentPath, id); err != nil {
		return err
	}
	if err := env.run(cmd.Context(), "hyprctl", "reload"); err != nil {
		if restoreErr := restoreCurrentLink(currentPath, prior); restoreErr != nil {
			return restoreErr
		}
		_ = env.run(cmd.Context(), "hyprctl", "reload")
		_ = env.run(cmd.Context(), "qs", "-c", "selene", "ipc", "call", "selene", "themeReload")
		return errors.New(themeReloadFailedMessage)
	}
	_ = env.run(cmd.Context(), "qs", "-c", "selene", "ipc", "call", "selene", "themeReload")
	return nil
}

func restoreCurrentLink(currentPath, prior string) error {
	if prior != "" {
		return rewriteThemeLink(currentPath, prior)
	}
	if err := os.Remove(currentPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove theme current link: %w", err)
	}
	return nil
}

// validateThemeBundle mirrors the shell selector's validate_bundle: the id
// matches the pattern, the bundle directory resolves exactly to
// <root>/<id> as a directory, manifest.toml resolves inside the bundle as a
// regular file carrying the exact line `id = "<id>"`, and every required file
// resolves inside the bundle as a regular file.
func validateThemeBundle(root, id string) bool {
	if !themeIDPattern.MatchString(id) {
		return false
	}
	candidate := filepath.Join(root, id)
	resolved, err := filepath.EvalSymlinks(candidate)
	if err != nil || resolved != candidate {
		return false
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.IsDir() {
		return false
	}
	if !themeFileInside(candidate, "manifest.toml") {
		return false
	}
	content, err := os.ReadFile(filepath.Join(candidate, "manifest.toml"))
	if err != nil {
		return false
	}
	if !slices.Contains(strings.Split(string(content), "\n"), `id = "`+id+`"`) {
		return false
	}
	for _, name := range themeRequiredFiles {
		if !themeFileInside(candidate, name) {
			return false
		}
	}
	return true
}

// themeFileInside reports whether the named entry inside bundle resolves, by
// symlinks, to a regular file that stays inside the bundle directory.
func themeFileInside(bundle, name string) bool {
	path := filepath.Join(bundle, name)
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return false
	}
	if resolved != bundle && !strings.HasPrefix(resolved, bundle+string(filepath.Separator)) {
		return false
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	return true
}
