package release

import "testing"

// The declaration is pinned here: one single set in pkg/release, everything
// else derives from it.
func TestUserOwnedArtifactPathsDeclaration(t *testing.T) {
	want := []string{
		"home/.config/moonarch/settings.toml",
		"home/.config/quickshell/selene/shell.json",
		"home/.zshrc.local",
	}
	got := UserOwnedArtifactPaths()
	if len(got) != len(want) {
		t.Fatalf("UserOwnedArtifactPaths() = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("UserOwnedArtifactPaths()[%d] = %q, want %q", i, got[i], want[i])
		}
	}
	// Mutating the copy must not touch the declaration.
	got[0] = "tampered"
	if UserOwnedArtifactPaths()[0] != want[0] {
		t.Fatal("UserOwnedArtifactPaths() leaked the declaration slice")
	}
}

func TestIsUserOwnedArtifactPath(t *testing.T) {
	cases := []struct {
		path string
		want bool
	}{
		{"home/.config/moonarch/settings.toml", true},
		{"home/.config/quickshell/selene/shell.json", true},
		{"home/.zshrc.local", true},
		{"home/.config/quickshell/selene/shell.qml", false},
		{"home/.config/moonarch/settings.toml.bak", false},
		{"home/.zshrc", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := IsUserOwnedArtifactPath(tc.path); got != tc.want {
			t.Errorf("IsUserOwnedArtifactPath(%q) = %v, want %v", tc.path, got, tc.want)
		}
	}
}

func TestPruneRelPaths(t *testing.T) {
	cases := []struct {
		root string
		want []string
	}{
		{"home/.config/moonarch", []string{"settings.toml"}},
		{"home/.config/quickshell", []string{"selene/shell.json"}},
		{"home", []string{".config/moonarch/settings.toml", ".config/quickshell/selene/shell.json", ".zshrc.local"}},
		{"home/.config/quickshell/selene", []string{"shell.json"}},
		{"home/.zshrc", nil},
		{"home/.config/quickshell/selene/Modules", nil},
	}
	for _, tc := range cases {
		got := PruneRelPaths(tc.root)
		if len(got) != len(tc.want) {
			t.Fatalf("PruneRelPaths(%q) = %v, want %v", tc.root, got, tc.want)
		}
		for i := range tc.want {
			if got[i] != tc.want[i] {
				t.Fatalf("PruneRelPaths(%q)[%d] = %q, want %q", tc.root, i, got[i], tc.want[i])
			}
		}
	}
}

func TestUserOwnedDisplayPaths(t *testing.T) {
	got := UserOwnedDisplayPaths()
	want := []string{
		"~/.config/moonarch/settings.toml",
		"~/.config/quickshell/selene/shell.json",
		"~/.zshrc.local",
	}
	if len(got) != len(want) {
		t.Fatalf("UserOwnedDisplayPaths() = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("UserOwnedDisplayPaths()[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}
