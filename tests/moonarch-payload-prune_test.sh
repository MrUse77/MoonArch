#!/usr/bin/env bash
set -euo pipefail

repo_root="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)"
prune="${PRUNE_SCRIPT:-$repo_root/scripts/prune-payload.sh}"

pass_count=0

fail() {
    printf 'FAIL: %s\n' "$*" >&2
    exit 1
}

assert_success() {
    "$@" || fail "command failed: $*"
}

assert_eq() {
    [[ "$1" == "$2" ]] || fail "expected '$2', got '$1'"
}

# Scaffolding shipped by the Selene submodule at v0.1.0 that must never reach
# the user's ~/.config (spec odd/tasks/component-pin-1.0.md S2/S5).
scaffolding=(
    openspec
    odd
    tests
    .github
    install.sh
    uninstall.sh
    scripts
    design
    .zcode
    .gitignore
)

# Runtime payload of the shell that must survive the prune, including VERSION,
# which the next slice reads to declare the component.
runtime=(
    VERSION
    shell.qml
    shell.json
    Components
    Modules
    Services
    README.md
    ROADMAP.md
)

new_case() {
    case_dir="$(mktemp -d)"
    payload="$case_dir/payload"
    selene="$payload/home/.config/quickshell/selene"
}

build_fixture() {
    # Selene scaffolding.
    mkdir -p \
        "$selene/openspec/specs" \
        "$selene/odd/tasks" \
        "$selene/tests" \
        "$selene/.github/workflows" \
        "$selene/scripts" \
        "$selene/design" \
        "$selene/.zcode/skills/openspec-propose"
    printf 'spec\n' > "$selene/openspec/specs/shell.md"
    printf 'task\n' > "$selene/odd/tasks/component-pin-1.0.md"
    printf 'test\n' > "$selene/tests/smoke_test.sh"
    printf 'ci\n' > "$selene/.github/workflows/ci.yml"
    printf '#!/usr/bin/env bash\n' > "$selene/install.sh"
    printf '#!/usr/bin/env bash\n' > "$selene/uninstall.sh"
    printf 'prefix\n' > "$selene/scripts/prefix.sh"
    printf 'notes\n' > "$selene/design/notes.md"
    printf 'skill\n' > "$selene/.zcode/skills/openspec-propose/SKILL.md"
    printf 'metadata\n' > "$selene/.gitignore"

    # Selene runtime payload.
    mkdir -p "$selene/Components" "$selene/Modules" "$selene/Services"
    printf '0.1.0\n' > "$selene/VERSION"
    printf 'import QtQuick\n' > "$selene/shell.qml"
    printf '{}\n' > "$selene/shell.json"
    printf 'bar\n' > "$selene/Components/bar.qml"
    printf 'module\n' > "$selene/Modules/module.qml"
    printf 'service\n' > "$selene/Services/service.qml"
    printf 'readme\n' > "$selene/README.md"
    printf 'roadmap\n' > "$selene/ROADMAP.md"

    # Submodule git dir (as cp -a would copy it) and a worktree-style .git file.
    mkdir -p "$selene/.git/objects"
    printf 'ref\n' > "$selene/.git/HEAD"
    mkdir -p "$payload/assets"
    printf 'gitfile\n' > "$payload/assets/.git"

    # Unrelated payload content that must survive untouched.
    mkdir -p "$payload/home/.config/hypr"
    printf 'hypr\n' > "$payload/home/.config/hypr/hyprland.conf"
    printf 'asset\n' > "$payload/assets/themes.png"

    # Canary outside the payload root: the prune must never delete beyond it.
    mkdir -p "$case_dir/outside"
    printf 'canary\n' > "$case_dir/outside/.git"
}

assert_absent() {
    [[ ! -e "$1" && ! -L "$1" ]] || fail "scaffolding survived the prune: $1"
}

assert_present_file() {
    [[ -s "$1" ]] || fail "runtime file missing or empty after prune: $1"
}

assert_present_dir() {
    [[ -d "$1" ]] || fail "runtime dir missing after prune: $1"
}

run_prune() {
    bash "$prune" "$@"
}

assert_scaffolding_gone() {
    local entry
    for entry in "${scaffolding[@]}"; do
        assert_absent "$selene/$entry"
    done
}

