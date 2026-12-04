package cmd

import (
	"path/filepath"
	"strings"
	"testing"
)

// El árbol de la shell (Selene) nunca es un target del plan, ni siquiera
// cuando un manifiesto retenido todavía lo declara: un rollback o la
// aplicación de un tag pre-cambio no puede escribir un árbol que Selene
// posee y actualiza. La exclusión es estructural, no depende del catálogo.
func TestShellTreeNeverPlanTargetEvenIfManifestDeclaresIt(t *testing.T) {
	t.Parallel()

	artifactRoot, home, manifest := writeUserOwnedArtifactTree(t, "artifact-settings", "artifact-shell", "artifact-zsh")
	configPlan, _, err := buildConfigPlan(artifactRoot, home, manifest, nil, nil)
	if err != nil {
		t.Fatalf("build config plan: %v", err)
	}

	for _, target := range configPlan.ManagedTargets() {
		if strings.Contains(filepath.ToSlash(target.Destination), "/.config/quickshell") {
			t.Errorf("plan targets the shell tree %q although no manifest may make it ours", target.Destination)
		}
	}
}

// La exclusión es del árbol de la shell, no de home/.config: un manifiesto
// que declara rutas hermanas sigue produciendo sus targets.
func TestShellTreeExclusionLeavesSiblingTargetsIntact(t *testing.T) {
	t.Parallel()

	artifactRoot, home, manifest := writeUserOwnedArtifactTree(t, "artifact-settings", "artifact-shell", "artifact-zsh")
	configPlan, _, err := buildConfigPlan(artifactRoot, home, manifest, nil, nil)
	if err != nil {
		t.Fatalf("build config plan: %v", err)
	}

	var sawMoonarch, sawZshrc bool
	for _, target := range configPlan.ManagedTargets() {
		suffix := filepath.ToSlash(target.Destination)
		if strings.HasSuffix(suffix, "/.config/moonarch") {
			sawMoonarch = true
		}
		if strings.HasSuffix(suffix, "/.zshrc") {
			sawZshrc = true
		}
	}
	if !sawMoonarch || !sawZshrc {
		t.Fatalf("plan lost declared sibling targets (moonarch=%v, zshrc=%v)", sawMoonarch, sawZshrc)
	}
}
