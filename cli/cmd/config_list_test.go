package cmd

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MrUse77/dots-cli/pkg/release"
)

// newConfigOperationsWithProvenance builds the same integration fixture as
// newConfigOperationsForUserOwned but pins the CLI provenance (version and
// build commit) the runtime records into state.json, which the shared
// fixture leaves at its defaults.
func newConfigOperationsWithProvenance(t *testing.T, fixtures []userOwnedFixture, cliVersion, cliCommit string) (configOperations, configPaths, map[string]release.Identity) {
	t.Helper()
	home := t.TempDir()
	dataRoot := filepath.Join(t.TempDir(), "moonarch")
	stateRoot := filepath.Join(t.TempDir(), "moonarch")
	themesRoot := filepath.Join(home, ".local", "share", "moonarch", "themes")
	if err := os.MkdirAll(themesRoot, 0o755); err != nil {
		t.Fatalf("create themes root: %v", err)
	}
	if err := os.Symlink("tokyo-night", filepath.Join(themesRoot, "current")); err != nil {
		t.Fatalf("create current theme: %v", err)
	}

	client := &integrationReleaseClient{releases: map[string]release.Release{}, assets: map[string][]byte{}}
	identities := map[string]release.Identity{}
	for _, fixture := range fixtures {
		archive, digest := buildUserOwnedArchive(t, fixture)
		archiveName := fixture.tag + ".tar.zst"
		sidecarName := archiveName + ".sha256"
		archiveURL := "memory://" + fixture.tag + "/archive"
		sidecarURL := "memory://" + fixture.tag + "/sidecar"
		client.releases[fixture.tag] = release.Release{Tag: fixture.tag, Assets: []release.Asset{
			{Name: archiveName, URL: archiveURL},
			{Name: sidecarName, URL: sidecarURL},
		}}
		client.assets[archiveURL] = archive
		client.assets[sidecarURL] = []byte(fmt.Sprintf("%s  %s\n", digest, archiveName))
		identities[fixture.tag] = release.Identity{Tag: fixture.tag, Digest: digest}
	}

	paths := configPaths{
		home:         home,
		dataRoot:     dataRoot,
		stateRoot:    stateRoot,
		lock:         filepath.Join(stateRoot, "lock"),
		journal:      filepath.Join(stateRoot, "journal.ndjson"),
		state:        filepath.Join(stateRoot, "state.json"),
		backupRoot:   filepath.Join(home, ".dots-backups"),
		artifacts:    filepath.Join(dataRoot, "artifacts"),
		themeCurrent: filepath.Join(themesRoot, "current"),
	}
	operations := newConfigRuntime(configRuntimeDependencies{
		paths:           paths,
		lock:            &release.Lock{},
		journal:         release.NewJournal(paths.journal),
		resolver:        release.NewArtifactResolver(client, release.OSFileOps{}, dataRoot),
		admitter:        release.NewArtifactAdmitter(dataRoot),
		cache:           release.NewArtifactCache(dataRoot),
		dependencyProbe: release.NewOSDependencyProbe(),
		cliVersion:      cliVersion,
		cliCommit:       cliCommit,
	})
	return operations, paths, identities
}

// writeListIncompleteArtifact creates a retained-artifact directory whose
// digest is valid but whose contents are not a usable artifact (no
// manifest.json): list must report it as not complete, never as an error.
func writeListIncompleteArtifact(t *testing.T, artifactsRoot string) string {
	t.Helper()
	digest := strings.Repeat("f", 64)
	if err := os.MkdirAll(filepath.Join(artifactsRoot, digest), 0o755); err != nil {
		t.Fatalf("create incomplete artifact dir: %v", err)
	}
	return digest
}

