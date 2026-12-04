package cmd

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MrUse77/dots-cli/pkg/installer/plan"
	"github.com/MrUse77/dots-cli/pkg/installer/transaction"
	"github.com/MrUse77/dots-cli/pkg/release"
	"github.com/klauspost/compress/zstd"
)

// User-owned artifact paths, per odd/tasks/machine-facts-1.0.md decision 1 and
// the Selene maintainers' confirmation that shell.json is the only user-owned
// file of the shell.
const (
	userOwnedSettingsArtifactPath = "home/.config/moonarch/settings.toml"
	userOwnedShellArtifactPath    = "home/.config/quickshell/selene/shell.json"
)

type userOwnedFixture struct {
	tag      string
	zsh      string
	settings string
	shell    string
	qml      string
	theme    string
}

func buildUserOwnedArchive(t *testing.T, fixture userOwnedFixture) ([]byte, string) {
	t.Helper()
	entries := []struct {
		path string
		data []byte
	}{
		{path: "home/.zshrc", data: []byte(fixture.zsh)},
		{path: userOwnedSettingsArtifactPath, data: []byte(fixture.settings)},
		{path: userOwnedShellArtifactPath, data: []byte(fixture.shell)},
		{path: "home/.config/quickshell/selene/shell.qml", data: []byte(fixture.qml)},
		{path: "home/.local/share/moonarch/themes/tokyo-night/theme.conf", data: []byte(fixture.theme)},
	}
	manifest := release.Manifest{SchemaVersion: release.SupportedManifestSchema, Catalog: make([]release.CatalogEntry, 0, len(entries))}
	for _, entry := range entries {
		digest := sha256.Sum256(entry.data)
		manifest.Catalog = append(manifest.Catalog, release.CatalogEntry{
			Path:   entry.path,
			Digest: fmt.Sprintf("%x", digest[:]),
			Mode:   0o644,
			Kind:   "file",
		})
	}
	manifestData, err := json.Marshal(manifest)
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}

	var archive bytes.Buffer
	zstdWriter, err := zstd.NewWriter(&archive)
	if err != nil {
		t.Fatalf("create zstd writer: %v", err)
	}
	tarWriter := tar.NewWriter(zstdWriter)
	writeTarEntry := func(name string, data []byte) {
		t.Helper()
		if err := tarWriter.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(data)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatalf("write tar header %s: %v", name, err)
		}
		if _, err := tarWriter.Write(data); err != nil {
			t.Fatalf("write tar entry %s: %v", name, err)
		}
	}
	writeTarEntry(release.ManifestFilename, manifestData)
	for _, entry := range entries {
		writeTarEntry(entry.path, entry.data)
	}
	if err := tarWriter.Close(); err != nil {
		t.Fatalf("close tar writer: %v", err)
	}
	if err := zstdWriter.Close(); err != nil {
		t.Fatalf("close zstd writer: %v", err)
	}
	digest := sha256.Sum256(archive.Bytes())
	return archive.Bytes(), fmt.Sprintf("%x", digest[:])
}

func newConfigOperationsForUserOwned(t *testing.T, fixtures []userOwnedFixture) (configOperations, configPaths, map[string]release.Identity) {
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
	cache := release.NewArtifactCache(dataRoot)
	operations := newConfigRuntime(configRuntimeDependencies{
		paths:           paths,
		lock:            &release.Lock{},
		journal:         release.NewJournal(paths.journal),
		resolver:        release.NewArtifactResolver(client, release.OSFileOps{}, dataRoot),
		admitter:        release.NewArtifactAdmitter(dataRoot),
		cache:           cache,
		dependencyProbe: release.NewOSDependencyProbe(),
		cliVersion:      "v1.0.0",
	})
	return operations, paths, identities
}

func writeUserOwnedArtifactTree(t *testing.T, settings, shell, zsh string) (artifactRoot, home string, manifest release.Manifest) {
	t.Helper()
	artifactRoot = t.TempDir()
	home = t.TempDir()
	entries := []struct {
		path string
		data []byte
	}{
		{path: "home/.zshrc", data: []byte(zsh)},
		{path: userOwnedSettingsArtifactPath, data: []byte(settings)},
		{path: userOwnedShellArtifactPath, data: []byte(shell)},
	}
	manifest = release.Manifest{SchemaVersion: release.SupportedManifestSchema}
	for _, entry := range entries {
		full := filepath.Join(artifactRoot, filepath.FromSlash(entry.path))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("create artifact parent for %s: %v", entry.path, err)
		}
		if err := os.WriteFile(full, entry.data, 0o644); err != nil {
			t.Fatalf("write artifact entry %s: %v", entry.path, err)
		}
		digest := sha256.Sum256(entry.data)
		manifest.Catalog = append(manifest.Catalog, release.CatalogEntry{
			Path:   entry.path,
			Digest: fmt.Sprintf("%x", digest[:]),
			Mode:   0o644,
			Kind:   "file",
		})
	}
	return artifactRoot, home, manifest
}

func treeManifestRels(t *testing.T, configPlan plan.InstallationPlan, destinationSuffix string) []string {
	t.Helper()
	for _, target := range configPlan.ManagedTargets() {
		if !strings.HasSuffix(filepath.ToSlash(target.Destination), destinationSuffix) {
			continue
		}
		rels := make([]string, 0, len(target.SourceBinding.TreeManifest))
		for _, entry := range target.SourceBinding.TreeManifest {
			rels = append(rels, entry.RelativePath)
		}
		return rels
	}
	t.Fatalf("no managed target ends with %q", destinationSuffix)
	return nil
}

func readUserOwnedFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

func extractDriftToken(t *testing.T, output string) string {
	t.Helper()
	marker := "with --authorize-drift "
	index := strings.LastIndex(output, marker)
	if index < 0 {
		t.Fatalf("drift output has no authorization token:\n%s", output)
	}
	token := strings.TrimSpace(output[index+len(marker):])
	fields := strings.Fields(token)
	if len(fields) != 1 {
		t.Fatalf("unexpected authorization token line:\n%s", output)
	}
	return fields[0]
}

