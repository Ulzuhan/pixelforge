"""ARM64 return rehearsal probe, run INSIDE the container under test.

It uses only the Python standard library on purpose: every PixelForge image
ships Python for the processor, but the Go image will not ship Node. The same
probe therefore runs unchanged on 0.8.x (Node) and on the Go releases.

    python3 -I /fixture/runtime.py prior|candidate|return
"""

import base64
import hashlib
import hmac
import http.client
import http.server
import json
import math
import os
import re
import secrets
import subprocess
import sys
import threading
import time
import urllib.parse
import uuid
from pathlib import Path

HOST = "127.0.0.1"
PORT = int(os.environ.get("PORT") or "3458")
ISSUER = "http://127.0.0.1:19979/fixture-oidc"
CLIENT = "pixelforge-arm64-rehearsal"
SUBJECT_A = "fixture-revocation-prior"
SUBJECT_B = "fixture-revocation-candidate"
GOOD_SUBJECT = "fixture-positive-control"
# The neutral drain path the KaiCorp CD runs. Only the candidate is drained from
# here, and it must have it: no fallback to the Node CLI in this probe.
DRAIN = "/usr/local/bin/pixelforge-drain"
# 30×30 synthetic solid-color PNG, no user image.
IMAGE = base64.b64decode(
    "iVBORw0KGgoAAAANSUhEUgAAAB4AAAAeCAIAAAC0Ujn1AAAAJ0lEQVR42mNw6ThDI8QwavSo0aNGjxo9avSo0aNGjxo9avSo0eQjAA6Kmqyw6bECAAAAAElFTkSuQmCC"
)


def expect(condition, what):
    if not condition:
        raise AssertionError(what)


def b64u(data: bytes) -> str:
    return base64.urlsafe_b64encode(data).rstrip(b"=").decode("ascii")


def b64u_json(value) -> str:
    return b64u(json.dumps(value, separators=(",", ":")).encode())


stage = sys.argv[1] if len(sys.argv) == 2 else ""
expect(stage in ("prior", "candidate", "return"), "usage: runtime.py prior|candidate|return")
secret = os.environ.get("PIXELFORGE_SESSION_SECRET", "")
expect(re.fullmatch(r"[0-9a-f]{64}", secret), "session secret is not 64 hex")
iat = int(os.environ["PIXELFORGE_FIXTURE_IAT"])
now_ms = time.time() * 1000
expect(now_ms - 10 * 60 * 1000 < iat < now_ms, "fixture iat out of range")


def call(method, path, body=None, headers=None, timeout=10):
    conn = http.client.HTTPConnection(HOST, PORT, timeout=timeout)
    try:
        conn.request(method, path, body=body, headers=headers or {})
        response = conn.getresponse()
        data = response.read()
        return response.status, response.getheader("Content-Type") or "", data
    finally:
        conn.close()


def cookie(sub):
    body = b64u_json({"sub": sub, "email": "test@example.invalid", "iat": iat, "exp": iat + 3600000})
    mac = hmac.new(secret.encode(), body.encode(), hashlib.sha256).digest()
    return "pixelforge_session=" + body + "." + b64u(mac)


def file_part(boundary):
    return (
        f"--{boundary}\r\nContent-Disposition: form-data; name=\"file\"; filename=\"fixture.png\"\r\n"
        "Content-Type: image/png\r\n\r\n"
    ).encode()


def render(sub, route="vectorize"):
    boundary = "pixelforge-rehearsal-" + secrets.token_hex(8)
    body = file_part(boundary) + IMAGE + f"\r\n--{boundary}--\r\n".encode()
    status, kind, data = call("POST", "/api/" + route, body, {
        "Cookie": cookie(sub), "Content-Type": "multipart/form-data; boundary=" + boundary,
    }, timeout=90)
    return status, len(data), kind


def proven_positive(sub):
    status, size, kind = render(sub)
    expect(status == 200, f"positive control got {status}")
    expect("image/svg+xml" in kind, f"positive control type {kind!r}")
    expect(size > 40, "positive control body too small")


