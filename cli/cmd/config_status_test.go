package cmd

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MrUse77/dots-cli/pkg/release"
)

// seleneComponentManifest declares the shell component with an empty
// dependency_decls list, like the release workflow publishes.
const seleneComponentManifest = `{"schema_version":"1","dependency_decls":[],"components":[{"name":"selene","remote":"https://github.com/MrUse77/Selene-Shell.git","tag":"v0.1.0","commit":"20d3fd13f1f0f769c4f6f36a089f3edc8521871b","path":"home/.config/quickshell/selene"}],"catalog":[{"path":"home/.config/quickshell/selene/VERSION","digest":"d1"}]}`

// writeComponentStatusFixture builds a status runtime whose applied edition
// retains an artifact carrying the given manifest, and returns it together
// with a fresh empty home for the caller to set up the component tree in.
func writeComponentStatusFixture(t *testing.T, manifest string) (*configRuntime, string) {
	t.Helper()
	artifacts := filepath.Join(t.TempDir(), "artifacts")
	digest := strings.Repeat("a", 64)
	root := filepath.Join(artifacts, digest)
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatalf("create artifact dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "manifest.json"), []byte(manifest), 0o644); err != nil {
		t.Fatalf("write manifest: %v", err)
	}
	home := t.TempDir()
	current := release.Identity{Tag: "config-v1.0.0", Digest: digest}
	return newConfigRuntime(configRuntimeDependencies{
		paths:   configPaths{lock: "/state/lock", state: "/state/state.json", artifacts: artifacts, home: home},
		lock:    &stubConfigLock{},
		journal: &stubConfigJournal{outcome: release.JournalOutcomeCommitted},
		readState: func(string) (*release.State, error) {
			return &release.State{Current: &current}, nil
		},
	}), home
}

func decodeStatusJSON(t *testing.T, out *bytes.Buffer) map[string]any {
	t.Helper()
	var got map[string]any
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("decode status JSON %q: %v", out.String(), err)
	}
	return got
}

func statusComponent(t *testing.T, report map[string]any) map[string]any {
	t.Helper()
	components, ok := report["components"].([]any)
	if !ok || len(components) != 1 {
		t.Fatalf("status JSON = %#v, want one component", report)
	}
	component, ok := components[0].(map[string]any)
	if !ok {
		t.Fatalf("component entry = %#v, want object", components[0])
	}
	return component
}

func TestConfigStatus_ReportsLegacyUnknownWithoutPreviousIdentity(t *testing.T) {
	t.Parallel()

	artifacts := filepath.Join(t.TempDir(), "artifacts")
	operations := newConfigRuntime(configRuntimeDependencies{
		paths:   configPaths{lock: "/state/lock", state: "/state/state.json", artifacts: artifacts},
		lock:    &stubConfigLock{},
		journal: &stubConfigJournal{outcome: release.JournalOutcomeCommitted},
		readState: func(string) (*release.State, error) {
			return nil, os.ErrNotExist
		},
	})

	var out bytes.Buffer
	if err := operations.Status(t.Context(), &out, configStatusRequest{}); err != nil {
		t.Fatalf("status: %v", err)
	}
	printed := out.String()
	for _, want := range []string{"current: legacy/unknown", "retained artifacts: 0", "orphan artifacts: 0", "journal: clean"} {
		if !strings.Contains(printed, want) {
			t.Fatalf("status output %q does not contain %q", printed, want)
		}
	}
	if strings.Contains(printed, "previous:") {
		t.Fatalf("legacy status unexpectedly reports previous identity: %q", printed)
	}
}

