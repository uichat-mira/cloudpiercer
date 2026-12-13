"""Build one portable device candidate with deterministic archive metadata."""
import hashlib
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import zipfile

ROOT = Path(__file__).resolve().parents[1]
TARGETS = {("darwin", "arm64"), ("darwin", "amd64"),
           ("linux", "amd64"), ("linux", "arm64"), ("windows", "amd64")}


def main(os_name, arch, output):
    if (os_name, arch) not in TARGETS:
        raise SystemExit("unsupported device candidate target")
    revision = subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=ROOT, text=True).strip()
    if subprocess.check_output(["git", "status", "--porcelain"], cwd=ROOT):
        raise SystemExit("source must be clean; use an external output directory")
    output = Path(output).resolve()
    output.mkdir(parents=True, exist_ok=True)
    name = "cloudpiercer-device-" + os_name + "-" + arch
    executable = "cloudpiercer.exe" if os_name == "windows" else "cloudpiercer"
    with tempfile.TemporaryDirectory() as tmp:
        binary = Path(tmp) / executable
        subprocess.run(["go", "build", "-trimpath", "-buildvcs=true", "-o", str(binary),
                        "./cmd/cloudpiercer"], cwd=ROOT, check=True,
                       env=dict(os.environ, CGO_ENABLED="0", GOOS=os_name, GOARCH=arch))
        files = [(executable, binary.read_bytes(), 0o755),
                 ("LICENSE", (ROOT / "LICENSE").read_bytes(), 0o644),
                 ("DEVICE.md", (ROOT / "docs/device-install.md").read_bytes(), 0o644),
                 ("REVISION", (revision + "\n").encode(), 0o644)]
        with zipfile.ZipFile(output / (name + ".zip"), "w", compression=zipfile.ZIP_DEFLATED,
                             compresslevel=9) as z:
            for filename, data, mode in files:
                info = zipfile.ZipInfo(filename, (1980, 1, 1, 0, 0, 0))
                info.create_system = 3
                info.external_attr = (0o100000 | mode) << 16
                z.writestr(info, data, compress_type=zipfile.ZIP_DEFLATED, compresslevel=9)
        archive = output / (name + ".zip")
        digest = hashlib.sha256(archive.read_bytes()).hexdigest()
        (output / (name + ".sha256")).write_text(digest + "  " + archive.name + "\n", encoding="ascii")
        print(f"{archive.name} bytes={archive.stat().st_size} sha256={digest} revision={revision}")


if __name__ == "__main__":
    main(*sys.argv[1:])
