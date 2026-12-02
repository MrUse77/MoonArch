package plan

import (
	"path/filepath"
)

// PruneStateReader wraps inner so that reads at destinations whose tree target
// declares pruned entries — and at the backup mirrors of those destinations —
// compute directory digests while skipping the pruned entries. Without it, an
// edit of user-owned content inside a managed tree would look like drift of
// the whole tree. Reads at other paths are delegated untouched.
func PruneStateReader(inner StateReader, pruned map[string]map[string]struct{}) StateReader {
	if len(pruned) == 0 {
		return inner
	}
	return &pruneStateReader{inner: inner, pruned: pruned}
}

type pruneStateReader struct {
	inner  StateReader
	pruned map[string]map[string]struct{}
}

func (r *pruneStateReader) Read(path string) (PreState, error) {
	excluded, ok := r.pruned[filepath.Clean(path)]
	if !ok || len(excluded) == 0 {
		return r.inner.Read(path)
	}
	return ReadPreStateExcluding(path, excluded)
}

// PrunePathsByDestination indexes the pruned entries of tree targets by
// destination and by backup path, so every pre-state read inside a transaction
// (destination TOCTOU guard, backup validation, installed identity) agrees
// with the exclusion applied during planning.
func PrunePathsByDestination(targets []Target) map[string]map[string]struct{} {
	var out map[string]map[string]struct{}
	for _, target := range targets {
		if len(target.Prune) == 0 {
			continue
		}
		if out == nil {
			out = make(map[string]map[string]struct{})
		}
		excluded := make(map[string]struct{}, len(target.Prune))
		for _, rel := range target.Prune {
			excluded[filepath.ToSlash(filepath.Clean(rel))] = struct{}{}
		}
		out[filepath.Clean(target.Destination)] = excluded
		if target.BackupPath != "" {
			out[filepath.Clean(target.BackupPath)] = excluded
		}
	}
	return out
}