func TestConfigStatus_ReportsDeclaredComponentWithMatchingObservedVersion(t *testing.T) {
	t.Parallel()

	operations, home := writeComponentStatusFixture(t, seleneComponentManifest)
	tree := filepath.Join(home, ".config", "quickshell", "selene")
	if err := os.MkdirAll(tree, 0o755); err != nil {
		t.Fatalf("create shell tree: %v", err)
	}
	if err := os.WriteFile(filepath.Join(tree, "VERSION"), []byte("0.1.0\n"), 0o644); err != nil {
		t.Fatalf("write VERSION: %v", err)
	}
	var out bytes.Buffer
	if err := operations.Status(t.Context(), &out, configStatusRequest{JSON: true}); err != nil {
		t.Fatalf("status JSON: %v", err)
	}
	got := decodeStatusJSON(t, &out)
	component := statusComponent(t, got)
	if component["name"] != "selene" || component["path"] != "home/.config/quickshell/selene" {
		t.Fatalf("component identity = %#v", component)
	}
	declared, ok := component["declared"].(map[string]any)
	if !ok {
		t.Fatalf("declared = %#v, want object", component["declared"])
	}
	if declared["tag"] != "v0.1.0" || declared["commit"] != "20d3fd13f1f0f769c4f6f36a089f3edc8521871b" {
		t.Fatalf("declared = %#v", declared)
	}
	if component["present"] != true || component["observed"] != "0.1.0" {
		t.Fatalf("observed component = %#v", component)
	}
	if _, divergent := component["divergence"]; divergent {
		t.Fatalf("matching versions unexpectedly report divergence: %#v", component)
	}
}

func TestConfigStatus_ReportsDivergentComponentWithoutFailing(t *testing.T) {
	t.Parallel()

	operations, home := writeComponentStatusFixture(t, seleneComponentManifest)
	tree := filepath.Join(home, ".config", "quickshell", "selene")
	if err := os.MkdirAll(tree, 0o755); err != nil {
		t.Fatalf("create shell tree: %v", err)
	}
	// The Selene tag legitimately runs ahead of or behind the edition's pin:
	// the divergence is a fact to report, not a failure.
	if err := os.WriteFile(filepath.Join(tree, "VERSION"), []byte("0.2.0\n"), 0o644); err != nil {
		t.Fatalf("write VERSION: %v", err)
	}
	var out bytes.Buffer
	if err := operations.Status(t.Context(), &out, configStatusRequest{JSON: true}); err != nil {
		t.Fatalf("status JSON with divergence must still exit 0: %v", err)
	}
	got := decodeStatusJSON(t, &out)
	component := statusComponent(t, got)
	if component["observed"] != "0.2.0" || component["present"] != true {
		t.Fatalf("divergent component observation = %#v", component)
	}
	divergence, ok := component["divergence"].(string)
	if !ok || !strings.Contains(divergence, "v0.1.0") || !strings.Contains(divergence, "0.2.0") {
		t.Fatalf("divergence = %#v, want explicit declared/observed text", component["divergence"])
	}

	var textOut bytes.Buffer
	if err := operations.Status(t.Context(), &textOut, configStatusRequest{}); err != nil {
		t.Fatalf("status text with divergence must still exit 0: %v", err)
	}
	printed := textOut.String()
	for _, want := range []string{"component selene: declared v0.1.0 (20d3fd13f1f0f769c4f6f36a089f3edc8521871b) / observed 0.2.0", "divergence: declared tag v0.1.0 does not match observed version 0.2.0"} {
		if !strings.Contains(printed, want) {
			t.Fatalf("status text %q does not contain %q", printed, want)
		}
	}
}

