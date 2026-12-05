package release

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/Masterminds/semver/v3"
)

// SupportedManifestSchema is the only manifest schema_version this CLI admits.
const SupportedManifestSchema = "1"

// CompatibilityError identifies an unsupported manifest schema or an
// unsatisfied CLI compatibility range. CheckCompatibility returns it and never
// mutates anything.
type CompatibilityError struct {
	Reason string
}

func (e *CompatibilityError) Error() string { return e.Reason }

// CheckCompatibility verifies that the manifest schema is supported and that
// the running CLI version satisfies the declared cli_compat_range. It is a
// pure read-only check: no manifest, cache, or filesystem mutation. An empty
// cli_compat_range declares no CLI constraint and passes; a malformed range,
// an unparsable CLI version, or an unsatisfied range fails closed.
//
// Versions are compared with full SemVer ordering: a prerelease CLI version
// such as v1.0.0-rc2 orders below its own stable core (v1.0.0) but above any
// older core, so it satisfies ">= v0.3.0" while v0.3.0-rc1 does not satisfy
// ">= v0.3.0". semver.NewConstraint stays the range parser, so a malformed
// range fails with the same error as before; satisfaction is re-evaluated by
// satisfiesRange below because Masterminds' Constraints.Check excludes
// prerelease versions by design (npm semantics) and therefore rejected valid
// prerelease CLIs such as v1.0.0-rc2.
func CheckCompatibility(m Manifest, cliVersion string) error {
	if m.SchemaVersion != SupportedManifestSchema {
		return &CompatibilityError{Reason: fmt.Sprintf(
			"unsupported manifest schema %q; supported: %s", m.SchemaVersion, SupportedManifestSchema)}
	}
	if m.CLICompatRange == "" {
		return nil
	}
	// Parse gate: unchanged from the previous implementation, so a malformed
	// range still fails loudly with the exact same error.
	if _, err := semver.NewConstraint(m.CLICompatRange); err != nil {
		return &CompatibilityError{Reason: fmt.Sprintf(
			"invalid cli_compat_range %q: %v", m.CLICompatRange, err)}
	}
	cliSemver, err := parseVersion(cliVersion, "cli version")
	if err != nil {
		return &CompatibilityError{Reason: fmt.Sprintf(
			"invalid cli version %q: %v", cliVersion, err)}
	}
	satisfied, err := satisfiesRange(cliSemver, m.CLICompatRange)
	if err != nil {
		return &CompatibilityError{Reason: fmt.Sprintf(
			"invalid cli_compat_range %q: %v", m.CLICompatRange, err)}
	}
	if !satisfied {
		return &CompatibilityError{Reason: fmt.Sprintf(
			"cli version %s does not satisfy cli_compat_range %q", cliVersion, m.CLICompatRange)}
	}
	return nil
}

// The semver constraint parser accepts a range grammar (OR groups, AND
// chains, comparison operators, tilde/caret ranges, hyphen ranges, and
// wildcard versions). satisfiesRange re-evaluates that accepted grammar with
// plain SemVer ordering: every comparator below mirrors the corresponding
// function in Masterminds semver v3.3.1 constraints.go with only its
// prerelease-exclusion gate removed, so prerelease versions participate in
// ordering instead of being rejected up front.
type rangeComparator struct {
	op         string          // normalized: "", "=", "!=", ">", "<", ">=", "<=", "~", "^"
	con        *semver.Version // padded bound (wildcards become 0); prerelease kept
	orig       string          // original version text of the comparator
	minorDirty bool
	patchDirty bool
	dirty      bool
}

// rangeCvRegex mirrors Masterminds' cvRegex for constraint version bodies,
// including its odd character class, so the shapes accepted here are the same
// shapes semver.NewConstraint already accepted.
const rangeCvRegex = `v?([0-9|x|X|\*]+)(\.[0-9|x|X|\*]+)?(\.[0-9|x|X|\*]+)?` +
	`(-([0-9A-Za-z\-]+(\.[0-9A-Za-z\-]+)*))?` +
	`(\+([0-9A-Za-z\-]+(\.[0-9A-Za-z\-]+)*))?`

