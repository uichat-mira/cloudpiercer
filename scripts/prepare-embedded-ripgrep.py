#!/usr/bin/env python3
"""Verify or regenerate the exact DC ripgrep assets; never resolve latest."""
import argparse
import base64
import gzip
import hashlib
import io
import json
from pathlib import Path
import subprocess
import tarfile
import tempfile

assets = Path(__file__).resolve().parents[1] / "internal/ripgrep/assets"
manifest = json.loads((assets / "manifest.json").read_text())
parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument("--refresh", action="store_true", help="download pinned archives and regenerate payloads")
args = parser.parse_args()
for target, item in manifest["targets"].items():
    dest = assets / (target.replace("/", "-") + ".gz")
    if args.refresh:
        with tempfile.TemporaryDirectory() as tmp:
            archive = Path(tmp) / "rg.tgz"
            subprocess.run(["curl", "--fail", "--location", "--silent", "--show-error",
                            "--max-time", "120", item["resolved"], "-o", str(archive)], check=True)
            blob = archive.read_bytes()
            integrity = "sha512-" + base64.b64encode(hashlib.sha512(blob).digest()).decode()
            if integrity != item["integrity"]:
                raise RuntimeError(f"{target}: npm archive integrity mismatch")
            with tarfile.open(fileobj=io.BytesIO(blob), mode="r:gz") as tar:
                raw = tar.extractfile("package/bin/rg" + (".exe" if target.startswith("windows/") else "")).read()
            if len(raw) != item["bytes"] or hashlib.sha256(raw).hexdigest() != item["sha256"]:
                raise RuntimeError(f"{target}: binary integrity mismatch")
            with dest.open("wb") as out:
                with gzip.GzipFile(filename="", fileobj=out, mode="wb", compresslevel=9, mtime=0) as compressed:
                    compressed.write(raw)
    raw = gzip.decompress(dest.read_bytes())
    if len(raw) != item["bytes"] or hashlib.sha256(raw).hexdigest() != item["sha256"]:
        raise RuntimeError(f"{target}: embedded binary integrity mismatch")
    print(f"{target}: {len(raw)} bytes, embedded {dest.stat().st_size} bytes, verified")
