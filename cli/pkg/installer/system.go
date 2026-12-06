package installer

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func SetupShell() error {
	progressf("Changing default shell to zsh...")
	zshPath, err := exec.LookPath("zsh")
	if err != nil {
		return fmt.Errorf("zsh not found: %w", err)
	}

	shell := os.Getenv("SHELL")
	if shell != zshPath {
		if err := runCommand("chsh", "-s", zshPath); err != nil {
			return fmt.Errorf("error changing shell: %w", err)
		}
		progressf("Shell changed to zsh. Restart your session for it to take effect.")
		return nil
	}
	progressf("zsh is already the default shell.")
	return nil
}

func copyDirectoryContents(source, destination string) error {
	entries, err := os.ReadDir(source)
	if err != nil {
		return fmt.Errorf("read directory %q: %w", source, err)
	}
	for _, entry := range entries {
		if err := copyPath(filepath.Join(source, entry.Name()), filepath.Join(destination, entry.Name())); err != nil {
			return err
		}
	}
	return nil
}

func copyPath(source, destination string) error {
	if err := rejectDestinationSymlinks(destination); err != nil {
		return err
	}
	info, err := os.Lstat(source)
	if err != nil {
		return fmt.Errorf("stat %q: %w", source, err)
	}
	if info.IsDir() {
		if err := os.MkdirAll(destination, info.Mode().Perm()); err != nil {
			return fmt.Errorf("mkdir %q: %w", destination, err)
		}
		entries, err := os.ReadDir(source)
		if err != nil {
			return fmt.Errorf("read directory %q: %w", source, err)
		}
		for _, entry := range entries {
			if err := copyPath(filepath.Join(source, entry.Name()), filepath.Join(destination, entry.Name())); err != nil {
				return err
			}
		}
		return os.Chmod(destination, info.Mode().Perm())
	}
	if info.Mode()&os.ModeSymlink != 0 {
		link, err := os.Readlink(source)
		if err != nil {
			return fmt.Errorf("read symlink %q: %w", source, err)
		}
		if err := os.Symlink(link, destination); err != nil {
			return fmt.Errorf("create symlink %q: %w", destination, err)
		}
		return nil
	}
	input, err := os.Open(source)
	if err != nil {
		return fmt.Errorf("open %q: %w", source, err)
	}
	defer input.Close()
	output, err := os.OpenFile(destination, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode().Perm())
	if err != nil {
		return fmt.Errorf("create %q: %w", destination, err)
	}
	_, copyErr := io.Copy(output, input)
	closeErr := output.Close()
	if copyErr != nil {
		return fmt.Errorf("copy %q: %w", source, copyErr)
	}
	if closeErr != nil {
		return fmt.Errorf("close %q: %w", destination, closeErr)
	}
	return nil
}

func rejectDestinationSymlinks(destination string) error {
	current := filepath.Clean(destination)
	for {
		info, err := os.Lstat(current)
		if err == nil {
			if info.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("refusing destination symlink %q", current)
			}
		} else if !os.IsNotExist(err) {
			return fmt.Errorf("inspect destination %q: %w", current, err)
		}
		parent := filepath.Dir(current)
		if parent == current {
			break
		}
		current = parent
	}
	return nil
}

func InstallFontsAndCursors(dotfilesDir string) error {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("error resolving home: %w", err)
	}

	progressf("Installing fonts and cache...")
	fontsDir := filepath.Join(homeDir, ".local", "share", "fonts")
	if err := os.MkdirAll(fontsDir, 0755); err != nil {
		return fmt.Errorf("error creating fonts directory: %w", err)
	}

	if err := copyDirectoryContents(filepath.Join(dotfilesDir, "assets", "fonts"), fontsDir); err != nil {
		return fmt.Errorf("error copying fonts: %w", err)
	}
	if err := runCommand("fc-cache", "-f"); err != nil {
		return fmt.Errorf("error updating font cache: %w", err)
	}

	progressf("Installing cursor theme...")
	iconsDir := filepath.Join(homeDir, ".local", "share", "icons")
	if err := os.MkdirAll(iconsDir, 0755); err != nil {
		return fmt.Errorf("error creating icons directory: %w", err)
	}
	if err := copyDirectoryContents(filepath.Join(dotfilesDir, "assets", "icons"), iconsDir); err != nil {
		return fmt.Errorf("error copying cursors: %w", err)
	}

	return nil
}

