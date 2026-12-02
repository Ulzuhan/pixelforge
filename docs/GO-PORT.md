# PixelForge en Go

El servidor de PixelForge pasa de Next.js (Node) a un solo binario Go. La interfaz
React se queda (compilada con Vite en `internal/web`) y los motores de imagen
siguen en Python (`python/process.py`: rembg, ONNX y vtracer, un proceso por
trabajo). El plan es `historia/46` de kaicorplabs-infra, §2 y §4.

La regla de todo el port: **por HTTP, el servidor Go se comporta exactamente como
el de Node** (rutas, códigos, cuerpos JSON, cookies y cabeceras) y lee y escribe
**los mismos datos**: la cookie `pixelforge_session` byte a byte y
`revocaciones.json` en el formato de Node. Las suites `scripts/test-*.mjs` son la
especificación y sus aserciones no cambian. Lo que se corrige por el camino se
declara abajo.

## Estructura

```
cmd/pixelforge/          main: configuración, servir, parada ordenada y subcomandos
  main.go                pixelforge [serve|container|models|health|drain ACTION LEASE]
  builtin.go             page.Renderer mínimo hasta integrar internal/web (se borra entonces)
internal/page/           contrato con la web (Frame, Renderer); no se toca desde aquí
internal/config/         todas las variables de entorno, leídas una vez, con los defaults y rarezas de Node
internal/jsstr/          semántica de JavaScript: length/slice/trim en UTF-16, Number(), String(n),
                         encode/decodeURIComponent, JSON.stringify de cadenas y objetos ordenados
internal/session/        src/lib/auth.ts: la cookie firmada (emitir y leer)
internal/revocations/    src/lib/revocaciones.ts: revocaciones.json (lo vigila rollback-baseline.py)
internal/oidc/           src/lib/oidc.ts y backchannel.ts (portado de TabUp): discovery, PKCE,
                         canje, URLSearchParams, aviso de cierre (JWT RS256 + JWKS)
internal/queue/          src/lib/turnos.ts: la cola FIFO única con guarda de memoria
internal/drain/          drain-state.ts, drain-socket.ts y drain-control.mjs: estado, socket y cliente
internal/upload/         src/lib/multipart.ts: multipart en streaming a disco con los límites de busboy
internal/imaging/        src/lib/imagen.ts y el Content-Disposition (RFC 6266) de las rutas
internal/runner/         execFile de python/process.py: entorno mínimo, grupo de procesos, 180 s
internal/ratelimit/      src/lib/ratelimit.ts
internal/sweep/          la limpieza de temporales huérfanos (al arrancar y cada 30 min)
internal/models/         scripts/container-entrypoint.mjs: los cuatro ONNX con sha256 fijado
internal/httpapi/        router, middleware (cabeceras, CSP con nonce), rutas y decisión de páginas
docs/GO-PORT.md          esto
```

Solo biblioteca estándar (`go 1.27.4`, sin `require`).

## Subcomandos

| Orden | Qué hace | Equivale en Node |
|---|---|---|
| `pixelforge` (o `serve`) | sirve en `HOSTNAME:PORT` (0.0.0.0:3000 por defecto, como el standalone) | `node .next/standalone/server.js` |
| `pixelforge container` | verifica (o descarga) los modelos en `U2NET_HOME` y sirve | `node scripts/container-entrypoint.mjs` |
| `pixelforge models` | solo los modelos, y sale | — |
| `pixelforge health` | `GET /api/health` local; 0 solo con 200 | sonda del `HEALTHCHECK` |
| `pixelforge drain ACTION LEASE` | cliente del drenaje privado, mismo contrato exacto | `node scripts/drain-control.mjs` |
| `pixelforge-drain ACTION LEASE` | lo mismo si el binario se llama así (enlace) | `/usr/local/bin/pixelforge-drain` |

El contrato del drenaje no cambia: petición `^(begin|status|resume) [a-f0-9]{32}\n`
de 48 bytes como mucho por `$PIXELFORGE_DRAIN_DIR/control.sock` (directorio nuevo
0700, socket 0600); respuesta `{"ok":true,"instancia","cerrado","admitidas","activos","esperando","listo"}`
o `{"ok":false}`; el cliente imprime el JSON y sale con 0, o con 2 ante argumentos
malos, `ok≠true`, 2 s de silencio o más de 256 caracteres. Las combinaciones
cliente Node ↔ servidor Go y cliente Go ↔ servidor Node pasan `test-drain`.

## Convenciones

