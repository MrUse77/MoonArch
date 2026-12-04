package transaction

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/MrUse77/dots-cli/pkg/installer/plan"
)

// buildPrunePlan builds a CopyTree plan for a tree that ships one pruned
// (user-owned) entry, with the destination pre-state computed the same way the
// configuration runtime computes it: excluding the pruned entry.
func buildPrunePlan(t *testing.T, userBytes string, destinationPresent bool) (repoRoot, dest, artifactUser string) {
	t.Helper()
	repoRoot = t.TempDir()
	home := t.TempDir()
	src := filepath.Join(repoRoot, "tree")
	dest = filepath.Join(home, "tree")
	artifactUser = "artifact-bytes"

	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatalf("mkdir source tree: %v", err)
	}
	mustWriteFile(t, filepath.Join(src, "managed.txt"), []byte("managed-v1"))
	mustWriteFile(t, filepath.Join(src, "user-owned.toml"), []byte(artifactUser))

	if destinationPresent {
		if err := os.MkdirAll(dest, 0o755); err != nil {
			t.Fatalf("mkdir destination: %v", err)
		}
		mustWriteFile(t, filepath.Join(dest, "managed.txt"), []byte("old-managed"))
		if userBytes != "" {
			mustWriteFile(t, filepath.Join(dest, "user-owned.toml"), []byte(userBytes))
		}
	}

	excluded := map[string]struct{}{"user-owned.toml": {}}
	preState := plan.PreState{Type: plan.StateAbsent}
	if destinationPresent {
		var err error
		preState, err = plan.ReadPreStateExcluding(dest, excluded)
		if err != nil {
			t.Fatalf("read destination pre-state: %v", err)
		}
	}

	target := plan.Target{
		Source:      src,
		Destination: dest,
		Kind:        plan.CopyTree,
		Prune:       []string{"user-owned.toml"},
		PreState:    preState,
	}
	p := buildPlan(t, repoRoot, home, []plan.Target{target})
	tx := New(p)
	if err := tx.Prepare(); err != nil {
		t.Fatalf("prepare: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatalf("commit: %v", err)
	}
	return repoRoot, dest, artifactUser
}

func TestCommitTreePreservesUserOwnedEntry(t *testing.T) {
	_, dest, _ := buildPrunePlan(t, "user-bytes", true)

	got, err := os.ReadFile(filepath.Join(dest, "user-owned.toml"))
	if err != nil {
		t.Fatalf("read preserved entry: %v", err)
	}
	if string(got) != "user-bytes" {
		t.Fatalf("user-owned entry = %q, want preserved user bytes", string(got))
	}
	managed, err := os.ReadFile(filepath.Join(dest, "managed.txt"))
	if err != nil {
		t.Fatalf("read managed entry: %v", err)
	}
	if string(managed) != "managed-v1" {
		t.Fatalf("managed entry = %q, want updated artifact bytes", string(managed))
	}
}

// A pruned entry the destination does not have stays absent: the edition
// does not seed user-owned files.
func TestCommitTreeNeverSeedsUserOwnedEntry(t *testing.T) {
	repoRoot, dest, _ := buildPrunePlan(t, "", true)
	if _, err := os.Stat(filepath.Join(repoRoot, "tree", "user-owned.toml")); err != nil {
		t.Fatalf("source fixture missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dest, "user-owned.toml")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("absent user-owned entry was seeded: %v", err)
	}
	managed, err := os.ReadFile(filepath.Join(dest, "managed.txt"))
	if err != nil {
		t.Fatalf("read managed entry: %v", err)
	}
	if string(managed) != "managed-v1" {
		t.Fatalf("managed entry = %q, want updated artifact bytes", string(managed))
	}
}
