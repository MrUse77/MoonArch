package installer

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"sync"
)

// The package's output seam. Every user-facing progress line printed by the
// legacy direct-print helpers goes through progressf. With no swap active the
// lines go to the current os.Stdout, exactly as fmt.Println did; SetOutput
// redirects them and SetOutput(nil) silences every line, the same contract
// the executor's progressReporter applies to the writer injected at its
// construction site. Wiring the CLI's writer through SetOutput is a
// follow-up owned by cli/cmd.
var (
	outputMu        sync.RWMutex
	progressOut     io.Writer      // nil unless swapped
	progressSwapped bool           // true once SetOutput ran
	commandRun      commandRunFunc = execCommandSpec
)

// commandRunFunc executes one external command for the legacy helpers.
type commandRunFunc func(spec commandSpec) error

// commandSpec describes one external command execution.
type commandSpec struct {
	Name  string
	Args  []string
	Dir   string
	Stdin io.Reader
}

// SetOutput redirects the package's user-facing progress output to w and
// returns a restore function that puts back the previous writer. The default
// writer is the current os.Stdout; a nil writer silences the output.
// Callers must invoke the restore function (typically with defer) so the
// swap never leaks, and a swap window must not overlap another one: tests
// therefore never combine SetOutput with t.Parallel.
func SetOutput(w io.Writer) (restore func()) {
	outputMu.Lock()
	defer outputMu.Unlock()
	prev, prevSwapped := progressOut, progressSwapped
	progressOut, progressSwapped = w, true
	return func() {
		outputMu.Lock()
		defer outputMu.Unlock()
		progressOut, progressSwapped = prev, prevSwapped
	}
}

// setCommandRunner swaps the boundary the legacy helpers use to execute
// external commands and returns a restore function. It exists so tests can
// drive the helpers end to end without executing system commands; production
// code never calls it.
func setCommandRunner(run commandRunFunc) (restore func()) {
	outputMu.Lock()
	defer outputMu.Unlock()
	prev := commandRun
	commandRun = run
	return func() {
		outputMu.Lock()
		defer outputMu.Unlock()
		commandRun = prev
	}
}

// progressf writes one user-facing progress line. Without an active swap it
// writes to the current os.Stdout; it never touches os.Stderr directly.
func progressf(format string, args ...any) {
	outputMu.RLock()
	w, swapped := progressOut, progressSwapped
	outputMu.RUnlock()
	if !swapped {
		w = os.Stdout
	}
	if w == nil {
		return
	}
	fmt.Fprintf(w, format+"\n", args...)
}

// execCommandSpec is the production command boundary. It redirects I/O to the
// current terminal, which is critical for interactive prompts in pacman,
// paru, etc.
func execCommandSpec(spec commandSpec) error {
	cmd := exec.Command(spec.Name, spec.Args...)
	cmd.Dir = spec.Dir
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if spec.Stdin != nil {
		cmd.Stdin = spec.Stdin
	}
	return cmd.Run()
}

// runCommand runs a command on the current command boundary with the
// terminal's stdio.
func runCommand(name string, args ...string) error {
	return commandRun(commandSpec{Name: name, Args: args, Stdin: os.Stdin})
}
