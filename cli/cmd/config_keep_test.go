package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/MrUse77/dots-cli/pkg/installer/transaction"
	"github.com/MrUse77/dots-cli/pkg/release"
	"github.com/spf13/cobra"
)

// keepFixture wires a real apply runtime over three retained editions
// (config-v1/v2/v3, distinct .zshrc and theme bundle contents), reusing the
// buildConfigArchive/integrationReleaseClient fixtures of the apply tests.
type keepFixture struct {
	operations configOperations
	paths      configPaths
	home       string
	identities map[string]release.Identity
}

func newKeepFixture(t *testing.T) *keepFixture {
	t.Helper()
	home := t.TempDir()
	dataRoot := filepath.Join(t.TempDir(), "moonarch-data")
	stateRoot := filepath.Join(t.TempDir(), "moonarch-state")
	themesRoot := filepath.Join(home, ".local", "share", "moonarch", "themes")
	if err := os.MkdirAll(themesRoot, 0o755); err != nil {
		t.Fatalf("create themes root: %v", err)
	}
	if err := os.Symlink("tokyo-night", filepath.Join(themesRoot, "current")); err != nil {
		t.Fatalf("create current theme: %v", err)
	}

	client := &integrationReleaseClient{releases: map[string]release.Release{}, assets: map[string][]byte{}}
	identities := map[string]release.Identity{}
	for _, fixture := range []struct {
		tag, zsh, theme string
	}{
		{tag: "config-v1.0.0", zsh: "release-a", theme: "theme-a"},
		{tag: "config-v2.0.0", zsh: "release-b", theme: "theme-b"},
		{tag: "config-v3.0.0", zsh: "release-c", theme: "theme-c"},
	} {
		archive, digest := buildConfigArchive(t, fixture.zsh, fixture.theme)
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
		cliVersion:      "v1.0.0",
	})
	return &keepFixture{operations: operations, paths: paths, home: home, identities: identities}
}

func (f *keepFixture) zshrc() string { return filepath.Join(f.home, ".zshrc") }

func (f *keepFixture) themeConf() string {
	return filepath.Join(f.home, ".local", "share", "moonarch", "themes", "tokyo-night", "theme.conf")
}

func (f *keepFixture) apply(t *testing.T, req configApplyRequest) (string, error) {
	t.Helper()
	var out bytes.Buffer
	err := f.operations.Apply(context.Background(), &out, req)
	return out.String(), err
}

func (f *keepFixture) status(t *testing.T, asJSON bool) (string, error) {
	t.Helper()
	var out bytes.Buffer
	err := f.operations.Status(context.Background(), &out, configStatusRequest{JSON: asJSON})
	return out.String(), err
}

func (f *keepFixture) readState(t *testing.T) *release.State {
	t.Helper()
	state, err := release.ReadState(f.paths.state)
	if err != nil {
		t.Fatalf("read state: %v", err)
	}
	return state
}

func (f *keepFixture) readJournal(t *testing.T) []release.JournalRecord {
	t.Helper()
	data, err := os.ReadFile(f.paths.journal)
	if err != nil {
		t.Fatalf("read journal: %v", err)
	}
	var records []release.JournalRecord
	for _, line := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var rec release.JournalRecord
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("parse journal line %q: %v", line, err)
		}
		records = append(records, rec)
	}
	return records
}

// driftZshrc turns the installed .zshrc into user-owned drift, exactly the
// shape the spec's third piece is for: a target that differs and that the
// user declares instead of authorizing.
func (f *keepFixture) driftZshrc(t *testing.T) {
	t.Helper()
	if err := os.WriteFile(f.zshrc(), []byte("user-custom"), 0o644); err != nil {
		t.Fatalf("drift zshrc: %v", err)
	}
}

