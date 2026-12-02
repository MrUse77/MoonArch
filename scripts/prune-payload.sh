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
# and nothing is ever resolved or deleted outside the given payload root.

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
selene="$payload_root/home/.config/quickshell/selene"

if [[ ! -d "$selene" ]]; then
    printf 'prune-payload: Selene shell dir is missing from the payload: %s\n' \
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
# next slice reads VERSION to declare the component.
required=(
    VERSION
    shell.qml
    shell.json
    Components
    Modules
    Services
    README.md
    ROADMAP.md
)

for entry in "${exclusions[@]}"; do
    target="$selene/$entry"
    if [[ -e "$target" || -L "$target" ]]; then
        rm -rf -- "$target"
    fi
done

# Keep the .git sweep payload-wide, but rooted at the payload root only.
find "$payload_root" -name .git -exec rm -rf -- {} +

for entry in "${required[@]}"; do
    if [[ ! -e "$selene/$entry" ]]; then
        printf 'prune-payload: required runtime path missing after prune: %s\n' \
            "home/.config/quickshell/selene/$entry" >&2
        exit 1
    fi
done
