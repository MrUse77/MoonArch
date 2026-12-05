package installer

import (
	"fmt"
	"io"
	"strings"
)

// progressReporter emits one line per execution phase boundary to the writer
// configured at the executor construction site. It never touches
// os.Stdout or os.Stderr directly: with no writer configured nothing is
// emitted, so a bytes.Buffer at the construction site captures every line in
// tests.
type progressReporter struct {
	w io.Writer
}

func newProgressReporter(w io.Writer) progressReporter { return progressReporter{w: w} }

// managedStart marks the managed transaction phase as running.
func (r progressReporter) managedStart() { r.emit("→ managed targets") }

// managedEnd marks the managed transaction phase as completed.
func (r progressReporter) managedEnd() { r.emit("✓ managed targets") }

// managedFail closes the managed phase line on failure with the cause.
func (r progressReporter) managedFail(cause string) {
	r.emit("✗ managed targets: " + cause)
}

// externalStart marks external action i of total as running. The label is the
// action's Description in full.
func (r progressReporter) externalStart(i, total int, description string) {
	r.emit(fmt.Sprintf("→ [%d/%d] %s", i, total, description))
}

// externalEnd marks external action i of total as completed. The line keeps
// only the headline of the description (the text before the first ": "
// separator), e.g. "✓ [1/4] install packages" for a start line
// "→ [1/4] install packages: hyprland waybar".
func (r progressReporter) externalEnd(i, total int, description string) {
	r.emit(fmt.Sprintf("✓ [%d/%d] %s", i, total, shortLabel(description)))
}

// externalFail marks external action i of total as failed with the cause.
func (r progressReporter) externalFail(i, total int, description, cause string) {
	r.emit(fmt.Sprintf("✗ [%d/%d] %s: %s", i, total, description, cause))
}

// shortLabel trims an action description to its headline: the text before the
// first ": " separator, or the whole description when it has none.
func shortLabel(description string) string {
	if head, _, found := strings.Cut(description, ": "); found {
		return head
	}
	return description
}

// emit writes one progress line. A nil writer silences every line.
func (r progressReporter) emit(line string) {
	if r.w == nil {
		return
	}
	fmt.Fprintln(r.w, line)
}
