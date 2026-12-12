import base64
import importlib.util
import json
import os
from pathlib import Path
import tempfile
import sqlite3
import unittest

spec = importlib.util.spec_from_file_location("migrate_mid", Path(__file__).with_name("migrate-mid.py"))
m = importlib.util.module_from_spec(spec)
spec.loader.exec_module(m)
owner_spec = importlib.util.spec_from_file_location("prepare_owner", Path(__file__).with_name("prepare-owner.py"))
owner = importlib.util.module_from_spec(owner_spec)
owner_spec.loader.exec_module(owner)


class MigrationTest(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        root = Path(self.tmp.name).resolve()
        self.cfg, self.stage, self.backup = (root / n for n in ("cfg", "stage", "backup"))
        for p in (self.cfg, self.stage, self.backup, self.cfg / "state"):
            p.mkdir()
        self.registry = {"devices":[{"id":"pilot","pin":"a"*64},{"id":"windows","pin":""},{"id":"termux","pin":""}],"consumers":[{"devices":["pilot"]},{"devices":["windows","termux"]}]}
        self.pairing = {"owner":"tomz","slots":["windows","termux"],"issuer_cert":"/issuer.pem","issuer_key":"/issuer.key","admin_token_file":"/admin-token"}
        self.bindings = {"devices":[{"id":"pilot","pin":"a"*64},{"id":"windows","pin":"b"*64,"owner":"tomz"},{"id":"termux","pin":"c"*64,"owner":"tomz"}],"retired":[{"id":"windows","pin":"d"*64}]}
        self.owner = {"account_id":"mid-account-1","device_ids":["mid-terminal-1","mid-terminal-2"]}
        self.jwks = {"keys":[{"kty":"OKP","crv":"Ed25519","alg":"EdDSA","kid":"mid-key-1","x":base64.urlsafe_b64encode(bytes(range(32))).decode().rstrip("=")}]}
        for p, obj in ((self.cfg/"registry.json",self.registry),(self.cfg/"pairing.json",self.pairing),(self.cfg/"state/bindings.json",self.bindings),(self.stage/"mid-identity.json",self.owner),(self.stage/"trusted-mid-jwks.json",self.jwks)):
            p.write_bytes(m.dump(obj))
        (self.cfg/"deployment-mode").write_text("standalone\n")

    def tearDown(self):
        self.tmp.cleanup()

    def test_migrate_and_restore(self):
        m.prepare(self.cfg,self.stage,self.backup,lambda:self.owner)
        m.apply(self.cfg,self.backup)
        self.assertEqual((self.cfg/"deployment-mode").read_text().strip(),"mid")
        after=m.read(self.cfg/"state/bindings.json")
        self.assertEqual(after["retired"], self.bindings["retired"])
        self.assertEqual([v["pin"] for v in after["devices"]],[v["pin"] for v in self.bindings["devices"]])
        self.assertEqual(after["devices"][0],self.bindings["devices"][0])
        self.assertEqual(after["devices"][1]["owner"],self.owner["account_id"])
        self.assertEqual(after["devices"][2]["owner"],self.owner["account_id"])
        pair=m.read(self.cfg/"pairing.json")
        self.assertNotIn("admin_token_file",pair)
        self.assertEqual(pair["issuer_key"],self.pairing["issuer_key"])
        cfg=m.read(self.cfg/"mid.json")
        self.assertEqual(cfg["consumers"],[{"account_id":self.owner["account_id"],"mid_device_id":terminal,"devices":["pilot","windows","termux"]} for terminal in self.owner["device_ids"]])
        self.assertNotIn("external_consumers",cfg)
        self.assertEqual(len(base64.urlsafe_b64decode((self.cfg/"registration-secret").read_text().strip()+"=")),32)
        with self.assertRaises(ValueError):
            m.prepare(self.cfg,self.stage,self.backup,lambda:self.owner)
        m.restore(self.cfg,self.backup)
        self.assertEqual(m.read(self.cfg/"state/bindings.json"),self.bindings)
        self.assertEqual(m.read(self.cfg/"pairing.json"),self.pairing)
        self.assertEqual((self.cfg/"deployment-mode").read_text().strip(),"standalone")
        self.assertFalse((self.cfg/"mid.json").exists())

    def test_owner_relocation_rollback(self):
        m.prepare(self.cfg,self.stage,self.backup,lambda:self.owner)
        m.apply(self.cfg,self.backup)
        owner.prepare(self.cfg, os.getuid(), os.getgid(), True)
        alias = self.cfg/"registration-secret"
        dest = self.cfg/owner.ALIAS
        self.assertTrue(alias.is_symlink())
        self.assertEqual(alias.read_bytes(), (self.backup/"registration-secret").read_bytes())
        m.restore(self.cfg,self.backup)
        self.assertFalse(alias.is_symlink())
        self.assertFalse(dest.exists())
        self.assertEqual(m.read(self.cfg/"state/bindings.json"),self.bindings)

    def test_refuse_rollback_after_owner_rotation(self):
        m.prepare(self.cfg,self.stage,self.backup,lambda:self.owner)
        m.apply(self.cfg,self.backup)
        owner.prepare(self.cfg, os.getuid(), os.getgid(), True)
        dest = self.cfg/owner.ALIAS
        dest.write_bytes(b"A"*43+b"\n")
        before=(self.cfg/"state/bindings.json").read_bytes()
        with self.assertRaises(ValueError):
            m.restore(self.cfg,self.backup)
        self.assertEqual((self.cfg/"state/bindings.json").read_bytes(), before)
        self.assertEqual((self.cfg/"deployment-mode").read_text().strip(),"mid")
        self.assertEqual(dest.read_bytes(), b"A"*43+b"\n")

    def test_refuse_restore_after_new_retirement(self):
        m.prepare(self.cfg,self.stage,self.backup,lambda:self.owner)
        m.apply(self.cfg,self.backup)
        path=self.cfg/"state/bindings.json"
        current=m.read(path)
        current["retired"].append({"id":"windows","pin":"b"*64})
        current["devices"][1]["pin"]=""
        path.write_bytes(m.dump(current))
        with self.assertRaises(ValueError):
            m.restore(self.cfg,self.backup)
        self.assertEqual(m.read(path),current)
        self.assertEqual((self.cfg/"deployment-mode").read_text().strip(),"mid")

    def test_wrong_owner_and_retired_pin(self):
        self.owner["account_id"]="tomz"
        with self.assertRaises(ValueError):
            m.build(self.registry,self.pairing,self.bindings,self.owner,self.jwks)
        self.owner["account_id"]="mid-account-1"
        self.bindings["devices"][1]["pin"]="d"*64
        with self.assertRaises(ValueError):
            m.build(self.registry,self.pairing,self.bindings,self.owner,self.jwks)

    def test_mid_owner_read_only_authority(self):
        db=self.stage/"auth.sqlite"
        with sqlite3.connect(db) as c:
            c.executescript("""
            CREATE TABLE accounts(id TEXT, username_normalized TEXT, is_allowed INT, disabled_at TEXT);
            CREATE TABLE devices(id TEXT, account_id TEXT, platform TEXT, revoked_at TEXT);
            CREATE TABLE sessions(account_id TEXT, device_id TEXT, revoked_at TEXT, expires_at TEXT);
            INSERT INTO accounts VALUES ('a','owner',1,NULL),('b','other',1,NULL),('c','denied',0,NULL);
            INSERT INTO devices VALUES ('d1','a','desktop',NULL),('d2','a','mobile',NULL),('d3','a','web',NULL),('d4','a','desktop','revoked'),('d5','b','desktop',NULL),('d6','a','mobile',NULL);
            INSERT INTO sessions VALUES ('a','d1',NULL,'2027-01-01'),('a','d2',NULL,'2027-01-01'),('a','d3',NULL,'2027-01-01'),('a','d4',NULL,'2027-01-01'),('b','d5',NULL,'2027-01-01'),('a','d6',NULL,'2020-01-01');
            """)
        before=db.read_bytes()
        self.assertEqual(m.lookup_owner(db,"owner","2026-12-11"),{"account_id":"a","device_ids":["d1","d2"]})
        self.assertEqual(db.read_bytes(),before)
        with self.assertRaises(ValueError):
            m.lookup_owner(db,"denied","2026-12-11")

    def test_refuse_state_change_before_apply(self):
        m.prepare(self.cfg,self.stage,self.backup,lambda:self.owner)
        path=self.cfg/"state/bindings.json"
        path.write_text("{}")
        with self.assertRaises(ValueError):
            m.apply(self.cfg,self.backup)
        self.assertFalse((self.cfg/"mid.json").exists())

    def test_account_owned_migration_and_rollback(self):
        m.prepare(self.cfg,self.stage,self.backup,lambda:self.owner)
        m.apply(self.cfg,self.backup)
        previous=m.read(self.cfg/"state/bindings.json")
        mid_before=m.read(self.cfg/"mid.json")
        pair_before=m.read(self.cfg/"pairing.json")
        registration=(self.cfg/"registration-secret").read_bytes()
        backup=self.stage/"owned-backup"
        backup.mkdir()
        mapping=self.stage/"owned-device-owners.json"
        mapping.write_text("{}")
        with self.assertRaises(ValueError):
            m.prepare_owned(self.cfg,self.stage,backup)
        mapping.write_bytes(m.dump({"pilot":self.owner["account_id"]}))
        m.prepare_owned(self.cfg,self.stage,backup)
        m.switch_owned(self.cfg,backup)
        after=m.read(self.cfg/"state/bindings.json")
        self.assertEqual(after["retired"],previous["retired"])
        self.assertEqual([(x["id"],x["pin"]) for x in after["devices"]],[(x["id"],x["pin"]) for x in previous["devices"]])
        self.assertTrue(all(x["owner"]==self.owner["account_id"] for x in after["devices"]))
        cfg=m.read(self.cfg/"mid.json")
        self.assertTrue(cfg["account_owned_devices"])
        self.assertNotIn("devices",cfg)
        self.assertNotIn("consumers",cfg)
        self.assertEqual(cfg["app_id"],mid_before["app_id"])
        self.assertEqual(m.read(self.cfg/"pairing.json"),{"issuer_cert":pair_before["issuer_cert"],"issuer_key":pair_before["issuer_key"]})
        self.assertEqual((self.cfg/"registration-secret").read_bytes(),registration)
        m.switch_owned(self.cfg,backup,restore=True)
        self.assertEqual(m.read(self.cfg/"state/bindings.json"),previous)
        self.assertEqual(m.read(self.cfg/"mid.json"),mid_before)
        m.switch_owned(self.cfg,backup)
        after["retired"].append({"id":"pilot","pin":"a"*64})
        after["devices"][0]["pin"]=""
        (self.cfg/"state/bindings.json").write_bytes(m.dump(after))
        with self.assertRaises(ValueError):
            m.switch_owned(self.cfg,backup,restore=True)
        self.assertEqual(m.read(self.cfg/"state/bindings.json"),after)

    def test_account_owned_refuses_implicit_grant_or_owner_change(self):
        cfg,pair,bindings=m.build(self.registry,self.pairing,self.bindings,self.owner,self.jwks)
        mapping={"pilot":self.owner["account_id"]}
        with self.assertRaises(ValueError):
            m.build_owned(cfg,pair,bindings,{"pilot":"other-account"})
        with self.assertRaises(ValueError):
            m.build_owned(cfg,pair,bindings,{**mapping,"windows":"other-account"})
        cfg["consumers"][0]["devices"]=["pilot"]
        cfg["consumers"][1]["devices"]=["pilot"]
        with self.assertRaises(ValueError):
            m.build_owned(cfg,pair,bindings,mapping)

if __name__ == "__main__":
    unittest.main()
