package installer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/MrUse77/dots-cli/pkg/installer/external"
	"github.com/MrUse77/dots-cli/pkg/installer/plan"
)

// fakeSeleneRunner records every captured command and answers each by name so
// tests can fake the release API and Selene's install.sh without network or
// process execution.
type fakeSeleneRunner struct {
	specs  []plan.CommandSpec
	onCall func(spec plan.CommandSpec, stdout, stderr io.Writer) error
}

func (f *fakeSeleneRunner) Capture(ctx context.Context, spec plan.CommandSpec) (stdout, stderr []byte, err error) {
	f.specs = append(f.specs, spec)
	var out, errBuf bytes.Buffer
	if f.onCall != nil {
		callErr := f.onCall(spec, &out, &errBuf)
		return out.Bytes(), errBuf.Bytes(), callErr
	}
	return nil, nil, nil
}

func seleneTestDest(t *testing.T) string {
	t.Helper()
	configHome := filepath.Join(t.TempDir(), "config")
	t.Setenv("XDG_CONFIG_HOME", configHome)
	return filepath.Join(configHome, "quickshell", "selene")
}

// TestSeleneInstallerRunsThroughExternalRunner proves the capturing boundary
// over the production external.Runner: the injected CommandFunc receives no
// stdin, its captured output comes back, and its exit cause is returned raw
// so their exit code and message surface verbatim.
func TestSeleneInstallerRunsThroughExternalRunner(t *testing.T) {
	var gotSpec plan.CommandSpec
	runner := external.NewRunner(func(_ context.Context, spec plan.CommandSpec, stdin io.Reader, stdout, stderr io.Writer) error {
		gotSpec = spec
		if stdin != nil {
			return errors.New("captured commands must run with no stdin")
		}
		stderr.Write([]byte("Selene: fallo propio\n"))
		return &exec.ExitError{}
	})
	out, errOut, err := runner.Capture(context.Background(), plan.CommandSpec{
		Name: "bash",
		Args: []string{"install.sh"},
		Env:  map[string]string{"SELENE_PREFIX": "/dest"},
	})
	if err == nil {
		t.Fatal("expected the command cause")
	}
	if _, ok := err.(*exec.ExitError); !ok {
		t.Fatalf("Capture must return the raw cause, got %T", err)
	}
	if string(errOut) != "Selene: fallo propio\n" || len(out) != 0 {
		t.Fatalf("captured output = %q / %q", out, errOut)
	}
	if gotSpec.Name != "bash" || gotSpec.Env["SELENE_PREFIX"] != "/dest" {
		t.Fatalf("captured spec = %#v", gotSpec)
	}
	failure := seleneScriptFailure(err, out, errOut)
	if !strings.Contains(failure.Error(), "Selene: fallo propio\n") {
		t.Fatalf("their message must pass through verbatim: %v", failure)
	}
}

// TestCaptureSurfacesExitCodeAndOutput runs the real process boundary through
// a helper process, following the fake-runner conventions of the external
// package.
func TestCaptureSurfacesExitCodeAndOutput(t *testing.T) {
	if testing.Short() {
		t.Skip("helper process")
	}
	runner := external.NewRunner(nil)
	out, errOut, err := runner.Capture(context.Background(), plan.CommandSpec{
		Name: os.Args[0],
		Args: []string{"-test.run=TestSeleneCaptureHelper", "--"},
		Env:  map[string]string{"SELENE_CAPTURE_HELPER": "1"},
	})
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 7 {
		t.Fatalf("Capture must surface the raw exit cause, got %v", err)
	}
	if string(errOut) != "Selene: fallo propio\n" {
		t.Fatalf("captured stderr = %q", errOut)
	}
	if len(out) != 0 {
		t.Fatalf("captured stdout = %q, want empty", out)
	}
	failure := seleneScriptFailure(err, out, errOut)
	if !strings.Contains(failure.Error(), "exit 7") {
		t.Fatalf("their exit code must surface: %v", failure)
	}
	if !strings.Contains(failure.Error(), "Selene: fallo propio\n") {
		t.Fatalf("their message must pass through verbatim: %v", failure)
	}
}

func TestSeleneCaptureHelper(t *testing.T) {
	if os.Getenv("SELENE_CAPTURE_HELPER") != "1" {
		return
	}
	fmt.Fprintln(os.Stderr, "Selene: fallo propio")
	os.Exit(7)
}

func specsNamed(specs []plan.CommandSpec, name string) []plan.CommandSpec {
	var matched []plan.CommandSpec
	for _, spec := range specs {
		if spec.Name == name {
			matched = append(matched, spec)
		}
	}
	return matched
}