// (a) The user-owned paths must not be managed content of the configuration
// plan: their tree manifests must not carry them.
func TestUserOwnedTreeManifestExcludesUserOwnedPaths(t *testing.T) {
	t.Parallel()

	artifactRoot, home, manifest := writeUserOwnedArtifactTree(t, "artifact-settings", "artifact-shell", "artifact-zsh")
	configPlan, _, err := buildConfigPlan(artifactRoot, home, manifest, nil, plan.DefaultStateReader())
	if err != nil {
		t.Fatalf("build config plan: %v", err)
	}

	settingsRels := treeManifestRels(t, configPlan, "/.config/moonarch")
	for _, rel := range settingsRels {
		if rel == "settings.toml" {
			t.Errorf("tree manifest of %q still manages user-owned settings.toml", filepath.Join(home, ".config", "moonarch"))
		}
	}
	if !strings.Contains(strings.Join(settingsRels, ","), "settings.toml") && len(settingsRels) != 0 {
		t.Logf("moonarch tree manifest rels: %v", settingsRels)
	}
	// La mitad quickshell de este test se fue con la conducta que afirmaba:
	// el árbol de la shell ya no es un target del plan en absoluto
	// (config_split_test.go), así que ya no hay tree manifest que podar.
}

// (b) A pre-existing user-owned settings.toml must survive config apply, even
// when the artifact bytes differ. Today the only exit from the drift prompt is
// --authorize-drift, which overwrites the file: the test exercises exactly
// that flow and asserts the user's bytes survive anyway.
func TestUserOwnedSettingsBytesSurviveApply(t *testing.T) {
	t.Parallel()

	userSettings := "gaps_in = 42\n# my real monitors\n"
	fixtures := []userOwnedFixture{
		{tag: "config-v1.0.0", zsh: "release-a", settings: "gaps_in = 10\n", shell: "{}\n", qml: "qml-a", theme: "theme-a"},
		{tag: "config-v2.0.0", zsh: "release-b", settings: "gaps_in = 20\n", shell: "{}\n", qml: "qml-b", theme: "theme-b"},
	}
	operations, paths, _ := newConfigOperationsForUserOwned(t, fixtures)

	var out bytes.Buffer
	if err := operations.Apply(context.Background(), &out, configApplyRequest{Tag: "config-v1.0.0"}); err != nil {
		t.Fatalf("apply v1: %v\noutput: %s", err, out.String())
	}
	settingsPath := filepath.Join(paths.home, ".config", "moonarch", "settings.toml")
	if err := os.WriteFile(settingsPath, []byte(userSettings), 0o644); err != nil {
		t.Fatalf("edit user-owned settings: %v", err)
	}

	out.Reset()
	err := operations.Apply(context.Background(), &out, configApplyRequest{Tag: "config-v2.0.0"})
	if err != nil {
		if !errors.Is(err, errDriftAuthorizationRequired) {
			t.Fatalf("apply v2: %v\noutput: %s", err, out.String())
		}
		token := extractDriftToken(t, out.String())
		out.Reset()
		if err := operations.Apply(context.Background(), &out, configApplyRequest{Tag: "config-v2.0.0", AuthorizeDrift: token}); err != nil {
			t.Fatalf("authorized apply v2: %v\noutput: %s", err, out.String())
		}
	}
	if got := readUserOwnedFile(t, settingsPath); got != userSettings {
		t.Fatalf("user-owned settings.toml was overwritten by config apply: got %q, want %q", got, userSettings)
	}
}

// (c) An edit of a user-owned settings.toml must not be reported as drift and
// must not require --authorize-drift.
func TestUserOwnedSettingsEditIsNotDrift(t *testing.T) {
	t.Parallel()

	userSettings := "kb_layout = \"us,latam\"\n"
	fixtures := []userOwnedFixture{
		{tag: "config-v1.0.0", zsh: "release-a", settings: "gaps_in = 10\n", shell: "{}\n", qml: "qml-a", theme: "theme-a"},
		{tag: "config-v2.0.0", zsh: "release-b", settings: "gaps_in = 20\n", shell: "{}\n", qml: "qml-b", theme: "theme-b"},
	}
	operations, paths, _ := newConfigOperationsForUserOwned(t, fixtures)

	var out bytes.Buffer
	if err := operations.Apply(context.Background(), &out, configApplyRequest{Tag: "config-v1.0.0"}); err != nil {
		t.Fatalf("apply v1: %v\noutput: %s", err, out.String())
	}
	settingsPath := filepath.Join(paths.home, ".config", "moonarch", "settings.toml")
	if err := os.WriteFile(settingsPath, []byte(userSettings), 0o644); err != nil {
		t.Fatalf("edit user-owned settings: %v", err)
	}

	out.Reset()
	if err := operations.Apply(context.Background(), &out, configApplyRequest{Tag: "config-v2.0.0"}); err != nil {
		t.Fatalf("apply v2 reported drift for a user-owned edit: %v\noutput: %s", err, out.String())
	}
	if strings.Contains(strings.ToLower(out.String()), "drift") {
		t.Fatalf("apply v2 output mentions drift for a user-owned edit:\n%s", out.String())
	}
	if got := readUserOwnedFile(t, settingsPath); got != userSettings {
		t.Fatalf("user-owned settings.toml changed: got %q, want %q", got, userSettings)
	}
}

