package cmd

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/MrUse77/dots-cli/pkg/installer/plan"
	"github.com/MrUse77/dots-cli/pkg/installer/report"
	"github.com/MrUse77/dots-cli/pkg/installer/transaction"
	"github.com/MrUse77/dots-cli/pkg/release"
)

type configPaths struct {
	home         string
	dataRoot     string
	stateRoot    string
	lock         string
	journal      string
	state        string
	backupRoot   string
	artifacts    string
	themeCurrent string
}

type configLock interface {
	Acquire(path string) (release func(), err error)
}

type configJournal interface {
	Recovery() (release.JournalOutcome, []release.JournalRecord, error)
	Append(release.JournalRecord) error
}

type configRuntimeDependencies struct {
	initErr            error
	paths              configPaths
	lock               configLock
	journal            configJournal
	resolver           release.Resolver
	admitter           release.Admitter
	cache              release.Cache
	readManifest       func(string) (release.Manifest, error)
	checkCompatibility func(release.Manifest, string) error
	dependencyProbe    release.DependencyProbe
	cliVersion         string
	cliCommit          string
	acquireArtifact    func(context.Context, string) (acquiredConfigArtifact, error)
	readState          func(string) (*release.State, error)
	loadBaseline       func(*release.State) (configBaseline, map[string]struct{}, error)
	buildPlan          func(string, string, release.Manifest, configBaseline, plan.StateReader) (plan.InstallationPlan, []string, error)
	prepareTheme       func(string, []string, string) (configThemeMutation, error)
	newTransaction     func(plan.InstallationPlan) configManagedTransaction
	stateReader        plan.StateReader
	writeState         func(*release.State) error
	recoverJournal     func() error
	now                func() time.Time
	// cmd-side kept-inventory writer; a dependency so tests can fail it.
	persistRunInventory func(string, *transaction.Inventory) error
}

type configRuntime struct {
	deps configRuntimeDependencies
}

type configAcquisitionDependencies struct {
	dataRoot           string
	resolver           release.Resolver
	admitter           release.Admitter
	cache              release.Cache
	readManifest       func(string) (release.Manifest, error)
	checkCompatibility func(release.Manifest, string) error
	dependencyProbe    release.DependencyProbe
	cliVersion         string
}

type acquiredConfigArtifact struct {
	Identity release.Identity
	Root     string
	Manifest release.Manifest
}

type configBaseline map[string]plan.PreState

var errDriftAuthorizationRequired = errors.New("configuration drift requires evidence-bound authorization")

// keptInventoryState marks an inventory entry whose destination the user
// declared kept with --keep: the transaction never touched it, no backup was
// taken, and no installed identity is recorded for it. It is deliberately
// outside the transaction package's own vocabulary: recovery must never
// reverse a kept target, and the durable kept entries are written only after
// the journal's committed record, so an uncommitted-tail recovery (the only
// reader that would otherwise hit an unknown state) never sees one.
const keptInventoryState = transaction.InventoryEntryState("kept")

// configKeptTargets carries the user-declared kept exceptions of one apply
// through the mutation flow: the per-target journal event, the post-commit
// inventory entries, and the durable writer that records them.
type configKeptTargets struct {
	targets []plan.Target
	// persistInventory durably rewrites the run's retained inventory from the
	// in-memory value. It is also used before any mutation to bootstrap the
	// recovery boundary of a run whose executed plan has no targets left
	// (everything kept): such a transaction never writes the file itself.
	persistInventory func(*transaction.Inventory) error
}

// unverifiableTreeNote is the note attached to the preflight observation for a
// user-owned tree whose recorded legacy identity cannot be attributed without
// the retained artifact. It promises only an exit the flag actually provides:
// --authorize-drift mints and verifies a token over this exact observation.
const unverifiableTreeNote = "the retained artifact of the recorded run is not available; the recorded basis includes the user-owned file, so this change cannot be attributed; --authorize-drift accepts the current state"

type configPreflightResult struct {
	Observations []release.EvidenceObservation
	Token        string
}

// configComponentDeclared is what the applied edition declared for one
// component: the tag and commit pinned in the release manifest.
type configComponentDeclared struct {
	Tag    string `json:"tag"`
	Commit string `json:"commit,omitempty"`
}

// configComponentStatus reports one declared component as two separate facts:
// what the edition declared (declared) and what the machine's tree actually
// contains (observed, from the tree's VERSION file). The declaration of the
// component and the ownership of its tree are distinct facts and are reported
// separately (spec odd/tasks/component-declaration-1.0.md, S3/S5). Divergence
// between declared and observed is reported, never treated as an error: the
// component's tag may legitimately run ahead of or behind the edition's pin.
type configComponentStatus struct {
	Name       string                   `json:"name"`
	Path       string                   `json:"path"`
	Declared   *configComponentDeclared `json:"declared"`
	Present    bool                     `json:"present"`
	Observed   string                   `json:"observed,omitempty"`
	Ownership  string                   `json:"ownership,omitempty"`
	Divergence string                   `json:"divergence,omitempty"`
	Note       string                   `json:"note,omitempty"`

	// presenceUnknown records that the tree's stat failed with something
	// other than not-exist, so neither presence nor ownership was observed.
	// It is deliberately unexported: the JSON report must not claim an
	// ownership it could not read, and the text renderer turns it into the
	// `ownership unknown` wording.
	presenceUnknown bool
}

type configStatusReport struct {
	Current        string                  `json:"current"`
	CurrentDigest  string                  `json:"current_digest,omitempty"`
	Previous       string                  `json:"previous,omitempty"`
	PreviousDigest string                  `json:"previous_digest,omitempty"`
	RetentionCount int                     `json:"retention_count"`
	OrphanCount    int                     `json:"orphan_count"`
	Journal        string                  `json:"journal"`
	UserOwned      []string                `json:"user_owned"`
	Components     []configComponentStatus `json:"components,omitempty"`
	KeptExceptions []configKeptException   `json:"kept_exceptions,omitempty"`
	// set when the kept exceptions degrade to none, never an error.
	KeptExceptionsNote string `json:"kept_exceptions_note,omitempty"`
}

// configKeptException is one destination the user declared kept with --keep
// when the current edition was applied. It is an exception of the applied
// edition, not a persistent property of the machine: a later apply replaces
// the whole set.
type configKeptException struct {
	Path string `json:"path"`
}

// keptConfigExceptions reads the kept exceptions of the current edition out
// of the inventory of the last completed run. They are reported only while
// that run's provenance matches the current identity: once another edition is
// applied, the new run's inventory owns the audit trail and the old
// exceptions stop being reported. A state without a completed run (legacy or
// unknown) has no auditable exceptions and reports none.
func keptConfigExceptions(deps configRuntimeDependencies, state *release.State) ([]configKeptException, error) {
	if state == nil || state.Current == nil || state.LastCompletedRunID == "" || deps.paths.backupRoot == "" {
		return nil, nil
	}
	inventory, err := loadInventory(deps.paths.backupRoot, state.LastCompletedRunID)
	if err != nil {
		return nil, err
	}
	if inventory.ReleaseProvenance == nil ||
		inventory.ReleaseProvenance.Tag != state.Current.Tag ||
		inventory.ReleaseProvenance.Digest != state.Current.Digest {
		return nil, nil
	}
	var kept []configKeptException
	for _, entry := range inventory.Entries {
		if entry.State == keptInventoryState {
			kept = append(kept, configKeptException{Path: entry.Target.Destination})
		}
	}
	return kept, nil
}

type configDiscoverer struct {
	targets []plan.Target
}

type configManagedTransaction interface {
	Prepare() error
	Commit() error
	Rollback() error
	Inventory() *transaction.Inventory
	AcceptObservedStates() error
}

type configThemeMutation interface {
	Commit() error
	Rollback() error
}

type configMutationDependencies struct {
	journal     configJournal
	transaction configManagedTransaction
	theme       configThemeMutation
	preflight   func() error
	writeState  func(*release.State) error
	now         func() time.Time
	cliVersion  string
	cliCommit   string
	kept        *configKeptTargets
	out         io.Writer
}

type configRecoveryDependencies struct {
	journal          configJournal
	statePath        string
	loadInventory    func(string) (*transaction.Inventory, error)
	recoverInventory func(*transaction.Inventory) error
	readState        func(string) (*release.State, error)
	writeState       func(*release.State) error
	now              func() time.Time
}

func (d configDiscoverer) Discover(string, string, plan.Options) ([]plan.Target, error) {
	return append([]plan.Target(nil), d.targets...), nil
}

func newConfigRuntime(deps configRuntimeDependencies) *configRuntime {
	return &configRuntime{deps: deps}
}

func defaultConfigPaths() (configPaths, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return configPaths{}, fmt.Errorf("resolve home directory: %w", err)
	}
	dataHome := os.Getenv("XDG_DATA_HOME")
	if dataHome == "" {
		dataHome = filepath.Join(home, ".local", "share")
	}
	stateHome := os.Getenv("XDG_STATE_HOME")
	if stateHome == "" {
		stateHome = filepath.Join(home, ".local", "state")
	}
	dataRoot := filepath.Join(dataHome, "moonarch")
	stateRoot := filepath.Join(stateHome, "moonarch")
	return configPaths{
		home:         home,
		dataRoot:     dataRoot,
		stateRoot:    stateRoot,
		lock:         filepath.Join(stateRoot, "lock"),
		journal:      filepath.Join(stateRoot, "journal.ndjson"),
		state:        filepath.Join(stateRoot, "state.json"),
		backupRoot:   filepath.Join(home, ".dots-backups"),
		artifacts:    filepath.Join(dataRoot, "artifacts"),
		themeCurrent: filepath.Join(home, ".local", "share", "moonarch", "themes", "current"),
	}, nil
}

