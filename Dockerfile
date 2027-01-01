# La interfaz se compila con Node y va dentro del binario Go; el runtime lleva
# Python para el procesador y el binario, y ningún Node.

FROM node:24-alpine@sha256:deb5d6677935319519001805859a80efb24b45a7e9e291f574809f3b938eba6f AS assets
WORKDIR /app
COPY package*.json ./
# Vite, Tailwind y TypeScript son dependencias de desarrollo: instalación
# completa. Sin scripts: los nativos que usa el build (rolldown, el oxide de
# Tailwind) llegan como dependencias opcionales ya compiladas.
RUN npm ci --ignore-scripts
# PostCSS (Tailwind) corre dentro de `vite build` desde postcss.config.mjs: sin
# él el build "funciona" y sale una página sin estilos, así que se copia a mano.
COPY vite.config.mts tsconfig.json postcss.config.mjs ./
COPY public ./public
COPY src ./src
# Las clases de <html> y <body> las escribe Go en esta plantilla, y Tailwind la
# lee (@source en globals.css) para generarlas.
COPY internal/web/templates ./internal/web/templates
RUN npx vite build

FROM golang:1.27.5-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS build
WORKDIR /src
COPY go.mod go.sum* ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
# La interfaz sale de la etapa de arriba y NUNCA del host: internal/web/dist
# está en .dockerignore, así que un `vite build` local no decide qué se embebe.
COPY --from=assets /app/internal/web/dist ./internal/web/dist
# Estático y reproducible: sin cgo y sin rutas de construcción en el binario.
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /pixelforge ./cmd/pixelforge

FROM python:3.13-slim-bookworm@sha256:e7eb637a371cde6969075753238611dfda78dc9eeea4b5790708ebf4f1addee7 AS runtime
# Las mismas variables que la imagen Node, NODE_ENV incluida: en producción es
# la que pide la cookie de sesión Secure.
ENV NODE_ENV=production HOSTNAME=0.0.0.0 PORT=3458 \
    PIXELFORGE_PYTHON=/opt/venv/bin/python3 PIXELFORGE_TMP_DIR=/work \
    U2NET_HOME=/models \
    NUMBA_CACHE_DIR=/work/numba-cache PIXELFORGE_DRAIN_DIR=/tmp/pixelforge-drain
# NUMBA_CACHE_DIR: numba (pymatting, que rembg importa al cargar) compila con
# cache=True y quiere escribir junto al código del venv — imposible con la raíz
# de solo lectura: todos los removebg daban 500, medido. Al tmpfs de /work; se
# recompila en cada arranque y eso es aceptable.
# upgrade además del install: la base arrastra arreglos de seguridad de Debian
# (medido por el Trivy semanal). Solo sirve si esta capa no sale de caché:
# docker.yml construye la etapa runtime siempre de cero (no-cache-filters).
# Sin libgl1 ni libglib2.0-0: solo los pide OpenCV, que rembg 2.0.93 ni declara
# ni importa y no está en el lock; arrastraban Mesa. Lo confirma test-process
# con los modelos reales en amd64 y arm64.
RUN apt-get update && apt-get upgrade -y \
    && apt-get install -y --no-install-recommends libstdc++6 libgomp1 ca-certificates \
    && python3 -m venv /opt/venv \
    && rm -rf /var/lib/apt/lists/*
COPY python/requirements.lock /tmp/requirements.lock
# El mismo Python 3.13 en CI y en el runtime, con las ruedas del lock.
# pip y setuptools al día ANTES de instalar.
# Y pip FUERA al terminar: el runtime nunca instala nada, y pip vendoriza sus
# propias dependencias (pip/_vendor/msgpack 1.1.2, con su out-of-bounds
# conocido) que los escáneres ven aunque jamás se ejecuten. Herramienta de
# construcción, no de servicio. setuptools se queda — pkg_resources sí se
# importa en tiempo de ejecución.
RUN /opt/venv/bin/pip install --no-cache-dir --upgrade pip setuptools \
    && /opt/venv/bin/pip install --no-cache-dir --no-deps --only-binary=:all: -r /tmp/requirements.lock \
    && /opt/venv/bin/pip check && rm /tmp/requirements.lock \
    && /opt/venv/bin/pip uninstall -y pip \
    && python3 -m pip uninstall -y pip
WORKDIR /app
# uid fijo y alto a propósito: es la política de las cinco imágenes (10001), no
# choca con usuarios del sistema del host y los bind mounts saben a quién
# pertenecer. EL MISMO que en las imágenes Node: /models y el estado son suyos.
RUN groupadd --system --gid 10001 pixelforge && useradd --system --uid 10001 --gid pixelforge --home /nonexistent pixelforge \
    && mkdir /work /models && chown pixelforge:pixelforge /work /models
# El procesador, en /app/python como siempre: el servidor lo lanza desde aquí.
COPY --chown=pixelforge:pixelforge python ./python
# El servidor, con la interfaz embebida: aquí no hay node, npm ni node_modules.
# De root y sin escritura para el servicio, como la ruta del drenaje.
COPY --from=build /pixelforge /usr/local/bin/pixelforge
# Ruta neutra del drenaje, la misma que en 0.8.2–0.8.3: el CD la ejecuta dentro
# del contenedor y ahora es el subcomando `drain` del binario.
COPY --chmod=0755 scripts/pixelforge-drain /usr/local/bin/pixelforge-drain
USER pixelforge
EXPOSE 3458
# start-period largo a conciencia: un primer arranque con el volumen de modelos
# vacío descarga ~400 MB verificados antes de escuchar.
# La sonda vive en el binario: sin node, y sin depender de cómo responda una
# página concreta.
HEALTHCHECK --interval=30s --timeout=5s --start-period=300s --retries=3 \
    CMD ["pixelforge", "health"]
# `container` descarga y verifica los modelos (sha256 fijados, también los ya
# presentes) y luego escucha: lo que hacía scripts/container-entrypoint.mjs.
CMD ["pixelforge", "container"]
