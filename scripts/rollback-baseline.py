#!/usr/bin/env python3
"""Rollback pair: the previous published release, verified against its exact successful signed run.

By default the previous release is resolved from GitHub: the highest `v0.x.y` tag not newer than
package.json that is not this commit and whose own publication run succeeded. That is the release
the KaiCorp CD host is running when it reaches this candidate, because it promotes releases one at
a time and in order, and only after verifying that run. A tag that never published (v0.8.2: buildx
refused the build) cannot be running anywhere, so it is skipped. A reviewed
`release/rollback.json` still overrides the resolution when an exact pair must be pinned by hand.
Either way the run, tag, source and signed digest are verified before anything is built.

`policy` decides the CD lane from `release/deploy.json`: a change to the revocation store format
since the previous release can never be automatic.
"""
import argparse
import json
from pathlib import Path
import re
import subprocess
import sys
from urllib.request import Request, urlopen

REPO = "Ulzuhan/pixelforge"
IMAGE = "ghcr.io/ulzuhan/pixelforge"
ROOT = Path(__file__).resolve().parents[1]
CONFIG = ROOT / "release/rollback.json"
POLICY = ROOT / "release/deploy.json"
MAJOR = "0"
WORKFLOW = ".github/workflows/docker.yml"
# The only persistent state: revoked sessions in /state/revocaciones.json, written since 0.9.0 by
# the Go server (internal/revocations/revocations.go) in the format the Node one wrote. Any change to
# that file since the previous release, comments included, makes the release manual. A previous
# release without it (Node, up to 0.8.3) differs by construction, so a return to Node is never
# automatic either. The Node writer (src/lib/revocaciones.ts) left the tree in 0.9.1: listing it
# would make every release after 0.9.0 differ from 0.9.0 and turn them all manual.
PERSISTENCE = ("internal/revocations/revocations.go",)


class Refused(RuntimeError):
    pass


def baseline(path=CONFIG):
    if path == CONFIG and not path.exists():
        return resolve()
    data = json.loads(path.read_text())
    if (set(data) != {"version", "digest", "source", "run", "attempt"}
            or not re.fullmatch(MAJOR + r"\.\d+\.\d+", data.get("version", ""))
            or not re.fullmatch(r"sha256:[a-f0-9]{64}", data.get("digest", ""))
            or not re.fullmatch(r"[a-f0-9]{40}", data.get("source", ""))
            or type(data.get("run")) is not int or data["run"] < 1
            or type(data.get("attempt")) is not int or data["attempt"] < 1):
        raise Refused("exact reviewed " + MAJOR + ".x rollback release required")
    return data


def version(text):
    match = re.fullmatch(r"v?(\d+)\.(\d+)\.(\d+)", text or "")
    if not match:
        raise Refused("not a release version: " + str(text))
    return tuple(int(part) for part in match.groups())


def current_version():
    value = json.loads((ROOT / "package.json").read_text()).get("version", "")
    if not re.fullmatch(MAJOR + r"\.\d+\.\d+", value):
        raise Refused("package.json must hold a " + MAJOR + ".x.y version")
    return value


def head():
    result = subprocess.run(["git", "-C", str(ROOT), "rev-parse", "HEAD"], capture_output=True, text=True, timeout=30)
    if result.returncode or not re.fullmatch(r"[a-f0-9]{40}", result.stdout.strip()):
        raise Refused("cannot read the commit under test")
    return result.stdout.strip()


def registry_digest(tag):
    """Index digest that GHCR serves for X.Y.Z. The signed-subject check in verify() re-proves it."""
    name = IMAGE.split("/", 1)[1]
    with urlopen(f"https://ghcr.io/token?service=ghcr.io&scope=repository:{name}:pull", timeout=30) as response:
        token = json.loads(response.read(65536))["token"]
    request = Request(f"https://ghcr.io/v2/{name}/manifests/{tag[1:]}", method="HEAD", headers={
        "Authorization": "Bearer " + token,
        "Accept": "application/vnd.oci.image.index.v1+json, application/vnd.docker.distribution.manifest.list.v2+json"})
    with urlopen(request, timeout=30) as response:
        digest = response.headers.get("Docker-Content-Digest", "")
    if not re.fullmatch(r"sha256:[a-f0-9]{64}", digest):
        raise Refused("registry did not return an index digest for " + tag)
    return digest


