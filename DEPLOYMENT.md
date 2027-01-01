# Despliegue y operación

PixelForge procesa entradas no confiables con librerías nativas y redes neuronales. Debe publicarse como **una sola instancia** detrás de un proxy HTTPS. La cola y el rate limit viven en memoria: varias réplicas no comparten sus contadores y multiplican el máximo real de procesos.

Desde 0.9.0 el servidor es un único binario Go, `pixelforge`, con la interfaz React (compilada con Vite) embebida dentro; el trabajo lo sigue haciendo `python/process.py` en un proceso por trabajo. La imagen lleva Python y el binario, y ningún Node: Node solo compila la interfaz y corre las suites.

## Docker Compose

1. Copia `.env.example` a `.env`. Genera `PIXELFORGE_SESSION_SECRET` con `openssl rand -hex 32` y configura OIDC. Añade `PIXELFORGE_ENROLL_URL` con el flujo de alta de tu proveedor: es el botón «Request an account» de la portada y sin ella no aparece — que es lo correcto si tu proveedor no tiene alta autoservicio.
2. Construye y arranca con `docker compose up -d --build`.
3. **Los modelos se descargan al primer arranque, verificados**: antes de escuchar, el binario baja los cuatro ONNX permitidos a `/models` (~400 MB) y comprueba su sha256 contra los valores fijados en su código — si el origen sirviera otros bytes, el servicio se niega a arrancar. El healthcheck (`pixelforge health`) da 5 minutos de margen a ese primer arranque; los siguientes son inmediatos porque `/models` es persistente. Sin salida a internet, siembra el volumen copiando los `.onnx` a mano: si ya existen no se descargan, pero su sha256 se comprueba igual que el de una descarga.
4. Publica sólo el proxy TLS. Compose enlaza PixelForge a `127.0.0.1:3458`.

El contenedor corre sin root, sin capacidades, con raíz de solo lectura y subidas en un tmpfs privado. Si montas `/work` como `tmpfs` (por ejemplo `mode=1777` en Podman rootless), fija `PIXELFORGE_TMP_DIR=/work/jobs` y un volumen escribible para revocaciones con `PIXELFORGE_STATE_DIR=/state`. Con los turnos por cuenta predeterminados (`PIXELFORGE_MAX_JOBS=1`, `PIXELFORGE_MAX_QUEUE=12`), los trabajos de `/api/removebg` y `/api/vectorize` corren de uno en uno y solo arrancan si quedan al menos `PIXELFORGE_MIN_MEM_AVAILABLE_MB` (`1024` MiB en host) y `PIXELFORGE_MIN_CGROUP_FREE_MB` (`768` MiB en cgroup), reintentando cada `PIXELFORGE_MEM_POLL_MS` (`1500` ms) hasta `PIXELFORGE_MAX_WAIT_MS` (`90000` ms). Cada cuenta puede ocupar hasta la mitad de las plazas de espera, redondeada hacia arriba. Al terminar un trabajo se da paso a las demás cuentas en espera. Se conserva el orden de llegada dentro de cada cuenta. El consumo depende del modelo y de la imagen. Comprueba el margen antes de aumentar la concurrencia. El endpoint de salud `GET /api/health` responde `200 {"ok":true}` sin pasar por OIDC.

## Proxy inverso obligatorio

El proxy debe reemplazar —no anexar desde el cliente— `X-Forwarded-For`, `X-Forwarded-Host` y `X-Forwarded-Proto`. Limita el cuerpo a 51 MiB, aplica timeout de petición superior a 180 s y no almacenes cuerpos ni URLs completas en logs. Ejemplo nginx:

```nginx
location / {
  client_max_body_size 51m;
  proxy_read_timeout 200s;
  proxy_send_timeout 200s;
  proxy_set_header X-Forwarded-For $remote_addr;
  proxy_set_header X-Forwarded-Host $host;
  proxy_set_header X-Forwarded-Proto https;
  proxy_pass http://127.0.0.1:3458;
}
```

La aplicación también corta multipart en streaming a 50 MiB; el límite del proxy protege recursos antes de que el servidor reciba la petición.

## Release y vuelta atrás