// writeListBackupRun creates one retained backup run directory with an
// inventory carrying the given number of entries.
func writeListBackupRun(t *testing.T, backupRoot, runID string, entries int) {
	t.Helper()
	dir := filepath.Join(backupRoot, runID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("create backup run dir: %v", err)
	}
	items := make([]string, entries)
	for i := range items {
		items[i] = "{}"
	}
	inventory := fmt.Sprintf(`{"format_version":1,"run_id":%q,"entries":[%s]}`, runID, strings.Join(items, ","))
	if err := os.WriteFile(filepath.Join(dir, "inventory.json"), []byte(inventory), 0o644); err != nil {
		t.Fatalf("write inventory: %v", err)
	}
}

// TestConfigList_EnumeratesRetainedArtifactsAndBackupRuns: list reads the
// local recovery sources — the retained artifacts under paths.artifacts and
// the backup runs under backupRoot — and names them in plain text, together
// with the current identity of the state.
func TestConfigList_EnumeratesRetainedArtifactsAndBackupRuns(t *testing.T) {
	t.Parallel()

	operations, paths, identities := newConfigOperationsForUserOwned(t, []userOwnedFixture{
		{tag: "config-v1.0.0", zsh: "release-a", settings: "s-a", shell: "{}\n", qml: "q-a", theme: "t-a"},
	})
	var applyOut bytes.Buffer
	if err := operations.Apply(context.Background(), &applyOut, configApplyRequest{Tag: "config-v1.0.0"}); err != nil {
		t.Fatalf("apply: %v", err)
	}
	retainedDigest := identities["config-v1.0.0"].Digest
	incompleteDigest := writeListIncompleteArtifact(t, paths.artifacts)
	writeListBackupRun(t, paths.backupRoot, "20260102T120000-abcd1234", 3)

	lister, ok := operations.(configLister)
	if !ok {
		t.Fatal("config runtime does not implement configLister")
	}
	var out bytes.Buffer
	if err := lister.List(context.Background(), &out, configListRequest{}); err != nil {
		t.Fatalf("list: %v", err)
	}
	printed := out.String()
	for _, want := range []string{
		"current: config-v1.0.0",
		retainedDigest,
		"complete (config-v1.0.0)",
		incompleteDigest,
		"incomplete",
		"20260102T120000-abcd1234",
		"3 entries",
	} {
		if !strings.Contains(printed, want) {
			t.Fatalf("list output %q does not contain %q", printed, want)
		}
	}
}

// TestConfigList_NoSourcesExitsZero: with nothing retained and no backup
// runs, list exits 0 and says so — the absence of local recovery sources is
// a fact to report, not an error.
func TestConfigList_NoSourcesExitsZero(t *testing.T) {
	t.Parallel()

	operations, _, _ := newConfigOperationsForUserOwned(t, nil)
	lister, ok := operations.(configLister)
	if !ok {
		t.Fatal("config runtime does not implement configLister")
	}

	var out bytes.Buffer
	if err := lister.List(context.Background(), &out, configListRequest{}); err != nil {
		t.Fatalf("list with no local sources must not fail: %v", err)
	}
	if !strings.Contains(out.String(), "no local recovery sources") {
		t.Fatalf("list output %q does not report the absence of sources", out.String())
	}

	var jsonOut bytes.Buffer
	if err := lister.List(context.Background(), &jsonOut, configListRequest{JSON: true}); err != nil {
		t.Fatalf("list --json with no local sources must not fail: %v", err)
	}
	got := decodeStatusJSON(t, &jsonOut)
	// The report promises arrays, so an absent source is `[]`, never `null`.
	if artifacts, ok := got["artifacts"].([]any); !ok || len(artifacts) != 0 {
		t.Fatalf("empty artifacts must be an empty array, got %#v", got["artifacts"])
	}
	if runs, ok := got["backup_runs"].([]any); !ok || len(runs) != 0 {
		t.Fatalf("empty backup runs must be an empty array, got %#v", got["backup_runs"])
	}
}

