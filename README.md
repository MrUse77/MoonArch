# dotfiles

Configuración personal para Arch Linux con Hyprland.

> **Nota:** Este repo está diseñado para mi setup específico (GPU AMD, tema TokyoNight).
> El instalador te pregunta sobre las partes opcionales antes de hacer cualquier cosa.

## Vista previa

<p align="center">
  <img src="./assets/image1.png" alt="Preview 1" width="49%" />
  <img src="./assets/image2.png" alt="Preview 2" width="49%" />
</p>

## Stack

| Categoría | Herramienta |
|---|---|
| Compositor | Hyprland |
| Terminal | Ghostty + Zellij |
| Shell de login | Zsh + Oh My Posh |
| Shell de escritorio | Selene (Quickshell) |
| Editor | Neovim |
| Gestor de archivos | Thunar + Yazi |
| Tema | TokyoNight |
| Cursor | volantes_cursors |

> Selene cubre barra, lanzador, notificaciones, OSD, menú de sesión y dashboard.
> Eww, Dunst, Waybar y Rofi fueron retirados del repo, y sus paquetes ya no se
> ofrecen en el instalador. Selene deriva sus tokens del fragmento
> `quickshell.json` de cada bundle, con prioridad sobre la derivación desde
> `ghostty.conf`. El fragmento `waybar.css` ya no forma parte de un bundle.
>
> La shell **no es parte de los configs**: el instalador la instala como
> componente obligatorio ejecutando el `install.sh` propio de Selene en su
> tag de release más nuevo, y no se gestiona como target de stow ni viaja en
> el payload de las ediciones.
>
> El formato de temas — archivos obligatorios, los trece tokens y cómo se agrega un
> tema — está en [`docs/theme-format.md`](docs/theme-format.md).

---

## Instalación

### Requisitos previos

- Arch Linux (o derivado)
- Conexión a internet
- `quickshell-git` desde AUR — shell de escritorio Selene (`qs -c selene`)
- Hack Nerd Font instalada (iconos y tipografía de la barra)

> El flujo rápido no requiere Go ni Git: baja el binario ya compilado. En una máquina sin git, el propio instalador lo instala (con tu confirmación) antes de clonar el repo. La instalación manual de abajo sí necesita Go.

### Instalación rápida (un comando)

```bash
curl -fsSL https://raw.githubusercontent.com/MrUse77/dotfiles/main/scripts/install.sh | bash
```

Baja el binario `moonarch` de la **última release estable** (verificado por checksum, sin Go ni Git) y corre `moonarch install` con sus confirmaciones interactivas. El binario clona el repo en `~/.cache/dotfiles` si falta (siempre su propia versión, nunca `main`) e instala con backups y rollback. Para cambiar el destino del clon: `DOTFILES_DIR=~/otro/lugar moonarch install`. Para desarrollo, usá la instalación manual de abajo.

> La instalación ahora tiene dos pasos para los plugins de Hyprland: `install` instala paquetes y configuraciones, pero difiere `hyprpm` para no bloquear una sesión sin Hyprland. Si seleccionás `hypr-plugins`, iniciá Hyprland y ejecutá `moonarch plugins`.
>
> La instalación manual de abajo sigue siendo válida si preferís controlar cada paso.
>
> Si venís de una release candidate anterior (`moonarch-cli`), volvé a correr el mismo `install.sh`: limpia el directorio legado `~/.local/bin/moonarch/` y el binario viejo antes de instalar `moonarch`.

### Instalación manual

### 1. Clonar el repo

```bash
git clone --recurse-submodules https://github.com/MrUse77/dotfiles.git ~/.cache/dotfiles
```

> El flag `--recurse-submodules` es importante. Sin él los plugins de zsh y el
> config de neovim quedarán como carpetas vacías.

Si ya clonaste sin ese flag:

```bash
git submodule update --init --recursive
```

### 2. Compilar el instalador (requiere Go: `sudo pacman -S go`)

```bash
cd ~/.cache/dotfiles/cli
go build -o moonarch .
```

### 3. Correr el instalador

```bash
./moonarch install
```

El instalador va a preguntarte interactivamente:

1. ¿Estás seguro que querés modificar tu sistema?
2. Modo de instalación: **Usuario** (copia limpia)
3. ¿Tenés GPU AMD? (instala `corectrl`)
4. ¿Seleccionar plugins de Hyprland para instalarlos después con `moonarch plugins`?

Luego ejecuta automáticamente:

1. Actualizar el sistema e instalar `base-devel` y `git`
2. Instalar `paru` (AUR helper) si no está
3. Instalar todos los paquetes necesarios (oficiales + AUR)
4. Configurar `zsh` como shell por defecto
5. Inicializar submódulos de Git (plugins de zsh + Neovim)
6. Respaldar configs existentes en `~/.dots-backups/<runID>/` (los backups se retienen, no se borran)
7. Instalar configs en `~/.config/` y root files (`.zshrc`, `.gtkrc-2.0`, etc.) con transacción: cada target se respalda antes de mutar y, si algo falla, se restaura automáticamente desde el backup
8. Instalar fuentes y cursor theme + `fc-cache`
9. Aplicar temas GTK via `gsettings`
10. Habilitar servicios (`upower`, `power-profiles-daemon`)
11. Configurar variables de entorno Qt/Wayland en `/etc/profile.d/`
12. Si seleccionaste plugins de Hyprland, informar que quedaron diferidos para el segundo paso
13. Instalar Selene como componente obligatorio: resolver la release estable más nueva vía la API de releases de GitHub, clonar ese tag y ejecutar el `install.sh` propio de la shell, y verificar (sin escribir ni reparar) el marcador de dueñez `.selene-install` que su instalador deja junto al árbol (no es un target de stow ni parte de los configs; los detalles están en `docs/selene-ownership-contract.md`)

Los plugins seleccionados no bloquean la instalación principal. Después de iniciar Hyprland, ejecutá:

```bash
./moonarch plugins
```

El comando vuelve a mostrar el plan, permite cancelarlo y detiene la secuencia ante el primer error real de `hyprpm`.

Con `--only` elegís un subconjunto de plugins, p. ej. `./moonarch plugins --only hyprbars`; sin el flag se instalan todos los plugins del catálogo (`hyprbars` y `split-monitor-workspaces`).

### Selección de tema en runtime (instalación normal)

La instalación normal deja el binario `moonarch` en `~/.local/bin/moonarch` y los bundles de temas inmutables en `~/.local/share/moonarch/themes/`. Una instalación limpia activa Tokyo Night mediante el link relativo:

```text
~/.local/share/moonarch/themes/current -> tokyo-night
```

Las configuraciones consumidoras leen sus fragmentos a través de `current`; no reemplaces este link por una ruta absoluta ni edites el contenido de los bundles. Cada bundle declara fragmentos para Hyprland, Ghostty y Quickshell: Selene aplica los tokens de `quickshell.json` (los 13 colores `bg`, `bgDeep`, `surface`, `surfaceBright`, `text`, `textDim`, `accent`, `urgent`, `success`, `warning`, `purple`, `cyan`, `gray`, en `#rrggbb`) con prioridad total sobre la derivación desde `ghostty.conf`. Presioná `Super+Shift+T` para abrir el selector de temas de Selene y elegir un nombre válido, o aplicá un tema directamente:

```bash
moonarch theme <theme-id>
```

`moonarch theme --list` lista los ids válidos, `moonarch theme --apply <theme-id>` es equivalente a `moonarch theme <theme-id>` y `moonarch theme` sin argumentos abre el picker de temas de Selene. Hyprland y Selene recargan tras un cambio exitoso; Ghostty lee el fragmento seleccionado al abrir una terminal nueva.

### Atajos del escritorio

| Atajo | Acción |
|---|---|
| `Super + M` | Abre el lanzador de aplicaciones (Selene `openApps`) |
| `Super + Tab` | Cambia entre ventanas abiertas (Selene `openWindows`) |
| `Super + R` | Ejecuta comandos (Selene `openRun`) |
| `Super + Shift + X` | Abre el menú de sesión (Selene `togglePower`) |
| `Super + N` | Abre el dashboard (Selene `toggleDashboard`) |
| `Super + Shift + T` | Abre el selector de temas (Selene `openThemes`) |

> El lanzador incluye calculadora propia: escribí `=` seguido de la expresión y
> `Enter` copia el resultado.

### Rollback de tema

La selección valida el bundle completo antes de cambiar `current` y reemplaza el link de forma atómica. Si la recarga de Hyprland falla, el selector restaura el link anterior, reintenta el refresh de los consumidores en modo best-effort y sale con código no cero. Verificá el bundle activo con:

```bash
readlink -- ~/.local/share/moonarch/themes/current
```

Para volver a un bundle que sabés que funciona, seleccioná su nombre con el mismo comando. Mantené `current` relativo al directorio de temas; no repares una selección fallida copiando fragmentos en los archivos de configuración de los consumidores.

