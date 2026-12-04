package cmd

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MrUse77/dots-cli/pkg/release"
)

// The shell component declaration the release workflow publishes. The tag is
// what the marker records: the version this edition seeded on this machine.
func seleneComponentFixture(tag string) userOwnedFixture {
	return userOwnedFixture{
		tag:      tag,
		zsh:      "release-" + tag,
		settings: "",
		shell:    "{}\n",
		qml:      "qml-" + tag,
		theme:    "theme-" + tag,
		components: []release.ComponentDecl{{
			Name:   "selene",
			Remote: "https://example.invalid/Selene-Shell.git",
			Tag:    "v0.1.0",
			Commit: "20d3fd13f1f0f769c4f6f36a089f3edc8521871b",
			Path:   release.SeleneTreeArtifactPath,
		}},
	}
}

func seleneMarkerPath(home string) string {
	return filepath.Join(home, ".config", "quickshell", "selene", release.SeleneMarkerName)
}

func readMarker(t *testing.T, path string) release.SeleneMarker {
	t.Helper()
	marker, state, err := release.ReadSeleneMarker(path)
	if err != nil {
		t.Fatalf("read marker %q: %v", path, err)
	}
	if state != release.SeleneMarkerValid {
		t.Fatalf("no valid ownership marker at %q: state=%v", path, state)
	}
	return marker
}

func applyFixture(t *testing.T, operations configOperations, tag string) string {
	t.Helper()
	var out bytes.Buffer
	if err := operations.Apply(context.Background(), &out, configApplyRequest{Tag: tag}); err != nil {
		t.Fatalf("apply %s: %v\noutput: %s", tag, err, out.String())
	}
	return out.String()
}

func writeSeleneSetting(t *testing.T, home, owner string) {
	t.Helper()
	settingsPath := filepath.Join(home, ".config", "moonarch", "settings.toml")
	if err := os.MkdirAll(filepath.Dir(settingsPath), 0o755); err != nil {
		t.Fatalf("create settings dir: %v", err)
	}
	if err := os.WriteFile(settingsPath, []byte("# machine policy\nselene_owner = \""+owner+"\"\n"), 0o644); err != nil {
		t.Fatalf("write settings: %v", err)
	}
}

func readRawMarker(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read marker %q: %v", path, err)
	}
	return string(data)
}

// mustReadFile reads a file whose absence or change the caller wants to
// observe across a refused operation.
func mustReadFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %q: %v", path, err)
	}
	return string(data)
}

// assertUntouchedTree verifies that a refused apply or rollback changed
// nothing: not the tree's bytes, not the state, not the journal. The
// refusal is about a tree the edition would otherwise overwrite, so the
// proof is that no write of any kind happened.
func assertUntouchedTree(t *testing.T, before map[string]string) {
	t.Helper()
	for path, want := range before {
		if got := mustReadFile(t, path); got != want {
			t.Fatalf("%q changed during the refused operation:\nbefore: %q\nafter:  %q", path, want, got)
		}
	}
}