// (d) On a fresh target the user-owned files are seeded from the artifact, and
// a user-owned file that is absent is seeded again by the next apply.
// Máquina nueva: los dos archivos user-owned NO se crean. Es el diseño, no
// un faltante: sin settings.toml todos los valores van a defaults del
// compositor, y shell.json ausente es válido (la shell arranca con defaults).
// El resto del árbol sí se instala, y un archivo gestionado del mismo árbol
// cambia de v1 a v2 (control no vacuo del reemplazo).
func TestUserOwnedFreshMachineDoesNotSeedUserOwnedFiles(t *testing.T) {
	t.Parallel()

	fixtures := []userOwnedFixture{
		{tag: "config-v1.0.0", zsh: "release-a", settings: "settings-v1\n", shell: "shell-v1\n", qml: "qml-a", theme: "theme-a"},
		{tag: "config-v2.0.0", zsh: "release-b", settings: "settings-v2\n", shell: "shell-v2\n", qml: "qml-b", theme: "theme-b"},
	}
	operations, paths, _ := newConfigOperationsForUserOwned(t, fixtures)

	settingsPath := filepath.Join(paths.home, ".config", "moonarch", "settings.toml")
	shellPath := filepath.Join(paths.home, ".config", "quickshell", "selene", "shell.json")

	var out bytes.Buffer
	if err := operations.Apply(context.Background(), &out, configApplyRequest{Tag: "config-v1.0.0"}); err != nil {
		t.Fatalf("apply v1: %v\noutput: %s", err, out.String())
	}
	for _, path := range []string{settingsPath, shellPath} {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("fresh machine seeded %s: %v", path, err)
		}
	}
	zsh, err := os.ReadFile(filepath.Join(paths.home, ".zshrc"))
	if err != nil || string(zsh) != "release-a" {
		t.Fatalf("fresh .zshrc = %q, err = %v, want installed tree", string(zsh), err)
	}

	out.Reset()
	if err := operations.Apply(context.Background(), &out, configApplyRequest{Tag: "config-v2.0.0"}); err != nil {
		t.Fatalf("apply v2: %v\noutput: %s", err, out.String())
	}
	for _, path := range []string{settingsPath, shellPath} {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("apply v2 seeded %s: %v", path, err)
		}
	}
	zsh, err = os.ReadFile(filepath.Join(paths.home, ".zshrc"))
	if err != nil || string(zsh) != "release-b" {
		t.Fatalf("updated .zshrc = %q, err = %v, want release-b", string(zsh), err)
	}
}

// El usuario crea y después borra uno de los archivos: nunca fue drift y no
// se vuelve a crear; sigue ausente con sus defaults.
func TestUserOwnedDeletedByUserStaysAbsentAndDriftFree(t *testing.T) {
	t.Parallel()

	fixtures := []userOwnedFixture{
		{tag: "config-v1.0.0", zsh: "release-a", settings: "settings-v1\n", shell: "shell-v1\n", qml: "qml-a", theme: "theme-a"},
		{tag: "config-v2.0.0", zsh: "release-b", settings: "settings-v2\n", shell: "shell-v2\n", qml: "qml-b", theme: "theme-b"},
	}
	operations, paths, _ := newConfigOperationsForUserOwned(t, fixtures)

	settingsPath := filepath.Join(paths.home, ".config", "moonarch", "settings.toml")
	var out bytes.Buffer
	if err := operations.Apply(context.Background(), &out, configApplyRequest{Tag: "config-v1.0.0"}); err != nil {
		t.Fatalf("apply v1: %v\noutput: %s", err, out.String())
	}
	if err := os.WriteFile(settingsPath, []byte("gaps_in = 42\n"), 0o644); err != nil {
		t.Fatalf("create user-owned settings: %v", err)
	}
	if err := os.Remove(settingsPath); err != nil {
		t.Fatalf("delete user-owned settings: %v", err)
	}

	out.Reset()
	if err := operations.Apply(context.Background(), &out, configApplyRequest{Tag: "config-v2.0.0"}); err != nil {
		t.Fatalf("apply v2 reported drift for a user-deleted file: %v\noutput: %s", err, out.String())
	}
	if strings.Contains(strings.ToLower(out.String()), "drift") {
		t.Fatalf("apply v2 output mentions drift for a user-deleted file:\n%s", out.String())
	}
	if _, err := os.Stat(settingsPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("deleted settings.toml was re-created: %v", err)
	}
}

// (e) Admission still passes when a user-owned path is present in the manifest
// catalog: discovery must not reject it, and the tree roots stay admitted.
func TestUserOwnedCatalogAdmission(t *testing.T) {
	t.Parallel()

	artifactRoot, home, manifest := writeUserOwnedArtifactTree(t, "artifact-settings", "artifact-shell", "artifact-zsh")
	if !manifestDeclaresRoot(manifest, "home/.config/moonarch") {
		t.Fatal("manifest catalog no longer admits home/.config/moonarch")
	}
	if !manifestDeclaresRoot(manifest, "home/.config/quickshell") {
		t.Fatal("manifest catalog no longer admits home/.config/quickshell")
	}
	if _, _, err := discoverConfigTargets(artifactRoot, home, manifest); err != nil {
		t.Fatalf("discovery rejected a catalog that declares user-owned paths: %v", err)
	}
	configPlan, _, err := buildConfigPlan(artifactRoot, home, manifest, nil, plan.DefaultStateReader())
	if err != nil {
		t.Fatalf("build config plan with user-owned catalog entries: %v", err)
	}
	if err := validateConfigPlan(configPlan); err != nil {
		t.Fatalf("validate config plan with user-owned catalog entries: %v", err)
	}
}

// (f) shell.json behaves identically to settings.toml: a pre-existing edited
// copy survives apply without drift and without --authorize-drift.
func TestUserOwnedShellJSONBehavesLikeSettings(t *testing.T) {
	t.Parallel()

	userShell := "{\n  \"workspacesPerMonitor\": 3\n}\n"
	fixtures := []userOwnedFixture{
		{tag: "config-v1.0.0", zsh: "release-a", settings: "settings-v1\n", shell: "shell-v1\n", qml: "qml-a", theme: "theme-a"},
		{tag: "config-v2.0.0", zsh: "release-b", settings: "settings-v2\n", shell: "shell-v2\n", qml: "qml-b", theme: "theme-b"},
	}
	operations, paths, _ := newConfigOperationsForUserOwned(t, fixtures)

	var out bytes.Buffer
	if err := operations.Apply(context.Background(), &out, configApplyRequest{Tag: "config-v1.0.0"}); err != nil {
		t.Fatalf("apply v1: %v\noutput: %s", err, out.String())
	}
	shellPath := filepath.Join(paths.home, ".config", "quickshell", "selene", "shell.json")
	// El árbol ya no es un target: una máquina existente lo trae de Selene,
	// así que el fixture lo siembra en vez de esperar que apply lo cree.
	if err := os.MkdirAll(filepath.Dir(shellPath), 0o755); err != nil {
		t.Fatalf("seed shell tree: %v", err)
	}
	if err := os.WriteFile(shellPath, []byte(userShell), 0o644); err != nil {
		t.Fatalf("edit user-owned shell.json: %v", err)
	}

	out.Reset()
	if err := operations.Apply(context.Background(), &out, configApplyRequest{Tag: "config-v2.0.0"}); err != nil {
		t.Fatalf("apply v2 reported drift for a user-owned shell.json edit: %v\noutput: %s", err, out.String())
	}
	if strings.Contains(strings.ToLower(out.String()), "drift") {
		t.Fatalf("apply v2 output mentions drift for a user-owned shell.json edit:\n%s", out.String())
	}
	if got := readUserOwnedFile(t, shellPath); got != userShell {
		t.Fatalf("user-owned shell.json was overwritten: got %q, want %q", got, userShell)
	}
}

