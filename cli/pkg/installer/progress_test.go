package installer

import (
	"bytes"
	"context"
	"io"
	"os"
	"testing"

	"github.com/MrUse77/dots-cli/pkg/installer/plan"
	"github.com/MrUse77/dots-cli/pkg/installer/report"
)

// S7: one line when a phase starts and one when it ends, on the injected
// writer, in reviewed order.
func TestExecutor_ProgressLines_ManagedThenExternalSuccess(t *testing.T) {
	managed := &fakeManaged{report: &report.ExecutionReport{}}
	runner := &fakeRunner{}
	var buf bytes.Buffer
	executor := NewExecutor(managed, runner).WithProgress(&buf)

	actions := []plan.ExternalAction{
		{Description: "install packages: hyprland waybar", Command: plan.CommandSpec{Name: "paru"}, Order: 1},
		{Description: "enable systemd user units", Command: plan.CommandSpec{Name: "systemctl"}, Order: 2},
	}
	p, err := plan.NewInstallationPlanWithActions("run", []plan.Target{
		{Source: "src", Destination: "/dst", Kind: plan.CopyFile},
	}, actions)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := executor.Execute(context.Background(), p); err != nil {
		t.Fatalf("Execute error = %v", err)
	}

	want := "→ managed targets\n" +
		"✓ managed targets\n" +
		"→ [1/2] install packages: hyprland waybar\n" +
		"✓ [1/2] install packages\n" +
		"→ [2/2] enable systemd user units\n" +
		"✓ [2/2] enable systemd user units\n"
	if buf.String() != want {
		t.Fatalf("progress =\n%q\nwant\n%q", buf.String(), want)
	}
}

// S8: with no writer configured, nothing is printed — the executor must never
// fall back to os.Stdout or os.Stderr.
func TestExecutor_NoWriterPrintsNothing(t *testing.T) {
	stdoutR, stdoutW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stderrR, stderrW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	savedOut, savedErr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = stdoutW, stderrW
	defer func() {
		os.Stdout, os.Stderr = savedOut, savedErr
	}()

	managed := &fakeManaged{report: &report.ExecutionReport{}}
	runner := &fakeRunner{}
	executor := NewExecutor(managed, runner) // no WithProgress
	p, err := plan.NewInstallationPlanWithActions("run", []plan.Target{
		{Source: "src", Destination: "/dst", Kind: plan.CopyFile},
	}, []plan.ExternalAction{{Description: "only", Command: plan.CommandSpec{Name: "only"}, Order: 1}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := executor.Execute(context.Background(), p); err != nil {
		t.Fatalf("Execute error = %v", err)
	}

	os.Stdout, os.Stderr = savedOut, savedErr
	// Close the write ends so the reads below never block, then drain.
	stdoutW.Close()
	stderrW.Close()
	for name, r := range map[string]*os.File{"stdout": stdoutR, "stderr": stderrR} {
		out, _ := io.ReadAll(r)
		if len(out) != 0 {
			t.Errorf("%s received progress output: %q", name, string(out))
		}
		r.Close()
	}
}
