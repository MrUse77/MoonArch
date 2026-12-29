# Hechos de máquina

MoonArch separa lo que depende de cada máquina en un único archivo:
`~/.config/moonarch/settings.toml`. Nada del hardware queda repartido por el
árbol: si la máquina cambia, se edita este archivo y nada más.

## Formato

`key = value` plano, una clave por línea. Las líneas que empiezan con `#` son
comentarios.

**Ausente = default.** Borrar una clave es exactamente lo mismo que usar el
valor por defecto. El archivo que trae el proyecto declara todas las claves
comentadas y con su default a la vista, para que sirva de documentación: es
el mismo patrón que `shell.json`, donde un valor nulo significa «usar el
default». Por eso la shell no requiere a MoonArch, y el compositor tampoco.

**Inválido = default, sin romper.** Un valor que no se puede interpretar (una
palabra donde va un número, un booleano que no es `true`/`false`) cae al
default sin levantar un error: un error duro en la carga del compositor
dejaría la sesión sin config. La caída no es silenciosa: queda registrada en
`moonarch.warnings`, y `moonarch config status` la reporta con el mismo texto
y orden que el lector Lua: cada aviso aparece como una línea
`warning: <texto>` en la salida de texto y como `settings_warnings` en la
salida `--json`. Sin archivo o con todos los valores válidos, `status` no
agrega nada; un `settings.toml` inválido o ilegible no hace fallar el
comando.

Este archivo es **user-owned**: editarlo no lo pisa una actualización y no
cuenta como drift. La edición **no instala** el archivo: `config apply` no
crea ni re-crea `settings.toml`; si querés el template comentado, copialo vos
mismo desde el repo. Sin archivo, todos los valores van a defaults.

## Claves del compositor

Las lee `home/.config/hypr/hyprland.lua`.

| Clave | Default | Qué controla |
|---|---|---|
| `gaps_in` | `10` | Separación interna entre ventanas, en píxeles. |
| `gaps_out` | `20` | Separación entre las ventanas y el borde de pantalla, en píxeles. |
| `workspaces_per_monitor` | `5` | Cantidad de workspaces por monitor. Es una sola clave para los dos lados: el compositor la lee, la sujeta al rango 1..64 (un número válido pero fuera de rango se recorta con un aviso; un valor no numérico cae al default) y la exporta como `SHELL_WORKSPACES_PER_MONITOR`; la shell resuelve `env → setting → default 5` con el mismo clamp 1..64. Como el env gana, esta clave es la única fuente de verdad del conteo. |
| `kb_layout` | `"us,latam"` | Layouts de teclado, separados por coma. |
| `touchpad_natural_scroll` | `false` | Scroll natural del touchpad. |
| `pointer_sensitivity` | `0` | Sensibilidad del puntero, de -1.0 a 1.0 (0 = sin modificación). |
| `pointer_accel_profile` | `"flat"` | Perfil de aceleración del puntero: `flat` o `adaptive`. |
| `gesture_fingers` | `3` | Dedos del gesto de cambio de workspace. |
| `monitor_1`, `monitor_2`, … | *(ausente)* | Reglas de monitor completas, una por clave numerada: `"<output>, <modo>, <posición>, <escala>"`. |

Los números y los booleanos van sin comillas (`gaps_in = 12`,
`touchpad_natural_scroll = true`); los strings, entre comillas
(`kb_layout = "de,ch"`).

### Monitores

Sin ninguna clave `monitor_N`, el compositor declara un único monitor
`preferred/auto` y no emite reglas nombradas: Hyprland autodetecta, que es el
comportamiento por defecto.

Con claves `monitor_N`, cada una se convierte en una regla de monitor con
output nombrado, en orden. La numeración tiene que ser consecutiva desde
`monitor_1`. Cada spec tiene al menos 3 campos separados por coma
(`output, modo, posición[, escala]`), sin campos vacíos, y una escala —
si viene — numérica y positiva. Hyprland admite campos opcionales después de
la escala (`transform`, `mirror`, `vrr`, `bitdepth`…): una spec que los trae
**conserva su regla**, armada con los primeros cuatro campos, y avisa que los
extras quedan en tu archivo pero no los aplica la config en Lua. Una spec que
no cumpla lo anterior se rechaza con un aviso y no emite regla. El catch-all `preferred/auto` se mantiene salvo que
todas las claves `monitor_N` declaradas sean válidas: se emite cuando no hay
ninguna clave, cuando todas se rechazan, y también después de cualquier
rechazo parcial, así que un error de tipeo en una línea no deja a los otros
monitores sin regla y la sesión nunca queda con cero reglas de monitor.

Ejemplo:

```toml
monitor_1 = "DP-1, 2560x1440@144, 0x0, 1"
monitor_2 = "HDMI-A-1, preferred, auto, 1"
```

## Claves del instalador

El instalador pregunta el vendor de GPU y arma los grupos con la respuesta;
ningún grupo por vendor viene preseleccionado en los defaults.
