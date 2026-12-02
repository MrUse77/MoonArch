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
	fmt.Println("Actualizando sistema e instalando base-devel y git...")
	return runCommand("sudo", "pacman", "-Syu", "--noconfirm", "base-devel", "git")
}

func InstallParu() error {
	if DetectParu() {
		fmt.Println("paru ya está instalado.")
		return nil
	}

	fmt.Println("Instalando paru (AUR helper)...")
	os.RemoveAll(paruBuildDir)
	if err := runCommand("git", "clone", "https://aur.archlinux.org/paru.git", paruBuildDir); err != nil {
		return fmt.Errorf("error clonando paru: %w", err)
	}

	cmd := exec.Command("makepkg", "-si", "--noconfirm")
	cmd.Dir = paruBuildDir
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Stdin = os.Stdin
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("error compilando paru: %w", err)
	}
	return nil
}

// InstallPackages was deleted: it was dead code with no callers, and its
// hasAMD flag was the per-vendor mechanism retired by the GPU vendor question.
// The vendor answer now lives in plan.Options.GPUVendor and is resolved by
// collectPackages in catalog.go.