**Orden de las rutas de proceso** (`/api/removebg` y `/api/vectorize`, el mismo
handler con un `processKind` cada una): sin sesión 401 → origen 403 →
`Content-Length` > 51 MiB 413 → límite por cuenta y luego por IP 429 con
`Retry-After` → drenaje 503 «Temporarily unavailable» `Retry-After: 30` →
multipart 400/413 → ajustes 400 → tipo 400 → primeros bytes 400 → cola 503 (dos
mensajes) → Python (marcas 400/413, resto 500) → salida > `MAX_OUTPUT_BYTES` 413
→ 200. Cliente que se va: 499 y Python muerto. Como el `requestTimeout` de Node,
la petición entera tiene 5 minutos para llegar y, una vez leído el cuerpo, ningún
plazo: por eso no hay `ReadTimeout` global, que cancelaría trabajos largos.

**Multipart.** `multipart.Reader` (en crudo: sin decodificar
`Content-Transfer-Encoding`, como busboy) y el fichero directo a
`TMP_DIR/<12 hex>/input<ext>` (0700/0600) según llega. Encima, la semántica de
busboy: 1 fichero, 20 campos, 4096 bytes por campo (se corta, no se rechaza), y 21
partes que ya son demasiadas (busboy cuenta el delimitador final). El fichero de 50
MiB justos ya es demasiado grande. Un campo con `application/octet-stream` es un
fichero; `filename=""` es un campo. Los casos se compararon contra el busboy de
Node y quedan en `internal/upload/upload_test.go`.

**Respuestas.** JSON como `NextResponse.json`: `application/json` sin charset y sin
salto de línea final; los objetos con orden de claves fijo van por `jsstr.Object`.
Una excepción que Node no capturaba es un 500 vacío.

**Cadenas.** Longitudes, cortes y `trim` en unidades UTF-16 (`jsstr`), nunca
`len`, `strings.TrimSpace` ni `strconv` donde el TypeScript usaba JavaScript.

**Cabeceras.** Las de `next.config.ts` en todas las respuestas; en `/api/*`
`Cache-Control: no-store, no-cache, must-revalidate`, que gana incluso a la ruta
(en Node también: el `no-store` de `/api/health` nunca llegó). Lo que casaba
`src/proxy.ts` (todo menos `/api*`, `/_next/static`, `/_next/image` y
`/favicon.ico`, y no en prefetch) lleva la CSP con nonce, `no-store`, `Pragma` y
`Expires`. El 404 HTML lleva el `Cache-Control` de Next
(`private, no-cache, no-store, max-age=0, must-revalidate`) y `noindex`.

**Páginas.** El servidor decide y `page.Renderer` pinta: `/` es `landing` o `tool`
(con `?sso=1` exactamente una vez: con sesión 307 a `/`, con OIDC 307 a
`/api/auth/login`), y cualquier ruta que no sea de la API ni un fichero de
`Renderer.Assets()` es `not-found` (404). Las claves `data-*` son las de
`internal/page/page.go`.

## Pruebas

```sh
go build ./... && go vet ./... && go test -race ./...
CGO_ENABLED=0 go build -o build/pixelforge ./cmd/pixelforge      # build/ está ignorado

./scripts/run-suites.sh                  # auth y process contra el binario Go (Linux: usa ss y /proc)
./scripts/test-backchannel.sh            # proveedor falso que firma de verdad
node scripts/test-drain.mjs              # Python falso; cliente de drenaje: el binario
```

Las tres aceptan `PIXELFORGE_SERVER_CMD` (por defecto `./build/pixelforge`) para
probar otra implementación sin tocar aserciones, p. ej. Node tras `npm run build`:
`PIXELFORGE_SERVER_CMD="node .next/standalone/server.js"`. `test-drain.mjs` acepta
además `PIXELFORGE_DRAIN_CMD` (por defecto `./build/pixelforge drain`; el de Node es
`node scripts/drain-control.mjs`). `test-process` necesita el venv de Python con
`python/requirements.lock` y los modelos (`pixelforge models` con `U2NET_HOME`).

Lo que cubren las pruebas de Go, además de cada paquete: los seis escenarios de
`scripts/test-turnos.mjs` (`internal/queue`), el contrato del socket y del cliente
de drenaje, la cookie byte a byte contra cookies generadas por Node
(`internal/session/testdata`), el fichero de revocaciones escrito por el propio
`revocaciones.ts` (`internal/revocations/testdata`), el `Content-Disposition` de
Node (`internal/imaging/testdata`), los límites del multipart, y las rutas de
proceso de punta a punta con un Python falso en `PIXELFORGE_PYTHON`.

