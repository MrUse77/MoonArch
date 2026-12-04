package release

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Machine-local sidecars are files `config apply` writes per machine inside a
// managed tree and that never travel in the artifact. They are declared here
// once, like the user-owned paths in userowned.go, for two reasons:
//
//   - apply must write them after the transaction commits, because they record
//     what this machine received and not what the artifact ships;
//   - the tree digest must skip them, or the next apply would report the
//     machine's own bookkeeping as drift of the whole tree.
//
// The keys are artifact-relative tree roots, the same form PruneRelPaths takes.
var machineLocalTreeSidecars = map[string][]string{
	SeleneTreeArtifactPath: {SeleneMarkerName, SeleneMarkerTempName},
}

// SeleneTreeArtifactPath is the artifact-relative root of the shell component.
const SeleneTreeArtifactPath = "home/.config/quickshell/selene"

// SeleneMarkerName is the ownership marker Selene reads, next to its tree.
// See docs/selene-ownership-contract.md.
const SeleneMarkerName = ".selene-install"

// SeleneMarkerTempName is the fixed staging name WriteSeleneMarker renames from.
// It is fixed, and pruned with the marker, so a crash before the rename cannot
// leave an unpruned file the next apply reads as drift.
const SeleneMarkerTempName = ".selene-install.tmp"

// Ownership values carried by the marker. Absence of a marker means edition:
// nothing is assumed about a tree nobody declared.
const (
	SeleneOwnerEdition = "edition"
	SeleneOwnerSelf    = "self"
)

// Ownership vocabulary values for marker states that do not carry an owner
// of their own. The five names — absent, old, corrupt, edition, self — are
// the fixed terminology the contract, config status and the apply/rollback
// refusal share: old resolves to self, corrupt authorizes nobody, and
// absence is not edition until the caller decides it is.
const (
	SeleneOwnershipAbsent  = "absent"
	SeleneOwnershipOld     = "old"
	SeleneOwnershipCorrupt = "corrupt"
)

// Marker keys, in the `clave=valor` form the contract fixes. The format has no
// escapes on purpose: a JSON policy file would accept an escaped key that a
// scanner matching the literal string would miss.
const (
	seleneMarkerNameKey        = "name"
	seleneMarkerOwnerKey       = "owner"
	seleneMarkerVersionKey     = "version"
	seleneMarkerInstalledAtKey = "installed_at"
)

// SeleneMarker is the ownership state of one installed shell tree.
type SeleneMarker struct {
	Name        string
	Owner       string
	Version     string
	InstalledAt string
}

// SeleneMarkerState is what ReadSeleneMarker concluded about the marker file.
// The states are exhaustive on purpose: apply has to be able to decide from
// the state alone, with no other source consulted.
type SeleneMarkerState int

const (
	// SeleneMarkerAbsent: the file does not exist. Absence is the documented
	// edition default, and the machine setting decides what is written.
	SeleneMarkerAbsent SeleneMarkerState = iota
	// SeleneMarkerOld: name=selene and no owner line. The file was written by
	// Selene's installer before the owner key existed, and a tree the shell
	// installed belongs to the shell: self, regardless of the machine
	// setting. The next apply completes the marker with owner=self.
	SeleneMarkerOld
	// SeleneMarkerCorrupt: the file exists but cannot be interpreted (not a
	// regular file, name=selene missing, owner duplicated, or an owner line
	// that does not parse as owner=<valor>). Corruption authorizes nobody:
	// edition, regardless of the machine setting, and the next apply
	// rewrites the marker whole.
	SeleneMarkerCorrupt
	// SeleneMarkerValid: name=selene and exactly one owner line; its owner
	// governs.
	SeleneMarkerValid
)

// MachineLocalWriteTargets returns the sidecar paths apply writes into the
// component tree itself. Unlike MachineLocalTreePaths, it answers only for the
// exact tree: an ancestor component path gets its digest exclusion, but it is
// not where the marker belongs.
func MachineLocalWriteTargets(artifactTreeRel string) []string {
	rel := filepath.ToSlash(filepath.Clean(artifactTreeRel))
	declared := machineLocalTreeSidecars[rel]
	out := make([]string, 0, len(declared))
	for _, sidecar := range declared {
		if sidecar == SeleneMarkerTempName {
			continue
		}
		out = append(out, sidecar)
	}
	return out
}