// applyKeptV2 installs edition v2 keeping the drifted .zshrc, the exact
// audited-exception flow the contract adds.
func (f *keepFixture) applyKeptV2(t *testing.T) {
	t.Helper()
	out, err := f.apply(t, configApplyRequest{Tag: "config-v2.0.0", KeepPaths: []string{"~/.zshrc"}})
	if err != nil {
		t.Fatalf("kept apply config-v2.0.0: %v\noutput: %s", err, out)
	}
}

func TestConfigApplyKeepFlagIsRepeatable(t *testing.T) {
	t.Parallel()

	var applied []configApplyRequest
	operations := &stubConfigOperations{apply: func(_ context.Context, _ io.Writer, req configApplyRequest) error {
		applied = append(applied, req)
		return nil
	}}
	command := newConfigCommand(func(*cobra.Command) configOperations { return operations })
	command.SetArgs([]string{"apply", "config-v1.0.0", "--keep", "/home/u/.zshrc", "--keep", "~/.zshrc"})
	if err := command.Execute(); err != nil {
		t.Fatalf("execute apply with two --keep flags: %v", err)
	}
	if len(applied) != 1 {
		t.Fatalf("apply calls = %d, want 1", len(applied))
	}
	if want := []string{"/home/u/.zshrc", "~/.zshrc"}; !reflect.DeepEqual(applied[0].KeepPaths, want) {
		t.Fatalf("keep paths = %#v, want %#v", applied[0].KeepPaths, want)
	}
}

// TestConfigKeep_AppliesWithoutAuthorizationAndLeavesBytes proves the decided
// semantics: a kept drifted target needs no --authorize-drift, its bytes are
// untouched, and the exception is audited in the journal and the inventory of
// that run, marked kept and never mutated.
func TestConfigKeep_AppliesWithoutAuthorizationAndLeavesBytes(t *testing.T) {
	t.Parallel()

	f := newKeepFixture(t)
	if out, err := f.apply(t, configApplyRequest{Tag: "config-v1.0.0"}); err != nil {
		t.Fatalf("apply config-v1.0.0: %v\noutput: %s", err, out)
	}
	f.driftZshrc(t)
	f.applyKeptV2(t)

	kept, err := os.ReadFile(f.zshrc())
	if err != nil || string(kept) != "user-custom" {
		t.Fatalf("kept .zshrc = %q, err %v, want user-custom untouched", string(kept), err)
	}
	updated, err := os.ReadFile(f.themeConf())
	if err != nil || string(updated) != "theme-b" {
		t.Fatalf("non-kept theme.conf = %q, err %v, want theme-b updated", string(updated), err)
	}

	state := f.readState(t)
	wantIdentity := f.identities["config-v2.0.0"]
	if state.Current == nil || *state.Current != wantIdentity {
		t.Fatalf("state after kept apply = %#v, want %v", state.Current, wantIdentity)
	}

	// Journal: one kept event naming the run, the path and the edition tag,
	// and no mutated event for the kept path.
	records := f.readJournal(t)
	var keptRecords []release.JournalRecord
	var runMutated []release.JournalRecord
	for _, rec := range records {
		if rec.OpID != state.LastCompletedRunID {
			continue
		}
		switch rec.Phase {
		case release.JournalKept:
			keptRecords = append(keptRecords, rec)
		case release.JournalMutated:
			runMutated = append(runMutated, rec)
		}
	}
	if len(keptRecords) != 1 {
		t.Fatalf("kept journal records = %#v, want exactly one", keptRecords)
	}
	if keptRecords[0].Tag != "config-v2.0.0" || keptRecords[0].Digest != wantIdentity.Digest {
		t.Fatalf("kept record identity = %s/%s, want config-v2.0.0/%s", keptRecords[0].Tag, keptRecords[0].Digest, wantIdentity.Digest)
	}
	if keptRecords[0].Payload != f.zshrc() {
		t.Fatalf("kept record payload = %#v, want %q", keptRecords[0].Payload, f.zshrc())
	}
	for _, rec := range runMutated {
		if rec.Payload == f.zshrc() {
			t.Fatalf("kept path %q also recorded as mutated", f.zshrc())
		}
	}

	// Inventory of that run: the kept exception with a kept state, the rest
	// mutated, and the provenance of the applied edition.
	inventory, err := loadInventory(f.paths.backupRoot, state.LastCompletedRunID)
	if err != nil {
		t.Fatalf("read kept run inventory: %v", err)
	}
	if inventory.ReleaseProvenance == nil || inventory.ReleaseProvenance.Tag != "config-v2.0.0" {
		t.Fatalf("inventory provenance = %#v, want config-v2.0.0", inventory.ReleaseProvenance)
	}
	keptEntries := 0
	for _, entry := range inventory.Entries {
		if entry.Target.Destination != f.zshrc() {
			if entry.State != transaction.EntryMutated {
				t.Fatalf("non-kept entry %q state = %q, want mutated", entry.Target.Destination, entry.State)
			}
			continue
		}
		keptEntries++
		if entry.State != keptInventoryState {
			t.Fatalf("kept entry state = %q, want %q", entry.State, keptInventoryState)
		}
		if entry.State == transaction.EntryMutated {
			t.Fatalf("kept entry %q claims a mutation", entry.Target.Destination)
		}
	}
	if keptEntries != 1 {
		t.Fatalf("kept inventory entries for %q = %d, want 1", f.zshrc(), keptEntries)
	}
}

