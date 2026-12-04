package release

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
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

// Marker keys, in the `clave=valor` form the contract fixes. The format has no
// escapes on purpose: a JSON policy file would accept an escaped key that a
// scanner matching the literal string would miss.
const (
	seleneMarkerNameKey    = "name"
	seleneMarkerOwnerKey   = "owner"
	seleneMarkerVersionKey = "version"
)

// SeleneMarker is the ownership state of one installed shell tree.
type SeleneMarker struct {
	Name    string
	Owner   string
	Version string
}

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

// ReadSeleneMarker reads the marker at path. A missing file reports no marker
// and no error: absence is the documented edition default, not a failure.
func ReadSeleneMarker(path string) (SeleneMarker, bool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return SeleneMarker{}, false, nil
		}
		return SeleneMarker{}, false, err
	}
	values := parseKeyValueLines(data)
	if len(values) == 0 {
		return SeleneMarker{}, false, nil
	}
	return SeleneMarker{
		Name:    values[seleneMarkerNameKey],
		Owner:   values[seleneMarkerOwnerKey],
		Version: values[seleneMarkerVersionKey],
	}, true, nil
}

// WriteSeleneMarker writes the marker atomically: a half-written marker would
// leave Selene reading an ownership it cannot decide.
func WriteSeleneMarker(path string, marker SeleneMarker) error {
	content := fmt.Sprintf("%s=%s\n%s=%s\n%s=%s\n",
		seleneMarkerNameKey, marker.Name,
		seleneMarkerOwnerKey, marker.Owner,
		seleneMarkerVersionKey, marker.Version,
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

// SeleneMarkerFor composes the marker apply writes.
//
// A marker that already exists governs its own ownership: applying an edition
// over a tree that Selene installed must not silently take it back, so an
// existing marker is preserved even when the setting asks for the other side.
// The setting only decides when there is no marker yet, and an absent or
// unrecognized value falls to edition, the conservative posture the contract
// fixes for a tree nobody declared.
func SeleneMarkerFor(existing SeleneMarker, exists bool, declaredOwner, version string) SeleneMarker {
	owner := normalizeSeleneOwner(declaredOwner)
	if exists {
		owner = normalizeSeleneOwner(existing.Owner)
	}
	if owner == "" {
		owner = SeleneOwnerEdition
	}
	return SeleneMarker{Name: "selene", Owner: owner, Version: version}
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
