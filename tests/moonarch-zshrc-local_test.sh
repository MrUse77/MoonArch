#!/usr/bin/env bash
# El archivo local de escape de zsh: la edición declara ~/.zshrc.local como
# user-owned y el .zshrc lo sourcea sólo si existe. Eso es lo que evita que un
# bloque que agregue un instalador de terceros caiga dentro de un target
# gestionado y derive en drift.
set -euo pipefail

repo_root="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd -P)"
zshrc="$repo_root/home/.zshrc"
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

# 1. La ruta está declarada user-owned: se poda del target, así que editarla no
#    cuenta como drift y un artefacto que la traiga no la vuelve a imponer.
check "la ruta está declarada user-owned" \
  grep -qF '"home/.zshrc.local"' "$repo_root/cli/pkg/release/userowned.go"

if ! command -v zsh >/dev/null 2>&1; then
  echo "SKIP: zsh no está instalado en este entorno"
  exit 0
fi

# 2. El .zshrc real, corrido interactivo en un HOME temporal, carga el archivo
#    local cuando existe y no falla cuando no está. ZDOTDIR se fija al mismo
#    directorio: si el entorno lo trae exportado, zsh lee otro startup file y
#    el test pasaría sin ejercitar el candidato.
tmp_dir="$(mktemp -d)"
trap 'rm -rf "$tmp_dir"' EXIT
cp "$zshrc" "$tmp_dir/.zshrc"
probe='print -r -- "${MOONARCH_LOCAL_ESCAPE:-missing}"'

printf 'export MOONARCH_LOCAL_ESCAPE=loaded\n' >"$tmp_dir/.zshrc.local"
loaded="$(HOME="$tmp_dir" ZDOTDIR="$tmp_dir" timeout 20 zsh -i -c "$probe" 2>/dev/null | tail -1 || true)"
check "con archivo local, el .zshrc lo carga" test "$loaded" = "loaded"

rm -f "$tmp_dir/.zshrc.local"
absent="$(HOME="$tmp_dir" ZDOTDIR="$tmp_dir" timeout 20 zsh -i -c "$probe" 2>/dev/null | tail -1 || true)"
check "sin archivo local, el .zshrc no falla ni inventa" test "$absent" = "missing"

# 3. Sourcear el .zshrc sin el archivo local no deja status 1: un caller con
#    set -e no puede abortar por una ausencia que es el caso normal.
source_status="$(HOME="$tmp_dir" ZDOTDIR="$tmp_dir" timeout 20 zsh -i -c 'source "$HOME/.zshrc"; print -r -- "status=$?"' 2>/dev/null | tail -1 || true)"
check "sin archivo local, sourcear el .zshrc devuelve 0" test "$source_status" = "status=0"

if [[ $failures -gt 0 ]]; then
  printf '\nFallaron %d comprobaciones del archivo local de zsh.\n' "$failures" >&2
  exit 1
fi

echo "Contrato del archivo local de zsh validado."