// TestConfigKeep_WithoutKeepStillDemandsDriftToken is the regression guard
// the spec paragraph forbids breaking: no implicit "skip everything
// modified". The same drifted tree without --keep demands the evidence token.
func TestConfigKeep_WithoutKeepStillDemandsDriftToken(t *testing.T) {
	t.Parallel()

	f := newKeepFixture(t)
	if out, err := f.apply(t, configApplyRequest{Tag: "config-v1.0.0"}); err != nil {
		t.Fatalf("apply config-v1.0.0: %v\noutput: %s", err, out)
	}
	f.driftZshrc(t)

	out, err := f.apply(t, configApplyRequest{Tag: "config-v2.0.0"})
	if !errors.Is(err, errDriftAuthorizationRequired) {
		t.Fatalf("unkept apply error = %v, want drift authorization required\noutput: %s", err, out)
	}
	if !strings.Contains(out, f.zshrc()) {
		t.Fatalf("drift output %q does not name the drifted path", out)
	}

	kept, err := os.ReadFile(f.zshrc())
	if err != nil || string(kept) != "user-custom" {
		t.Fatalf("refused apply mutated .zshrc to %q (err %v)", string(kept), err)
	}
	if state := f.readState(t); state.Current == nil || *state.Current != f.identities["config-v1.0.0"] {
		t.Fatalf("state after refused apply = %#v, want config-v1.0.0", state.Current)
	}
	for _, rec := range f.readJournal(t) {
		if rec.Phase == release.JournalKept {
			t.Fatalf("refused apply recorded a kept event: %#v", rec)
		}
	}
}