// Rollback of the edition must never delete or overwrite a user-owned file the
// user edited after it was seeded.
func TestUserOwnedRollbackPreservesEdits(t *testing.T) {
	t.Parallel()

	userSettings := "gaps_in = 42\n"
	userShell := "{\n  \"workspacesPerMonitor\": 3\n}\n"
	fixtures := []userOwnedFixture{
		{tag: "config-v1.0.0", zsh: "release-a", settings: "settings-v1\n", shell: "shell-v1\n", qml: "qml-a", theme: "theme-a"},
		{tag: "config-v2.0.0", zsh: "release-b", settings: "settings-v2\n", shell: "shell-v2\n", qml: "qml-b", theme: "theme-b"},
	}
	operations, paths, _ := newConfigOperationsForUserOwned(t, fixtures)

	var out bytes.Buffer
	if err := operations.Apply(context.Background(), &out, configApplyRequest{Tag: "config-v1.0.0"}); err != nil {
		t.Fatalf("apply v1: %v\noutput: %s", err, out.String())
	}
	if err := operations.Apply(context.Background(), &out, configApplyRequest{Tag: "config-v2.0.0"}); err != nil {
		t.Fatalf("apply v2: %v\noutput: %s", err, out.String())
	}
	settingsPath := filepath.Join(paths.home, ".config", "moonarch", "settings.toml")
	shellPath := filepath.Join(paths.home, ".config", "quickshell", "selene", "shell.json")
	// El árbol ya no es un target: una máquina existente lo trae de Selene,
	// así que el fixture lo siembra en vez de esperar que apply lo cree.
	if err := os.MkdirAll(filepath.Dir(shellPath), 0o755); err != nil {
		t.Fatalf("seed shell tree: %v", err)
	}
	if err := os.WriteFile(settingsPath, []byte(userSettings), 0o644); err != nil {
		t.Fatalf("edit user-owned settings: %v", err)
	}
	if err := os.WriteFile(shellPath, []byte(userShell), 0o644); err != nil {
		t.Fatalf("edit user-owned shell.json: %v", err)
	}

	out.Reset()
	if err := operations.Rollback(context.Background(), &out, configRollbackRequest{Offline: true}); err != nil {
		t.Fatalf("offline rollback blocked by a user-owned edit: %v\noutput: %s", err, out.String())
	}
	if strings.Contains(strings.ToLower(out.String()), "drift") {
		t.Fatalf("rollback output mentions drift for a user-owned edit:\n%s", out.String())
	}
	if got := readUserOwnedFile(t, settingsPath); got != userSettings {
		t.Fatalf("rollback overwrote user-owned settings.toml: got %q, want %q", got, userSettings)
	}
	if got := readUserOwnedFile(t, shellPath); got != userShell {
		t.Fatalf("rollback overwrote user-owned shell.json: got %q, want %q", got, userShell)
	}
	zsh, err := os.ReadFile(filepath.Join(paths.home, ".zshrc"))
	if err != nil {
		t.Fatalf("read zshrc after rollback: %v", err)
	}
	if string(zsh) != "release-a" {
		t.Fatalf("managed .zshrc did not roll back: got %q, want %q", string(zsh), "release-a")
	}
}

// A user-owned tree that leaves the artifact must never be deleted through the
// removal path: the edition does not manage user-owned content out of
// existence.
func TestUserOwnedTreesNeverRemoved(t *testing.T) {
	t.Parallel()

	artifactRoot, home, manifest := writeUserOwnedArtifactTree(t, "artifact-settings", "artifact-shell", "artifact-zsh")
	// Drop the user-owned trees from the artifact so they fall out of the
	// desired set.
	for _, path := range []string{
		"home/.config/moonarch",
		"home/.config/quickshell",
		userOwnedSettingsArtifactPath,
		userOwnedShellArtifactPath,
	} {
		if err := os.RemoveAll(filepath.Join(artifactRoot, filepath.FromSlash(path))); err != nil {
			t.Fatalf("remove artifact entry %s: %v", path, err)
		}
	}
	filtered := manifest.Catalog[:0]
	for _, entry := range manifest.Catalog {
		if entry.Path == userOwnedSettingsArtifactPath || entry.Path == userOwnedShellArtifactPath {
			continue
		}
		filtered = append(filtered, entry)
	}
	manifest.Catalog = filtered

	baseline := configBaseline{
		filepath.Join(home, ".zshrc"):                                {Type: plan.StateFile, Mode: 0o644, Digest: "installed-zsh"},
		filepath.Join(home, ".config", "moonarch"):                   {Type: plan.StateDirectory, Mode: 0o755, Digest: "installed-moonarch"},
		filepath.Join(home, ".config", "quickshell"):                 {Type: plan.StateDirectory, Mode: 0o755, Digest: "installed-quickshell"},
		filepath.Join(home, ".retired"):                              {Type: plan.StateFile, Mode: 0o644, Digest: "installed-retired"},
		filepath.Join(home, ".local", "share", "moonarch", "themes"): {Type: plan.StateDirectory, Mode: 0o755, Digest: "installed-themes"},
	}
	if err := os.WriteFile(filepath.Join(home, ".retired"), []byte("old"), 0o644); err != nil {
		t.Fatalf("write retired file: %v", err)
	}

	configPlan, _, err := buildConfigPlan(artifactRoot, home, manifest, baseline, plan.DefaultStateReader())
	if err != nil {
		t.Fatalf("build config plan: %v", err)
	}
	for _, target := range configPlan.ManagedTargets() {
		if target.Kind != plan.Remove {
			continue
		}
		if target.Destination == filepath.Join(home, ".config", "moonarch") || target.Destination == filepath.Join(home, ".config", "quickshell") {
			t.Errorf("plan removes user-owned tree %q", target.Destination)
		}
	}
	found := false
	for _, target := range configPlan.ManagedTargets() {
		if target.Kind == plan.Remove && target.Destination == filepath.Join(home, ".retired") {
			found = true
		}
	}
	if !found {
		t.Fatal("plan lost the removal of the non user-owned retired target")
	}
}

