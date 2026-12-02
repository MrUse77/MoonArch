package installer

import (
	"path/filepath"

	"github.com/MrUse77/dots-cli/pkg/installer/plan"
)

// ActionCatalog describes the installer operations without executing them.
type ActionCatalog struct {
	powerProfiles *PowerProfilesState
	paruAvailable bool
}

// NewActionCatalog returns the deterministic catalog used by the planner.
// Environment-dependent power-profile actions are omitted until state is supplied.
func NewActionCatalog() ActionCatalog { return ActionCatalog{} }

// NewActionCatalogWithParu includes paru availability in the planned actions.
func NewActionCatalogWithParu(paruAvailable bool) ActionCatalog {
	return ActionCatalog{paruAvailable: paruAvailable}
}

// NewActionCatalogWithPowerProfiles adds power-profile actions selected from
// the supplied read-only systemd state.
func NewActionCatalogWithPowerProfiles(state PowerProfilesState) ActionCatalog {
	return ActionCatalog{powerProfiles: &state}
}

// NewActionCatalogWithPowerProfilesAndParu includes detected system state in the catalog.
func NewActionCatalogWithPowerProfilesAndParu(state PowerProfilesState, paruAvailable bool) ActionCatalog {
	return ActionCatalog{powerProfiles: &state, paruAvailable: paruAvailable}
}

// BaseToolsAction returns the privileged action that updates the system and
// installs the base toolchain (including git). It is the same action used by
// the planner and by the clean-machine bootstrap before cloning.
func BaseToolsAction() plan.ExternalAction {
	return action("update system and install base tools", "sudo", []string{"pacman", "-Syu", "--noconfirm", "base-devel", "git"}, "privileged", true)
}

// PackageActions returns the repository-independent external actions for the
// package phase. Base tools are always first; repository-scoped actions such as
// submodule updates and power-profile probes are excluded.
func (catalog ActionCatalog) PackageActions(homeDir string, opts plan.Options) ([]plan.ExternalAction, error) {
	packages := collectPackages(opts)

	actions := []plan.ExternalAction{
		BaseToolsAction(),
	}
	if !catalog.paruAvailable {
		actions = append(actions, paruBootstrapActions()...)
	}
	actions = append(actions,
		action("install configured packages", "paru", append([]string{"-S", "--needed", "--noconfirm"}, packages...), "supply-chain", true),
		action("change default shell to zsh", "chsh", []string{"-s", "/usr/bin/zsh"}, "system", true),
		action("enable upower", "sudo", []string{"systemctl", "enable", "--now", "upower"}, "privileged", true),
		action("refresh font cache", "fc-cache", []string{"-f"}, "cache", false),
	)

	if opts.HasGroup(plan.GroupTheming) || len(opts.Groups) == 0 {
		actions = append(actions, gtkThemeActions()...)
	}

	for i := range actions {
		actions[i].Order = i
	}
	return actions, nil
}

// ConfigurationActions returns the repository-dependent external actions for the
// configuration phase. It receives discovered managed targets so it can avoid
// claiming paths the transaction owns, such as the zsh configuration directory.
func (catalog ActionCatalog) ConfigurationActions(repoRoot, homeDir string, opts plan.Options, managedTargets []plan.Target) ([]plan.ExternalAction, error) {
	actions := []plan.ExternalAction{}

	if catalog.powerProfiles != nil {
		actions = append(actions, powerProfilesActions(*catalog.powerProfiles)...)
	}

	zshDir := filepath.Join(homeDir, ".config", "zsh")
	if !targetOwnsPath(managedTargets, zshDir) {
		actions = append(actions, action("create zsh configuration directory", "mkdir", []string{"-p", zshDir}, "filesystem", false))
	}

	for i := range actions {
		actions[i].Order = i
	}
	return actions, nil
}

// targetOwnsPath reports whether a managed target destination equals, contains,
// or is contained by path, meaning the transaction owns the path and a separate
// filesystem action for it is redundant.
func targetOwnsPath(targets []plan.Target, path string) bool {
	path = filepath.Clean(path)
	for _, t := range targets {
		dest := filepath.Clean(t.Destination)
		if dest == path {
			return true
		}
		if isPathPrefix(dest, path) || isPathPrefix(path, dest) {
			return true
		}
	}
	return false
}

func isPathPrefix(a, b string) bool {
	prefix := a + string(filepath.Separator)
	return len(b) > len(prefix) && b[:len(prefix)] == prefix
}

// ExternalActions returns the selected external operations in execution order.
// repoRoot and homeDir anchor repository-scoped and home-scoped commands.
func (catalog ActionCatalog) ExternalActions(repoRoot, homeDir string, opts plan.Options) ([]plan.ExternalAction, error) {
	packages := collectPackages(opts)

	actions := []plan.ExternalAction{
		BaseToolsAction(),
	}
	if !catalog.paruAvailable {
		actions = append(actions, paruBootstrapActions()...)
	}
	actions = append(actions,
		action("install configured packages", "paru", append([]string{"-S", "--needed", "--noconfirm"}, packages...), "supply-chain", true),
		action("change default shell to zsh", "chsh", []string{"-s", "/usr/bin/zsh"}, "system", true),
	)

	submodules := action("update git submodules", "git", []string{"submodule", "update", "--init", "--recursive"}, "repository", true)
	submodules.Command.Dir = repoRoot
	actions = append(actions, submodules,
		action("create zsh configuration directory", "mkdir", []string{"-p", filepath.Join(homeDir, ".config", "zsh")}, "filesystem", false),
	)

	if catalog.powerProfiles != nil {
		actions = append(actions, powerProfilesActions(*catalog.powerProfiles)...)
	}
	actions = append(actions,
		action("enable upower", "sudo", []string{"systemctl", "enable", "--now", "upower"}, "privileged", true),
		action("refresh font cache", "fc-cache", []string{"-f"}, "cache", false),
	)

	if opts.HasGroup(plan.GroupTheming) || len(opts.Groups) == 0 {
		actions = append(actions, gtkThemeActions()...)
	}

	for i := range actions {
		actions[i].Order = i
	}
	return actions, nil
}