// TestConfigList_JSONAndTextNameTheSameSources: --json produces decodable
// JSON carrying the same recovery sources the plain-text output names.
func TestConfigList_JSONAndTextNameTheSameSources(t *testing.T) {
	t.Parallel()

	operations, paths, identities := newConfigOperationsForUserOwned(t, []userOwnedFixture{
		{tag: "config-v1.0.0", zsh: "release-a", settings: "s-a", shell: "{}\n", qml: "q-a", theme: "t-a"},
		{tag: "config-v2.0.0", zsh: "release-b", settings: "s-b", shell: "{}\n", qml: "q-b", theme: "t-b"},
	})
	var applyOut bytes.Buffer
	if err := operations.Apply(context.Background(), &applyOut, configApplyRequest{Tag: "config-v1.0.0"}); err != nil {
		t.Fatalf("apply v1.0.0: %v", err)
	}
	if err := operations.Apply(context.Background(), &applyOut, configApplyRequest{Tag: "config-v2.0.0"}); err != nil {
		t.Fatalf("apply v2.0.0: %v", err)
	}
	currentDigest := identities["config-v2.0.0"].Digest
	previousDigest := identities["config-v1.0.0"].Digest
	incompleteDigest := writeListIncompleteArtifact(t, paths.artifacts)
	writeListBackupRun(t, paths.backupRoot, "20260102T120000-abcd1234", 2)

	lister, ok := operations.(configLister)
	if !ok {
		t.Fatal("config runtime does not implement configLister")
	}

	var jsonOut bytes.Buffer
	if err := lister.List(context.Background(), &jsonOut, configListRequest{JSON: true}); err != nil {
		t.Fatalf("list --json: %v", err)
	}
	got := decodeStatusJSON(t, &jsonOut)
	if got["current"] != "config-v2.0.0" || got["current_digest"] != currentDigest {
		t.Fatalf("current identity = %v/%v, want config-v2.0.0/%s", got["current"], got["current_digest"], currentDigest)
	}
	if got["previous"] != "config-v1.0.0" || got["previous_digest"] != previousDigest {
		t.Fatalf("previous identity = %v/%v, want config-v1.0.0/%s", got["previous"], got["previous_digest"], previousDigest)
	}
	// Two applies retain both identities (current and previous), plus the
	// manually created incomplete directory: three artifacts total.
	artifacts, ok := got["artifacts"].([]any)
	if !ok || len(artifacts) != 3 {
		t.Fatalf("list JSON artifacts = %#v, want three entries", got["artifacts"])
	}
	findArtifact := func(digest string) map[string]any {
		t.Helper()
		for _, raw := range artifacts {
			entry, ok := raw.(map[string]any)
			if !ok {
				t.Fatalf("artifact entry = %#v, want object", raw)
			}
			if entry["digest"] == digest {
				return entry
			}
		}
		t.Fatalf("list JSON artifacts %v does not contain digest %s", artifacts, digest)
		return nil
	}
	currentArtifact := findArtifact(currentDigest)
	if currentArtifact["complete"] != true || currentArtifact["tag"] != "config-v2.0.0" {
		t.Fatalf("retained current artifact = %#v", currentArtifact)
	}
	previousArtifact := findArtifact(previousDigest)
	if previousArtifact["complete"] != true || previousArtifact["tag"] != "config-v1.0.0" {
		t.Fatalf("retained previous artifact = %#v", previousArtifact)
	}
	incompleteArtifact := findArtifact(incompleteDigest)
	if incompleteArtifact["complete"] != false {
		t.Fatalf("incomplete artifact = %#v", incompleteArtifact)
	}
	if _, tagged := incompleteArtifact["tag"]; tagged {
		t.Fatalf("incomplete artifact must not invent a tag: %#v", incompleteArtifact)
	}
	// The two applies also retained their own backup runs next to the
	// manually created one; the manual run must appear with its entry count.
	runs, ok := got["backup_runs"].([]any)
	if !ok || len(runs) < 1 {
		t.Fatalf("list JSON backup runs = %#v, want entries", got["backup_runs"])
	}
	var manualRun map[string]any
	for _, raw := range runs {
		entry, ok := raw.(map[string]any)
		if !ok {
			t.Fatalf("backup run entry = %#v, want object", raw)
		}
		if entry["run_id"] == "20260102T120000-abcd1234" {
			manualRun = entry
		}
	}
	if manualRun == nil || manualRun["entries"] != float64(2) {
		t.Fatalf("manual backup run = %#v, want run 20260102T120000-abcd1234 with 2 entries", manualRun)
	}
	provenance, ok := got["provenance"].(map[string]any)
	if !ok {
		t.Fatalf("provenance = %#v, want object", got["provenance"])
	}
	if provenance["cli_version"] != "v1.0.0" {
		t.Fatalf("provenance cli_version = %v, want v1.0.0", provenance["cli_version"])
	}

	var textOut bytes.Buffer
	if err := lister.List(context.Background(), &textOut, configListRequest{}); err != nil {
		t.Fatalf("list text: %v", err)
	}
	printed := textOut.String()
	for _, want := range []string{
		"current: config-v2.0.0",
		"previous: config-v1.0.0",
		currentDigest,
		previousDigest,
		incompleteDigest,
		"20260102T120000-abcd1234",
		"2 entries",
		"v1.0.0",
	} {
		if !strings.Contains(printed, want) {
			t.Fatalf("list text %q does not contain %q", printed, want)
		}
	}
}