# The registry and build attestations retain the original source revisions.
# Pin both the current Git object and the original successful run. Only the
# Git comparison uses the new revision. Verification always uses the original.
_HISTORICAL = {
    ("v0.1.0", "f9cc903c9af48bfb7c2febcee5eea5245853fa17"): (
        33124786844, "db7b7225a79d01e1a66c34a7b38c0bf3c59de15349a3e5da4b9ff85edaefea2e",
    ),
    ("v0.2.0", "163dde6736f9875a706a6962305aa5a47a453132"): (
        33127723490, "d4ac29e3b3a263f337fa9730654e26f03f977119845756feaa0a7c4f08591d90",
    ),
    ("v0.2.1", "a1750b63d5c545faf521c39dcf119fdabffc00ff"): (
        33128286136, "615c508d535f7ac6e7202980d99c9a2640090b40d69a3356335b3ffa260ecee0",
    ),
    ("v0.2.5", "3dcd22f5bf254b79a89a69fe9575d48a6bf2b904"): (
        33130092535, "64b46f9457eed2fba5732fff461abc64ac93946884565e5b7826066b100aa8a4",
    ),
    ("v0.3.0", "5be00d1db55a3ae19eac55ddcae39b3c47623527"): (
        33137737812, "d9ccb91f0a03e0e3beb1cde1dcd3ce82a4fbf5eb92d38e0ff7225152f12b3dd9",
    ),
    ("v0.4.0", "a7545a3cb656fef038482991b604c6c961333447"): (
        33219095601, "0be1ada5a3eb71af276194915dc39abb432a2ef365a1e7b5a82d44c8454a0eba",
    ),
    ("v0.5.0", "11600a4d12ab5840f92997af3269bfac503c2c16"): (
        33220258024, "6128216dd86cd241a43e18a92c6ff53f907fa071c152bdd350dc743345b32e21",
    ),
    ("v0.6.0", "81cb2cfa3769460c69328d7c167571cc7d74ca44"): (
        33275850443, "9386e5ee360d5a5d7c2a6e28e81e1c540c27a2a1bcdb6a2f17604ecf7b304d66",
    ),
    ("v0.6.1", "453f95acf700bf110ddd03a9cf9d704b3373b9b0"): (
        33276376066, "e3bafe53ce96cc74e1a7d0284bcc13790b8a8d36d75897854f30ee0d119338af",
    ),
    ("v0.7.0", "23a42218324334747b42e49c28e98e089fd10827"): (
        33279476000, "d88a0ee11e3ed1d0c1b84facc3405d1209467cd4496202026f9ba48437f08571",
    ),
    ("v0.7.1", "af67540ff41771fc0f27c8edc0aafc34dd03f2bf"): (
        33335786734, "db7152842ed277d3e2768e3064c3aa7704c7bdfb70f1ebecafb20ad08b3fbad2",
    ),
    ("v0.7.3", "3e7c1062770ab4576492b57c35487aa90d73f0a8"): (
        33590667817, "f882f842a0fb7c24d4005509a5b3f023d7336f64732644e34de3c33ebed7d56d",
    ),
    ("v0.7.4", "69704a2f9ac3308d9f91e6c65f11a5ec0da62453"): (
        34635612926, "183c05930badbaec65d1fadef276f4761c6990fd98caf62fd463493542ebc437",
    ),
    ("v0.7.5", "0a8d8e98c0bd75bc4d0391095d9abe22bb00acd3"): (
        34667495725, "0f969d66ac086b1598d253c9d310a7b73c9085d821f4c58cbc263ee6aa009801",
    ),
    ("v0.8.0", "672d0a71017d7f75fa1be16d1d0c1ab66a9efec0"): (
        34885269547, "76391d6fbbed77270dd182894b3b3bc2659bfd6fe8ffd4c7c1f8613bbdf7f196",
    ),
    ("v0.8.1", "2805018061d1862279b506b095db4e4b8e02ecaf"): (
        46023591233, "888c0d54f0c956d07bd5ee4b77fd6c62ecdb30dc557602a67b36aa3d4908130c",
    ),
    ("v0.8.3", "db2338c11273b52f7bde72dd9f41e7dea65206d1"): (
        46795167595, "850f6f5cb91cfc6ef04a051b17063cbee37b346f84238cc11695ee9a9b9a74a7",
    ),
    ("v0.9.0", "343b80f235189ae855f7b222003c9fa1abd59c1a"): (
        46813685087, "ebf8286b02c1b1f1feed6588584183413d57de4d0863f868e2655a0170f7b171",
    ),
    ("v0.9.1", "3f822596c8c93e5e898ad1413501957e2f03c274"): (
        46822391736, "528858e9f6e611d9b7fce65137710a97a76a5b28e9c7f07fa50f3330648ea18f",
    ),
    ("v0.9.2", "2826133ce042acb4fff29a18845647ea00734a58"): (
        47107156006, "367ae5a09669cd836430bb1bd07c37cb11e514346ed0013cf6e3c85ad872a440",
    ),
    ("v0.9.3", "c6c64020b52338d9c85c40a8c1c9990b937e5404"): (
        47289430707, "c591e502f90156133b0fad128a558abf8fabcd1251245b7f47f306dbfb97bc5b",
    ),
    ("v0.9.4", "b882ee6c2fc4707ff140199861ae26e62e30445b"): (
        47582301555, "34b9329c52298c788666c5719a52b8c3bcc9fe248565de4f80d0ebed3795e5f1",
    ),
    ("v0.9.5", "238379a056e78db33d073f2a08a433398482aed9"): (
        47980655885, "0a721604f249e4ec23de6c7539d476c2189886a8724b3a3bb1a35ef408fabfb2",
    ),
    ("v0.9.6", "9b0135375adc21756520ad36cf9c1be490576713"): (
        48370607786, "da235073bd56c3abaa049f86ab1ace4ca043106f4b4fc6dfc5daf8d41cff3f0d",
    ),
}


