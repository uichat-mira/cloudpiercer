"""Prepare Device assets offline. No build, extraction, Git, credentials or publication.

Consume the flat output of REL-012 prepare-device-release.py at 0b46d0e.
Use a private, complete directory of versioned sets and independent review pins.
"""
import argparse
from contextlib import ExitStack
import hashlib
import io
import json
from pathlib import Path
import re
import stat
import sys
import zipfile
import zlib


REPO = "uichat-mira/cloudpiercer"
TARGETS = (("darwin", "amd64"), ("darwin", "arm64"), ("linux", "amd64"),
           ("linux", "arm64"), ("windows", "amd64"))
ANDROID_TARGET = ("android", "arm64")
NUMBER = r"(0|[1-9][0-9]*)"
VERSION = re.compile(r"device-v" + r"\.".join([NUMBER] * 3) + r"(?:-rc\.([1-9][0-9]*))?")
LEGACY = re.compile(r"device-([0-9a-f]{40})")
MAX_ZIP = 128 << 20
MANIFEST = "manifest.json"
SUMS = "SHA256SUMS"


def require(condition, message):
    if not condition:
        raise ValueError(message)


def digest(data):
    return hashlib.sha256(data).hexdigest()


def canonical(value):
    return (json.dumps(value, sort_keys=True, separators=(",", ":")) + "\n").encode("ascii")


def check_hash(value, length=64):
    require(isinstance(value, str) and len(value) == length and re.fullmatch("[0-9a-f]+", value),
            f"expected a full {length}-digit lowercase hex identifier")
    return value


def parse_tag(tag):
    match = VERSION.fullmatch(tag)
    require(match, "invalid Device version tag")
    major, minor, patch, rc = match.groups()
    return (int(major), int(minor), int(patch)), int(rc or 0)


def base_tag(version):
    return "device-v%d.%d.%d" % version


def bump(previous, change):
    if previous is None:
        require(change == "initial", "first target must be device-v0.1.0")
        return 0, 1, 0
    major, minor, patch = previous
    if change == "fix":
        return major, minor, patch + 1
    if change == "feature" or (change == "breaking" and major == 0):
        return major, minor + 1, 0
    if change == "breaking" and major > 0:
        return major + 1, 0, 0
    require(change == "stable" and major == 0, "invalid version transition")
    return 1, 0, 0


def version_fields(tag, previous, change, migration=None, compatibility=None, stability=None):
    version, _ = parse_tag(tag)
    require(version == bump(previous, change), "version does not match change")
    fields = {"tag": tag, "previous": base_tag(previous) if previous else None, "change": change}
    if change == "breaking":
        for name, note in (("migration", migration), ("compatibility", compatibility)):
            require(isinstance(note, str) and 0 < len(note.strip()) <= 1024 and note.isprintable(),
                    f"breaking changes require a short {name} note")
            fields[name] = note
    else:
        require(migration is None and compatibility is None, "unexpected breaking change notes")
    if change == "stable":
        fields["stability_sha256"] = check_hash(stability)
    else:
        require(stability is None, "unexpected stability decision")
    return fields


def read_file(path, limit):
    info = path.lstat()
    require(stat.S_ISREG(info.st_mode) and info.st_nlink == 1 and 0 < info.st_size <= limit,
            f"expected bounded regular file: {path.name}")
    with path.open("rb") as stream:
        data = stream.read(limit + 1)
    require(len(data) == info.st_size, f"changed size: {path.name}")
    return data


def directory(path):
    require(stat.S_ISDIR(path.lstat().st_mode), f"expected directory: {path.name}")
    return {entry.name for entry in path.iterdir()}


def unique(pairs):
    result = dict(pairs)
    require(len(pairs) == len(result), "duplicate JSON field")
    return result


def document(path, pin=None):
    data = read_file(path, 64 << 10)
    if pin is not None:
        require(digest(data) == check_hash(pin), f"pin mismatch: {path.name}")
    doc = json.loads(data.decode("utf-8"), object_pairs_hook=unique)
    require(isinstance(doc, dict), "expected JSON object")
    return doc