func acquireConfigArtifact(ctx context.Context, tag string, deps configAcquisitionDependencies) (acquiredConfigArtifact, error) {
	if deps.resolver == nil {
		return acquiredConfigArtifact{}, errors.New("config artifact resolver is unavailable")
	}
	artifact, err := deps.resolver.Resolve(ctx, tag)
	if err != nil {
		return acquiredConfigArtifact{}, fmt.Errorf("resolve configuration release: %w", err)
	}
	if artifact.Tag != tag {
		return acquiredConfigArtifact{}, fmt.Errorf("resolved tag %q does not match requested exact tag %q", artifact.Tag, tag)
	}
	if deps.admitter == nil || deps.cache == nil {
		return acquiredConfigArtifact{}, errors.New("config artifact admission is unavailable")
	}
	if err := deps.admitter.Admit(artifact.ArchivePath, artifact.Digest); err != nil {
		return acquiredConfigArtifact{}, fmt.Errorf("admit configuration release: %w", err)
	}

	stagingRoot := filepath.Join(deps.dataRoot, "staging", artifact.Digest)
	readManifest := deps.readManifest
	if readManifest == nil {
		readManifest = readConfigManifest
	}
	manifest, err := readManifest(filepath.Join(stagingRoot, release.ManifestFilename))
	if err != nil {
		return acquiredConfigArtifact{}, fmt.Errorf("read admitted manifest: %w", err)
	}
	checkCompatibility := deps.checkCompatibility
	if checkCompatibility == nil {
		checkCompatibility = release.CheckCompatibility
	}
	if err := checkCompatibility(manifest, deps.cliVersion); err != nil {
		return acquiredConfigArtifact{}, err
	}
	if len(manifest.DependencyDecls) != 0 && deps.dependencyProbe == nil {
		return acquiredConfigArtifact{}, errors.New("declared dependency probe is unavailable")
	}
	if err := release.CheckDependencies(ctx, deps.dependencyProbe, manifest.DependencyDecls); err != nil {
		return acquiredConfigArtifact{}, err
	}
	if err := deps.cache.Promote(stagingRoot, artifact.Digest); err != nil {
		return acquiredConfigArtifact{}, fmt.Errorf("promote configuration artifact: %w", err)
	}
	root, err := deps.cache.Lookup(artifact.Digest)
	if err != nil {
		return acquiredConfigArtifact{}, fmt.Errorf("lookup promoted configuration artifact: %w", err)
	}
	return acquiredConfigArtifact{
		Identity: release.Identity{Tag: artifact.Tag, Digest: artifact.Digest},
		Root:     root,
		Manifest: manifest,
	}, nil
}

func readConfigManifest(path string) (release.Manifest, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return release.Manifest{}, err
	}
	return release.ParseManifest(data)
}

func buildConfigPlan(artifactRoot, home string, manifest release.Manifest, baseline configBaseline, reader plan.StateReader) (plan.InstallationPlan, []string, error) {
	if reader == nil {
		reader = plan.DefaultStateReader()
	}
	targets, bundles, err := discoverConfigTargets(artifactRoot, home, manifest)
	if err != nil {
		return plan.InstallationPlan{}, nil, err
	}
	if pruned := plan.PrunePathsByDestination(targets); len(pruned) != 0 {
		reader = plan.PruneStateReader(reader, pruned)
	}
	userOwnedDestinations := userOwnedConfigDestinations(home)
	themeCurrent := filepath.Join(home, ".local", "share", "moonarch", "themes", "current")
	desired := make(map[string]struct{}, len(targets))
	desiredKinds := make(map[string]plan.MutationKind, len(targets))
	for i := range targets {
		destination := filepath.Clean(targets[i].Destination)
		targets[i].Destination = destination
		desired[destination] = struct{}{}
		desiredKinds[destination] = targets[i].Kind
		targets[i].PreState = resolveConfigPreState(destination, baseline, reader)
	}
	for destination, expected := range baseline {
		destination = filepath.Clean(destination)
		if destination == themeCurrent {
			continue
		}
		if !pathWithin(home, destination) {
			return plan.InstallationPlan{}, nil, fmt.Errorf("baseline destination %q escapes home %q", destination, home)
		}
		if _, ok := desired[destination]; ok {
			continue
		}
		if baselineCoveredByDesired(destination, desiredKinds) {
			continue
		}
		if destinationCoversUserOwnedPath(destination, userOwnedDestinations) {
			// The edition never manages user-owned content out of existence:
			// removing a tree that holds (or is) a user-owned path would
			// delete the user's bytes.
			continue
		}
		targets = append(targets, plan.Target{
			Destination: destination,
			Kind:        plan.Remove,
			PreState:    expected,
		})
	}

	planner := plan.New(plan.WithDiscoverer(configDiscoverer{targets: targets}))
	configPlan, err := planner.Build(artifactRoot, home, plan.Options{})
	if err != nil {
		return plan.InstallationPlan{}, nil, err
	}
	if err := validateConfigPlan(configPlan); err != nil {
		return plan.InstallationPlan{}, nil, err
	}
	return configPlan, bundles, nil
}

// userOwnedConfigDestinations maps the artifact-relative user-owned
// declaration to absolute destinations under the given home.
func userOwnedConfigDestinations(home string) []string {
	var out []string
	for _, rel := range release.UserOwnedArtifactPaths() {
		trimmed := strings.TrimPrefix(rel, "home/")
		if trimmed == rel {
			continue
		}
		out = append(out, filepath.Join(home, filepath.FromSlash(trimmed)))
	}
	return out
}

// destinationCoversUserOwnedPath reports whether a destination is a user-owned
// path, holds one inside it, or lives inside one.
func destinationCoversUserOwnedPath(destination string, userOwnedDestinations []string) bool {
	for _, owned := range userOwnedDestinations {
		if destination == owned || pathWithin(destination, owned) || pathWithin(owned, destination) {
			return true
		}
	}
	return false
}

// patchUserOwnedTreeBaseline recomputes the expected pre-state of user-owned
// tree destinations from the verified artifact of the recorded run. Inventories
// written before the user-owned exemption stored whole-tree digests (the
// artifact bytes of the user-owned file included); recomputing keeps those
// baselines valid without a drift re-authorization. Inventories written after
// the exemption already store pruned digests, and the recompute is a no-op for
// them.
//
// When the retained artifact is not available, the recorded identity becomes
// the tamper check: the destination is read on the basis the record was
// written in and compared against the recorded digest. An intact tree is
// adopted as the expected pre-state, drift-free by construction. A legacy
// difference is unattributable — the user's own config, which is not drift,
// or managed content, which is — and must not be guessed: the destination
// goes into the returned unverifiable set, the recorded identity stays in the
// baseline untouched, and the preflight turns it into a dedicated,
// authorizable observation so nothing is overwritten without
// --authorize-drift. A pruned-basis difference is attributable managed
// content: the recorded identity stays and the preflight's generic
// replacement observation is honest. Keeping, deleting or blindly adopting
// were all rejected in earlier rounds: keeping fabricates replacement
// evidence for an intact tree, deleting falls through resolveConfigPreState
// to StateAbsent (per-target inventories never carry a StateDirectory
// ancestor, so its legacy path cannot fire) and fabricates creation-pre
// evidence, and adopting without verification blinds the apply to genuine
// managed modifications.
func patchUserOwnedTreeBaseline(baseline configBaseline, inventory *transaction.Inventory, paths configPaths) map[string]struct{} {
	unverifiable := map[string]struct{}{}
	if baseline == nil || inventory == nil || inventory.ReleaseProvenance == nil || inventory.ReleaseProvenance.Digest == "" {
		return unverifiable
	}
	artifactRoot := filepath.Join(paths.artifacts, inventory.ReleaseProvenance.Digest)
	userOwned := userOwnedConfigDestinations(paths.home)
	for _, entry := range inventory.Entries {
		destination := filepath.Clean(entry.Target.Destination)
		if !destinationCoversUserOwnedPath(destination, userOwned) {
			continue
		}
		if _, ok := baseline[destination]; !ok {
			continue
		}
		rel, err := filepath.Rel(paths.home, destination)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		artifactRel := filepath.ToSlash(filepath.Join("home", rel))
		pruned := release.PruneRelPaths(artifactRel)
		pruned = append(pruned, release.MachineLocalTreePaths(artifactRel)...)
		if len(pruned) == 0 {
			continue
		}
		excluded := make(map[string]struct{}, len(pruned))
		for _, prunedEntry := range pruned {
			excluded[prunedEntry] = struct{}{}
		}
		artifactPath := filepath.Join(artifactRoot, filepath.FromSlash(artifactRel))
		// ReadPreStateExcluding reports a missing path as StateAbsent with a
		// nil error, so the artifact reference is trusted only after Stat
		// confirms a real directory is there.
		if info, statErr := os.Stat(artifactPath); statErr == nil && info.IsDir() {
			pre, readErr := plan.ReadPreStateExcluding(artifactPath, excluded)
			if readErr == nil {
				baseline[destination] = pre
				continue
			}
		}
		unchanged, verifyErr := destinationMatchesRecordedIdentity(destination, entry.InstalledDigest, entry.InstalledMode, len(entry.Target.Prune) == 0, excluded)
		if verifyErr == nil && unchanged {
			if pre, adoptErr := plan.ReadPreStateExcluding(destination, excluded); adoptErr == nil {
				baseline[destination] = pre
				continue
			}
		}
		// The delta cannot be recomputed from the artifact and does not match
		// the recorded identity. Nothing is adopted, nothing is deleted: the
		// recorded identity stays in the baseline and the destination is
		// reported for the preflight to convert into an authorizable
		// observation (legacy basis) or the honest generic replacement one
		// (pruned basis, where the delta is managed content).
		if len(entry.Target.Prune) == 0 {
			unverifiable[destination] = struct{}{}
		}
	}
	return unverifiable
}

// destinationMatchesRecordedIdentity reports whether the destination still
// carries the content recorded by the run: it is read on the basis the record
// was written in (whole tree when the inventory predates the exemption,
// pruned otherwise) and compared against the recorded digest AND mode. The
// mode comparison is a plain os.FileMode equality, the same canonical form
// the transaction uses for inventory entries
// (actual.Mode != entry.InstalledMode): both sides come from the same reader
// pipeline, whose supportedMode keeps exactly the persistable bits (perm,
// setuid, setgid, sticky) and strips type bits, so the comparison cannot be
// fooled by type bits and the on-disk mode is read directly (umask does not
// intervene after creation).
func destinationMatchesRecordedIdentity(destination, recordedDigest string, recordedMode os.FileMode, legacyBasis bool, excluded map[string]struct{}) (bool, error) {
	var pre plan.PreState
	var err error
	if legacyBasis {
		pre, err = plan.DefaultStateReader().Read(destination)
	} else {
		pre, err = plan.ReadPreStateExcluding(destination, excluded)
	}
	if err != nil {
		return false, err
	}
	return pre.Digest == recordedDigest && pre.Mode == recordedMode, nil
}