// Inventories written before the user-owned exemption stored whole-tree
// digests for the managed trees (the artifact bytes of the user-owned file
// included). The baseline loader recomputes those destinations from the
// verified artifact of the recorded run, so upgrading the CLI never demands a
// drift re-authorization just because the digest basis changed.
func TestUserOwnedLegacyBaselineMigratesWithoutDrift(t *testing.T) {
	t.Parallel()

	artifactRoot, home, _ := writeUserOwnedArtifactTree(t, "artifact-settings", "artifact-shell", "artifact-zsh")
	dest := filepath.Join(home, ".config", "moonarch")

	// A pre-exemption inventory recorded the whole tree digest, with the
	// artifact bytes of the user-owned file included.
	legacy, err := plan.DefaultStateReader().Read(filepath.Join(artifactRoot, "home", ".config", "moonarch"))
	if err != nil {
		t.Fatalf("read legacy whole-tree digest: %v", err)
	}
	stale := configBaseline{dest: legacy}

	inventory := &transaction.Inventory{
		FormatVersion:     transaction.InventoryFormatVersion,
		Lifecycle:         transaction.InventoryCompleted,
		ReleaseProvenance: &transaction.ReleaseProvenance{Tag: "config-v1.0.0", Digest: "retained-digest"},
		Entries: []transaction.InventoryEntry{{
			Target:          plan.Target{Destination: dest, Kind: plan.CopyTree},
			State:           transaction.EntryMutated,
			InstalledDigest: legacy.Digest,
			InstalledMode:   legacy.Mode,
		}},
	}
	paths := configPaths{home: home, artifacts: filepath.Join(t.TempDir(), "artifacts")}
	retained := filepath.Join(paths.artifacts, "retained-digest")
	if err := os.CopyFS(retained, os.DirFS(artifactRoot)); err != nil {
		t.Fatalf("copy retained artifact: %v", err)
	}

	baseline := configBaseline{dest: stale[dest]}
	if unverifiable := patchUserOwnedTreeBaseline(baseline, inventory, paths); len(unverifiable) != 0 {
		t.Fatalf("patch with the artifact present reported unverifiable trees: %v", unverifiable)
	}

	// The patched expectation must equal the artifact tree minus the pruned
	// entry.
	retainedTree := filepath.Join(retained, "home", ".config", "moonarch")
	expected, err := plan.ReadPreStateExcluding(retainedTree, map[string]struct{}{"settings.toml": {}})
	if err != nil {
		t.Fatalf("read artifact pre-state: %v", err)
	}
	if got := baseline[dest]; got.Digest != expected.Digest {
		t.Fatalf("patched baseline digest = %q, want artifact-derived %q", got.Digest, expected.Digest)
	}
	if got := baseline[dest]; got.Digest == stale[dest].Digest {
		t.Fatal("patch did not change the whole-tree digest basis")
	}

	// A destination where the user edited the user-owned file must digest
	// exactly like the patched expectation: no drift, no --authorize-drift.
	writeTestFile(t, filepath.Join(dest, "settings.toml"), "user-edited bytes")
	reader := plan.PruneStateReader(plan.DefaultStateReader(), map[string]map[string]struct{}{
		dest: {"settings.toml": {}},
	})
	actual := resolveConfigPreState(dest, baseline, reader)
	if actual.Digest != expected.Digest {
		t.Fatalf("edited destination digest %q does not match patched expectation %q", actual.Digest, expected.Digest)
	}
}

// A legacy (pre-exemption) inventory whose retained artifact is gone must
// keep its recorded identity: patchUserOwnedTreeBaseline must not turn a
// missing artifact into a fabricated "expected: absent" pre-state. The legacy
// whole-tree digests stored here were recorded by the pre-exemption reader
// while the destination did not yet contain the user-owned entries — the
// machine population the migration promise covers: their whole-tree basis
// coincides with the pruned basis, so keeping the identity keeps the apply
// drift-free. The user-owned file present in the destination is the user's own
// creation, not artifact content.
func TestUserOwnedLegacyBaselineWithoutRetainedArtifactKeepsIdentity(t *testing.T) {
	t.Parallel()

	// Árbol intacto + artefacto retenido ausente: el digest full-tree sigue
	// coincidiendo con el registro legacy, así que el patch adopta el read
	// pruned y el apply no pide autorización. El registro se reescribe antes
	// de cualquier edición, como lo grabó de verdad una máquina pre-exención.
	operations, paths, identities, settingsPath := newCacheMissFixture(t, false, false)

	var out bytes.Buffer
	if err := operations.Apply(context.Background(), &out, configApplyRequest{Tag: "config-v2.0.0"}); err != nil {
		t.Fatalf("apply v2 without the retained artifact: %v\noutput: %s", err, out.String())
	}
	output := strings.ToLower(out.String())
	if strings.Contains(output, "drift") || strings.Contains(output, "creation-pre") || strings.Contains(output, "unverifiable") {
		t.Fatalf("apply v2 fabricated drift evidence for intact trees:\n%s", out.String())
	}
	if _, err := os.Stat(settingsPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("intact settings.toml exists but must not be seeded: %v", err)
	}
	state, err := release.ReadState(paths.state)
	if err != nil || state.Current == nil || *state.Current != identities["config-v2.0.0"] {
		t.Fatalf("state after apply v2 = %#v, err = %v", state, err)
	}
}

