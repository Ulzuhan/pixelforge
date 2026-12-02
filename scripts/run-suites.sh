#!/usr/bin/env bash
#
# Las suites, cada una contra un servidor levantado aquí mismo.
#
# El servidor se arranca con un secreto de sesión propio, y no con el de
# producción: las suites acuñan sus cookies con ese mismo secreto porque esta
# aplicación no tiene login local —la identidad la lleva Authentik entera—, y sin
# eso no habría forma de ejercitar una sola ruta.
#
#   ./scripts/run-suites.sh          # todas
#   ./scripts/run-suites.sh auth     # una
#
# Necesita un build antes. Sale con código distinto de cero si algo falla, que es
# lo que lee CI.
set -uo pipefail
set -m

cd "$(dirname "$0")/.."

# El servidor: por defecto el binario Go (`go build -o build/pixelforge ./cmd/pixelforge`);
# con PIXELFORGE_SERVER_CMD, cualquier otro que lea las mismas variables (HOSTNAME,
# PORT, PIXELFORGE_*), p. ej. el de Node tras `npm run build`:
#   PIXELFORGE_SERVER_CMD="node .next/standalone/server.js" ./scripts/run-suites.sh
# Ruta relativa a la raíz del repositorio, o absoluta. Las aserciones no cambian.
SERVER_CMD="${PIXELFORGE_SERVER_CMD:-./build/pixelforge}"
# Lo que se compiló: el propio binario, o el BUILD_ID de Next si arranca con node.
COMPILADO=.next/BUILD_ID
[ -f "${SERVER_CMD%% *}" ] && COMPILADO="${SERVER_CMD%% *}"

PUERTO="${PORT:-3991}"
export BASE="http://127.0.0.1:$PUERTO"
export PIXELFORGE_SESSION_SECRET="${PIXELFORGE_SESSION_SECRET:-secreto-de-pruebas-pixelforge-32-bytes-minimo}"
LOG="$(mktemp)"
RAIZ_PRUEBAS="$(mktemp -d)"
TEMPORALES="$RAIZ_PRUEBAS/uploads"

