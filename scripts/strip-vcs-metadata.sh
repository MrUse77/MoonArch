#!/usr/bin/env bash
set -euo pipefail

# Strips the version-control metadata of the surviving submodules (nvim, the
# hypr plugin, the zsh plugins) from a MoonArch config payload: a `cp -a` of
# home/ copies each submodule's Git worktree — a `.git` directory or a
# gitdir-pointing `.git` file — and without this sweep that metadata enters
# the artifact, gets cataloged, and lands in the user's ~/.config.
#
# The sweep must happen in the build, before the manifest catalog is built:
# once cataloged, the CLI's `manifestDeclaresRoot` rejects any managed source
# that is absent from the catalog, so a later exclusion cannot retract it.
#
# Same guard posture as the deleted prune-payload.sh: one explicit payload
# root, resolved once, and nothing is ever removed outside it. The payload
# (a `cp -a` of home/assets) never carries a top-level `.git`, so a root that
# has one is the caller's repository or linked worktree — refuse it instead of
# deleting the caller's VCS metadata.

usage() {
    printf 'usage: strip-vcs-metadata.sh <payload-root>\n' >&2
    exit 2
}

[[ $# -eq 1 ]] || usage
payload_root=$1

if [[ ! -d "$payload_root" ]]; then
    printf 'strip-vcs-metadata: payload root does not exist or is not a directory: %s\n' \
        "$payload_root" >&2
    exit 1
fi

# Canonical path, still the caller's payload root.
payload_root=$(cd -- "$payload_root" && pwd -P)

# The payload-wide sweep deletes every `.git` entry beneath the root, so a
# root carrying its own `.git` entry — a repository, or a linked worktree
# whose `.git` is a file — would lose the caller's VCS metadata. `-L` covers a
# broken `.git` symlink that `-e` would miss.
if [[ -e "$payload_root/.git" || -L "$payload_root/.git" ]]; then
    printf 'strip-vcs-metadata: refusing a payload root that is a git repository or worktree: %s\n' \
        "$payload_root" >&2
    exit 1
fi

# `rm -rf --` on a matched entry removes a `.git` directory with its contents
# and unlinks a `.git` file or symlink as a bare entry; find never resolves
# through a matched link.
find "$payload_root" -name .git -exec rm -rf -- {} +
