# Pixelforge

**Remove a background or turn a logo into a vector.** Compare the original and
the cutout on a checkerboard or a solid colour, then download a transparent PNG or
a scalable SVG. The editor works in English, Spanish, French and German.

[![CI](https://github.com/Ulzuhan/pixelforge/actions/workflows/ci.yml/badge.svg)](https://github.com/Ulzuhan/pixelforge/actions/workflows/ci.yml)
[![Container image](https://github.com/Ulzuhan/pixelforge/actions/workflows/docker.yml/badge.svg)](https://github.com/Ulzuhan/pixelforge/pkgs/container/pixelforge)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

![Interactive comparison of the original photo and the transparent cutout](assets/screenshot.jpg)

- **Background removal** — [rembg](https://github.com/danielgatis/rembg), with four
  models. `u2net` is the default. The alternatives are `isnet-general-use` (hidden and
  rejected on cgroup v2 limits of 2560 MiB or less), `silueta` (good edges, fast) and `u2netp` (fastest, lightest). Alpha
  matting and post-processing are on by default and can be turned off per job.
- **Vectorization** — [vtracer](https://github.com/visioncortex/vtracer) turns a raster
  image into an SVG that scales to a billboard.
- **Temporary processing.** Choosing a file opens a local preview. Each run sends
  the original and settings to your Pixelforge server. The server removes job
  files after processing and sweeps leftovers at startup and every 30 minutes.
- **Editor.** Drop an image, paste it or choose the bundled sample. Run with
  Ctrl/⌘ + Enter and cancel with Escape. Switching the language or theme keeps
  the file, current settings and latest result. You can also open the home page
  with `?lang=en`, `?lang=es`, `?lang=fr` or `?lang=de`.
- **Retouch and export.** Erase or restore details, move around the zoomed
  image, and undo individual strokes. Export PNG, JPEG or WebP locally in the
  browser. WebKit uses a lossless WebP fallback when native encoding is missing.
  Export dimensions are limited to 8192 px per side and 16 megapixels.
- **Cutout to SVG.** Choose the current PNG as the new vectorizer input.
  Compact SVG rounds coordinates to two decimal places. Press Run to submit it.
- **Batch.** Select up to 12 files (100 MB combined). Uploads only begin after
  confirmation. Jobs run sequentially with the current tool's settings.
  Cancel individual items, download results separately or save a local ZIP
  up to 100 MB. Ready files keep distinct numbered names, even after removing a
  row. You can save them offline while the batch stays open. Closing the batch
  discards its temporary results.
- **Sample.** The landing page compares two bundled WebP assets without a
  processing request. The original headphones image was generated for this
  demo. Pixelforge produced the cutout with ISNet, alpha matting and cleanup.
  In the editor, **Try a sample** loads the original so you can run either tool.

## Sign-in

The two expensive routes — `/api/removebg` and `/api/vectorize` — **require an account**.
That is not about privacy but about the CPU: background removal is a neural network, and
an open endpoint on the internet is a free GPU-less compute service for whoever finds it.

Accounts come from an **OIDC provider** — any standard one works, and none of
their paths are written into the code. There is no user table: a session is a signed cookie
carrying the identity the provider vouched for. Without the variables below, nobody can
sign in and the tools stay locked.

## Running it

Three parts, one process to run. The **server is a single Go binary** (standard library
only) that also carries the interface; the **interface is React**, compiled with Vite
into the binary; the actual work is done by **two Python libraries**, one subprocess
per job. Node is only needed to build the interface and run the HTTP suites — nothing
serves from it.

```bash
# Python: the image engines. ~/.pixelforge-venv is where the server looks when
# PIXELFORGE_PYTHON is not set.
python3.13 -m venv ~/.pixelforge-venv
~/.pixelforge-venv/bin/pip install --no-deps --only-binary=:all: -r python/requirements.lock

# The interface: Vite writes it to internal/web/dist, which the binary embeds
npm ci
npm run build

# The server, with the interface inside
go build -trimpath -o build/pixelforge ./cmd/pixelforge
U2NET_HOME=~/.u2net ./build/pixelforge models   # the four models, sha256-checked (~400 MB), once
U2NET_HOME=~/.u2net PIXELFORGE_SESSION_SECRET=… ./build/pixelforge   # http://localhost:3000
```

Renovate keeps Python updates in a dedicated pull request for manual review.
Treat the direct pins and their resolved lock as one change. If the bot only
changes the pins, include the reviewed lock before merging the update.

To change Python dependencies, edit the four direct pins in
`python/requirements.txt`. Keep `rembg[cpu]` for the ONNX runtime. Regenerate
with Linux, Python 3.13 and pip in a temporary environment. Review the diff
and rerun the processing suite with the built binary and the verified models.

```bash
lock_env=$(mktemp -d)
python3.13 -m venv "$lock_env"
"$lock_env/bin/python" scripts/python_lock.py --write
python3 scripts/python_lock.py
"$lock_env/bin/python" -m pip install --no-deps --only-binary=:all: -r python/requirements.lock
"$lock_env/bin/python" -m pip check
PIXELFORGE_PYTHON="$lock_env/bin/python" U2NET_HOME=~/.u2net bash scripts/run-suites.sh process
```

The resolver keeps compatible transitive pins from the current lock. When a
direct dependency needs a different transitive version, review and update that
constraint before regenerating. Only packages still required are written.
The check without `--write` is offline. CI and Docker install only the wheels
listed in the lock. `pip check` fails the build if a required dependency is
missing or incompatible.

The binary does not read `.env` files: export the variables below, or use Docker
Compose, which reads `.env` ([`DEPLOYMENT.md`](DEPLOYMENT.md)). In the container image,
`pixelforge container` fetches and verifies the models before it listens.

| Variable | Purpose |
|---|---|
| `PIXELFORGE_SESSION_SECRET` | HMAC key that signs the session cookie. Without it nobody can sign in. |
| `PIXELFORGE_OIDC_CLIENT_ID` / `_SECRET` | OIDC client credentials. |
| `PIXELFORGE_OIDC_REDIRECT_URI` | Must match one of the URIs registered in the provider. |
| `PIXELFORGE_OIDC_ISSUER` | The provider's issuer URL. Every endpoint (authorize, token, userinfo, end-session, JWKS) is read from its `/.well-known/openid-configuration`, so no provider-specific paths are baked in |
| `PIXELFORGE_OIDC_INTERNAL_BASE` | The provider as this server sees it — redeeming the authorization code never leaves the internal network. |
| `PIXELFORGE_ENROLL_URL` | Where somebody with no account is sent to ask for one: your provider's enrolment flow. It is the landing page's "Request an account" button, and without it there is no button — which is right when the provider has no self-service sign-up. It used to be a constant in the source pointing at *our* provider, so anyone deploying this handed their visitors a sign-up link into a stranger's identity provider. |
| `PIXELFORGE_ACCOUNT_URL` | The provider's own account page — email, password, second factor, sessions. None of that belongs to this app, and without it the account menu simply does not link anywhere. Authentik serves it at `/if/user/`. |
| `PIXELFORGE_PUBLIC_HOST` | Public hostname the origin check compares against. Unset, the incoming `Host` is used, which is right behind a tunnel that preserves it — verified. Only needed behind a proxy that rewrites `Host` with an internal name. |
| `PIXELFORGE_SESSION_TTL_HOURS` | Session lifetime, clamped to 1–24 h; default 12. |
| `PIXELFORGE_PYTHON` | Absolute path to the audited Python interpreter. |
| `PIXELFORGE_TMP_DIR` | Private temporary workspace; defaults to `.pixelforge-tmp`. |
| `PIXELFORGE_STATE_DIR` | Writable directory for persisted back-channel logout revocations (`revocaciones.json`). |

`PIXELFORGE_PYTHON` selects the interpreter; without it the development fallback is `$HOME/.pixelforge-venv/bin/python3`. Production should set it explicitly.


**Losing access takes effect immediately.** `POST /api/auth/backchannel-logout`
implements OIDC Back-Channel Logout — point the provider at it in the client's
*Logout URI*. The session here is a signed cookie with no server-side state, so
there is nothing to delete: the notification records that person on a small
revocation list (an opaque id and a date, pruned automatically), and their
cookies stop working from that moment. Sessions also expire on their own after
PIXELFORGE_SESSION_TTL_HOURS (12 by default, 24 maximum), which is the bound that
holds even when no notification arrives — the provider only notifies clients
whose access token is still alive.

## API

| Route | Auth | Purpose |
|---|---|---|
| `GET /api/health` | public | Liveness check (`200 {"ok":true}`, `Cache-Control: no-store`). |
| `POST /api/removebg` | account | Image in, cut-out PNG out. Takes `model`, `alphaMatting`, `postProcess`. |
| `POST /api/vectorize` | account | Image in, SVG out. Takes the vtracer quality parameters. |

## Limits

These controls exist for the same reason: this app is the only one here that
spends real CPU and real memory on a request.

| Variable | Default | What it bounds |
|---|---|---|
| `PIXELFORGE_MAX_PIXELS` | `40000000` | Pixels in the uploaded image, checked from the header before decoding |
| `PIXELFORGE_MAX_OUTPUT_BYTES` | `268435456` | Maximum generated PNG or SVG before the server reads it |
| `PIXELFORGE_MAX_JOBS` | `1` | Python processes running at once across both processing routes |
| `PIXELFORGE_MAX_QUEUE` | `12` | Global waiting limit. Each account can occupy at most half, rounded up. A full queue returns 503 with `Retry-After` |
| `PIXELFORGE_MIN_MEM_AVAILABLE_MB` | `1024` | Minimum host `MemAvailable` headroom required before starting a queued job |
| `PIXELFORGE_MIN_CGROUP_FREE_MB` | `768` | Minimum cgroup free memory headroom required before starting a queued job |
| `PIXELFORGE_MEM_POLL_MS` | `1500` | Poll interval when deferring a job due to low memory headroom |
| `PIXELFORGE_MAX_WAIT_MS` | `90000` | Maximum queue/deferral wait before returning `503` with `Retry-After` |
| `PIXELFORGE_MAX_REQUESTS_PER_HOUR` | `30` | Requests admitted per signed identity and client IP each hour |

The pixel budget is not the same thing as the 50 MB upload cap, and that difference
is the whole point: a flat-colour 8000×8000 PNG is 197 KB on disk and 64 million
pixels in memory. Measured against this service before the budget existed, those
197 KB took **2.1 GB of resident memory and eleven seconds of CPU** to remove a
background. Forty megapixels lets any phone photo of today through.

Both processing routes share a queue. With the default single worker, the account
finishing a job yields to the other accounts already waiting. Jobs within an
account stay in arrival order. With multiple slots, the scheduler first picks
the least represented account among active jobs, breaking ties in turn order.
The memory gate still applies before each start.

The editor sends a random 32-digit hexadecimal `X-PixelForge-Job` header per
attempt. An authenticated same-origin `GET /api/job` with the same header
reports `waiting` or `processing` for that account only. Unknown, expired or
foreign handles return 204. There is no history or result storage. Polling
stops once processing starts and does not consume an image request. The
original POST returns the file and `Server-Timing` durations in milliseconds.
Closing a batch discards local results. While it is open, retry a failed image
individually or resume pending files. Completed images are not uploaded again.
If another tab switched accounts, return to the original account in that
other tab and retry. The editor checks the account before resuming uploads.
An optional `X-PixelForge-Editor` header binds a page to its original account
without sending an email or user ID. A mismatch returns `412` before charging
quota. Authentication still requires a valid session cookie.

The queue matters for the same reason. Six simultaneous requests used to start six
Python processes — measured, each going from 5 to 29 seconds fighting over this
machine's four cores. With large images that stops being slowness and becomes the
machine's memory, and what runs out of it is not just this service: it is the other
four and the identity provider, which live on the same box.

## Tests

The server has Go tests, package by package; the HTTP behaviour is pinned by Node
suites that run against the built binary, each starting its own server:

```bash
npm run build                            # the interface first: the binary embeds it
go vet ./... && go test -race ./...
go build -o build/pixelforge ./cmd/pixelforge
node --test scripts/tests/batch-names.test.mjs  # batch filenames only, Node 24
./scripts/run-suites.sh                  # batch names, auth and process (Linux: uses ss and /proc)
./scripts/run-suites.sh auth             # one
npm run test:drain                       # the private drain, with a fake Python
npm run test:backchannel                 # back-channel logout against a provider that really signs
python3 -m unittest discover -s scripts/tests   # the rollback resolver and the weekly release
```

`test-auth` covers the door — a legitimate session gets in, twelve forged ones do
not, and `?next=` cannot be pointed off-site. `test-process` covers what gets
uploaded and what it costs: the pixel budget, the queue, files that are not images,
the vtracer settings, and the filename that comes back in `Content-Disposition`.

There is no local sign-in — the OIDC provider owns identity — so the suites mint their
session cookie with the same secret the test server runs with. It is the only way
to exercise a route without standing up an identity provider for every run.

## Stack

Go (standard library) · React 19 · Vite · Tailwind CSS v4 · TypeScript, with `rembg` +
`vtracer` + Pillow in Python behind them. How the server moved from Next.js to Go, and
what it does differently, is in [`docs/GO-PORT.md`](docs/GO-PORT.md). Deployment recipes for Docker Compose and a hardened systemd user service are in [`DEPLOYMENT.md`](DEPLOYMENT.md).

## Optional checks with KaiCorp Account

Set `PIXELFORGE_ACCOUNT_SESSION_SOCKET` to the absolute path of this
tool's private `check.sock`. Configure OIDC with the registered client UUID
and mount only the `pixelforge` channel directory read-only. Leave this
variable unset on standalone installations.

The first activation requires signing in again with Account. Subsequent
private requests check the exact provider session. If Account is temporarily
unavailable, retry later. Revocation does not erase previously downloaded
data or cancel work already authorized.
