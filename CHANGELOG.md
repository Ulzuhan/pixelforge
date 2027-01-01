# Changelog

## 0.13.1 — 2027-01-01

- Update the background removal processor to rembg 2.0.98 and align the locked Python dependencies.
- Pin the build and runtime base images and update the frontend build tools. Model files and session formats are unchanged.

## 0.13.0 — 2026-12-30

- Verify each private operation against the individual Account session when the local channel is configured. Sign in once to replace an older session.
- Check revocations before accepting work and retry after temporary verification errors. This release requires a supervised cutover.

## 0.12.6 — 2026-12-28

- Update fflate to 0.8.3 for ZIP downloads. Keep filenames unique after removing images and adding others with the same name.
- Pause uploads and retries if another tab switches accounts. Return to the original account to continue the batch without reprocessing completed files.
- Keep long filenames within the batch view on small screens. Show account changes in English, Spanish, French and German.

## 0.12.5 — 2026-12-27

- Use the common application menu with keyboard navigation and display preferences. Keep the image workspace and processing controls independent.

## 0.12.4 — 2026-12-23

- Align the CPU image tools with the direct Python requirements, including rembg 2.0.93 and urllib3 2.8.1.
- Verify locked wheels during CI and image builds. Document how to regenerate the lock with Python 3.13.

Starts at 0.8.2. Earlier releases are described by their tags and pull requests.

## 0.12.3 — 2026-12-23

- Update the shared application header to 0.2.2 and keep the existing app switcher links as the default for every theme.

## 0.12.2 — 2026-12-21

- Add Games to the app switcher in all four languages.

## 0.12.1 — 2026-12-21

- Add OneLeft to the app switcher in all four languages.

## 0.12.0 — 2026-12-17

- Rotate jobs between accounts, keeping submission order within each account.
  By default at most six of the twelve waiting places belong to one account.
- Show upload, queue and processing phases in English, Spanish, French and
  German. A private status check uses a short-lived, account-scoped job ID.
- Retry an interrupted image or resume pending files without resending completed
  ones. Keep successful downloads available and respect server retry delays.
- Allow separate time for upload, queueing and processing. Report queue and
  worker durations on successful responses. Keep worker and memory limits intact.

## 0.11.0 — 2026-12-17

- Use U²-Net by default and skip ISNet on hosts with a cgroup v2 limit of
  2560 MiB or less.
- Erase or restore details with a brush, zoom, pan, undo and redo.
- Preview file sizes and export PNG, JPEG or WebP in the browser with
  configurable dimensions, margins and background.
- Trace the current cutout as an SVG and optionally round coordinates
  to two decimal places.
- Process up to 12 images per batch, one at a time, with separate cancellation,
  individual downloads and a ZIP archive. Available in all four languages.

## 0.10.3 — 2026-12-17

- Keep the active image and its job when another image is pasted or dropped.
  Wait for completion or use Cancel or Escape to stop a job explicitly.
- Block accidental mode switches and duplicate starts while processing.
  Explain blocked replacements in English, Spanish, French and German.

## 0.10.2 — 2026-12-16

- Open the StatusDrop dashboard from the app switcher. Keep System status on
  the public board for visitors and signed-in users in all four languages.
- Pin the release builder to the patched Go 1.27.5 multi-platform image.

## 0.10.1 — 2026-12-15

- Remember the selected language and theme when opening KaiCorp Account and
  switching between hosted tools. Keep sign-in URLs and session handling
  unchanged.

## 0.10.0 — 2026-12-14

- Compare the original sample photo with its ISNet cutout and try different
  backgrounds before signing in.
- Remove backgrounds and vectorize images in a redesigned editor with a
  before-and-after view, adjustable settings and PNG or SVG downloads.
- Use the landing page and editor in English, Spanish, French or German.
  Switching language or theme keeps your image, settings and result.
- The processing engines, models, storage format and session handling are unchanged.

## 0.9.7 — 2026-12-14

- Use the shared KaiCorp app switcher in four languages. Changing language or
  theme keeps the current image on the canvas.

## 0.9.6 — 2026-12-09

A rebuild of the runtime image to pick up Debian security updates. No change to
PixelForge's own code, dependencies, storage format, API, sessions or runtime
configuration. `release/deploy.json` is `auto`.

- The weekly KaiCorp Trivy scan found two HIGH vulnerabilities with fixes in
  the 0.9.5 image (Debian 12): CVE-2026-53613 in util-linux (`bsdutils`,
  `libblkid1`, `libmount1`, `libsmartcols1`, `libuuid1`, `mount`, `util-linux`,
  `util-linux-extra`; fixed in `2.38.1-5+deb12u4`) and CVE-2026-136270 in glibc
  (`libc-bin`, `libc6`; fixed in `2.36-9+deb12u15`).