func EnableServices() error {
	progressf("Enabling services...")

	if err := enablePowerProfiles(runCommand, DetectPowerProfiles); err != nil {
		return err
	}

	if err := runCommand("sudo", "systemctl", "enable", "--now", "upower"); err != nil {
		return fmt.Errorf("error enabling upower: %w", err)
	}
	return nil
}

func enablePowerProfiles(run func(string, ...string) error, detect func() PowerProfilesState) error {
	state := detect()
	if state.TLPActive {
		progressf("TLP detected and active. Skipping power-profiles-daemon to avoid conflicts.")
		return nil
	}

	for _, action := range powerProfilesActions(state) {
		if err := run(action.Command.Name, action.Command.Args...); err != nil {
			return fmt.Errorf("error running %s: %w", action.Description, err)
		}
	}
	return nil
}

// SetupEnvVars escribe las variables de entorno de Qt y Wayland en /etc/profile.d/
func SetupEnvVars() error {
	progressf("Configuring environment variables in /etc/profile.d/...")

	qtTheme := `export QT_QPA_PLATFORMTHEME=qt5ct
export QT_STYLE_OVERRIDE=kvantum
`
	waylandVars := `export MOZ_ENABLE_WAYLAND=1
export GDK_BACKEND=wayland,x11,*
`

	files := map[string]string{
		"/etc/profile.d/qt-theme.sh":     qtTheme,
		"/etc/profile.d/wayland-vars.sh": waylandVars,
	}

	for path, content := range files {
		if err := commandRun(commandSpec{Name: "sudo", Args: []string{"tee", path}, Stdin: strings.NewReader(content)}); err != nil {
			return fmt.Errorf("error writing %s: %w", path, err)
		}
		if err := runCommand("sudo", "chmod", "+x", path); err != nil {
			return fmt.Errorf("error applying permissions to %s: %w", path, err)
		}
	}

	progressf("✓ Environment variables configured.")
	return nil
}

// InitSubmodules inicializa los submódulos de Git (plugins de Neovim, zsh, etc.)
func InitSubmodules(dotfilesDir string) error {
	progressf("Initializing Git submodules...")
	if err := commandRun(commandSpec{Name: "git", Args: []string{"submodule", "update", "--init", "--recursive"}, Dir: dotfilesDir, Stdin: os.Stdin}); err != nil {
		return fmt.Errorf("error initializing submodules: %w", err)
	}
	progressf("✓ Submodules initialized.")
	return nil
}

// EnsureZshDirs crea los directorios de caché e historial de zsh
func EnsureZshDirs() error {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	zshDir := filepath.Join(homeDir, ".config", "zsh")
	if err := os.MkdirAll(zshDir, 0755); err != nil {
		return fmt.Errorf("error creating ~/.config/zsh: %w", err)
	}
	progressf("✓ Directory ~/.config/zsh is ready.")
	return nil
}

// EnableSSHAgent habilita ssh-agent como servicio de systemd --user
// y exporta SSH_AUTH_SOCK via /etc/profile.d/
func EnableSSHAgent() error {
	progressf("Enabling ssh-agent via systemd --user...")

	if err := runCommand("systemctl", "--user", "enable", "--now", "ssh-agent"); err != nil {
		return fmt.Errorf("error enabling ssh-agent.service: %w", err)
	}

	content := "# ssh-agent managed by systemd --user\nexport SSH_AUTH_SOCK=\"$XDG_RUNTIME_DIR/ssh-agent.socket\"\n"
	if err := commandRun(commandSpec{Name: "sudo", Args: []string{"tee", "/etc/profile.d/ssh-agent.sh"}, Stdin: strings.NewReader(content)}); err != nil {
		return fmt.Errorf("error writing /etc/profile.d/ssh-agent.sh: %w", err)
	}
	if err := runCommand("sudo", "chmod", "+x", "/etc/profile.d/ssh-agent.sh"); err != nil {
		return err
	}

	progressf("✓ SSH agent enabled. Restart your session for it to take effect.")
	return nil
}