## Diferencias declaradas con Node

| Qué | Node | Go | Por qué |
|---|---|---|---|
| Entorno de Python | heredaba todo, secretos de sesión y OIDC incluidos | solo una lista: `PATH`, `HOME`, idioma y `TZ`, `TMPDIR`, `U2NET_HOME`, `NUMBA_CACHE_DIR`, `XDG_*`, `PIXELFORGE_MAX_PIXELS`, hilos (`OMP_NUM_THREADS`…), `PYTHON*` de E/S, proxies y certificados | una dependencia de Python no tiene por qué ver secretos |
| Matar un trabajo (plazo, cliente que se va, parada) | `SIGTERM` al hijo | `SIGKILL` a su grupo de procesos; `WaitDelay` de 2 s; en Linux muere también con el servidor (`Pdeathsig`) | sin huérfanos |
| Modelos ya presentes | se daban por buenos | se calcula su sha256; si no coincide se descargan de nuevo y se verifican | un volumen corrupto o sustituido no pasa inadvertido |
| Subida | varias copias de hasta 50 MiB en memoria | en streaming a `TMP_DIR/<id>/` (existe durante la subida) | memoria |
| Nombre del fichero subido | busboy lo leía en latin1: `diseño.png` volvía como `diseÃ±o-nobg.png` | UTF-8 si los bytes lo son, latin1 si no | el nombre real en la descarga |
| Corte a 80 unidades que parte un emoji | `encodeURIComponent` lanzaba: 500 con el trabajo ya hecho | la mitad suelta es U+FFFD (`_` en `filename=`) | |
| Cookie `Secure` | el standalone forzaba `NODE_ENV=production` | solo con `NODE_ENV=production` | la imagen lo fija, como hoy |
| Redirección por barra final (308) | sin cabeceras de seguridad | con ellas | un middleware para todo |
| Cuerpo del 307 de `?sso=1` | HTML de Next | vacío | solo cuenta `Location` |
| Respuestas del proveedor OIDC | sin límite | 1 MiB | como TabUp |
| Claves JWKS | cualquiera que `createPublicKey` aceptara | solo RSA | el proveedor firma RS256 (como TabUp) |
| Cuerpo sin leer de una subida rechazada | Node lo consumía entero | se descarta hasta 51 MiB después de responder; más, se cierra la conexión | acotar lo que un anónimo hace leer |
| Charset RFC 5987 desconocido en `filename*` | `TextDecoder` | la parte se ignora | solo UTF-8, latin1 y UTF-16LE |
| Compresión | Next comprimía con gzip si el cliente lo pedía | sin comprimir | lo hace el túnel; los PNG no ganan nada |
| Parada | proceso Node | `PIXELFORGE_SHUTDOWN_MS` (8 s): la mitad para terminar solas, luego se cancelan (Python muerto, temporales borrados) | dentro de los 10 s del contenedor |

## Lo que hay que cablear al integrar con la web

- `cmd/pixelforge/main.go`, `renderer()`: devolver el `page.Renderer` de
  `internal/web` y borrar `cmd/pixelforge/builtin.go`. Si `Assets()` responde 404,
  el servidor dibuja su `not-found`; las cabeceras de caché de `Assets()` ganan a
  las del middleware.
- Imagen: el binario en `/usr/local/bin/pixelforge`; `WORKDIR /app` con
  `python/process.py` en `/app/python/` (la ruta es relativa al directorio de
  trabajo, como en Node); `CMD ["pixelforge", "container"]`; sonda
  `["pixelforge", "health"]`; `/usr/local/bin/pixelforge-drain` de root y 0755
  como fichero normal (la CI comprueba `root 755` con `stat`, que en un enlace
  simbólico daría 777): `scripts/pixelforge-drain` con
  `exec /usr/local/bin/pixelforge drain "$@"`, o un enlace duro al binario.
- CI: compilar `build/pixelforge` antes de `npm test`, `test:drain` y
  `test:backchannel`, que ahora lo usan por defecto; `go vet` y `go test -race`.
- Entorno de la imagen, el de hoy: `NODE_ENV=production` (cookies `Secure`),
  `HOSTNAME=0.0.0.0`, `PORT=3458`, `PIXELFORGE_PYTHON=/opt/venv/bin/python3`,
  `PIXELFORGE_TMP_DIR=/work`, `U2NET_HOME=/models`,
  `NUMBA_CACHE_DIR=/work/numba-cache`, `PIXELFORGE_DRAIN_DIR=/tmp/pixelforge-drain`.