func paruBootstrapActions() []plan.ExternalAction {
	return []plan.ExternalAction{
		action("clean paru build directory", "rm", []string{"-rf", "--", paruBuildDir}, "filesystem", true),
		action("bootstrap paru", "git", []string{"clone", "https://aur.archlinux.org/paru.git", paruBuildDir}, "supply-chain", true),
		plan.ExternalAction{Description: "build and install paru", Command: plan.CommandSpec{Name: "makepkg", Args: []string{"-si", "--noconfirm"}, Dir: paruBuildDir}, Classification: "supply-chain", Irreversible: true},
	}
}

func gtkThemeActions() []plan.ExternalAction {
	settings := []struct{ key, value string }{
		{"gtk-theme", "TokyoNight-zk"},
		{"cursor-theme", "volantes_cursors"}, {"cursor-size", "24"},
		{"font-name", "CaskaydiaMono Nerd Font Mono Bold 10"}, {"color-scheme", "prefer-dark"},
	}
	actions := make([]plan.ExternalAction, len(settings))
	for i, setting := range settings {
		actions[i] = action("set "+setting.key, "gsettings", []string{"set", "org.gnome.desktop.interface", setting.key, setting.value}, "external", false)
	}
	return actions
}

// collectPackages builds the package list from the selected feature groups.
// Base packages are always included; optional groups add their own packages.
func collectPackages(opts plan.Options) []string {
	base := []string{
		"zsh", "stow", "unzip", "reflector", "cpio", "cmake", "meson",
		"thunar", "gvfs", "upower", "power-profiles-daemon",
	}

	groups := map[string][]string{
		plan.GroupHyprland: {
			"hyprland", "hyprlock", "hyprpaper", "hypridle", "hyprsunset",
			"hyprpolkitagent", "aur/quickshell-git",
			"xdg-desktop-portal-hyprland", "xdg-desktop-portal-gtk",
			"nwg-look",
		},
		plan.GroupDev: {
			"ghostty", "kitty", "zellij", "herdr-bin", "neovim", "yazi", "lazygit", "fnm",
		},
		plan.GroupCLI: {
			"fzf", "eza", "bat", "zoxide", "ripgrep", "fd",
			"wl-clipboard", "direnv",
		},
		plan.GroupTheming: {
			"qt5ct", "qt6ct", "kvantum", "oh-my-posh-bin",
		},
		plan.GroupAMD: {"corectrl"},
	}

	excludeSet := make(map[string]bool, len(opts.ExcludePackages))
	for _, p := range opts.ExcludePackages {
		excludeSet[p] = true
	}

	packages := make([]string, len(base))
	copy(packages, base)

	appendGroup := func(group string) {
		for _, p := range groups[group] {
			if !excludeSet[p] {
				packages = append(packages, p)
			}
		}
	}

	for _, group := range plan.AllGroups() {
		if opts.HasGroup(group) {
			appendGroup(group)
		}
	}

	// The GPU vendor group is never part of the default set: the vendor answer
	// in Options.GPUVendor (from the --vendor flag or the interactive prompt)
	// is the single source of truth that arms it.
	if opts.GPUVendor == plan.GPUVendorAMD {
		appendGroup(plan.GroupAMD)
	}

	// When no groups are selected at all (legacy mode), install the default
	// set but still respect exclusions. AllGroups is the same default set the
	// menu preselects, and it no longer contains the vendor group.
	if len(opts.Groups) == 0 {
		for _, group := range plan.AllGroups() {
			appendGroup(group)
		}
	}

	return packages
}

func action(description, name string, args []string, classification string, irreversible bool) plan.ExternalAction {
	return plan.ExternalAction{Description: description, Command: plan.CommandSpec{Name: name, Args: args}, Classification: classification, Irreversible: irreversible}
}

// ManagedTargets returns filesystem mutations for assets that were copied by the legacy installer.
func (ActionCatalog) ManagedTargets(repoRoot, homeDir string, _ plan.Options) ([]plan.Target, error) {
	return []plan.Target{
		{Source: filepath.Join(repoRoot, "assets", "fonts"), Destination: filepath.Join(homeDir, ".local", "share", "fonts"), Kind: plan.CopyTree},
		{Source: filepath.Join(repoRoot, "assets", "icons"), Destination: filepath.Join(homeDir, ".local", "share", "icons"), Kind: plan.CopyTree},
		{Source: filepath.Join(repoRoot, "home", ".local", "share", "moonarch", "themes"), Destination: filepath.Join(homeDir, ".local", "share", "moonarch", "themes"), Kind: plan.CopyTree},
	}, nil
}
