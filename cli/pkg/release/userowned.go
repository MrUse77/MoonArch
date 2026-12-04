package release

import (
	"path/filepath"
	"strings"
)

// userOwnedArtifactPaths is the single declaration of the artifact paths the
// edition distributes as user-owned. It backs the maintainer decision in
// odd/tasks/machine-facts-1.0.md (2026-12-02, decision 1): the settings file is
// user-owned, the edition never overwrites it, and it never counts as drift —
// the same contract applies to shell.json, confirmed by the Selene maintainers
// as the only user-owned file of the shell.
//
// Everything downstream — target discovery, apply, drift classification,
// rollback removal exemptions and `moonarch config status` — derives from this
// one declaration; there must be no scattered user-owned string literals.

// ShellTreeArtifactPath is the artifact-relative root of the Selene shell
// tree. It is excluded structurally, never by catalog declaration: an old
// retained manifest still lists the tree, and the shell is not ours to write
// even on rollback or when applying a pinned pre-change tag. A machine that
// rolls back keeps the shell tree exactly as it is — the intended outcome,
// not an error.
const ShellTreeArtifactPath = "home/.config/quickshell"

var userOwnedArtifactPaths = []string{
	"home/.config/moonarch/settings.toml",
	"home/.config/quickshell/selene/shell.json",
	// The local shell escape file. The edition never manages it, so a
	// third-party installer block dropped there cannot become drift of a
	// managed target.
	"home/.zshrc.local",
}

// UserOwnedArtifactPaths returns the artifact-relative user-owned paths. The
// returned slice is a copy; callers cannot mutate the declaration.
func UserOwnedArtifactPaths() []string {
	out := make([]string, len(userOwnedArtifactPaths))
	copy(out, userOwnedArtifactPaths)
	return out
}

// IsUserOwnedArtifactPath reports whether a slash-separated artifact-relative
// path is user-owned.
func IsUserOwnedArtifactPath(path string) bool {
	clean := filepath.ToSlash(filepath.Clean(path))
	for _, owned := range userOwnedArtifactPaths {
		if clean == owned {
			return true
		}
	}
	return false
}

// PruneRelPaths maps an artifact subtree root to the tree-relative user-owned
// entries that live inside it. It returns nil when the subtree contains no
// user-owned entry, so a CopyTree target of that root has nothing to exempt.
func PruneRelPaths(root string) []string {
	prefix := strings.TrimSuffix(filepath.ToSlash(filepath.Clean(root)), "/") + "/"
	if prefix == "/" || prefix == "./" {
		return nil
	}
	var out []string
	for _, owned := range userOwnedArtifactPaths {
		if strings.HasPrefix(owned, prefix) {
			out = append(out, strings.TrimPrefix(owned, prefix))
		}
	}
	return out
}

// UserOwnedDisplayPaths returns the user-owned paths in home-relative display
// form (~/.config/...) for `moonarch config status`.
func UserOwnedDisplayPaths() []string {
	out := make([]string, 0, len(userOwnedArtifactPaths))
	for _, owned := range userOwnedArtifactPaths {
		rel := strings.TrimPrefix(owned, "home/")
		if rel == owned {
			continue
		}
		out = append(out, "~/"+rel)
	}
	return out
}
