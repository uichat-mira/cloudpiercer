#!/usr/bin/env python3
"""Reproduce the REL-018 embedded-rg spike, without npm or production changes."""
import argparse
import base64
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import tarfile
import tempfile

here = Path(__file__).resolve().parent
parser = argparse.ArgumentParser()
parser.add_argument("--target", help="GOOS/GOARCH; default native")
parser.add_argument("--archive", type=Path, help="already downloaded pinned npm tarball")
args = parser.parse_args()
host = subprocess.check_output(["go", "env", "GOHOSTOS"], text=True).strip() + "/" + subprocess.check_output(["go", "env", "GOHOSTARCH"], text=True).strip()
target = args.target or host
manifest = json.loads((here / "assets.json").read_text())
asset = manifest["targets"][target]
with tempfile.TemporaryDirectory(prefix="cp-rg-embed-") as directory:
    work = Path(directory)
    archive = args.archive
    if archive is None:
        archive = work / "rg.tgz"
        subprocess.run(["curl", "--fail", "--location", "--silent", "--show-error", "--max-time", "90", asset["resolved"], "-o", str(archive)], check=True)
    digest = "sha512-" + base64.b64encode(hashlib.sha512(archive.read_bytes()).digest()).decode()
    if digest != asset["integrity"]:
        raise RuntimeError("upstream tarball integrity mismatch")
    suffix = ".exe" if target.startswith("windows/") else ""
    with tarfile.open(archive, "r:gz") as tar:
        binary = tar.extractfile("package/bin/rg" + suffix)
        if binary is None:
            raise RuntimeError("missing rg binary")
        payload = binary.read()
    (work / "rg.bin").write_bytes(payload)
    shutil.copyfile(here / "main.go", work / "main.go")
    output = work / ("cp-rg-probe" + suffix)
    os_name, arch = target.split("/")
    env = dict(os.environ, GOOS=os_name, GOARCH=arch, CGO_ENABLED="0")
    subprocess.run(["go", "build", "-trimpath", "-ldflags=-s -w", "-o", str(output), str(work / "main.go")], cwd=work, env=env, check=True)
    print(f"target={target} archive_integrity=verified rg_sha256={hashlib.sha256(payload).hexdigest()} executable_bytes={output.stat().st_size}", flush=True)
    if target == host:
        subprocess.run([str(output)], check=True)
    else:
        print("cross-build only; not executed", flush=True)