// config status reports each component's tree ownership as one more fact
// next to declared/present/observed, in the fixed five-value vocabulary, and
// never fails because of it: without this a user cannot see why apply
// refuses to write over the tree.
func TestConfigStatus_ReportsComponentOwnership(t *testing.T) {
	t.Parallel()

	t.Run("self", func(t *testing.T) {
		t.Parallel()
		operations, home := writeComponentStatusFixture(t, seleneComponentManifest)
		tree := filepath.Join(home, ".config", "quickshell", "selene")
		if err := os.MkdirAll(tree, 0o755); err != nil {
			t.Fatalf("create shell tree: %v", err)
		}
		if err := os.WriteFile(filepath.Join(tree, "VERSION"), []byte("0.1.0\n"), 0o644); err != nil {
			t.Fatalf("write VERSION: %v", err)
		}
		marker := "name=selene\nversion=v0.1.0\ninstalled_at=2025-01-02T03:04:05Z\nowner=self\n"
		if err := os.WriteFile(filepath.Join(tree, release.SeleneMarkerName), []byte(marker), 0o644); err != nil {
			t.Fatalf("write marker: %v", err)
		}

		var out bytes.Buffer
		if err := operations.Status(t.Context(), &out, configStatusRequest{JSON: true}); err != nil {
			t.Fatalf("status JSON must not fail on ownership: %v", err)
		}
		component := statusComponent(t, decodeStatusJSON(t, &out))
		if component["ownership"] != "self" {
			t.Fatalf("ownership = %#v, want self", component["ownership"])
		}

		var textOut bytes.Buffer
		if err := operations.Status(t.Context(), &textOut, configStatusRequest{}); err != nil {
			t.Fatalf("status text must not fail on ownership: %v", err)
		}
		if !strings.Contains(textOut.String(), "ownership self") {
			t.Fatalf("status text = %q, want the ownership field", textOut.String())
		}
	})

	t.Run("old", func(t *testing.T) {
		t.Parallel()
		operations, home := writeComponentStatusFixture(t, seleneComponentManifest)
		tree := filepath.Join(home, ".config", "quickshell", "selene")
		if err := os.MkdirAll(tree, 0o755); err != nil {
			t.Fatalf("create shell tree: %v", err)
		}
		marker := "name=selene\nversion=v0.1.0\ninstalled_at=2025-01-02T03:04:05Z\n"
		if err := os.WriteFile(filepath.Join(tree, release.SeleneMarkerName), []byte(marker), 0o644); err != nil {
			t.Fatalf("write marker: %v", err)
		}

		var out bytes.Buffer
		if err := operations.Status(t.Context(), &out, configStatusRequest{JSON: true}); err != nil {
			t.Fatalf("status JSON: %v", err)
		}
		component := statusComponent(t, decodeStatusJSON(t, &out))
		if component["ownership"] != "old" {
			t.Fatalf("ownership = %#v, want old (it resolves to self, and status must say why apply refuses)", component["ownership"])
		}
		var textOut bytes.Buffer
		if err := operations.Status(t.Context(), &textOut, configStatusRequest{}); err != nil {
			t.Fatalf("status text: %v", err)
		}
		if !strings.Contains(textOut.String(), "ownership old") {
			t.Fatalf("status text = %q, want ownership old", textOut.String())
		}
	})

	t.Run("edition and absent", func(t *testing.T) {
		t.Parallel()
		operations, home := writeComponentStatusFixture(t, seleneComponentManifest)
		tree := filepath.Join(home, ".config", "quickshell", "selene")
		if err := os.MkdirAll(tree, 0o755); err != nil {
			t.Fatalf("create shell tree: %v", err)
		}

		var out bytes.Buffer
		if err := operations.Status(t.Context(), &out, configStatusRequest{JSON: true}); err != nil {
			t.Fatalf("status JSON: %v", err)
		}
		component := statusComponent(t, decodeStatusJSON(t, &out))
		if component["ownership"] != "absent" {
			t.Fatalf("ownership = %#v, want absent for a tree without a marker", component["ownership"])
		}

		edition := "name=selene\nversion=v0.1.0\ninstalled_at=2025-01-02T03:04:05Z\nowner=edition\n"
		if err := os.WriteFile(filepath.Join(tree, release.SeleneMarkerName), []byte(edition), 0o644); err != nil {
			t.Fatalf("write marker: %v", err)
		}
		out.Reset()
		if err := operations.Status(t.Context(), &out, configStatusRequest{JSON: true}); err != nil {
			t.Fatalf("status JSON: %v", err)
		}
		component = statusComponent(t, decodeStatusJSON(t, &out))
		if component["ownership"] != "edition" {
			t.Fatalf("ownership = %#v, want edition", component["ownership"])
		}
	})
}

