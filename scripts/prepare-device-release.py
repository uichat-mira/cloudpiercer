"""Prepare exact, verified CI Device assets. Never create a tag or release."""
import hashlib
import json
from pathlib import Path
import re
import runpy
import shutil
import subprocess
import sys
import tempfile
import zipfile

ROOT = Path(__file__).resolve().parents[1]
TARGETS = runpy.run_path(str(ROOT / "scripts/package-device.py"))["TARGETS"]


def gh_json(*args):
    return json.loads(subprocess.check_output(["gh", *args], text=True))


def prepare(repo, revision, output):
    if repo != "uichat-mira/cloudpiercer" or not re.fullmatch(r"[0-9a-f]{40}", revision):
        raise SystemExit("explicit Cloudpiercer repository and full commit required")
    output = Path(output).resolve()
    if output.exists():
        raise SystemExit("release output must not already exist")
    runs = gh_json("api", "--method", "GET", f"repos/{repo}/actions/workflows/ci.yml/runs",
                   "-f", "branch=dev", "-f", "event=push", "-f", f"head_sha={revision}",
                   "-f", "status=success", "-f", "per_page=100")
    run = next((r for r in runs["workflow_runs"]
                if r["head_sha"] == revision and r["head_branch"] == "dev"
                and r["event"] == "push" and r["conclusion"] == "success"
                and r["head_repository"]["full_name"] == repo), None)
    if run is None:
        raise SystemExit("no successful dev CI for the requested revision")
    jobs = gh_json("api", f"repos/{repo}/actions/runs/{run['id']}/jobs?per_page=100")
    if not any(j["name"] == "Mira Gate" and j["conclusion"] == "success" for j in jobs["jobs"]):
        raise SystemExit("successful Mira Gate required")
    with tempfile.TemporaryDirectory() as temp:
        root = Path(temp)
        subprocess.run(["gh", "run", "download", str(run["id"]), "--repo", repo,
                        "--pattern", "cloudpiercer-device-*", "--dir", str(root)], check=True)
        verified = []
        for os_name, arch in sorted(TARGETS):
            name = f"cloudpiercer-device-{os_name}-{arch}"
            directory = root / name
            archive = directory / (name + ".zip")
            checksum = directory / (name + ".sha256")
            digest = hashlib.sha256(archive.read_bytes()).hexdigest()
            if checksum.read_text(encoding="ascii") != digest + "  " + archive.name + "\n":
                raise SystemExit(f"checksum mismatch: {name}")
            executable = "cloudpiercer.exe" if os_name == "windows" else "cloudpiercer"
            with zipfile.ZipFile(archive) as z:
                if sorted(z.namelist()) != sorted([executable, "LICENSE", "DEVICE.md", "REVISION"]):
                    raise SystemExit(f"unexpected archive contents: {name}")
                if z.read("REVISION") != (revision + "\n").encode() or z.testzip() is not None:
                    raise SystemExit(f"invalid revision or archive: {name}")
            verified.extend([archive, checksum])
            print(f"verified {name}: {digest}", flush=True)
        output.mkdir(parents=True)
        for asset in verified:
            shutil.copyfile(asset, output / asset.name)
    print(f"Prepared {len(verified)} assets from run {run['id']} at {revision}; no release created.")


if __name__ == "__main__":
    prepare(*sys.argv[1:])