- The runtime stage already runs `apt-get upgrade`, and tags build without
  cache, so the new tag is enough.
- Released by hand: the automatic release has nothing to release, because
  nothing has been merged since 0.9.5.

## 0.9.5 — 2026-12-08

Dependency updates that Renovate merged after CI passed. No change to
PixelForge's own code, storage format, API, sessions or runtime
configuration. `release/deploy.json` is `auto`.

- Update dependency vite to v8.4.1 (#38)
- Update menores y parches de Actions (#39)
- Lock file maintenance (#40)

## 0.9.4 — 2026-12-06

The KaiCorp app switcher and the footer list TripPanel
(`trippanel.kaicorplabs.com`), after LinkUp, as the KaiCorp Labs home page
does. No other change to PixelForge's own code, storage format, API, sessions
or runtime configuration. `release/deploy.json` is `auto`.

- `src/components/kaicorp-app-switcher.tsx` and `kaicorp-footer.tsx` list
  TripPanel. Signed in, the switcher link carries `/?sso=1` like the other
  tools.
- Released by hand because the change reaches the image, which the automatic
  release counts as human.

## 0.9.3 — 2026-12-04

Dependency updates that Renovate merged after CI passed. No change to
PixelForge's own code, storage format, API, sessions or runtime
configuration. `release/deploy.json` is `auto`.

- Update menores y parches (#31)
- Update menores y parches de Actions (#32)
- Lock file maintenance (#33)

## 0.9.2 — 2026-12-03

Weekly automatic patch releases, and the Renovate and CI settings merged since
0.9.1. Nothing changes for users or data: the server, the interface and the
Python engines are the same code as in 0.9.1.

- `.github/workflows/release-auto.yml` and `scripts/release-auto.py`: every
  Monday at 14:17 UTC, if everything merged since the last tag is a Renovate
  update that Renovate merged itself after the required CI, and CI on `main` is
  green, the `kaicorp-release` GitHub App opens a "Preparar vX.Y.Z" pull request
  that bumps only the patch and adds its changelog entry, with auto-merge. When
  CI on `main` passes on that commit, the App pushes the tag and `docker.yml`
  publishes it like any release. Any other commit since the last tag, a Renovate
  pull request merged by hand included, means no automatic release. A manual run
  is a dry run by default. `DEPLOYMENT.md` describes it.
- Renovate (#24, #25, #27): npm pinned to the CI's npm, TypeScript below 7,
  runners kept on Ubuntu 24.04, one group per package manager, overrides bumped
  in `package.json`, and minor, patch and digest updates merged automatically
  once CI passes, three days after their release. Majors, most 0.x updates and
  new language versions wait for approval in the Dependency Dashboard or for a
  person. `actions/create-github-app-token`, which receives the App's private
  key, is never merged automatically.
- CI (#26): the amd64 "Real runtime" job runs on `ubuntu-24.04` instead of
  `ubuntu-latest`, so its required check keeps its name.

No storage-format, API, session or runtime-configuration change.
`release/deploy.json` is `auto`.

## 0.9.1 — 2026-12-02

Removes the Node server code that 0.9.0 stopped building. Nothing changes for
users or data: same binary behaviour, same interface bundle (byte for byte),
same `revocaciones.json` code.

- Removed `src/lib`, the TypeScript of the Next.js server (sessions, OIDC,
  back-channel logout, revocations, queue, multipart, image checks, request
  security, rate limit, drain), excluded from typecheck and lint since 0.9.0,
  and `scripts/test-turnos.mjs`, whose six queue scenarios are Go tests in
  `internal/queue`. The Go packages still name the TypeScript they port; it
  can be read at `v0.8.3`, the last release served by Node.
- `scripts/rollback-baseline.py` watches only
  `internal/revocations/revocations.go` for changes to the revocation store.
  With the removed Node writer still listed, every release after 0.9.0 would
  have differed from 0.9.0 and gone manual. A previous release without the Go
  file (any Node release) still differs by construction, so a return to Node
  is never automatic.
- `release/deploy.json` is back to `auto`: the revocation store code is the
  one 0.9.0 shipped.
- The README describes the Go server, the Vite interface and the Python
  engines, how to build and run them, and the Go tests and HTTP suites.
  `DEPLOYMENT.md` and `deploy/pixelforge.service` say that the unit runs the
  Go binary, why it keeps `NODE_ENV=production` (the Secure cookie), and that
  the models are fetched with `pixelforge models` first. `.env.example` no
  longer points at `.env.local`, which only Next read. `docs/GO-PORT.md` and
  the suite runners drop the Node files that no longer exist.
- No dependency changes: `next`, `eslint-config-next` and `busboy` already
  left in 0.9.0.

No storage-format, API, session or runtime-configuration change.
`release/deploy.json` is `auto`.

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