// MachineLocalTreePaths returns the tree-relative sidecar paths a managed tree
// rooted at artifactTreeRel has to skip when it computes its digest. It answers
// for the tree itself and for every ancestor of it, because a managed tree can
// be a directory that contains the component tree: the exclusion has to travel
// down as a relative path so the ancestor's digest stays stable too.
func MachineLocalTreePaths(artifactTreeRel string) []string {
	rel := filepath.ToSlash(filepath.Clean(artifactTreeRel))
	var out []string
	for tree, sidecars := range machineLocalTreeSidecars {
		switch {
		case rel == tree:
			out = append(out, sidecars...)
		case strings.HasPrefix(tree, rel+"/"):
			descendant := strings.TrimPrefix(tree, rel+"/")
			for _, sidecar := range sidecars {
				out = append(out, descendant+"/"+sidecar)
			}
		}
	}
	sort.Strings(out)
	return out
}

// ReadSeleneMarker reads the marker at path and reports one of four states.
// The marker is read without following symlinks: a symlinked marker is not
// the file the contract fixes, so it corrupts the parse instead of lending
// the ownership of whatever it points at (a symlink to a valid owner=self
// file would otherwise be read as valid and preserve a self ownership the
// tree does not carry). A broken symlink exists as a directory entry, so it
// is corruption too, never absence: absence means nothing is declared.
// A missing file is SeleneMarkerAbsent, never an error: absence is the
// documented edition default, not a failure. A file that exists but cannot
// be interpreted is SeleneMarkerCorrupt: corruption authorizes nobody, and
// the caller decides what it falls back to. CRLF is not corruption here: the
// scanner normalizes it, and the next apply rewrites the marker with LF,
// repairing what their gates would reject.
func ReadSeleneMarker(path string) (SeleneMarker, SeleneMarkerState, error) {
	info, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return SeleneMarker{}, SeleneMarkerAbsent, nil
		}
		return SeleneMarker{}, SeleneMarkerAbsent, err
	}
	if !info.Mode().IsRegular() {
		return SeleneMarker{}, SeleneMarkerCorrupt, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return SeleneMarker{}, SeleneMarkerAbsent, err
	}
	marker, state := parseSeleneMarker(data)
	return marker, state, nil
}