var (
	// rangeRewriteRe mirrors Masterminds' constraintRangeRegex hyphen-range
	// rewrite into ">= A, <= B".
	rangeRewriteRe = regexp.MustCompile(`\s*(` + rangeCvRegex + `)\s+-\s+(` + rangeCvRegex + `)\s*`)
	// rangeFindRe mirrors Masterminds' findConstraintRegex with operators
	// ordered longest-first. Groups: 1 operator, 2 whole version, then the
	// cvRegex groups (3 major, 4 ".minor", 5 ".patch", 6 "-pre", 9 "+meta").
	rangeFindRe = regexp.MustCompile(`^((?:!=|>=|=>|<=|=<|~>|~|\^|=|>|<)?)\s*(` + rangeCvRegex + `)`)
)

// satisfiesRange reports whether v satisfies the range using full SemVer
// ordering, or an error if the range contains a shape this evaluator does not
// accept (the NewConstraint parse gate rejects malformed ranges first, so
// this can only fail closed on previously-rejected input).
func satisfiesRange(v *semver.Version, rangeStr string) (bool, error) {
	rewritten := rangeRewriteRe.ReplaceAllString(rangeStr, ">= ${1}, <= ${11} ")
	for _, seg := range strings.Split(rewritten, "||") {
		comps, err := parseRangeSegment(seg)
		if err != nil {
			return false, err
		}
		all := true
		for _, c := range comps {
			if !c.satisfiedBy(v) {
				all = false
				break
			}
		}
		if all {
			return true, nil
		}
	}
	return false, nil
}

func isRangeSeparator(c byte) bool {
	switch c {
	case ',', ' ', '\t', '\n', '\f', '\r', '\v':
		return true
	default:
		return false
	}
}

func isRangeX(x string) bool {
	switch x {
	case "x", "*", "X":
		return true
	default:
		return false
	}
}

func normalizeRangeOp(op string) string {
	switch op {
	case "=>":
		return ">="
	case "=<":
		return "<="
	case "~>":
		return "~"
	default:
		return op
	}
}

// parseRangeSegment tokenizes one OR segment into its ANDed comparators,
// mirroring Masterminds' parseConstraint padding rules (wildcards become 0).
func parseRangeSegment(seg string) ([]rangeComparator, error) {
	var comps []rangeComparator
	for pos := 0; pos < len(seg); {
		for pos < len(seg) && isRangeSeparator(seg[pos]) {
			pos++
		}
		if pos >= len(seg) {
			break
		}
		m := rangeFindRe.FindStringSubmatch(seg[pos:])
		if m == nil {
			return nil, fmt.Errorf("improper constraint: %s", seg)
		}
		comp, err := newRangeComparator(m)
		if err != nil {
			return nil, err
		}
		comps = append(comps, comp)
		pos += len(m[0])
	}
	if len(comps) == 0 {
		// Masterminds treats an empty comparator as "any" (tilde 0.0.0).
		return []rangeComparator{{
			op:    "",
			con:   semver.MustParse("0.0.0"),
			orig:  "",
			dirty: true,
		}}, nil
	}
	return comps, nil
}

func newRangeComparator(m []string) (rangeComparator, error) {
	comp := rangeComparator{op: normalizeRangeOp(m[1]), orig: m[2]}
	major, minor, patch, dashPre := m[3], m[4], m[5], m[6]
	var ver string
	switch {
	case isRangeX(major) || major == "":
		ver = "0.0.0" + dashPre
		comp.dirty = true
	case isRangeX(strings.TrimPrefix(minor, ".")) || minor == "":
		comp.minorDirty, comp.dirty = true, true
		ver = major + ".0.0" + dashPre
	case isRangeX(strings.TrimPrefix(patch, ".")) || patch == "":
		comp.patchDirty, comp.dirty = true, true
		ver = major + minor + ".0" + dashPre
	default:
		ver = m[2]
	}
	con, err := semver.NewVersion(ver)
	if err != nil {
		return rangeComparator{}, fmt.Errorf("constraint Parser Error")
	}
	comp.con = con
	return comp, nil
}

