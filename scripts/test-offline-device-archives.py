"""REL-023 offline rehearsal. Only inert ZIPs in a private test directory.

Names, fixed ZIP metadata and sidecar format follow REL-012 at 0b46d0e.
The manifest and pins are test evidence only, not a release interface.
No extraction, command execution, network or external artifact inputs.
"""
import hashlib
import io
import json
from pathlib import Path
import stat
import tempfile
import unittest
import zipfile
import zlib
from dataclasses import dataclass


TARGETS = ("darwin-amd64", "darwin-arm64", "linux-amd64", "linux-arm64", "windows-amd64")
STAMP = (1980, 1, 1, 0, 0, 0)
MANIFEST = "fixture-manifest.json"
MARKER = b"REL-023 inert text fixture only\n"


@dataclass(frozen=True)
class Version:
    role: str
    revision: str
    prepare: tuple[str, ...]
    runtime: tuple[str, ...]


# Synthetic revisions, never Git refs or claims of released binaries.
CANDIDATE = Version("candidate", "c" * 40, (), ())
PREVIOUS = Version("previous", "b" * 40, ("npm ci (lockfile)", "prepare-dc"),
                   ("Node >=22.12", "@wonderwhy-er/desktop-commander@0.3.5"))


class Rejected(ValueError):
    """A failed offline check, never an instruction to install or roll back."""


def digest(data):
    return hashlib.sha256(data).hexdigest()


def canonical(value):
    return (json.dumps(value, sort_keys=True, separators=(",", ":")) + "\n").encode("ascii")


def stem(target):
    return "cloudpiercer-device-" + target


def payload_name(target):
    return "cloudpiercer.exe" if target.startswith("windows-") else "cloudpiercer"


def identity(version):
    return {"fixture": "REL-023", "role": version.role, "revision": version.revision,
            "version": "device-" + version.revision,
            "dependencies": {"prepare": list(version.prepare), "runtime": list(version.runtime)}}


def read_small(path, limit):
    # This directory belongs to the test. No path comes from the manifest/ZIP.
    info = path.lstat()
    if not stat.S_ISREG(info.st_mode) or info.st_nlink != 1 or not 0 < info.st_size <= limit:
        raise Rejected(f"not a bounded fixture file: {path.name}")
    with path.open("rb") as stream:
        data = stream.read(limit + 1)
    if len(data) != info.st_size:
        raise Rejected(f"size changed: {path.name}")
    return data


def inspect_archive(data, target, version):
    names = [payload_name(target), "LICENSE", "DEVICE.md", "REVISION"]
    try:
        with zipfile.ZipFile(io.BytesIO(data)) as archive:
            if archive.namelist() != names:
                raise Rejected(f"archive inventory: {target}")
            for entry in archive.infolist():
                mode = 0o755 if entry.filename == names[0] else 0o644
                if (entry.create_system != 3 or entry.date_time != STAMP or
                        entry.external_attr >> 16 != (stat.S_IFREG | mode) or
                        entry.compress_type != zipfile.ZIP_DEFLATED):
                    raise Rejected(f"archive metadata: {target}")
                if not 0 < entry.file_size <= 4096:
                    raise Rejected(f"invalid member size: {target}")
                # Consume each complete member so zipfile checks its CRC.
                content = archive.read(entry)
                if entry.filename == "REVISION":
                    if content != (version.revision + "\n").encode("ascii"):
                        raise Rejected(f"embedded revision: {target}")
                elif entry.filename == names[0]:
                    # An inert target marker cannot attest a real executable's ABI.
                    if content != MARKER + f"{target} {version.role}\n".encode("ascii"):
                        raise Rejected(f"payload marker: {target}")
                elif content != MARKER:
                    raise Rejected(f"document marker: {target}")
    except (zipfile.BadZipFile, RuntimeError, zlib.error, EOFError) as exc:
        raise Rejected(f"invalid ZIP or CRC: {target}") from exc