// Corruption authorizes nobody: a marker that exists but cannot be
// interpreted forces edition, no matter what settings.toml asks for, and the
// next apply rewrites it whole. One row per corruption form the contract
// lists.
func TestConfigApplyCorruptMarkerForcesEdition(t *testing.T) {
	t.Parallel()
	valid := "name=selene\nversion=v0.1.0\ninstalled_at=2025-01-02T03:04:05Z\n"
	cases := []struct {
		name    string
		content string
		dir     bool
	}{
		{name: "duplicated owner self self", content: valid + "owner=self\nowner=self\n"},
		{name: "duplicated owner self edition", content: valid + "owner=self\nowner=edition\n"},
		{name: "owner value empty", content: valid + "owner=\n"},
		{name: "space before the equals", content: valid + "owner =self\n"},
		{name: "uppercase key", content: valid + "Owner=self\n"},
		{name: "uppercase value", content: valid + "owner=Self\n"},
		{name: "x-prefixed key", content: valid + "xowner=self\n"},
		{name: "x-prefixed value", content: valid + "owner=xself\n"},
		{name: "tab before the equals", content: valid + "owner\t=self\n"},
		{name: "tab after the value", content: valid + "owner=self\t\n"},
		{name: "equals in the value", content: valid + "owner=self=x\n"},
		{name: "non-ascii bytes in the value", content: valid + "owner=s\u00e9lf\n"},
		{name: "uppercase OWNER key", content: valid + "OWNER=self\n"},
		{name: "owner-prefixed key", content: valid + "ownerfoo=self\n"},
		{name: "owner line without equals", content: valid + "owner\n"},
		{name: "name is not selene", content: "name=quickshell\nversion=v0.1.0\ninstalled_at=2025-01-02T03:04:05Z\nowner=self\n"},
		{name: "name is absent", content: "version=v0.1.0\ninstalled_at=2025-01-02T03:04:05Z\nowner=self\n"},
		{name: "duplicated name", content: "name=selene\nname=selene\nversion=v0.1.0\ninstalled_at=2025-01-02T03:04:05Z\nowner=self\n"},
		{name: "not a regular file", dir: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			operations, paths, _ := newConfigOperationsForUserOwned(t, []userOwnedFixture{seleneComponentFixture("config-v1.0.0")})
			applyFixture(t, operations, "config-v1.0.0")
			markerPath := seleneMarkerPath(paths.home)
			if tc.dir {
				if err := os.Remove(markerPath); err != nil {
					t.Fatalf("remove marker: %v", err)
				}
				if err := os.MkdirAll(markerPath, 0o755); err != nil {
					t.Fatalf("replace marker with a directory: %v", err)
				}
			} else if err := os.WriteFile(markerPath, []byte(tc.content), 0o644); err != nil {
				t.Fatalf("write corrupt marker: %v", err)
			}
			writeSeleneSetting(t, paths.home, release.SeleneOwnerSelf)

			output := applyFixture(t, operations, "config-v1.0.0")
			if !strings.Contains(output, "could not be interpreted") {
				t.Fatalf("apply did not report the corrupt marker:\n%s", output)
			}

			if tc.dir {
				// A directory cannot be repaired by a rewrite, and apply never
				// deletes what it does not own: it warns and the path stays
				// until a human clears it.
				info, err := os.Stat(markerPath)
				if err != nil || !info.IsDir() {
					t.Fatalf("the marker directory was disturbed: info=%v err=%v", info, err)
				}
				return
			}
			marker := readMarker(t, markerPath)
			if marker.Owner != release.SeleneOwnerEdition {
				t.Fatalf("corruption produced owner=%q, want edition\noutput: %s", marker.Owner, output)
			}
			data := readRawMarker(t, markerPath)
			if !strings.HasSuffix(data, "owner=edition\n") || strings.Contains(data, "\r") {
				t.Fatalf("corrupt marker was not rewritten whole with LF: %q", data)
			}
		})
	}
}

// A marker without owner is old, and old resolves to self: it was written by
// Selene's installer before owner existed, so the tree is the shell's. Apply
// refuses it exactly like a valid owner=self marker, before anything is
// mutated, and settings.toml cannot override the refusal.
func TestConfigApplyRefusesOldMarkerTree(t *testing.T) {
	t.Parallel()

	operations, paths, _ := newConfigOperationsForUserOwned(t, []userOwnedFixture{seleneComponentFixture("config-v1.0.0")})
	applyFixture(t, operations, "config-v1.0.0")
	tree := filepath.Join(paths.home, ".config", "quickshell", "selene")
	markerPath := seleneMarkerPath(paths.home)
	old := "name=selene\nversion=v0.1.0\ninstalled_at=2025-01-02T03:04:05Z\n"
	if err := os.WriteFile(markerPath, []byte(old), 0o644); err != nil {
		t.Fatalf("write old marker: %v", err)
	}
	writeSeleneSetting(t, paths.home, release.SeleneOwnerEdition)

	before := map[string]string{
		markerPath:          old,
		tree + "/shell.qml": mustReadFile(t, tree+"/shell.qml"),
		paths.state:         mustReadFile(t, paths.state),
		paths.journal:       mustReadFile(t, paths.journal),
	}

	var out bytes.Buffer
	err := operations.Apply(context.Background(), &out, configApplyRequest{Tag: "config-v1.0.0"})
	if err == nil {
		t.Fatalf("apply over an old marker must refuse: the tree resolves to self\noutput: %s", out.String())
	}
	for _, want := range []string{tree, "install.sh --force", "remove the marker file"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("refusal error %q does not mention %q", err.Error(), want)
		}
	}
	assertUntouchedTree(t, before)
}

