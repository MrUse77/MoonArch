// Selene installs the Selene shell (MrUse77/Selene-Shell) as a mandatory
// component of a MoonArch install. The shell tree is not part of the
// configs payload and is not a managed target: it is installed by running
// Selene's own install.sh from a checkout of its latest stable release tag,
// and its ownership marker (.selene-install) is written and interpreted by
// Selene alone. This file only resolves the version, runs their installer,
// and reads the marker back as a verbatim observation.
package installer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/MrUse77/dots-cli/pkg/installer/plan"
)

const (
	// SeleneRepoURL is the shell source repository agreed with the Selene
	// maintainers.
	SeleneRepoURL = "https://github.com/MrUse77/Selene-Shell"
	// SeleneAPIURL is the releases API endpoint used for version resolution.
	// It is deliberately not git ls-remote --tags: tag sorting cannot
	// distinguish a prerelease from a stable release, and selecting an rc is
	// a real failure mode.
	SeleneAPIURL = "https://api.github.com/repos/MrUse77/Selene-Shell/releases/latest"
	// seleneMarkerFile is the ownership marker Selene's own installer writes
	// next to the installed tree.
	seleneMarkerFile = ".selene-install"
)

// SeleneState is the install-flow state of the shell component step.
type SeleneState string

const (
	// SeleneInstalled means install.sh succeeded and the tree is in place.
	SeleneInstalled SeleneState = "installed"
	// SeleneFailed means the step failed and the install is not finished.
	SeleneFailed SeleneState = "failed"
	// SeleneSkipped means the flow did not reach the step.
	SeleneSkipped SeleneState = "skipped"
)

// SeleneOutcome is the typed result of the shell component step, including
// the read-only marker observations reported to the user.
type SeleneOutcome struct {
	State         SeleneState
	Destination   string
	Version       string // release tag installed, empty when not installed
	MarkerPresent bool   // the marker file was found and interpreted
	MarkerVersion string // version the marker declares, when parseable
	MarkerNote    string // warning or report for an absent/unparseable marker
	Note          string // reason when the step was skipped or failed
}

// SeleneRunner executes external commands capturing their output, so the
// release API response and install.sh diagnostics can be read back. It is
// satisfied by *external.Runner via its Capture method.
type SeleneRunner interface {
	Capture(ctx context.Context, spec plan.CommandSpec) (stdout, stderr []byte, err error)
}

// SeleneInstaller runs the mandatory shell component step.
type SeleneInstaller struct {
	runner SeleneRunner
}

// NewSeleneInstaller constructs the component over the supplied command
// boundary. Network access (the releases API) and the installer subprocess
// both go through it, so tests can fake both.
func NewSeleneInstaller(runner SeleneRunner) *SeleneInstaller {
	return &SeleneInstaller{runner: runner}
}

// SeleneDestination resolves the install destination the contract fixes:
// ${XDG_CONFIG_HOME:-$HOME/.config}/quickshell/selene. This is the same
// default their install.sh applies, but it is resolved here so SELENE_PREFIX
// can always be set explicitly and the marker can be checked at a known path.
func SeleneDestination() (string, error) {
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("resolver el destino de Selene: %w", err)
		}
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "quickshell", "selene"), nil
}

// Install resolves the latest stable Selene release, runs their install.sh
// from a checkout of that tag with SELENE_PREFIX set to the destination, and
// then observes the ownership marker. A marker failure never fails the
// install: it is reported (never repaired) and the install still succeeds.
func (i *SeleneInstaller) Install(ctx context.Context) (SeleneOutcome, error) {
	dest, err := SeleneDestination()
	if err != nil {
		return SeleneOutcome{}, err
	}
	tag, err := i.latestTag(ctx)
	if err != nil {
		return SeleneOutcome{}, err
	}
	if err := i.runInstallScript(ctx, tag, dest); err != nil {
		return SeleneOutcome{}, err
	}
	outcome := SeleneOutcome{State: SeleneInstalled, Destination: dest, Version: tag}
	verifySeleneMarker(dest, &outcome)
	return outcome, nil
}

// latestReleaseResponse is the part of the GitHub release JSON this step
// reads. A prerelease answer is rejected even though /releases/latest never
// returns one for a repository with stable releases: a response that
// declares a prerelease is never acceptable here.
type latestReleaseResponse struct {
	TagName    string `json:"tag_name"`
	Prerelease bool   `json:"prerelease"`
}

