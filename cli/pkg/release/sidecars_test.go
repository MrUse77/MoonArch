package release

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestMachineLocalTreePaths(t *testing.T) {
	t.Parallel()
	cases := []struct {
		tree string
		want []string
	}{
		{tree: SeleneTreeArtifactPath, want: []string{SeleneMarkerName, SeleneMarkerTempName}},
		{tree: "home/.config/quickshell", want: []string{"selene/" + SeleneMarkerName, "selene/" + SeleneMarkerTempName}},
		{tree: "home/.config", want: []string{"quickshell/selene/" + SeleneMarkerName, "quickshell/selene/" + SeleneMarkerTempName}},
		{tree: "home", want: []string{".config/quickshell/selene/" + SeleneMarkerName, ".config/quickshell/selene/" + SeleneMarkerTempName}},
		{tree: "home/.config/hypr", want: nil},
		{tree: "home/.config/quickshell/other", want: nil},
	}
	for _, tc := range cases {
		if got := MachineLocalTreePaths(tc.tree); !reflect.DeepEqual(got, tc.want) {
			t.Fatalf("sidecars of %q = %v, want %v", tc.tree, got, tc.want)
		}
	}
}

// Only the component tree itself receives the marker: an ancestor component
// path gets its digest exclusion but must never be written to.
func TestMachineLocalWriteTargets(t *testing.T) {
	t.Parallel()
	if got := MachineLocalWriteTargets(SeleneTreeArtifactPath); !reflect.DeepEqual(got, []string{SeleneMarkerName}) {
		t.Fatalf("write targets = %v, want [%s]", got, SeleneMarkerName)
	}
	for _, ancestor := range []string{"home", "home/.config", "home/.config/quickshell"} {
		if got := MachineLocalWriteTargets(ancestor); len(got) != 0 {
			t.Fatalf("ancestor %q returned write targets %v", ancestor, got)
		}
	}
}