Cada candidata se prueba contra la release anterior publicada, resuelta sola y
verificada por su ejecución firmada: anterior → candidata → anterior en ARM64,
sobre el mismo estado y con drenaje. `docker.yml` lo hace sobre los bytes exactos
antes de crear el índice y los tags. `release/deploy.json` declara si el host
del CD puede desplegarla sin intervención; un cambio en el código que escribe
`revocaciones.json` (`PERSISTENCE` en `scripts/rollback-baseline.py`) exige
`manual`. Detalle en [deploy/rehearsal](deploy/rehearsal/README.md).

## Release automática semanal

El primer intento programado indica en el resumen la demora aproximada
respecto al lunes a las 14:17 UTC. Antes de repetir una ejecución compara
la hora de creación del evento con la hora de inicio del trabajo.

Solo `release` puede abrir una PR. Con una política `manual` válida y un
motivo en `release/deploy.json`, un cambio de imagen devuelve `manual` y
explica la revisión pendiente. `skip` indica por qué se omite la entrega.
Ninguno de estos resultados solicita un token de escritura. Un ensayo
explícito comprueba el acceso de lectura. Una política inválida o un
control fallido siguen dando error. Antes de etiquetar se comprueba la
política del commit de la versión y de la punta de `main` descargada.

`release-auto.yml` mira qué ha entrado en `main` desde
el último tag. Hay release si se cumple todo esto:

- cada commit es una actualización que Renovate mergeó solo tras el CI
  obligatorio, o un PR que solo toca ficheros que no llegan a la imagen;
- alguno cambia algo más que `.github/` y esos ficheros;
- `release/deploy.json` dice `auto` y el CI de `main` está en verde.

En ese caso, la App `kaicorp-release` abre «Preparar vX.Y.Z» con el parche
siguiente (`package.json`, `package-lock.json` y `CHANGELOG.md`) y lo deja en
auto-merge. Cuando el CI de `main` termina en verde sobre ese commit, la App crea
el tag y `docker.yml` lo publica como cualquier release.

Los ficheros que no llegan a la imagen (`OUTSIDE_IMAGE`, en
`scripts/release-auto.py`) son los que no pueden cambiar ni los bytes ni las
etiquetas de lo que se publica:

- `renovate.json` y la propia release automática: su workflow,
  `scripts/release-auto.py`, sus pruebas y este documento;
- las pruebas y lo que solo ellas usan: `**/*_test.go`, `**/testdata/**`,
  `scripts/tests/`, `scripts/test-*`, `scripts/run-suites.sh`, `scripts/comun.mjs`,
  `scripts/idp-falso.mjs` y `ci.yml`, que aquí no construye nada (`docker.yml`
  publica por su cuenta);
- la documentación: `README.md` y `docs/`.

Una prueba puede decidir **si** se publica (el CI de `main` tiene que estar en
verde), nunca **qué** se publica. Lo vigilan dos pruebas:

- **La de la etapa final del `Dockerfile`:** comprueba fichero a fichero que
  ninguno llega a ella. `go build` nunca compila un `_test.go` ni mira dentro de
  `testdata/`, y otra prueba comprueba que ningún `go:embed` los recoja.
- **La de la ruta de build:** recorre lo que ejecutan `docker.yml` y las líneas
  `RUN` del `Dockerfile`, y los ficheros y directorios que eso nombra, como
  `scripts/rollback-baseline.py` o el ensayo de `deploy/rehearsal/`. Sigue también
  rutas con variable, `npm run` y `go test`. Falla si algo de ello está en la
  lista.

Un PR humano que solo toca `OUTSIDE_IMAGE` no frena la release, porque no cambia
lo que se despliega: sale listado en el resumen del job y en el PR de release.
Cualquier otro commit humano, también un PR de Renovate mergeado a mano o un
commit sin PR, para la release automática hasta el siguiente tag: esa release la
prepara una persona. El job queda en verde y dice por qué. Sale en rojo, y GitHub
avisa, cuando el CI de `main` está en rojo, hay una versión preparada sin tag,
sigue abierto un PR de release o un cambio toca `release/` o `PERSISTENCE`. Las
reglas están en `scripts/release-auto.py`.

Una ejecución a mano (`workflow_dispatch`) es un ensayo salvo que se desmarque:
decide, prueba el token de la App y no abre nada. La clave de la App vive en el
entorno `release`, que solo admite `main`. Para parar las releases automáticas,
`gh workflow disable release-auto.yml` y cerrar el PR de release si hay uno
abierto.

