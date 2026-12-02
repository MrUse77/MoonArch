package plan

import (
	"os"
	"path/filepath"
	"testing"
)

func buildPruneFixture(t *testing.T) (root string, excluded map[string]struct{}) {
	t.Helper()
	root = t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatalf("mkdir fixture: %v", err)
	}
	for _, file := range []struct {
		path string
		data string
	}{
		{path: "managed.txt", data: "managed"},
		{path: "sub/user-owned.toml", data: "user bytes"},
		{path: "sub/other.txt", data: "other"},
	} {
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(file.path)), []byte(file.data), 0o644); err != nil {
			t.Fatalf("write fixture: %v", err)
		}
	}
	return root, map[string]struct{}{"sub/user-owned.toml": {}}
}

func TestReadPreStateExcludingSkipsPrunedEntries(t *testing.T) {
	root, excluded := buildPruneFixture(t)

	full, err := DefaultStateReader().Read(root)
	if err != nil {
		t.Fatalf("read full pre-state: %v", err)
	}
	excludedState, err := ReadPreStateExcluding(root, excluded)
	if err != nil {
		t.Fatalf("read excluding pre-state: %v", err)
	}
	if full.Digest == excludedState.Digest {
		t.Fatal("excluded digest equals the full digest")
	}

	// An edit of the excluded entry must not change the excluding digest.
	if err := os.WriteFile(filepath.Join(root, "sub", "user-owned.toml"), []byte("edited"), 0o644); err != nil {
		t.Fatalf("edit excluded entry: %v", err)
	}
	edited, err := ReadPreStateExcluding(root, excluded)
	if err != nil {
		t.Fatalf("read excluding pre-state after edit: %v", err)
	}
	if edited.Digest != excludedState.Digest {
		t.Fatal("edit of excluded entry changed the excluding digest")
	}

	// An edit of managed content must still change the digest.
	if err := os.WriteFile(filepath.Join(root, "managed.txt"), []byte("edited"), 0o644); err != nil {
		t.Fatalf("edit managed entry: %v", err)
	}
	managedEdited, err := ReadPreStateExcluding(root, excluded)
	if err != nil {
		t.Fatalf("read excluding pre-state after managed edit: %v", err)
	}
	if managedEdited.Digest == excludedState.Digest {
		t.Fatal("edit of managed content did not change the excluding digest")
	}
}

func TestPruneStateReaderDispatchesByPath(t *testing.T) {
	root, excluded := buildPruneFixture(t)
	other := t.TempDir()
	if err := os.WriteFile(filepath.Join(other, "plain.txt"), []byte("plain"), 0o644); err != nil {
		t.Fatalf("write other fixture: %v", err)
	}

	wrapped := PruneStateReader(DefaultStateReader(), map[string]map[string]struct{}{
		filepath.Clean(root): excluded,
	})
	prunedRead, err := wrapped.Read(root)
	if err != nil {
		t.Fatalf("read pruned destination: %v", err)
	}
	directRead, err := ReadPreStateExcluding(root, excluded)
	if err != nil {
		t.Fatalf("read excluding directly: %v", err)
	}
	if prunedRead.Digest != directRead.Digest {
		t.Fatal("dispatched read does not match the excluding digest")
	}
	plainRead, err := wrapped.Read(other)
	if err != nil {
		t.Fatalf("read other path: %v", err)
	}
	plainDirect, err := DefaultStateReader().Read(other)
	if err != nil {
		t.Fatalf("read other path directly: %v", err)
	}
	if plainRead.Digest != plainDirect.Digest {
		t.Fatal("non-pruned path is not delegated untouched")
	}
}

func TestPruneStateReaderWithoutPrunesIsIdentity(t *testing.T) {
	inner := DefaultStateReader()
	if got := PruneStateReader(inner, nil); got != inner {
		t.Fatal("empty prune map must return the inner reader")
	}
}

func TestPrunePathsByDestinationIndexesDestinationsAndBackups(t *testing.T) {
	targets := []Target{
		{Destination: "/home/u/tree", BackupPath: "/backups/run/tree", Prune: []string{"user-owned.toml"}},
		{Destination: "/home/u/file", BackupPath: "/backups/run/file"},
	}
	got := PrunePathsByDestination(targets)
	if len(got) != 2 {
		t.Fatalf("PrunePathsByDestination() indexed %d paths, want 2", len(got))
	}
	for _, key := range []string{"/home/u/tree", "/backups/run/tree"} {
		set, ok := got[filepath.Clean(key)]
		if !ok {
			t.Fatalf("missing index for %q", key)
		}
		if _, ok := set["user-owned.toml"]; !ok {
			t.Fatalf("index for %q lacks the pruned entry: %v", key, set)
		}
	}
}
