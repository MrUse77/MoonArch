#!/usr/bin/env bash
set -euo pipefail

# Prunes the Selene submodule scaffolding from a MoonArch config payload so the
# edition carries only runtime content (spec odd/tasks/component-pin-1.0.md,
# S2/S4/S5). The prune must happen in the build, before the manifest catalog is
# built: the CLI's `manifestDeclaresRoot` rejects any managed source that is
# absent from the catalog, so exclusions applied at `config apply` time break
# admission.
#
# One single explicit exclusion list — no globs that could eat runtime content.
# The list is always scoped to home/.config/quickshell/selene/, never repo-wide,
# and after the guards below nothing is ever resolved or deleted outside the
# given payload root.

usage() {
    printf 'usage: prune-payload.sh <payload-root>\n' >&2
    exit 2
}

[[ $# -eq 1 ]] || usage
payload_root=$1

if [[ ! -d "$payload_root" ]]; then
    printf 'prune-payload: payload root does not exist or is not a directory: %s\n' \
        "$payload_root" >&2
    exit 1
fi

# Canonical path, still the caller's payload root.
payload_root=$(cd -- "$payload_root" && pwd -P)

# The payload-wide .git sweep would delete the caller's version-control
# metadata, so a root carrying its own .git entry — a repository or a linked
# worktree — is refused: the produced payload (a `cp -a` of home/assets)
# never has a top-level .git.
if [[ -e "$payload_root/.git" ]]; then
    printf 'prune-payload: refusing a payload root that is a git repository or worktree: %s\n' \
        "$payload_root" >&2
    exit 1
fi

selene="$payload_root/home/.config/quickshell/selene"

if [[ ! -d "$selene" ]]; then
    printf 'prune-payload: Selene shell dir is missing from the payload: %s\n' \
        "$selene" >&2
    exit 1
fi

# A produced payload ships the shell as a real directory. `rm -rf` removes a
# symlinked *entry* as a bare link, but a symlinked shell *dir* would make
# every exclusion target resolve through the link, so it is refused outright.
if [[ -L "$selene" ]]; then
    printf 'prune-payload: refusing a Selene shell dir that is a symlink: %s\n' \
        "$selene" >&2
    exit 1
fi

# Resolve the shell dir through any symlinked parents (home/.config/… could
# themselves be links) and require the resolved path to stay strictly inside
# the canonical payload root.
if ! selene=$(cd -- "$selene" && pwd -P); then
    printf 'prune-payload: cannot resolve the Selene shell dir: %s\n' \
        "$payload_root/home/.config/quickshell/selene" >&2
    exit 1
fi
if [[ "$selene" != "$payload_root"/* ]]; then
    printf 'prune-payload: refusing a Selene shell dir that resolves outside the payload root: %s\n' \
        "$selene" >&2
    exit 1
fi

# Submodule scaffolding at v0.1.0 that must not reach the user's ~/.config.
exclusions=(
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

# Runtime payload that must survive; the shell is unusable without it and the
# next slice reads VERSION to declare the component. The guard is typed, like
# the test suite's invariant: required files must be non-empty regular files
# and required dirs must be directories — `-e` would accept an empty VERSION
# or a regular file named Components.
required_files=(
    VERSION
    shell.qml
    shell.json
    README.md
    ROADMAP.md
)
required_dirs=(
    Components
    Modules
    Services
)

# Each entry is resolved strictly under the canonical, real-dir selene path,
# so `rm -rf` on a link entry only unlinks the link itself.
for entry in "${exclusions[@]}"; do
    target="$selene/$entry"
    if [[ -e "$target" || -L "$target" ]]; then
        rm -rf -- "$target"
    fi
done

# Keep the .git sweep payload-wide, but rooted at the payload root only.
find "$payload_root" -name .git -exec rm -rf -- {} +

for entry in "${required_files[@]}"; do
    if [[ ! -f "$selene/$entry" || ! -s "$selene/$entry" ]]; then
        printf 'prune-payload: required runtime file missing, empty, or not a regular file after prune: %s\n' \
            "home/.config/quickshell/selene/$entry" >&2
        exit 1
    fi
done

for entry in "${required_dirs[@]}"; do
    if [[ ! -d "$selene/$entry" ]]; then
        printf 'prune-payload: required runtime directory missing or not a directory after prune: %s\n' \
            "home/.config/quickshell/selene/$entry" >&2
        exit 1
    fi
done