assert_runtime_kept() {
    local entry
    for entry in "${runtime[@]}"; do
        case "$entry" in
            Components|Modules|Services) assert_present_dir "$selene/$entry" ;;
            *) assert_present_file "$selene/$entry" ;;
        esac
    done
}

# Every scaffolding path is gone, every runtime path survives, unrelated
# payload content and anything outside the payload root are untouched, and no
# .git object is left anywhere inside the payload.
new_case
build_fixture
assert_success run_prune "$payload"
assert_scaffolding_gone
assert_runtime_kept
[[ -f "$payload/home/.config/hypr/hyprland.conf" ]] || fail 'unrelated home/.config/hypr was pruned'
[[ -f "$payload/assets/themes.png" ]] || fail 'unrelated assets/ was pruned'
[[ -f "$case_dir/outside/.git" ]] || fail 'the prune deleted outside the payload root'
[[ -z "$(find "$payload" -name .git)" ]] || fail 'a .git object survived inside the payload'
printf 'PASS: scaffolding is pruned and the runtime payload survives\n'
pass_count=$((pass_count + 1))

# Running the prune a second time changes nothing and still exits 0.
new_case
build_fixture
assert_success run_prune "$payload"
snapshot_before="$(find "$payload" -printf '%y %p\n' | sort | sha256sum)"
assert_success run_prune "$payload"
snapshot_after="$(find "$payload" -printf '%y %p\n' | sort | sha256sum)"
assert_eq "$snapshot_after" "$snapshot_before"
assert_scaffolding_gone
assert_runtime_kept
printf 'PASS: the prune is idempotent\n'
pass_count=$((pass_count + 1))

# A missing payload root must fail loudly, not silently produce an empty prune.
new_case
build_fixture
error_output="$case_dir/error"
if run_prune "$case_dir/absent" 2>"$error_output"; then
    fail 'a missing payload root succeeded'
fi
grep -Fq "$case_dir/absent" "$error_output" || fail 'missing payload root error does not name the path'
printf 'PASS: a missing payload root fails loudly\n'
pass_count=$((pass_count + 1))

# A payload root that exists but is not a directory must also fail.
new_case
build_fixture
printf 'not a payload\n' > "$case_dir/payload-file"
error_output="$case_dir/error"
if run_prune "$case_dir/payload-file" 2>"$error_output"; then
    fail 'a non-directory payload root succeeded'
fi
grep -Fq "$case_dir/payload-file" "$error_output" || fail 'non-directory payload error does not name the path'
printf 'PASS: a non-directory payload root fails loudly\n'
pass_count=$((pass_count + 1))

# A payload whose shell lost a required runtime path must fail loudly after the
# prune instead of packaging an unusable shell.
new_case
build_fixture
rm "$selene/VERSION"
error_output="$case_dir/error"
if run_prune "$payload" 2>"$error_output"; then
    fail 'a payload missing a required runtime path succeeded'
fi
grep -Fq 'VERSION' "$error_output" || fail 'missing runtime path error does not name VERSION'
printf 'PASS: a payload missing a required runtime path fails loudly\n'
pass_count=$((pass_count + 1))

# A payload whose Selene shell dir is a symlink to a directory outside the
# payload must be refused: the exclusion loop must never resolve through the
# link and empty the target (the defect the find-sweep canary cannot catch).
new_case
build_fixture
rm -rf -- "$selene"
selene_target="$case_dir/outside/selene-target"
mkdir -p -- "$selene_target"
printf 'canary\n' > "$selene_target/canary.md"
printf 'installer\n' > "$selene_target/install.sh"
ln -s -- "$selene_target" "$selene"
canonical_root="$(cd -- "$payload" && pwd -P)"
canonical_selene="$canonical_root/home/.config/quickshell/selene"
error_output="$case_dir/error"
if run_prune "$payload" 2>"$error_output"; then
    fail 'a payload with a symlinked Selene shell dir succeeded'