// resolveConfigPreState assigns the pre-installation state of a desired target.
// An exact baseline key keeps its recorded identity; otherwise, when a baseline
// StateDirectory entry is a proper ancestor of the destination (legacy schema-1
// whole-tree management), the current filesystem state is read so the migration
// stays drift-free. Any read failure or absent destination falls back to absent.
func resolveConfigPreState(destination string, baseline configBaseline, reader plan.StateReader) plan.PreState {
	if expected, ok := baseline[destination]; ok {
		return expected
	}
	for ancestor, expected := range baseline {
		if expected.Type != plan.StateDirectory {
			continue
		}
		if !pathWithin(ancestor, destination) {
			continue
		}
		actual, err := reader.Read(destination)
		if err != nil || actual.Type == plan.StateAbsent {
			return plan.PreState{Type: plan.StateAbsent}
		}
		return actual
	}
	return plan.PreState{Type: plan.StateAbsent}
}

// baselineCoveredByDesired reports whether a baseline destination is already
// represented by the desired set: either it is a proper ancestor of a desired
// destination (removing it would destroy desired content), or it is a proper
// descendant of a desired CopyTree destination (the tree copy covers it).
func baselineCoveredByDesired(destination string, desiredKinds map[string]plan.MutationKind) bool {
	for desiredDestination, kind := range desiredKinds {
		if pathWithin(destination, desiredDestination) {
			return true
		}
		if kind == plan.CopyTree && pathWithin(desiredDestination, destination) {
			return true
		}
	}
	return false
}

func discoverConfigTargets(artifactRoot, home string, manifest release.Manifest) ([]plan.Target, []string, error) {
	var targets []plan.Target
	appendTarget := func(source, destination string) error {
		info, err := os.Lstat(source)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(artifactRoot, source)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if !manifestDeclaresRoot(manifest, rel) {
			return fmt.Errorf("managed source %q is absent from the verified manifest catalog", rel)
		}
		kind, err := configMutationKind(info)
		if err != nil {
			return fmt.Errorf("managed source %q: %w", rel, err)
		}
		target := plan.Target{Source: source, Destination: destination, Kind: kind}
		if kind == plan.CopyTree {
			// User-owned entries inside the tree stay out of the managed
			// content: the declaration in pkg/release names them once.
			target.Prune = release.PruneRelPaths(rel)
			// Machine-local sidecars are written by apply after the commit
			// and never travel in the artifact, so they are neither managed
			// content nor drift: the tree digest has to skip them too.
			target.Prune = append(target.Prune, release.MachineLocalTreePaths(rel)...)
		}
		targets = append(targets, target)
		return nil
	}

	homeRoot := filepath.Join(artifactRoot, "home")
	homeEntries, err := sortedDirectory(homeRoot)
	if err != nil {
		return nil, nil, fmt.Errorf("discover artifact home: %w", err)
	}
	for _, entry := range homeEntries {
		switch entry.Name() {
		case ".config":
			configRoot := filepath.Join(homeRoot, ".config")
			entries, err := sortedDirectory(configRoot)
			if err != nil {
				return nil, nil, err
			}
			for _, configEntry := range entries {
				if err := appendTarget(filepath.Join(configRoot, configEntry.Name()), filepath.Join(home, ".config", configEntry.Name())); err != nil {
					return nil, nil, err
				}
			}
		case ".local":
			if err := appendTarget(
				filepath.Join(homeRoot, ".local", "bin", "moonarch"),
				filepath.Join(home, ".local", "bin", "moonarch"),
			); err != nil {
				return nil, nil, err
			}
		default:
			if err := appendTarget(filepath.Join(homeRoot, entry.Name()), filepath.Join(home, entry.Name())); err != nil {
				return nil, nil, err
			}
		}
	}

	for _, name := range []string{"fonts", "icons"} {
		if err := appendTarget(filepath.Join(artifactRoot, "assets", name), filepath.Join(home, ".local", "share", name)); err != nil {
			return nil, nil, err
		}
	}

	themesSource := filepath.Join(homeRoot, ".local", "share", "moonarch", "themes")
	themeEntries, err := sortedDirectoryIfPresent(themesSource)
	if err != nil {
		return nil, nil, err
	}
	var bundles []string
	for _, entry := range themeEntries {
		if entry.Name() == "current" {
			continue
		}
		if !validThemeBundle(entry.Name()) || !entry.IsDir() {
			return nil, nil, fmt.Errorf("invalid desired theme bundle %q", entry.Name())
		}
		bundles = append(bundles, entry.Name())
		if err := appendTarget(
			filepath.Join(themesSource, entry.Name()),
			filepath.Join(home, ".local", "share", "moonarch", "themes", entry.Name()),
		); err != nil {
			return nil, nil, err
		}
	}
	return targets, bundles, nil
}

func configMutationKind(info os.FileInfo) (plan.MutationKind, error) {
	switch {
	case info.Mode()&os.ModeSymlink != 0:
		return plan.Symlink, nil
	case info.IsDir():
		return plan.CopyTree, nil
	case info.Mode().IsRegular():
		return plan.CopyFile, nil
	default:
		return "", fmt.Errorf("unsupported filesystem type %v", info.Mode())
	}
}

func manifestDeclaresRoot(manifest release.Manifest, root string) bool {
	for _, entry := range manifest.Catalog {
		clean := strings.TrimPrefix(filepath.ToSlash(filepath.Clean(entry.Path)), "./")
		if clean == root || strings.HasPrefix(clean, root+"/") {
			return true
		}
	}
	return false
}

