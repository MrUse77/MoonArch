# Trazabilidad de lo instalado

`moonarch config` deja dos rastros que juntos responden "qué tengo instalado y
desde dónde se recupero" (spec `odd/tasks/v1.0.0.md`, sección 5): el **estado**
(`state.json`) dice qué quedó instalado y quién lo dejó así; `config list`
enumera las **fuentes de recuperación locales**. Este documento describe qué
guarda cada uno y por qué son dos comandos distintos.

## Qué guarda el estado (`state.json`)

El estado vive en `$XDG_STATE_HOME/moonarch/state.json` y es el registro
durable de la identidad instalada:

| Campo | Contenido |
|---|---|
| `current` | `{tag, digest}` de la última operación completada y verificada. |
| `previous` | `{tag, digest}` de la identidad anterior, la que un `config rollback` reaplica offline. |
| `last_completed_run_id` | El run del journal y del inventario que produjo el estado actual. |
| `cli_version` | La versión del CLI que ejecutó la operación que escribió este archivo. |
| `cli_commit` | El commit de origen del binario que ejecutó esa operación. |

Los dos campos de procedencia (`cli_version`, `cli_commit`) se reescriben en
**cada** operación que escribe el estado (`config apply` y `config rollback`):
el estado responde no solo qué hay instalado sino qué binario lo dejó así. La
versión es la misma que reporta `moonarch version` (inyectada al build con
`-X ...cmd.Version`), al pie de la letra: si el binario es una prerelease
(`v1.0.0-rc2`) se registra ese sufijo tal cual, sin normalizarlo ni recortarlo;
la procedencia responde exactamente qué binario escribió el estado, también
cuando ese binario fue un release candidate; el commit sigue la misma convención con
`-X github.com/MrUse77/dots-cli/cmd.BuildCommit=$(git rev-parse HEAD)`. Si el
binario no la tuvo inyectada (build de desarrollo, `go install`), queda el
default explícito `unknown`: el estado registra que el commit es desconocido
en vez de inventar uno.

Ambos campos son opcionales: un `state.json` escrito por un CLI anterior a
este registro carga sin error y deja la procedencia vacía, y `config status` /
`config list` la muestran como `unknown`. No se sintetiza ningún valor.

## Qué lista `config list`

`moonarch config list` es **read-only**: no muta nada y sale 0 aunque no haya
nada retenido — "no hay fuentes locales" es un hecho que reporta, no un
error. Con `--json` imprime el mismo reporte en JSON decodificable.

Lista las fuentes de recuperación que existen en la máquina:

- **Artefactos retenidos** bajo `$XDG_DATA_HOME/moonarch/artifacts/`: el
  digest de cada directorio, si está **completo** (su `manifest.json` parsea y
  cada entrada del catálogo verifica — exactamente la barra que `rollback`
  exige antes de reaplicarlo), y el tag solo cuando el estado lo permite
  asociar: digest de `current` → tag de `current`, digest de `previous` → tag
  de `previous`. Un digest solo no lleva tag, así que un artefacto no
  asociado no muestra ninguno en vez de inventarlo.
- **Runs de backup** bajo `~/.dots-backups/`: el run id y la cantidad de
  entradas que su inventario registró.
- El **current/previous del estado** (el mismo par que reporta `status`) y la
  **procedencia** del estado vigente: la versión de CLI y el commit del
  binario que ejecutó la última operación.

## Por qué `list` y `status` son dos cosas

`config status` responde **"qué tengo puesto"**: la identidad verificada
actual (current/previous y sus digests), el estado del journal, los
targets de propiedad del usuario y las **excepciones mantenidas**
(`--keep`) de la edición aplicada — el inventario del último run completado
es la fuente, así que dejan de mostrarse cuando otra edición es la current —
y los **warnings de `settings.toml`** (`docs/machine-facts.md`): los mismos
avisos que registra el lector Lua del compositor, impresos como líneas
`warning: <texto>` y como `settings_warnings` en la salida `--json`.
La edición ya no declara componentes: el manifiesto no lleva `components`
(y un artefacto viejo que lo traiga lo ve ignorado) y el estado no reporta
ninguno.
El detalle de la excepción está en `docs/keep-exceptions.md`. Es el estado
vivo de la máquina.

`config list` responde **"de dónde recupero"**: qué quedó retenido en esta
máquina (artefactos completos para un rollback, runs de backup con su
inventario) y quién ejecutó la operación que dejó el estado así. Puede haber
identidad instalada sin fuentes locales (nada retenido: el rollback offline
no va a poder hacerlo, y `list` lo dice), y puede haber fuentes sin
procedencia (un `state.json` viejo, un artefacto huérfano sin tag). Son dos
preguntas distintas y ninguna implica a la otra.
