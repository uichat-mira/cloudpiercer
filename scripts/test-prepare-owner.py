import importlib.util
import json
import os
import tempfile
import unittest
from pathlib import Path

spec = importlib.util.spec_from_file_location("prepare", Path(__file__).with_name("prepare-owner.py"))
m = importlib.util.module_from_spec(spec)
spec.loader.exec_module(m)


class PrepareOwnerTest(unittest.TestCase):
    def test_relocation_and_repeat_preserve_rotation(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            (root/"state").mkdir()
            (root/"mid.json").write_text(json.dumps({"app_secret_file":"registration-secret"}))
            src = root/"registration-secret"
            original = b"A"*43+b"\n"
            src.write_bytes(original)
            m.prepare(root, os.getuid(), os.getgid(), True)
            dest = root/m.ALIAS
            self.assertTrue(src.is_symlink())
            self.assertEqual(src.read_bytes(), original)
            self.assertEqual(dest.stat().st_mode & 0o777, 0o600)
            updated = b"B"*42+b"A\n"
            dest.write_bytes(updated)
            m.prepare(root, os.getuid(), os.getgid(), True)
            self.assertEqual(src.read_bytes(), updated)

    def test_conflict_and_standalone(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            (root/"state").mkdir()
            m.prepare(root, os.getuid(), os.getgid(), False)
            self.assertFalse((root/"registration-secret").exists())
            (root/"mid.json").write_text(json.dumps({"app_secret_file":"registration-secret"}))
            src = root/"registration-secret"
            src.write_bytes(b"A"*43+b"\n")
            dest = root/m.ALIAS
            dest.write_bytes(b"B"*42+b"A\n")
            dest.chmod(0o600)
            with self.assertRaises(RuntimeError):
                m.prepare(root, os.getuid(), os.getgid(), True)
            self.assertFalse(src.is_symlink())
            self.assertEqual(src.read_bytes(), b"A"*43+b"\n")


if __name__ == "__main__":
    unittest.main()