// A tree whose presence cannot be determined (the stat fails with something
// other than not-exist) has an ownership nobody observed: reporting `absent`
// would invent the one fact the apply refusal speaks in. Status reports the
// ownership as unknown instead — the field stays empty in JSON, the text says
// `ownership unknown` — and still never fails because of it.
func TestConfigStatus_ReportsUnknownOwnershipWhenPresenceIsUnknown(t *testing.T) {
	t.Parallel()

	operations, home := writeComponentStatusFixture(t, seleneComponentManifest)
	tree := filepath.Join(home, ".config", "quickshell", "selene")
	// A self-symlink loop at the tree path makes the stat fail with ELOOP:
	// not not-exist, and it fails whatever the euid is, so the unknown form
	// is staged without permission games that root would bypass.
	if err := os.MkdirAll(filepath.Dir(tree), 0o755); err != nil {
		t.Fatalf("create quickshell dir: %v", err)
	}
	if err := os.Symlink(tree, tree); err != nil {
		t.Fatalf("stage a symlink loop at the tree path: %v", err)
	}

	var out bytes.Buffer
	if err := operations.Status(t.Context(), &out, configStatusRequest{JSON: true}); err != nil {
		t.Fatalf("status JSON with an unstatable tree must not fail: %v", err)
	}
	component := statusComponent(t, decodeStatusJSON(t, &out))
	if _, claimed := component["ownership"]; claimed {
		t.Fatalf("unknown presence must not claim an ownership in JSON: %#v", component)
	}
	note, ok := component["note"].(string)
	if !ok || !strings.Contains(note, "presence unknown") {
		t.Fatalf("note = %#v, want an explicit presence-unknown motive", component["note"])
	}

	var textOut bytes.Buffer
	if err := operations.Status(t.Context(), &textOut, configStatusRequest{}); err != nil {
		t.Fatalf("status text with an unstatable tree must not fail: %v", err)
	}
	printed := textOut.String()
	if strings.Contains(printed, "ownership absent") {
		t.Fatalf("status text claims ownership absent while presence is unknown:\n%s", printed)
	}
	if !strings.Contains(printed, "presence unknown") || !strings.Contains(printed, "ownership unknown") {
		t.Fatalf("status text = %q, want presence unknown and ownership unknown", printed)
	}
}

func TestConfigStatus_ReportsComponentWithoutTreeAsNotPresent(t *testing.T) {
	t.Parallel()

	operations, _ := writeComponentStatusFixture(t, seleneComponentManifest)
	var out bytes.Buffer
	if err := operations.Status(t.Context(), &out, configStatusRequest{JSON: true}); err != nil {
		t.Fatalf("status JSON: %v", err)
	}
	got := decodeStatusJSON(t, &out)
	component := statusComponent(t, got)
	if component["present"] != false {
		t.Fatalf("absent tree must report the component as not present: %#v", component)
	}
	if _, observed := component["observed"]; observed {
		t.Fatalf("absent tree must not invent an observed version: %#v", component)
	}
	if _, divergent := component["divergence"]; divergent {
		t.Fatalf("absent tree must not report divergence: %#v", component)
	}

	var textOut bytes.Buffer
	if err := operations.Status(t.Context(), &textOut, configStatusRequest{}); err != nil {
		t.Fatalf("status text: %v", err)
	}
	if !strings.Contains(textOut.String(), "component selene: declared v0.1.0 (20d3fd13f1f0f769c4f6f36a089f3edc8521871b) / not present") {
		t.Fatalf("status text = %q, want not-present report", textOut.String())
	}
}

func TestConfigStatus_DegradesWhenVersionIsADirectory(t *testing.T) {
	t.Parallel()

	operations, home := writeComponentStatusFixture(t, seleneComponentManifest)
	tree := filepath.Join(home, ".config", "quickshell", "selene")
	if err := os.MkdirAll(filepath.Join(tree, "VERSION"), 0o755); err != nil {
		t.Fatalf("create VERSION directory: %v", err)
	}

	var out bytes.Buffer
	if err := operations.Status(t.Context(), &out, configStatusRequest{JSON: true}); err != nil {
		t.Fatalf("status with an unreadable VERSION must degrade, not fail: %v", err)
	}
	got := decodeStatusJSON(t, &out)
	component := statusComponent(t, got)
	if component["present"] != true {
		t.Fatalf("tree exists; component must be present: %#v", component)
	}
	if _, observed := component["observed"]; observed {
		t.Fatalf("unreadable VERSION must not invent an observed version: %#v", component)
	}
	note, ok := component["note"].(string)
	if !ok || !strings.Contains(note, "unreadable") {
		t.Fatalf("note = %#v, want an explicit unreadable-VERSION motive", component["note"])
	}
	if got["current"] != "config-v1.0.0" || got["journal"] != "clean" {
		t.Fatalf("rest of the report must stand: %#v", got)
	}

	var textOut bytes.Buffer
	if err := operations.Status(t.Context(), &textOut, configStatusRequest{}); err != nil {
		t.Fatalf("status text must degrade too: %v", err)
	}
	if !strings.Contains(textOut.String(), "observed unavailable (VERSION unreadable:") {
		t.Fatalf("status text = %q, want observed unavailable with the motive", textOut.String())
	}
}

