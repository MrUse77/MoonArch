package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/MrUse77/dots-cli/pkg/release"
	"github.com/spf13/cobra"
)

// configListRequest selects the output format of config list.
type configListRequest struct {
	JSON bool
}

// configLister is the optional capability behind `config list`. It is
// deliberately not part of configOperations: list is a read-only diagnostic
// that shares the same construction path but no stub has to grow a method it
// never exercises.
type configLister interface {
	List(context.Context, io.Writer, configListRequest) error
}

// configListArtifact is one retained artifact under paths.artifacts: its
// digest, whether it is complete (its manifest parses and every catalog
// entry verifies, the same bar rollback demands before reapplying it), and
// the tag only when the state's current/previous identities let the command
// associate it. A digest alone does not carry a tag, so an unassociated
// artifact reports no tag rather than inventing one.
type configListArtifact struct {
	Digest   string `json:"digest"`
	Complete bool   `json:"complete"`
	Tag      string `json:"tag,omitempty"`
}

// configListBackupRun is one retained installation run under backupRoot with
// the number of targets its inventory recorded.
type configListBackupRun struct {
	RunID   string `json:"run_id"`
	Entries int    `json:"entries"`
}

// configListProvenance is the provenance recorded in the current state: the
// version of the CLI and the source commit of the binary that executed the
// last completed operation. Fields stay empty when the state predates the
// provenance record.
type configListProvenance struct {
	CLIVersion string `json:"cli_version,omitempty"`
	CLICommit  string `json:"cli_commit,omitempty"`
}

// configListReport is everything `config list` answers: what the state
// recorded as installed (identities and provenance) and the local recovery
// sources (retained artifacts and backup runs). Artifacts and BackupRuns are
// always arrays, possibly empty: "no local recovery sources" is a fact the
// report carries, not an error.
type configListReport struct {
	Current        string                `json:"current"`
	CurrentDigest  string                `json:"current_digest,omitempty"`
	Previous       string                `json:"previous,omitempty"`
	PreviousDigest string                `json:"previous_digest,omitempty"`
	Provenance     configListProvenance  `json:"provenance"`
	Artifacts      []configListArtifact  `json:"artifacts"`
	BackupRuns     []configListBackupRun `json:"backup_runs"`
}

func newConfigListCommand(newOperations configOperationsFactory) *cobra.Command {
	command := &cobra.Command{
		Use:   "list",
		Short: "List the local recovery sources of the installed configuration",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			operations, err := configOperationsFor(cmd, newOperations)
			if err != nil {
				return err
			}
			lister, ok := operations.(configLister)
			if !ok {
				return errors.New("config list is unavailable")
			}
			asJSON, err := cmd.Flags().GetBool(jsonFlag)
			if err != nil {
				return err
			}
			return lister.List(cmd.Context(), cmd.OutOrStdout(), configListRequest{JSON: asJSON})
		},
	}
	command.Flags().Bool(jsonFlag, false, "Print machine-readable JSON")
	return command
}

// List implements the read-only inventory of local recovery sources. It
// mutates nothing and never fails because the machine has nothing retained:
// an empty source list is reported, exit code stays 0.
func (r *configRuntime) List(_ context.Context, out io.Writer, req configListRequest) error {
	if r.deps.initErr != nil {
		return r.deps.initErr
	}
	if r.deps.lock == nil {
		return errors.New("config lock is unavailable")
	}
	releaseLock, err := r.deps.lock.Acquire(r.deps.paths.lock)
	if err != nil {
		return err
	}
	defer releaseLock()

	readState := r.deps.readState
	if readState == nil {
		readState = release.ReadState
	}
	state, err := readState(r.deps.paths.state)
	if errors.Is(err, os.ErrNotExist) {
		state, err = &release.State{}, nil
	}
	if err != nil {
		return fmt.Errorf("read configuration state: %w", err)
	}
	if state == nil {
		state = &release.State{}
	}
	artifacts, err := listRetainedArtifacts(r.deps.paths.artifacts, state, r.deps.readManifest)
	if err != nil {
		return err
	}
	runs, err := listBackupRuns(r.deps.paths.backupRoot)
	if err != nil {
		return err
	}

	report := configListReport{
		Current:    "legacy/unknown",
		Provenance: configListProvenance{CLIVersion: state.CLIVersion, CLICommit: state.CLICommit},
		Artifacts:  artifacts,
		BackupRuns: make([]configListBackupRun, 0, len(runs)),
	}
	if state.Current != nil {
		report.Current = state.Current.Tag
		report.CurrentDigest = state.Current.Digest
	}
	if state.Previous != nil {
		report.Previous = state.Previous.Tag
		report.PreviousDigest = state.Previous.Digest
	}
	for _, run := range runs {
		report.BackupRuns = append(report.BackupRuns, configListBackupRun{RunID: run.ID, Entries: run.Targets})
	}

	if req.JSON {
		encoder := json.NewEncoder(out)
		encoder.SetEscapeHTML(false)
		return encoder.Encode(report)
	}
	return printConfigList(out, report)
}