# ── Synthetic RS256 logout token ─────────────────────────────────────────────
# No crypto library ships in the image, and the server is what verifies the
# signature: a wrong one fails the stage, it cannot pass silently. The key is
# random per call and never leaves the container.
SMALL_PRIMES = [p for p in range(3, 2000, 2) if all(p % d for d in range(3, math.isqrt(p) + 1, 2))]
# DER DigestInfo prefix for SHA-256 (RFC 8017, section 9.2, note 1).
SHA256_INFO = bytes.fromhex("3031300d060960864801650304020105000420")


def probable_prime(n):
    for p in SMALL_PRIMES:
        if n % p == 0:
            return n == p
    d, s = n - 1, 0
    while not d & 1:
        d, s = d >> 1, s + 1
    for _ in range(40):
        x = pow(secrets.randbelow(n - 3) + 2, d, n)
        if x in (1, n - 1):
            continue
        for _ in range(s - 1):
            x = x * x % n
            if x == n - 1:
                break
        else:
            return False
    return True


def prime(bits):
    while True:
        # Top two bits set: the product of two such primes has exactly 2*bits bits.
        candidate = secrets.randbits(bits) | (3 << (bits - 2)) | 1
        if probable_prime(candidate):
            return candidate


def rsa_key(bits=2048):
    e = 65537
    while True:
        p, q = prime(bits // 2), prime(bits // 2)
        lam = math.lcm(p - 1, q - 1)
        if p != q and math.gcd(e, lam) == 1:
            return p * q, e, pow(e, -1, lam)


def rs256(n, e, d, data):
    k = (n.bit_length() + 7) // 8
    t = SHA256_INFO + hashlib.sha256(data).digest()
    em = int.from_bytes(b"\x00\x01" + b"\xff" * (k - len(t) - 3) + b"\x00" + t, "big")
    signature = pow(em, d, n)
    expect(pow(signature, e, n) == em, "fixture RSA self-check failed")
    return signature.to_bytes(k, "big")


def b64u_int(value):
    return b64u(value.to_bytes((value.bit_length() + 7) // 8, "big"))


def revoke(sub):
    kid = str(uuid.uuid4())
    n, e, d = rsa_key()
    key = {"kty": "RSA", "n": b64u_int(n), "e": b64u_int(e), "kid": kid, "alg": "RS256", "use": "sig"}
    documents = {
        "/fixture-oidc/.well-known/openid-configuration": {
            "issuer": ISSUER, "authorization_endpoint": ISSUER + "/authorize",
            "token_endpoint": ISSUER + "/token", "userinfo_endpoint": ISSUER + "/userinfo",
            "jwks_uri": ISSUER + "/jwks",
        },
        "/fixture-oidc/jwks": {"keys": [key]},
    }

    class Provider(http.server.BaseHTTPRequestHandler):
        def do_GET(self):
            document = documents.get(self.path)
            body = b"" if document is None else json.dumps(document).encode()
            self.send_response(404 if document is None else 200)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)

        def log_message(self, *args):
            pass

    server = http.server.ThreadingHTTPServer(("127.0.0.1", 19979), Provider)
    threading.Thread(target=server.serve_forever, daemon=True).start()
    try:
        now = int(time.time())
        unsigned = b64u_json({"kid": kid, "alg": "RS256", "typ": "logout+jwt"}) + "." + b64u_json({
            "sub": sub, "iss": ISSUER, "aud": CLIENT, "iat": now, "exp": now + 300, "jti": str(uuid.uuid4()),
            "events": {"http://schemas.openid.net/event/backchannel-logout": {}},
        })
        token = unsigned + "." + b64u(rs256(n, e, d, unsigned.encode()))
        status, _, data = call("POST", "/api/auth/backchannel-logout",
                               urllib.parse.urlencode({"logout_token": token}),
                               {"Content-Type": "application/x-www-form-urlencoded"})
        expect(status == 200, f"signed logout rejected ({status})")
        expect(json.loads(data) == {"ok": True}, "signed logout answer")
    finally:
        server.shutdown()
        server.server_close()


# ── Drain across a held upload ───────────────────────────────────────────────
def drain(action, lease, ok=True):
    cmd = subprocess.run([DRAIN, action, lease], capture_output=True, text=True, timeout=4)
    if not ok:
        # Same contract as the Node CLI: refused means exit 2 and nothing on stdout.
        expect(cmd.returncode == 2 and cmd.stdout == "", f"drain {action} should be refused with 2")
        return None
    expect(cmd.returncode == 0, f"private drain CLI failed: {action} -> {cmd.returncode}")
    return json.loads(cmd.stdout)


def prove_drain():
    lease = secrets.token_hex(16)
    boundary = "pixel-forge-arm64-loopback-fixture"
    conn = http.client.HTTPConnection(HOST, PORT, timeout=90)

    def chunk(data):
        conn.send(b"%x\r\n" % len(data) + data + b"\r\n")

    try:
        # Chunked and left open, like the Node client did: the server admits the
        # job and reaches the multipart before maintenance begins.
        conn.putrequest("POST", "/api/removebg")
        conn.putheader("Cookie", cookie(GOOD_SUBJECT))
        conn.putheader("Content-Type", "multipart/form-data; boundary=" + boundary)
        conn.putheader("Transfer-Encoding", "chunked")
        conn.endheaders()
        chunk(f"--{boundary}\r\nContent-Disposition: form-data; name=\"model\"\r\n\r\nu2netp\r\n".encode())
        chunk(file_part(boundary))
        # If timing is off fail closed, never claim a drain proof.
        time.sleep(0.75)
        entered = drain("begin", lease)
        expect(entered["admitidas"] == 1, f"held upload not admitted: {entered}")
        expect(entered["listo"] is False and entered["cerrado"] is True, f"begin state: {entered}")
        drain("begin", secrets.token_hex(16), ok=False)
        expect(render(GOOD_SUBJECT)[0] == 503, "new job admitted during drain")
        chunk(IMAGE + f"\r\n--{boundary}--\r\n".encode())
        conn.send(b"0\r\n\r\n")
        response = conn.getresponse()
        body = response.read()  # raises IncompleteRead if the body is cut short
        expect(response.status == 200, f"held upload got {response.status}")
        expect(len(body) > 40, "held upload body too small")
        result = drain("status", lease)
        expect(result["instancia"] == entered["instancia"], "instance changed during drain")
        expect(result["cerrado"] is True and result["listo"] is True, f"status: {result}")
        expect([result["admitidas"], result["activos"], result["esperando"]] == [0, 0, 0], f"status: {result}")
        # Reopen with the same lease so the stop below drains with its own, as the CD does.
        reopened = drain("resume", lease)
        expect(reopened["instancia"] == entered["instancia"] and reopened["cerrado"] is False, f"resume: {reopened}")
        print("PIXELFORGE_PAIR_DRAIN_AND_FULL_BODY_OK", flush=True)
    finally:
        conn.close()


expect(call("GET", "/api/health", timeout=3)[0] == 200, "health")
if stage == "prior":
    proven_positive(SUBJECT_A)
    revoke(SUBJECT_A)
    expect(render(SUBJECT_A)[0] == 401, "revoked prior session still accepted")
elif stage == "candidate":
    expect(render(SUBJECT_A)[0] == 401, "prior revocation lost on the candidate")
    proven_positive(SUBJECT_B)
    revoke(SUBJECT_B)
    expect(render(SUBJECT_B)[0] == 401, "revoked candidate session still accepted")
    prove_drain()
else:
    expect(render(SUBJECT_A)[0] == 401, "prior revocation lost on return")
    expect(render(SUBJECT_B)[0] == 401, "candidate revocation lost on return")
    proven_positive(GOOD_SUBJECT)

saved = json.loads(Path(os.environ.get("PIXELFORGE_STATE_DIR") or "/state", "revocaciones.json").read_text())
for subject in (SUBJECT_A,) if stage == "prior" else (SUBJECT_A, SUBJECT_B):
    expect(isinstance(saved.get(subject), (int, float)) and saved[subject] >= iat, f"{subject} not persisted")
print(f"PIXELFORGE_PAIR_{stage.upper()}_OK", flush=True)