def _published_source(tag, current, runs):
    import hashlib

    pinned = _HISTORICAL.get((tag, current))
    if pinned is None:
        return current
    run_id, expected = pinned
    for run in runs:
        original = run.get("head_sha", "")
        if (run.get("id") == run_id and run.get("path") == WORKFLOW
                and run.get("event") == "push" and run.get("head_branch") == tag
                and run.get("status") == "completed" and run.get("conclusion") == "success"
                and (run.get("head_repository") or {}).get("full_name") == REPO
                and isinstance(original, str) and re.fullmatch(r"[0-9a-f]{40}", original)
                and hashlib.sha256(original.encode()).hexdigest() == expected):
            return original
    raise Refused("the original release record does not match the pinned source for " + tag)


def _comparison_commit(source):
    import hashlib

    fingerprint = hashlib.sha256(source.encode()).hexdigest()
    for (_, current), (_, expected) in _HISTORICAL.items():
        if fingerprint == expected:
            return current
    return source


def resolve():
    """Highest v0.x.y tag <= package.json that is not this commit and has a successful publication run.

    Tags are tried from the highest down. One without a successful docker.yml run for its exact
    commit published nothing, so the CD never ran it: it is skipped, never trusted. If none
    published, nothing is built. A release still publishing is skipped too; the CD then sees a
    rollback label different from what it runs and leaves the cut manual, which fails safe."""
    wanted, here = version(current_version()), head()
    tags = command("gh", "api", f"repos/{REPO}/tags?per_page=100")
    if not isinstance(tags, list) or len(tags) >= 100:
        raise Refused("unexpected tag listing")
    eligible = [(version(t["name"]), t["name"], t["commit"]["sha"]) for t in tags
                if re.fullmatch(r"v" + MAJOR + r"\.\d+\.\d+", t.get("name", ""))
                and version(t["name"]) <= wanted and t.get("commit", {}).get("sha") != here]
    if not eligible:
        raise Refused("no previous " + MAJOR + ".x release to return to")
    for _, tag, source in sorted(eligible, reverse=True):
        runs = command("gh", "api", f"repos/{REPO}/actions/workflows/docker.yml/runs"
                       f"?event=push&branch={tag}&status=success&per_page=20").get("workflow_runs", [])
        source = _published_source(tag, source, runs)
        runs = [r for r in runs if r.get("head_sha") == source and r.get("path") == WORKFLOW]
        if runs:
            run = max(runs, key=lambda r: r["id"])
            return {"version": tag[1:], "digest": registry_digest(tag), "source": source, "run": run["id"],
                    "attempt": run["run_attempt"]}
    raise Refused("no previous " + MAJOR + ".x release was published")


