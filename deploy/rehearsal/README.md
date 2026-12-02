# PixelForge ARM64 return rehearsal

Every candidate is tested against the release the KaiCorp CD host will be
running when it reaches it: the previous published release.

1. `scripts/rollback-baseline.py verify` resolves the highest `v0.x.y` tag not
   newer than `package.json` that is not the commit under test and whose own
   `docker.yml` run succeeded (a tag that never published, like `v0.8.2`, is
   skipped: the CD never ran it), and verifies that run and its signed
   attestation (source, run, attempt, digest, GitHub-hosted runner). A reviewed `release/rollback.json`
   overrides the resolution when an exact pair must be pinned by hand.
2. Both architectures are built with
   `io.kaicorp.pixelforge.rollback-image` set to that exact previous image.
   The CD engine deploys unattended only when this label is the image it runs.
3. `rehearsal.sh` runs previous -> candidate -> previous on a disposable
   hosted ARM64 runner, over the same new state directory, one writer at a
   time and with no network:
   - a signed back-channel logout on each version persists in
     `revocaciones.json` and both sessions stay denied after the return,
     while a different valid session still processes an image;
   - on the candidate, a held multipart upload crosses the drain `begin`,
     another request gets 503, the held one receives its complete body, and
     `status` reports the same instance, closed and empty; a foreign lease is
     refused with exit 2 and `resume` reopens;
   - before every stop, the version is drained the way the KaiCorp CD does it:
     `docker exec` of `/usr/local/bin/pixelforge-drain begin|status` with a
     fresh lease, polling the same instance until `listo`.
   The four public model weights are fetched and checked by SHA-256 first and
   mounted read-only.

   Nothing runs `node` inside a container: the Go image will not have it. The
   probes (`runtime.py`, readiness) use the standard library of the Python
   every image ships for the processor. The one exception is explicit in
   `rehearsal.sh`: a **previous** image without the neutral drain path
   (releases up to 0.8.1) is drained with its own `node
   scripts/drain-control.mjs`, the argv the CD used for it. The candidate never
   falls back.
4. `release/deploy.json` declares the CD lane: `{"deploy": "auto"}` or
   `{"deploy": "manual", "reason": "..."}`. CI refuses `auto` when
   `src/lib/revocaciones.ts` (the only persistent format) changed since the
   previous release.

In `docker.yml` the rehearsal runs on the exact ARM64 bytes just pushed by
digest; the multi-arch index and its tags are only created after it passes.
In pull requests it runs on the locally built CI image. Returning never
restores an earlier revocation file.
