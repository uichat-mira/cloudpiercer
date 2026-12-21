"""Combine two pinned REL-012 sets without rebuilding or publishing them."""
import argparse
from pathlib import Path
import runpy
import subprocess
import tempfile
import zipfile

offline = runpy.run_path(str(Path(__file__).with_name("prepare-device-release-offline.py")))
require = offline["require"]


def check_build(data, row, channel, revision):
    with tempfile.TemporaryDirectory() as tmp:
        binary = Path(tmp) / "cloudpiercer"
        binary.write_bytes(data)
        info = subprocess.check_output(["go", "version", "-m", binary], text=True)
    settings = dict(line.split("\tbuild\t", 1)[1].split("=", 1)
                    for line in info.splitlines() if line.startswith("\tbuild\t"))
    expected = {"GOOS": row["platform"], "GOARCH": row["arch"], "CGO_ENABLED": "1" if row["platform"] == "android" else "0",
                "vcs.revision": revision, "vcs.modified": "false"}
    require(all(settings.get(k) == v for k, v in expected.items()), "wrong target or dirty build")
    tags = settings.get("-tags", "")
    require(tags == ("cloudpiercer_native" if channel == "native" else ""), "wrong channel")


def prepare(args):
    offline["parse_tag"](args.tag)
    offline["check_hash"](args.minimum_server, 40)
    catalog = dict(tag=args.tag, minimumServer=args.minimum_server, archives=[])
    require(not args.output.exists(), "output exists")
    with tempfile.TemporaryDirectory(dir=args.output.parent) as temp:
        stage = Path(temp)
        for channel in ("classic", "native"):
            folder = getattr(args, channel)
            doc = offline["verified"](folder, args.tag, getattr(args, channel + "_pin"))
            revision = catalog.setdefault("revision", doc["revision"])
            require(revision == doc["revision"], "mixed revisions")
            for row in doc["archives"]:
                data = offline["read_file"](folder / row["name"], offline["MAX_ZIP"])
                require(offline["digest"](data) == row["sha256"], "archive changed")
                name = f"cloudpiercer-{args.tag}-{channel}-{row['platform']}-{row['arch']}"
                archive = stage / (name + ".zip")
                archive.write_bytes(data)
                with zipfile.ZipFile(archive) as z:
                    exe = "cloudpiercer.exe" if row["platform"] == "windows" else "cloudpiercer"
                    check_build(z.read(exe), row, channel, revision)
                item = dict(row, name=archive.name, channel=channel)
                archive.with_suffix(".sha256").write_bytes(offline["sidecar"](item))
                catalog["archives"].append(item)
        (stage / "channels.json").write_bytes(offline["canonical"](catalog))
        stage.rename(args.output)
    print("channels.json sha256", offline["digest"](offline["canonical"](catalog)))


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    for option in ("classic", "native", "output"):
        parser.add_argument("--" + option, required=True, type=Path)
    for option in ("tag", "classic-pin", "native-pin", "minimum-server"):
        parser.add_argument("--" + option, required=True)
    prepare(parser.parse_args())
