package release

import (
	"errors"
	"testing"
)

func TestCheckCompatibility_PassesForSupportedSchemaAndRange(t *testing.T) {
	m := Manifest{SchemaVersion: "1", CLICompatRange: ">= v0.3.0", Catalog: []CatalogEntry{}}
	if err := CheckCompatibility(m, "v0.3.0"); err != nil {
		t.Fatalf("CheckCompatibility() error = %v, want nil", err)
	}
}

func TestCheckCompatibility_PassesAtRangeBoundary(t *testing.T) {
	m := Manifest{SchemaVersion: "1", CLICompatRange: ">= v1.0.0", Catalog: []CatalogEntry{}}
	if err := CheckCompatibility(m, "v1.0.0"); err != nil {
		t.Fatalf("CheckCompatibility() at boundary error = %v, want nil", err)
	}
}

func TestCheckCompatibility_PassesWithoutDeclaredRange(t *testing.T) {
	m := Manifest{SchemaVersion: "1", Catalog: []CatalogEntry{}}
	if err := CheckCompatibility(m, "v0.3.0"); err != nil {
		t.Fatalf("CheckCompatibility() with empty range error = %v, want nil", err)
	}
}

// TestCheckCompatibility_PrereleaseOrdering pins the required SemVer ordering
// for prerelease CLI versions against a release-only range: a prerelease
// orders below its own stable core, so v1.0.0-rc2 satisfies ">= v0.3.0" while
// v0.3.0-rc1 does not.
func TestCheckCompatibility_PrereleaseOrdering(t *testing.T) {
	tests := []struct {
		name       string
		cliVersion string
		rangeStr   string
		wantErr    bool
	}{
		{name: "rc2 above range floor", cliVersion: "v1.0.0-rc2", rangeStr: ">= v0.3.0"},
		{name: "rc1 below its own stable core", cliVersion: "v0.3.0-rc1", rangeStr: ">= v0.3.0", wantErr: true},
		{name: "stable below floor", cliVersion: "v0.2.9", rangeStr: ">= v0.3.0", wantErr: true},
		{name: "stable above floor", cliVersion: "v1.0.0", rangeStr: ">= v0.3.0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := Manifest{SchemaVersion: "1", CLICompatRange: tt.rangeStr, Catalog: []CatalogEntry{}}
			err := CheckCompatibility(m, tt.cliVersion)
			if tt.wantErr {
				var ce *CompatibilityError
				if !errors.As(err, &ce) {
					t.Fatalf("CheckCompatibility(%q, %q) error = %v, want *CompatibilityError", tt.cliVersion, tt.rangeStr, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("CheckCompatibility(%q, %q) error = %v, want nil", tt.cliVersion, tt.rangeStr, err)
			}
		})
	}
}

func TestCheckCompatibility_RejectsUnsupportedSchema(t *testing.T) {
	for _, schema := range []string{"2", "banana", ""} {
		m := Manifest{SchemaVersion: schema, Catalog: []CatalogEntry{}}
		err := CheckCompatibility(m, "v0.3.0")
		var ce *CompatibilityError
		if !errors.As(err, &ce) {
			t.Fatalf("schema %q: error type = %T, want *CompatibilityError", schema, err)
		}
	}
}

func TestCheckCompatibility_RejectsUnsatisfiedRange(t *testing.T) {
	m := Manifest{SchemaVersion: "1", CLICompatRange: ">= v1.0.0", Catalog: []CatalogEntry{}}
	err := CheckCompatibility(m, "v0.3.0")
	var ce *CompatibilityError
	if !errors.As(err, &ce) {
		t.Fatalf("error type = %T, want *CompatibilityError", err)
	}
}

// TestCheckCompatibility_PrereleaseAcrossOperators triangulates the plain
// SemVer ordering fix across operators and grammar shapes: a prerelease must
// order below its own stable core for every operator, not just ">=".
func TestCheckCompatibility_PrereleaseAcrossOperators(t *testing.T) {
	tests := []struct {
		name       string
		cliVersion string
		rangeStr   string
		wantErr    bool
	}{
		{name: "> rejects prerelease below stable bound", cliVersion: "v0.3.0-rc1", rangeStr: "> v0.3.0", wantErr: true},
		{name: "> admits prerelease above older core", cliVersion: "v1.0.0-rc2", rangeStr: "> v0.3.0"},
		{name: "< admits prerelease below stable bound", cliVersion: "v1.0.0-rc2", rangeStr: "< v1.0.0"},
		{name: "< rejects stable at bound", cliVersion: "v1.0.0", rangeStr: "< v1.0.0", wantErr: true},
		{name: "<= admits prerelease below stable bound", cliVersion: "v1.0.0-rc2", rangeStr: "<= v1.0.0"},
		{name: "= exact prerelease match", cliVersion: "v1.0.0-rc2", rangeStr: "= v1.0.0-rc2"},
		{name: "= stable does not admit prerelease", cliVersion: "v1.0.0-rc2", rangeStr: "= v1.0.0", wantErr: true},
		{name: "!= other prerelease", cliVersion: "v1.0.0-rc2", rangeStr: "!= v1.0.0-rc1"},
		{name: "!= same prerelease", cliVersion: "v1.0.0-rc2", rangeStr: "!= v1.0.0-rc2", wantErr: true},
		{name: "prerelease bound ordering", cliVersion: "v0.3.0-rc1", rangeStr: ">= v0.3.0-rc2", wantErr: true},
		{name: "~ admits prerelease in band", cliVersion: "v1.2.5-rc1", rangeStr: "~ 1.2.3"},
		{name: "~ rejects prerelease outside band", cliVersion: "v1.3.0-rc1", rangeStr: "~ 1.2.3", wantErr: true},
		{name: "^ admits prerelease above floor", cliVersion: "1.0.0-rc2", rangeStr: "^ 1.0.0-rc1"},
		{name: "^ rejects prerelease below floor", cliVersion: "1.0.0-rc1", rangeStr: "^ 1.0.0-rc2", wantErr: true},
		{name: "OR admits second alternative", cliVersion: "v1.0.0-rc2", rangeStr: ">= v2.0.0 || >= v1.0.0-rc2"},
		{name: "OR rejects both alternatives", cliVersion: "v0.3.0-rc1", rangeStr: ">= v2.0.0 || >= v1.0.0-rc2", wantErr: true},
		{name: "AND admits prerelease in band", cliVersion: "v1.0.0-rc2", rangeStr: ">= v1.0.0-rc1 < v1.1.0"},
		{name: "hyphen range admits prerelease in band", cliVersion: "v1.2.0-rc1", rangeStr: "1.1.0 - 1.3.0"},
		{name: "hyphen range rejects prerelease below band", cliVersion: "v1.0.0-rc1", rangeStr: "1.1.0 - 1.3.0", wantErr: true},
		{name: "operator without space", cliVersion: "v1.0.0-rc2", rangeStr: ">=v0.3.0"},
		{name: "wildcard band admits prerelease", cliVersion: "v1.2.5-rc1", rangeStr: "1.2.x"},
		{name: "wildcard band rejects other minor", cliVersion: "v1.3.0-rc1", rangeStr: "1.2.x", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := Manifest{SchemaVersion: "1", CLICompatRange: tt.rangeStr, Catalog: []CatalogEntry{}}
			err := CheckCompatibility(m, tt.cliVersion)
			if tt.wantErr {
				var ce *CompatibilityError
				if !errors.As(err, &ce) {
					t.Fatalf("CheckCompatibility(%q, %q) error = %v, want *CompatibilityError", tt.cliVersion, tt.rangeStr, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("CheckCompatibility(%q, %q) error = %v, want nil", tt.cliVersion, tt.rangeStr, err)
			}
		})
	}
}

func TestCheckCompatibility_RejectsInvalidRange(t *testing.T) {
	m := Manifest{SchemaVersion: "1", CLICompatRange: ">= banana!", Catalog: []CatalogEntry{}}
	err := CheckCompatibility(m, "v0.3.0")
	var ce *CompatibilityError
	if !errors.As(err, &ce) {
		t.Fatalf("error type = %T, want *CompatibilityError", err)
	}
}

func TestCheckCompatibility_RejectsRangeParseErrors(t *testing.T) {
	for _, rangeStr := range []string{">= banana!", ">= 01.2.3", ">=", "||", "~>"} {
		m := Manifest{SchemaVersion: "1", CLICompatRange: rangeStr, Catalog: []CatalogEntry{}}
		err := CheckCompatibility(m, "v0.3.0")
		var ce *CompatibilityError
		if !errors.As(err, &ce) {
			t.Fatalf("range %q: error type = %T, want *CompatibilityError", rangeStr, err)
		}
	}
}

func TestCheckCompatibility_RejectsInvalidCliVersion(t *testing.T) {
	m := Manifest{SchemaVersion: "1", CLICompatRange: ">= v0.3.0", Catalog: []CatalogEntry{}}
	err := CheckCompatibility(m, "not-a-version")
	var ce *CompatibilityError
	if !errors.As(err, &ce) {
		t.Fatalf("error type = %T, want *CompatibilityError", err)
	}
}

func TestCheckCompatibility_DoesNotMutateManifest(t *testing.T) {
	m := Manifest{
		SchemaVersion:  "1",
		CLICompatRange: ">= v0.3.0",
		Binaries:       []string{"home/.local/bin/moonarch"},
		Catalog: []CatalogEntry{
			{Path: "home/.zshrc", Digest: "d", Mode: 0o644, Kind: "file"},
		},
	}
	before := m
	if err := CheckCompatibility(m, "v0.3.0"); err != nil {
		t.Fatalf("CheckCompatibility() error = %v", err)
	}
	if m.SchemaVersion != before.SchemaVersion || m.CLICompatRange != before.CLICompatRange {
		t.Fatalf("CheckCompatibility mutated manifest")
	}
	if len(m.Catalog) != len(before.Catalog) || m.Catalog[0] != before.Catalog[0] {
		t.Fatalf("CheckCompatibility mutated catalog")
	}
	if len(m.Binaries) != len(before.Binaries) || m.Binaries[0] != before.Binaries[0] {
		t.Fatalf("CheckCompatibility mutated binaries")
	}
}
