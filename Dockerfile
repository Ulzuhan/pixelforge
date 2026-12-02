FROM node:24-bookworm-slim AS build
WORKDIR /app
COPY package*.json ./
RUN npm ci
COPY . .
RUN npm run build

FROM python:3.13-slim-bookworm AS runtime
COPY --from=build /usr/local/bin/node /usr/local/bin/node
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
# Sin libgl1 ni libglib2.0-0: solo los pide OpenCV, que rembg 2.0.88 ni declara
# ni importa y no está en el lock; arrastraban Mesa. Lo confirma test-process
# con los modelos reales en amd64 y arm64.
# npm/npx/yarn fuera: el runtime ejecuta node y python, nunca npm — su CLI trae
# node_modules propios que salen en los escáneres y jamás se usarían.
RUN apt-get update && apt-get upgrade -y \
    && apt-get install -y --no-install-recommends libstdc++6 libgomp1 ca-certificates \
    && python3 -m venv /opt/venv \
    && rm -rf /var/lib/apt/lists/* \
    && rm -rf /usr/local/lib/node_modules/npm /usr/local/bin/npm /usr/local/bin/npx /opt/yarn* /usr/local/bin/yarn /usr/local/bin/yarnpkg
COPY python/requirements.lock /tmp/requirements.lock
# El mismo Python 3.13 en CI y en el runtime, con las ruedas del lock.
# pip y setuptools al día ANTES de instalar.
# Y pip FUERA al terminar: el runtime nunca instala nada, y pip vendoriza sus
# propias dependencias (pip/_vendor/msgpack 1.1.2, con su out-of-bounds
# conocido) que los escáneres ven aunque jamás se ejecuten. Mismo criterio que
# quitar npm: herramienta de construcción, no de servicio. setuptools se queda
# — pkg_resources sí se importa en tiempo de ejecución.
RUN /opt/venv/bin/pip install --no-cache-dir --upgrade pip setuptools \
    && /opt/venv/bin/pip install --no-cache-dir -r /tmp/requirements.lock && rm /tmp/requirements.lock \
    && /opt/venv/bin/pip uninstall -y pip \
    && python3 -m pip uninstall -y pip
WORKDIR /app
# uid fijo y alto a propósito: es la política de las cinco imágenes (10001), no
# choca con usuarios del sistema del host y los bind mounts saben a quién
# pertenecer. Sin él, --system asignaba el siguiente uid libre (999 aquí).
RUN groupadd --system --gid 10001 pixelforge && useradd --system --uid 10001 --gid pixelforge --home /nonexistent pixelforge \
    && mkdir /work /models && chown pixelforge:pixelforge /work /models
COPY --from=build --chown=pixelforge:pixelforge /app/.next/standalone ./
COPY --from=build --chown=pixelforge:pixelforge /app/.next/static ./.next/static
COPY --from=build --chown=pixelforge:pixelforge /app/public ./public
COPY --from=build --chown=pixelforge:pixelforge /app/python ./python
COPY --from=build --chown=pixelforge:pixelforge /app/scripts/container-entrypoint.mjs ./scripts/container-entrypoint.mjs
COPY --chown=pixelforge:pixelforge scripts/drain-control.mjs ./scripts/drain-control.mjs
# Ruta neutra del drenaje, de root y sin escritura para el servicio: el CD la
# ejecuta dentro del contenedor y la imagen Go tendrá la misma, sin Node.
COPY --chmod=0755 scripts/pixelforge-drain /usr/local/bin/pixelforge-drain
USER pixelforge
EXPOSE 3458
# start-period largo a conciencia: un primer arranque con el volumen de modelos
# vacío descarga ~400 MB verificados antes de escuchar.
# Con el Python del sistema y no con node: la imagen Go no lo tendrá. urlopen
# sigue redirecciones y lanza (salida 1) ante un 4xx/5xx o si nadie responde.
HEALTHCHECK --interval=30s --timeout=5s --start-period=300s --retries=3 \
    CMD ["/usr/local/bin/python3", "-I", "-c", "import urllib.request as r; r.urlopen('http://127.0.0.1:3458/', timeout=4)"]
CMD ["node", "scripts/container-entrypoint.mjs"]
