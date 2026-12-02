# PixelForge en Go

Desde 0.9.0 el servidor de PixelForge es un solo binario Go en lugar de Next.js
(Node). La interfaz React se queda (compilada con Vite en `internal/web`) y los
motores de imagen siguen en Python (`python/process.py`: rembg, ONNX y vtracer, un
proceso por trabajo). El plan es `historia/46` de kaicorplabs-infra, §2 y §4.

La regla de todo el port: **por HTTP, el servidor Go se comporta exactamente como
el de Node** (rutas, códigos, cuerpos JSON, cookies y cabeceras) y lee y escribe
**los mismos datos**: la cookie `pixelforge_session` byte a byte y
`revocaciones.json` en el formato de Node. Las suites `scripts/test-*.mjs` son la
especificación y sus aserciones no cambian. Lo que se corrige por el camino se
declara abajo.

El código del servidor Node salió del árbol en 0.9.1. Los comentarios de Go aún
nombran el TypeScript que porta cada paquete (`src/lib/auth.ts`,
`scripts/drain-control.mjs`…): se lee en `v0.8.3`, la última release con servidor
Node (`git show v0.8.3:src/lib/auth.ts`).

## Estructura

```
cmd/pixelforge/          main: configuración, servir, parada ordenada y subcomandos
  main.go                pixelforge [serve|container|models|health|drain ACTION LEASE]
internal/page/           contrato entre el servidor y la web (Frame, Renderer)
internal/web/            el build de Vite embebido (dist/) y el documento HTML que pinta Go
internal/config/         todas las variables de entorno, leídas una vez, con los defaults y rarezas de Node
internal/jsstr/          semántica de JavaScript: length/slice/trim en UTF-16, Number(), String(n),
                         encode/decodeURIComponent, JSON.stringify de cadenas y objetos ordenados
internal/session/        la cookie firmada pixelforge_session (emitir y leer)
internal/revocations/    revocaciones.json (lo vigila rollback-baseline.py: tocarlo hace la release manual)
internal/oidc/           OIDC (portado de TabUp): discovery, PKCE, canje, URLSearchParams,
                         aviso de cierre (JWT RS256 + JWKS)
internal/queue/          la cola FIFO única con guarda de memoria
internal/drain/          el drenaje privado: estado, socket y cliente
internal/upload/         multipart en streaming a disco con los límites de busboy
internal/imaging/        las comprobaciones baratas de la imagen y el Content-Disposition (RFC 6266)
internal/runner/         execFile de python/process.py: entorno mínimo, grupo de procesos, 180 s
internal/ratelimit/      ventana deslizante por cuenta y por IP, en memoria
internal/sweep/          la limpieza de temporales huérfanos (al arrancar y cada 30 min)
internal/models/         los cuatro ONNX con sha256 fijado
internal/httpapi/        router, middleware (cabeceras, CSP con nonce), rutas y decisión de páginas
docs/GO-PORT.md          esto
```

Solo biblioteca estándar (`go 1.27.4`, sin `require`).

## Subcomandos

| Orden | Qué hace |
|---|---|
| `pixelforge` (o `serve`) | sirve en `HOSTNAME:PORT` (0.0.0.0:3000 por defecto, como el standalone de Next) |
| `pixelforge container` | verifica (o descarga) los modelos en `U2NET_HOME` y sirve: el `CMD` de la imagen |
| `pixelforge models` | solo los modelos, y sale |
| `pixelforge health` | `GET /api/health` local; 0 solo con 200: la sonda del `HEALTHCHECK` |
| `pixelforge drain ACTION LEASE` | cliente del drenaje privado, el mismo contrato que el CLI de Node |
| `pixelforge-drain ACTION LEASE` | lo mismo si el binario se llama así; en la imagen, `/usr/local/bin/pixelforge-drain` es un envoltorio `sh` de `pixelforge drain` |

