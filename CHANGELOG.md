# Changelog

Starts at 0.8.2. Earlier releases are described by their tags and pull requests.

## 0.9.0 — 2026-12-02

The server moves from Next.js to Go; the interface stays React and Python keeps
doing the work. Node only builds the interface and runs the HTTP suites.

- One Go binary, `pixelforge`, replaces the Next.js server: the same routes,
  the same `pixelforge_session` cookie and secret, the same
  `revocaciones.json`, the same queue limits and the same drain contract, so
  sessions and revocations hold across 0.8.3 → 0.9.0 → 0.8.3.
- The interface is built with Vite and embedded in the binary. Go writes the
  HTML document — CSP nonce on every script and stylesheet, canonical and
  social tags from `PIXELFORGE_PUBLIC_HOST`, `noindex` on the 404 — and React
  mounts the landing, the tool or the not-found page on `#app`, with the
  account and the deployment's links (`PIXELFORGE_ACCOUNT_URL`,
  `PIXELFORGE_ENROLL_URL`, `PIXELFORGE_ACCOUNT_SESSION_URL`,
  `KAICORP_FOOTER_LINKS`) as `data-*` attributes. The UI is unchanged.
- Hashed assets under `/assets/` are cached for a year; `og.jpg` and the
  KaiCorp mark for an hour. The build manifest is never served.
- The three typefaces (Space Grotesk, Inter, JetBrains Mono) are self-hosted
  woff2 files inside the binary instead of `next/font`, which fetched them from
  Google at build time. `font-src 'self'` holds with nothing to allow.
- The image has three stages: Node builds the interface, Go builds a static
  binary (`CGO_ENABLED=0`), and the runtime is `python:3.13-slim-bookworm` with
  the same venv, lock, user (uid 10001), environment and mounts as before, plus
  the binary. No `node`, `npm` or `node_modules` in it. `CMD ["pixelforge"]`
  downloads and verifies the four models before listening, which
  `scripts/container-entrypoint.mjs` did, and the `HEALTHCHECK` is
  `pixelforge health`.
- `/usr/local/bin/pixelforge-drain` stays at the same path with the same
  contract; it now `exec`s `pixelforge drain`. `scripts/drain-control.mjs` and
  `scripts/container-entrypoint.mjs` are gone with Node.
- The ARM64 return rehearsal drains every version through
  `/usr/local/bin/pixelforge-drain` with no `node` fallback: the previous
  release, 0.8.3, has the path, and a release without it could not be drained
  by the CD's argv after a return.
- CI builds the interface and the binary, runs `go vet` and `go test -race`,
  typechecks and lints the interface, and runs the drain, auth, process and
  back-channel suites against the binary. The real-runtime jobs also check that
  the image has no `node`, that `pixelforge health` passes and that the binary
  and the drain path are root-owned.
- Removed `next`, `eslint-config-next` and `busboy`. The TypeScript of the Node
  server in `src/lib` is no longer built or linted and goes in a separate
  change, as in the TabUp port.

Declared differences from 0.8.3:

- Models already in `/models` are checked by sha256 at start, like a fresh
  download; before, any file with the right name was trusted.
- The Python processor starts with a minimal environment instead of
  inheriting the server's, secrets included.

## 0.8.3 — 2026-12-02

First published release with the 0.8.2 changes below.

- Publish from tags again. The `v0.8.2` tag published nothing: on tag builds
  `docker.yml` passed `--no-cache` together with the `--no-cache-filter` added
  for the runtime stage, which buildx refuses, so both architectures stopped
  before building. The filter now applies only outside tags, which already
  build everything without cache.
- The return rehearsal's previous release is the highest tag whose own
  publication succeeded. A tag that never published, like `v0.8.2`, is
  skipped: the CD never ran it. 0.8.3 is tested against 0.8.1, the release the
  host runs.

No storage-format, API, session or runtime-configuration change.
`release/deploy.json` stays `auto`.

## 0.8.2 — 2026-12-02 (tagged, never published)

- Add the neutral drain path `/usr/local/bin/pixelforge-drain`: a `sh` wrapper
  that `exec`s `scripts/drain-control.mjs` with the same contract
  (`begin|status|resume <32 hex>`, JSON on stdout, exit 0 or 2). The KaiCorp CD
  can drain through it from this release on, and the Go image will keep the
  same path without Node. `node scripts/drain-control.mjs` stays, so the CD's
  current argv and any rollback to this release keep working.
- Stop calling `node` inside the runtime from outside the application:
  - the `HEALTHCHECK` uses the system Python;
  - CI exercises the drain contract through the new path, including the
    exit-2 refusals for bad usage and foreign leases;
  - the ARM64 return rehearsal probes in Python (`deploy/rehearsal/runtime.py`)
    and drains every version before stopping it, as the CD does. Only a
    previous image without the new path (up to 0.8.1) falls back to the Node
    CLI, and the candidate never does.
- Drop `libgl1` and `libglib2.0-0` from the runtime. Only OpenCV needs them;
  rembg 2.0.88 neither declares nor imports it and it is not in the lock. They
  pulled in Mesa.

No storage-format, API, session or runtime-configuration change.
`release/deploy.json` stays `auto`.