// satisfiedBy mirrors the Masterminds comparator functions, with the
// prerelease-exclusion gate ("prerelease version but release-only constraint")
// removed so ordering always uses full SemVer comparison.
func (c rangeComparator) satisfiedBy(v *semver.Version) bool {
	switch c.op {
	case ">=":
		return v.Compare(c.con) >= 0
	case ">":
		if !c.dirty {
			return v.Compare(c.con) > 0
		}
		if v.Major() > c.con.Major() {
			return true
		}
		if v.Major() < c.con.Major() {
			return false
		}
		if c.minorDirty {
			// "> 11" excludes the whole 11.x band.
			return false
		}
		if c.patchDirty {
			return v.Minor() > c.con.Minor()
		}
		return v.Compare(c.con) > 0
	case "<":
		return v.Compare(c.con) < 0
	case "<=":
		if !c.dirty {
			return v.Compare(c.con) <= 0
		}
		if v.Major() > c.con.Major() {
			return false
		}
		if v.Major() == c.con.Major() && v.Minor() > c.con.Minor() && !c.minorDirty {
			return false
		}
		return true
	case "!=":
		if c.dirty {
			if c.con.Major() != v.Major() {
				return true
			}
			if c.con.Minor() != v.Minor() && !c.minorDirty {
				return true
			}
			if c.minorDirty {
				return false
			}
			if c.con.Patch() != v.Patch() && !c.patchDirty {
				return true
			}
			if c.patchDirty {
				if v.Prerelease() != "" || c.con.Prerelease() != "" {
					return rangePrereleaseNotEqual(v.Prerelease(), c.con.Prerelease())
				}
				return false
			}
		}
		return !v.Equal(c.con)
	case "~":
		return c.satisfiedTilde(v)
	case "^":
		return c.satisfiedCaret(v)
	default: // "" and "="
		if c.dirty {
			return c.satisfiedTilde(v)
		}
		return v.Equal(c.con)
	}
}

// satisfiedTilde mirrors constraintTilde.
func (c rangeComparator) satisfiedTilde(v *semver.Version) bool {
	if v.LessThan(c.con) {
		return false
	}
	// ~0.0.0 is equivalent to >= 0.0.0.
	if c.con.Major() == 0 && c.con.Minor() == 0 && c.con.Patch() == 0 &&
		!c.minorDirty && !c.patchDirty {
		return true
	}
	if v.Major() != c.con.Major() {
		return false
	}
	if v.Minor() != c.con.Minor() && !c.minorDirty {
		return false
	}
	return true
}

// satisfiedCaret mirrors constraintCaret.
func (c rangeComparator) satisfiedCaret(v *semver.Version) bool {
	if v.LessThan(c.con) {
		return false
	}
	if c.con.Major() > 0 || c.minorDirty {
		return v.Major() == c.con.Major()
	}
	if c.con.Major() == 0 && v.Major() > 0 {
		return false
	}
	if c.con.Minor() > 0 || c.patchDirty {
		return v.Minor() == c.con.Minor()
	}
	if c.con.Minor() == 0 && v.Minor() > 0 {
		return false
	}
	return c.con.Patch() == v.Patch()
}

// rangePrereleaseNotEqual reports whether two prerelease identifiers differ
// under SemVer ordering (empty means no prerelease, which is never equal to
// a non-empty one).
func rangePrereleaseNotEqual(a, b string) bool {
	if a == b {
		return false
	}
	if a == "" || b == "" {
		return true
	}
	x, err := semver.NewVersion("0.0.0-" + a)
	if err != nil {
		return true
	}
	y, err := semver.NewVersion("0.0.0-" + b)
	if err != nil {
		return true
	}
	return x.Compare(y) != 0
}