func TestSeleneInstallerInstallsLatestRelease(t *testing.T) {
	dest := seleneTestDest(t)
	runner := &fakeSeleneRunner{}
	runner.onCall = func(spec plan.CommandSpec, stdout, stderr io.Writer) error {
		switch spec.Name {
		case "curl":
			stdout.Write([]byte(`{"tag_name":"v1.2.3","prerelease":false}`))
			return nil
		case "bash":
			// The marker is written by Selene's own install.sh, never by us.
			if err := os.MkdirAll(spec.Env["SELENE_PREFIX"], 0o755); err != nil {
				t.Fatal(err)
			}
			return os.WriteFile(
				filepath.Join(spec.Env["SELENE_PREFIX"], ".selene-install"),
				[]byte("name=selene\nversion=v1.2.3\ninstalled_at=2026-01-01T00:00:00Z\nowner=self\n"),
				0o644,
			)
		}
		return nil
	}

	outcome, err := NewSeleneInstaller(runner).Install(context.Background())
	if err != nil {
		t.Fatalf("Install() error = %v", err)
	}
	if outcome.State != SeleneInstalled {
		t.Fatalf("State = %q, want installed", outcome.State)
	}
	if outcome.Version != "v1.2.3" {
		t.Fatalf("Version = %q, want v1.2.3", outcome.Version)
	}
	if outcome.Destination != dest {
		t.Fatalf("Destination = %q, want %q", outcome.Destination, dest)
	}

	clones := specsNamed(runner.specs, "git")
	if len(clones) != 1 {
		t.Fatalf("git specs = %d, want 1", len(clones))
	}
	clone := clones[0]
	if !slices.Equal(clone.Args, []string{"clone", "--depth", "1", "--branch", "v1.2.3", "https://github.com/MrUse77/Selene-Shell", clone.Args[len(clone.Args)-1]}) {
		t.Fatalf("clone args = %v", clone.Args)
	}
	if clone.Args[len(clone.Args)-1] == "" || !filepath.IsAbs(clone.Args[len(clone.Args)-1]) {
		t.Fatalf("clone checkout dir = %q, want an absolute temporary checkout", clone.Args[len(clone.Args)-1])
	}
	checkouts := filepath.Dir(clone.Args[len(clone.Args)-1])

	scripts := specsNamed(runner.specs, "bash")
	if len(scripts) != 1 {
		t.Fatalf("bash specs = %d, want 1", len(scripts))
	}
	script := scripts[0]
	if !slices.Equal(script.Args, []string{"install.sh"}) {
		t.Fatalf("install.sh args = %v", script.Args)
	}
	if script.Dir == "" || filepath.Dir(script.Dir) != checkouts {
		t.Fatalf("install.sh Dir = %q, want inside the tag checkout %q", script.Dir, checkouts)
	}
	if script.Env["SELENE_PREFIX"] != dest {
		t.Fatalf("SELENE_PREFIX = %q, want %q", script.Env["SELENE_PREFIX"], dest)
	}
	if len(script.Env) != 1 {
		t.Fatalf("install.sh env = %v, want exactly SELENE_PREFIX (their installer takes nothing else)", script.Env)
	}
}

func TestSeleneInstallerRejectsPrereleaseOnlyLatestResponse(t *testing.T) {
	seleneTestDest(t)
	runner := &fakeSeleneRunner{}
	runner.onCall = func(spec plan.CommandSpec, stdout, stderr io.Writer) error {
		if spec.Name == "curl" {
			stdout.Write([]byte(`{"tag_name":"v2.0.0-rc1","prerelease":true}`))
			return nil
		}
		return errors.New("must not run after a prerelease-only latest response")
	}

	_, err := NewSeleneInstaller(runner).Install(context.Background())
	if err == nil {
		t.Fatal("expected a prerelease-only latest response to fail")
	}
	if !strings.Contains(err.Error(), "prerelease") {
		t.Fatalf("error must name the prerelease reason: %v", err)
	}
	if !strings.Contains(err.Error(), "a stable release is required") {
		t.Fatalf("error must require a stable release: %v", err)
	}
	if !strings.Contains(err.Error(), "https://api.github.com/repos/MrUse77/Selene-Shell/releases/latest") {
		t.Fatalf("error must name the API URL: %v", err)
	}
	if len(specsNamed(runner.specs, "bash")) != 0 {
		t.Fatal("install.sh must not run for a prerelease-only latest response")
	}
}

func TestSeleneInstallerFailsWhenReleaseAPINotReachable(t *testing.T) {
	seleneTestDest(t)
	runner := &fakeSeleneRunner{}
	runner.onCall = func(spec plan.CommandSpec, stdout, stderr io.Writer) error {
		return errors.New("connection refused")
	}

	_, err := NewSeleneInstaller(runner).Install(context.Background())
	if err == nil {
		t.Fatal("expected an unreachable release API to fail")
	}
	if !strings.Contains(err.Error(), "https://api.github.com/repos/MrUse77/Selene-Shell/releases/latest") {
		t.Fatalf("error must name the API URL: %v", err)
	}
	if !strings.Contains(err.Error(), "connection refused") {
		t.Fatalf("error must keep the transport reason: %v", err)
	}
	if len(specsNamed(runner.specs, "bash")) != 0 {
		t.Fatal("install.sh must not run without a resolved version")
	}
}

