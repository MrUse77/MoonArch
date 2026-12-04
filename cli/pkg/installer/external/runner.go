// Package external executes structured external installer actions.
package external

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"sort"
	"strings"

	"github.com/MrUse77/dots-cli/pkg/installer/plan"
	"github.com/MrUse77/dots-cli/pkg/installer/report"
)

// CommandFunc is the process boundary used by Runner. It is injectable for tests.
type CommandFunc func(context.Context, plan.CommandSpec, io.Reader, io.Writer, io.Writer) error

// CommandRunner executes reviewed external actions.
type CommandRunner interface {
	Run(context.Context, plan.ExternalAction) error
}

// Runner executes commands without invoking a shell.
type Runner struct {
	stdin   io.Reader
	stdout  io.Writer
	stderr  io.Writer
	command CommandFunc
}

// NewRunner constructs a runner. A nil command uses os/exec and the process stdio.
func NewRunner(command CommandFunc) *Runner {
	return &Runner{stdin: os.Stdin, stdout: os.Stdout, stderr: os.Stderr, command: command}
}

// WithStdio configures the streams forwarded to subsequently executed commands.
func (r *Runner) WithStdio(stdin io.Reader, stdout, stderr io.Writer) *Runner {
	r.stdin, r.stdout, r.stderr = stdin, stdout, stderr
	return r
}

// execCommandFunc is the default process boundary: no shell is ever
// constructed.
func execCommandFunc(ctx context.Context, spec plan.CommandSpec, stdin io.Reader, stdout, stderr io.Writer) error {
	cmd := exec.CommandContext(ctx, spec.Name, spec.Args...)
	cmd.Dir = spec.Dir
	cmd.Env = mergedEnvironment(spec.Env)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, stderr
	return cmd.Run()
}

func (r *Runner) commandFunc() CommandFunc {
	if r.command != nil {
		return r.command
	}
	return execCommandFunc
}

func (r *Runner) Run(ctx context.Context, action plan.ExternalAction) error {
	command := r.commandFunc()
	if err := command(ctx, action.Command, r.stdin, r.stdout, r.stderr); err != nil {
		return &report.ExternalActionError{Action: action, Cause: err}
	}
	return nil
}

// Capture runs the command and returns its stdout and stderr captured to
// memory instead of forwarding the runner's configured streams. The command
// runs with no stdin, so interactive prompts cannot consume the caller's
// input. The returned error is the command's cause (for example
// *exec.ExitError), not the wrapped ExternalActionError. Capture swaps the
// runner's stream configuration for the duration of the call, so a runner
// must not be used concurrently while Capture is in flight.
func (r *Runner) Capture(ctx context.Context, spec plan.CommandSpec) (stdout, stderr []byte, err error) {
	outBuf := &bytes.Buffer{}
	errBuf := &bytes.Buffer{}
	savedStdin, savedStdout, savedStderr := r.stdin, r.stdout, r.stderr
	r.stdin, r.stdout, r.stderr = nil, io.Writer(outBuf), io.Writer(errBuf)
	defer func() { r.stdin, r.stdout, r.stderr = savedStdin, savedStdout, savedStderr }()
	if runErr := r.Run(ctx, plan.ExternalAction{Description: "captured command", Command: spec}); runErr != nil {
		var actionErr *report.ExternalActionError
		if errors.As(runErr, &actionErr) {
			return outBuf.Bytes(), errBuf.Bytes(), actionErr.Cause
		}
		return outBuf.Bytes(), errBuf.Bytes(), runErr
	}
	return outBuf.Bytes(), errBuf.Bytes(), nil
}

func mergedEnvironment(overrides map[string]string) []string {
	values := make(map[string]string, len(overrides))
	for _, entry := range os.Environ() {
		key, value, ok := strings.Cut(entry, "=")
		if ok {
			values[key] = value
		}
	}
	for key, value := range overrides {
		values[key] = value
	}
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	env := make([]string, 0, len(keys))
	for _, key := range keys {
		env = append(env, key+"="+values[key])
	}
	return env
}

// RunAll executes actions in their supplied reviewed order and stops at the first failure.
func (r *Runner) RunAll(ctx context.Context, actions []plan.ExternalAction) error {
	for _, action := range actions {
		if err := r.Run(ctx, action); err != nil {
			return err
		}
	}
	return nil
}