## Caché de la imagen publicada

`docker.yml` reutiliza la caché de BuildKit solo en las etapas `assets` (`npm ci`
y `vite build`) y `build` (`go build`): dependen de los locks y del código, así
que su clave de caché es fiel.
La etapa `runtime` se construye siempre de cero (`no-cache-filters: runtime`),
porque su `apt-get upgrade` y su `pip install --upgrade pip setuptools` dependen
del día en que se ejecutan, no del repositorio. Con caché, un push a `main`
publicaba los paquetes de Debian de la última vez que cambió esa capa y Trivy
lo paraba con CVE ya corregidas (run 46443941224: `libzstd1` y `zlib1g`). Los
tags `v*` siguen construyéndose enteros sin caché (`no-cache`), sin el filtro: buildx
rechaza `--no-cache` junto a `--no-cache-filter`. El umbral de
Trivy no cambia: CRITICAL y HIGH con arreglo publicado, sin excepciones.

## Drenaje privado antes de parar el contenedor

No hay endpoint HTTP de control. La imagen usa un socket Unix `0600` dentro
de un directorio `0700` nuevo en el tmpfs privado `/tmp`. No expongas ni
compartas ese directorio. Fuera del contenedor (el binario a mano o con systemd)
es optativo:
`PIXELFORGE_DRAIN_DIR` debe apuntar a un directorio absoluto aún inexistente,
en un padre privado o con sticky bit.

El operador coordina **en exclusiva** la ventana y actúa sobre el ID completo
del contenedor exacto, no sobre un nombre reutilizable. Genera un token de 32
hexadecimales con `openssl rand -hex 16`. Desde el host, sustituye `"$cid"` por
esa identidad verificada:

```sh
podman exec "$cid" /usr/local/bin/pixelforge-drain begin "$token"
podman exec "$cid" /usr/local/bin/pixelforge-drain status "$token"
```

`/usr/local/bin/pixelforge-drain` es la ruta neutra desde 0.8.2: desde 0.9.0 un
envoltorio `sh` de `pixelforge drain`, el subcomando del binario; en 0.8.2–0.8.3
envolvía `node scripts/drain-control.mjs`. El contrato es el mismo: JSON por
stdout, salida 0 si el socket respondió `ok` y 2 en cualquier otro caso. Las
imágenes hasta 0.8.1 solo tienen `node scripts/drain-control.mjs`, con los
mismos argumentos.

`begin` cierra la admisión en ambas rutas antes de leer el multipart; rechaza
nuevos trabajos con 503/Retry-After sin publicar contadores. Los admitidos,
incluidos los que aún reciben la imagen, conservan su turno; su contador no
baja hasta que se prepara la respuesta y acaba la limpieza. El control no
elimina ni altera trabajos. Conserva `instancia` de la **primera** respuesta:
`status` debe devolver esa misma instancia, `cerrado=true`, `listo=true` y cero
en `admitidas`, `activos` y `esperando`. Verifica otra vez ID, estado y sesión
justo antes de parar. Coordina el cierre de conexiones con el proxy: el dato
privado no confirma que una respuesta preparada ya se haya enviado al cliente.

Usa un plazo finito. Ante error, timeout, proceso cambiado o socket ausente
**no pares**; comprueba el origen y abandona el corte. Para cancelar en la
misma instancia y bajo la misma exclusión, vuelve a abrir con
`podman exec "$cid" /usr/local/bin/pixelforge-drain resume "$token"`. No emitas
`begin` otra vez para ocultar un reinicio ni compartas el token en logs. El
token equivocado no permite tomar o reabrir una operación existente. No
automatices la primera transición desde una versión sin este mecanismo:
requiere ventana supervisada con corte de admisión externo y política
explícita para trabajos que no se pueden medir.

La prueba `npm run test:drain` usa el binario construido, dos peticiones
autenticadas ficticias, un procesador sin modelos y un socket local. Comprueba
drenaje/retorno a servicio, no inferencia ni un corte ARM64 de producción.

## systemd