func sortedDirectory(path string) ([]os.DirEntry, error) {
	entries, err := os.ReadDir(path)
	if err != nil {
		return nil, err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	return entries, nil
}

func sortedDirectoryIfPresent(path string) ([]os.DirEntry, error) {
	entries, err := sortedDirectory(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return entries, err
}

func pathWithin(root, candidate string) bool {
	rel, err := filepath.Rel(filepath.Clean(root), filepath.Clean(candidate))
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func baselineFromInventory(inventory *transaction.Inventory) (configBaseline, error) {
	if inventory == nil {
		return nil, errors.New("baseline inventory is missing")
	}
	if inventory.FormatVersion != transaction.InventoryFormatVersion {
		return nil, fmt.Errorf("baseline inventory format %d is unsupported", inventory.FormatVersion)
	}
	if inventory.Lifecycle != transaction.InventoryCompleted {
		return nil, fmt.Errorf("baseline inventory %q is not completed", inventory.RunID)
	}

	baseline := make(configBaseline)
	for _, entry := range inventory.Entries {
		if entry.Target.Kind == plan.Remove {
			continue
		}
		// A kept exception records no installed identity — the destination
		// was never mutated — so it cannot seed a baseline. The next run
		// resolves it to absent and the preflight sees the real file as
		// drift again, exactly the per-apply, non-sticky semantics.
		if entry.State == keptInventoryState {
			continue
		}
		if entry.State != transaction.EntryMutated || entry.InstalledDigest == "" {
			return nil, fmt.Errorf("baseline inventory target %q lacks a completed installed identity", entry.Target.Destination)
		}
		var stateType plan.PreStateType
		switch entry.Target.Kind {
		case plan.CopyFile:
			stateType = plan.StateFile
		case plan.CopyTree:
			stateType = plan.StateDirectory
		case plan.Symlink:
			stateType = plan.StateSymlink
		default:
			return nil, fmt.Errorf("baseline inventory target %q has unsupported kind %q", entry.Target.Destination, entry.Target.Kind)
		}
		destination := filepath.Clean(entry.Target.Destination)
		if _, duplicate := baseline[destination]; duplicate {
			return nil, fmt.Errorf("baseline inventory repeats destination %q", destination)
		}
		baseline[destination] = plan.PreState{
			Type:      stateType,
			Mode:      entry.InstalledMode,
			LinkValue: entry.LinkValue,
			Digest:    entry.InstalledDigest,
		}
	}
	return baseline, nil
}

// loadConfigBaseline returns the baseline and the set of user-owned tree
// destinations whose recorded legacy identity could not be verified without
// the retained artifact; the preflight turns that set into authorizable
// observations.
func loadConfigBaseline(state *release.State, paths configPaths) (configBaseline, map[string]struct{}, error) {
	if state == nil {
		state = &release.State{}
	}
	if state.LastCompletedRunID != "" {
		inventory, err := loadInventory(paths.backupRoot, state.LastCompletedRunID)
		if err != nil {
			return nil, nil, err
		}
		if state.Current != nil {
			if inventory.ReleaseProvenance == nil ||
				inventory.ReleaseProvenance.Tag != state.Current.Tag ||
				inventory.ReleaseProvenance.Digest != state.Current.Digest {
				return nil, nil, fmt.Errorf("inventory %q provenance does not match current verified identity", state.LastCompletedRunID)
			}
		}
		baseline, err := baselineFromInventory(inventory)
		if err != nil {
			return nil, nil, err
		}
		unverifiable := patchUserOwnedTreeBaseline(baseline, inventory, paths)
		return baseline, unverifiable, nil
	}
	if state.Current != nil {
		return nil, nil, errors.New("verified current identity has no completed inventory baseline")
	}
	if paths.backupRoot == "" {
		return nil, nil, nil
	}
	runs, err := listBackupRuns(paths.backupRoot)
	if err != nil {
		return nil, nil, err
	}
	for _, run := range runs {
		inventory, err := loadInventory(paths.backupRoot, run.ID)
		if err != nil {
			continue
		}
		baseline, err := baselineFromInventory(inventory)
		if err == nil {
			// An unverifiable user-owned tree stops the scan too: adopting an
			// older run's baseline instead would sweep the problem under.
			unverifiable := patchUserOwnedTreeBaseline(baseline, inventory, paths)
			return baseline, unverifiable, nil
		}
	}
	return nil, nil, nil
}

func versionIdentity(identity *release.Identity) *release.VersionIdentity {
	if identity == nil {
		return nil
	}
	return &release.VersionIdentity{Tag: identity.Tag, Digest: identity.Digest}
}

func validConfigIdentity(identity *release.Identity) bool {
	if identity == nil || !validArtifactDigest(identity.Digest) {
		return false
	}
	parsed, err := release.ParseConfigVersion(identity.Tag)
	return err == nil && parsed.Tag == identity.Tag
}

func scanArtifactRetention(artifactsRoot string, state *release.State) (retained, orphans int, err error) {
	entries, err := os.ReadDir(artifactsRoot)
	if errors.Is(err, os.ErrNotExist) {
		return 0, 0, nil
	}
	if err != nil {
		return 0, 0, fmt.Errorf("scan retained artifacts: %w", err)
	}
	protected := make(map[string]struct{}, 2)
	if state != nil {
		for _, identity := range []*release.Identity{state.Current, state.Previous} {
			if identity != nil && identity.Digest != "" {
				protected[identity.Digest] = struct{}{}
			}
		}
	}
	for _, entry := range entries {
		if !entry.IsDir() || !validArtifactDigest(entry.Name()) {
			continue
		}
		if _, ok := protected[entry.Name()]; ok {
			retained++
		} else {
			orphans++
		}
	}
	return retained, orphans, nil
}

func validArtifactDigest(value string) bool {
	if len(value) != 64 {
		return false
	}
	for _, char := range value {
		if (char < '0' || char > '9') && (char < 'a' || char > 'f') {
			return false
		}
	}
	return true
}

func verifyRetainedArtifact(root string, manifest release.Manifest) error {
	catalog := make(map[string]release.CatalogEntry, len(manifest.Catalog))
	for _, entry := range manifest.Catalog {
		clean, err := safeCatalogPath(entry.Path)
		if err != nil {
			return retainedArtifactError(entry.Path, err)
		}
		if _, duplicate := catalog[clean]; duplicate {
			return retainedArtifactError(clean, errors.New("duplicate catalog path"))
		}
		catalog[clean] = entry
		if err := verifyRetainedEntry(root, clean, entry); err != nil {
			return retainedArtifactError(clean, err)
		}
	}

	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path == root {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if rel == release.ManifestFilename {
			return nil
		}
		if _, declared := catalog[rel]; declared {
			return nil
		}
		if entry.IsDir() && catalogHasDescendant(catalog, rel) {
			return nil
		}
		return fmt.Errorf("undeclared cache entry %q", rel)
	})
	if err != nil {
		return retainedArtifactError("", err)
	}
	return nil
}

func verifyRetainedEntry(root, rel string, entry release.CatalogEntry) error {
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := rejectSymlinkParents(root, full); err != nil {
		return err
	}
	info, err := os.Lstat(full)
	if err != nil {
		return err
	}
	switch entry.Kind {
	case "file":
		if !info.Mode().IsRegular() {
			return fmt.Errorf("expected regular file, got %v", info.Mode())
		}
		file, err := os.Open(full)
		if err != nil {
			return err
		}
		hash := sha256.New()
		_, copyErr := io.Copy(hash, file)
		closeErr := file.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
		if fmt.Sprintf("%x", hash.Sum(nil)) != entry.Digest {
			return errors.New("content digest mismatch")
		}
	case "dir":
		if !info.IsDir() {
			return fmt.Errorf("expected directory, got %v", info.Mode())
		}
	case "symlink":
		if info.Mode()&os.ModeSymlink == 0 {
			return fmt.Errorf("expected symlink, got %v", info.Mode())
		}
		target, err := os.Readlink(full)
		if err != nil {
			return err
		}
		resolved := filepath.Clean(filepath.Join(filepath.Dir(full), target))
		if resolved != filepath.Clean(root) && !pathWithin(root, resolved) {
			return errors.New("symlink escapes retained artifact")
		}
		digest := sha256.Sum256([]byte(target))
		if fmt.Sprintf("%x", digest[:]) != entry.Digest {
			return errors.New("symlink digest mismatch")
		}
	default:
		return fmt.Errorf("unsupported catalog kind %q", entry.Kind)
	}
	if entry.Mode != 0 && int64(info.Mode().Perm()) != entry.Mode {
		return fmt.Errorf("mode mismatch: got %#o want %#o", info.Mode().Perm(), entry.Mode)
	}
	if (info.Mode().Perm()&0o111 != 0) != entry.Executable {
		return errors.New("executable classification mismatch")
	}
	return nil
}

func safeCatalogPath(raw string) (string, error) {
	clean := filepath.ToSlash(filepath.Clean(raw))
	if raw == "" || filepath.IsAbs(raw) || clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", errors.New("unsafe catalog path")
	}
	return clean, nil
}

func rejectSymlinkParents(root, full string) error {
	rel, err := filepath.Rel(root, full)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return errors.New("cache entry escapes retained artifact")
	}
	current := filepath.Clean(root)
	parts := strings.Split(rel, string(filepath.Separator))
	for _, part := range parts[:len(parts)-1] {
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("parent %q is a symlink", current)
		}
	}
	return nil
}

func catalogHasDescendant(catalog map[string]release.CatalogEntry, path string) bool {
	prefix := path + "/"
	for declared := range catalog {
		if strings.HasPrefix(declared, prefix) {
			return true
		}
	}
	return false
}

func retainedArtifactError(path string, cause error) error {
	if path == "" {
		return fmt.Errorf("%w: retained artifact verification failed: %v", release.ErrArtifactRejected, cause)
	}
	return fmt.Errorf("%w: retained artifact entry %q: %v", release.ErrArtifactRejected, path, cause)
}

// refuseSelfOwnedComponentTrees reports an error for the first declared
// component tree whose ownership marker resolves to self — a valid
// owner=self marker or an old marker without an owner line, which resolves
// to self because Selene's installer wrote it. The edition is an immutable
// set: applying it over a tree Selene updates on its own would mix epochs,
// and the state would then declare an edition the machine does not have, the
// same take-back Selene's own install.sh refuses without --force.
//
// It must run before anything is mutated — before the transaction, before
// the first journal op, before any state write — so a refusal leaves the
// machine exactly as it was. There is no override flag in 1.0: the two
// recoveries are handing the tree to the edition with Selene's
// install.sh --force, or removing the marker file.
//
// A marker that cannot be read is a refusal, not an absence: a stat or read
// error other than not-exist (which ReadSeleneMarker reports as absent) means
// the ownership cannot be determined, and an unreadable marker is exactly
// where an owner=self declaration would sit. Proceeding could overwrite a
// tree Selene owns — the one thing this gate exists to prevent — so the error
// names the marker and gives the recoveries the unreadable case has: fix the
// permissions that make it unreadable, or remove the marker file.
func refuseSelfOwnedComponentTrees(home string, manifest release.Manifest) error {
	for _, decl := range manifest.Components {
		if decl.Path == "" || len(release.MachineLocalWriteTargets(decl.Path)) == 0 {
			continue
		}
		treeRel := strings.TrimPrefix(filepath.ToSlash(decl.Path), "home/")
		tree := filepath.Join(home, filepath.FromSlash(treeRel))
		markerPath := filepath.Join(tree, release.SeleneMarkerName)
		marker, state, err := release.ReadSeleneMarker(markerPath)
		if err != nil {
			return fmt.Errorf("refusing to write over shell tree %q: its ownership marker %q cannot be read (%v), so the ownership cannot be determined; fix the permissions that make the marker unreadable, or remove the marker file %q", tree, markerPath, err, markerPath)
		}
		switch release.SeleneMarkerOwnership(state, marker) {
		case release.SeleneOwnerSelf, release.SeleneOwnershipOld:
			return fmt.Errorf("refusing to write over shell tree %q: its ownership marker resolves to owner=self, so Selene owns this tree; run Selene's install.sh --force to hand the tree to the edition, or remove the marker file %q", tree, markerPath)
		}
	}
	return nil
}

// resolveKeptTargets maps the --keep values of one apply onto the plan's
// managed destinations. A path is accepted only when it resolves — with a
// leading ~ expanded to the destination home — to an exact destination the
// plan manages; anything else is refused by name. There is no wildcard and
// no implicit form: the exception exists only where the user declared it.
func resolveKeptTargets(paths []string, configPlan plan.InstallationPlan, home string) ([]plan.Target, error) {
	if len(paths) == 0 {
		return nil, nil
	}
	managed := make(map[string]plan.Target, len(paths))
	for _, tgt := range configPlan.ManagedTargets() {
		managed[filepath.Clean(tgt.Destination)] = tgt
	}
	kept := make([]plan.Target, 0, len(paths))
	seen := make(map[string]struct{}, len(paths))
	for _, raw := range paths {
		candidate := expandHomePath(raw, home)
		tgt, ok := managed[candidate]
		if !ok {
			return nil, fmt.Errorf("cannot keep %q: it is not a destination this edition manages", raw)
		}
		if _, duplicate := seen[candidate]; duplicate {
			continue
		}
		seen[candidate] = struct{}{}
		kept = append(kept, tgt)
	}
	return kept, nil
}

// expandHomePath expands a leading ~ (bare or followed by a separator) to
// home and cleans the result; every other value is cleaned as-is.
func expandHomePath(raw, home string) string {
	if raw == "~" {
		return filepath.Clean(home)
	}
	if rest, ok := strings.CutPrefix(raw, "~/"); ok {
		return filepath.Clean(filepath.Join(home, rest))
	}
	return filepath.Clean(raw)
}

