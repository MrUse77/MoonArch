package installer

import (
	"fmt"
	"os"
	"os/exec"
)

const paruBuildDir = "/tmp/paru-install"

// DetectParu reports whether paru is available on PATH.
func DetectParu() bool {
	_, err := exec.LookPath("paru")
	return err == nil
}

func UpdateAndInstallBase() error {
	progressf("Updating system and installing base-devel and git...")
	return runCommand("sudo", "pacman", "-Syu", "--noconfirm", "base-devel", "git")
}

func InstallParu() error {
	if DetectParu() {
		progressf("paru is already installed.")
		return nil
	}

	progressf("Installing paru (AUR helper)...")
	os.RemoveAll(paruBuildDir)
	if err := runCommand("git", "clone", "https://aur.archlinux.org/paru.git", paruBuildDir); err != nil {
		return fmt.Errorf("error cloning paru: %w", err)
	}

	if err := commandRun(commandSpec{Name: "makepkg", Args: []string{"-si", "--noconfirm"}, Dir: paruBuildDir, Stdin: os.Stdin}); err != nil {
		return fmt.Errorf("error building paru: %w", err)
	}
	return nil
}

// InstallPackages was deleted: it was dead code with no callers, and its
// hasAMD flag was the per-vendor mechanism retired by the GPU vendor question.
// The vendor answer now lives in plan.Options.GPUVendor and is resolved by
// collectPackages in catalog.go.
