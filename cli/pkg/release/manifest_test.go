package release

import (
	"testing"
)

func TestParseManifest(t *testing.T) {
	tests := []struct {
		name    string
		data    string
		wantErr bool
		want    Manifest
	}{
		{
			name: "valid manifest with full catalog",
			data: `{
				"schema_version": "1",
				"cli_compat_range": ">= v0.3.0",
				"binaries": ["home/.local/bin/moonarch"],
				"catalog": [
					{"path": "home/.local/bin/moonarch", "digest": "abc123", "mode": 493, "kind": "file", "executable": true},
					{"path": "home/.config/hypr", "digest": "def456", "mode": 493, "kind": "dir", "executable": false}
				]
			}`,
			want: Manifest{
				SchemaVersion:  "1",
				CLICompatRange: ">= v0.3.0",
				Binaries:       []string{"home/.local/bin/moonarch"},
				Catalog: []CatalogEntry{
					{Path: "home/.local/bin/moonarch", Digest: "abc123", Mode: 493, Kind: "file", Executable: true},
					{Path: "home/.config/hypr", Digest: "def456", Mode: 493, Kind: "dir", Executable: false},
				},
			},
		},
		{
			name: "valid manifest without binaries or compat range",
			data: `{"schema_version": "1", "catalog": [{"path": "a", "digest": "d1"}]}`,
			want: Manifest{
				SchemaVersion: "1",
				Catalog:       []CatalogEntry{{Path: "a", Digest: "d1"}},
			},
		},
		{
			name: "valid manifest with component declarations",
			data: `{
				"schema_version": "1",
				"cli_compat_range": ">= v0.3.0",
				"binaries": [],
				"dependency_decls": [],
				"components": [
					{"name": "selene", "remote": "https://github.com/MrUse77/Selene-Shell.git",
					 "tag": "v0.1.0", "commit": "20d3fd13f1f0f769c4f6f36a089f3edc8521871b",
					 "path": "home/.config/quickshell/selene"}
				],
				"catalog": [
					{"path": "home/.config/quickshell/selene/VERSION", "digest": "d1", "mode": 420, "kind": "file", "executable": false}
				]
			}`,
			want: Manifest{
				SchemaVersion:   "1",
				CLICompatRange:  ">= v0.3.0",
				Binaries:        []string{},
				DependencyDecls: []DependencyDecl{},
				Components: []ComponentDecl{{
					Name:   "selene",
					Remote: "https://github.com/MrUse77/Selene-Shell.git",
					Tag:    "v0.1.0",
					Commit: "20d3fd13f1f0f769c4f6f36a089f3edc8521871b",
					Path:   "home/.config/quickshell/selene",
				}},
				Catalog: []CatalogEntry{
					{Path: "home/.config/quickshell/selene/VERSION", Digest: "d1", Mode: 420, Kind: "file", Executable: false},
				},
			},
		},
		{
			// A manifest produced by an older edition, without the components
			// field, must keep parsing on a newer CLI, and a newer manifest
			// with an empty dependency_decls keeps parsing too.
			name: "dependency decls without components field stay valid",
			data: `{"schema_version": "1", "dependency_decls": [], "catalog": [{"path": "a", "digest": "d1"}]}`,
			want: Manifest{
				SchemaVersion:   "1",
				DependencyDecls: []DependencyDecl{},
				Catalog:         []CatalogEntry{{Path: "a", Digest: "d1"}},
			},
		},
		{
			name: "explicit empty catalog is valid",
			data: `{"schema_version": "1", "catalog": []}`,
			want: Manifest{SchemaVersion: "1", Catalog: []CatalogEntry{}},
		},
		{name: "empty document", data: "", wantErr: true},
		{name: "whitespace only document", data: "   \n\t ", wantErr: true},
		{name: "malformed json", data: `{"schema_version":`, wantErr: true},
		{name: "missing schema_version", data: `{"catalog": []}`, wantErr: true},
		{name: "missing catalog field", data: `{"schema_version": "1"}`, wantErr: true},
		{name: "entry missing path", data: `{"schema_version": "1", "catalog": [{"digest": "abc"}]}`, wantErr: true},
		{name: "entry missing digest", data: `{"schema_version": "1", "catalog": [{"path": "a"}]}`, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseManifest([]byte(tt.data))
			if tt.wantErr {
				if err == nil {
					t.Fatalf("ParseManifest() error = nil, want error")
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseManifest() error = %v", err)
			}
			if got.SchemaVersion != tt.want.SchemaVersion {
				t.Fatalf("SchemaVersion = %q, want %q", got.SchemaVersion, tt.want.SchemaVersion)
			}
			if got.CLICompatRange != tt.want.CLICompatRange {
				t.Fatalf("CLICompatRange = %q, want %q", got.CLICompatRange, tt.want.CLICompatRange)
			}
			if len(got.Binaries) != len(tt.want.Binaries) {
				t.Fatalf("Binaries = %v, want %v", got.Binaries, tt.want.Binaries)
			}
			for i := range tt.want.Binaries {
				if got.Binaries[i] != tt.want.Binaries[i] {
					t.Fatalf("Binaries[%d] = %q, want %q", i, got.Binaries[i], tt.want.Binaries[i])
				}
			}
			if len(got.Components) != len(tt.want.Components) {
				t.Fatalf("Components len = %d, want %d", len(got.Components), len(tt.want.Components))
			}
			for i := range tt.want.Components {
				if got.Components[i] != tt.want.Components[i] {
					t.Fatalf("Components[%d] = %+v, want %+v", i, got.Components[i], tt.want.Components[i])
				}
			}
			if len(got.DependencyDecls) != len(tt.want.DependencyDecls) {
				t.Fatalf("DependencyDecls len = %d, want %d", len(got.DependencyDecls), len(tt.want.DependencyDecls))
			}
			for i := range tt.want.DependencyDecls {
				if got.DependencyDecls[i] != tt.want.DependencyDecls[i] {
					t.Fatalf("DependencyDecls[%d] = %+v, want %+v", i, got.DependencyDecls[i], tt.want.DependencyDecls[i])
				}
			}
			if len(got.Catalog) != len(tt.want.Catalog) {
				t.Fatalf("Catalog len = %d, want %d", len(got.Catalog), len(tt.want.Catalog))
			}
			for i := range tt.want.Catalog {
				if got.Catalog[i] != tt.want.Catalog[i] {
					t.Fatalf("Catalog[%d] = %+v, want %+v", i, got.Catalog[i], tt.want.Catalog[i])
				}
			}
		})
	}
}
