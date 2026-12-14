"""Offline REL-023 tests. Feed only inert REL-012-shaped files to the CLI."""
from concurrent.futures import ThreadPoolExecutor
import hashlib
import json
from pathlib import Path
import runpy
import subprocess
import sys
import tempfile
import unittest


SCRIPT = Path(__file__).with_name("prepare-device-release-offline.py").resolve()
fixture = runpy.run_path(str(SCRIPT.with_name("test-offline-device-archives.py")))
TARGETS = fixture["TARGETS"]
NEW = fixture["CANDIDATE"]
OLD = fixture["PREVIOUS"]
FIRST = "device-v0.1.0-rc.1"
SECOND = "device-v0.1.0-rc.2"
FINAL = "device-v0.1.0"


def sha(data):
    return hashlib.sha256(data).hexdigest()


def snapshot(directory):
    return {str(p.relative_to(directory)): (p.stat().st_mtime_ns, sha(p.read_bytes()))
            for p in directory.rglob("*") if p.is_file()}


def source(directory, version):
    # The ten flat files produced by REL-012's prepare-device-release.py.
    directory.mkdir()
    for target in TARGETS:
        members = fixture["fixture_members"](version, target)
        fixture["write_fixture"](directory, target, fixture["fixture_zip"](members))


class OfflineRelease(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        self.store = self.root / "versions"
        self.store.mkdir()
        self.assets = self.root / "input"
        source(self.assets, NEW)

    def cli(self, *args, error=None):
        result = subprocess.run([sys.executable, "-I", "-S", "-B", "-Werror", SCRIPT, *args],
                                cwd=self.root, env={}, capture_output=True, timeout=20)
        if error is not None:
            self.assertEqual(result.returncode, 2, result.stderr)
            self.assertIn(error, result.stderr.decode())
            self.assertNotIn(b"Traceback", result.stderr)
            self.assertEqual(result.stdout, b"")
        else:
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual(result.stderr, b"")
        return result.stdout

    def plan_args(self, revision=NEW.revision):
        return ("--store", self.store, "--source", self.assets, "--revision", revision)

    def plan(self, *policy, revision=NEW.revision):
        return self.cli("plan", *self.plan_args(revision), *policy)

    def candidate(self, tag=FIRST, *policy, revision=NEW.revision):
        plan = self.plan(*policy, revision=revision)
        self.assertEqual(json.loads(plan)["tag"], tag)
        result = self.cli("candidate", *self.plan_args(revision), *policy, "--tag", tag, "--pin", sha(plan))
        self.assertEqual(json.loads(result)["manifest_sha256"], sha(plan))
        self.assertEqual((self.store / tag / "manifest.json").read_bytes(), plan)
        return plan

    def decisions(self, plan):
        doc = json.loads(plan)
        return {gate: {"tag": doc["tag"], "revision": doc["revision"],
                       "manifest_sha256": sha(plan), "result": "passed",
                       "evidence_sha256": sha(gate.encode() + b" inert rehearsal " + plan)}
                for gate in ("REL-022", "REL-023")}

    def promote(self, tag, decisions, *, error=None, pin=None):
        review = self.root / "synthetic-review.json"
        raw = json.dumps(decisions, indent=2).encode()
        review.write_bytes(raw)
        return self.cli("promote", "--store", self.store, "--tag", tag,
                        "--review", review, "--pin", pin or sha(raw), error=error)

    def verify(self, folder, tag, pin, error=None):
        return self.cli("verify", "--source", folder, "--tag", tag, "--pin", pin, error=error)

    def recover(self, folder, tag, pin, output, error=None):
        return self.cli("rollback", "--source", folder, "--tag", tag, "--pin", pin,
                        "--output", output, error=error)

    def check_set(self, tag, plan, original):
        directory = self.store / tag
        doc = json.loads(plan)
        self.assertEqual(doc["tag"], tag)
        self.assertEqual(doc["repository"], "uichat-mira/cloudpiercer")
        self.assertEqual((directory / "manifest.json").read_bytes(), plan)
        self.assertEqual(len(doc["archives"]), len(TARGETS))
        expected = {"SHA256SUMS", "manifest.json"}
        lines = b""
        for target, row in zip(TARGETS, doc["archives"], strict=True):
            platform, arch = target.split("-")
            name = f"cloudpiercer-{tag}-{target}.zip"
            path = directory / name
            data = path.read_bytes()
            checksum = sha(data)
            self.assertEqual(data, (original / f"cloudpiercer-device-{target}.zip").read_bytes())
            self.assertEqual(row, {"platform": platform, "arch": arch, "name": name,
                                   "bytes": len(data), "sha256": checksum})
            line = f"{checksum}  {name}\n".encode("ascii")
            self.assertEqual(path.with_suffix(".sha256").read_bytes(), line)
            expected.update((name, name[:-4] + ".sha256"))
            lines += line
        self.assertEqual((directory / "SHA256SUMS").read_bytes(), lines)
        self.assertEqual({p.name for p in directory.iterdir()}, expected)
        checked = json.loads(self.verify(directory, tag, sha(plan)))
        self.assertEqual(checked["sha256sums_sha256"], sha(lines))
        self.assertEqual(checked["archives"], doc["archives"])

    def test_first_candidate(self):
        before = snapshot(self.assets)
        preview = self.plan()
        self.assertEqual(list(self.store.iterdir()), [])
        plan = self.candidate()
        self.assertEqual(snapshot(self.assets), before)
        self.assertEqual(plan, preview)
        self.assertEqual(json.loads(plan)["revision"], NEW.revision)
        self.check_set(FIRST, plan, self.assets)

    def test_next_rc_promotion_and_recovery(self):
        first = self.candidate()
        before = snapshot(self.store / FIRST)
        # A changed build must get a new candidate, never a refreshed first one.
        later = fixture["Version"]("candidate", "d" * 40, (), ())
        self.assets = self.root / "next"
        source(self.assets, later)
        second = self.candidate(SECOND, revision=later.revision)
        self.check_set(SECOND, second, self.assets)
        self.assertNotEqual(sha(first), sha(second))
        frozen = snapshot(self.store / SECOND)
        decisions = self.decisions(second)
        result = json.loads(self.promote(SECOND, decisions))
        final = (self.store / FINAL / "manifest.json").read_bytes()
        self.assertEqual(result["manifest_sha256"], sha(final))
        self.check_set(FINAL, final, self.assets)
        doc = json.loads(final)
        self.assertEqual(doc["candidate"], SECOND)
        self.assertEqual(doc["candidate_sha256"], sha(second))
        self.assertEqual(doc["review_sha256"], sha((self.root / "synthetic-review.json").read_bytes()))
        self.assertEqual(doc["revision"], later.revision)
        for left, right in zip(json.loads(second)["archives"], doc["archives"], strict=True):
            self.assertEqual(left["sha256"], right["sha256"])
            self.assertEqual((self.store / SECOND / left["name"]).read_bytes(),
                             (self.store / FINAL / right["name"]).read_bytes())
        self.assertEqual(snapshot(self.store / FIRST), before)
        self.assertEqual(snapshot(self.store / SECOND), frozen)
        saved = snapshot(self.store)
        self.promote(SECOND, decisions, error="already exists")
        self.assertEqual(snapshot(self.store), saved)
        restored = self.root / FINAL
        self.recover(self.store / FINAL, FINAL, sha(final), restored)
        self.verify(restored, FINAL, sha(final))
        self.assertEqual({p.name: p.read_bytes() for p in restored.iterdir()},
                         {p.name: p.read_bytes() for p in (self.store / FINAL).iterdir()})
        self.assertEqual(snapshot(self.store), saved)
        print("\nINERT ONLY: synthetic CI bytes and review decisions, no real acceptance or release.")
        for record in (first, second, final):
            version = json.loads(record)
            print(version["tag"], "revision=" + version["revision"], "manifest_sha256=" + sha(record))
            for asset in version["archives"]:
                print(" ", asset["name"], "bytes=" + str(asset["bytes"]), "sha256=" + asset["sha256"])

    def test_legacy_recovery_independent_of_damaged_candidate(self):
        tag = "device-" + OLD.revision
        old = self.root / "saved" / tag
        old.parent.mkdir()
        source(old, OLD)
        before = snapshot(old)
        original = {p.name: p.read_bytes() for p in old.iterdir()}
        pin = sha(b"".join(original[name] for name in sorted(original) if name.endswith(".sha256")))
        self.verify(old, tag, pin)
        plan = self.candidate()
        damaged = self.store / FIRST
        (damaged / json.loads(plan)["archives"][0]["name"]).write_bytes(b"damaged")
        self.verify(damaged, FIRST, sha(plan), "checksum mismatch")
        restored = self.root / tag
        self.recover(old, tag, pin, restored)
        self.assertEqual(original, {p.name: p.read_bytes() for p in restored.iterdir()})
        self.recover(old, tag, pin, restored, "File exists")
        self.assertEqual(original, {p.name: p.read_bytes() for p in restored.iterdir()})
        self.assertEqual(snapshot(old), before)
        self.verify(old, tag, "0" * 64, "list pin mismatch")
        self.verify(old, "device-" + NEW.revision, pin, "mixed revision")
        self.cli("plan", "--store", self.store, "--source", old, "--revision", OLD.revision,
                 error="rollback-only")
        self.promote(tag, self.decisions(plan), error="invalid Device version tag")
        (old / "cloudpiercer-device-linux-amd64.sha256").write_bytes(b"wrong")
        failed = self.root / "failed" / tag
        failed.parent.mkdir()
        self.recover(old, tag, pin, failed, "checksum mismatch")
        self.assertFalse(failed.exists())
        print("\nINERT legacy", tag, "sha256sums_sha256=" + pin, "10 original files preserved")

    def test_version_transitions(self):
        plan = self.candidate()
        self.promote(FIRST, self.decisions(plan))
        self.assertEqual(json.loads(self.plan("--change", "fix"))["tag"], "device-v0.1.1-rc.1")
        self.assertEqual(json.loads(self.plan("--change", "feature"))["tag"], "device-v0.2.0-rc.1")
        notes = ("--change", "breaking", "--migration", "Move the fixture",
                 "--compatibility", "Synthetic changes only")
        breaking = json.loads(self.plan(*notes))
        self.assertEqual(breaking["tag"], "device-v0.2.0-rc.1")
        self.assertEqual(breaking["migration"], notes[3])
        self.cli("plan", *self.plan_args(), "--change", "breaking", error="migration")
        self.cli("plan", *self.plan_args(), "--change", "stable", error="64-digit")
        one = "device-v1.0.0-rc.1"
        plan = self.candidate(one, "--change", "stable", "--stability-sha256", sha(b"synthetic decision"))
        self.promote(one, self.decisions(plan))
        for args, next_version in ((("--change", "fix"), "1.0.1"), (("--change", "feature"), "1.1.0"),
                                   (notes, "2.0.0")):
            self.assertEqual(json.loads(self.plan(*args))["tag"], f"device-v{next_version}-rc.1")
        self.cli("plan", *self.plan_args(), "--change", "stable", error="invalid version transition")

    def test_strict_tags_history_and_conflicts(self):
        pin = sha(self.plan())

        def fail(tag, reason):
            self.cli("candidate", *self.plan_args(), "--tag", tag, "--pin", pin, error=reason)

        for label in ("device-v00.1.0-rc.1", "device-v0.1.0-rc.0", "device-v0.1.0-rc.01",
                      "device-v0.1.0-beta.1", "device-v0.1.0-rc.1+foo", "device-v0.1.0-rc.1\n",
                      "v0.1.0-rc.1", "device-" + OLD.revision, "device-20261214", "phase2"):
            with self.subTest(tag=label):
                fail(label, "invalid Device version tag")
        fail(FINAL, "requires an RC")
        fail(SECOND, "next candidate")
        fail("device-v1.0.0-rc.1", "next candidate")
        for rev in (NEW.revision[:7], NEW.revision.upper(), "x" * 40):
            self.cli("plan", *self.plan_args(rev), error="40-digit")
        self.assertEqual(list(self.store.iterdir()), [])
        conflict = self.store / FIRST
        conflict.mkdir()
        fail(FIRST, "already exists")
        self.assertEqual(list(conflict.iterdir()), [])
        conflict.rmdir()
        conflict.write_bytes(b"occupied")
        fail(FIRST, "already exists")
        self.assertEqual(conflict.read_bytes(), b"occupied")
        conflict.unlink()
        plan = self.candidate()
        existing = snapshot(conflict)
        fail(FIRST, "already exists")
        fail(SECOND, "plan pin mismatch")
        self.assertEqual(snapshot(conflict), existing)
        self.candidate(SECOND)
        (self.store / FINAL).mkdir()
        self.promote(FIRST, self.decisions(plan), error="already exists")
        self.assertEqual(list((self.store / FINAL).iterdir()), [])
        (self.store / FINAL).rmdir()
        conflict.rename(self.root / "held-out")
        self.cli("plan", *self.plan_args(), error="RC gap")

    def test_invalid_intake_rejected_without_partial_output(self):
        pin = sha(self.plan())
        target = "linux-amd64"
        members = fixture["fixture_members"](NEW, target)
        make = fixture["fixture_zip"]

        def reject(reason):
            before = snapshot(self.assets)
            self.cli("candidate", *self.plan_args(), "--tag", FIRST, "--pin", pin, error=reason)
            self.assertEqual(list(self.store.iterdir()), [])
            self.assertEqual(snapshot(self.assets), before)

        path = self.assets / "cloudpiercer-device-linux-amd64.zip"
        path.write_bytes(b"bad")
        reject("checksum mismatch")
        path.rename(self.assets / "cloudpiercer-device-v0.1.0-rc.2-linux-amd64.zip")
        reject("mixed-version")
        (self.assets / "cloudpiercer-device-v0.1.0-rc.2-linux-amd64.zip").unlink()
        reject("missing")
        for data, reason in [
            (b"corrupt", "File is not a zip file"),
            (make(members, bad_crc=True), "CRC"),
            (make(members[:-1]), "archive contents"),
            (make(members + [("extra", b"text", 0o644)]), "archive contents"),
            (make(members[:1] + [("LICENSE", b"", 0o644)] + members[2:]), "ZIP member"),
            (make(fixture["fixture_members"](OLD, target)), "mixed revision"),
            (make(fixture["fixture_members"](NEW, "linux-arm64")), "plan pin mismatch"),
        ]:
            with self.subTest(reason=reason):
                fixture["write_fixture"](self.assets, target, data)
                reject(reason)

    def test_no_promotion_from_partial_or_unrelated_reviews(self):
        plan = self.candidate()
        before = snapshot(self.store)
        self.promote(FIRST, self.decisions(plan), pin="a" * 64, error="pin mismatch")
        for gate in ("REL-022", "REL-023"):
            reviews = self.decisions(plan)
            del reviews[gate]
            self.promote(FIRST, reviews, error="both acceptance records")
            for field, value, error in [
                ("tag", SECOND, "different reviewed candidate"),
                ("result", "pending", "passing acceptance"),
                ("revision", OLD.revision, "different reviewed build"),
                ("manifest_sha256", "0" * 64, "different reviewed build" if gate == "REL-022" else "pin mismatch"),
                ("evidence_sha256", "", "64-digit"),
            ]:
                with self.subTest(gate=gate, field=field):
                    reviews = self.decisions(plan)
                    reviews[gate][field] = value
                    self.promote(FIRST, reviews, error=error)
        self.assertEqual(snapshot(self.store), before)
        self.assertFalse((self.store / FINAL).exists())

    def test_recheck_candidate_at_promotion(self):
        plan = self.candidate()
        decisions = self.decisions(plan)
        directory = self.store / FIRST
        manifest = directory / "manifest.json"
        doc = json.loads(plan)
        row = doc["archives"][0]
        archive = directory / row["name"]
        sidecar = archive.with_suffix(".sha256")
        sums = directory / "SHA256SUMS"
        original = sums.read_bytes()
        sums.write_bytes(b"wrong\n")
        self.promote(FIRST, decisions, error="SHA256SUMS mismatch")
        sums.write_bytes(original)
        # Even a valid same-revision replacement with refreshed checksums must fail.
        data = fixture["fixture_zip"](fixture["fixture_members"](NEW, TARGETS[1]))
        archive.write_bytes(data)
        self.promote(FIRST, decisions, error="checksum mismatch")
        sidecar.write_bytes(f"{sha(data)}  {archive.name}\n".encode("ascii"))
        sums.write_bytes(original.replace(row["sha256"].encode(), sha(data).encode()))
        self.promote(FIRST, decisions, error="version manifest mismatch")
        row.update(sha256=sha(data), bytes=len(data))
        manifest.write_bytes(fixture["canonical"](doc))
        self.promote(FIRST, decisions, error="pin mismatch")
        self.assertFalse((self.store / FINAL).exists())

    def test_version_identity_not_derived_from_the_folder_alone(self):
        plan = self.candidate()
        folder = self.store / FIRST
        self.verify(folder, SECOND, sha(plan), "mixed-version")
        self.verify(folder, FIRST, "a" * 64, "pin mismatch")
        manifest = folder / "manifest.json"
        for key, value in (("tag", SECOND), ("repository", "unrelated"), ("revision", OLD.revision)):
            invalid = fixture["canonical"]({**json.loads(plan), key: value})
            manifest.write_bytes(invalid)
            self.verify(folder, FIRST, sha(invalid),
                        "mixed revision" if key == "revision" else "version manifest mismatch")
        duplicate = b'{"tag":"wrong",' + plan[1:]
        manifest.write_bytes(duplicate)
        self.verify(folder, FIRST, sha(duplicate), "duplicate JSON field")
        self.assertFalse((self.store / FINAL).exists())

    def test_stale_release_line_needs_a_fresh_plan(self):
        first = self.candidate()
        self.promote(FIRST, self.decisions(first))
        fix = "device-v0.1.1-rc.1"
        candidate = self.candidate(fix, "--change", "fix")
        feature = "device-v0.2.0-rc.1"
        pending = self.candidate(feature, "--change", "feature")
        self.promote(fix, self.decisions(candidate))
        self.promote(feature, self.decisions(pending), error="stale version base")
        self.assertEqual(json.loads(self.plan("--change", "feature"))["tag"], "device-v0.2.0-rc.2")

    def test_final_manifest_reconstructs_reviewed_rc_without_store(self):
        plan = self.candidate()
        self.promote(FIRST, self.decisions(plan))
        saved = (self.store / FINAL).rename(self.root / FINAL)
        path = saved / "manifest.json"
        original = path.read_bytes()
        self.verify(saved, FINAL, sha(original))
        for changes in ({"candidate_sha256": "0" * 64}, {"candidate": SECOND}):
            # Supply a fresh outer digest to exercise the inner binding too.
            changed = fixture["canonical"]({**json.loads(original), **changes})
            path.write_bytes(changed)
            self.verify(saved, FINAL, sha(changed), "candidate origin mismatch")

    def test_mid_copy_failure_releases_only_its_own_files(self):
        plan = json.loads(self.plan())
        prior = self.store / "prior"
        prior.write_bytes(b"preserve")
        before = snapshot(self.store)
        # Exercise the actual writer after input validation. The last source
        # changes while the earlier four pairs are still eligible for copying.
        (self.assets / "cloudpiercer-device-windows-amd64.zip").write_bytes(b"changed")
        stage = runpy.run_path(str(SCRIPT))["stage"]
        with self.assertRaisesRegex(ValueError, "source changed"):
            stage(self.assets, None, self.store / FIRST, plan)
        self.assertEqual(before, snapshot(self.store))
        self.assertFalse((self.store / FIRST).exists())

    def test_same_tag_two_writers_only_one_winner(self):
        plan = self.plan()
        cmd = [sys.executable, "-I", "-S", "-B", "-Werror", SCRIPT, "candidate",
               *self.plan_args(), "--tag", FIRST, "--pin", sha(plan)]
        with ThreadPoolExecutor(max_workers=2) as pool:
            futures = [pool.submit(subprocess.run, cmd, cwd=self.root, env={},
                                   capture_output=True, timeout=20) for _ in range(2)]
        winner, loser = sorted((f.result() for f in futures), key=lambda r: r.returncode)
        self.assertEqual((winner.returncode, loser.returncode), (0, 2))
        self.assertIn(b"exists", loser.stderr)
        self.assertEqual(loser.stdout, b"")
        self.assertEqual(list(self.store.iterdir()), [self.store / FIRST])
        self.check_set(FIRST, plan, self.assets)

    def test_rc_counter_uses_numbers_and_does_not_recycle(self):
        for n in range(1, 11):
            self.candidate(f"{FINAL}-rc.{n}")
        self.assertEqual(json.loads(self.plan())["tag"], FINAL + "-rc.11")
        self.assertEqual(len(list(self.store.iterdir())), 10)


if __name__ == "__main__":
    unittest.main()
