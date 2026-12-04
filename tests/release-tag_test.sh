#!/usr/bin/env bash
set -euo pipefail

repo_root="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)"
script="$repo_root/scripts/validate-release-tag.sh"
workflow="$repo_root/.github/workflows/release.yml"
ci="$repo_root/.github/workflows/ci.yml"

fail() {
    printf 'FAIL: %s\n' "$*" >&2
    return 1
}

expect_verdict() {
    local tag="$1" expected="$2" verdict
    if ! verdict="$(bash "$script" "$tag")"; then
        fail "tag '$tag' was rejected, expected verdict '$expected'"
    fi
    [[ "$verdict" == "$expected" ]] ||
        fail "tag '$tag' classified as '$verdict', expected '$expected'"
}

expect_rejection() {
    local tag="$1" out err rc
    out="$(mktemp)"
    err="$(mktemp)"
    set +e
    bash "$script" "$tag" >"$out" 2>"$err"
    rc=$?
    set -e
    if [ "$rc" -eq 0 ]; then
        fail "tag '$tag' was accepted (verdict: '$(cat "$out")')"
    fi
    if [ -s "$out" ]; then
        fail "rejected tag '$tag' produced stdout: '$(cat "$out")'"
    fi
    if [ ! -s "$err" ]; then
        fail "rejected tag '$tag' produced no stderr reason"
    fi
    grep -Fq "$tag" "$err" ||
        fail "rejection reason for '$tag' does not name the tag: $(cat "$err")"
    rm -f "$out" "$err"
}

# --- Acceptances ------------------------------------------------------------
expect_verdict 'v1.2.3' stable
expect_verdict 'v0.0.0' stable
expect_verdict 'v10.20.30' stable
expect_verdict 'v1.0.0-rc1' prerelease
expect_verdict 'v1.2.3-rc10' prerelease

# --- Suffix rejections: nothing after '-rcN' is tolerated -------------------
expect_rejection 'v1.2.3-rc1-extra'
expect_rejection 'v1.2.3-rc'
expect_rejection 'v1.2.3-rc0'
expect_rejection 'v1.2.3-RC1'
expect_rejection 'v1.2.3-alpha1'
expect_rejection 'v1.2.3-beta2'

# --- Leading zeros are rejected beyond a single 0 ---------------------------
expect_rejection 'v01.2.3'
expect_rejection 'v1.02.3'
expect_rejection 'v1.2.03'
expect_rejection 'v1.2.3-rc01'

# --- Malformed tags are rejected --------------------------------------------
expect_rejection 'v1.2'
expect_rejection 'v1.2.3.4'
expect_rejection '1.2.3'
expect_rejection 'config-v1.2.3'
expect_rejection 'latest'
expect_rejection ''

# --- Missing argument --------------------------------------------------------
if bash "$script" >/dev/null 2>&1; then
    fail 'a missing tag argument was accepted'
fi

# --- Wiring ------------------------------------------------------------------
grep -Fq 'scripts/validate-release-tag.sh' "$workflow" ||
    fail 'release workflow does not invoke the tag validation script'
grep -Fq -- '--prerelease' "$workflow" ||
    fail 'release workflow never marks releases as prereleases'
grep -Fq 'tests/release-tag_test.sh' "$ci" ||
    fail 'CI config filter does not watch the release tag test'

printf 'PASS: release tag classification (stable/prerelease)\n'