def verify(directory, version, pinned_manifest_sha256):
    """Read one complete, separately pinned set. Never derive trust from its sidecars."""
    expected = {stem(t) + ext for t in TARGETS for ext in (".zip", ".sha256")}
    try:
        if (not stat.S_ISDIR(directory.lstat().st_mode) or
                {p.name for p in directory.iterdir()} != expected | {MANIFEST}):
            raise Rejected(f"incomplete or unexpected asset set: {version.role}")
    except OSError as exc:
        raise Rejected(f"unavailable asset set: {version.role}") from exc
    raw = read_small(directory / MANIFEST, 16 * 1024)
    if digest(raw) != pinned_manifest_sha256:
        raise Rejected("manifest pin")
    try:
        manifest = json.loads(raw)
    except (ValueError, RecursionError) as exc:
        raise Rejected("invalid manifest") from exc
    # Require the fixture's canonical representation, including unique keys.
    if not isinstance(manifest, dict) or canonical(manifest) != raw:
        raise Rejected("noncanonical manifest")
    rows = manifest.pop("archives", None)
    if manifest != identity(version):
        raise Rejected("version, role or dependencies")
    if not isinstance(rows, list) or len(rows) != len(TARGETS):
        raise Rejected("platform count")
    for target, row in zip(TARGETS, rows):
        base = stem(target)
        data = read_small(directory / (base + ".zip"), 64 * 1024)
        checksum = digest(data)
        if read_small(directory / (base + ".sha256"), 256) != (
                checksum + "  " + base + ".zip\n").encode("ascii"):
            raise Rejected(f"checksum sidecar: {target}")
        measured = {"target": target, "name": base + ".zip",
                    "bytes": len(data), "sha256": checksum}
        if canonical(row) != canonical(measured):
            raise Rejected(f"archive record: {target}")
        inspect_archive(data, target, version)
    return {**manifest, "archives": rows}


def verify_pair(root, pins):
    # Both roles are fixed independently of anything in the candidate folder.
    return {v.role: verify(root / v.role, v, pins[v.role]) for v in (PREVIOUS, CANDIDATE)}


# Everything below creates or changes synthetic test inputs only.
def fixture_members(version, target):
    return [(payload_name(target), MARKER + f"{target} {version.role}\n".encode("ascii"), 0o755),
            ("LICENSE", MARKER, 0o644), ("DEVICE.md", MARKER, 0o644),
            ("REVISION", (version.revision + "\n").encode("ascii"), 0o644)]


def fixture_zip(members, *, bad_crc=False):
    result = io.BytesIO()
    with zipfile.ZipFile(result, "w") as archive:
        for name, data, mode in members:
            info = zipfile.ZipInfo(name, STAMP)
            info.create_system = 3
            info.external_attr = (stat.S_IFREG | mode) << 16
            archive.writestr(info, data, compress_type=zipfile.ZIP_DEFLATED, compresslevel=9)
        if bad_crc:
            # Simulate a damaged checksum in the fixture's directory record.
            archive.infolist()[-1].CRC ^= 1
    return result.getvalue()


def write_fixture(directory, target, data):
    path = directory / (stem(target) + ".zip")
    path.write_bytes(data)
    sha = digest(data)
    path.with_suffix(".sha256").write_bytes(f"{sha}  {path.name}\n".encode("ascii"))
    return {"target": target, "name": path.name, "bytes": len(data), "sha256": sha}


def make_set(directory, version):
    directory.mkdir()
    rows = [write_fixture(directory, t, fixture_zip(fixture_members(version, t))) for t in TARGETS]
    raw = canonical({**identity(version), "archives": rows})
    (directory / MANIFEST).write_bytes(raw)
    return digest(raw)


