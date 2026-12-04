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
   apply de MoonArch **se niega** a escribir sobre el árbol (ver «La negativa
   de `apply` y `rollback`»): un viejo resuelve a `self`, así que nadie lo
   «completa» — el árbol queda como lo escribió su instalador.
4. **Marcador corrupto = `edition` siempre, ignorando `settings.toml`**, con
   un aviso en la salida de que el marcador no se pudo interpretar y que el
   próximo apply lo reescribe. Corrupto es sólo lo que no se puede
   interpretar:
   - no es un archivo regular (un symlink tampoco lo es: se lee sin seguir
     enlaces, así que uno que apunta a un `owner=self` válido es corrupción
     y no hereda esa dueñez, y uno roto es corrupción, no ausencia);
   - falta `name=selene`;
   - `owner` duplicada (y `name` duplicado, por la misma razón);
   - una línea `owner=<valor>` que no parsea como exactamente `owner=self` u
     `owner=edition` (vacía, con espacio o tab antes del `=`, en mayúsculas,
     con prefijo `x`, con tab después del valor, con `=` en el valor, con
     bytes no ASCII);
   - **endurecimiento (escaneo de la línea entera)**: cualquier línea que
     **contenga la palabra `owner`** — sin distinguir mayúsculas, en
     cualquier posición — y no sea exactamente `owner=self` u
     `owner=edition` es corrupción. Es la misma regla de Selene: su
     validador escanea la línea entera, así que una línea como `editor=owner`
     o `owner_prev=` es corrupta para ellos aunque para un lector que sólo
     mirara la clave fuera una clave desconocida; nosotros la adoptamos para
     cerrar esa discrepancia. Ataja `xowner=`, `OWNER=`, `ownerfoo=`,
     `owner =` y la palabra dentro del valor, sin cerrar el formato: una
     línea sin la palabra se ignora, igual que del lado de ellos.

   **Todo lo demás se ignora**: `version`, `installed_at` y cualquier clave
   futura que no conozcamos, siempre que no dupliquen una clave conocida.
   La asimetría es deliberada: su validador sólo mira las líneas que
   contienen `owner` y exige `name=selene`, así que una quinta clave como
   `updated_at=` les pasa sin problema. Si ellos extienden el formato, ellos
   siguen leyendo bien y, si nosotros corrieramos a corrupto, **todos
   nuestros árboles pasarían a `edition` en masa**. Por eso toleramos lo que
   no conocemos: cualquiera de las dos partes puede extender el formato sin
   romper al otro. La corrupción se convierte en `edition`, nunca en dueñez.

   **Regla para claves futuras: ninguna línea puede contener la palabra
   `owner`** — ni en la clave, ni en el valor, ni como prefijo, sufijo ni en
   el medio: `owner_prev` u `owner_backup` no pueden existir, y un valor que
   mencione `owner` (por ejemplo `editor=owner`) tampoco; `updated_at` o
   `seeded_by` sí, y un valor que lleve las letras de otra clave (por
   ejemplo `note=name`) también. Las dos partes miran ahora lo mismo: el
   endurecimiento de nuestro lector es el **escaneo de la línea entera**,
   igual que el validador de Selene — toda línea que contenga `owner` sin
   ser exactamente `owner=self` u `owner=edition` es corrupción para los
   dos. Antes nosotros mirábamos sólo la clave y ellos la línea entera:
   `editor=owner` era válido para nosotros y corrupto para ellos, la ventana
   de discrepancia que este endurecimiento cierra.

Terminología fija, compartida por los dos repos, el código, los tests y
`config status`: **`absent` · `old` · `corrupt` · `edition` · `self`**. Los
primeros tres nombran los estados del lector; un marcador válido porta
`edition` o `self`.

## La negativa de `apply` y `rollback`

El `apply` (y el `rollback`) de MoonArch **se niegan a escribir sobre un
árbol cuyo marcador resuelve a `self`** — un marcador válido con
`owner=self` o un marcador viejo sin `owner`, que también resuelve a `self`.
La edición es un conjunto inmutable: aplicarla sobre un árbol que Selene
actualiza por su cuenta mezclaría épocas, y el estado terminaría declarando
una edición que la máquina no tiene — la misma devolución que el propio
`install.sh` de Selene se niega a hacer sin `--force`.

La negativa ocurre **antes de mutar nada**: sin transacción, sin operación
en el journal, sin escritura de estado, sin tocar un byte del árbol. **No
hay flag de override en 1.0.** Las dos salidas son:

1. correr el `install.sh --force` de Selene para entregarle el árbol a la
   edición;
2. borrar el archivo del marcador.

**MoonArch no tiene un `--force` equivalente.** Los marcadores `absent`,
`corrupt` y `edition` siguen como hoy: la corrupción degrada a `edition`
con un aviso. Un marcador que **no se puede leer** — el stat o la lectura
fallan por algo distinto a no existir, que sigue siendo `absent` — **sí es
negativa**: la dueñez no se puede determinar y un marcador ilegible es
exactamente donde estaría una declaración `owner=self`, así que seguir
adelante podría pisar un árbol de Selene. El error nombra el archivo del
marcador, dice que la dueñez no se puede determinar y da las salidas de ese
caso: arreglar los permisos que lo hacen ilegible, o borrar el archivo del
marcador.

`config status` reporta la dueñez de cada árbol (`absent|old|corrupt|edition|self`)
como un campo más junto a `declared`/`present`/`observed`, en JSON y en
texto, y nunca falla por eso: sin eso, un usuario no puede ver por qué el
apply se niega. Cuando ni la presencia del árbol se pudo determinar (el stat
falla por algo distinto a no existir), la dueñez se reporta como
**desconocida** — el campo queda ausente en JSON y el texto dice
`ownership unknown` — porque `absent` sería inventar el único hecho en el
que habla la negativa.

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