func TestConfigStatus_DegradesWhenVersionUnreadable(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root reads through chmod 000; the degradation is covered by the directory case")
	}

	operations, home := writeComponentStatusFixture(t, seleneComponentManifest)
	tree := filepath.Join(home, ".config", "quickshell", "selene")
	if err := os.MkdirAll(tree, 0o755); err != nil {
		t.Fatalf("create shell tree: %v", err)
	}
	versionPath := filepath.Join(tree, "VERSION")
	if err := os.WriteFile(versionPath, []byte("0.1.0\n"), 0o644); err != nil {
		t.Fatalf("write VERSION: %v", err)
	}
	if err := os.Chmod(versionPath, 0o000); err != nil {
		t.Fatalf("chmod VERSION: %v", err)
	}

	var out bytes.Buffer
	if err := operations.Status(t.Context(), &out, configStatusRequest{JSON: true}); err != nil {
		t.Fatalf("status with an unreadable VERSION must degrade, not fail: %v", err)
	}
	got := decodeStatusJSON(t, &out)
	component := statusComponent(t, got)
	if component["present"] != true {
		t.Fatalf("tree exists; component must be present: %#v", component)
	}
	if _, observed := component["observed"]; observed {
		t.Fatalf("unreadable VERSION must not invent an observed version: %#v", component)
	}
	note, ok := component["note"].(string)
	if !ok || !strings.Contains(note, "unreadable") {
		t.Fatalf("note = %#v, want an explicit unreadable-VERSION motive", component["note"])
	}
}

func TestConfigStatus_TreeWithoutVersionIsPresent(t *testing.T) {
	t.Parallel()

	operations, home := writeComponentStatusFixture(t, seleneComponentManifest)
	if err := os.MkdirAll(filepath.Join(home, ".config", "quickshell", "selene"), 0o755); err != nil {
		t.Fatalf("create shell tree: %v", err)
	}

	var out bytes.Buffer
	if err := operations.Status(t.Context(), &out, configStatusRequest{JSON: true}); err != nil {
		t.Fatalf("status JSON: %v", err)
	}
	component := statusComponent(t, decodeStatusJSON(t, &out))
	if component["present"] != true {
		t.Fatalf("tree exists; presence must follow the tree, not the VERSION file: %#v", component)
	}
	if _, observed := component["observed"]; observed {
		t.Fatalf("missing VERSION must not invent an observed version: %#v", component)
	}
	if _, divergent := component["divergence"]; divergent {
		t.Fatalf("no observed version means no divergence: %#v", component)
	}
}

func TestConfigStatus_TagWithoutVPrefixDoesNotDiverge(t *testing.T) {
	t.Parallel()

	// v0.1.0 and 0.1.0 are the same version: an optional leading v on either
	// side must not read as divergence, while a real mismatch still does.
	manifest := strings.Replace(seleneComponentManifest, `"tag":"v0.1.0"`, `"tag":"0.1.0"`, 1)
	operations, home := writeComponentStatusFixture(t, manifest)
	tree := filepath.Join(home, ".config", "quickshell", "selene")
	if err := os.MkdirAll(tree, 0o755); err != nil {
		t.Fatalf("create shell tree: %v", err)
	}
	if err := os.WriteFile(filepath.Join(tree, "VERSION"), []byte("0.1.0\n"), 0o644); err != nil {
		t.Fatalf("write VERSION: %v", err)
	}

	var out bytes.Buffer
	if err := operations.Status(t.Context(), &out, configStatusRequest{JSON: true}); err != nil {
		t.Fatalf("status JSON: %v", err)
	}
	component := statusComponent(t, decodeStatusJSON(t, &out))
	if _, divergent := component["divergence"]; divergent {
		t.Fatalf("v-less declared tag must not diverge from the same version: %#v", component)
	}
}

func TestConfigStatus_OmitsComponentsForManifestsWithoutDeclarations(t *testing.T) {
	t.Parallel()

	artifacts := filepath.Join(t.TempDir(), "artifacts")
	digest := strings.Repeat("a", 64)
	root := filepath.Join(artifacts, digest)
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatalf("create artifact dir: %v", err)
	}
	manifest := `{"schema_version":"1","catalog":[{"path":"home/.config/hypr","digest":"d1"}]}`
	if err := os.WriteFile(filepath.Join(root, "manifest.json"), []byte(manifest), 0o644); err != nil {
		t.Fatalf("write manifest: %v", err)
	}
	current := release.Identity{Tag: "config-v1.0.0", Digest: digest}
	operations := newConfigRuntime(configRuntimeDependencies{
		paths:   configPaths{lock: "/state/lock", state: "/state/state.json", artifacts: artifacts, home: t.TempDir()},
		lock:    &stubConfigLock{},
		journal: &stubConfigJournal{outcome: release.JournalOutcomeCommitted},
		readState: func(string) (*release.State, error) {
			return &release.State{Current: &current}, nil
		},
	})

	var out bytes.Buffer
	if err := operations.Status(t.Context(), &out, configStatusRequest{JSON: true}); err != nil {
		t.Fatalf("status JSON: %v", err)
	}
	got := decodeStatusJSON(t, &out)
	if _, present := got["components"]; present {
		t.Fatalf("manifest without component declarations must not add components: %#v", got)
	}
}