// TestConfigKeep_StatusShowsExceptionOfCurrentEditionOnly proves the
// exception is visible in config status in text and JSON while that edition
// is current, and disappears once another edition is applied. The later
// without-keep apply still sees the drift again and demands the token: the
// exception is per-apply, not sticky.
func TestConfigKeep_StatusShowsExceptionOfCurrentEditionOnly(t *testing.T) {
	t.Parallel()

	f := newKeepFixture(t)
	if out, err := f.apply(t, configApplyRequest{Tag: "config-v1.0.0"}); err != nil {
		t.Fatalf("apply config-v1.0.0: %v\noutput: %s", err, out)
	}
	f.driftZshrc(t)
	f.applyKeptV2(t)

	text, err := f.status(t, false)
	if err != nil {
		t.Fatalf("status text: %v\noutput: %s", err, text)
	}
	if !strings.Contains(text, "kept exception: "+f.zshrc()) {
		t.Fatalf("status text %q does not report the kept exception", text)
	}
	jsonOut, err := f.status(t, true)
	if err != nil {
		t.Fatalf("status json: %v\noutput: %s", err, jsonOut)
	}
	var report map[string]any
	if err := json.Unmarshal([]byte(jsonOut), &report); err != nil {
		t.Fatalf("decode status JSON %q: %v", jsonOut, err)
	}
	if report["current"] != "config-v2.0.0" {
		t.Fatalf("status current = %#v, want config-v2.0.0", report["current"])
	}
	kept, ok := report["kept_exceptions"].([]any)
	if !ok || len(kept) != 1 {
		t.Fatalf("status JSON kept_exceptions = %#v, want one entry", report["kept_exceptions"])
	}
	entry, ok := kept[0].(map[string]any)
	if !ok || entry["path"] != f.zshrc() {
		t.Fatalf("kept exception entry = %#v, want path %q", kept[0], f.zshrc())
	}

	// A later apply without --keep sees the same drift again and demands the
	// token; with it, edition v3 replaces the kept file. The exception never
	// carried over.
	refused, err := f.apply(t, configApplyRequest{Tag: "config-v3.0.0"})
	if !errors.Is(err, errDriftAuthorizationRequired) {
		t.Fatalf("v3 apply without keep error = %v, want drift authorization required\noutput: %s", err, refused)
	}
	token := extractDriftToken(t, refused)
	if out, err := f.apply(t, configApplyRequest{Tag: "config-v3.0.0", AuthorizeDrift: token}); err != nil {
		t.Fatalf("authorized v3 apply: %v\noutput: %s", err, out)
	}
	if got, readErr := os.ReadFile(f.zshrc()); readErr != nil || string(got) != "release-c" {
		t.Fatalf("authorized v3 apply left .zshrc = %q (err %v), want release-c", string(got), readErr)
	}

	text, err = f.status(t, false)
	if err != nil {
		t.Fatalf("status text after v3: %v\noutput: %s", err, text)
	}
	if strings.Contains(text, "kept exception") {
		t.Fatalf("status text after v3 still reports a kept exception: %s", text)
	}
	jsonOut, err = f.status(t, true)
	if err != nil {
		t.Fatalf("status json after v3: %v\noutput: %s", err, jsonOut)
	}
	report = map[string]any{}
	if err := json.Unmarshal([]byte(jsonOut), &report); err != nil {
		t.Fatalf("decode status JSON %q: %v", jsonOut, err)
	}
	if report["kept_exceptions"] != nil {
		t.Fatalf("status JSON after v3 kept_exceptions = %#v, want absent", report["kept_exceptions"])
	}
}

// TestConfigKeep_RejectsUnknownPathWithoutMutating proves --keep accepts only
// destinations the plan manages: an unknown or out-of-home path is an error
// naming it, and nothing is mutated.
func TestConfigKeep_RejectsUnknownPathWithoutMutating(t *testing.T) {
	t.Parallel()

	f := newKeepFixture(t)
	if out, err := f.apply(t, configApplyRequest{Tag: "config-v1.0.0"}); err != nil {
		t.Fatalf("apply config-v1.0.0: %v\noutput: %s", err, out)
	}
	f.driftZshrc(t)

	for _, bad := range []string{
		filepath.Join(f.home, ".gitconfig"),
		"/etc/hostname",
		filepath.Join(f.home, ".config", "does-not-exist.conf"),
	} {
		out, err := f.apply(t, configApplyRequest{Tag: "config-v2.0.0", KeepPaths: []string{bad}})
		if err == nil {
			t.Fatalf("keep %q accepted, want an error\noutput: %s", bad, out)
		}
		if !strings.Contains(err.Error(), bad) {
			t.Fatalf("keep %q error %v does not name the path", bad, err)
		}
	}

	kept, err := os.ReadFile(f.zshrc())
	if err != nil || string(kept) != "user-custom" {
		t.Fatalf("rejected keep mutated .zshrc to %q (err %v)", string(kept), err)
	}
	theme, err := os.ReadFile(f.themeConf())
	if err != nil || string(theme) != "theme-a" {
		t.Fatalf("rejected keep mutated theme.conf to %q (err %v)", string(theme), err)
	}
	if state := f.readState(t); state.Current == nil || *state.Current != f.identities["config-v1.0.0"] {
		t.Fatalf("state after rejected keep = %#v, want config-v1.0.0", state.Current)
	}
	for _, rec := range f.readJournal(t) {
		if rec.Phase == release.JournalKept {
			t.Fatalf("rejected keep recorded a kept event: %#v", rec)
		}
	}
}