def history(store):
    # An incomplete output reserves its name. Do not fill gaps or reuse a tag.
    versions = {}
    for name in directory(store) - {".preparing"}:
        version, rc = parse_tag(name)
        folder = store / name
        require(stat.S_ISDIR(folder.lstat().st_mode) and
                document(folder / MANIFEST).get("tag") == name, "inconsistent version directory")
        versions.setdefault(version, set()).add(rc)
    for version, numbers in versions.items():
        candidates = numbers - {0}
        require(candidates and len(candidates) == max(candidates), f"RC gap for {base_tag(version)}")
    latest = max((v for v, numbers in versions.items() if 0 in numbers), default=None)
    return latest, versions


def zip_check(data, platform, revision):
    # Same four members, REVISION and CRC checks as prepare-device-release.py.
    # Bound expansion and match package-device.py's fixed regular-file metadata.
    executable = "cloudpiercer.exe" if platform == "windows" else "cloudpiercer"
    with zipfile.ZipFile(io.BytesIO(data)) as archive:
        require(archive.namelist() == [executable, "LICENSE", "DEVICE.md", "REVISION"],
                "unexpected archive contents")
        for entry in archive.infolist():
            mode = 0o755 if entry.filename == executable else 0o644
            limit = MAX_ZIP if entry.filename == executable else 1 << 20
            require(0 < entry.file_size <= limit and entry.compress_type == zipfile.ZIP_DEFLATED
                    and entry.date_time == (1980, 1, 1, 0, 0, 0) and entry.create_system == 3
                    and entry.external_attr >> 16 == stat.S_IFREG | mode, "invalid ZIP member")
        require(archive.read("REVISION") == (revision + "\n").encode("ascii"), "mixed revision")
        require(archive.testzip() is None, "ZIP checksum mismatch")


def filename(tag, platform, arch):
    prefix = tag if tag else "device"
    return f"cloudpiercer-{prefix}-{platform}-{arch}.zip"


def sidecar(row):
    return (row["sha256"] + "  " + row["name"] + "\n").encode("ascii")


def sums(rows):
    return b"".join(sidecar(row) for row in rows)


def inspect(folder, revision, tag=None):
    check_hash(revision, 40)
    targets = TARGETS
    if filename(tag, *ANDROID_TARGET) in directory(folder):
        targets += (ANDROID_TARGET,)
    names = [filename(tag, *target) for target in targets]
    expected = set(names) | {name[:-4] + ".sha256" for name in names}
    if tag:
        expected.update((MANIFEST, SUMS))
    require(directory(folder) == expected, "missing, extra or mixed-version assets")
    rows = []
    for (platform, arch), name in zip(targets, names):
        path = folder / name
        data = read_file(path, MAX_ZIP)
        row = {"platform": platform, "arch": arch, "name": name,
               "bytes": len(data), "sha256": digest(data)}
        require(read_file(path.with_suffix(".sha256"), 256) == sidecar(row),
                f"checksum mismatch: {name}")
        zip_check(data, platform, revision)
        rows.append(row)
    if tag:
        require(read_file(folder / SUMS, 2048) == sums(rows), "SHA256SUMS mismatch")
    return rows


def renamed(rows, tag):
    return [dict(row, name=filename(tag, row["platform"], row["arch"])) for row in rows]


def plan(args):
    require(not any(LEGACY.fullmatch(p) for p in args.source.resolve().parts),
            "legacy releases are rollback-only")
    previous, versions = history(args.store)
    target = bump(previous, args.change)
    tag = f"{base_tag(target)}-rc.{max(versions.get(target, {0})) + 1}"
    fields = version_fields(tag, previous, args.change, args.migration, args.compatibility,
                            args.stability_sha256)
    rows = inspect(args.source, args.revision)
    return dict(fields, repository=REPO, revision=args.revision, archives=renamed(rows, tag))