// persistRunInventory durably rewrites the retained inventory of one run from
// the cmd side. The transaction owns the writes while it runs; the kept
// exceptions are appended after the commit, when the transaction no longer
// persists, so apply rewrites the same file with the same atomic
// temp+fsync+rename discipline it uses.
func persistRunInventory(runDir string, inv *transaction.Inventory) error {
	if err := os.MkdirAll(runDir, 0o700); err != nil {
		return fmt.Errorf("create inventory root: %w", err)
	}
	if inv.Path == "" {
		inv.Path = filepath.Join(runDir, "inventory.json")
	}
	data, err := json.MarshalIndent(inv, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal inventory: %w", err)
	}
	tmp, err := os.CreateTemp(runDir, ".inventory.json.tmp-*")
	if err != nil {
		return fmt.Errorf("create temporary inventory: %w", err)
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return fmt.Errorf("write temporary inventory: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return fmt.Errorf("sync temporary inventory: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("close temporary inventory: %w", err)
	}
	if err := os.Rename(tmpPath, inv.Path); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("rename temporary inventory: %w", err)
	}
	dir, err := os.Open(runDir)
	if err != nil {
		return fmt.Errorf("open inventory root: %w", err)
	}
	defer dir.Close()
	if err := dir.Sync(); err != nil {
		return fmt.Errorf("sync inventory root: %w", err)
	}
	return nil
}

func checkConfigPreflight(configPlan plan.InstallationPlan, reader plan.StateReader, candidate release.Identity, presented string, unverifiable map[string]struct{}) (configPreflightResult, error) {
	if reader == nil {
		return configPreflightResult{}, errors.New("config preflight state reader is unavailable")
	}
	// User-owned content inside managed trees must never surface as drift:
	// the pre-state comparison excludes pruned entries on both sides.
	reader = plan.PruneStateReader(reader, plan.PrunePathsByDestination(configPlan.ManagedTargets()))
	observations := make([]release.EvidenceObservation, 0)
	for _, target := range configPlan.ManagedTargets() {
		actual, err := reader.Read(target.Destination)
		if err != nil {
			return configPreflightResult{}, fmt.Errorf("scan managed target %q: %w", target.Destination, err)
		}
		if _, unverifiableTree := unverifiable[target.Destination]; unverifiableTree {
			// The recorded legacy basis includes the user-owned file, so the
			// delta cannot be attributed. Emit the dedicated observation —
			// expected: the recorded identity, observed: the full-tree read —
			// instead of the generic replacement one, so the note travels
			// with the token and --authorize-drift resolves it.
			full, fullErr := plan.DefaultStateReader().Read(target.Destination)
			if fullErr != nil {
				return configPreflightResult{}, fmt.Errorf("scan managed target %q: %w", target.Destination, fullErr)
			}
			observations = append(observations, release.EvidenceObservation{
				Path:             target.Destination,
				ExpectedIdentity: formatPreStateIdentity(target.PreState),
				ObservedIdentity: formatPreStateIdentity(full),
				DriftClass:       "unverifiable",
				Note:             unverifiableTreeNote,
			})
			continue
		}
		if target.PreState == actual {
			continue
		}
		class := "replacement"
		switch {
		case target.Kind == plan.Remove:
			class = "removal"
		case target.PreState.Type == plan.StateAbsent:
			class = "creation-pre"
		}
		observations = append(observations, release.EvidenceObservation{
			Path:             target.Destination,
			ExpectedIdentity: formatPreStateIdentity(target.PreState),
			ObservedIdentity: formatPreStateIdentity(actual),
			DriftClass:       class,
		})
	}
	sort.Slice(observations, func(i, j int) bool { return observations[i].Path < observations[j].Path })
	result := configPreflightResult{Observations: observations}
	if len(observations) == 0 {
		if presented != "" {
			return result, release.ErrUnboundForce
		}
		return result, nil
	}
	input := release.EvidenceTokenInput{
		Tag:            candidate.Tag,
		ArtifactDigest: candidate.Digest,
		Observations:   observations,
	}
	result.Token = release.ComputeEvidenceToken(input)
	if presented == "" {
		return result, errDriftAuthorizationRequired
	}
	if err := release.VerifyEvidenceToken(input, presented); err != nil {
		return result, err
	}
	return result, nil
}

func formatPreStateIdentity(state plan.PreState) string {
	return fmt.Sprintf("%s:mode=%#o:digest=%s:link=%s", state.Type, state.Mode, state.Digest, state.LinkValue)
}

func printDriftEvidence(out io.Writer, result configPreflightResult) {
	fmt.Fprintln(out, "configuration drift detected:")
	for _, observation := range result.Observations {
		fmt.Fprintf(out, "- %s [%s]\n  expected: %s\n  observed: %s\n",
			observation.Path, observation.DriftClass, observation.ExpectedIdentity, observation.ObservedIdentity)
		if observation.Note != "" {
			fmt.Fprintf(out, "  %s\n", observation.Note)
		}
	}
	if result.Token != "" {
		fmt.Fprintf(out, "authorize this exact candidate and observation set with --authorize-drift %s\n", result.Token)
	}
}

func executeConfigMutation(candidate release.Identity, prior *release.State, runID string, deps configMutationDependencies) (*release.State, error) {
	if deps.journal == nil || deps.transaction == nil || deps.writeState == nil {
		return nil, errors.New("config mutation dependencies are unavailable")
	}
	now := deps.now
	if now == nil {
		now = time.Now
	}
	appendPhase := func(phase release.JournalPhase, payload any) error {
		return deps.journal.Append(release.JournalRecord{
			OpID:    runID,
			Phase:   phase,
			Tag:     candidate.Tag,
			Digest:  candidate.Digest,
			Payload: payload,
			Ts:      now().UTC(),
		})
	}

	if err := appendPhase(release.JournalOpStart, nil); err != nil {
		return nil, err
	}
	if deps.preflight != nil {
		if err := deps.preflight(); err != nil {
			return nil, err
		}
	}
	if err := deps.transaction.Prepare(); err != nil {
		return nil, err
	}
	inventory := deps.transaction.Inventory()
	if inventory == nil {
		return nil, errors.New("prepared config transaction has no inventory")
	}
	inventory.ReleaseProvenance = &transaction.ReleaseProvenance{Tag: candidate.Tag, Digest: candidate.Digest}
	// A transaction with no managed targets left (everything kept) never
	// persists the inventory file itself. The journal already declares the
	// run, so the recovery boundary must exist on disk before the first
	// uncommitted-tail phase is recorded: a crash from here on has an
	// inventory to reduce, exactly like any other run.
	if deps.kept != nil && len(inventory.Entries) == 0 {
		if err := deps.kept.persistInventory(inventory); err != nil {
			return nil, fmt.Errorf("persist empty inventory recovery boundary: %w", err)
		}
	}
	if err := appendPhase(release.JournalPrepared, inventory.Path); err != nil {
		return nil, err
	}
	if err := appendPhase(release.JournalCommitting, nil); err != nil {
		return nil, err
	}
	if err := deps.transaction.Commit(); err != nil {
		return nil, joinMutationRollback(err, deps.transaction, deps.theme)
	}
	for _, entry := range inventory.Entries {
		if entry.State != transaction.EntryMutated && entry.State != transaction.EntryRemoved {
			continue
		}
		if err := appendPhase(release.JournalMutated, entry.Target.Destination); err != nil {
			return nil, joinMutationRollback(err, deps.transaction, deps.theme)
		}
	}
	if deps.theme != nil {
		if err := deps.theme.Commit(); err != nil {
			return nil, joinMutationRollback(err, deps.transaction, deps.theme)
		}
	}
	// The kept exceptions are audited twice, per the spec: in the journal as
	// an event naming the run, the destination and the edition, and in the
	// inventory of this run as entries marked kept, never mutated. Both land
	// after the last possible rollback trigger and the journal records land
	// before the committed record, so an uncommitted-tail recovery can never
	// meet a kept inventory entry on disk (it would fail closed on an unknown
	// state it did not write).
	if deps.kept != nil {
		for _, tgt := range deps.kept.targets {
			if err := appendPhase(release.JournalKept, tgt.Destination); err != nil {
				// Same rollback joining as the committed append.
				return nil, joinMutationRollback(err, deps.transaction, deps.theme)
			}
		}
	}
	if err := appendPhase(release.JournalCommitted, inventory.Path); err != nil {
		return nil, joinMutationRollback(err, deps.transaction, deps.theme)
	}
	if deps.kept != nil && len(deps.kept.targets) > 0 {
		for _, tgt := range deps.kept.targets {
			inventory.Entries = append(inventory.Entries, transaction.InventoryEntry{
				Target:     tgt,
				Original:   tgt.PreState,
				BackupPath: tgt.BackupPath,
				Status:     report.TargetSkipped,
				State:      keptInventoryState,
			})
		}
		if err := deps.kept.persistInventory(inventory); err != nil {
			// Best-effort: the committed journal is the authoritative record.
			if deps.out != nil {
				fmt.Fprintf(deps.out, "warning: kept inventory not persisted: %v\n", err)
			}
		}
	}

	next := rotatedConfigState(prior, candidate, runID)
	// Every completed operation restamps the provenance with the CLI that
	// executed it: the state answers not only what is installed but which
	// binary left it there.
	next.CLIVersion = deps.cliVersion
	next.CLICommit = deps.cliCommit
	if err := deps.writeState(next); err != nil {
		return nil, err
	}
	if err := appendPhase(release.JournalStateFinalized, nil); err != nil {
		return nil, err
	}
	if err := appendPhase(release.JournalOpEnd, nil); err != nil {
		return nil, err
	}
	return next, nil
}

// rotatedConfigState derives the next durable state from the prior one.
// Previous is derived from prior.Current; the provenance is carried forward
// so a journal-recovery rewrite never silently drops it. Completed
// operations (apply, rollback) restamp the provenance right after this in
// executeConfigMutation, with the CLI that actually executed them.
func rotatedConfigState(prior *release.State, candidate release.Identity, runID string) *release.State {
	next := &release.State{Current: &release.Identity{Tag: candidate.Tag, Digest: candidate.Digest}, LastCompletedRunID: runID}
	if prior != nil {
		if prior.Current != nil {
			next.Previous = &release.Identity{Tag: prior.Current.Tag, Digest: prior.Current.Digest}
		}
		next.CLIVersion = prior.CLIVersion
		next.CLICommit = prior.CLICommit
	}
	return next
}