### 4. Después de instalar

1. Reiniciar sesión o el sistema
2. Abrir `qt5ct` → seleccionar estilo **kvantum**
3. Ejecutar `nwg-look` para confirmar los temas GTK

### Restauración de backups

Cada instalación deja un backup retenido en `~/.dots-backups/<runID>/` (archivos originales + `inventory.json`). Para volver al estado previo a una instalación:

```bash
./moonarch restore
```

Elegís el run y los targets interactivamente. Para ir directo a un run: `moonarch restore --run <ID>`. Los backups nunca se borran automáticamente; si querés liberar espacio, eliminá el directorio del run a mano.

---

## CLI: comandos disponibles

```bash
./moonarch install       # Instalador interactivo de paquetes y dotfiles
./moonarch update        # Actualiza el binario y dotfiles a la última release
./moonarch plugins       # Instala plugins de Hyprland con Hyprland activo
./moonarch theme         # Lista, aplica o elige el tema activo de MoonArch
./moonarch config        # Aplica, consulta y revierte ediciones de configuración
./moonarch help          # Ver todos los comandos
```

### Ediciones de configuración (`config-v*`)

La configuración se publica como ediciones versionadas e inmutables (`config-vMAJOR.MINOR.PATCH`), separadas del binario. El bootstrap instala el CLI desde la última release estable `v*`; una release `config-v*` no se instala sola (`install.sh` no la toma y se publica con `--latest=false`, así que `latest` sigue siendo el CLI). Aplicar una edición es un segundo paso explícito:

```bash
./moonarch config apply config-v1.0.0
```

- `moonarch config apply <tag>` aplica una edición exacta. `--keep <path>` (repetible) mantiene un destino fuera de la gestión y `--authorize-drift <token>` autoriza el desvío exacto que imprimió el preflight.
- `moonarch config status` reporta la identidad verificada actual (`current`/`previous` y sus digests), el estado del journal, los targets de propiedad del usuario y las excepciones `--keep` mantenidas.
- `moonarch config list` lista las fuentes de recuperación local (artefactos retenidos y runs de backup) y la procedencia del estado.
- `moonarch config rollback` reaplica la edición anterior retenida usando sólo estado local.

Las ediciones no pisan archivos de propiedad del usuario, como `~/.config/moonarch/settings.toml`. El contrato de trazabilidad está en [docs/cli-traceability.md](docs/cli-traceability.md), las excepciones en [docs/keep-exceptions.md](docs/keep-exceptions.md) y los hechos de máquina en [docs/machine-facts.md](docs/machine-facts.md).

### `moonarch update`

Actualiza el binario gestionado y el cache de dotfiles a la última release
publicada, y reaplica **solo** la configuración basada en archivos.

> **Solo disponible en builds de release.** Si compilás localmente sin tag,
> `cmd.Version` es `dev` y el comando sale con `0` sin hacer nada. Para usarlo,
> descargá el binario de una release o compilá con `-ldflags` inyectando un tag.

```bash
./moonarch update
```

Requiere acceso online a GitHub. Podés usar `GITHUB_TOKEN` para evitar límites
de rate de la API:

```bash
GITHUB_TOKEN=ghp_xxx ./moonarch update
```

Qué hace:

1. **Release**: resuelve el último tag de `MrUse77/dotfiles` vía la API de GitHub.
2. **Binario**: compara la versión instalada con el tag; si es menor, descarga
   `moonarch-linux-{amd64,arm64}` (según `GOARCH`), verifica el SHA-256 contra
   `SHA256SUMS.txt` y reemplaza el ejecutable en `~/.local/bin/moonarch` de
   forma atómica. El nuevo binario se activa en la **próxima invocación**; el
   proceso actual termina el resto de las etapas sin re-exec.
3. **Repositorio**: clona o actualiza `~/.cache/dotfiles` exactamente al tag de
   release (no `main`, no `DOTFILES_DIR`, no `DOTFILES_REPO`, no
   `DOTFILES_BRANCH`).
4. **Configuración**: reaplica solo las acciones de archivo (`ConfigurationActions()`)
   a través de la transacción existente (`transaction.New()`). El rollback de la
   configuración **no restaura el binario**.

Qué **nunca** ejecuta:

- Instalación de paquetes, `paru`, AUR ni gestores de paquetes.
- Plugins de Hyprland ni `hyprpm`.
- Acciones externas o plugins del instalador; solo configuración de archivos.

Si la versión instalada es igual a la última release, el binario se saltea con
"already-current" y igual se reconcilia el repositorio y se reaplica la
configuración.

