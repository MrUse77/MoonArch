package release

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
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
	if _, found, err := ReadSeleneMarker(missing); err != nil || found {
		t.Fatalf("missing marker: found=%v err=%v, want found=false err=nil", found, err)
	}

	cases := []struct {
		name    string
		content string
		want    SeleneMarker
	}{
		{
			name:    "all keys",
			content: "name=selene\nowner=self\nversion=v0.1.0\n",
			want:    SeleneMarker{Name: "selene", Owner: "self", Version: "v0.1.0"},
		},
		{
			name:    "comments and blanks are ignored",
			content: "# written by apply\n\nname=selene\n\n# owner\nowner=edition\n",
			want:    SeleneMarker{Name: "selene", Owner: "edition"},
		},
		{
			name:    "spaces around the separator are tolerated",
			content: "name = selene\nowner = self\n",
			want:    SeleneMarker{Name: "selene", Owner: "self"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), SeleneMarkerName)
			if err := os.WriteFile(path, []byte(tc.content), 0o644); err != nil {
				t.Fatalf("write marker: %v", err)
			}
			got, found, err := ReadSeleneMarker(path)
			if err != nil || !found {
				t.Fatalf("read marker: found=%v err=%v", found, err)
			}
			if got != tc.want {
				t.Fatalf("marker = %+v, want %+v", got, tc.want)
			}
		})
	}

	t.Run("a file with no keys is not a marker", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), SeleneMarkerName)
		if err := os.WriteFile(path, []byte("garbage\n"), 0o644); err != nil {
			t.Fatalf("write marker: %v", err)
		}
		if _, found, err := ReadSeleneMarker(path); err != nil || found {
			t.Fatalf("garbage file: found=%v err=%v, want found=false err=nil", found, err)
		}
	})
}

func TestWriteSeleneMarker(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, SeleneMarkerName)
	want := SeleneMarker{Name: "selene", Owner: "edition", Version: "v0.1.0"}
	if err := WriteSeleneMarker(path, want); err != nil {
		t.Fatalf("write marker: %v", err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read written marker: %v", err)
	}
	if got := string(data); got != "name=selene\nowner=edition\nversion=v0.1.0\n" {
		t.Fatalf("marker content = %q", got)
	}
	got, found, err := ReadSeleneMarker(path)
	if err != nil || !found || got != want {
		t.Fatalf("round trip = %+v found=%v err=%v, want %+v", got, found, err, want)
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

func TestSeleneMarkerFor(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		existing  SeleneMarker
		exists    bool
		declared  string
		wantOwner string
	}{
		{name: "no marker, no setting", wantOwner: SeleneOwnerEdition},
		{name: "no marker, setting self", declared: "self", wantOwner: SeleneOwnerSelf},
		{name: "no marker, setting edition", declared: "edition", wantOwner: SeleneOwnerEdition},
		{name: "no marker, unrecognized setting", declared: "whoever", wantOwner: SeleneOwnerEdition},
		{
			name:      "existing self survives an apply that would declare edition",
			existing:  SeleneMarker{Name: "selene", Owner: SeleneOwnerSelf},
			exists:    true,
			wantOwner: SeleneOwnerSelf,
		},
		{
			name:      "existing edition governs over a setting that asks for self",
			existing:  SeleneMarker{Name: "selene", Owner: SeleneOwnerEdition},
			exists:    true,
			declared:  "self",
			wantOwner: SeleneOwnerEdition,
		},
		{
			name:      "an unrecognized owner already on disk falls to edition",
			existing:  SeleneMarker{Name: "selene", Owner: "nobody"},
			exists:    true,
			wantOwner: SeleneOwnerEdition,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := SeleneMarkerFor(tc.existing, tc.exists, tc.declared, "v0.1.0")
			if got.Owner != tc.wantOwner {
				t.Fatalf("owner = %q, want %q", got.Owner, tc.wantOwner)
			}
			if got.Name != "selene" || got.Version != "v0.1.0" {
				t.Fatalf("marker = %+v, want name=selene version=v0.1.0", got)
			}
		})
	}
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