TODAS=(auth process)
SUITES=("${@:-${TODAS[@]}}")
[ $# -gt 0 ] && SUITES=("$@")

servidor=""
idp=""

# El proveedor de identidad de mentira. Desde que los endpoints se descubren,
# `/api/auth/login` hace una petición ANTES de redirigir: sin alguien
# escuchando, la suite fallaba por algo que no estaba probando. Y su documento
# usa rutas de Keycloak a propósito, así que probar el desvío prueba también
# que la aplicación obedece al proveedor en vez de llevar rutas escritas.
arrancar_idp() {
  [ -z "$idp" ] || return 0
  node scripts/idp-falso.mjs 9999 /application/o/pixelforge/ >/dev/null 2>&1 &
  idp=$!
  for _ in $(seq 1 40); do
    curl -sf -o /dev/null "http://127.0.0.1:9999/application/o/pixelforge/.well-known/openid-configuration" && return 0
    sleep 0.25
  done
  echo "el idp de pruebas no arrancó"; return 1
}

parar_idp() {
  [ -n "$idp" ] || return 0
  kill "$idp" 2>/dev/null
  wait "$idp" 2>/dev/null
  idp=""
}

parar() {
  [ -n "$servidor" ] || return 0
  # El grupo entero, no el proceso: `next start` levanta un trabajador aparte, y
  # matar sólo al padre deja el puerto ocupado. La siguiente suite encontraría un
  # servidor en pie, decidiría que ya ha arrancado, y mediría el de antes.
  kill -- -"$servidor" 2>/dev/null || kill "$servidor" 2>/dev/null
  wait "$servidor" 2>/dev/null
  servidor=""
  parar_idp
  for _ in $(seq 1 40); do
    ss -tln 2>/dev/null | grep -qE ":$PUERTO " || return 0
    sleep 0.25
  done
  echo "aviso: el puerto $PUERTO sigue ocupado"
}
trap 'parar; parar_idp; exit 130' INT TERM

arrancar() {
  ss -tln 2>/dev/null | grep -qE ":$PUERTO " && { echo "el puerto $PUERTO ya está ocupado"; return 1; }
  arrancar_idp || return 1

  # Los valores de OIDC son de mentira a propósito: ninguna suite completa un
  # inicio de sesión contra el proveedor, sólo comprueban que el desvío se
  # construye y que no saca de casa.
  # Límites apretados a propósito. Con los de por defecto (2 a la vez, 6 en
  # espera) haría falta lanzar nueve peticiones pesadas para ver un rechazo, y el
  # test tardaría minutos. Con 2 y 1, cuatro peticiones bastan y el resultado es
  # el mismo mecanismo.
  rm -rf "$TEMPORALES"
  PIXELFORGE_TMP_DIR="$TEMPORALES" \
  PIXELFORGE_MAX_JOBS="${PIXELFORGE_MAX_JOBS:-2}" \
    PIXELFORGE_MAX_QUEUE="${PIXELFORGE_MAX_QUEUE:-1}" \
    PIXELFORGE_MAX_REQUESTS_PER_HOUR=1000 \
    PIXELFORGE_SESSION_SECRET="$PIXELFORGE_SESSION_SECRET" \
    PIXELFORGE_OIDC_CLIENT_ID=pruebas \
    PIXELFORGE_OIDC_CLIENT_SECRET=pruebas \
    PIXELFORGE_OIDC_REDIRECT_URI="$BASE/api/auth/callback" \
    PIXELFORGE_OIDC_ISSUER="http://127.0.0.1:9999/application/o/pixelforge/" \
    PIXELFORGE_OIDC_INTERNAL_BASE="http://127.0.0.1:9999" \
    PIXELFORGE_ENROLL_URL="https://idp.example.invalid/if/flow/enroll-pixelforge/" \
    PORT="$PUERTO" \
    HOSTNAME=127.0.0.1 \
    $SERVER_CMD >"$LOG" 2>&1 &
  servidor=$!

  for _ in $(seq 1 90); do
    curl -sf -o /dev/null "$BASE/" && break
    sleep 0.5
  done

  # La precondición, afirmada: quien escucha tiene que ser este proceso y no un
  # servidor de una tirada anterior que se quedó vivo. Sin esto se mide un build
  # viejo y nada lo dice.
  local escucha
  escucha=$(ss -tlnp 2>/dev/null | grep ":$PUERTO " | grep -oE 'pid=[0-9]+' | cut -d= -f2 | head -1)
  if [ -z "$escucha" ]; then
    echo "el servidor no arrancó:"
    tail -20 "$LOG"
    return 1
  fi
  local suyo
  suyo=$(tr '\0' '\n' < "/proc/$escucha/environ" 2>/dev/null | grep '^PIXELFORGE_SESSION_SECRET=' | cut -d= -f2-)
  if [ "$suyo" != "$PIXELFORGE_SESSION_SECRET" ]; then
    echo "en $PUERTO escucha otro servidor, no el de esta tirada"
    return 1
  fi
  if [ "$(stat -c %Y "/proc/$escucha")" -lt "$(stat -c %Y "$COMPILADO")" ]; then
    echo "el build es más nuevo que el servidor: falta compilar ($COMPILADO)"
    return 1
  fi
  return 0
}

fallo=0
for suite in "${SUITES[@]}"; do
  arrancar || { fallo=1; continue; }
  printf "%-10s " "$suite"
  salida=$(node "scripts/test-$suite.mjs" 2>&1)
  estado=$?
  echo "$salida" | tail -1
  [ $estado -ne 0 ] && { echo "$salida" | grep -E "✗" | head -10; fallo=1; }
  if [ "$suite" = process ]; then
    [ "$(stat -c %a "$TEMPORALES" 2>/dev/null)" = 700 ] || { echo "  ✗ temporales sin modo 0700"; fallo=1; }
    [ -z "$(find "$TEMPORALES" -mindepth 1 -print -quit 2>/dev/null)" ] || { echo "  ✗ quedaron imágenes temporales"; fallo=1; }
  fi
  parar
done

rm -f "$LOG"
rm -rf "$RAIZ_PRUEBAS"
if [ $fallo -ne 0 ]; then
  echo
  echo "HAY FALLOS"
  exit 1
fi
echo
echo "todo verde"