func joinMutationRollback(cause error, tx configManagedTransaction, theme configThemeMutation) error {
	errs := []error{cause}
	if theme != nil {
		if err := theme.Rollback(); err != nil {
			errs = append(errs, err)
		}
	}
	if tx != nil {
		if err := tx.Rollback(); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func recoverConfigJournal(deps configRecoveryDependencies) error {
	if deps.journal == nil {
		return errors.New("config journal is unavailable")
	}
	outcome, records, err := deps.journal.Recovery()
	if err != nil {
		return fmt.Errorf("recover config journal: %w", err)
	}
	if outcome == release.JournalOutcomeIndeterminate {
		return fmt.Errorf("recover config journal: %w", release.ErrIndeterminateJournal)
	}
	if len(records) == 0 || records[len(records)-1].Phase == release.JournalOpEnd {
		return nil
	}

	start := -1
	for i := len(records) - 1; i >= 0; i-- {
		if records[i].Phase == release.JournalOpStart {
			start = i
			break
		}
	}
	if start < 0 {
		return indeterminateRecoveryError("journal tail has no op-start")
	}
	tail := records[start:]
	op := tail[0]
	if op.OpID == "" || op.Tag == "" || op.Digest == "" {
		return indeterminateRecoveryError("journal op-start lacks exact operation identity")
	}
	for _, record := range tail {
		if record.OpID != op.OpID {
			return indeterminateRecoveryError("journal tail mixes operation IDs")
		}
	}

	now := deps.now
	if now == nil {
		now = time.Now
	}
	appendPhase := func(phase release.JournalPhase, payload any) error {
		return deps.journal.Append(release.JournalRecord{
			OpID:    op.OpID,
			Phase:   phase,
			Tag:     op.Tag,
			Digest:  op.Digest,
			Payload: payload,
			Ts:      now().UTC(),
		})
	}
	last := tail[len(tail)-1].Phase
	if outcome == release.JournalOutcomeUncommitted {
		if last != release.JournalOpStart {
			if deps.loadInventory == nil || deps.recoverInventory == nil {
				return indeterminateRecoveryError("uncommitted operation has no inventory recovery boundary")
			}
			inventory, err := deps.loadInventory(op.OpID)
			if err != nil {
				return indeterminateRecoveryError(fmt.Sprintf("inventory %q is unavailable: %v", op.OpID, err))
			}
			if inventory == nil || inventory.RunID != op.OpID {
				return indeterminateRecoveryError("uncommitted operation inventory identity does not match journal")
			}
			if err := deps.recoverInventory(inventory); err != nil {
				return fmt.Errorf("rollback uncommitted operation %q: %w", op.OpID, err)
			}
		}
		switch last {
		case release.JournalOpStart:
			if err := appendPhase(release.JournalPrepared, map[string]string{"recovery": "aborted-before-prepare"}); err != nil {
				return err
			}
			if err := appendPhase(release.JournalCommitting, nil); err != nil {
				return err
			}
		case release.JournalPrepared:
			if err := appendPhase(release.JournalCommitting, nil); err != nil {
				return err
			}
		case release.JournalCommitting, release.JournalMutated, release.JournalKept:
			// A kept-tail crash is still an uncommitted run: the kept
			// inventory entries are persisted only after the committed record,
			// so the on-disk inventory here holds no kept state for the
			// recovery to fail closed on.
		default:
			return indeterminateRecoveryError(fmt.Sprintf("unsupported uncommitted tail phase %q", last))
		}
		if err := appendPhase(release.JournalCommitted, map[string]string{"recovery": "rolled-back"}); err != nil {
			return err
		}
		if err := appendPhase(release.JournalStateFinalized, map[string]string{"recovery": "prior-state-preserved"}); err != nil {
			return err
		}
		return appendPhase(release.JournalOpEnd, nil)
	}

	candidate := release.Identity{Tag: op.Tag, Digest: op.Digest}
	readState := deps.readState
	if readState == nil {
		readState = release.ReadState
	}
	state, err := readState(deps.statePath)
	if errors.Is(err, os.ErrNotExist) {
		state, err = &release.State{}, nil
	}
	if err != nil {
		return fmt.Errorf("read state during journal recovery: %w", err)
	}
	if state == nil {
		state = &release.State{}
	}
	switch last {
	case release.JournalCommitted:
		if state.Current != nil && *state.Current == candidate && state.LastCompletedRunID != op.OpID {
			return indeterminateRecoveryError("committed candidate identity has a mismatched completed run")
		}
		if state.Current == nil || *state.Current != candidate {
			if deps.writeState == nil {
				return indeterminateRecoveryError("committed operation cannot finalize identity")
			}
			state = rotatedConfigState(state, candidate, op.OpID)
			if err := deps.writeState(state); err != nil {
				return fmt.Errorf("finalize committed operation identity: %w", err)
			}
		}
		if err := appendPhase(release.JournalStateFinalized, map[string]string{"recovery": "committed-identity-finalized"}); err != nil {
			return err
		}
		return appendPhase(release.JournalOpEnd, nil)
	case release.JournalStateFinalized:
		if state.Current == nil || *state.Current != candidate || state.LastCompletedRunID != op.OpID {
			return indeterminateRecoveryError("state-finalized journal does not match durable state")
		}
		return appendPhase(release.JournalOpEnd, nil)
	default:
		return indeterminateRecoveryError(fmt.Sprintf("unsupported committed tail phase %q", last))
	}
}

func indeterminateRecoveryError(reason string) error {
	return fmt.Errorf("%w: %s", release.ErrIndeterminateJournal, reason)
}

func (r *configRuntime) Apply(ctx context.Context, out io.Writer, req configApplyRequest) error {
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

	if r.deps.journal == nil {
		return errors.New("config journal is unavailable")
	}
	recoveryWriteState := r.deps.writeState
	if recoveryWriteState == nil {
		recoveryWriteState = func(state *release.State) error { return state.WriteAtomic(r.deps.paths.state) }
	}
	recoverJournal := r.deps.recoverJournal
	if recoverJournal == nil {
		recoverJournal = func() error {
			return recoverConfigJournal(configRecoveryDependencies{
				journal:   r.deps.journal,
				statePath: r.deps.paths.state,
				loadInventory: func(opID string) (*transaction.Inventory, error) {
					return loadInventory(r.deps.paths.backupRoot, opID)
				},
				recoverInventory: func(inventory *transaction.Inventory) error {
					return transaction.RecoverInventory(inventory)
				},
				readState:  r.deps.readState,
				writeState: recoveryWriteState,
				now:        r.deps.now,
			})
		}
	}
	if err := recoverJournal(); err != nil {
		return err
	}

	acquire := r.deps.acquireArtifact
	if acquire == nil {
		acquire = func(ctx context.Context, tag string) (acquiredConfigArtifact, error) {
			return acquireConfigArtifact(ctx, tag, configAcquisitionDependencies{
				dataRoot:           r.deps.paths.dataRoot,
				resolver:           r.deps.resolver,
				admitter:           r.deps.admitter,
				cache:              r.deps.cache,
				readManifest:       r.deps.readManifest,
				checkCompatibility: r.deps.checkCompatibility,
				dependencyProbe:    r.deps.dependencyProbe,
				cliVersion:         r.deps.cliVersion,
			})
		}
	}
	artifact, err := acquire(ctx, req.Tag)
	if err != nil {
		return err
	}
	// The manifest is known and nothing has been mutated yet: refuse to write
	// over a tree the machine says Selene owns before any journal op runs.
	if err := refuseSelfOwnedComponentTrees(r.deps.paths.home, artifact.Manifest); err != nil {
		return err
	}

	readState := r.deps.readState
	if readState == nil {
		readState = release.ReadState
	}
	state, err := readState(r.deps.paths.state)
	if errors.Is(err, os.ErrNotExist) {
		state = &release.State{}
		err = nil
	}
	if err != nil {
		return fmt.Errorf("read configuration state: %w", err)
	}
	if state == nil {
		state = &release.State{}
	}

	loadBaseline := r.deps.loadBaseline
	if loadBaseline == nil {
		loadBaseline = func(state *release.State) (configBaseline, map[string]struct{}, error) {
			return loadConfigBaseline(state, r.deps.paths)
		}
	}
	baseline, unverifiable, err := loadBaseline(state)
	if err != nil {
		return err
	}
	reader := r.deps.stateReader
	if reader == nil {
		reader = plan.DefaultStateReader()
	}
	buildPlan := r.deps.buildPlan
	if buildPlan == nil {
		buildPlan = buildConfigPlan
	}
	configPlan, bundles, err := buildPlan(artifact.Root, r.deps.paths.home, artifact.Manifest, baseline, reader)
	if err != nil {
		return err
	}
	// The kept exceptions are resolved before anything else can mutate: an
	// unknown or out-of-home path is refused by name and the run ends there.
	kept, err := resolveKeptTargets(req.KeepPaths, configPlan, r.deps.paths.home)
	if err != nil {
		return err
	}
	// The executed plan drops every kept destination, so the transaction
	// never touches their bytes and the preflight never turns their drift
	// into an authorization requirement: keeping a target is the user's
	// declaration, the replacement of --authorize-drift for that one path.
	execPlan := configPlan
	var keptTargets *configKeptTargets
	if len(kept) > 0 {
		excluded := make(map[string]struct{}, len(kept))
		for _, tgt := range kept {
			excluded[filepath.Clean(tgt.Destination)] = struct{}{}
		}
		execPlan, err = configPlan.WithoutManagedTargets(excluded)
		if err != nil {
			return err
		}
		runDir := filepath.Dir(kept[0].BackupPath)
		persist := r.deps.persistRunInventory
		if persist == nil {
			persist = persistRunInventory
		}
		keptTargets = &configKeptTargets{
			targets: kept,
			persistInventory: func(inv *transaction.Inventory) error {
				return persist(runDir, inv)
			},
		}
	}
	prepareTheme := r.deps.prepareTheme
	if prepareTheme == nil {
		prepareTheme = func(current string, bundles []string, replacement string) (configThemeMutation, error) {
			return prepareThemePhase(current, bundles, replacement)
		}
	}
	theme, err := prepareTheme(r.deps.paths.themeCurrent, bundles, req.ThemeReplace)
	if err != nil {
		return err
	}
	newTransaction := r.deps.newTransaction
	if newTransaction == nil {
		newTransaction = func(configPlan plan.InstallationPlan) configManagedTransaction {
			return transaction.New(configPlan)
		}
	}
	tx := newTransaction(execPlan)
	writeState := r.deps.writeState
	if writeState == nil {
		writeState = func(state *release.State) error { return state.WriteAtomic(r.deps.paths.state) }
	}

	preflight := func() error {
		result, err := checkConfigPreflight(execPlan, reader, artifact.Identity, req.AuthorizeDrift, unverifiable)
		if err != nil && len(result.Observations) != 0 {
			printDriftEvidence(out, result)
		}
		if err != nil {
			return err
		}
		if req.AuthorizeDrift != "" {
			return tx.AcceptObservedStates()
		}
		return nil
	}
	next, err := executeConfigMutation(artifact.Identity, state, configPlan.RunID, configMutationDependencies{
		journal:     r.deps.journal,
		transaction: tx,
		theme:       theme,
		preflight:   preflight,
		writeState:  writeState,
		now:         r.deps.now,
		cliVersion:  r.deps.cliVersion,
		cliCommit:   r.deps.cliCommit,
		kept:        keptTargets,
		out:         out,
	})
	if err != nil {
		return err
	}
	if r.deps.cache != nil {
		if err := r.deps.cache.Retain(versionIdentity(next.Current), versionIdentity(next.Previous)); err != nil {
			return err
		}
	}
	r.writeMachineLocalSidecars(out, artifact.Manifest, kept)
	fmt.Fprintf(out, "applied %s (%s)\n", artifact.Identity.Tag, artifact.Identity.Digest)
	return nil
}

// keptCoversPath reports whether a kept destination is the path itself or one
// of its ancestors: keeping a tree keeps everything under it.
func keptCoversPath(kept []plan.Target, path string) bool {
	clean := filepath.Clean(path)
	for _, target := range kept {
		destination := filepath.Clean(target.Destination)
		if clean == destination || strings.HasPrefix(clean, destination+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// writeMachineLocalSidecars records, per machine, what this edition seeded.
// It runs after the transaction commits, so it never fails the command: the
// managed content is already in place, and a marker this machine could not
// write is a warning, not a failed apply. A missing marker reads as edition,
// the conservative default, so the degraded state stays safe.
func (r *configRuntime) writeMachineLocalSidecars(out io.Writer, manifest release.Manifest, kept []plan.Target) {
	warn := func(format string, args ...any) {
		fmt.Fprintf(out, "warning: ownership marker not written: "+format+"\n", args...)
	}
	settingsPath := filepath.Join(r.deps.paths.home, ".config", "moonarch", "settings.toml")
	settings, err := release.ReadMachineSettings(settingsPath)
	if err != nil {
		warn("read machine settings: %v", err)
		return
	}
	declaredOwner := release.SeleneSettingsOwner(settings)
	now := r.deps.now
	if now == nil {
		now = time.Now
	}
	for _, component := range manifest.Components {
		targets := release.MachineLocalWriteTargets(component.Path)
		if len(targets) == 0 {
			continue
		}
		relative := strings.TrimPrefix(filepath.ToSlash(component.Path), "home/")
		root := filepath.Join(r.deps.paths.home, filepath.FromSlash(relative))
		// A kept tree is the user's: writing the marker would make it declare
		// an edition it does not carry, which is the same lie the kept
		// exception exists to avoid. The tree and its ancestors count, because
		// keeping an ancestor keeps everything under it.
		if keptCoversPath(kept, root) {
			continue
		}
		info, err := os.Stat(root)
		if err != nil {
			if os.IsNotExist(err) {
				warn("component tree %q is absent", root)
				continue
			}
			warn("stat component tree %q: %v", root, err)
			continue
		}
		if !info.IsDir() {
			continue
		}
		for _, name := range targets {
			markerPath := filepath.Join(root, filepath.FromSlash(name))
			existing, state, err := release.ReadSeleneMarker(markerPath)
			if err != nil {
				warn("read %q: %v", markerPath, err)
				continue
			}
			if state == release.SeleneMarkerCorrupt {
				fmt.Fprintf(out, "warning: ownership marker at %q could not be interpreted; the next apply rewrites it with owner=edition\n", markerPath)
			}
			marker := release.SeleneMarkerFor(existing, state, declaredOwner, component.Tag, now)
			if err := release.WriteSeleneMarker(markerPath, marker); err != nil {
				warn("write %q: %v", markerPath, err)
			}
		}
	}
}

func (r *configRuntime) Rollback(ctx context.Context, out io.Writer, req configRollbackRequest) error {
	if r.deps.initErr != nil {
		return r.deps.initErr
	}
	if !req.Offline {
		return errors.New("config rollback is offline-only; --offline=false is not supported")
	}
	if r.deps.lock == nil {
		return errors.New("config lock is unavailable")
	}
	releaseLock, err := r.deps.lock.Acquire(r.deps.paths.lock)
	if err != nil {
		return err
	}
	defer releaseLock()
	if r.deps.journal == nil {
		return errors.New("config journal is unavailable")
	}

	writeState := r.deps.writeState
	if writeState == nil {
		writeState = func(state *release.State) error { return state.WriteAtomic(r.deps.paths.state) }
	}
	recoverJournal := r.deps.recoverJournal
	if recoverJournal == nil {
		recoverJournal = func() error {
			return recoverConfigJournal(configRecoveryDependencies{
				journal:   r.deps.journal,
				statePath: r.deps.paths.state,
				loadInventory: func(opID string) (*transaction.Inventory, error) {
					return loadInventory(r.deps.paths.backupRoot, opID)
				},
				recoverInventory: func(inventory *transaction.Inventory) error {
					return transaction.RecoverInventory(inventory)
				},
				readState:  r.deps.readState,
				writeState: writeState,
				now:        r.deps.now,
			})
		}
	}
	if err := recoverJournal(); err != nil {
		return err
	}

	readState := r.deps.readState
	if readState == nil {
		readState = release.ReadState
	}
	state, err := readState(r.deps.paths.state)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return release.ErrNoPreviousIdentity
		}
		return fmt.Errorf("read configuration state: %w", err)
	}
	if state == nil || !validConfigIdentity(state.Current) || !validConfigIdentity(state.Previous) {
		return release.ErrNoPreviousIdentity
	}
	// Kept exceptions of the last completed run guard the sidecar writer.
	rollbackKept, keptErr := keptConfigExceptions(r.deps, state)
	if keptErr != nil {
		rollbackKept = nil
	}
	keptForSidecars := make([]plan.Target, 0, len(rollbackKept))
	for _, kept := range rollbackKept {
		keptForSidecars = append(keptForSidecars, plan.Target{Destination: kept.Path})
	}
	if r.deps.cache == nil {
		return errors.New("config artifact cache is unavailable")
	}
	artifactRoot, err := r.deps.cache.Lookup(state.Previous.Digest)
	if err != nil {
		return err
	}
	readManifest := r.deps.readManifest
	if readManifest == nil {
		readManifest = readConfigManifest
	}
	manifest, err := readManifest(filepath.Join(artifactRoot, release.ManifestFilename))
	if err != nil {
		return fmt.Errorf("read retained manifest: %w", err)
	}
	if err := verifyRetainedArtifact(artifactRoot, manifest); err != nil {
		return err
	}
	// The retained manifest is known and nothing has been mutated yet: the
	// same refusal apply has, because restoring an earlier edition over a
	// self-owned tree is the same take-back.
	if err := refuseSelfOwnedComponentTrees(r.deps.paths.home, manifest); err != nil {
		return err
	}
	checkCompatibility := r.deps.checkCompatibility
	if checkCompatibility == nil {
		checkCompatibility = release.CheckCompatibility
	}
	if err := checkCompatibility(manifest, r.deps.cliVersion); err != nil {
		return err
	}
	if len(manifest.DependencyDecls) != 0 && r.deps.dependencyProbe == nil {
		return errors.New("declared dependency probe is unavailable")
	}
	if err := release.CheckDependencies(ctx, r.deps.dependencyProbe, manifest.DependencyDecls); err != nil {
		return err
	}
	loadBaseline := r.deps.loadBaseline
	if loadBaseline == nil {
		loadBaseline = func(state *release.State) (configBaseline, map[string]struct{}, error) {
			return loadConfigBaseline(state, r.deps.paths)
		}
	}
	baseline, unverifiable, err := loadBaseline(state)
	if err != nil {
		return err
	}
	reader := r.deps.stateReader
	if reader == nil {
		reader = plan.DefaultStateReader()
	}
	buildPlan := r.deps.buildPlan
	if buildPlan == nil {
		buildPlan = buildConfigPlan
	}
	configPlan, bundles, err := buildPlan(artifactRoot, r.deps.paths.home, manifest, baseline, reader)
	if err != nil {
		return err
	}
	prepareTheme := r.deps.prepareTheme
	if prepareTheme == nil {
		prepareTheme = func(current string, bundles []string, replacement string) (configThemeMutation, error) {
			return prepareThemePhase(current, bundles, replacement)
		}
	}
	theme, err := prepareTheme(r.deps.paths.themeCurrent, bundles, req.ThemeReplace)
	if err != nil {
		return err
	}
	newTransaction := r.deps.newTransaction
	if newTransaction == nil {
		newTransaction = func(configPlan plan.InstallationPlan) configManagedTransaction {
			return transaction.New(configPlan)
		}
	}
	tx := newTransaction(configPlan)
	candidate := *state.Previous
	preflight := func() error {
		result, err := checkConfigPreflight(configPlan, reader, candidate, req.AuthorizeDrift, unverifiable)
		if err != nil && len(result.Observations) != 0 {
			printDriftEvidence(out, result)
		}
		if err != nil {
			return err
		}
		if req.AuthorizeDrift != "" {
			return tx.AcceptObservedStates()
		}
		return nil
	}
	next, err := executeConfigMutation(candidate, state, configPlan.RunID, configMutationDependencies{
		journal:     r.deps.journal,
		transaction: tx,
		theme:       theme,
		preflight:   preflight,
		writeState:  writeState,
		now:         r.deps.now,
		cliVersion:  r.deps.cliVersion,
		cliCommit:   r.deps.cliCommit,
		out:         out,
	})
	if err != nil {
		return err
	}
	if err := r.deps.cache.Retain(versionIdentity(next.Current), versionIdentity(next.Previous)); err != nil {
		return err
	}
	r.writeMachineLocalSidecars(out, manifest, keptForSidecars)
	fmt.Fprintf(out, "rolled back to %s (%s) offline\n", candidate.Tag, candidate.Digest)
	return nil
}

// declaredConfigComponents reports each component the applied edition declared
// in its release manifest (top-level components entries carrying an
// artifact-relative path) as two separate facts: what the edition declared
// (tag and commit of the gitlink) and what the machine's tree actually
// contains (the tree's VERSION file). Presence follows the tree directory,
// not the VERSION file: not present means the tree is absent, and no version
// is invented from a missing file. Divergence between the declared tag and
// the observed version is reported, never returned as an error: the
// component's tag may legitimately run ahead of or behind the edition's pin
// (spec odd/tasks/component-declaration-1.0.md, S3), and an optional leading
// v on either side is not a version difference.
//
// Each component also reports its tree's ownership, in the fixed five-value
// vocabulary the contract uses — absent, old, corrupt, edition, self — so a
// user can see why apply refuses to write over a tree. Old resolves to self,
// but status reports it as old: that is the fact on disk, and it is the
// reason a refusal may name.
//
// The section is best-effort: a diagnostic command must not fail on retained
// metadata or on unreadable files, so any manifest, stat, or read failure
// degrades into an omitted section or an explicit note while the rest of the
// status report stands. Status never returns an error because of components.
func declaredConfigComponents(deps configRuntimeDependencies, state *release.State) []configComponentStatus {
	if state == nil || state.Current == nil || state.Current.Digest == "" {
		return nil
	}
	readManifest := deps.readManifest
	if readManifest == nil {
		readManifest = readConfigManifest
	}
	manifest, err := readManifest(filepath.Join(deps.paths.artifacts, state.Current.Digest, release.ManifestFilename))
	if err != nil {
		return nil
	}
	var components []configComponentStatus
	for _, decl := range manifest.Components {
		if decl.Path == "" {
			continue
		}
		// decl.Path is artifact-relative; on the machine the tree lives
		// directly under the user's home (same mapping as the planner).
		treeRel := strings.TrimPrefix(decl.Path, "home/")
		if treeRel == decl.Path {
			continue
		}
		treeDir := filepath.Join(deps.paths.home, filepath.FromSlash(treeRel))
		component := configComponentStatus{
			Name:     decl.Name,
			Path:     decl.Path,
			Declared: &configComponentDeclared{Tag: decl.Tag, Commit: decl.Commit},
		}
		// Presence follows the tree directory, not the VERSION file.
		treeInfo, statErr := os.Stat(treeDir)
		treePresent := statErr == nil && treeInfo.IsDir()
		presenceUnknown := statErr != nil && !errors.Is(statErr, os.ErrNotExist)
		switch {
		case treePresent:
			component.Present = true
			if data, readErr := os.ReadFile(filepath.Join(treeDir, "VERSION")); readErr == nil {
				component.Observed = strings.TrimSpace(string(data))
			} else if !errors.Is(readErr, os.ErrNotExist) {
				// Any read failure (a directory named VERSION, permission
				// denied, a symlink loop) degrades to an absent observed
				// version with an explicit motive, never an error.
				component.Note = fmt.Sprintf("VERSION unreadable: %v", readErr)
			}
		case statErr == nil:
			// The declared path exists but is not a tree.
			component.Note = "component path is not a directory"
		case errors.Is(statErr, os.ErrNotExist):
			// Tree absent: not present, no observed, no version invented.
		default:
			component.Note = fmt.Sprintf("component presence unknown: stat failed: %v", statErr)
		}
		var ownership, note string
		switch {
		case treePresent:
			ownership, note = componentTreeOwnership(treeDir, true)
		case presenceUnknown:
			// Presence cannot be determined, so the ownership cannot either:
			// reporting absent would invent the one fact the apply refusal
			// speaks in. The JSON field stays empty and the text reports
			// unknown, never an error.
		default:
			// No tree (or the declared path is not one): no marker to read,
			// so the tree's ownership is absent in the same vocabulary.
			ownership = release.SeleneOwnershipAbsent
		}
		component.Ownership = ownership
		component.presenceUnknown = presenceUnknown
		if note != "" {
			if component.Note == "" {
				component.Note = note
			} else {
				component.Note = component.Note + "; " + note
			}
		}
		if component.Observed != "" && decl.Tag != "" &&
			strings.TrimPrefix(decl.Tag, "v") != strings.TrimPrefix(component.Observed, "v") {
			component.Divergence = fmt.Sprintf("declared tag %s does not match observed version %s", decl.Tag, component.Observed)
		}
		components = append(components, component)
	}
	return components
}

// componentTreeOwnership reads the tree's ownership marker and maps it to the
// five-value vocabulary. treePresent false (tree absent, or the declared path
// is not a tree) means there is no marker to read: absent, in the same
// vocabulary — nothing is assumed about a tree nobody declared. A marker that
// cannot be read reports no ownership and a note, never an error.
func componentTreeOwnership(treeDir string, treePresent bool) (ownership, note string) {
	if !treePresent {
		return release.SeleneOwnershipAbsent, ""
	}
	markerPath := filepath.Join(treeDir, release.SeleneMarkerName)
	marker, state, err := release.ReadSeleneMarker(markerPath)
	if err != nil {
		return "", fmt.Sprintf("ownership marker unreadable: %v", err)
	}
	return release.SeleneMarkerOwnership(state, marker), ""
}

func (r *configRuntime) Status(_ context.Context, out io.Writer, req configStatusRequest) error {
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
	if r.deps.journal == nil {
		return errors.New("config journal is unavailable")
	}

	journalState := "clean"
	outcome, records, journalErr := r.deps.journal.Recovery()
	if journalErr != nil || (len(records) != 0 && records[len(records)-1].Phase != release.JournalOpEnd) {
		switch {
		case errors.Is(journalErr, release.ErrIndeterminateJournal) || outcome == release.JournalOutcomeIndeterminate:
			journalState = "unresolved (indeterminate)"
		case outcome != "":
			journalState = fmt.Sprintf("unresolved (%s)", outcome)
		default:
			journalState = "unresolved (error)"
		}
	}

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
	retained, orphans, err := scanArtifactRetention(r.deps.paths.artifacts, state)
	if err != nil {
		return err
	}
	components := declaredConfigComponents(r.deps, state)
	keptExceptions, keptErr := keptConfigExceptions(r.deps, state)
	keptNote := ""
	if keptErr != nil {
		// A diagnostic degrades; audit data never fails a read-only command.
		keptExceptions, keptNote = nil, fmt.Sprintf("kept exceptions unavailable: %v", keptErr)
	}
	report := configStatusReport{
		Current:            "legacy/unknown",
		RetentionCount:     retained,
		OrphanCount:        orphans,
		Journal:            journalState,
		UserOwned:          release.UserOwnedDisplayPaths(),
		Components:         components,
		KeptExceptions:     keptExceptions,
		KeptExceptionsNote: keptNote,
	}
	if state.Current != nil {
		report.Current = state.Current.Tag
		report.CurrentDigest = state.Current.Digest
	}
	if state.Previous != nil {
		report.Previous = state.Previous.Tag
		report.PreviousDigest = state.Previous.Digest
	}
	if req.JSON {
		encoder := json.NewEncoder(out)
		encoder.SetEscapeHTML(false)
		return encoder.Encode(report)
	}
	fmt.Fprintf(out, "current: %s", report.Current)
	if report.CurrentDigest != "" {
		fmt.Fprintf(out, " (%s)", report.CurrentDigest)
	}
	fmt.Fprintln(out)
	if report.Previous != "" {
		fmt.Fprintf(out, "previous: %s (%s)\n", report.Previous, report.PreviousDigest)
	}
	fmt.Fprintf(out, "retained artifacts: %d\n", report.RetentionCount)
	fmt.Fprintf(out, "orphan artifacts: %d\n", report.OrphanCount)
	fmt.Fprintf(out, "journal: %s\n", report.Journal)
	for _, owned := range report.UserOwned {
		fmt.Fprintf(out, "user-owned: %s\n", owned)
	}
	for _, kept := range report.KeptExceptions {
		fmt.Fprintf(out, "kept exception: %s\n", kept.Path)
	}
	if report.KeptExceptionsNote != "" {
		fmt.Fprintf(out, "warning: %s\n", report.KeptExceptionsNote)
	}
	for _, component := range report.Components {
		declared := "undeclared"
		if component.Declared != nil && component.Declared.Tag != "" {
			declared = component.Declared.Tag
			if component.Declared.Commit != "" {
				declared += " (" + component.Declared.Commit + ")"
			}
		}
		// Ownership is one more fact next to declared/present/observed: the
		// same five-value vocabulary the refusal error speaks in, so a user
		// can see why apply refuses before running it. When not even the
		// presence of the tree could be determined, the ownership is unknown,
		// and that is what the text says instead of claiming a value.
		presented := ""
		switch {
		case component.presenceUnknown:
			presented = " / ownership unknown"
		case component.Ownership != "":
			presented = " / ownership " + component.Ownership
		}
		switch {
		case !component.Present && component.Note != "":
			fmt.Fprintf(out, "component %s: declared %s / presence unknown (%s)%s\n",
				component.Name, declared, component.Note, presented)
		case !component.Present:
			fmt.Fprintf(out, "component %s: declared %s / not present%s\n", component.Name, declared, presented)
		case component.Note != "":
			fmt.Fprintf(out, "component %s: declared %s / observed unavailable (%s)%s\n",
				component.Name, declared, component.Note, presented)
		case component.Divergence != "":
			fmt.Fprintf(out, "component %s: declared %s / observed %s (divergence: %s)%s\n",
				component.Name, declared, component.Observed, component.Divergence, presented)
		default:
			fmt.Fprintf(out, "component %s: declared %s / observed %s%s\n", component.Name, declared, component.Observed, presented)
		}
	}
	return nil
}
