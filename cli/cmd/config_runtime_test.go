package cmd

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/MrUse77/dots-cli/pkg/installer/plan"
	"github.com/MrUse77/dots-cli/pkg/installer/transaction"
	"github.com/MrUse77/dots-cli/pkg/release"
)

// patchUserOwnedTreeBaseline recomputes a user-owned tree's expected pre-state
// from the retained artifact. The exclusion it builds while reading that
// artifact must cover the machine-local sidecars too, on the same basis the
// plan/preflight reader prunes them: a retained tree that carries a marker
// (a stray shipped by the edition, or a future artifact layout) otherwise
// becomes part of the patched expectation, and every read of the destination
// — which prunes the marker — reports the tree's own bookkeeping as drift.
func TestPatchUserOwnedTreeBaselineExcludesMachineLocalSidecars(t *testing.T) {
	t.Parallel()

	artifactRoot, home, _ := writeUserOwnedArtifactTree(t, "artifact-settings", "artifact-shell", "artifact-zsh")
	seleneTree := filepath.Join(artifactRoot, "home", ".config", "quickshell", "selene")
	if err := os.WriteFile(filepath.Join(seleneTree, release.SeleneMarkerName), []byte("name=selene\nowner=edition\nversion=v0.1.0\n"), 0o644); err != nil {
		t.Fatalf("write stray artifact marker: %v", err)
	}
	if err := os.WriteFile(filepath.Join(seleneTree, release.SeleneMarkerTempName), []byte("staged"), 0o644); err != nil {
		t.Fatalf("write stray artifact staged marker: %v", err)
	}

	dest := filepath.Join(home, ".config", "quickshell")
	pruned := append(release.PruneRelPaths("home/.config/quickshell"), release.MachineLocalTreePaths("home/.config/quickshell")...)
	excluded := map[string]struct{}{}
	for _, rel := range pruned {
		excluded[rel] = struct{}{}
	}
	recorded, err := plan.ReadPreStateExcluding(filepath.Join(artifactRoot, "home", ".config", "quickshell"), excluded)
	if err != nil {
		t.Fatalf("read recorded identity: %v", err)
	}
	markerBasis, err := plan.ReadPreStateExcluding(filepath.Join(artifactRoot, "home", ".config", "quickshell"), map[string]struct{}{"selene/shell.json": {}})
	if err != nil {
		t.Fatalf("read marker-including identity: %v", err)
	}
	if markerBasis.Digest == recorded.Digest {
		t.Fatal("fixture is degenerate: the marker must change the whole-tree digest")
	}

	inventory := &transaction.Inventory{
		FormatVersion:     transaction.InventoryFormatVersion,
		Lifecycle:         transaction.InventoryCompleted,
		ReleaseProvenance: &transaction.ReleaseProvenance{Tag: "config-v1.0.0", Digest: "retained-digest"},
		Entries: []transaction.InventoryEntry{{
			Target: plan.Target{
				Destination: dest,
				Kind:        plan.CopyTree,
				Prune:       pruned,
			},
			State:           transaction.EntryMutated,
			InstalledDigest: recorded.Digest,
			InstalledMode:   recorded.Mode,
		}},
	}
	paths := configPaths{home: home, artifacts: filepath.Join(t.TempDir(), "artifacts")}
	retained := filepath.Join(paths.artifacts, "retained-digest")
	if err := os.CopyFS(retained, os.DirFS(artifactRoot)); err != nil {
		t.Fatalf("copy retained artifact: %v", err)
	}

	baseline := configBaseline{dest: recorded}
	if unverifiable := patchUserOwnedTreeBaseline(baseline, inventory, paths); len(unverifiable) != 0 {
		t.Fatalf("patch reported unverifiable trees: %v", unverifiable)
	}
	if got := baseline[dest]; got.Digest != recorded.Digest {
		t.Fatalf("patched baseline digest = %q, want the pruned-basis %q with the marker excluded", got.Digest, recorded.Digest)
	}
}