// TestConfigKeep_RollbackDoesNotRestoreOrInvent proves rollback after a kept
// apply neither restores the kept target (it was never mutated, so there is
// no backup to restore) nor invents an exception it did not record: the kept
// path is drift like any other and rollback demands the token for it.
func TestConfigKeep_RollbackDoesNotRestoreOrInvent(t *testing.T) {
	t.Parallel()

	f := newKeepFixture(t)
	if out, err := f.apply(t, configApplyRequest{Tag: "config-v1.0.0"}); err != nil {
		t.Fatalf("apply config-v1.0.0: %v\noutput: %s", err, out)
	}
	f.driftZshrc(t)
	f.applyKeptV2(t)

	// The kept run must have no backup for the kept path: nothing to restore.
	state := f.readState(t)
	inventory, err := loadInventory(f.paths.backupRoot, state.LastCompletedRunID)
	if err != nil {
		t.Fatalf("read kept run inventory: %v", err)
	}
	for _, entry := range inventory.Entries {
		if entry.Target.Destination == f.zshrc() && entry.BackupPath != "" {
			if _, statErr := os.Stat(entry.BackupPath); statErr == nil {
				t.Fatalf("kept path %q has a backup at %q; a kept target is never mutated", f.zshrc(), entry.BackupPath)
			}
		}
	}

	var rollbackOut bytes.Buffer
	if err := f.operations.Rollback(context.Background(), &rollbackOut, configRollbackRequest{Offline: true}); !errors.Is(err, errDriftAuthorizationRequired) {
		t.Fatalf("rollback error = %v, want drift authorization required for the kept path\noutput: %s", err, rollbackOut.String())
	}
	if got, readErr := os.ReadFile(f.zshrc()); readErr != nil || string(got) != "user-custom" {
		t.Fatalf("rollback left .zshrc = %q (err %v), want user-custom untouched", string(got), readErr)
	}
	if after := f.readState(t); after.Current == nil || *after.Current != f.identities["config-v2.0.0"] {
		t.Fatalf("state after refused rollback = %#v, want config-v2.0.0", after.Current)
	}
	keptCount := 0
	for _, rec := range f.readJournal(t) {
		if rec.Phase == release.JournalKept {
			keptCount++
		}
	}
	if keptCount != 1 {
		t.Fatalf("journal kept records = %d, want only the one the kept apply recorded", keptCount)
	}
}

// A kept tree is the user's, so apply must not write the ownership marker into
// it: that marker would declare an edition the tree does not carry, which is
// exactly the lie the kept exception exists to avoid.
func TestConfigKeepDoesNotStampMarkerIntoKeptTree(t *testing.T) {
	t.Parallel()

	operations, paths, _ := newConfigOperationsForUserOwned(t, []userOwnedFixture{seleneComponentFixture("config-v1.0.0")})
	selene := filepath.Join(paths.home, ".config", "quickshell", "selene")
	// The plan manages the quickshell tree, so that is what a user keeps; the
	// component tree lives under it, which exercises the ancestor branch.
	quickshell := filepath.Dir(selene)
	// The tree already exists — that is the case the exception is for: a
	// machine whose shell the user brought themselves. Without it the marker
	// would be skipped for absence and the test would pass for the wrong
	// reason.
	if err := os.MkdirAll(selene, 0o755); err != nil {
		t.Fatalf("create pre-existing shell tree: %v", err)
	}
	if err := os.WriteFile(filepath.Join(selene, "shell.qml"), []byte("user-qml"), 0o644); err != nil {
		t.Fatalf("write pre-existing shell tree: %v", err)
	}

	var out bytes.Buffer
	err := operations.Apply(context.Background(), &out, configApplyRequest{
		Tag:       "config-v1.0.0",
		KeepPaths: []string{quickshell},
	})
	if err != nil {
		t.Fatalf("apply keeping the component tree: %v\noutput: %s", err, out.String())
	}

	marker := filepath.Join(selene, release.SeleneMarkerName)
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("apply stamped the ownership marker into a kept tree: %v", err)
	}
}