func printConfigList(out io.Writer, report configListReport) error {
	fmt.Fprintf(out, "current: %s", report.Current)
	if report.CurrentDigest != "" {
		fmt.Fprintf(out, " (%s)", report.CurrentDigest)
	}
	fmt.Fprintln(out)
	if report.Previous != "" {
		fmt.Fprintf(out, "previous: %s (%s)\n", report.Previous, report.PreviousDigest)
	}
	if report.Provenance.CLIVersion != "" || report.Provenance.CLICommit != "" {
		version := report.Provenance.CLIVersion
		if version == "" {
			version = "unknown"
		}
		commit := report.Provenance.CLICommit
		if commit == "" {
			commit = "unknown"
		}
		fmt.Fprintf(out, "applied by: cli %s (commit %s)\n", version, commit)
	}
	if len(report.Artifacts) == 0 && len(report.BackupRuns) == 0 {
		fmt.Fprintln(out, "no local recovery sources")
		return nil
	}
	fmt.Fprintf(out, "retained artifacts:\n")
	for _, artifact := range report.Artifacts {
		if artifact.Complete {
			fmt.Fprintf(out, "  %s complete", artifact.Digest)
		} else {
			fmt.Fprintf(out, "  %s incomplete", artifact.Digest)
		}
		if artifact.Tag != "" {
			fmt.Fprintf(out, " (%s)", artifact.Tag)
		}
		fmt.Fprintln(out)
	}
	fmt.Fprintf(out, "backup runs:\n")
	for _, run := range report.BackupRuns {
		fmt.Fprintf(out, "  %s (%d entries)\n", run.RunID, run.Entries)
	}
	return nil
}

// listRetainedArtifacts enumerates the artifact directories under
// artifactsRoot and reports, per artifact, completeness and the tag the
// state associates. Completeness is the rollback bar: the manifest parses
// and verifyRetainedArtifact accepts every catalog entry, so "complete"
// means exactly "rollback can reapply this artifact". Read-only.
func listRetainedArtifacts(artifactsRoot string, state *release.State, readManifest func(string) (release.Manifest, error)) ([]configListArtifact, error) {
	entries, err := os.ReadDir(artifactsRoot)
	if errors.Is(err, os.ErrNotExist) {
		// An empty list, never nil: the JSON report promises an array.
		return []configListArtifact{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("scan retained artifacts: %w", err)
	}
	tags := map[string]string{}
	if state != nil {
		if state.Current != nil && state.Current.Digest != "" {
			tags[state.Current.Digest] = state.Current.Tag
		}
		if state.Previous != nil && state.Previous.Digest != "" {
			if _, taken := tags[state.Previous.Digest]; !taken {
				tags[state.Previous.Digest] = state.Previous.Tag
			}
		}
	}
	if readManifest == nil {
		readManifest = readConfigManifest
	}
	artifacts := make([]configListArtifact, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() || !validArtifactDigest(entry.Name()) {
			continue
		}
		artifact := configListArtifact{Digest: entry.Name()}
		if tag, ok := tags[artifact.Digest]; ok {
			artifact.Tag = tag
		}
		root := filepath.Join(artifactsRoot, artifact.Digest)
		if manifest, manifestErr := readManifest(filepath.Join(root, release.ManifestFilename)); manifestErr == nil {
			if verifyRetainedArtifact(root, manifest) == nil {
				artifact.Complete = true
			}
		}
		artifacts = append(artifacts, artifact)
	}
	return artifacts, nil
}