// A marker apply cannot interpret is reported once and never fails the
// apply: the tree is already committed, and the marker is bookkeeping.
func TestConfigApplyWarnsOnceAndSucceedsOnCorruptMarker(t *testing.T) {
	t.Parallel()

	operations, paths, _ := newConfigOperationsForUserOwned(t, []userOwnedFixture{seleneComponentFixture("config-v1.0.0")})
	applyFixture(t, operations, "config-v1.0.0")
	markerPath := seleneMarkerPath(paths.home)
	if err := os.WriteFile(markerPath, []byte("name=selene\nversion=v0.1.0\ninstalled_at=2025-01-02T03:04:05Z\nowner=self\nowner=edition\n"), 0o644); err != nil {
		t.Fatalf("write corrupt marker: %v", err)
	}
	writeSeleneSetting(t, paths.home, release.SeleneOwnerSelf)

	output := applyFixture(t, operations, "config-v1.0.0")

	if got := strings.Count(output, "could not be interpreted"); got != 1 {
		t.Fatalf("the corrupt marker warning appeared %d times, want exactly once:\n%s", got, output)
	}
	if got := readMarker(t, markerPath); got.Owner != release.SeleneOwnerEdition {
		t.Fatalf("owner = %q, want edition after the warning", got.Owner)
	}
}

// apply writes the ownership marker for the component the edition declares.
func TestConfigApplyWritesOwnershipMarker(t *testing.T) {
	t.Parallel()

	operations, paths, _ := newConfigOperationsForUserOwned(t, []userOwnedFixture{seleneComponentFixture("config-v1.0.0")})
	applyFixture(t, operations, "config-v1.0.0")

	marker := readMarker(t, seleneMarkerPath(paths.home))
	if marker.Name != "selene" || marker.Owner != release.SeleneOwnerEdition || marker.Version != "v0.1.0" {
		t.Fatalf("marker = %+v, want name=selene owner=edition version=v0.1.0", marker)
	}
	// installed_at is stamped when the marker is created, in the ISO-8601 UTC
	// second-precision form the contract fixes.
	ts, err := time.Parse(time.RFC3339, marker.InstalledAt)
	if err != nil {
		t.Fatalf("installed_at = %q is not RFC3339: %v", marker.InstalledAt, err)
	}
	if ts.Location() != time.UTC || ts.Nanosecond() != 0 {
		t.Fatalf("installed_at = %q is not UTC second precision", marker.InstalledAt)
	}
	data := readRawMarker(t, seleneMarkerPath(paths.home))
	if strings.Count(data, "owner=") != 1 || strings.Contains(data, "\r") {
		t.Fatalf("marker is not the single-owner LF-only contract shape: %q", data)
	}
}

// apply and rollback refuse to write over a tree whose ownership marker says
// Selene owns it: the edition is an immutable set, and applying it over a
// tree Selene updates on its own would mix epochs — and then the state would
// declare an edition the machine does not have. The refusal happens before
// anything is mutated: no transaction, no journal op, no state write, not a
// marker byte, and there is no override flag in 1.0.
func TestConfigApplyRefusesSelfOwnedTree(t *testing.T) {
	t.Parallel()

	operations, paths, _ := newConfigOperationsForUserOwned(t, []userOwnedFixture{seleneComponentFixture("config-v1.0.0")})
	applyFixture(t, operations, "config-v1.0.0")
	tree := filepath.Join(paths.home, ".config", "quickshell", "selene")
	markerPath := seleneMarkerPath(paths.home)
	// Selene's install.sh --force handed the tree to the shell: the marker
	// now declares owner=self, and only the marker changes.
	selfMarker := "name=selene\nversion=v0.1.0\ninstalled_at=2025-01-02T03:04:05Z\nowner=self\n"
	if err := os.WriteFile(markerPath, []byte(selfMarker), 0o644); err != nil {
		t.Fatalf("declare self ownership: %v", err)
	}

	before := map[string]string{
		markerPath:          selfMarker,
		tree + "/shell.qml": mustReadFile(t, tree+"/shell.qml"),
		paths.state:         mustReadFile(t, paths.state),
		paths.journal:       mustReadFile(t, paths.journal),
	}

	var out bytes.Buffer
	err := operations.Apply(context.Background(), &out, configApplyRequest{Tag: "config-v1.0.0"})
	if err == nil {
		t.Fatalf("apply over a self-owned tree must refuse\noutput: %s", out.String())
	}
	for _, want := range []string{tree, "install.sh --force", "remove the marker file"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("refusal error %q does not mention %q", err.Error(), want)
		}
	}
	assertUntouchedTree(t, before)
}