// failPhaseJournal fails exactly one phase's append.
type failPhaseJournal struct {
	configJournal
	failOn release.JournalPhase
}

func (j failPhaseJournal) Append(record release.JournalRecord) error {
	if record.Phase == j.failOn {
		return fmt.Errorf("injected %s append failure", record.Phase)
	}
	return j.configJournal.Append(record)
}

// TestConfigKeep_JournalFailureAtKeptAppendRollsBackLikeCommittedAppend proves
// the kept journal append is a rollback trigger like the committed append.
func TestConfigKeep_JournalFailureAtKeptAppendRollsBackLikeCommittedAppend(t *testing.T) {
	t.Parallel()

	f := newKeepFixture(t)
	if out, err := f.apply(t, configApplyRequest{Tag: "config-v1.0.0"}); err != nil {
		t.Fatalf("apply config-v1.0.0: %v\noutput: %s", err, out)
	}
	f.driftZshrc(t)

	runtime := f.operations.(*configRuntime)
	runtime.deps.journal = failPhaseJournal{configJournal: runtime.deps.journal, failOn: release.JournalKept}

	out, err := f.apply(t, configApplyRequest{Tag: "config-v2.0.0", KeepPaths: []string{"~/.zshrc"}})
	if err == nil {
		t.Fatalf("journal failure at the kept append must fail the apply\noutput: %s", out)
	}
	if got := mustReadFile(t, f.themeConf()); got != "theme-a" {
		t.Fatalf("theme.conf after failed kept append = %q, want theme-a rolled back", got)
	}
	if got := mustReadFile(t, f.zshrc()); got != "user-custom" {
		t.Fatalf("kept .zshrc after failed kept append = %q, want user-custom untouched", got)
	}
	if state := f.readState(t); state.Current == nil || *state.Current != f.identities["config-v1.0.0"] {
		t.Fatalf("state after failed kept append = %#v, want config-v1.0.0", state.Current)
	}
}