Recuperación ante fallos:

- **Configuración**: usa los backups/inventario de la transacción (`~/.dots-backups/`);
  el reporte indica si el rollback fue completo, incompleto o requiere
  intervención manual.
- **Binario / repositorio**: no están dentro de la transacción. Si fallan, el
  binario anterior queda intacto; si el repositorio queda en un estado
  intermedio, restaurá manualmente el tag anterior o descargá de nuevo el asset
  verificado de la release correspondiente.

---

## Estructura del repo

```text
dotfiles/
├── home/                # Espejo exacto del $HOME versionado (paquete stow)
│   ├── .config/
│   │   ├── ghostty/        # Terminal
│   │   ├── gtk-3.0/        # Tema GTK3
│   │   ├── gtk-4.0/        # Tema GTK4
│   │   ├── hypr/           # Hyprland, hyprlock, hyprpaper, hypridle, hyprsunset
│   │   ├── nvim/           # Config de Neovim (submodule → MrUse77/Nvim-config)
│   │   ├── yazi/
│   │   └── zellij/
│   ├── .local/
│   │   ├── bin/moonarch/   # Ejecutable del selector de temas
│   │   └── share/moonarch/themes/ # Bundles de temas inmutables
│   ├── .zsh_plugins/       # Plugins de zsh (submodules)
│   ├── oh-my-posh/         # Temas de prompt (.omp.json)
│   ├── .themes/            # Temas GTK
│   ├── .zshrc
│   ├── .gtkrc-2.0
│   └── .stow-local-ignore  # Patrones de exclusión del paquete stow
├── assets/
│   ├── fonts/          # CaskaydiaCove, CaskaydiaM, Hack Nerd Font
│   └── icons/          # volantes_cursors
├── cli/                # Instalador Go (moonarch)
│   ├── cmd/            # Comandos cobra del instalador
│   ├── pkg/
│   │   └── installer/  # Lógica de instalación del sistema
│   └── main.go
├── scripts/            # Scripts auxiliares (install.sh, stow-dev.sh)
├── tests/              # Tests de integración (Docker)
├── openspec/           # Especificaciones de cambios
├── Temas/              # Paletas de temas (referencia)
└── hyde_theme_palettes.txt  # Paletas HyDE (referencia)
```

> Las configuraciones de `wofi`, `nwg-drawer`, `nwg-dock-hyprland`, `eww`,
> `dunst`, `waybar` y `rofi` fueron eliminadas del repo, y ninguno de esos
> paquetes se instala ya. La shell de escritorio Selene tampoco forma parte
> del repo: el instalador la instala como componente obligatorio ejecutando
> su propio `install.sh`.

---

## Submodules

Este repo usa **git submodules** para manejar repos externos sin duplicar código.

| Path | Repo | Descripción |
|---|---|---|
| `home/.config/nvim` | `MrUse77/Nvim-config` | Config personal de Neovim |
| `home/.config/hypr/plugins/split-monitor-workspaces` | `zjeffer/split-monitor-workspaces` | Workspaces por monitor (hyprpm) |
| `home/.zsh_plugins/fzf-tab` | `Aloxaf/fzf-tab` | Completado con fzf |
| `home/.zsh_plugins/zsh-autosuggestions` | `zsh-users/zsh-autosuggestions` | Sugerencias inline |
| `home/.zsh_plugins/zsh-history-substring-search` | `zsh-users/zsh-history-substring-search` | Búsqueda en historial |
| `home/.zsh_plugins/zsh-syntax-highlighting` | `zsh-users/zsh-syntax-highlighting` | Highlight de sintaxis |

### Comandos útiles

```bash
# Actualizar todos los submodules
git submodule update --remote --merge

# Ver estado de cada submodule
git submodule status
```

---

## Actualizar dotfiles en una nueva máquina

```bash
curl -fsSL https://raw.githubusercontent.com/MrUse77/dotfiles/main/scripts/install.sh | bash
```

O a mano:

```bash
git clone --recurse-submodules https://github.com/MrUse77/dotfiles.git ~/.cache/dotfiles
cd ~/.cache/dotfiles/cli
go build -o moonarch .
./moonarch install
```

## Sincronizar cambios desde otra máquina

```bash
cd ~/.cache/dotfiles
git pull
git submodule update --recursive
```

## Versionado

El repo usa SemVer (`vMAJOR.MINOR.PATCH`) y publica releases con binarios de `moonarch` vía GitHub Actions (on-tag). Ver [RELEASING.md](RELEASING.md).
