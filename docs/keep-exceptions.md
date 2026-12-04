# Excepciones auditadas: `config apply --keep`

`moonarch config apply` acepta `--keep <path>`, repetible. Es la tercera
salida del preflight de drift (spec `odd/tasks/v1.0.0.md`, sección 5): en vez
de autorizar el pisado completo con `--authorize-drift`, la persona declara
que **ese** target es suyo y la edición se aplica alrededor de él.

    moonarch config apply config-v1.2.0 --keep ~/.zshrc

## Qué hace y qué no

- **Solo destinos gestionados.** El path se acepta únicamente si resuelve —
  con `~` expandido al home de destino — a un destination exacto del plan de
  esa edición. Un path desconocido, dentro de un tree pero no igual a un
  destination, o fuera del home es un error que nombra el path, y no muta
  nada. No hay comodines ni formas implícitas.
- **No se toca.** El target mantenido queda excluido del plan que ejecuta la
  transacción: sus bytes no se respaldan ni se reescriben. En el inventario
  de ese run figura como `kept`, nunca `mutated`, y no tiene backup que
  restaurar.
- **No exige `--authorize-drift`.** Ese es el punto: el drift del target
  mantenido no se autoriza, se declara. El drift de cualquier otro target se
  comporta exactamente como siempre, incluida la exigencia del token.
- **Se audita dos veces.** El journal del run lleva un evento `kept` por
  target (con el op id, el path y el tag/digest de la edición) y el
  inventario de ese mismo run lleva la entrada `kept`.
- **Visible en `config status`** (texto y `--json`, campo `kept_exceptions`)
  mientras esa edición es la current. Al aplicar otra edición, el inventario
  del nuevo run es el que manda y las excepciones anteriores dejan de
  reportarse.

## Por apply, no pegajoso

La excepción vale para **ese apply únicamente**. Un apply posterior sin
`--keep` vuelve a ver el mismo drift y pide autorización como siempre. Es un
límite deliberado: la pegajosidad exigiría un mecanismo de "unkeep" que la
1.0 no tiene, y una excepción pegajosa sin forma de retractarse es una trampa
— el archivo quedaría fuera de la gestión para siempre sin un registro vivo
que lo diga. Si el archivo debe escapar de la gestión de forma permanente, la
salida correcta es un archivo local que la edición nunca gestione (un
`.zshrc.local` sourceado, no un target gestionado).

## Rollback

`config rollback` no restaura un target mantenido: nunca fue mutado, no hay
backup ni entrada `mutated` que lo cubra, y el rollback no inventa una
excepción que no registró. Tras un apply con `--keep`, el rollback ve ese
path como drift común (el estado ya no lleva baseline para él) y pide su
token si se quiere pisar, como con cualquier drift. Sin token, el rollback se
niega y el path queda como está.

## Estado y journal tras el apply

El apply con `--keep` rota el estado como cualquier apply: la edición queda
`current`. La diferencia es que el target mantenido no entra en el baseline
del run (no hay identidad instalada que registrar), así que el siguiente
preflight lo lee contra "ausente" y lo reporta como drift si el archivo
sigue ahí — honesto: la máquina sí difiere de lo que la edición declararía.

Ventana de crash conocida: las entradas `kept` del inventario se escriben
justo después del registro `committed` del journal. Si el proceso muere entre
ambos, el journal conserva los eventos `kept` pero el inventario del run
queda sin la copia de las excepciones; el estado y la mutación quedan
correctos, solo falta esa copia en `status`. La orden inversa haría que una
recuperación de tail no-committeado viera entradas de estado desconocido y
fallara cerrado, así que no hay atajo.

Consecuencia para `config status`: tras ese crash, la excepción mantenida
no aparece en `status` (ni en texto ni en `--json`, campo
`kept_exceptions`) hasta el próximo apply, aunque el journal del run
sigue registrándola y puede auditarse allí. Es una ventana de lectura, no
de estado: la edición y la mutación ya aplicadas quedan correctas.