func TestSeleneInstallerSurfacesInstallScriptFailureVerbatim(t *testing.T) {
	seleneTestDest(t)
	runner := &fakeSeleneRunner{}
	runner.onCall = func(spec plan.CommandSpec, stdout, stderr io.Writer) error {
		switch spec.Name {
		case "curl":
			stdout.Write([]byte(`{"tag_name":"v1.2.3"}`))
			return nil
		case "bash":
			stderr.Write([]byte("Selene: quickshell no está instalado o es anterior a 0.3.2\n"))
			return &exec.ExitError{}
		}
		return nil
	}

	_, err := NewSeleneInstaller(runner).Install(context.Background())
	if err == nil {
		t.Fatal("expected the install.sh failure to fail the step")
	}
	if !strings.Contains(err.Error(), "Selene: quickshell no está instalado o es anterior a 0.3.2\n") {
		t.Fatalf("their diagnostic must pass through verbatim: %v", err)
	}
	if !strings.Contains(err.Error(), "Selene install.sh failed") {
		t.Fatalf("error must say which step failed: %v", err)
	}
}

func TestSeleneInstallerReportsMarkerVersion(t *testing.T) {
	seleneTestDest(t)
	runner := &fakeSeleneRunner{}
	runner.onCall = func(spec plan.CommandSpec, stdout, stderr io.Writer) error {
		if spec.Name == "curl" {
			stdout.Write([]byte(`{"tag_name":"v1.2.3"}`))
			return nil
		}
		if spec.Name != "bash" {
			return nil
		}
		if err := os.MkdirAll(spec.Env["SELENE_PREFIX"], 0o755); err != nil {
			t.Fatal(err)
		}
		return os.WriteFile(
			filepath.Join(spec.Env["SELENE_PREFIX"], ".selene-install"),
			[]byte("name=selene\nversion=v1.2.3\ninstalled_at=2026-01-01T00:00:00Z\nowner=self\n"),
			0o644,
		)
	}

	outcome, err := NewSeleneInstaller(runner).Install(context.Background())
	if err != nil {
		t.Fatalf("Install() error = %v", err)
	}
	if !outcome.MarkerPresent {
		t.Fatal("MarkerPresent = false, want true")
	}
	if outcome.MarkerVersion != "v1.2.3" {
		t.Fatalf("MarkerVersion = %q, want v1.2.3", outcome.MarkerVersion)
	}
	if outcome.MarkerNote != "" {
		t.Fatalf("MarkerNote = %q, want empty", outcome.MarkerNote)
	}
}

func TestSeleneInstallerWarnsButSucceedsWhenMarkerAbsent(t *testing.T) {
	seleneTestDest(t)
	runner := &fakeSeleneRunner{}
	runner.onCall = func(spec plan.CommandSpec, stdout, stderr io.Writer) error {
		if spec.Name == "curl" {
			stdout.Write([]byte(`{"tag_name":"v1.2.3"}`))
			return nil
		}
		if spec.Name != "bash" {
			return nil
		}
		// The tree is installed without a marker: the known upstream gap.
		return os.MkdirAll(spec.Env["SELENE_PREFIX"], 0o755)
	}

	outcome, err := NewSeleneInstaller(runner).Install(context.Background())
	if err != nil {
		t.Fatalf("a missing marker must not fail the install: %v", err)
	}
	if outcome.MarkerPresent {
		t.Fatal("MarkerPresent = true, want false")
	}
	if outcome.MarkerNote == "" {
		t.Fatal("a missing marker must be reported with the agreed warning")
	}
	if !strings.Contains(outcome.MarkerNote, "Selene's own updater") {
		t.Fatalf("warning must carry the agreed meaning: %q", outcome.MarkerNote)
	}
}

func TestSeleneInstallerReportsUnparseableMarkerWithoutRepairing(t *testing.T) {
	dest := seleneTestDest(t)
	markerPath := filepath.Join(dest, ".selene-install")
	if err := os.MkdirAll(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	corrupt := []byte("name=selene\nownerfoo=x\n")
	if err := os.WriteFile(markerPath, corrupt, 0o644); err != nil {
		t.Fatal(err)
	}
	runner := &fakeSeleneRunner{}
	runner.onCall = func(spec plan.CommandSpec, stdout, stderr io.Writer) error {
		if spec.Name == "curl" {
			stdout.Write([]byte(`{"tag_name":"v1.2.3"}`))
			return nil
		}
		return nil
	}

	outcome, err := NewSeleneInstaller(runner).Install(context.Background())
	if err != nil {
		t.Fatalf("an unparseable marker must not fail the install: %v", err)
	}
	if outcome.MarkerPresent {
		t.Fatal("an unparseable marker must not be treated as present")
	}
	if outcome.MarkerNote == "" || !strings.Contains(outcome.MarkerNote, "ownership marker") {
		t.Fatalf("an unparseable marker must be reported: %q", outcome.MarkerNote)
	}
	got, err := os.ReadFile(markerPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, corrupt) {
		t.Fatalf("marker was repaired: %q", got)
	}
}
