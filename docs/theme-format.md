# Formato de temas de MoonArch

> **Contrato público, congelado en la 1.0.0.** Un tema escrito contra este documento
> tiene que seguir funcionando en toda la línea 1.x. Cambiar el formato rompe temas de
> terceros: requiere un tag MAJOR y una migración documentada.

Este documento describe qué es un tema, qué archivos lo componen, qué valida
`moonarch-theme-selector` y cómo se aplica. Es la referencia para quien quiera escribir
un tema, no una guía de la implementación.

## 1. Dónde vive un tema

- Raíz de temas: `~/.local/share/moonarch/themes`, sobreescribible con `MOONARCH_THEMES_ROOT`.
- Un tema es **un directorio** cuyo nombre es el id del tema, hijo directo de la raíz.
- El id cumple `^[a-z0-9][a-z0-9-]*$`: minúsculas, dígitos y guiones, sin empezar con guion.
- `current` es un symlink **relativo** al id activo. Lo crea y lo reemplaza el selector de
  forma atómica. No lo apuntes a una ruta absoluta ni lo edites a mano.

## 2. Qué valida el selector

Un bundle es válido solo si pasa **todas** estas comprobaciones. Si falla una, `--list` no
lo muestra y aplicarlo falla.

| Regla | Detalle |
|---|---|
| Id válido | cumple `^[a-z0-9][a-z0-9-]*$` |
| Directorio real | `realpath` del bundle resuelve a sí mismo y es un directorio: un bundle no puede ser un symlink |
| `manifest.toml` presente | es un archivo regular dentro del bundle y contiene la línea exacta `id = "<theme-id>"` (coincidencia de línea completa) |
| Fragmentos presentes | `hyprland.conf`, `hyprland.lua`, `ghostty.conf` y `quickshell.json` existen y resuelven a archivos regulares dentro del bundle |
| Sin escapes | nada dentro del bundle puede apuntar fuera del bundle por symlink |

## 3. Archivos obligatorios

| Archivo | Lo exige | Contenido |
|---|---|---|
| `manifest.toml` | selector y suite | una sola línea: `id = "<theme-id>"` |
| `hyprland.conf` | selector | ajustes de Hyprland del tema |
| `hyprland.lua` | selector | los mismos valores que `hyprland.conf`, en Lua; Hyprland los aplica desde `current/hyprland.lua` |
| `ghostty.conf` | selector | fragmento completo de Ghostty: paleta 0–15, `background`, `foreground`, `selection-background`, `selection-foreground` |
| `quickshell.json` | selector | los 13 tokens de color, ver §4 |

Los cinco archivos son independientes: no hay herencia entre temas ni archivos parciales.

## 4. `quickshell.json`: los 13 tokens

Un único objeto JSON con un marcador de versión y trece colores en `#rrggbb` minúsculas:

```json
{ "version": 1, "bg": "#1a1b26", "bgDeep": "#11121a", "surface": "#24283b", "surfaceBright": "#292e42",
  "text": "#c0caf5", "textDim": "#7a83a8", "accent": "#7aa2f7", "urgent": "#f7768e",
  "success": "#9ece6a", "warning": "#e0af68", "purple": "#bb9af7", "cyan": "#7dcfff", "gray": "#565f89" }
```

| Token | Rol |
|---|---|
| `bg` | fondo base de la shell |
| `bgDeep` | fondo más profundo (paneles hundidos) |
| `surface` | superficie elevada |
| `surfaceBright` | superficie más clara (hover, bordes) |
| `text` | texto principal |
| `textDim` | texto secundario |
| `accent` | acento de foco y selección |
| `urgent` | error y urgencia |
| `success` | confirmación |
| `warning` | advertencia |
| `purple` | acento secundario |
| `cyan` | información |
| `gray` | neutro de UI |

Reglas del archivo:

- `version` debe ser `1`.
- Claves fuera de las trece se **ignoran**: un bundle no puede definir tokens nuevos por su cuenta.
- Todos los valores son `#rrggbb` en minúsculas.

### Relaciones que usan los bundles de MoonArch

Los doce bundles que publica MoonArch derivan sus tokens de dos fuentes: la paleta fuente
del tema (`Temas/<Nombre>/paleta.txt`) y su propio `ghostty.conf`. Las relaciones son:

| Token | Origen |
|---|---|
| `text` | paleta `Waybar main-fg` |
| `bg` | paleta `Waybar main-bg` |
| `accent` | paleta `Waybar wb-act-bg` |
| `urgent` | paleta `Kitty Terminal color1` |
| `success`, `warning`, `purple`, `cyan`, `gray` | colores `2`, `3`, `5`, `6` y `8` de la paleta |
| `bgDeep` | mezcla `bg` con `#000000` al 35 % |
| `surface` | mezcla `bg` con `gray` al 32 % |
| `surfaceBright` | mezcla `bg` con el `foreground` de `ghostty.conf` al 8 % |
| `textDim` | mezcla `text` con `bg` al 48 % |

Estas relaciones las verifica `tests/moonarch-theme-palette_test.sh` para los doce bundles
publicados. **Un tema de terceros no está obligado a derivarlas así**: el contrato solo
exige `#rrggbb` válido en las trece. Se documentan porque son el método con el que se
generaron los bundles del repo y el que hay que respetar si agregás un bundle arriba.

## 5. Prioridad de fuentes en la shell

La shell resuelve la paleta en este orden, por token:

1. `current/quickshell.json` — prioridad total sobre lo derivado.
2. `current/ghostty.conf` — paleta y ajustes.
3. Fallback Tokyo Night embebido, para que el arranque esté garantizado.

`waybar.css` ya **no** forma parte de un bundle desde la 1.0.0. La shell conserva el lector
como legado y cae a `ghostty.conf` cuando el archivo no existe.

## 6. Cómo se aplica un tema

| Invocación | Efecto |
|---|---|
| `moonarch-theme-selector --list` | lista los ids válidos |
| `moonarch-theme-selector <id>` o `--apply <id>` | valida, reemplaza `current` de forma atómica y recarga consumidores |
| `moonarch-theme-selector` | abre el selector de Selene |

Aplicar recarga Hyprland (`hyprctl reload`) y la shell
(`qs -c selene ipc call selene themeReload`). Si el reload falla, el selector restaura el
link anterior: un tema inválido o una recarga fallida nunca deja `current` apuntando a algo
que no existe.

## 7. Agregar un tema al repo

1. Crear `home/.local/share/moonarch/themes/<theme-id>/` con los cinco archivos obligatorios.
2. Si el tema tiene paleta fuente en `Temas/`, generar los tokens según §4.
3. Registrarlo en `tests/moonarch-theme-palette_test.sh`: agregar el id a `expected_theme_ids`
   y, si tiene paleta fuente, a `source_dirs`. **El conteo de bundles está pinneado**: la
   suite falla si el número de directorios no coincide con la lista, así que un bundle nuevo
   sin registrar rompe los tests.
4. `bash test.sh`.

## 8. Lo que este formato no es

No es un motor de temas. No hay herencia ni composición entre bundles, no hay wallpapers ni
previews, no hay selección de tema desde el instalador, y un bundle no puede declarar tokens
fuera de los trece. Para agregar vocabulario al formato hace falta un MAJOR.
