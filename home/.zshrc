#
# ~/.zshrc - Versión Robusta (Host & Containers)
#
# Si no es interactivo, salir
[[ $- != *i* ]] && return

# --- ESTADO DE ZSH ---
# El repo no versiona este directorio: sin él no hay historial ni dump de completions.
[[ -d "$HOME/.config/zsh" ]] || mkdir -p "$HOME/.config/zsh"

# --- VARIABLES DE ENTORNO ---
export EDITOR="nvim"
export PATH="$HOME/.local/bin:$PATH"
export YAZI_IMAGE_ADAPTER=kitty
export NIXPKGS_ALLOW_UNFREE=1

# Configuración Wayland/Qt (Solo si estamos en el host)
if [[ -z "$CONTAINER_ID" ]]; then
    export QT_QPA_PLATFORM=wayland
    export QT_QPA_PLATFORMTHEME=qt5ct
    export QT_STYLE_OVERRIDE=kvantum
fi


# --- DETECCIÓN DE HERRAMIENTAS ---

# Bun
if [[ -d "$HOME/.bun" ]]; then
    export BUN_INSTALL="$HOME/.bun"
    export PATH="$BUN_INSTALL/bin:$PATH"
fi

# FNM (Node Manager) - Solo cargar si el binario existe
if (( $+commands[fnm] )); then
    eval "$(fnm env)"
fi

# Zoxide (Sustituto de cd)
if (( $+commands[zoxide] )); then
    eval "$(zoxide init zsh)"
fi

# Oh My Posh (Prompt)
# Asumimos que está en ~/.local/bin que ya agregamos al PATH
if (( $+commands[oh-my-posh] )); then
    eval "$(oh-my-posh init zsh --config "~/oh-my-posh/tokyonight_storm.omp.json")"
else
    # Prompt minimalista de respaldo si no hay OhMyPosh
    PS1='[%n@%m %W]\$ '
fi

if (( $+commands[direnv] )); then
    eval "$(direnv hook zsh)"
fi
# --- ALIAS INTELIGENTES ---
# Solo usamos eza/bat si están instalados, si no, volvemos a los básicos
if (( $+commands[eza] )); then
    alias ls='eza --icons=always --color=always -a'
    alias ll='eza --icons=always --color=always -la'
else    alias ls='ls --color=auto -a'
    alias ll='ls -la'
fi

if (( $+commands[bat] )); then
    alias cat="bat --theme=base16"
else
    alias cat="cat"
fi

alias grep='grep --color=auto'
# --- PLUGINS (Carga Segura) ---
# --- COMPLETION ---
#
for plugin in \
    "$HOME/.zsh_plugins/zsh-autosuggestions/zsh-autosuggestions.zsh" \
    "$HOME/.zsh_plugins/zsh-syntax-highlighting/zsh-syntax-highlighting.zsh" \
    "$HOME/.zsh_plugins/zsh-history-substring-search/zsh-history-substring-search.zsh"
do
    [[ -f "$plugin" ]] && source "$plugin"
done

autoload -Uz compinit

local zcompdump="$HOME/.config/zsh/zcompdump"

# Un dump de más de 24 horas dispara el compinit completo; uno fresco usa la vía rápida.
# El qualifier va en forma normal porque la variante `(#q...)` exige una option de globbing global.
local -a old_zcompdump
old_zcompdump=("$zcompdump"(Nmh+24))