def verified(folder, tag, pin):
    legacy = LEGACY.fullmatch(tag)
    if legacy:
        revision = legacy.group(1)
        rows = inspect(folder, revision)
        require(digest(sums(rows)) == check_hash(pin), "legacy checksum list pin mismatch")
        return {"tag": tag, "revision": revision, "archives": rows}

    version, rc = parse_tag(tag)
    require(stat.S_ISDIR(folder.lstat().st_mode), "expected version directory")
    doc = document(folder / MANIFEST, pin)
    previous = None
    if doc["previous"] is not None:
        previous, number = parse_tag(doc["previous"])
        require(not number, "previous version must be final")
    fields = version_fields(tag, previous, doc["change"], doc.get("migration"),
                            doc.get("compatibility"), doc.get("stability_sha256"))
    rows = inspect(folder, doc["revision"], tag)
    expected = dict(fields, repository=REPO, revision=doc["revision"], archives=rows)
    if not rc:
        source, number = parse_tag(doc["candidate"])
        require(number and source == version, "invalid promotion origin")
        # A rollback copy can be checked even without the original RC directory.
        candidate = dict(expected, tag=doc["candidate"], archives=renamed(rows, doc["candidate"]))
        require(digest(canonical(candidate)) == doc["candidate_sha256"], "candidate origin mismatch")
        expected.update(candidate=doc["candidate"], candidate_sha256=doc["candidate_sha256"],
                        review_sha256=check_hash(doc["review_sha256"]))
    require(digest(canonical(expected)) == pin, "version manifest mismatch")
    return expected


def promotion(args):
    version, rc = parse_tag(args.tag)
    require(rc, "only an RC can be promoted")
    final = base_tag(version)
    require(final not in directory(args.store), "final version already exists")
    previous, versions = history(args.store)
    require(rc in versions.get(version, set()), "unknown candidate")
    review = document(args.review, args.pin)
    require(set(review) == {"REL-022", "REL-023"}, "both acceptance records required")
    for record in review.values():
        require(isinstance(record, dict) and set(record) == {
            "tag", "revision", "manifest_sha256", "result", "evidence_sha256"
        } and record["result"] == "passed", "complete passing acceptance record required")
        check_hash(record["evidence_sha256"])
        require(record["tag"] == args.tag, "different reviewed candidate")
    pin = check_hash(review["REL-023"]["manifest_sha256"])
    doc = verified(args.store / args.tag, args.tag, pin)
    for record in review.values():
        require(record["manifest_sha256"] == pin and record["revision"] == doc["revision"],
                "different reviewed build")
    require(doc["previous"] == (base_tag(previous) if previous else None), "stale version base")
    return dict(doc, tag=final, candidate=args.tag, candidate_sha256=pin, review_sha256=args.pin,
                archives=renamed(doc["archives"], final))


def stage(source, original, output, doc):
    """Reserve the output exclusively. Publish the manifest last, undo only our own files."""
    with ExitStack() as cleanup:
        output.mkdir(mode=0o700)
        cleanup.callback(output.rmdir)

        def write(path, data):
            with path.open("xb") as stream:
                cleanup.callback(path.unlink)
                stream.write(data)
            require(digest(read_file(path, len(data))) == digest(data), "output verification failed")

        for row in doc["archives"]:
            name = filename(original, row["platform"], row["arch"])
            data = read_file(source / name, MAX_ZIP)
            require(digest(data) == row["sha256"], f"source changed: {name}")
            path = output / row["name"]
            write(path, data)
            write(path.with_suffix(".sha256"), sidecar(row))
        if not LEGACY.fullmatch(doc["tag"]):
            write(output / SUMS, sums(doc["archives"]))
            write(output / MANIFEST, canonical(doc))
        cleanup.pop_all()