// rewriteInventoryAsPreExemption rewrites the recorded run's inventory file
// exactly as the pre-exemption code wrote it: every entry loses its Prune
// list, and each named destination's installed digest becomes a whole-tree
// digest read with the plain reader (plan.DefaultStateReader) — the basis the
// pre-exemption transaction recorded in InstalledDigest (verified against
// 20c72e9, where the transaction reader is the unwrapped DefaultStateReader).
func rewriteInventoryAsPreExemption(t *testing.T, paths configPaths, runID string, destinations ...string) {
	t.Helper()
	invPath := filepath.Join(paths.backupRoot, runID, "inventory.json")
	data, err := os.ReadFile(invPath)
	if err != nil {
		t.Fatalf("read inventory %s: %v", invPath, err)
	}
	var inventory transaction.Inventory
	if err := json.Unmarshal(data, &inventory); err != nil {
		t.Fatalf("parse inventory %s: %v", invPath, err)
	}
	legacyDigests := make(map[string]string, len(destinations))
	for _, destination := range destinations {
		// The pre-exemption transaction read the destination with the plain
		// reader: whole tree, user-owned entries included.
		legacy, err := plan.DefaultStateReader().Read(destination)
		if err != nil {
			t.Fatalf("legacy whole-tree digest for %q: %v", destination, err)
		}
		legacyDigests[destination] = legacy.Digest
	}
	for i := range inventory.Entries {
		inventory.Entries[i].Target.Prune = nil
		if digest, ok := legacyDigests[inventory.Entries[i].Target.Destination]; ok {
			inventory.Entries[i].InstalledDigest = digest
		}
	}
	data, err = json.Marshal(inventory)
	if err != nil {
		t.Fatalf("marshal legacy inventory: %v", err)
	}
	if err := os.WriteFile(invPath, data, 0o644); err != nil {
		t.Fatalf("write legacy inventory: %v", err)
	}
}

// Escenarios legacy con el artefacto retenido presente: el patch recomputa y
// no pide autorización (no sobre-exime), y un archivo gestionado del tree
// modificado de verdad sí exige drift [replacement]: la exención cubre solo
// las entradas user-owned, el arreglo no puede silenciar drift real.
func TestUserOwnedLegacyBaselineWithArtifact(t *testing.T) {
	t.Parallel()
	userSettings := "gaps_in = 42\n"
	fixtures := []userOwnedFixture{
		{tag: "config-v1.0.0", zsh: "release-a", settings: "settings-v1\n", shell: "shell-v1\n", qml: "qml-a", theme: "theme-a"},
		{tag: "config-v2.0.0", zsh: "release-b", settings: "settings-v2\n", shell: "shell-v2\n", qml: "qml-b", theme: "theme-b"},
	}
	setup := func(t *testing.T, tamperManaged bool) (configOperations, configPaths, map[string]release.Identity, string) {
		t.Helper()
		operations, paths, identities := newConfigOperationsForUserOwned(t, fixtures)
		var out bytes.Buffer
		if err := operations.Apply(context.Background(), &out, configApplyRequest{Tag: "config-v1.0.0"}); err != nil {
			t.Fatalf("apply v1: %v\noutput: %s", err, out.String())
		}
		state, err := release.ReadState(paths.state)
		if err != nil || state.LastCompletedRunID == "" {
			t.Fatalf("read state after apply v1: %v (state %#v)", err, state)
		}
		settingsPath := filepath.Join(paths.home, ".config", "moonarch", "settings.toml")
		if err := os.WriteFile(settingsPath, []byte(userSettings), 0o644); err != nil {
			t.Fatalf("edit user-owned settings: %v", err)
		}
		// El inventario queda grabado como pre-exención; el artefacto retenido
		// de la corrida sigue presente, así que la recomputación es posible.
		rewriteInventoryAsPreExemption(t, paths, state.LastCompletedRunID,
			filepath.Join(paths.home, ".config", "moonarch"))
		if tamperManaged {
			// Drift genuino: un archivo gestionado de otro árbol del fixture
			// cambia por fuera de la edición user-owned.
			path := filepath.Join(paths.home, ".local", "share", "moonarch", "themes", "tokyo-night", "theme.conf")
			if err := os.WriteFile(path, []byte("user-tampered-theme"), 0o644); err != nil {
				t.Fatalf("modify managed theme.conf: %v", err)
			}
		}
		return operations, paths, identities, settingsPath
	}

	t.Run("migrates without drift", func(t *testing.T) {
		t.Parallel()
		operations, paths, identities, settingsPath := setup(t, false)
		var out bytes.Buffer
		if err := operations.Apply(context.Background(), &out, configApplyRequest{Tag: "config-v2.0.0"}); err != nil {
			t.Fatalf("apply v2 with the retained artifact present: %v\noutput: %s", err, out.String())
		}
		if strings.Contains(strings.ToLower(out.String()), "drift") || strings.Contains(strings.ToLower(out.String()), "creation-pre") {
			t.Fatalf("apply v2 fabricated drift evidence with the artifact present:\n%s", out.String())
		}
		if got := readUserOwnedFile(t, settingsPath); got != userSettings {
			t.Fatalf("user-owned settings.toml changed: got %q, want %q", got, userSettings)
		}
		state, err := release.ReadState(paths.state)
		if err != nil || state.Current == nil || *state.Current != identities["config-v2.0.0"] {
			t.Fatalf("state after apply v2 = %#v, err = %v", state, err)
		}
	})

	t.Run("still catches managed drift", func(t *testing.T) {
		t.Parallel()
		operations, paths, identities, settingsPath := setup(t, true)
		var out bytes.Buffer
		err := operations.Apply(context.Background(), &out, configApplyRequest{Tag: "config-v2.0.0"})
		if !errors.Is(err, errDriftAuthorizationRequired) {
			t.Fatalf("apply v2 error = %v, want drift authorization required for the managed change\noutput: %s", err, out.String())
		}
		if !strings.Contains(out.String(), ".local/share/moonarch/themes") || !strings.Contains(out.String(), "[replacement]") {
			t.Fatalf("drift evidence does not report the managed replacement:\n%s", out.String())
		}
		if strings.Contains(out.String(), "[creation-pre]") {
			t.Fatalf("managed drift was misclassified as creation-pre:\n%s", out.String())
		}
		token := extractDriftToken(t, out.String())
		out.Reset()
		if err := operations.Apply(context.Background(), &out, configApplyRequest{Tag: "config-v2.0.0", AuthorizeDrift: token}); err != nil {
			t.Fatalf("authorized apply v2: %v\noutput: %s", err, out.String())
		}
		theme, err := os.ReadFile(filepath.Join(paths.home, ".local", "share", "moonarch", "themes", "tokyo-night", "theme.conf"))
		if err != nil {
			t.Fatalf("read theme.conf after authorized apply: %v", err)
		}
		if string(theme) != "theme-b" {
			t.Fatalf("managed theme.conf = %q, want updated artifact bytes %q", string(theme), "theme-b")
		}
		if got := readUserOwnedFile(t, settingsPath); got != userSettings {
			t.Fatalf("user-owned settings.toml changed: got %q, want %q", got, userSettings)
		}
		state, err := release.ReadState(paths.state)
		if err != nil || state.Current == nil || *state.Current != identities["config-v2.0.0"] {
			t.Fatalf("state after authorized apply v2 = %#v, err = %v", state, err)
		}
	})
}