Compila la interfaz y el binario (`npm ci && npm run build`, y después `CGO_ENABLED=0 go build -trimpath -o build/pixelforge ./cmd/pixelforge`: la interfaz queda dentro). Instala el binario en `/usr/local/bin/pixelforge`, `python/` en `/opt/pixelforge/python` (el directorio de trabajo de la unidad, desde donde se lanza `python/process.py`) y el venv en `/opt/pixelforge-venv` con `python/requirements.lock`; crea el usuario `pixelforge` y los directorios `/var/lib/pixelforge/{tmp,models}` con modo `0700`. Copia `deploy/pixelforge.service`, coloca secretos con permisos `0600` en `/etc/pixelforge.env`, ejecuta `systemctl daemon-reload` y habilita la unidad.

La unidad ejecuta el binario Go y nada de Node; `NODE_ENV=production` conserva el nombre que tenía con Node porque es la variable con la que el binario marca `Secure` la cookie de sesión. Arranca `pixelforge` a secas, que sirve sin tocar los modelos: descárgalos y verifícalos antes, y tras cada cambio de versión, con `sudo -u pixelforge U2NET_HOME=/var/lib/pixelforge/models /usr/local/bin/pixelforge models` (lo mismo que hace `pixelforge container` en la imagen antes de escuchar).

## Privacidad, modelos y backups

Las imágenes viven sólo durante la petición, en carpetas `0700` y ficheros `0600`; un `finally` las elimina y el arranque y un barrido cada 30 minutos eliminan huérfanos de más de 30 minutos. No respaldes el directorio temporal ni vuelques cuerpos HTTP. El volumen de modelos sí puede respaldarse: contiene pesos públicos, no imágenes de usuarios.

El SVG se entrega como attachment con `Content-Security-Policy: default-src 'none'; sandbox`; la interfaz lo previsualiza desde una URL `blob:`. No cambies a inline en el origen de la aplicación.

## Identidad y respuesta a incidentes

Las sesiones firmadas duran 12 horas por defecto, máximo 24, y no tienen revocación local. Deshabilitar una cuenta en OIDC no elimina una cookie ya emitida; rota `PIXELFORGE_SESSION_SECRET` para invalidar todas. Los endpoints OIDC requieren HTTPS salvo loopback y tienen timeout de 10 s.

El proxy debe conservar `X-PixelForge-Job` y evitar el almacenamiento en caché de `GET /api/job`. El editor consulta ahí el turno de su propia cuenta mientras espera. La respuesta del POST incluye `Server-Timing` con las duraciones de cola y proceso en milisegundos. Asegura que el tiempo de espera del proxy cubre la suma de la espera en cola, los 180 segundos del motor y el envío.

Supervisa respuestas 401/403/413/429/503/500, longitud de cola, memoria, espacio de tmpfs, reinicios y descargas inesperadas de modelos. Una oleada de 429 indica abuso de una identidad o IP; 503 sostenidos indican saturación legítima o límites demasiado altos para el hardware.

## Puerta de despliegue

Ejecuta `npm ci`, instala el lock auditado `python/requirements.lock`, y después `npm run typecheck`, `npm run lint`, `npm run build`, `go vet ./...`, `go test -race ./...`, `CGO_ENABLED=0 go build -trimpath -o build/pixelforge ./cmd/pixelforge`, las suites contra ese binario (`npm test`, `npm run test:drain`, `npm run test:backchannel`), `npm audit --omit=dev` y `pip-audit -r python/requirements.lock`. No despliegues con una comprobación roja.

## Lo que se le exige al proxy de delante

Dos cosas, y las dos están comprobadas en vivo contra el túnel de Cloudflare:

- **`X-Forwarded-For` debe llegar con la dirección real al final.** El límite de
  peticiones toma el último valor, no el primero, y eso es deliberado: el primero lo
  escribe quien llama. Verificado — mandando `X-Forwarded-For: 1.2.3.4` desde fuera,
  a la aplicación le llega `1.2.3.4,<la de verdad>`. **Expuesto sin proxy sí se
  esquiva**, de ahí que la aplicación deba escuchar sólo en loopback.
- **`Host` debe traer el nombre público.** La comprobación de origen lo usa a él y
  no a `X-Forwarded-Host`, porque esa segunda **el túnel no la reemplaza** —también
  verificado— y quien llama puede escribirla. Si el proxy reescribe `Host` con un
  nombre interno, hay que poner `PIXELFORGE_PUBLIC_HOST`.
