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
		{name: "non-ascii bytes in the key", content: valid + "own\u00e9r=self\n"},
		{name: "owner line without equals", content: valid + "owner\n"},
		{name: "unknown key", content: valid + "editor=vim\nowner=self\n"},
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

// A marker without owner is old, not corrupt: it was written by Selene's
// installer before owner existed, and a tree the shell installed belongs to
// the shell. settings.toml does not override it, and the next apply completes
// the marker with owner=self while keeping the seeded installed_at.
func TestConfigApplyOldMarkerBecomesSelf(t *testing.T) {
	t.Parallel()

	operations, paths, _ := newConfigOperationsForUserOwned(t, []userOwnedFixture{seleneComponentFixture("config-v1.0.0")})
	applyFixture(t, operations, "config-v1.0.0")
	markerPath := seleneMarkerPath(paths.home)
	old := "name=selene\nversion=v0.1.0\ninstalled_at=2025-01-02T03:04:05Z\n"
	if err := os.WriteFile(markerPath, []byte(old), 0o644); err != nil {
		t.Fatalf("write old marker: %v", err)
	}
	writeSeleneSetting(t, paths.home, release.SeleneOwnerEdition)

	applyFixture(t, operations, "config-v1.0.0")

	marker := readMarker(t, markerPath)
	if marker.Owner != release.SeleneOwnerSelf {
		t.Fatalf("old marker owner = %q, want self: the shell wrote this file, so the tree is the shell's", marker.Owner)
	}
	if marker.InstalledAt != "2025-01-02T03:04:05Z" {
		t.Fatalf("old marker installed_at = %q, want the seeded 2025-01-02T03:04:05Z preserved", marker.InstalledAt)
	}
	data := readRawMarker(t, markerPath)
	if strings.Count(data, "owner=") != 1 || !strings.HasSuffix(data, "owner=self\n") {
		t.Fatalf("old marker was not completed with a single owner=self line: %q", data)
	}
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

// The marker is machine bookkeeping, not managed content: a second apply must
// not read it as drift, and it must keep an ownership the machine already
// declared for itself.
func TestConfigApplyMarkerIsNotDriftAndKeepsSelfOwnership(t *testing.T) {
	t.Parallel()

	operations, paths, _ := newConfigOperationsForUserOwned(t, []userOwnedFixture{seleneComponentFixture("config-v1.0.0")})
	applyFixture(t, operations, "config-v1.0.0")
	markerPath := seleneMarkerPath(paths.home)
	if err := release.WriteSeleneMarker(markerPath, release.SeleneMarker{
		Name:        "selene",
		Owner:       release.SeleneOwnerSelf,
		Version:     "v0.1.0",
		InstalledAt: "2025-01-02T03:04:05Z",
	}); err != nil {
		t.Fatalf("declare self ownership: %v", err)
	}

	applyFixture(t, operations, "config-v1.0.0")

	got := readMarker(t, markerPath)
	if got.Owner != release.SeleneOwnerSelf {
		t.Fatalf("apply took ownership back from the machine: owner = %q, want %q", got.Owner, release.SeleneOwnerSelf)
	}
	if got.InstalledAt != "2025-01-02T03:04:05Z" {
		t.Fatalf("installed_at = %q, want the seeded 2025-01-02T03:04:05Z preserved across applies", got.InstalledAt)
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