// A marker that cannot be read is not an unowned tree: the ownership cannot
// be determined, and proceeding could overwrite a tree Selene owns. Apply
// must refuse, before anything is mutated, with the recoveries the unreadable
// case has: fix the permissions that make the marker unreadable, or remove
// the marker file.
func TestConfigApplyRefusesUnreadableMarkerTree(t *testing.T) {
	t.Parallel()

	operations, paths, _ := newConfigOperationsForUserOwned(t, []userOwnedFixture{seleneComponentFixture("config-v1.0.0")})
	tree := filepath.Join(paths.home, ".config", "quickshell", "selene")
	markerPath := seleneMarkerPath(paths.home)
	// A self-symlink loop where the tree belongs makes every stat of the
	// marker's path fail with ELOOP: the error is not not-exist, so it is not
	// absence, and it fails whatever the euid is — a form of unreadable that
	// also fails as root, unlike a chmod 000 file.
	if err := os.MkdirAll(filepath.Dir(tree), 0o755); err != nil {
		t.Fatalf("create quickshell dir: %v", err)
	}
	if err := os.Symlink(tree, tree); err != nil {
		t.Fatalf("stage a symlink loop at the tree path: %v", err)
	}

	var out bytes.Buffer
	err := operations.Apply(context.Background(), &out, configApplyRequest{Tag: "config-v1.0.0"})
	if err == nil {
		t.Fatalf("apply over an unreadable marker must refuse: the ownership cannot be determined\noutput: %s", out.String())
	}
	for _, want := range []string{markerPath, "ownership cannot be determined", "fix the permissions", "remove the marker file"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("refusal error %q does not mention %q", err.Error(), want)
		}
	}
	// The refusal happened before anything was mutated: no tree, no state, no
	// journal — the loop symlink is exactly where it was staged.
	info, err := os.Lstat(tree)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("the tree path was disturbed: info=%v err=%v", info, err)
	}
	for _, absent := range []string{paths.state, paths.journal} {
		if _, err := os.Stat(absent); !os.IsNotExist(err) {
			t.Fatalf("the refused apply wrote %q: err=%v", absent, err)
		}
	}
}

// Rollback refuses the same way: restoring an earlier edition over a
// self-owned tree is the same take-back, and it must not mutate anything.
func TestConfigRollbackRefusesSelfOwnedTree(t *testing.T) {
	t.Parallel()

	operations, paths, _ := newConfigOperationsForUserOwned(t, []userOwnedFixture{
		seleneEditionFixture("config-v1.0.0", "v0.1.0"),
		seleneEditionFixture("config-v2.0.0", "v0.2.0"),
	})
	applyFixture(t, operations, "config-v1.0.0")
	applyFixture(t, operations, "config-v2.0.0")
	tree := filepath.Join(paths.home, ".config", "quickshell", "selene")
	markerPath := seleneMarkerPath(paths.home)
	selfMarker := "name=selene\nversion=v0.2.0\ninstalled_at=2025-01-02T03:04:05Z\nowner=self\n"
	if err := os.WriteFile(markerPath, []byte(selfMarker), 0o644); err != nil {
		t.Fatalf("declare self ownership: %v", err)
	}

	before := map[string]string{
		markerPath:          selfMarker,
		tree + "/shell.qml": mustReadFile(t, tree+"/shell.qml"),
		paths.state:         mustReadFile(t, paths.state),
		paths.journal:       mustReadFile(t, paths.journal),
	}

	var out bytes.Buffer
	err := operations.Rollback(context.Background(), &out, configRollbackRequest{Offline: true})
	if err == nil {
		t.Fatalf("rollback over a self-owned tree must refuse\noutput: %s", out.String())
	}
	for _, want := range []string{tree, "install.sh --force", "remove the marker file"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("refusal error %q does not mention %q", err.Error(), want)
		}
	}
	assertUntouchedTree(t, before)
}