func TestReadSeleneMarker(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	missing := filepath.Join(dir, SeleneMarkerName)
	if _, state, err := ReadSeleneMarker(missing); err != nil || state != SeleneMarkerAbsent {
		t.Fatalf("missing marker: state=%v err=%v, want absent err=nil", state, err)
	}

	cases := []struct {
		name    string
		content string
		want    SeleneMarker
	}{
		{
			name:    "all keys",
			content: "name=selene\nversion=v0.1.0\ninstalled_at=2025-01-02T03:04:05Z\nowner=self\n",
			want:    SeleneMarker{Name: "selene", Owner: "self", Version: "v0.1.0", InstalledAt: "2025-01-02T03:04:05Z"},
		},
		{
			name:    "comments and blanks are ignored",
			content: "# written by apply\n\nname=selene\n\n# owner\nowner=edition\n",
			want:    SeleneMarker{Name: "selene", Owner: "edition"},
		},
		{
			name:    "a marker without owner is old, not corrupt",
			content: "name=selene\nversion=v0.1.0\ninstalled_at=2025-01-02T03:04:05Z\n",
			want:    SeleneMarker{Name: "selene", Version: "v0.1.0", InstalledAt: "2025-01-02T03:04:05Z"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), SeleneMarkerName)
			if err := os.WriteFile(path, []byte(tc.content), 0o644); err != nil {
				t.Fatalf("write marker: %v", err)
			}
			got, state, err := ReadSeleneMarker(path)
			wantState := SeleneMarkerValid
			if tc.want.Owner == "" {
				wantState = SeleneMarkerOld
			}
			if err != nil || state != wantState {
				t.Fatalf("read marker: state=%v err=%v, want %v err=nil", state, err, wantState)
			}
			if got != tc.want {
				t.Fatalf("marker = %+v, want %+v", got, tc.want)
			}
		})
	}

	t.Run("a file with no contract keys is corrupt, not absent", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), SeleneMarkerName)
		if err := os.WriteFile(path, []byte("garbage\n"), 0o644); err != nil {
			t.Fatalf("write marker: %v", err)
		}
		if _, state, err := ReadSeleneMarker(path); err != nil || state != SeleneMarkerCorrupt {
			t.Fatalf("garbage file: state=%v err=%v, want corrupt err=nil", state, err)
		}
	})

	t.Run("a marker that is not a regular file is corrupt", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), SeleneMarkerName)
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatalf("replace marker with a directory: %v", err)
		}
		if _, state, err := ReadSeleneMarker(path); err != nil || state != SeleneMarkerCorrupt {
			t.Fatalf("directory marker: state=%v err=%v, want corrupt err=nil", state, err)
		}
	})

	// The marker must be read without following symlinks: a symlink pointing
	// at a valid owner=self file would be read as valid and preserve a self
	// ownership the tree does not carry, when the contract says a marker that
	// is not a regular file is corruption (and corruption authorizes nobody).
	t.Run("a symlink to a valid self marker is corrupt, not valid", func(t *testing.T) {
		target := filepath.Join(t.TempDir(), SeleneMarkerName)
		if err := os.WriteFile(target, []byte("name=selene\nversion=v0.1.0\ninstalled_at=2025-01-02T03:04:05Z\nowner=self\n"), 0o644); err != nil {
			t.Fatalf("write target marker: %v", err)
		}
		path := filepath.Join(t.TempDir(), SeleneMarkerName)
		if err := os.Symlink(target, path); err != nil {
			t.Fatalf("symlink the marker: %v", err)
		}
		if _, state, err := ReadSeleneMarker(path); err != nil || state != SeleneMarkerCorrupt {
			t.Fatalf("symlinked marker: state=%v err=%v, want corrupt err=nil", state, err)
		}
	})

	// A broken symlink exists as a directory entry, so it is not absence:
	// absence means nothing is declared, and a dangling entry declares
	// something we cannot interpret — corruption, which authorizes nobody.
	t.Run("a broken symlink is corrupt, not absent", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), SeleneMarkerName)
		if err := os.Symlink(filepath.Join(t.TempDir(), "missing"), path); err != nil {
			t.Fatalf("symlink the marker: %v", err)
		}
		if _, state, err := ReadSeleneMarker(path); err != nil || state != SeleneMarkerCorrupt {
			t.Fatalf("broken symlink marker: state=%v err=%v, want corrupt err=nil", state, err)
		}
	})

	t.Run("a marker that cannot be read is an error", func(t *testing.T) {
		if os.Geteuid() == 0 {
			// Root reads through mode 000, so the failure cannot be staged
			// with permissions under root; the unreadable-entry cases are
			// covered by the not-a-regular-file and symlink tests above.
			t.Skip("root reads through chmod 000; the error path cannot be staged")
		}
		path := filepath.Join(t.TempDir(), "locked", SeleneMarkerName)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("name=selene\n"), 0o000); err != nil {
			t.Fatal(err)
		}
		if _, _, err := ReadSeleneMarker(path); err == nil {
			t.Fatal("an unreadable marker must be reported as an error, not as a state")
		}
	})

	t.Run("CRLF is not corruption: it parses and is repaired on the next apply", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), SeleneMarkerName)
		crlf := "name=selene\r\nversion=v0.1.0\r\ninstalled_at=2025-01-02T03:04:05Z\r\nowner=self\r\n"
		if err := os.WriteFile(path, []byte(crlf), 0o644); err != nil {
			t.Fatalf("write CRLF marker: %v", err)
		}
		got, state, err := ReadSeleneMarker(path)
		if err != nil || state != SeleneMarkerValid {
			t.Fatalf("CRLF marker: state=%v err=%v, want valid err=nil", state, err)
		}
		want := SeleneMarker{Name: "selene", Owner: "self", Version: "v0.1.0", InstalledAt: "2025-01-02T03:04:05Z"}
		if got != want {
			t.Fatalf("CRLF marker parsed as %+v, want %+v", got, want)
		}

		// The next apply keeps the marker's own ownership and seeded time and
		// rewrites the file with LF: their gates reject CRLF, we repair it.
		clock := func() time.Time { return time.Date(2026, 12, 4, 13, 20, 5, 0, time.UTC) }
		marker := SeleneMarkerFor(got, state, SeleneOwnerEdition, "v0.1.0", clock)
		if marker.Owner != SeleneOwnerSelf || marker.InstalledAt != "2025-01-02T03:04:05Z" {
			t.Fatalf("apply took the marker's own state back: %+v", marker)
		}
		if err := WriteSeleneMarker(path, marker); err != nil {
			t.Fatalf("rewrite marker: %v", err)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read rewritten marker: %v", err)
		}
		if bytes.ContainsRune(data, '\r') {
			t.Fatalf("CRLF survived the rewrite: %q", data)
		}
		if string(data) != "name=selene\nversion=v0.1.0\ninstalled_at=2025-01-02T03:04:05Z\nowner=self\n" {
			t.Fatalf("rewritten marker = %q", data)
		}
	})

	t.Run("corruption authorizes nobody", func(t *testing.T) {
		valid := "name=selene\nversion=v0.1.0\ninstalled_at=2025-01-02T03:04:05Z\n"
		cases := []struct {
			name    string
			content string
		}{
			{name: "duplicated owner", content: valid + "owner=self\nowner=edition\n"},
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
			{name: "owner line without equals", content: valid + "owner\n"},
			{name: "uppercase OWNER key", content: valid + "OWNER=self\n"},
			{name: "owner-prefixed key", content: valid + "ownerfoo=self\n"},
			// The hardening scans the whole line, like Selene's validator does:
			// the word in the value or inside another key is corrupt too.
			{name: "the word in the value", content: valid + "editor=owner\n"},
			{name: "the word inside another key", content: valid + "owner_prev=self\n"},
			{name: "the word in the value, uppercase", content: valid + "editor=OWNER\n"},
			{name: "the word inside another key, uppercase", content: valid + "OWNER_PREV=self\n"},
			{name: "the word around the separator", content: valid + "owner self\n"},
			{name: "the word after a comment-like key", content: valid + "note=the owner is here\n"},
			{name: "name is not selene", content: "name=quickshell\nversion=v0.1.0\ninstalled_at=2025-01-02T03:04:05Z\nowner=self\n"},
			{name: "name is absent", content: "version=v0.1.0\ninstalled_at=2025-01-02T03:04:05Z\nowner=self\n"},
			{name: "duplicated name", content: "name=selene\nname=selene\nversion=v0.1.0\ninstalled_at=2025-01-02T03:04:05Z\nowner=self\n"},
			{name: "duplicated version", content: "name=selene\nversion=v0.1.0\nversion=v0.2.0\ninstalled_at=2025-01-02T03:04:05Z\nowner=self\n"},
			{name: "duplicated installed_at", content: "name=selene\nversion=v0.1.0\ninstalled_at=2025-01-02T03:04:05Z\ninstalled_at=2026-01-02T03:04:05Z\nowner=self\n"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				path := filepath.Join(t.TempDir(), SeleneMarkerName)
				if err := os.WriteFile(path, []byte(tc.content), 0o644); err != nil {
					t.Fatalf("write marker: %v", err)
				}
				marker, state, err := ReadSeleneMarker(path)
				if err != nil || state != SeleneMarkerCorrupt {
					t.Fatalf("state=%v marker=%+v err=%v, want corrupt err=nil", state, marker, err)
				}
				if marker != (SeleneMarker{}) {
					t.Fatalf("a corrupt marker must not carry interpretable state: %+v", marker)
				}
			})
		}
	})
}