// parseSeleneMarker interprets the marker's bytes and classifies the file.
//
// The marker is a fixed `clave=valor` form, so the parse is strict: only the
// four contract keys may appear (an unknown key is not our format), a key
// line must be exactly `key=value` with no spaces around the separator, and
// any duplicated key is corruption. Blank lines and `#` comments are
// ignorable, and only CR is stripped, so a CRLF marker still parses and gets
// repaired on the next apply.
//
// The owner line alone decides between valid, old and corrupt:
//
//   - exactly one owner line reading exactly `owner=self` or `owner=edition`
//     is valid, and its value is taken verbatim;
//   - name=selene with no owner line at all is old (written by Selene's
//     installer before the key existed);
//   - anything else an owner line can be (empty value, spaces or a tab around
//     the separator, other case, a prefix, a second `=`, non-ASCII bytes, a
//     duplicate) is corruption: corruption authorizes nobody.
//
// A key the contract does not declare is ignored, not corruption: Selene's
// validator only looks at the lines that contain `owner` and demands
// `name=selene`, so a fifth key such as `updated_at=` passes through it
// untouched. If we corrupted on unknown keys, their extending the format
// would flip every one of our trees to edition in one step while they kept
// reading fine. We tolerate what we do not know, so either side may extend
// the format without breaking the other — except for the hardening below,
// and except a duplicate of a key we do know, which stays corruption.
//
// Hardening in place of the unknown-key rule: Selene's validator scans the
// whole line for the word `owner`, so any line that carries it in any
// position (compared case-insensitively) and is not exactly `owner=self` or
// `owner=edition` is corruption for them — and now for us too. It intercepts
// `xowner=`, `OWNER=`, `ownerfoo=`, `owner =` and `editor=owner` — a line
// that wants to decide ownership, or mentions it, without being the owner
// line — without closing the format: a line without the word is ignored, as
// it is on their side, so any other future key or value stays tolerated.
func parseSeleneMarker(data []byte) (SeleneMarker, SeleneMarkerState) {
	var (
		values     = make(map[string]string)
		nameCount  int
		nameExact  bool
		ownerCount int
		ownerExact string
		corrupt    bool
	)
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := strings.TrimSuffix(scanner.Text(), "\r")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		// The hardening is the whole-line scan Selene runs: any line that
		// contains the word `owner` case-insensitively and is not exactly
		// `owner=self` or `owner=edition` corrupts the parse — the word in
		// the key, in the value, around the separator or without one. A line
		// that carries the word decides ownership or talks about it, and
		// matching their scan closes the discrepancy where such a line would
		// be valid for us and corrupt for them.
		if strings.Contains(strings.ToLower(line), seleneMarkerOwnerKey) {
			if line != seleneMarkerOwnerKey+"="+SeleneOwnerSelf && line != seleneMarkerOwnerKey+"="+SeleneOwnerEdition {
				corrupt = true
				continue
			}
			ownerCount++
			ownerExact = seleneMarkerOwnerKey
			values[seleneMarkerOwnerKey] = line[len(seleneMarkerOwnerKey)+1:]
			continue
		}
		key, value, hasEquals := strings.Cut(line, "=")
		if !hasEquals {
			// A bare word cannot carry a value, and a bare word without the
			// word `owner` (handled above) cannot be the owner line either:
			// it is ignored, like any unknown key.
			continue
		}
		trimmedKey := strings.TrimSpace(key)
		if trimmedKey != key {
			// Spaces around the separator: only ever seen on lines that wanted
			// to be contract lines, so they corrupt the parse.
			corrupt = true
			continue
		}
		switch {
		case trimmedKey == seleneMarkerNameKey:
			nameCount++
			if line == seleneMarkerNameKey+"=selene" {
				nameExact = true
				values[seleneMarkerNameKey] = "selene"
			}
		case trimmedKey == seleneMarkerVersionKey || trimmedKey == seleneMarkerInstalledAtKey:
			if _, dup := values[trimmedKey]; dup {
				corrupt = true
				continue
			}
			values[trimmedKey] = trimSettingValue(strings.TrimSpace(value))
		default:
			// A key the contract does not declare is ignored: Selene's
			// validator ignores unknown keys, so a format either side extends
			// must not corrupt the other's reader. The whole-line scan above
			// is the one exception, and it already fired: a line carrying the
			// word `owner` never reaches this branch.
		}
	}
	if nameCount > 1 || (nameCount == 1 && !nameExact) || ownerCount > 1 {
		corrupt = true
	}
	marker := SeleneMarker{
		Name:        values[seleneMarkerNameKey],
		Owner:       values[seleneMarkerOwnerKey],
		Version:     values[seleneMarkerVersionKey],
		InstalledAt: values[seleneMarkerInstalledAtKey],
	}
	switch {
	case corrupt || nameCount != 1:
		return SeleneMarker{}, SeleneMarkerCorrupt
	case ownerCount == 0:
		return marker, SeleneMarkerOld
	case ownerCount == 1 && ownerExact != "":
		return marker, SeleneMarkerValid
	default:
		return SeleneMarker{}, SeleneMarkerCorrupt
	}
}

// WriteSeleneMarker writes the marker atomically: a half-written marker would
// leave Selene reading an ownership it cannot decide.
//
// Invariant of the contract: the marker is rewritten whole, never appended
// to. Selene's install.sh writes owner=self last, so appending an
// owner=edition line would leave the first match winning and block nothing.
// The content is exactly the four contract lines in order, LF-terminated,
// with no BOM: their gates reject CRLF or a BOM, so our writer must never
// emit one.
func WriteSeleneMarker(path string, marker SeleneMarker) error {
	content := fmt.Sprintf("%s=%s\n%s=%s\n%s=%s\n%s=%s\n",
		seleneMarkerNameKey, marker.Name,
		seleneMarkerVersionKey, marker.Version,
		seleneMarkerInstalledAtKey, marker.InstalledAt,
		seleneMarkerOwnerKey, marker.Owner,
	)
	dir := filepath.Dir(path)
	tempName := filepath.Join(dir, SeleneMarkerTempName)
	if err := os.WriteFile(tempName, []byte(content), 0o644); err != nil {
		return fmt.Errorf("stage marker in %q: %w", dir, err)
	}
	if err := os.Rename(tempName, path); err != nil {
		os.Remove(tempName)
		return err
	}
	return nil
}