// Absent, corrupt and edition markers proceed exactly as today: the refusal
// is only for trees whose marker resolves to self.
func TestConfigApplyProceedsOverEditionAndAbsentMarkers(t *testing.T) {
	t.Parallel()

	operations, paths, _ := newConfigOperationsForUserOwned(t, []userOwnedFixture{seleneComponentFixture("config-v1.0.0")})
	markerPath := seleneMarkerPath(paths.home)

	// Absent marker on a fresh tree: the machine setting decides, and apply
	// proceeds.
	applyFixture(t, operations, "config-v1.0.0")
	if got := readMarker(t, markerPath); got.Owner != release.SeleneOwnerEdition {
		t.Fatalf("first apply wrote owner = %q, want the edition default", got.Owner)
	}

	// Edition marker already on disk: apply proceeds and the tree keeps its
	// declared edition ownership, seeded stamp included.
	seeded := readMarker(t, markerPath)
	applyFixture(t, operations, "config-v1.0.0")
	marker := readMarker(t, markerPath)
	if marker.Owner != release.SeleneOwnerEdition || marker.InstalledAt != seeded.InstalledAt {
		t.Fatalf("second apply disturbed the edition marker: %+v, want %+v", marker, seeded)
	}

	// Absent again: apply proceeds and writes the edition default.
	if err := os.Remove(markerPath); err != nil {
		t.Fatalf("remove marker: %v", err)
	}
	applyFixture(t, operations, "config-v1.0.0")
	if got := readMarker(t, markerPath); got.Owner != release.SeleneOwnerEdition {
		t.Fatalf("apply over an absent marker wrote owner = %q, want edition", got.Owner)
	}
}

// An unknown key is not corruption: Selene's validator ignores it, so we
// ignore it too, and either side may extend the format without breaking the
// other. The next apply still rewrites the marker whole, dropping the key it
// does not know.
func TestConfigApplyIgnoresUnknownMarkerKeys(t *testing.T) {
	t.Parallel()

	operations, paths, _ := newConfigOperationsForUserOwned(t, []userOwnedFixture{seleneComponentFixture("config-v1.0.0")})
	applyFixture(t, operations, "config-v1.0.0")
	markerPath := seleneMarkerPath(paths.home)
	extended := "name=selene\nversion=v0.1.0\ninstalled_at=2025-01-02T03:04:05Z\nowner=edition\nupdated_at=2026-01-01T00:00:00Z\n"
	if err := os.WriteFile(markerPath, []byte(extended), 0o644); err != nil {
		t.Fatalf("write extended marker: %v", err)
	}

	applyFixture(t, operations, "config-v1.0.0")

	marker := readMarker(t, markerPath)
	if marker.Owner != release.SeleneOwnerEdition {
		t.Fatalf("owner = %q, want the marker's own edition preserved", marker.Owner)
	}
	data := readRawMarker(t, markerPath)
	if strings.Contains(data, "updated_at") || strings.Contains(data, "editor=") {
		t.Fatalf("the rewritten marker still carries an unknown key: %q", data)
	}
	if strings.Count(data, "owner=") != 1 || !strings.HasSuffix(data, "owner=edition\n") {
		t.Fatalf("the rewritten marker is not the four-line contract shape: %q", data)
	}
}

// A missing marker is the edition default, and the machine setting decides
// what apply writes on the next run.
func TestConfigApplyMarkerFollowsMachineSettingWhenAbsent(t *testing.T) {
	t.Parallel()

	operations, paths, _ := newConfigOperationsForUserOwned(t, []userOwnedFixture{seleneComponentFixture("config-v1.0.0")})
	applyFixture(t, operations, "config-v1.0.0")
	markerPath := seleneMarkerPath(paths.home)
	if err := os.Remove(markerPath); err != nil {
		t.Fatalf("remove marker: %v", err)
	}

	writeSeleneSetting(t, paths.home, release.SeleneOwnerSelf)

	applyFixture(t, operations, "config-v1.0.0")

	marker := readMarker(t, markerPath)
	if marker.Owner != release.SeleneOwnerSelf {
		t.Fatalf("owner = %q, want %q from the machine setting", marker.Owner, release.SeleneOwnerSelf)
	}
	if marker.Version != "v0.1.0" {
		t.Fatalf("version = %q, want the declared tag v0.1.0", marker.Version)
	}
}

