package installer

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MrUse77/dots-cli/pkg/installer/plan"
	"github.com/MrUse77/dots-cli/pkg/installer/transaction"
)

func TestActionCatalogSystemOperationsAreOrderedAndNonExecuting(t *testing.T) {
	actions, err := NewActionCatalog().ExternalActions(t.TempDir(), t.TempDir(), plan.Options{EnableSSHAgent: true})
	if err != nil {
		t.Fatal(err)
	}
	for i, action := range actions {
		if action.Order != i {
			t.Errorf("action %d has order %d", i, action.Order)
		}
		if action.Command.Name == "sh" && len(action.Command.Args) > 0 && action.Command.Args[0] == "-c" {
			t.Errorf("action %d constructs a shell command: %#v", i, action.Command)
		}
	}
}

func TestActionCatalogDoesNotContainProfileTeeActions(t *testing.T) {
	actions, err := NewActionCatalog().ExternalActions(t.TempDir(), t.TempDir(), plan.Options{EnableSSHAgent: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, action := range actions {
		if action.Command.Name == "sudo" && len(action.Command.Args) >= 2 && action.Command.Args[0] == "tee" && strings.HasPrefix(action.Command.Args[1], "/etc/profile.d/") {
			t.Errorf("profile action must not consume stdin: %#v", action.Command)
		}
	}
}

func TestActionCatalogSSHAgentOptionNoLongerAddsAction(t *testing.T) {
	withoutSSHAgent, err := NewActionCatalog().ExternalActions(t.TempDir(), t.TempDir(), plan.Options{})
	if err != nil {
		t.Fatal(err)
	}
	withSSHAgent, err := NewActionCatalog().ExternalActions(t.TempDir(), t.TempDir(), plan.Options{EnableSSHAgent: true})
	if err != nil {
		t.Fatal(err)
	}
	// SSH agent is now handled via .zshrc, not via systemd.
	if len(withSSHAgent) != len(withoutSSHAgent) {
		t.Fatalf("SSH agent option changed action count by %d, want 0", len(withSSHAgent)-len(withoutSSHAgent))
	}
}

func TestPowerProfilesActionsRespectTLPAndMaskedUnits(t *testing.T) {
	tests := []struct {
		name         string
		state        PowerProfilesState
		descriptions []string
		commands     [][]string
	}{
		{
			name:  "active TLP skips conflicting service",
			state: PowerProfilesState{TLPActive: true},
		},
		{
			name:         "masked service is unmasked before enabling",
			state:        PowerProfilesState{Masked: true},
			descriptions: []string{"unmask power profiles", "enable power profiles"},
			commands: [][]string{
				{"sudo", "systemctl", "unmask", "power-profiles-daemon.service"},
				{"sudo", "systemctl", "enable", "--now", "power-profiles-daemon.service"},
			},
		},
		{
			name:         "unmasked service is enabled directly",
			descriptions: []string{"enable power profiles"},
			commands:     [][]string{{"sudo", "systemctl", "enable", "--now", "power-profiles-daemon.service"}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			actions := powerProfilesActions(tt.state)
			if len(actions) != len(tt.descriptions) {
				t.Fatalf("actions = %d, want %d: %#v", len(actions), len(tt.descriptions), actions)
			}
			for i, want := range tt.descriptions {
				if actions[i].Description != want {
					t.Errorf("action %d description = %q, want %q", i, actions[i].Description, want)
				}
				if !sameStrings(actions[i].Command.Name, actions[i].Command.Args, tt.commands[i]) {
					t.Errorf("action %d command = %#v, want %v", i, actions[i].Command, tt.commands[i])
				}
			}
		})
	}
}

func TestActionCatalogAppliesPowerProfilesState(t *testing.T) {
	actions, err := NewActionCatalogWithPowerProfiles(PowerProfilesState{TLPActive: true}).ExternalActions(t.TempDir(), t.TempDir(), plan.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, action := range actions {
		if strings.Contains(action.Description, "power profiles") {
			t.Fatalf("TLP-active plan must omit power-profile actions: %#v", action)
		}
	}
}

func TestDetectPowerProfilesReadsTLPAndMaskState(t *testing.T) {
	state := detectPowerProfiles(func(args ...string) (string, error) {
		if len(args) == 3 && args[0] == "is-active" {
			return "", nil
		}
		return "masked-runtime\n", os.ErrInvalid
	})
	if !state.TLPActive || !state.Masked {
		t.Fatalf("state = %#v, want active TLP and masked unit", state)
	}
}

func TestEnablePowerProfilesUsesSafeCommandOrder(t *testing.T) {
	var got [][]string
	run := func(name string, args ...string) error {
		got = append(got, append([]string{name}, args...))
		return nil
	}
	if err := enablePowerProfiles(run, func() PowerProfilesState { return PowerProfilesState{Masked: true} }); err != nil {
		t.Fatal(err)
	}
	want := [][]string{
		{"sudo", "systemctl", "unmask", "power-profiles-daemon.service"},
		{"sudo", "systemctl", "enable", "--now", "power-profiles-daemon.service"},
	}
	if len(got) != len(want) || !sameCommandLists(got, want) {
		t.Fatalf("commands = %v, want %v", got, want)
	}
}

func sameStrings(name string, args []string, want []string) bool {
	got := append([]string{name}, args...)
	return len(got) == len(want) && sameStringSlice(got, want)
}

func sameCommandLists(got, want [][]string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if !sameStringSlice(got[i], want[i]) {
			return false
		}
	}
	return true
}

func sameStringSlice(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func TestManagedTargetsIncludeFontsAndCursors(t *testing.T) {
	targets, err := NewActionCatalog().ManagedTargets("/repo", "/home/test", plan.Options{})
	if err != nil {
		t.Fatal(err)
	}
	fonts, icons := false, false
	for _, target := range targets {
		if target.Kind != plan.CopyTree {
			continue
		}
		switch target.Destination {
		case "/home/test/.local/share/fonts":
			fonts = true
		case "/home/test/.local/share/icons":
			icons = true
		}
	}
	if !fonts || !icons {
		t.Fatalf("font and cursor directories must both be managed targets: fonts=%v icons=%v", fonts, icons)
	}
}

func TestManagedTargetsIncludeMoonArchRuntimeTrees(t *testing.T) {
	targets, err := NewActionCatalog().ManagedTargets("/repo", "/home/test", plan.Options{})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"/repo/home/.local/share/moonarch/themes": "/home/test/.local/share/moonarch/themes"}
	for source, destination := range want {
		found := false
		for _, target := range targets {
			if target.Source == source && target.Destination == destination && target.Kind == plan.CopyTree {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("missing MoonArch CopyTree target %q -> %q", source, destination)
		}
	}
}

func TestCleanHomeCopyTreePreservesRelativeMoonArchCurrentLink(t *testing.T) {
	repo := t.TempDir()
	home := t.TempDir()
	source := filepath.Join(repo, "home", ".local", "share", "moonarch", "themes")
	if err := os.MkdirAll(filepath.Join(source, "tokyo-night"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "tokyo-night", "manifest.toml"), []byte("id = \"tokyo-night\"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("tokyo-night", filepath.Join(source, "current")); err != nil {
		t.Fatal(err)
	}

	destination := filepath.Join(home, ".local", "share", "moonarch", "themes")
	if err := os.MkdirAll(filepath.Dir(destination), 0755); err != nil {
		t.Fatal(err)
	}
	target := plan.Target{
		Source:      source,
		Destination: destination,
		Kind:        plan.CopyTree,
		PreState:    plan.PreState{Type: plan.StateAbsent},
		BackupPath:  plan.BackupPath(filepath.Dir(destination), "moonarch-test", destination),
	}
	installationPlan, err := plan.NewInstallationPlan("moonarch-test", []plan.Target{target})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := transaction.New(installationPlan).Execute(); err != nil {
		t.Fatal(err)
	}
	link, err := os.Readlink(filepath.Join(destination, "current"))
	if err != nil {
		t.Fatal(err)
	}
	if link != "tokyo-night" {
		t.Fatalf("current link = %q, want relative tokyo-night", link)
	}
}

func TestExternalActions_RepositoryAndHomeScopedCommands(t *testing.T) {
	repo := t.TempDir()
	home := t.TempDir()

	actions, err := NewActionCatalog().ExternalActions(repo, home, plan.Options{})
	if err != nil {
		t.Fatalf("ExternalActions() error = %v", err)
	}

	found := map[string]bool{}
	for _, a := range actions {
		switch a.Description {
		case "update git submodules":
			found["submodules"] = true
			if a.Command.Dir != repo {
				t.Errorf("submodules Dir = %q, want repo root %q", a.Command.Dir, repo)
			}
		case "create zsh configuration directory":
			found["zsh-mkdir"] = true
			want := filepath.Join(home, ".config", "zsh")
			if len(a.Command.Args) != 2 || a.Command.Args[1] != want {
				t.Errorf("zsh mkdir args = %v, want [\"-p\" %q]", a.Command.Args, want)
			}
		}
	}
	for name := range found {
		if !found[name] {
			t.Errorf("action %q not found", name)
		}
	}
}

// captureInstallerOutput pipes os.Stdout and os.Stderr, swaps the package
// output writer and the command boundary, runs fn, and returns what the user
// would see. Both real streams must come back empty: the same technique
// progress_test.go uses for the executor.
func captureInstallerOutput(t *testing.T, fn func()) string {
	t.Helper()
	stdoutR, stdoutW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stderrR, stderrW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	savedOut, savedErr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = stdoutW, stderrW

	var buf strings.Builder
	outRestore := SetOutput(&buf)
	runRestore := setCommandRunner(func(commandSpec) error { return nil })

	fn()

	os.Stdout, os.Stderr = savedOut, savedErr
	runRestore()
	outRestore()
	stdoutW.Close()
	stderrW.Close()
	var leakedOut, leakedErr bytes.Buffer
	_, err = io.Copy(&leakedOut, stdoutR)
	if err != nil {
		t.Fatal(err)
	}
	_, err = io.Copy(&leakedErr, stderrR)
	if err != nil {
		t.Fatal(err)
	}
	stdoutR.Close()
	stderrR.Close()
	if leakedOut.Len() != 0 || leakedErr.Len() != 0 {
		t.Fatalf("progress leaked to the real streams: stdout %q stderr %q", leakedOut.String(), leakedErr.String())
	}
	return buf.String()
}

// stubPathBinaries puts exit-0 stub executables on PATH so LookPath-based
// detection sees them while the swapped command boundary keeps them from
// ever running.
func stubPathBinaries(t *testing.T, names ...string) {
	t.Helper()
	binDir := t.TempDir()
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(binDir, name), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", binDir)
}

// assertEnglishProgress checks the captured progress for the expected lines
// and rejects Spanish text and emoji: S14 extended to the installer's own
// output (glyph vocabulary §3: no emoji; ✓ is the shipped progress marker).
func assertEnglishProgress(t *testing.T, got string, want []string) {
	t.Helper()
	for _, line := range want {
		if !strings.Contains(got, line) {
			t.Errorf("progress missing %q:\n%s", line, got)
		}
	}
	for _, banned := range []string{"✅", "á", "é", "í", "ó", "ú", "ñ", "¿", "¡"} {
		if strings.Contains(got, banned) {
			t.Errorf("progress contains banned %q:\n%s", banned, got)
		}
	}
}

// TestLegacyInstallers_ProgressGoesToSwappedWriterInEnglish proves the
// seam: every user-facing progress line lands on the swapped writer in
// English, and os.Stdout/os.Stderr stay empty.
func TestLegacyInstallers_ProgressGoesToSwappedWriterInEnglish(t *testing.T) {
	tests := []struct {
		name  string
		setup func(t *testing.T)
		call  func() error
		want  []string
	}{
		{
			name: "SetupShell",
			setup: func(t *testing.T) {
				stubPathBinaries(t, "zsh")
				t.Setenv("SHELL", "/bin/other-shell")
			},
			call: SetupShell,
			want: []string{
				"Changing default shell to zsh...",
				"Shell changed to zsh. Restart your session for it to take effect.",
			},
		},
		{
			name: "UpdateAndInstallBase",
			call: UpdateAndInstallBase,
			want: []string{"Updating system and installing base-devel and git..."},
		},
		{
			name:  "InstallParu already installed",
			setup: func(t *testing.T) { stubPathBinaries(t, "paru") },
			call:  InstallParu,
			want:  []string{"paru is already installed."},
		},
		{
			name: "InstallFontsAndCursors",
			setup: func(t *testing.T) {
				home := t.TempDir()
				t.Setenv("HOME", home)
				repo := t.TempDir()
				for _, asset := range []string{"fonts", "icons"} {
					dir := filepath.Join(repo, "assets", asset)
					if err := os.MkdirAll(dir, 0o755); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(filepath.Join(dir, "sample"), []byte("x"), 0o644); err != nil {
						t.Fatal(err)
					}
				}
				t.Setenv("DOTFILES_TEST_DIR", repo)
			},
			call: func() error {
				repo := os.Getenv("DOTFILES_TEST_DIR")
				return InstallFontsAndCursors(repo)
			},
			want: []string{"Installing fonts and cache...", "Installing cursor theme..."},
		},
		{
			name: "EnableServices",
			call: EnableServices,
			want: []string{"Enabling services..."},
		},
		{
			name: "SetupEnvVars",
			call: SetupEnvVars,
			want: []string{
				"Configuring environment variables in /etc/profile.d/...",
				"✓ Environment variables configured.",
			},
		},
		{
			name: "InitSubmodules",
			call: func() error { return InitSubmodules(t.TempDir()) },
			want: []string{
				"Initializing Git submodules...",
				"✓ Submodules initialized.",
			},
		},
		{
			name: "EnsureZshDirs",
			setup: func(t *testing.T) {
				t.Setenv("HOME", t.TempDir())
			},
			call: EnsureZshDirs,
			want: []string{"✓ Directory ~/.config/zsh is ready."},
		},
		{
			name: "EnableSSHAgent",
			call: EnableSSHAgent,
			want: []string{
				"Enabling ssh-agent via systemd --user...",
				"✓ SSH agent enabled. Restart your session for it to take effect.",
			},
		},
		{
			name: "ApplyGSettings",
			call: ApplyGSettings,
			want: []string{"Applying GTK themes via gsettings..."},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.setup != nil {
				tt.setup(t)
			}
			var callErr error
			got := captureInstallerOutput(t, func() {
				callErr = tt.call()
			})
			if callErr != nil {
				t.Fatalf("%s error = %v", tt.name, callErr)
			}
			assertEnglishProgress(t, got, tt.want)
		})
	}
}

// Triangulation: the error strings the helpers produce are English too, and
// they follow the same seam.
func TestLegacyInstallers_ErrorPathsAreEnglish(t *testing.T) {
	tests := []struct {
		name  string
		setup func(t *testing.T)
		call  func() error
		want  []string
	}{
		{
			name: "InstallFontsAndCursors font cache failure",
			setup: func(t *testing.T) {
				home := t.TempDir()
				t.Setenv("HOME", home)
				repo := t.TempDir()
				for _, asset := range []string{"fonts", "icons"} {
					dir := filepath.Join(repo, "assets", asset)
					if err := os.MkdirAll(dir, 0o755); err != nil {
						t.Fatal(err)
					}
				}
				t.Setenv("DOTFILES_TEST_DIR", repo)
			},
			call: func() error {
				return InstallFontsAndCursors(os.Getenv("DOTFILES_TEST_DIR"))
			},
			want: []string{"error updating font cache: boom"},
		},
		{
			name: "SetupShell chsh failure",
			setup: func(t *testing.T) {
				stubPathBinaries(t, "zsh")
				t.Setenv("SHELL", "/bin/other-shell")
			},
			call: SetupShell,
			want: []string{"error changing shell: boom"},
		},
		{
			name: "SetupEnvVars tee failure",
			call: SetupEnvVars,
			want: []string{"error writing /etc/profile.d/", "boom"},
		},
		{
			name: "InitSubmodules failure",
			call: func() error { return InitSubmodules(t.TempDir()) },
			want: []string{"error initializing submodules: boom"},
		},
		{
			name: "EnableSSHAgent service failure",
			call: EnableSSHAgent,
			want: []string{"error enabling ssh-agent.service: boom"},
		},
		{
			name: "ApplyGSettings failure",
			call: ApplyGSettings,
			want: []string{"error configuring gsettings gtk-theme: boom"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.setup != nil {
				tt.setup(t)
			}
			var callErr error
			// The failing boundary replaces the succeeding one
			// captureInstallerOutput would install.
			restore := setCommandRunner(func(commandSpec) error { return errors.New("boom") })
			defer restore()
			stdoutR, stdoutW, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			stderrR, stderrW, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			savedOut, savedErr := os.Stdout, os.Stderr
			os.Stdout, os.Stderr = stdoutW, stderrW
			var buf strings.Builder
			outRestore := SetOutput(&buf)
			callErr = tt.call()
			os.Stdout, os.Stderr = savedOut, savedErr
			outRestore()
			stdoutW.Close()
			stderrW.Close()
			var leakedOut, leakedErr bytes.Buffer
			_, _ = io.Copy(&leakedOut, stdoutR)
			_, _ = io.Copy(&leakedErr, stderrR)
			stdoutR.Close()
			stderrR.Close()
			if leakedOut.Len() != 0 || leakedErr.Len() != 0 {
				t.Fatalf("progress leaked to the real streams: stdout %q stderr %q", leakedOut.String(), leakedErr.String())
			}
			if callErr == nil {
				t.Fatalf("%s expected an error", tt.name)
			}
			for _, want := range tt.want {
				if !strings.Contains(callErr.Error(), want) {
					t.Errorf("error %q missing %q", callErr.Error(), want)
				}
			}
			assertEnglishProgress(t, buf.String(), nil)
		})
	}
}

// The default writer is os.Stdout: with no SetOutput swap, the progress line
// reaches the real stdout and never stderr.
func TestLegacyInstallers_DefaultWriterIsStdout(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	stdoutR, stdoutW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stderrR, stderrW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	savedOut, savedErr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = stdoutW, stderrW
	callErr := EnsureZshDirs()
	os.Stdout, os.Stderr = savedOut, savedErr
	if callErr != nil {
		t.Fatalf("EnsureZshDirs error = %v", callErr)
	}
	stdoutW.Close()
	stderrW.Close()
	var out, errOut bytes.Buffer
	_, _ = io.Copy(&out, stdoutR)
	_, _ = io.Copy(&errOut, stderrR)
	stdoutR.Close()
	stderrR.Close()
	if !strings.Contains(out.String(), "✓ Directory ~/.config/zsh is ready.") {
		t.Fatalf("default writer must be os.Stdout, got %q", out.String())
	}
	if errOut.Len() != 0 {
		t.Errorf("stderr received %q", errOut.String())
	}
}

// A nil writer silences every line: nothing reaches the real streams.
func TestLegacyInstallers_NilWriterSilences(t *testing.T) {
	stdoutR, stdoutW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stderrR, stderrW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	savedOut, savedErr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = stdoutW, stderrW
	outRestore := SetOutput(nil)
	runRestore := setCommandRunner(func(commandSpec) error { return nil })
	callErr := UpdateAndInstallBase()
	os.Stdout, os.Stderr = savedOut, savedErr
	runRestore()
	outRestore()
	stdoutW.Close()
	stderrW.Close()
	var out, errOut bytes.Buffer
	_, _ = io.Copy(&out, stdoutR)
	_, _ = io.Copy(&errOut, stderrR)
	stdoutR.Close()
	stderrR.Close()
	if callErr != nil {
		t.Fatalf("UpdateAndInstallBase error = %v", callErr)
	}
	if out.Len() != 0 || errOut.Len() != 0 {
		t.Fatalf("nil writer must silence output: stdout %q stderr %q", out.String(), errOut.String())
	}
}