if [[ ! -f "$zcompdump" ]] || (( $#old_zcompdump )); then
    compinit -i -d "$zcompdump"
    # compinit no reescribe un dump que sigue siendo válido: sin este toque su mtime no avanza
    # y el test de edad nunca vuelve a dar falso, dejando la vía lenta pegada para siempre.
    [[ -f "$zcompdump" ]] && touch "$zcompdump"
else
    compinit -C -d "$zcompdump"
fi

if [[ ! -f "${zcompdump}.zwc" || "$zcompdump" -nt "${zcompdump}.zwc" ]]; then
    zcompile -U "$zcompdump"
fi

# fzf-tab envuelve los widgets de completions: debe cargarse después de compinit.
[[ -f "$HOME/.zsh_plugins/fzf-tab/fzf-tab.zsh" ]] && source "$HOME/.zsh_plugins/fzf-tab/fzf-tab.zsh"


autoload -Uz add-zsh-hook
autoload -Uz vcs_info
precmd () { vcs_info }
_comp_options+=(globdots)

zstyle ':completion:*' menu select
zstyle ':completion:*:descriptions' format '[%d]'
zstyle ':completion:*' list-colors ${(s.:.)LS_COLORS}
zstyle ':completion:*' matcher-list \
		'm:{a-zA-Z}={A-Za-z}' \
		'+r:|[._-]=* r:|=*' \
		'+l:|=*'
zstyle ':vcs_info:*' formats ' %B%s-[%F{magenta}%f %F{yellow}%b%f]-'
zstyle ':fzf-tab:*' fzf-flags --style=full --height=90% --pointer '>' \
                --color 'pointer:green:bold,bg+:-1:,fg+:green:bold,info:blue:bold,marker:yellow:bold,hl:gray:bold,hl+:yellow:bold' \
                --input-label ' Search ' --color 'input-border:blue,input-label:blue:bold' \
                --list-label ' Results ' --color 'list-border:green,list-label:green:bold' \
                --preview-label ' Preview ' --color 'preview-border:magenta,preview-label:magenta:bold'
zstyle ':fzf-tab:complete:cd:*' fzf-preview 'eza -1 --icons=always --color=always -a $realpath'
zstyle ':fzf-tab:complete:eza:*' fzf-preview 'eza -1 --icons=always --color=always -a $realpath'
zstyle ':fzf-tab:complete:bat:*' fzf-preview 'bat --color=always --theme=base16 $realpath'
zstyle ':fzf-tab:*' fzf-bindings 'space:accept'
zstyle ':fzf-tab:*' accept-line enter



# --- BINDKEYS ---
bindkey '^[[A' history-substring-search-up
bindkey '^[[B' history-substring-search-down
bindkey '^[[3~' delete-char
bindkey "^[[H" beginning-of-line
bindkey "^[[F" end-of-line

# --- FUNCIONES DE TÍTULO ---
function xterm_title_precmd () {
    print -Pn -- '\e]2;%n@%m %~\a'
}
function xterm_title_preexec () {
    print -Pn -- '\e]2;%n@%m %~ %# ' && print -n -- "${(q)1}\a"
}

if [[ "$TERM" == (kitty*|alacritty*|tmux*|screen*|xterm*) ]]; then
    autoload -Uz add-zsh-hook
    add-zsh-hook -Uz precmd xterm_title_precmd
    add-zsh-hook -Uz preexec xterm_title_preexec
fi

# --- MANTENIMIENTO (Solo Host) ---
if [[ -z "$CONTAINER_ID" ]]; then
    alias mirrors="sudo reflector --latest 5 --country 'United States' --age 6 --sort rate --save /etc/pacman.d/mirrorlist"
    alias update="paru -Syu --nocombinedupgrade"
    alias grub-update="sudo grub-mkconfig -o /boot/grub/grub.cfg"
fi

# --- HISTORIAL ---
HISTFILE=~/.config/zsh/zhistory
HISTSIZE=5000
SAVEHIST=5000
setopt appendhistory sharehistory hist_ignore_space hist_ignore_all_dups

# Added by LM Studio CLI (lms)
export PATH="$PATH:$HOME/.lmstudio/bin"
# End of LM Studio CLI section


# pnpm
export PNPM_HOME="$HOME/.local/share/pnpm"
case ":$PATH:" in
  *":$PNPM_HOME:"*) ;;
  *) export PATH="$PNPM_HOME:$PATH" ;;
esac
# pnpm end


# Added by Antigravity CLI installer
# ($HOME/.local/bin ya se agrega al PATH al comienzo de este archivo.)

# SSH agent
export SSH_AUTH_SOCK="$HOME/.ssh/agent.sock"
if ! pgrep -u "$USER" ssh-agent > /dev/null; then
	rm -rf "$SSH_AUTH_SOCK"
	ssh-agent -a "$SSH_AUTH_SOCK" > /dev/null
fi

# Agrega la clave con el agente ya arrancado o recién arrancado, sólo si el agente no tiene
# ninguna identidad cargada: eso es lo que comprueba `ssh-add -l`. Es una simplificación
# deliberada, no una comparación de huellas: un agente con otra clave no recibe id_ed25519.
if ! ssh-add -l > /dev/null 2>&1; then
	ssh-add -t 8h ~/.ssh/id_ed25519 2>/dev/null
fi

# --- ESCAPE LOCAL ---
# Archivo propio de esta máquina. La edición lo declara user-owned y nunca lo
# gestiona, así que lo que agregues acá —bloques de instaladores de terceros,
# alias, rutas— no puede convertirse en drift ni perderse en una actualización.
if [[ -f "$HOME/.zshrc.local" ]]; then
	source "$HOME/.zshrc.local"
fi
