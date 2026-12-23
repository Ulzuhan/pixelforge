"""Comprueba los pines directos y regenera el lock con el resolvedor de pip."""

import argparse
import json
import re
import subprocess
import sys
import tempfile
from pathlib import Path

PYTHON = Path(__file__).resolve().parents[1] / "python"
SOURCE = PYTHON / "requirements.txt"
LOCK = PYTHON / "requirements.lock"


def canonical(name):
    return re.sub(r"[-_.]+", "-", name).lower()


def pins(text):
    result = {}
    for line in text.splitlines():
        spec = line.split("#")[0].strip()
        if not spec:
            continue
        match = re.fullmatch(r"([\w.-]+)(?:\[[\w.,-]+\])?==([\w.+!-]+)", spec)
        if not match:
            raise ValueError(f"Se requiere una versión exacta para {spec}")
        name = canonical(match[1])
        if name in result:
            raise ValueError(f"Pin duplicado para {name}")
        result[name] = match[2]
    return result


def check(source, lock):
    direct, resolved = pins(source), pins(lock)
    if not direct:
        raise ValueError("No hay dependencias directas")
    drift = sorted(name for name in direct if direct[name] != resolved.get(name))
    if drift:
        raise ValueError("Regenera requirements.lock. Difieren " + ", ".join(drift))
    if "rembg" in direct and not re.search(r"^[ \t]*rembg\[cpu\]==", source, re.I | re.M):
        raise ValueError("Declara rembg[cpu] en requirements.txt para usar el motor de CPU")
    if "rembg" in direct and "onnxruntime" not in resolved:
        raise ValueError("El motor de CPU necesita onnxruntime en requirements.lock")


def resolve(source, lock):
    direct = pins(source)
    # Mantén las transitivas ya revisadas que siga necesitando el resolvedor.
    constraints = [f"{key}=={value}" for key, value in pins(lock).items() if key not in direct]
    with tempfile.TemporaryDirectory() as tmp:
        inputs = Path(tmp, "requirements.txt")
        inputs.write_text(source, encoding="utf-8")
        previous = Path(tmp, "constraints.txt")
        previous.write_text("\n".join(constraints) + "\n", encoding="utf-8")
        report = Path(tmp, "report.json")
        subprocess.run(
            [sys.executable, "-m", "pip", "install", "--ignore-installed", "--dry-run",
             "--only-binary=:all:", "--report", str(report), "-c", str(previous), "-r", str(inputs)],
            check=True,
        )
        packages = [item["metadata"] for item in json.loads(report.read_bytes())["install"]]
    new = "".join(f"{p['name']}=={p['version']}\n" for p in sorted(packages, key=lambda p: canonical(p["name"])))
    check(source, new)
    return new


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--write", action="store_true", help="actualiza el lock con Python 3.13 y pip")
    args = parser.parse_args()
    source, lock = SOURCE.read_text(encoding="utf-8"), LOCK.read_text(encoding="utf-8")
    if args.write:
        if sys.version_info[:2] != (3, 13):
            parser.error("Usa Python 3.13 como en CI")
        lock = resolve(source, lock)
        LOCK.write_text(lock, encoding="utf-8")
    check(source, lock)
    print("Coinciden las dependencias directas y el lock.")


if __name__ == "__main__":
    try:
        main()
    except ValueError as error:
        sys.exit(str(error))