fi
grep -Fq 'symlink' "$error_output" || fail 'symlinked Selene shell dir error does not name the reason'
grep -Fq "$canonical_selene" "$error_output" || fail 'symlinked Selene shell dir error does not name the path'
[[ -f "$selene_target/canary.md" ]] || fail "the prune emptied the symlinked shell dir target: $selene_target/canary.md"
[[ -f "$selene_target/install.sh" ]] || fail "the prune emptied the symlinked shell dir target: $selene_target/install.sh"
printf 'PASS: a symlinked Selene shell dir is refused with its target intact\n'
pass_count=$((pass_count + 1))

# A symlinked PARENT above the shell dir is the case the symlink check cannot
# see: `home/.config/quickshell` is the link and `selene` below it is a real
# directory, so only the canonical containment check can stop the escape. This
# scenario fails if that guard is removed, which the symlink scenario above
# does not.
new_case
excluded_target="$case_dir/outside-parent"
mkdir -p "$excluded_target/selene/openspec" "$excluded_target/selene/Services"
printf 'keep\n' > "$excluded_target/selene/openspec/canary.md"
printf 'keep\n' > "$excluded_target/selene/install.sh"
printf '0.1.0\n' > "$excluded_target/selene/VERSION"
mkdir -p "$payload/home/.config"
ln -s "$excluded_target" "$payload/home/.config/quickshell"
error_output="$case_dir/error"
if run_prune "$payload" 2>"$error_output"; then
    fail 'a shell dir reached through a symlinked parent succeeded'
fi
grep -Fq 'outside the payload root' "$error_output" \
    || fail 'symlinked-parent error does not name the containment reason'
[[ -f "$excluded_target/selene/openspec/canary.md" ]] \
    || fail 'the containment refusal deleted openspec/canary.md outside the payload root'
[[ -f "$excluded_target/selene/install.sh" ]] \
    || fail 'the containment refusal deleted install.sh outside the payload root'
printf 'PASS: a shell dir resolving outside the payload root is refused with its target intact\n'
pass_count=$((pass_count + 1))

# A payload root that is itself a git repository or linked worktree must be
# refused: the payload-wide .git sweep would otherwise delete the caller's
# version-control metadata instead of a disposable payload's scaffolding.
new_case
build_fixture
mkdir -p -- "$payload/.git"
printf 'ref\n' > "$payload/.git/HEAD"
canonical_root="$(cd -- "$payload" && pwd -P)"
error_output="$case_dir/error"
if run_prune "$payload" 2>"$error_output"; then
    fail 'a git worktree as payload root succeeded'
fi
grep -Fq 'git repository or worktree' "$error_output" || fail 'git worktree payload root error does not name the reason'
grep -Fq "$canonical_root" "$error_output" || fail 'git worktree payload root error does not name the path'
[[ -e "$payload/.git" ]] || fail 'the prune deleted the payload root .git'
printf 'PASS: a git worktree is refused as the payload root\n'
pass_count=$((pass_count + 1))

# An empty VERSION is not a usable runtime: the guard must treat it as a
# non-empty regular file, not just an existing path.
new_case
build_fixture
: > "$selene/VERSION"
error_output="$case_dir/error"
if run_prune "$payload" 2>"$error_output"; then
    fail 'a payload with an empty VERSION succeeded'
fi
grep -Fq 'VERSION' "$error_output" || fail 'empty VERSION error does not name VERSION'
grep -Fq 'home/.config/quickshell/selene/VERSION' "$error_output" || fail 'empty VERSION error does not name the path'
printf 'PASS: an empty VERSION fails the runtime guard\n'
pass_count=$((pass_count + 1))

# A regular file named Components is not a usable runtime either: the guard
# must require a directory, matching the test suite's own invariant.
new_case
build_fixture
rm -rf -- "$selene/Components"
printf 'not a directory\n' > "$selene/Components"
error_output="$case_dir/error"
if run_prune "$payload" 2>"$error_output"; then
    fail 'a payload whose Components is a regular file succeeded'
fi
grep -Fq 'Components' "$error_output" || fail 'regular-file Components error does not name Components'
grep -Fq 'home/.config/quickshell/selene/Components' "$error_output" || fail 'regular-file Components error does not name the path'
printf 'PASS: a regular-file Components fails the runtime guard\n'
pass_count=$((pass_count + 1))

rm -rf -- "$case_dir"

printf 'PASS: %d MoonArch payload prune scenarios\n' "$pass_count"
