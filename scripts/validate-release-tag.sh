#!/usr/bin/env bash
# Classify a release tag as 'stable' or 'prerelease'.
#
# Accepted forms:
#   vMAJOR.MINOR.PATCH       -> stable
#   vMAJOR.MINOR.PATCH-rcN   -> prerelease (N >= 1, nothing after the suffix)
#
# Every numeric component carries no leading zeros beyond a single 0:
# '0' is valid, '01' is not. The same rule applies to the rc number.
#
# On acceptance prints exactly one word (stable|prerelease) to stdout and
# exits 0. On rejection prints the reason to stderr and exits non-zero.
set -euo pipefail

tag="${1:-}"

stable_re='^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$'
prerelease_re='^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)-rc([1-9][0-9]*)$'

reject() {
    printf "::error::Tag '%s' does not match SemVer vMAJOR.MINOR.PATCH or vMAJOR.MINOR.PATCH-rcN: %s\n" \
        "$tag" "$1" >&2
    exit 1
}

if [ -z "$tag" ]; then
    tag='<missing>'
    reject 'no tag argument was supplied'
fi

if [[ "$tag" =~ $stable_re ]]; then
    printf 'stable\n'
    exit 0
fi

if [[ "$tag" =~ $prerelease_re ]]; then
    printf 'prerelease\n'
    exit 0
fi

reject 'expected vMAJOR.MINOR.PATCH or vMAJOR.MINOR.PATCH-rcN (N >= 1, no leading zeros)'