// newCacheMissFixture prepara la máquina legacy con el cache de artefactos
// limpio: inventario reescrito como lo grabó el código pre-exención, artefacto
// retenido de la corrida registrada borrado, y un archivo gestionado de otro
// árbol del fixture manipulado si tamperManaged. Devuelve la ruta de
// settings.toml editada.
func newCacheMissFixture(t *testing.T, editSettings, tamperManaged bool) (configOperations, configPaths, map[string]release.Identity, string) {
	t.Helper()
	userSettings := "gaps_in = 42\n"
	fixtures := []userOwnedFixture{
		{tag: "config-v1.0.0", zsh: "release-a", settings: "settings-v1\n", shell: "shell-v1\n", qml: "qml-a", theme: "theme-a"},
		{tag: "config-v2.0.0", zsh: "release-b", settings: "settings-v2\n", shell: "shell-v2\n", qml: "qml-b", theme: "theme-b"},
	}
	operations, paths, identities := newConfigOperationsForUserOwned(t, fixtures)

	var out bytes.Buffer
	if err := operations.Apply(context.Background(), &out, configApplyRequest{Tag: "config-v1.0.0"}); err != nil {
		t.Fatalf("apply v1: %v\noutput: %s", err, out.String())
	}
	state, err := release.ReadState(paths.state)
	if err != nil || state.LastCompletedRunID == "" {
		t.Fatalf("read state after apply v1: %v (state %#v)", err, state)
	}
	settingsPath := filepath.Join(paths.home, ".config", "moonarch", "settings.toml")
	// El inventario se reescribe ANTES de las ediciones: el digest whole-tree
	// que graba es el de una máquina pre-exención con los bytes del artefacto,
	// así que las ediciones posteriores son deltas no atribuibles.
	rewriteInventoryAsPreExemption(t, paths, state.LastCompletedRunID,
		filepath.Join(paths.home, ".config", "moonarch"))
	if editSettings {
		if err := os.WriteFile(settingsPath, []byte(userSettings), 0o644); err != nil {
			t.Fatalf("edit user-owned settings: %v", err)
		}
	}
	if tamperManaged {
		themePath := filepath.Join(paths.home, ".local", "share", "moonarch", "themes", "tokyo-night", "theme.conf")
		if err := os.WriteFile(themePath, []byte("user-tampered-theme"), 0o644); err != nil {
			t.Fatalf("modify managed theme.conf: %v", err)
		}
	}
	if err := os.RemoveAll(filepath.Join(paths.artifacts, identities["config-v1.0.0"].Digest)); err != nil {
		t.Fatalf("remove retained artifact: %v", err)
	}
	return operations, paths, identities, settingsPath
}

// R3-001/R4-001: con el artefacto retenido ausente, la base del registro
// legacy incluye el archivo user-owned, así que una edición del usuario deja
// el delta sin atribuir. El caso es una autorización, no un bloqueo: el
// preflight emite la observación propia y --authorize-drift la resuelve de
// verdad; con autorización el apply conserva los bytes del usuario.
func TestUserOwnedLegacyBaselineWithoutArtifactAuthorizesUserEdit(t *testing.T) {
	t.Parallel()

	userSettings := "gaps_in = 42\n"
	operations, paths, identities, settingsPath := newCacheMissFixture(t, true, false)

	var out bytes.Buffer
	err := operations.Apply(context.Background(), &out, configApplyRequest{Tag: "config-v2.0.0"})
	if !errors.Is(err, errDriftAuthorizationRequired) {
		t.Fatalf("apply v2 error = %v, want drift authorization required\noutput: %s", err, out.String())
	}
	for _, want := range []string{".config/moonarch", "[unverifiable]", unverifiableTreeNote, "--authorize-drift"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("drift evidence must name the tree, the class, the note and the exit, missing %q:\n%s", want, out.String())
		}
	}

	token := extractDriftToken(t, out.String())
	out.Reset()
	if err := operations.Apply(context.Background(), &out, configApplyRequest{Tag: "config-v2.0.0", AuthorizeDrift: token}); err != nil {
		t.Fatalf("authorized apply v2: %v\noutput: %s", err, out.String())
	}
	if got := readUserOwnedFile(t, settingsPath); got != userSettings {
		t.Fatalf("user-owned settings.toml changed: got %q, want %q", got, userSettings)
	}
	state, err := release.ReadState(paths.state)
	if err != nil || state.Current == nil || *state.Current != identities["config-v2.0.0"] {
		t.Fatalf("state after authorized apply v2 = %#v, err = %v", state, err)
	}
}