// A key the contract does not declare is ignored, not corruption: Selene's
// validator ignores lines without the word `owner` and demands name=selene,
// so any of the two sides may extend the format without breaking the other.
// Only a line that carries the word `owner` without being exactly the owner
// line is corrupt (the whole-line hardening, the same scan they run), and
// only a duplicate of a known key is corruption.
func TestReadSeleneMarkerIgnoresUnknownKeys(t *testing.T) {
	t.Parallel()
	valid := "name=selene\nversion=v0.1.0\ninstalled_at=2025-01-02T03:04:05Z\nowner=self\n"
	cases := []struct {
		name    string
		content string
		want    SeleneMarker
	}{
		{
			name:    "a fifth key the format does not know",
			content: valid + "updated_at=2026-01-01T00:00:00Z\n",
			want:    SeleneMarker{Name: "selene", Owner: "self", Version: "v0.1.0", InstalledAt: "2025-01-02T03:04:05Z"},
		},
		{
			name:    "an unknown key before the owner line",
			content: "name=selene\nversion=v0.1.0\neditor=vim\ninstalled_at=2025-01-02T03:04:05Z\nowner=self\n",
			want:    SeleneMarker{Name: "selene", Owner: "self", Version: "v0.1.0", InstalledAt: "2025-01-02T03:04:05Z"},
		},
		{
			name:    "an owner-like key with non-ascii bytes is not the owner line",
			content: valid + "own\u00e9r=self\n",
			want:    SeleneMarker{Name: "selene", Owner: "self", Version: "v0.1.0", InstalledAt: "2025-01-02T03:04:05Z"},
		},
		{
			// The whole-line scan is for the word `owner` only: a value that
			// merely carries the letters of another key stays valid.
			name:    "a value with the letters of another key",
			content: valid + "note=name installed_at updated_at\n",
			want:    SeleneMarker{Name: "selene", Owner: "self", Version: "v0.1.0", InstalledAt: "2025-01-02T03:04:05Z"},
		},
		{
			name:    "a key with a value mentioning another key",
			content: valid + "seeded_by=name\n",
			want:    SeleneMarker{Name: "selene", Owner: "self", Version: "v0.1.0", InstalledAt: "2025-01-02T03:04:05Z"},
		},
		{
			name:    "a duplicated unknown key is still ignored",
			content: valid + "updated_at=a\nupdated_at=b\n",
			want:    SeleneMarker{Name: "selene", Owner: "self", Version: "v0.1.0", InstalledAt: "2025-01-02T03:04:05Z"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), SeleneMarkerName)
			if err := os.WriteFile(path, []byte(tc.content), 0o644); err != nil {
				t.Fatalf("write marker: %v", err)
			}
			got, state, err := ReadSeleneMarker(path)
			if err != nil || state != SeleneMarkerValid {
				t.Fatalf("state=%v err=%v, want valid err=nil", state, err)
			}
			if got != tc.want {
				t.Fatalf("marker = %+v, want %+v", got, tc.want)
			}
		})
	}
}