// latestTag queries /releases/latest and returns its tag. Every failure names
// the reason and the API URL.
func (i *SeleneInstaller) latestTag(ctx context.Context) (string, error) {
	stdout, _, err := i.runner.Capture(ctx, plan.CommandSpec{
		Name: "curl",
		Args: []string{"-fsSL", "--max-time", "30", SeleneAPIURL},
	})
	if err != nil {
		return "", fmt.Errorf("resolver la última release de Selene desde %s: %w", SeleneAPIURL, err)
	}
	var payload latestReleaseResponse
	if err := json.Unmarshal(stdout, &payload); err != nil {
		return "", fmt.Errorf("resolver la última release de Selene desde %s: la respuesta no es una release interpretable: %w", SeleneAPIURL, err)
	}
	if payload.Prerelease {
		return "", fmt.Errorf("resolver la última release de Selene desde %s: la respuesta declara una prerelease (%s) y se exige una release estable", SeleneAPIURL, payload.TagName)
	}
	if payload.TagName == "" {
		return "", fmt.Errorf("resolver la última release de Selene desde %s: la respuesta no declara tag_name (no hay release estable publicada)", SeleneAPIURL)
	}
	return payload.TagName, nil
}

// runInstallScript clones the release tag and runs Selene's own install.sh
// non-interactively from the checkout, with SELENE_PREFIX pointing at the
// resolved destination. Nothing else is configured: preconditions (quickshell
// >= 0.3.2, flock) are enforced by their script and their diagnostics pass
// through unchanged.
func (i *SeleneInstaller) runInstallScript(ctx context.Context, tag, dest string) error {
	checkout, err := os.MkdirTemp("", "selene-shell-")
	if err != nil {
		return fmt.Errorf("preparar el checkout temporal de Selene-Shell: %w", err)
	}
	defer os.RemoveAll(checkout)
	if _, _, err := i.runner.Capture(ctx, plan.CommandSpec{
		Name: "git",
		Args: []string{"clone", "--depth", "1", "--branch", tag, SeleneRepoURL, checkout},
	}); err != nil {
		return fmt.Errorf("clonar %s en el tag %s: %w", SeleneRepoURL, tag, err)
	}
	stdout, stderr, err := i.runner.Capture(ctx, plan.CommandSpec{
		Name: "bash",
		Args: []string{"install.sh"},
		Dir:  checkout,
		Env:  map[string]string{"SELENE_PREFIX": dest},
	})
	if err != nil {
		return seleneScriptFailure(err, stdout, stderr)
	}
	return nil
}

// seleneScriptFailure surfaces their exit code and message verbatim on
// failure: their output is never rephrased or swallowed.
func seleneScriptFailure(cause error, stdout, stderr []byte) error {
	var b strings.Builder
	b.WriteString("install.sh de Selene falló")
	if code, ok := seleneExitCode(cause); ok {
		fmt.Fprintf(&b, " con exit %d", code)
	}
	b.WriteString("; su mensaje, sin modificar:")
	if len(stderr) > 0 {
		b.WriteString("\n")
		b.Write(stderr)
	}
	if len(stdout) > 0 {
		b.WriteString("\n[salida estándar]\n")
		b.Write(stdout)
	}
	if len(stderr) == 0 && len(stdout) == 0 {
		fmt.Fprintf(&b, "\n%v", cause)
	}
	return errors.New(b.String())
}

func seleneExitCode(err error) (int, bool) {
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode(), true
	}
	return 0, false
}

// verifySeleneMarker reads the ownership marker next to the installed tree as
// a pure observation. We never write the marker: their installer does. A
// missing marker is the known upstream gap and only warns; an unparseable
// marker is reported and never repaired.
func verifySeleneMarker(dest string, outcome *SeleneOutcome) {
	data, err := os.ReadFile(filepath.Join(dest, seleneMarkerFile))
	if errors.Is(err, fs.ErrNotExist) {
		outcome.MarkerNote = "el árbol instalado no declara el marcador de dueñez .selene-install: la versión instalada de la shell es anterior al marcador de dueñez y el actualizador propio de Selene no la actualizará hasta que publiquen una versión que lo escriba"
		return
	}
	if err != nil {
		outcome.MarkerNote = fmt.Sprintf("no se pudo leer el marcador de dueñez %s: %v", seleneMarkerFile, err)
		return
	}
	version, ok := seleneMarkerVersion(data)
	if !ok {
		outcome.MarkerNote = "el marcador de dueñez .selene-install no se puede interpretar; se reporta tal cual y no se repara"
		return
	}
	outcome.MarkerPresent = true
	outcome.MarkerVersion = version
}

// seleneMarkerVersion reads the version the marker declares. The format
// agreed with the Selene maintainers is exactly four lines; this is a
// lenient, read-only observation of the name and version keys.
func seleneMarkerVersion(data []byte) (string, bool) {
	var hasName, hasVersion bool
	version := ""
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSuffix(line, "\r")
		switch {
		case line == "name=selene":
			hasName = true
		case strings.HasPrefix(line, "version="):
			version = strings.TrimPrefix(line, "version=")
			hasVersion = version != ""
		}
	}
	if !hasName || !hasVersion {
		return "", false
	}
	return version, true
}
