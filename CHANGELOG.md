# Changelog

Starts at 0.8.2. Earlier releases are described by their tags and pull requests.

## 0.8.2 — 2026-12-02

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
- Publish from tags again: `docker.yml` passed `--no-cache` and
  `--no-cache-filter` together on tag builds, which buildx refuses, so the
  first `v0.8.2` push published nothing. The runtime filter now applies only
  outside tags, which already build everything without cache.

No storage-format, API, session or runtime-configuration change.
`release/deploy.json` stays `auto`.