El contrato del drenaje no cambia: petición `^(begin|status|resume) [a-f0-9]{32}\n`
de 48 bytes como mucho por `$PIXELFORGE_DRAIN_DIR/control.sock` (directorio nuevo
0700, socket 0600); respuesta `{"ok":true,"instancia","cerrado","admitidas","activos","esperando","listo"}`
o `{"ok":false}`; el cliente imprime el JSON y sale con 0, o con 2 ante argumentos
malos, `ok≠true`, 2 s de silencio o más de 256 caracteres. Durante el port, las
combinaciones cruzadas con el cliente y el servidor de Node pasaron `test-drain`.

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

**Cabeceras.** Las de seguridad que Next ponía en todas las respuestas; en `/api/*`
`Cache-Control: no-store, no-cache, must-revalidate`, que gana incluso a la ruta
(en Node también: el `no-store` de `/api/health` nunca llegó). Lo que casaba el
proxy de Next (todo menos `/api*`, `/_next/static`, `/_next/image` y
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
npm ci && npm run build                  # la interfaz, antes que el binario que la embebe
go build ./... && go vet ./... && go test -race ./...
CGO_ENABLED=0 go build -o build/pixelforge ./cmd/pixelforge      # build/ está ignorado

./scripts/run-suites.sh                  # auth y process contra el binario Go (Linux: usa ss y /proc)
./scripts/test-backchannel.sh            # proveedor falso que firma de verdad
node scripts/test-drain.mjs              # Python falso; cliente de drenaje: el binario
```

Las tres aceptan `PIXELFORGE_SERVER_CMD` (por defecto `./build/pixelforge`) para
probar otro binario sin tocar aserciones, y `test-drain.mjs` además
`PIXELFORGE_DRAIN_CMD` (por defecto `./build/pixelforge drain`). `test-process`
necesita el venv de Python con `python/requirements.lock` y los modelos
(`pixelforge models` con `U2NET_HOME`). Fuera de Linux, en vez de `run-suites.sh`:
el binario arrancado con las variables de `run-suites.sh`, el proveedor falso
(`node scripts/idp-falso.mjs 9999 /application/o/pixelforge/`) y
`node scripts/test-auth.mjs` y `test-process.mjs` contra él, como el job de
contenedor de CI.

Lo que cubren las pruebas de Go, además de cada paquete: los seis escenarios de la
prueba de la cola de Node (`internal/queue`), el contrato del socket y del cliente
de drenaje, la cookie byte a byte contra cookies generadas por Node
(`internal/session/testdata`), el fichero de revocaciones escrito por el servidor
Node (`internal/revocations/testdata`), el `Content-Disposition` de Node
(`internal/imaging/testdata`), los límites del multipart, y las rutas de proceso de
punta a punta con un Python falso en `PIXELFORGE_PYTHON`.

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
| Portada sin JavaScript | la pintaba Next en el servidor | solo el marco; la dibuja React | el bundle lee la página y sus datos de `data-*`; el enlace de alta sigue en el HTML |
| Parada | proceso Node | `PIXELFORGE_SHUTDOWN_MS` (8 s): la mitad para terminar solas, luego se cancelan (Python muerto, temporales borrados) | dentro de los 10 s del contenedor |

## Integración con la web

Hecha en `feat/react-go`: `renderer()` devuelve `web.New()`, la imagen arranca con
`CMD ["pixelforge", "container"]` y `/usr/local/bin/pixelforge-drain` es un
envoltorio `sh` de `pixelforge drain`.

## Retirada de Node (0.9.1)

`src/lib` (el TypeScript del servidor Next, fuera de `tsc` y `eslint` desde 0.9.0)
y `scripts/test-turnos.mjs` (sus seis escenarios son pruebas de `internal/queue`)
salen del árbol. `PERSISTENCE` en `scripts/rollback-baseline.py` vigila solo
`internal/revocations/revocations.go`: con el fichero de Node en la lista, su
borrado haría distinta de 0.9.0 cada release posterior, y todas manuales. Node se
queda para compilar la interfaz y correr las suites HTTP.