// TestConfigKeepRollbackDoesNotStampMarkerIntoKeptTree proves rollback reuses
// the kept exceptions the last completed run recorded, never stamping a kept tree.
func TestConfigKeepRollbackDoesNotStampMarkerIntoKeptTree(t *testing.T) {
	t.Parallel()

	operations, paths, _ := newConfigOperationsForUserOwned(t, []userOwnedFixture{
		seleneComponentFixture("config-v1.0.0"),
		seleneComponentFixture("config-v2.0.0"),
	})
	selene := filepath.Join(paths.home, ".config", "quickshell", "selene")
	quickshell := filepath.Dir(selene)
	moonarchTree := filepath.Join(paths.home, ".config", "moonarch")
	themeTree := filepath.Join(paths.home, ".local", "share", "moonarch", "themes", "tokyo-night")
	if err := os.MkdirAll(selene, 0o755); err != nil {
		t.Fatalf("create pre-existing shell tree: %v", err)
	}
	if err := os.WriteFile(filepath.Join(selene, "shell.qml"), []byte("user-qml"), 0o644); err != nil {
		t.Fatalf("write pre-existing shell tree: %v", err)
	}
	// edition settings mean the sidecar writer would stamp markers unkept.
	writeSeleneSetting(t, paths.home, release.SeleneOwnerEdition)

	for _, step := range []struct {
		tag   string
		keeps []string
	}{
		{"config-v1.0.0", []string{quickshell, moonarchTree}},
		{"config-v2.0.0", []string{quickshell, moonarchTree, filepath.Join(paths.home, ".zshrc"), themeTree}},
	} {
		var out bytes.Buffer
		if err := operations.Apply(context.Background(), &out, configApplyRequest{Tag: step.tag, KeepPaths: step.keeps}); err != nil {
			t.Fatalf("kept %s apply: %v\noutput: %s", step.tag, err, out.String())
		}
	}

	var out bytes.Buffer
	if err := operations.Rollback(context.Background(), &out, configRollbackRequest{Offline: true}); !errors.Is(err, errDriftAuthorizationRequired) {
		t.Fatalf("rollback error = %v, want drift authorization required\noutput: %s", err, out.String())
	}
	token := extractDriftToken(t, out.String())
	out.Reset()
	if err := operations.Rollback(context.Background(), &out, configRollbackRequest{Offline: true, AuthorizeDrift: token}); err != nil {
		t.Fatalf("authorized rollback: %v\noutput: %s", err, out.String())
	}

	marker := filepath.Join(selene, release.SeleneMarkerName)
	if _, statErr := os.Stat(marker); !os.IsNotExist(statErr) {
		t.Fatalf("rollback stamped the ownership marker into the tree the user kept: %v", statErr)
	}
}

// TestConfigKeep_KeptInventoryPersistFailureWarnsAndCommits proves the post-commit
// inventory copy is best-effort: the committed journal is the authoritative record.
func TestConfigKeep_KeptInventoryPersistFailureWarnsAndCommits(t *testing.T) {
	t.Parallel()

	f := newKeepFixture(t)
	runtime := f.operations.(*configRuntime)
	runtime.deps.persistRunInventory = func(string, *transaction.Inventory) error {
		return errors.New("injected inventory persist failure")
	}

	out, err := f.apply(t, configApplyRequest{Tag: "config-v2.0.0", KeepPaths: []string{"~/.zshrc"}})
	if err != nil {
		t.Fatalf("kept inventory persist failure must not fail the apply: %v\noutput: %s", err, out)
	}
	if !strings.Contains(out, "warning: kept inventory not persisted: injected inventory persist failure") {
		t.Fatalf("apply output %q does not carry the degraded warning", out)
	}
	if state := f.readState(t); state.Current == nil || *state.Current != f.identities["config-v2.0.0"] {
		t.Fatalf("state after degraded persist = %#v, want config-v2.0.0 committed", state.Current)
	}
}

// TestConfigKeep_StatusDegradesWhenLastRunInventoryUnreadable proves a missing
// last-run inventory degrades the kept exceptions to a note, never a failure.
func TestConfigKeep_StatusDegradesWhenLastRunInventoryUnreadable(t *testing.T) {
	t.Parallel()

	f := newKeepFixture(t)
	if out, err := f.apply(t, configApplyRequest{Tag: "config-v1.0.0"}); err != nil {
		t.Fatalf("apply config-v1.0.0: %v\noutput: %s", err, out)
	}
	state := f.readState(t)
	inventoryPath := filepath.Join(f.paths.backupRoot, state.LastCompletedRunID, "inventory.json")
	if err := os.Remove(inventoryPath); err != nil {
		t.Fatalf("remove last-run inventory: %v", err)
	}

	text, err := f.status(t, false)
	if err != nil {
		t.Fatalf("status must not fail on a missing last-run inventory: %v\noutput: %s", err, text)
	}
	for _, want := range []string{"current: config-v1.0.0", "journal: clean", "warning: kept exceptions unavailable"} {
		if !strings.Contains(text, want) {
			t.Fatalf("status text %q does not contain %q", text, want)
		}
	}
}
