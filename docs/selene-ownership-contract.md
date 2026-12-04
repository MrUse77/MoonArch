# Contrato de dueñez entre MoonArch y Selene

Este documento es el contrato acordado entre los dos repos —MoonArch (esta
edición de dotfiles) y Selene-Shell (`home/.config/quickshell/selene`, un
submódulo que es un repo propio)— sobre quién es dueño del árbol de la shell
instalado en una máquina y cómo se lo declara a los demás. Referencia de spec:
`odd/tasks/component-declaration-1.0.md` (S5, L3).

## El marcador `.selene-install`

El estado de dueñez del árbol instalado vive en un marcador:
`.selene-install`, junto al árbol de la shell, con entradas `clave=valor` y
`version=`:

- **`name=selene`** — el árbol es una instalación de Selene, por lo tanto
  **adoptable** por cualquiera de las dos partes.
- **`owner=self`** — Selene es dueño del árbol (lo instaló o lo actualizó su
  propio `install.sh`), por lo tanto **actualizable** por Selene.
- **`owner=edition`** — MoonArch es dueño del árbol: fue una edición de
  MoonArch la que sembró este árbol.

Las tres condiciones acordadas:

1. `name=selene` ⇒ adoptable · `owner=self` ⇒ actualizable · `owner=edition`
   ⇒ el `install.sh` de Selene **se niega** sin `--force`, **en las dos
   puertas**: la de adopción y la de actualización.
2. **Ausencia de marcador = `edition`.** Si no hay marcador, el estado es el
   del que no sabemos nada: no se asume que el árbol sea de Selene ni que sea
   libre de tocar. Tratar la ausencia como `edition` es la postura
   conservadora: en ese estado Selene también se niega sin `--force`.
3. El marcador **lo escribe nuestro `apply` por máquina**; **no viaja en el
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
shell lleva la edición, según el `dependency_decls` del manifiesto del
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
