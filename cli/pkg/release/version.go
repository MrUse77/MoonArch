package release

import (
	"regexp"
	"strings"

	"github.com/Masterminds/semver/v3"
)

// VersionIdentity is an exact configuration release identity. Tag is the exact
// "config-vMAJOR.MINOR.PATCH" selector; Digest is populated only after the
// artifact bytes have been admitted and verified.
type VersionIdentity struct {
	Tag    string
	Digest string
}

// configReleaseVersionRe matches the exact shapes config-vMAJOR.MINOR.PATCH
// and config-vMAJOR.MINOR.PATCH-rcN with strictly numeric segments. The rc
// number must start at 1 with no leading zeros; other prerelease forms,
// uppercase variants, and trailing suffixes do not match.
var configReleaseVersionRe = regexp.MustCompile(`^config-v[0-9]+\.[0-9]+\.[0-9]+(?:-rc[1-9][0-9]*)?$`)

// ParseConfigVersion accepts only an exact config-vMAJOR.MINOR.PATCH or
// config-vMAJOR.MINOR.PATCH-rcN configuration release tag. It rejects latest,
// channels, pins, other prerelease forms, build metadata, legacy v* CLI tags,
// bare "config", and malformed shapes. The returned identity carries the tag
// but no digest until admission.
func ParseConfigVersion(raw string) (VersionIdentity, error) {
	if !configReleaseVersionRe.MatchString(raw) {
		return VersionIdentity{}, &InvalidConfigVersionError{Value: raw}
	}
	// Strict semver re-validates the numeric core so shapes like
	// config-v01.2.3 (leading zeros) are rejected even though they match the
	// shape regex. SemVer ordering itself puts a prerelease below its stable
	// of the same number (1.0.0-rc1 < 1.0.0); no code path here compares
	// config versions by order, only by exact tag.
	if _, err := semver.StrictNewVersion(strings.TrimPrefix(raw, "config-v")); err != nil {
		return VersionIdentity{}, &InvalidConfigVersionError{Value: raw}
	}
	return VersionIdentity{Tag: raw}, nil
}

// VersionComparison is the semantic relationship between installed and latest.
type VersionComparison int

const (
	// InstalledOlder means the installed version is less than the latest release.
	InstalledOlder VersionComparison = iota
	// InstalledEqual means the installed version matches the latest release.
	InstalledEqual
	// InstalledNewer means the installed version is greater than the latest release.
	InstalledNewer
)

// CompareVersions parses both values as strict SemVer versions, strips at most one
// leading lowercase "v" prefix from each, and returns the semantic relationship
// between them. The ordering is full SemVer ordering, so prerelease suffixes
// participate: 0.2.9 < 0.3.0-rc1 < 0.3.0 < 1.0.0-rc2 < 1.0.0. An installed rc
// CLI therefore updates to its promoted stable release and is refused only
// when it is genuinely newer than the latest release. rc numbers are never
// special-cased: rcN identifiers compare the way SemVer defines alphanumeric
// identifiers (ASCII lexical, so rc10 < rc2), which is unreachable in
// practice because the latest CLI release endpoint only ever returns a
// stable tag.
func CompareVersions(installedRaw, latestRaw string) (VersionComparison, error) {
	installed, err := parseVersion(installedRaw, "installed version")
	if err != nil {
		return 0, err
	}
	latest, err := parseVersion(latestRaw, "release tag")
	if err != nil {
		return 0, err
	}

	switch {
	case installed.LessThan(latest):
		return InstalledOlder, nil
	case installed.Equal(latest):
		return InstalledEqual, nil
	default:
		return InstalledNewer, nil
	}
}

func parseVersion(raw, subject string) (*semver.Version, error) {
	normalized := strings.TrimPrefix(raw, "v")
	v, err := semver.StrictNewVersion(normalized)
	if err != nil {
		return nil, &InvalidVersionError{Subject: subject, Value: raw, Cause: err}
	}
	return v, nil
}
