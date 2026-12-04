# Contrato de dueñez entre MoonArch y Selene

Este documento es el contrato acordado entre los dos repos —MoonArch (esta
edición de dotfiles) y Selene-Shell (`home/.config/quickshell/selene`, un
submódulo que es un repo propio)— sobre quién es dueño del árbol de la shell
instalado en una máquina y cómo se lo declara a los demás. Referencia de spec:
`odd/tasks/component-declaration-1.0.md` (S5, L3).

## El marcador `.selene-install`

El estado de dueñez del árbol instalado vive en un marcador:
`.selene-install`, junto al árbol de la shell. La forma final, acordada con
los mantenedores de Selene, es de **exactamente cuatro líneas** con `\n`, sin
BOM y **una sola** `owner=`:

```
name=selene
version=<tag que sembraste>
installed_at=<ISO-8601 UTC, precisión de segundo>
owner=self|edition
```

- **`name=selene`** — el árbol es una instalación de Selene, por lo tanto
  **adoptable** por cualquiera de las dos partes.
- **`owner=self`** — Selene es dueño del árbol (lo instaló o lo actualizó su
  propio `install.sh`), por lo tanto **actualizable** por Selene.
- **`owner=edition`** — MoonArch es dueño del árbol: fue una edición de
  MoonArch la que sembró este árbol.
- **`installed_at`** — cuándo **se sembró** el árbol, no cuándo fue el último
  apply: nuestro `SeleneMarkerFor` conserva el valor existente y sólo sella la
  hora actual (ISO-8601 UTC, precisión de segundo) cuando crea el marcador.

Reglas del formato:

- El marcador **se reescribe entero, nunca se le agrega nada**: el
  `install.sh` de Selene escribe `owner=self` al final, de modo que un
  `owner=edition` agregado por append dejaría ganando la primera coincidencia
  y no bloquearía nada.
- **Una `owner` duplicada es corrupción**, y la corrupción **no autoriza a
  nadie**.
- **CRLF o BOM son corrupción para las puertas de Selene** (su mensaje: «no
  declara name=selene (¿CRLF o BOM?)»). Ahí hay una diferencia deliberada:
  **ellos rechazan, nosotros reparamos** — nuestro lector normaliza el CRLF y
  el próximo apply reescribe el marcador con LF.

### Los cuatro estados del marcador

Nuestro lector (`ReadSeleneMarker`) reporta uno de cuatro estados, y la
validación es **incondicional**: la decisión no cuelga de otra fuente.

1. **`name=selene` ⇒ adoptable · `owner=self` ⇒ actualizable · `owner=edition`
   ⇒ el `install.sh` de Selene **se niega** sin `--force`, **en las dos
   puertas**: la de adopción y la de actualización. (Hoy **nadie lee el
   marcador**: el helper compilado de Selene que lo leería está postergado, y
   nuestra condición 1 todavía no se aplica en ningún lado hasta que su rama
   se integre.)
2. **Ausencia de marcador = `edition`, y `settings.toml` decide.** Si no hay
   marcador, el estado es el del que no sabemos nada: no se asume que el árbol
   sea de Selene ni que sea libre de tocar. Sin setting, `edition` es la
   postura conservadora.
3. **Marcador viejo (`name=selene` sin `owner`) = `self`.** Su `install.sh`
   escribía el marcador con `name`, `version` e `installed_at` desde antes de
   que existiera la clave `owner`: un marcador sin `owner` es **viejo y lo
   escribió su instalador**, y su `update.sh` lo lee como `self`. Si lo
   tratáramos como corrupto, habría una ventana en la que las dos partes
   discrepan del mismo archivo. El `settings.toml` **no** lo pisa, y el
   próximo apply **completa** el marcador con `owner=self` conservando el
   `installed_at` sembrado.
4. **Marcador corrupto = `edition` siempre, ignorando `settings.toml`**, con
   un aviso en la salida de que el marcador no se pudo interpretar y que el
   próximo apply lo reescribe. Corrupto es sólo lo que de verdad no se puede
   interpretar: no es un archivo regular, falta `name=selene`, `owner`
   duplicada, una clave desconocida (no es la forma acordada), o una línea
   `owner` que no parsea como `owner=<valor>` (vacía, con espacio o tab antes
   del `=`, en mayúsculas, con prefijo, con `=` en el valor, con bytes no
   ASCII). La corrupción se convierte en `edition`, nunca en dueñez.

Consecuencia declarada del estado 3: un árbol `self` que además gestiona
MoonArch va a **mostrar drift** en el próximo apply cuando Selene se
actualice sola — es divergencia reportada, no un error.

Además:

- El marcador **lo escribe nuestro `apply` por máquina**; **no viaja en el
  artefacto** de la edición. El `version=` del marcador refleja lo que **esa
  edición sembró** en esa máquina (el tag declarado en el manifiesto de la
  edición aplicada), no una versión global.

## Dónde vive la política

La política de dueñez vive en el **marcador** (`clave=valor`, sin escapes) y
**no en `shell.json`**: `shell.json` es contenido de la shell, lo escribe la
edición y no describe el estado de la máquina. El helper compilado de Selene
que leería el marcador está **postergado** por el mantenedor y **no entra en
el artefacto por ahora**; mientras tanto, las dos puertas están protegidas
por la lógica de `install.sh` de Selene.

## Dos hechos distintos, reportados por separado

La **dueñez del árbol** (quién lo sembró y quién puede tocarlo, según el
marcador por máquina) y la **declaración del componente** (qué versión de la
shell lleva la edición, según el campo `components` del manifiesto del
artefacto) son **hechos distintos** y se reportan por separado:

- `config status` reporta la **edición aplicada** por un lado y, por el otro,
  cada componente declarado con `declared` (tag y commit del manifiesto) y
  `observed` (el contenido de `VERSION` en el árbol, si el árbol existe).
- La declaración del componente vive en el campo top-level `components` del
  manifiesto del artefacto, **no** en `dependency_decls`: un componente no es
  una dependencia externa que se sondee, y un CLI viejo ignora un campo
  top-level desconocido pero sondea PATH por cada entrada de
  `dependency_decls`.
- La divergencia entre `declared.tag` y la versión observada se **reporta**,
  no es un error: el tag de Selene puede estar adelantado o atrasado respecto
  del pin de la edición, porque es algo aparte (instrucción del mantenedor).
- Si el árbol no existe, el componente se reporta como **no presente** y no
  se inventa una versión. La presencia se infiere del **directorio** del
  árbol, no del archivo `VERSION`; si `VERSION` no se puede leer, `observed`
  queda ausente con una `note` explicando el motivo y el resto del reporte
  sale intacto.