// SeleneMarkerFor composes the marker apply writes. The state decides where
// the owner comes from, unconditionally: no other source is consulted.
//
//   - valid: the marker governs its own ownership. Applying an edition over a
//     tree that Selene installed must not silently take it back, so the
//     existing owner is preserved even when the setting asks for the other
//     side.
//   - old: the marker was written by Selene's installer before the owner key
//     existed, and a tree the shell installed belongs to the shell: self,
//     regardless of the machine setting. The next apply completes the marker.
//   - corrupt: corruption authorizes nobody, so edition, regardless of the
//     machine setting.
//   - absent: the machine setting decides, and an absent or unrecognized
//     setting falls to edition, the conservative posture the contract fixes
//     for a tree nobody declared.
//
// installed_at records when the tree was seeded, not the last apply: an
// existing stamp is preserved (also for an old marker), a marker whose state
// discards its contents (absent, corrupt) or that never carried the key gets
// a fresh one. now must be non-nil: the caller owns the clock, and this
// function stays pure.
func SeleneMarkerFor(existing SeleneMarker, state SeleneMarkerState, declaredOwner, version string, now func() time.Time) SeleneMarker {
	var owner string
	switch state {
	case SeleneMarkerValid:
		owner = normalizeSeleneOwner(existing.Owner)
	case SeleneMarkerOld:
		owner = SeleneOwnerSelf
	case SeleneMarkerCorrupt:
		owner = SeleneOwnerEdition
	default:
		owner = normalizeSeleneOwner(declaredOwner)
	}
	if owner == "" {
		owner = SeleneOwnerEdition
	}
	installedAt := existing.InstalledAt
	if state == SeleneMarkerAbsent || state == SeleneMarkerCorrupt || installedAt == "" {
		installedAt = seleneStamp(now)
	}
	return SeleneMarker{Name: "selene", Owner: owner, Version: version, InstalledAt: installedAt}
}

// seleneStamp renders the ISO-8601 UTC, second-precision instant the marker's
// installed_at key carries.
func seleneStamp(now func() time.Time) string {
	return now().UTC().Truncate(time.Second).Format(time.RFC3339)
}

// SeleneMarkerOwnership maps a marker state to the ownership its tree
// carries, in the fixed five-value vocabulary the contract, config status
// and the apply/rollback refusal share: absent (no marker), old (name=selene
// without an owner line, which resolves to self), corrupt (uninterpretable,
// authorizes nobody), edition and self. A valid marker always carries one of
// the two owner values; anything else degrades to corrupt.
func SeleneMarkerOwnership(state SeleneMarkerState, marker SeleneMarker) string {
	switch state {
	case SeleneMarkerAbsent:
		return SeleneOwnershipAbsent
	case SeleneMarkerOld:
		return SeleneOwnershipOld
	case SeleneMarkerCorrupt:
		return SeleneOwnershipCorrupt
	case SeleneMarkerValid:
		switch normalizeSeleneOwner(marker.Owner) {
		case SeleneOwnerSelf:
			return SeleneOwnerSelf
		case SeleneOwnerEdition:
			return SeleneOwnerEdition
		default:
			return SeleneOwnershipCorrupt
		}
	default:
		return SeleneOwnershipCorrupt
	}
}

// SeleneSettingsOwner returns the owner declared by a machine settings file.
func SeleneSettingsOwner(settings map[string]string) string {
	return settings["selene_owner"]
}

func normalizeSeleneOwner(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case SeleneOwnerSelf:
		return SeleneOwnerSelf
	case SeleneOwnerEdition:
		return SeleneOwnerEdition
	default:
		return ""
	}
}

// ReadMachineSettings reads the `key = value` settings file of the machine.
// A missing file is not an error: absent means every key takes its default.
func ReadMachineSettings(path string) (map[string]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	return parseKeyValueLines(data), nil
}

// parseKeyValueLines reads the flat `key = value` form shared by the settings
// file and the marker. Comments start at `#` outside a quoted value, an
// unquoted inline comment is dropped, and a value may be quoted.
func parseKeyValueLines(data []byte) map[string]string {
	values := make(map[string]string)
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		if key == "" || strings.ContainsAny(key, " \t") {
			continue
		}
		values[key] = trimSettingValue(strings.TrimSpace(value))
	}
	return values
}

func trimSettingValue(value string) string {
	if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') {
		quote := value[0]
		if end := strings.IndexByte(value[1:], quote); end >= 0 {
			return value[1 : end+1]
		}
		return value[1:]
	}
	if idx := strings.IndexByte(value, '#'); idx >= 0 {
		return strings.TrimSpace(value[:idx])
	}
	return value
}