def changed_persistence(source):
    """Persistence files that differ between the previous release and the commit under test."""
    if not re.fullmatch(r"[a-f0-9]{40}", source or ""):
        raise Refused("exact previous release source required")
    git = ["git", "-C", str(ROOT)]
    if subprocess.run(git + ["cat-file", "-e", source + "^{commit}"], capture_output=True, timeout=30).returncode:
        if subprocess.run(git + ["fetch", "--quiet", "--no-tags", "--depth=1", "origin", source],
                          capture_output=True, timeout=180).returncode:
            raise Refused("cannot fetch the previous release source")
    result = subprocess.run(git + ["diff", "--name-only", source, "HEAD", "--", *PERSISTENCE],
                            capture_output=True, text=True, timeout=60)
    if result.returncode:
        raise Refused("cannot compare persistence files with the previous release")
    return [line for line in result.stdout.splitlines() if line]


def policy(baseline_source, path=POLICY):
    """release/deploy.json decides the CD lane; a changed revocation store can never be automatic."""
    data = json.loads(path.read_text())
    if not isinstance(data, dict) or data.get("deploy") not in ("auto", "manual") or set(data) - {"deploy", "reason"}:
        raise Refused("release/deploy.json must be {\"deploy\": \"auto\"} or manual with a reason")
    if data["deploy"] == "manual" and not (isinstance(data.get("reason"), str) and 0 < len(data["reason"]) <= 300):
        raise Refused("a manual release must explain why in release/deploy.json")
    changed = changed_persistence(_comparison_commit(baseline_source))
    if changed and data["deploy"] != "manual":
        raise Refused("persistence changed since the previous release (" + ", ".join(changed)
                      + "): review the return and set deploy: manual")
    return data["deploy"]


def command(*args):
    result = subprocess.run(args, capture_output=True, text=True, timeout=180)
    if result.returncode:
        raise Refused(f"{args[0]} {args[1]} failed")
    return json.loads(result.stdout)


def verify(data):
    record = command("gh", "api", f"repos/{REPO}/actions/runs/{data['run']}")
    if (record.get("id") != data["run"] or record.get("run_attempt") != data["attempt"]
            or record.get("status") != "completed" or record.get("conclusion") != "success"
            or record.get("event") != "push" or record.get("path") != WORKFLOW
            or record.get("head_branch") != "v" + data["version"] or record.get("head_sha") != data["source"]
            or record.get("repository", {}).get("full_name") != REPO
            or record.get("head_repository", {}).get("full_name") != REPO):
        raise Refused("rollback run/source/tag/attempt is not the reviewed successful release")
    verified = command("gh", "attestation", "verify", "oci://" + IMAGE + "@" + data["digest"],
                       "--repo", REPO, "--signer-workflow", REPO + "/" + WORKFLOW,
                       "--source-digest", data["source"], "--source-ref", "refs/tags/v" + data["version"],
                       "--deny-self-hosted-runners", "--format", "json")
    uri = f"https://github.com/{REPO}/actions/runs/{data['run']}/attempts/{data['attempt']}"
    for entry in verified:
        result = entry.get("verificationResult", {})
        certificate = result.get("signature", {}).get("certificate", {})
        if certificate.get("runInvocationURI") == uri and certificate.get("sourceRepositoryDigest") == data["source"] and any(
                s.get("name") == IMAGE and s.get("digest", {}).get("sha256") == data["digest"].split(":")[1]
                for s in result.get("statement", {}).get("subject", [])):
            return
    raise Refused("rollback signed by another run/attempt")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("action", choices=("image", "verify", "policy"))
    parser.add_argument("--baseline-source")
    parser.add_argument("--json", action="store_true", help="print image, version and source of the same resolution")
    args = parser.parse_args()
    if args.action == "policy":
        print(policy(args.baseline_source))
        return
    data = baseline()
    if args.action == "verify":
        verify(data)
    ref = IMAGE + "@" + data["digest"]
    print(json.dumps({"image": ref, "version": data["version"], "source": data["source"]}) if args.json else ref)


if __name__ == "__main__":
    try:
        main()
    except (Refused, OSError, ValueError, TypeError, KeyError, subprocess.TimeoutExpired) as error:
        print(str(error) if isinstance(error, Refused) else type(error).__name__, file=sys.stderr)
        sys.exit(1)