// A marker this machine cannot write is a warning, never a failed apply: the
// tree is already committed, and reporting failure would tell automation that
// content it can see installed was not installed.
func TestConfigApplyWarnsWhenMarkerCannotBeWritten(t *testing.T) {
	t.Parallel()

	operations, paths, _ := newConfigOperationsForUserOwned(t, []userOwnedFixture{seleneComponentFixture("config-v1.0.0")})
	applyFixture(t, operations, "config-v1.0.0")

	// A directory where the marker belongs makes the write impossible while
	// staying invisible to the tree digest, which is what this test isolates.
	markerPath := seleneMarkerPath(paths.home)
	if err := os.Remove(markerPath); err != nil {
		t.Fatalf("remove marker: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(markerPath, "child"), 0o755); err != nil {
		t.Fatalf("occupy the marker path: %v", err)
	}

	output := applyFixture(t, operations, "config-v1.0.0")
	if !strings.Contains(output, "warning: ownership marker not written") {
		t.Fatalf("apply did not warn about the marker:\n%s", output)
	}
	info, err := os.Stat(markerPath)
	if err != nil || !info.IsDir() {
		t.Fatalf("the marker path was replaced instead of reported: info=%v err=%v", info, err)
	}
}

// The review asked whether rewriting a corrupt (symlinked) marker follows
// the link: it must not. WriteSeleneMarker stages a temp file and renames it
// over the path, replacing the link entry, so the marker becomes a regular
// file in the tree and the file the link pointed at outside the tree keeps
// its bytes to the bit.
func TestConfigApplyRewritesSymlinkedMarkerWithoutFollowingIt(t *testing.T) {
	t.Parallel()

	operations, paths, _ := newConfigOperationsForUserOwned(t, []userOwnedFixture{seleneComponentFixture("config-v1.0.0")})
	applyFixture(t, operations, "config-v1.0.0")
	markerPath := seleneMarkerPath(paths.home)

	// A symlink at the marker path pointing at a file outside the tree: the
	// link is corruption (it is not a regular file), and a rewrite that
	// followed it would clobber the target's bytes.
	target := filepath.Join(t.TempDir(), "outside-selene", release.SeleneMarkerName)
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatalf("create link target dir: %v", err)
	}
	targetBefore := "owner=self bytes that must survive\n"
	if err := os.WriteFile(target, []byte(targetBefore), 0o644); err != nil {
		t.Fatalf("write link target: %v", err)
	}
	if err := os.Remove(markerPath); err != nil {
		t.Fatalf("remove marker: %v", err)
	}
	if err := os.Symlink(target, markerPath); err != nil {
		t.Fatalf("symlink the marker: %v", err)
	}

	output := applyFixture(t, operations, "config-v1.0.0")
	if !strings.Contains(output, "could not be interpreted") {
		t.Fatalf("apply did not report the symlinked marker:\n%s", output)
	}

	info, err := os.Lstat(markerPath)
	if err != nil {
		t.Fatalf("lstat rewritten marker: %v", err)
	}
	if !info.Mode().IsRegular() {
		t.Fatalf("the marker is still a symlink after the rewrite: mode=%v", info.Mode())
	}
	marker := readMarker(t, markerPath)
	if marker.Owner != release.SeleneOwnerEdition {
		t.Fatalf("rewritten marker owner = %q, want edition: corruption authorizes nobody", marker.Owner)
	}
	data, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("read link target after the rewrite: %v", err)
	}
	if string(data) != targetBefore {
		t.Fatalf("the link target changed during the rewrite:\nbefore: %q\nafter:  %q", targetBefore, string(data))
	}
}

// seleneEditionFixture builds one edition whose declared shell component
// carries its own tag, the version the marker records for this machine.
func seleneEditionFixture(editionTag, shellTag string) userOwnedFixture {
	fixture := seleneComponentFixture(editionTag)
	fixture.components[0].Tag = shellTag
	return fixture
}

// Rolling back restores the previous edition, and the marker has to follow:
// it must record the version of the edition that is now installed, not the
// one that was replaced, while keeping the ownership the machine already had.
func TestConfigRollbackRefreshesMarkerVersion(t *testing.T) {
	t.Parallel()

	operations, paths, _ := newConfigOperationsForUserOwned(t, []userOwnedFixture{
		seleneEditionFixture("config-v1.0.0", "v0.1.0"),
		seleneEditionFixture("config-v2.0.0", "v0.2.0"),
	})
	applyFixture(t, operations, "config-v1.0.0")
	applyFixture(t, operations, "config-v2.0.0")

	var out bytes.Buffer
	if err := operations.Rollback(context.Background(), &out, configRollbackRequest{Offline: true}); err != nil {
		t.Fatalf("rollback: %v\noutput: %s", err, out.String())
	}

	marker := readMarker(t, seleneMarkerPath(paths.home))
	if marker.Version != "v0.1.0" {
		t.Fatalf("marker version = %q, want the rolled-back edition's tag v0.1.0\noutput: %s", marker.Version, out.String())
	}
	if marker.Owner != release.SeleneOwnerEdition {
		t.Fatalf("marker owner = %q, want %q preserved", marker.Owner, release.SeleneOwnerEdition)
	}
}
