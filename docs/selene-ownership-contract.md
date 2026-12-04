# Contrato de dueñez entre MoonArch y Selene

Este documento describe la relación entre los dos repos —MoonArch (esta
edición de dotfiles) y Selene-Shell— sobre el árbol de la shell instalado en
una máquina y su marcador de dueñez `.selene-install`.

## Selene no es parte de las configuraciones

Selene sigue siendo la shell de MoonArch, pero **dejó de formar parte de los
configs**: el payload de una edición (`config-v*`) ya no embarca el árbol de
la shell — ni como submódulo de este repo ni como contenido del artefacto —
y el campo `components` del manifiesto ya no lo declara. `owner=edition` ya
no es alcanzable desde este repo: ninguna pieza de MoonArch siembra ni
adopta el árbol.

La shell la instala el instalador de MoonArch como **componente obligatorio**
ejecutando el `install.sh` **propio de Selene** en el **tag de release más
nuevo** de Selene-Shell. El árbol instalado no es un target de stow ni un
contenido del payload: no viaja en la edición y las herramientas de MoonArch
no lo tocan.

## El marcador `.selene-install`

El estado de dueñez del árbol instalado vive en un marcador:
`.selene-install`, junto al árbol de la shell. El marcador lo **escribe y lo
lee sólo Selene**: su `install.sh` lo escribe con `owner=self` al final y su
`update.sh` lo lee antes de actualizar. La forma acordada es de **exactamente
cuatro líneas** con `\n`, sin BOM y **una sola** `owner=`:

```text
name=selene
version=<tag que sembraste>
installed_at=<ISO-8601 UTC, precisión de segundo>
owner=self|edition
```

- **`name=selene`** — el árbol es una instalación de Selene.
- **`owner=self`** — Selene es dueña del árbol: lo instaló o lo actualizó su
  propio `install.sh`, y su `update.sh` puede actualizarlo.
- **`owner=edition`** — reservado del formato anterior; como ninguna edición
  de MoonArch siembra ya árboles, este estado ya no se produce desde este
  repo.
- **`installed_at`** — cuándo **se sembró** el árbol, no cuándo fue la última
  actualización.

Reglas del formato que siguen en pie para las puertas de Selene:

- El marcador **se reescribe entero, nunca se le agrega nada**: una `owner`
  duplicada es corrupción, y la corrupción **no autoriza a nadie**.
- **CRLF o BOM son corrupción**: el validador de Selene escanea la línea
  entera — toda línea que **contenga la palabra `owner`** sin ser
  exactamente `owner=self` u `owner=edition` es corrupción (ataja
  `xowner=`, `OWNER=`, `ownerfoo=`, `owner =` y una línea como
  `editor=owner`). Las demás claves desconocidas (`updated_at=`,
  `seeded_by=`) se toleran: cualquiera de las dos partes puede extender el
  formato sin romper al otro.

### Los estados que quedan en la práctica

En la práctica el marcador puede estar en cuatro estados, todos del lado de
Selene:

- **`absent`** — no hay marcador. Es el estado de todo árbol que todavía no
  sembró un `install.sh` de Selene que escriba el marcador (ver «Brecha
  conocida»).
- **`old`** — marcador válido con `name=selene` **sin** `owner`: lo escribió
  un `install.sh` de Selene anterior a la clave `owner`, y el `update.sh` de
  Selene lo trata como `self`.
- **`corrupt`** — el archivo no se puede interpretar como marcador: no es un
  archivo regular (un symlink tampoco lo es), falta `name=selene`, hay una
  `owner` duplicada, hay una línea con la palabra `owner` que no es
  exactamente `owner=self` u `owner=edition`, o lleva CRLF o BOM. La
  corrupción no autoriza a nadie.
- **`self`** — marcador válido con `owner=self`: Selene es dueña del árbol
  y puede actualizarlo.

`owner=edition` ya no es un estado alcanzable desde este repo.

## Brecha conocida (dependencia)

Hasta que Selene publique una release cuyo `install.sh` escriba el marcador
`.selene-install`, un árbol instalado queda **sin marcador** (`absent`) y, en
ese estado, el propio `update.sh` de Selene **se niega a actualizarlo**. El
instalador de MoonArch ejecuta el `install.sh` del tag más nuevo disponible;
la brecha se cierra del lado de Selene, sin cambio en este repo.

## El paso de la shell en el instalador de MoonArch

El instalador (`dots-cli install`) ejecuta la shell como **paso
obligatorio** de la instalación, **después** de la fase de configuración:
el árbol que puede reemplazar ya no es un target gestionado de esta edición
cuando el paso corre. Un fallo del paso falla la instalación con el
diagnóstico de Selene.

El paso hace exactamente esto (`cli/pkg/installer/selene.go`):

1. **Resolución de versión**: consulta `https://api.github.com/repos/MrUse77/Selene-Shell/releases/latest`
   vía `curl` y toma el `tag_name`. Nunca usa `git ls-remote --tags`: el
   orden de tags no distingue una prerelease de una estable. Una respuesta
   que declare `prerelease`, sin `tag_name`, o un fallo de la API falla el
   paso nombrando el motivo y la URL de la API.
2. **Instalación**: clona el tag en un checkout temporal y ejecuta el
   `install.sh` **propio de Selene** desde ahí, sin stdin, con
   `SELENE_PREFIX` fijado al destino resuelto
   (`${XDG_CONFIG_HOME:-$HOME/.config}/quickshell/selene`) y nada más:
   las precondiciones (`quickshell` ≥ 0.3.2, `flock`) las aplica su
   instalador y su mensaje y exit code se propagan **sin reescribir**.
3. **Observación del marcador**: nunca se escribe ni se repara el marcador.
   Después de que su instalador termina con éxito se lee
   `<destino>/.selene-install`:
   - **presente e interpretable** — se reporta la `version` que declara.
   - **ausente** — se advierte con el significado acordado («la versión
     instalada de la shell es anterior al marcador de dueñez; el
     actualizador propio de Selene no la actualizará hasta que publiquen
     una versión que lo escriba») y la instalación **termina bien**.
   - **no interpretable** — se reporta tal cual y **no se repara**; la
     instalación sigue.

El reporte de instalación incluye la línea del componente de shell junto a
las fases vecinas: la versión instalada, o que el paso fue saltado/fallido
con el motivo.