// The five-value ownership vocabulary status and the apply/rollback refusal
// share: old resolves to self, corrupt authorizes nobody, absence is not
// edition until the caller decides it is.
func TestSeleneMarkerOwnership(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		marker SeleneMarker
		state  SeleneMarkerState
		want   string
	}{
		{name: "no marker", state: SeleneMarkerAbsent, want: "absent"},
		{name: "old marker", state: SeleneMarkerOld, want: "old"},
		{name: "corrupt marker", state: SeleneMarkerCorrupt, want: "corrupt"},
		{name: "valid edition", marker: SeleneMarker{Owner: SeleneOwnerEdition}, state: SeleneMarkerValid, want: "edition"},
		{name: "valid self", marker: SeleneMarker{Owner: SeleneOwnerSelf}, state: SeleneMarkerValid, want: "self"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := SeleneMarkerOwnership(tc.state, tc.marker); got != tc.want {
				t.Fatalf("ownership = %q, want %q", got, tc.want)
			}
		})
	}
}

// The marker is the four-line shape the contract fixes, in order, LF only,
// no BOM, and a single owner= line: it is rewritten whole, never appended to.
func TestWriteSeleneMarker(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, SeleneMarkerName)
	want := SeleneMarker{Name: "selene", Owner: "edition", Version: "v0.1.0", InstalledAt: "2026-12-04T13:20:05Z"}
	if err := WriteSeleneMarker(path, want); err != nil {
		t.Fatalf("write marker: %v", err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read written marker: %v", err)
	}
	wantContent := "name=selene\nversion=v0.1.0\ninstalled_at=2026-12-04T13:20:05Z\nowner=edition\n"
	if got := string(data); got != wantContent {
		t.Fatalf("marker content = %q, want %q", got, wantContent)
	}
	if bytes.Contains(data, []byte{'\r'}) {
		t.Fatalf("marker carries CR bytes: %q", data)
	}
	if !bytes.HasPrefix(data, []byte("name=")) {
		t.Fatalf("marker does not start with name= (BOM?): %q", data)
	}
	if got := strings.Count(string(data), "owner="); got != 1 {
		t.Fatalf("marker carries %d owner= lines, want exactly 1", got)
	}

	got, state, err := ReadSeleneMarker(path)
	if err != nil || state != SeleneMarkerValid || got != want {
		t.Fatalf("round trip = %+v state=%v err=%v, want %+v", got, state, err, want)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read dir: %v", err)
	}
	for _, entry := range entries {
		if entry.Name() != SeleneMarkerName {
			t.Fatalf("unexpected file left in the tree: %s", entry.Name())
		}
	}
}

