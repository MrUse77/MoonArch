package cmd

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
	marker, found, err := release.ReadSeleneMarker(path)
	if err != nil {
		t.Fatalf("read marker %q: %v", path, err)
	}
	if !found {
		t.Fatalf("no ownership marker at %q", path)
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

// apply writes the ownership marker for the component the edition declares.
func TestConfigApplyWritesOwnershipMarker(t *testing.T) {
	t.Parallel()

	operations, paths, _ := newConfigOperationsForUserOwned(t, []userOwnedFixture{seleneComponentFixture("config-v1.0.0")})
	applyFixture(t, operations, "config-v1.0.0")

	marker := readMarker(t, seleneMarkerPath(paths.home))
	want := release.SeleneMarker{Name: "selene", Owner: release.SeleneOwnerEdition, Version: "v0.1.0"}
	if marker != want {
		t.Fatalf("marker = %+v, want %+v", marker, want)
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
		Name:    "selene",
		Owner:   release.SeleneOwnerSelf,
		Version: "v0.1.0",
	}); err != nil {
		t.Fatalf("declare self ownership: %v", err)
	}

	applyFixture(t, operations, "config-v1.0.0")

	if got := readMarker(t, markerPath); got.Owner != release.SeleneOwnerSelf {
		t.Fatalf("apply took ownership back from the machine: owner = %q, want %q", got.Owner, release.SeleneOwnerSelf)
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

	settingsPath := filepath.Join(paths.home, ".config", "moonarch", "settings.toml")
	if err := os.MkdirAll(filepath.Dir(settingsPath), 0o755); err != nil {
		t.Fatalf("create settings dir: %v", err)
	}
	if err := os.WriteFile(settingsPath, []byte("# machine policy\nselene_owner = \"self\"\n"), 0o644); err != nil {
		t.Fatalf("write settings: %v", err)
	}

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
