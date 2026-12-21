"""Check both actual CI archives for one target, without staging a release."""
from pathlib import Path
import runpy
import sys
import zipfile

ROOT = Path(__file__).resolve().parents[1]
release = runpy.run_path(str(ROOT / "scripts/prepare-device-channels.py"))
offline = release["offline"]
require = offline["require"]


def verify(platform, arch, revision, classic, native):
    require((platform, arch) in offline["TARGETS"] + (offline["ANDROID_TARGET"],), "unsupported target")
    offline["check_hash"](revision, 40)
    name = offline["filename"](None, platform, arch)
    for channel, folder in (("classic", classic), ("native", native)):
        path = Path(folder) / name
        checksum = path.with_suffix(".sha256")
        require(offline["directory"](path.parent) == {name, checksum.name}, "unexpected assets")
        data = offline["read_file"](path, offline["MAX_ZIP"])
        row = dict(platform=platform, arch=arch, name=name, sha256=offline["digest"](data))
        require(offline["read_file"](checksum, 256) == offline["sidecar"](row), "checksum mismatch")
        offline["zip_check"](data, platform, revision)
        with zipfile.ZipFile(path) as z:
            exe = "cloudpiercer.exe" if platform == "windows" else "cloudpiercer"
            release["check_build"](z.read(exe), row, channel, revision)
            guide = "device-install-native.md" if channel == "native" else "device-install.md"
            require(z.read("DEVICE.md") == (ROOT / "docs" / guide).read_bytes(), "wrong guide")
            notices = z.read("LICENSE")
            for license_path in (ROOT / "internal/ripgrep/assets").glob("*LICENSE*"):
                require(license_path.read_bytes() in notices, f"missing {license_path.name}")
        print(channel, name, row["sha256"], revision)


if __name__ == "__main__":
    verify(*sys.argv[1:])