// installed_at records when the tree was seeded, not the last apply: a
// marker that already exists keeps its stamp, a created marker gets one.
func TestSeleneMarkerForInstalledAt(t *testing.T) {
	t.Parallel()
	seeded := SeleneMarker{Name: "selene", Owner: SeleneOwnerSelf, Version: "v0.1.0", InstalledAt: "2025-01-02T03:04:05Z"}
	clock := func() time.Time { return time.Date(2026, 12, 4, 13, 20, 5, 0, time.UTC) }

	created := SeleneMarkerFor(SeleneMarker{}, SeleneMarkerAbsent, "", "v0.1.0", clock)
	if created.InstalledAt != "2026-12-04T13:20:05Z" {
		t.Fatalf("created installed_at = %q, want the clock's 2026-12-04T13:20:05Z", created.InstalledAt)
	}
	if created.InstalledAt == "" {
		t.Fatal("a created marker carries no installed_at stamp")
	}
	if _, err := time.Parse(time.RFC3339, created.InstalledAt); err != nil {
		t.Fatalf("created installed_at = %q is not RFC3339: %v", created.InstalledAt, err)
	}

	preserved := SeleneMarkerFor(seeded, SeleneMarkerValid, "edition", "v0.1.0", clock)
	if preserved.InstalledAt != "2025-01-02T03:04:05Z" {
		t.Fatalf("installed_at = %q, want the seeded 2025-01-02T03:04:05Z preserved", preserved.InstalledAt)
	}
}