func TestConfigStatus_ReportsVerifiedRetentionAndOrphansAsJSON(t *testing.T) {
	t.Parallel()

	artifacts := filepath.Join(t.TempDir(), "artifacts")
	current := release.Identity{Tag: "config-v2.0.0", Digest: strings.Repeat("a", 64)}
	previous := release.Identity{Tag: "config-v1.0.0", Digest: strings.Repeat("b", 64)}
	orphan := strings.Repeat("c", 64)
	for _, digest := range []string{current.Digest, previous.Digest, orphan} {
		if err := os.MkdirAll(filepath.Join(artifacts, digest), 0o755); err != nil {
			t.Fatalf("create artifact %s: %v", digest, err)
		}
	}
	// The retained artifact carries no manifest.json: a diagnostic command
	// must degrade gracefully, reporting the identities and retention counts
	// while omitting the component section.
	operations := newConfigRuntime(configRuntimeDependencies{
		paths:   configPaths{lock: "/state/lock", state: "/state/state.json", artifacts: artifacts},
		lock:    &stubConfigLock{},
		journal: &stubConfigJournal{outcome: release.JournalOutcomeCommitted},
		readState: func(string) (*release.State, error) {
			return &release.State{Current: &current, Previous: &previous, LastCompletedRunID: "run-2"}, nil
		},
	})

	var out bytes.Buffer
	if err := operations.Status(t.Context(), &out, configStatusRequest{JSON: true}); err != nil {
		t.Fatalf("status JSON: %v", err)
	}
	got := decodeStatusJSON(t, &out)
	if got["current"] != current.Tag || got["current_digest"] != current.Digest || got["previous"] != previous.Tag || got["previous_digest"] != previous.Digest {
		t.Fatalf("status identities = %#v", got)
	}
	if got["retention_count"] != float64(2) || got["orphan_count"] != float64(1) || got["journal"] != "clean" {
		t.Fatalf("status retention = %#v", got)
	}
	// Missing retained metadata degrades: the component section is omitted,
	// the rest of the report stands, and the command does not fail.
	if _, present := got["components"]; present {
		t.Fatalf("status without a retained manifest must omit components: %#v", got)
	}
}

func TestConfigStatus_DisclosesUnresolvedJournalWithoutRecoveryMutation(t *testing.T) {
	t.Parallel()

	recoveryCalls := 0
	journal := &stubConfigJournal{
		outcome: release.JournalOutcomeUncommitted,
		records: []release.JournalRecord{
			{OpID: "run-crash", Phase: release.JournalOpStart, Tag: "config-v2.0.0", Digest: strings.Repeat("d", 64)},
			{OpID: "run-crash", Phase: release.JournalPrepared},
		},
	}
	operations := newConfigRuntime(configRuntimeDependencies{
		paths:   configPaths{lock: "/state/lock", state: "/state/state.json", artifacts: filepath.Join(t.TempDir(), "artifacts")},
		lock:    &stubConfigLock{},
		journal: journal,
		readState: func(string) (*release.State, error) {
			return &release.State{}, nil
		},
		recoverJournal: func() error {
			recoveryCalls++
			return nil
		},
	})

	var out bytes.Buffer
	if err := operations.Status(t.Context(), &out, configStatusRequest{}); err != nil {
		t.Fatalf("status unresolved journal: %v", err)
	}
	if !strings.Contains(out.String(), "journal: unresolved (uncommitted)") {
		t.Fatalf("status output = %q, want unresolved journal", out.String())
	}
	if recoveryCalls != 0 || len(journal.appends) != 0 {
		t.Fatalf("status mutated recovery state: recovery calls=%d appends=%d", recoveryCalls, len(journal.appends))
	}
}