def execute(args):
    if args.action in ("plan", "candidate"):
        source, store = args.source.resolve(), args.store.resolve()
        require(not store.is_relative_to(source) and not source.is_relative_to(store),
                "keep the version store separate from the input")
    if args.action == "plan":
        return plan(args)
    if args.action in ("verify", "rollback"):
        doc = verified(args.source, args.tag, args.pin)
        if args.action == "rollback":
            require(args.output.name == args.tag, "recovery directory must keep the original tag")
            require(not args.output.resolve().is_relative_to(args.source.resolve()),
                    "recovery output must be separate")
            original = None if LEGACY.fullmatch(args.tag) else args.tag
            stage(args.source, original, args.output, doc)
    else:
        # Also serialize different candidate/final names against the same history.
        require(stat.S_ISDIR(args.store.lstat().st_mode), "expected version store")
        lock = args.store / ".preparing"
        lock.mkdir(mode=0o700)
        try:
            if args.action == "candidate":
                require(parse_tag(args.tag)[1], "candidate requires an RC tag")
                require(args.tag not in directory(args.store), "candidate output already exists")
                doc = plan(args)
                require(doc["tag"] == args.tag, f"next candidate is {doc['tag']}")
                require(digest(canonical(doc)) == check_hash(args.pin), "candidate plan pin mismatch")
                stage(args.source, None, args.store / args.tag, doc)
            else:
                doc = promotion(args)
                stage(args.store / args.tag, args.tag, args.store / doc["tag"], doc)
        finally:
            lock.rmdir()
    result = {"operation": args.action, "tag": doc["tag"], "revision": doc["revision"],
              "sha256sums_sha256": digest(sums(doc["archives"])), "archives": doc["archives"]}
    if not LEGACY.fullmatch(doc["tag"]):
        result["manifest_sha256"] = digest(canonical(doc))
    return result


def main():
    parser = argparse.ArgumentParser(description=__doc__, allow_abbrev=False)
    actions = parser.add_subparsers(dest="action", required=True)
    for name, description in (
            ("plan", "inspect five REL-012 pairs and print the next candidate manifest"),
            ("candidate", "stage an independently pinned plan in a new version directory"),
            ("promote", "stage the reviewed RC bytes under the final version"),
            ("verify", "verify a pinned version or legacy set without writing"),
            ("rollback", "copy a pinned known-good set unchanged to a new directory")):
        cmd = actions.add_parser(name, help=description, allow_abbrev=False)
        if name in ("plan", "candidate", "promote"):
            cmd.add_argument("--store", type=Path, required=True, help="complete local version store")
        if name != "promote":
            cmd.add_argument("--source", type=Path, required=True, help="flat asset directory")
        if name in ("plan", "candidate"):
            cmd.add_argument("--revision", required=True, help="full lowercase source SHA")
            cmd.add_argument("--change", default="initial",
                             choices=("initial", "fix", "feature", "breaking", "stable"))
            cmd.add_argument("--migration", help="migration notes for a breaking change")
            cmd.add_argument("--compatibility", help="compatibility scope for a breaking change")
            cmd.add_argument("--stability-sha256", help="maintainer's 1.0 decision digest")
        if name != "plan":
            cmd.add_argument("--tag", required=True, help="exact Device tag (RC for promotion)")
            cmd.add_argument("--pin", required=True, help="independent SHA256 of plan, review, "
                             "version manifest or legacy checksum list, as applicable")
        if name == "promote":
            cmd.add_argument("--review", type=Path, required=True, help="REL-022/023 decisions JSON")
        if name == "rollback":
            cmd.add_argument("--output", type=Path, required=True, help="absent directory named by tag")
    args = parser.parse_args()
    try:
        result = execute(args)
    except (OSError, ValueError, TypeError, KeyError, RecursionError, RuntimeError,
            EOFError, zipfile.BadZipFile, zlib.error) as exc:
        parser.error(str(exc))
    sys.stdout.buffer.write(canonical(result))


if __name__ == "__main__":
    main()