func TestSeleneMarkerFor(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		existing  SeleneMarker
		state     SeleneMarkerState
		declared  string
		wantOwner string
	}{
		{name: "no marker, no setting", state: SeleneMarkerAbsent, wantOwner: SeleneOwnerEdition},
		{name: "no marker, setting self", state: SeleneMarkerAbsent, declared: "self", wantOwner: SeleneOwnerSelf},
		{name: "no marker, setting edition", state: SeleneMarkerAbsent, declared: "edition", wantOwner: SeleneOwnerEdition},
		{name: "no marker, unrecognized setting", state: SeleneMarkerAbsent, declared: "whoever", wantOwner: SeleneOwnerEdition},
		{
			name:      "existing self survives an apply that would declare edition",
			existing:  SeleneMarker{Name: "selene", Owner: SeleneOwnerSelf},
			state:     SeleneMarkerValid,
			wantOwner: SeleneOwnerSelf,
		},
		{
			name:      "existing edition governs over a setting that asks for self",
			existing:  SeleneMarker{Name: "selene", Owner: SeleneOwnerEdition},
			state:     SeleneMarkerValid,
			declared:  "self",
			wantOwner: SeleneOwnerEdition,
		},
		{
			name:      "an unrecognized owner already on disk falls to edition",
			existing:  SeleneMarker{Name: "selene", Owner: "nobody"},
			state:     SeleneMarkerValid,
			wantOwner: SeleneOwnerEdition,
		},
		{
			name:      "an old marker is the shell's tree whatever the setting says",
			existing:  SeleneMarker{Name: "selene", Version: "v0.1.0", InstalledAt: "2025-01-02T03:04:05Z"},
			state:     SeleneMarkerOld,
			declared:  SeleneOwnerEdition,
			wantOwner: SeleneOwnerSelf,
		},
		{
			name:      "corruption authorizes nobody, whatever the setting says",
			state:     SeleneMarkerCorrupt,
			declared:  SeleneOwnerSelf,
			wantOwner: SeleneOwnerEdition,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := SeleneMarkerFor(tc.existing, tc.state, tc.declared, "v0.1.0", func() time.Time { return time.Date(2026, 12, 4, 13, 20, 5, 0, time.UTC) })
			if got.Owner != tc.wantOwner {
				t.Fatalf("owner = %q, want %q", got.Owner, tc.wantOwner)
			}
			if got.Name != "selene" || got.Version != "v0.1.0" {
				t.Fatalf("marker = %+v, want name=selene version=v0.1.0", got)
			}
			if got.InstalledAt == "" {
				t.Fatal("the composed marker carries no installed_at")
			}
		})
	}

	t.Run("an old marker keeps the seeded installed_at", func(t *testing.T) {
		existing := SeleneMarker{Name: "selene", Version: "v0.1.0", InstalledAt: "2025-01-02T03:04:05Z"}
		got := SeleneMarkerFor(existing, SeleneMarkerOld, "", "v0.1.0", func() time.Time { return time.Date(2026, 12, 4, 13, 20, 5, 0, time.UTC) })
		if got.InstalledAt != "2025-01-02T03:04:05Z" {
			t.Fatalf("installed_at = %q, want the seeded value preserved", got.InstalledAt)
		}
	})
}

func TestReadMachineSettings(t *testing.T) {
	t.Parallel()
	if settings, err := ReadMachineSettings(filepath.Join(t.TempDir(), "settings.toml")); err != nil || settings != nil {
		t.Fatalf("absent settings: settings=%v err=%v, want nil nil", settings, err)
	}

	settingsPath := filepath.Join(t.TempDir(), "settings.toml")
	content := "# MoonArch settings\n" +
		"# gaps_in = 10\n" +
		"selene_owner = \"self\"\n" +
		"workspaces_per_monitor = 8 # two per screen\n" +
		"kb_layout = \"us,latam\"\n" +
		"pointer_sensitivity = -0.5\n"
	if err := os.WriteFile(settingsPath, []byte(content), 0o644); err != nil {
		t.Fatalf("write settings: %v", err)
	}
	settings, err := ReadMachineSettings(settingsPath)
	if err != nil {
		t.Fatalf("read settings: %v", err)
	}
	want := map[string]string{
		"selene_owner":           "self",
		"workspaces_per_monitor": "8",
		"kb_layout":              "us,latam",
		"pointer_sensitivity":    "-0.5",
	}
	for key, value := range want {
		if settings[key] != value {
			t.Fatalf("%s = %q, want %q", key, settings[key], value)
		}
	}
	if _, commented := settings["gaps_in"]; commented {
		t.Fatalf("a commented key was parsed: %v", settings)
	}
	if got := SeleneSettingsOwner(settings); got != "self" {
		t.Fatalf("SeleneSettingsOwner = %q, want self", got)
	}
}