// TestConfigApplyAndRollbackStampProvenance: apply leaves the version of the
// CLI that executed the operation and the build commit in the state, and
// rollback restamps them too instead of preserving what the previous state
// carried.
func TestConfigApplyAndRollbackStampProvenance(t *testing.T) {
	t.Parallel()

	const cliVersion = "v1.2.0"
	const cliCommit = "5f1cd71f0e2a4c0c9f3d0f1e2a4b5c6d7e8f9a0b"
	operations, paths, _ := newConfigOperationsWithProvenance(t, []userOwnedFixture{
		{tag: "config-v1.0.0", zsh: "release-a", settings: "s-a", shell: "{}\n", qml: "q-a", theme: "t-a"},
		{tag: "config-v2.0.0", zsh: "release-b", settings: "s-b", shell: "{}\n", qml: "q-b", theme: "t-b"},
	}, cliVersion, cliCommit)

	var applyOut bytes.Buffer
	if err := operations.Apply(context.Background(), &applyOut, configApplyRequest{Tag: "config-v1.0.0"}); err != nil {
		t.Fatalf("apply v1.0.0: %v", err)
	}
	if err := operations.Apply(context.Background(), &applyOut, configApplyRequest{Tag: "config-v2.0.0"}); err != nil {
		t.Fatalf("apply v2.0.0: %v", err)
	}
	state, err := release.ReadState(paths.state)
	if err != nil {
		t.Fatalf("read state after apply: %v", err)
	}
	if state.CLIVersion != cliVersion || state.CLICommit != cliCommit {
		t.Fatalf("state after apply = %q/%q, want %q/%q", state.CLIVersion, state.CLICommit, cliVersion, cliCommit)
	}

	// Simulate that the durable state was last written by an older CLI: the
	// next operation must restamp the provenance with its own, not preserve
	// what it found.
	state.CLIVersion = "v0.9.0"
	state.CLICommit = ""
	if err := state.WriteAtomic(paths.state); err != nil {
		t.Fatalf("rewrite state: %v", err)
	}

	if err := operations.Rollback(context.Background(), &applyOut, configRollbackRequest{Offline: true}); err != nil {
		t.Fatalf("rollback: %v", err)
	}
	state, err = release.ReadState(paths.state)
	if err != nil {
		t.Fatalf("read state after rollback: %v", err)
	}
	if state.CLIVersion != cliVersion || state.CLICommit != cliCommit {
		t.Fatalf("state after rollback = %q/%q, want %q/%q", state.CLIVersion, state.CLICommit, cliVersion, cliCommit)
	}
}