// Con el artefacto ausente y un archivo gestionado modificado de verdad, el
// delta tampoco es atribuible sin el artefacto: se exige autorización, y con
// ella el apply sobrescribe el contenido gestionado porque el usuario acepta
// explícitamente el estado observado.
func TestUserOwnedLegacyBaselineWithoutArtifactAuthorizesManagedChange(t *testing.T) {
	t.Parallel()

	operations, paths, identities, settingsPath := newCacheMissFixture(t, false, true)

	var out bytes.Buffer
	err := operations.Apply(context.Background(), &out, configApplyRequest{Tag: "config-v2.0.0"})
	if !errors.Is(err, errDriftAuthorizationRequired) {
		t.Fatalf("apply v2 error = %v, want drift authorization required\noutput: %s", err, out.String())
	}
	// La base registrada del árbol de themes es la podada (no incluye nada
	// user-owned), así que el delta sin artefacto retenido es atribuible:
	// observación genérica [replacement], no [unverifiable].
	for _, want := range []string{".local/share/moonarch/themes", "[replacement]", "--authorize-drift"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("drift evidence must name the tree, the class and the exit, missing %q:\n%s", want, out.String())
		}
	}

	token := extractDriftToken(t, out.String())
	out.Reset()
	if err := operations.Apply(context.Background(), &out, configApplyRequest{Tag: "config-v2.0.0", AuthorizeDrift: token}); err != nil {
		t.Fatalf("authorized apply v2: %v\noutput: %s", err, out.String())
	}
	theme, err := os.ReadFile(filepath.Join(paths.home, ".local", "share", "moonarch", "themes", "tokyo-night", "theme.conf"))
	if err != nil {
		t.Fatalf("read theme.conf after authorized apply: %v", err)
	}
	if string(theme) != "theme-b" {
		t.Fatalf("managed theme.conf = %q, want updated artifact bytes %q", string(theme), "theme-b")
	}
	if _, statErr := os.Stat(settingsPath); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("settings.toml exists after the authorized apply, want preserved absence: %v", statErr)
	}
	state, err := release.ReadState(paths.state)
	if err != nil || state.Current == nil || *state.Current != identities["config-v2.0.0"] {
		t.Fatalf("state after authorized apply v2 = %#v, err = %v", state, err)
	}
}

// R3-001: un cambio de modo en la raíz de un árbol gestionado no pasa como
// "sin cambios". Con el artefacto retenido ausente, el chequeo de manipulación
// compara digest Y modo contra el registro: un chmod sobre la raíz exige la
// autorización (misma observación [unverifiable]), y con ella el apply
// reemplaza el árbol (el modo vuelve al del artefacto).
func TestUserOwnedLegacyBaselineWithoutArtifactAuthorizesModeChange(t *testing.T) {
	t.Parallel()

	operations, paths, identities, _ := newCacheMissFixture(t, false, false)
	moonarchDir := filepath.Join(paths.home, ".config", "moonarch")
	if err := os.Chmod(moonarchDir, 0o700); err != nil {
		t.Fatalf("chmod managed tree root: %v", err)
	}

	var out bytes.Buffer
	err := operations.Apply(context.Background(), &out, configApplyRequest{Tag: "config-v2.0.0"})
	if !errors.Is(err, errDriftAuthorizationRequired) {
		t.Fatalf("apply v2 error = %v, want drift authorization required for the mode change\noutput: %s", err, out.String())
	}
	for _, want := range []string{".config/moonarch", "[unverifiable]", unverifiableTreeNote, "--authorize-drift"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("drift evidence must name the tree, the class, the note and the exit, missing %q:\n%s", want, out.String())
		}
	}

	token := extractDriftToken(t, out.String())
	out.Reset()
	if err := operations.Apply(context.Background(), &out, configApplyRequest{Tag: "config-v2.0.0", AuthorizeDrift: token}); err != nil {
		t.Fatalf("authorized apply v2: %v\noutput: %s", err, out.String())
	}
	info, err := os.Stat(moonarchDir)
	if err != nil {
		t.Fatalf("stat managed tree root after authorized apply: %v", err)
	}
	if got := info.Mode().Perm(); got != 0o755 {
		t.Fatalf("managed tree root mode after authorized apply = %#o, want the artifact mode 0755", got)
	}
	if _, statErr := os.Stat(filepath.Join(moonarchDir, "settings.toml")); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("settings.toml exists after the authorized apply, want preserved absence: %v", statErr)
	}
	state, err := release.ReadState(paths.state)
	if err != nil || state.Current == nil || *state.Current != identities["config-v2.0.0"] {
		t.Fatalf("state after authorized apply v2 = %#v, err = %v", state, err)
	}
}

// config status must name the user-owned paths so a user can tell which files
// the edition does not manage.
func TestUserOwnedStatusNamesPaths(t *testing.T) {
	t.Parallel()

	paths := configPaths{
		home:      t.TempDir(),
		stateRoot: t.TempDir(),
		artifacts: filepath.Join(t.TempDir(), "artifacts"),
	}
	paths.lock = filepath.Join(paths.stateRoot, "lock")
	paths.journal = filepath.Join(paths.stateRoot, "journal.ndjson")
	paths.state = filepath.Join(paths.stateRoot, "state.json")
	operations := newConfigRuntime(configRuntimeDependencies{
		paths:   paths,
		lock:    &stubConfigLock{},
		journal: &stubConfigJournal{},
	})

	var out bytes.Buffer
	if err := operations.Status(context.Background(), &out, configStatusRequest{JSON: true}); err != nil {
		t.Fatalf("status json: %v", err)
	}
	var report map[string]any
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatalf("decode status json: %v\nraw: %s", err, out.String())
	}
	owned, ok := report["user_owned"].([]any)
	if !ok || len(owned) != 3 {
		t.Fatalf("status json user_owned = %#v, want every user-owned path", report["user_owned"])
	}
	joined := fmt.Sprint(owned)
	if !strings.Contains(joined, "settings.toml") || !strings.Contains(joined, "shell.json") || !strings.Contains(joined, ".zshrc.local") {
		t.Fatalf("status json user_owned = %#v, want settings.toml, shell.json and .zshrc.local", owned)
	}

	out.Reset()
	if err := operations.Status(context.Background(), &out, configStatusRequest{}); err != nil {
		t.Fatalf("status text: %v", err)
	}
	text := out.String()
	if !strings.Contains(text, "user-owned") || !strings.Contains(text, "settings.toml") || !strings.Contains(text, "shell.json") || !strings.Contains(text, ".zshrc.local") {
		t.Fatalf("status text does not name user-owned paths:\n%s", text)
	}
}

var _ = io.Discard
