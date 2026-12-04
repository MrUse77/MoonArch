#!/usr/bin/env bash
# El barrido de metadatos de control de versiones del payload: los submódulos
# que sobreviven en el árbol (nvim, el plugin de hypr, los plugins de zsh)
# llevan su propio worktree de Git, y un payload construido con `cp -a` los
# copia tal cual. Sin el barrido, esa metadata entra al artefacto, se cataloga
# y aterriza en el ~/.config del usuario.
set -euo pipefail

repo_root="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)"
strip="$repo_root/scripts/strip-vcs-metadata.sh"
failures=0

check() {
  local name="$1"
  shift
  if "$@"; then
    printf 'PASS %s\n' "$name"
  else
    printf 'FAIL %s\n' "$name"
    failures=$((failures + 1))
  fi
}

tmp_dir="$(mktemp -d)"
trap 'rm -rf "$tmp_dir"' EXIT

# 1. Un payload con la metadata de un submódulo real (.git como directorio) y
#    de un submódulo materializado en otro lugar (.git como archivo gitdir:)
#    sale limpio: ambos .git desaparecen y el contenido unrelated sobrevive.
payload="$tmp_dir/payload"
mkdir -p \
  "$payload/home/.config/nvim/.git/refs/heads" \
  "$payload/home/.config/hypr/plugins/split-monitor-workspaces" \
  "$payload/home/.zsh_plugins/zsh-autosuggestions"
printf 'ref: refs/heads/main\n' >"$payload/home/.config/nvim/.git/HEAD"
printf 'commit\n' >"$payload/home/.config/nvim/.git/refs/heads/main"
printf 'gitdir: ../../.git/modules/split-monitor-workspaces\n' \
  >"$payload/home/.config/hypr/plugins/split-monitor-workspaces/.git"
printf 'plugin\n' >"$payload/home/.zsh_plugins/zsh-autosuggestions/autosuggestions.zsh"
printf 'config\n' >"$payload/home/.zshrc"

check "el barrido corre sobre un payload valido" \
  bash "$strip" "$payload"

check "el .git del submódulo materializado desaparece" \
  test ! -e "$payload/home/.config/nvim/.git"
check "el .git en archivo de un submódulo vinculado desaparece" \
  test ! -e "$payload/home/.config/hypr/plugins/split-monitor-workspaces/.git"
check "el archivo unrelated del submódulo sobrevive" \
  test -s "$payload/home/.zsh_plugins/zsh-autosuggestions/autosuggestions.zsh"
check "el contenido gestionado sobrevive" \
  test -s "$payload/home/.zshrc"

# 2. La guarda: un payload root que es worktree de Git (el .git del caller es
#    un archivo en la raíz) se rechaza sin tocar nada — el barrido nunca puede
#    borrar la metadata de control de versiones del propio caller.
worktree="$tmp_dir/worktree"
mkdir -p "$worktree/home"
printf 'gitdir: /somewhere/else/.git/worktrees/x\n' >"$worktree/.git"
printf 'config\n' >"$worktree/home/.zshrc"

if bash "$strip" "$worktree" >/dev/null 2>&1; then
  echo 'FAIL la guarda rechaza un payload root que es un worktree de Git'
  failures=$((failures + 1))
else
  printf 'PASS la guarda rechaza un payload root que es un worktree de Git\n'
fi
check "la guarda no toca la metadata del caller" test -f "$worktree/.git"
check "la guarda no borra el payload" test -s "$worktree/home/.zshrc"

# 3. La misma guarda para un payload root que es un repositorio completo.
repo="$tmp_dir/repo"
mkdir -p "$repo/.git/refs"
printf 'ref: refs/heads/main\n' >"$repo/.git/HEAD"
if bash "$strip" "$repo" >/dev/null 2>&1; then
  echo 'FAIL la guarda rechaza un payload root que es un repositorio de Git'
  failures=$((failures + 1))
else
  printf 'PASS la guarda rechaza un payload root que es un repositorio de Git\n'
fi
check "la guarda no borra el .git del repositorio" test -f "$repo/.git/HEAD"

if [[ $failures -gt 0 ]]; then
  printf '\nFallaron %d comprobaciones del barrido de metadatos de VCS.\n' "$failures" >&2
  exit 1
fi

echo "Contrato del barrido de metadatos de VCS validado."