class OfflineArchives(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name)
        self.candidate = self.root / CANDIDATE.role
        self.previous = self.root / PREVIOUS.role
        # Simulated trusted intake, kept outside both sets before any changes.
        self.pins = {v.role: make_set(self.root / v.role, v) for v in (PREVIOUS, CANDIDATE)}

    def replace_manifest(self, directory, document):
        # Pin the deliberately invalid input to exercise checks beyond the hash.
        raw = canonical(document)
        (directory / MANIFEST).write_bytes(raw)
        self.pins[directory.name] = digest(raw)

    def test_complete_sets_and_reproducibility(self):
        def snapshot():
            return {p: (p.stat().st_mtime_ns, digest(p.read_bytes())) for p in self.root.glob("*/*")}

        before = snapshot()
        result = verify_pair(self.root, self.pins)
        self.assertEqual(snapshot(), before)
        self.assertEqual(set(result), {"candidate", "previous"})
        self.assertNotEqual(result["candidate"]["revision"], result["previous"]["revision"])
        self.assertNotEqual(self.pins["candidate"], self.pins["previous"])
        for v in (CANDIDATE, PREVIOUS):
            record = result[v.role]
            self.assertEqual([a["target"] for a in record["archives"]], list(TARGETS))
            self.assertEqual(make_set(self.root / (v.role + "-repeat"), v), self.pins[v.role])
            self.assertEqual(verify(self.root / (v.role + "-repeat"), v, self.pins[v.role]), record)
            print("\nINERT", v.role, record["version"], "revision=" + record["revision"],
                  "manifest_sha256=" + self.pins[v.role],
                  "dependencies=" + json.dumps(record["dependencies"], sort_keys=True))
            for row in record["archives"]:
                print(f"  {row['target']} {row['name']} bytes={row['bytes']} sha256={row['sha256']}")
        self.assertEqual(result["candidate"]["dependencies"], {"prepare": [], "runtime": []})
        self.assertIn("@wonderwhy-er/desktop-commander@0.3.5", result["previous"]["dependencies"]["runtime"])

    def test_corrupt_candidate_leaves_previous_verifiable(self):
        before = {p: digest(p.read_bytes()) for p in self.previous.iterdir()}
        path = self.candidate / (stem("linux-arm64") + ".zip")
        path.write_bytes(path.read_bytes()[:-12])
        with self.assertRaisesRegex(Rejected, "checksum sidecar"):
            verify_pair(self.root, self.pins)
        recovered = verify(self.previous, PREVIOUS, self.pins["previous"])
        self.assertEqual(recovered["revision"], PREVIOUS.revision)
        self.assertEqual({p: digest(p.read_bytes()) for p in self.previous.iterdir()}, before)
        print("\nRejected damaged candidate. Rechecked all five unchanged previous archives offline.")

    def test_no_fallback_to_an_unverified_previous_set(self):
        # Even a complete candidate cannot substitute for a missing rollback set.
        self.previous.rename(self.root / "held")
        with self.assertRaisesRegex(Rejected, "asset set"):
            verify_pair(self.root, self.pins)

    def test_invalid_previous_checksum_blocks_pair(self):
        path = self.previous / (stem("windows-amd64") + ".sha256")
        path.write_bytes(path.read_bytes().replace(b"windows-amd64", b"linux-amd64"))
        with self.assertRaisesRegex(Rejected, "checksum sidecar: windows-amd64"):
            verify_pair(self.root, self.pins)
        verify(self.candidate, CANDIDATE, self.pins["candidate"])

    def test_previous_cannot_drop_its_runtime_declaration(self):
        doc = json.loads((self.previous / MANIFEST).read_bytes())
        doc["dependencies"] = {"prepare": [], "runtime": []}
        self.replace_manifest(self.previous, doc)
        with self.assertRaisesRegex(Rejected, "dependencies"):
            verify_pair(self.root, self.pins)

    def test_missing_or_extra_assets(self):
        assets = sorted(self.candidate.iterdir())
        for path in assets:
            with self.subTest(missing=path.name):
                held = path.rename(self.root / "held")
                with self.assertRaisesRegex(Rejected, "asset set"):
                    verify_pair(self.root, self.pins)
                held.rename(path)
        (self.candidate / "unexpected.txt").write_bytes(MARKER)
        with self.assertRaisesRegex(Rejected, "asset set"):
            verify_pair(self.root, self.pins)
        print(f"Rejected {len(assets)} individual asset omissions and one extra file.")

    def test_recomputed_sidecar_and_manifest_do_not_replace_pin(self):
        manifest = json.loads((self.candidate / MANIFEST).read_bytes())
        target = TARGETS[0]
        swapped = (self.previous / (stem(target) + ".zip")).read_bytes()
        manifest["archives"][0] = write_fixture(self.candidate, target, swapped)
        with self.assertRaisesRegex(Rejected, "archive record"):
            verify_pair(self.root, self.pins)
        (self.candidate / MANIFEST).write_bytes(canonical(manifest))
        with self.assertRaisesRegex(Rejected, "manifest pin"):
            verify_pair(self.root, self.pins)
        with self.assertRaisesRegex(Rejected, "version, role"):
            verify(self.candidate, PREVIOUS, digest(canonical(manifest)))

    def test_pinned_manifest_still_must_match_contract(self):
        original = (self.candidate / MANIFEST).read_bytes()
        for key, value in [("version", "device-latest"), ("role", "previous"),
                           ("revision", PREVIOUS.revision), ("dependencies", None)]:
            with self.subTest(field=key):
                doc = json.loads(original)
                doc[key] = value
                self.replace_manifest(self.candidate, doc)
                with self.assertRaisesRegex(Rejected, "version, role or dependencies"):
                    verify_pair(self.root, self.pins)
        for dependency in ("Node", "npm", "@wonderwhy-er/desktop-commander", "rg"):
            with self.subTest(dependency=dependency):
                doc = json.loads(original)
                doc["dependencies"]["runtime"].append(dependency)
                self.replace_manifest(self.candidate, doc)
                with self.assertRaisesRegex(Rejected, "dependencies"):
                    verify_pair(self.root, self.pins)
        doc = json.loads(original)
        doc["archives"].pop()
        self.replace_manifest(self.candidate, doc)
        with self.assertRaisesRegex(Rejected, "platform count"):
            verify_pair(self.root, self.pins)
        for key, value in [("target", "windows-arm64"), ("bytes", 1), ("sha256", "0" * 64),
                           ("name", "wrong.zip")]:
            with self.subTest(record=key):
                doc = json.loads(original)
                doc["archives"][0][key] = value
                self.replace_manifest(self.candidate, doc)
                with self.assertRaisesRegex(Rejected, "archive record"):
                    verify_pair(self.root, self.pins)

    def test_manifest_format_and_input_limits(self):
        path = self.candidate / MANIFEST
        raw = path.read_bytes()
        for data, reason in [(raw[:-3], "invalid manifest"),
                             (b'{"role":"candidate",' + raw[1:], "noncanonical"),
                             (b"x" * (16 * 1024 + 1), "bounded fixture file")]:
            with self.subTest(reason=reason):
                path.write_bytes(data)
                with self.assertRaisesRegex(Rejected, reason):
                    verify(self.candidate, CANDIDATE, digest(data))

    def test_rechecks_zip_even_with_matching_hashes(self):
        target = TARGETS[0]
        members = fixture_members(CANDIDATE, target)
        document = json.loads((self.candidate / MANIFEST).read_bytes())
        cases = [
            ("broken ZIP", b"plain inert text", "invalid ZIP"),
            ("member CRC", fixture_zip(members, bad_crc=True), "invalid ZIP or CRC"),
            ("wrong platform", fixture_zip(fixture_members(CANDIDATE, TARGETS[1])), "payload marker"),
            ("wrong revision", fixture_zip(members[:3] + fixture_members(PREVIOUS, target)[3:]),
             "embedded revision"),
            ("extra member", fixture_zip(members + [("extra.txt", MARKER, 0o644)]), "inventory"),
            ("empty payload", fixture_zip([(members[0][0], b"", 0o755)] + members[1:]), "member size"),
            ("large member", fixture_zip(members[:1] + [("LICENSE", b"x" * 4097, 0o644)] +
                                          members[2:]), "member size"),
            ("wrong mode", fixture_zip([(members[0][0], members[0][1], 0o644)] + members[1:]), "metadata"),
        ]
        with self.assertWarnsRegex(UserWarning, "Duplicate name"):
            duplicate = fixture_zip(members + members[:1])
        cases.append(("duplicate member", duplicate, "inventory"))
        for i, (name, _, _) in enumerate(members):
            cases.append(("missing " + name, fixture_zip(members[:i] + members[i + 1:]), "inventory"))
        for label, bad, reason in cases:
            with self.subTest(case=label):
                document["archives"][0] = write_fixture(self.candidate, target, bad)
                self.replace_manifest(self.candidate, document)
                with self.assertRaisesRegex(Rejected, reason):
                    verify_pair(self.root, self.pins)
        print(f"Rechecked {len(cases)} invalid, re-hashed ZIP fixtures: " +
              ", ".join(label for label, _, _ in cases))


if __name__ == "__main__":
    unittest.main()
