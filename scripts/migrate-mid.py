#!/usr/bin/env python3
"""One-time official standalone-to-MID configuration migration.

Called by the existing pinned production SSH deploy, with service stopped.
No credential transfer, owner guessing, or new device certificates.
"""
import argparse
import base64
import json
import os
from pathlib import Path
import re
import secrets
import sqlite3
from datetime import datetime, timezone
import tempfile


def read(path):
    return json.loads(path.read_text())


def atomic(path, data, mode, uid=None, gid=None):
    fd, tmp = tempfile.mkstemp(prefix=".mid-", dir=path.parent)
    try:
        with os.fdopen(fd, "wb") as f:
            f.write(data)
            f.flush()
            os.fsync(f.fileno())
            if uid is not None:
                os.fchown(f.fileno(), uid, gid)
            os.fchmod(f.fileno(), mode)
        os.replace(tmp, path)
        dfd = os.open(path.parent, os.O_RDONLY)
        try:
            os.fsync(dfd)
        finally:
            os.close(dfd)
    finally:
        if os.path.exists(tmp):
            os.unlink(tmp)


def dump(obj):
    return (json.dumps(obj, indent=2, ensure_ascii=False) + "\n").encode()


def require(condition, message):
    if not condition:
        raise ValueError(message)


def identity(value):
    return isinstance(value, str) and bool(re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9._:-]{0,127}", value))


def pin(value):
    return isinstance(value, str) and bool(re.fullmatch(r"(?:[0-9a-f]{64})?", value))


def build(registry, pairing, bindings, owner, jwks):
    require(set(owner) == {"account_id", "device_ids"}, "exact MID owner/consumer identities required")
    account, terminals = owner["account_id"], owner["device_ids"]
    require(identity(account) and isinstance(terminals, list) and 1 <= len(terminals) <= 64 and all(identity(t) for t in terminals), "invalid MID identities")
    require(len(set(terminals)) == len(terminals) and account != pairing.get("owner") and account not in terminals, "explicit MID subject and terminals required")
    require(set(pairing) == {"owner", "slots", "issuer_cert", "issuer_key", "admin_token_file"}, "unexpected standalone pairing schema")
    require(pairing["owner"] == "tomz", "unexpected original standalone owner")
    require(set(pairing["slots"]) == {"windows", "termux"} and len(pairing["slots"]) == 2, "unexpected managed slots")
    require(set(registry) == {"devices", "consumers"}, "unexpected standalone registry")
    require(set(bindings) == {"devices", "retired"}, "missing authoritative retirement ledger")
    ids = [v["id"] for v in registry["devices"]]
    require(len(ids) == 3 and set(ids) == {"pilot", "windows", "termux"}, "unexpected device inventory")
    require(len(bindings["devices"]) == len(ids) and {v["id"] for v in bindings["devices"]} == set(ids), "binding inventory differs")
    require({tuple(sorted(c["devices"])) for c in registry["consumers"]} == {("pilot",), ("termux", "windows")}, "unexpected existing consumer grants")
    require(all(set(x) == {"id","pin"} and pin(x["pin"]) for x in registry["devices"]), "invalid initial registry pin")
    retired = bindings["retired"]
    require(isinstance(retired, list) and all(set(x) == {"id","pin"} and x["id"] in ids and pin(x["pin"]) and x["pin"] for x in retired), "invalid retirement ledger")
    denied = {x["pin"] for x in retired}
    require(len(denied) == len(retired), "duplicate retired credential")
    active = set()
    new_devices = []
    for v in bindings["devices"]:
        require(set(v) <= {"id","pin","owner"} and "pin" in v and pin(v["pin"]), "invalid binding")
        require(not v["pin"] or (v["pin"] not in denied and v["pin"] not in active), "retired or duplicate active pin")
        if v["pin"]:
            active.add(v["pin"])
        new = dict(v)
        if v["id"] in pairing["slots"]:
            require(v.get("owner") == pairing["owner"], "managed owner changed")
            new["owner"] = account
        else:
            require(not v.get("owner"), "pilot owner changed")
        new_devices.append(new)
    require(all(x["pin"] not in denied for x in registry["devices"] if x["pin"]), "initial registry contains retired credential")
    require(isinstance(jwks, dict) and isinstance(jwks.get("keys"), list) and 1 <= len(jwks["keys"]) <= 32, "invalid MID JWKS")
    kids = set()
    for key in jwks["keys"]:
        require(key.get("kty") == "OKP" and key.get("crv") == "Ed25519" and key.get("alg") == "EdDSA" and identity(key.get("kid")) and "d" not in key and key["kid"] not in kids, "invalid MID signing key")
        require(isinstance(key.get("x"), str) and bool(re.fullmatch(r"[A-Za-z0-9_-]{43}", key["x"])), "invalid MID public key encoding")
        require(len(base64.urlsafe_b64decode(key["x"] + "=")) == 32, "invalid MID public key size")
        kids.add(key["kid"])
    new_pairing = {k: v for k, v in pairing.items() if k != "admin_token_file"}
    new_pairing["owner"] = account
    mid = {
        "app_id": "cloudpiercer-" + secrets.token_hex(16),
        "manifest_revision": 1,
        "mid_origin": "https://cloud-auth.tomzlab.cn",
        "jwks_file": "trusted-mid-jwks.json",
        "app_secret_file": "registration-secret",
        "devices": registry["devices"],
        "consumers": [{"account_id": account, "mid_device_id": terminal, "devices": ids} for terminal in terminals],
    }
    return mid, new_pairing, {"devices": new_devices, "retired": retired}


def lookup_owner(dbpath, username, now):
    # Read exactly the operator-selected MID account and valid registered
    # consumer terminals. Do not read passwords, session secrets, other users,
    # or modify the MID database. Match MID's active-device repository query.
    require(re.fullmatch(r"[A-Za-z0-9._-]{1,100}", username) is not None, "invalid explicit MID login name")
    require(dbpath.is_file() and not dbpath.is_symlink(), "expected MID database file")
    con = sqlite3.connect(dbpath.resolve().as_uri() + "?mode=ro", uri=True, timeout=5)
    try:
        con.execute("PRAGMA query_only = ON")
        con.execute("BEGIN")
        accounts = con.execute(
            "SELECT id FROM accounts WHERE username_normalized = ? AND is_allowed = 1 AND disabled_at IS NULL",
            (username.lower(),),
        ).fetchall()
        require(len(accounts) == 1, "exact enabled MID owner not found")
        account = accounts[0][0]
        terminals = con.execute(
            """SELECT d.id FROM devices d
                 WHERE d.account_id = ? AND d.revoked_at IS NULL
                   AND d.platform IN ('desktop', 'mobile')
                   AND EXISTS (
                     SELECT 1 FROM sessions s WHERE s.account_id = d.account_id
                       AND s.device_id = d.id AND s.revoked_at IS NULL AND s.expires_at > ?
                   )
                 ORDER BY d.id""",
            (account, now),
        ).fetchall()
        require(1 <= len(terminals) <= 64, "no bounded active MID consumer terminal set")
        return {"account_id": account, "device_ids": [row[0] for row in terminals]}
    finally:
        con.close()


def prepare(cfg, stage, backup, owner_lookup=None):
    require(cfg.resolve() == cfg and (cfg / "state").resolve() == cfg / "state", "unexpected config directory link")
    for relative in ("deployment-mode", "registry.json", "pairing.json", "state/bindings.json"):
        path = cfg / relative
        require(path.is_file() and not path.is_symlink(), "unexpected config file type")
    require((cfg / "deployment-mode").read_text().strip() == "standalone", "expected standalone deployment")
    for name in ("mid.json", "registration-secret", "trusted-mid-jwks.json"):
        require(not (cfg / name).exists(), "MID configuration already exists; refuse overwrite")
    registry = read(cfg / "registry.json")
    pairing = read(cfg / "pairing.json")
    bindings = read(cfg / "state/bindings.json")
    if owner_lookup is None:
        auth = Path("/opt/cloud-auth")
        require((auth / ".deployed-sha").read_text().strip() == "1edf13f5a67366244343b7317286a0c98ca97399", "MID deployment revision differs from reviewed production contract")
        owner = lookup_owner(auth / "data/auth.sqlite", (stage / "mid-owner").read_text().strip(), datetime.now(timezone.utc).isoformat(timespec="milliseconds").replace("+00:00", "Z"))
    else:
        owner = owner_lookup()
    print("MID_OWNER_RESOLVED_ACTIVE_TERMINALS", len(owner["device_ids"]))
    jwks = read(stage / "trusted-mid-jwks.json")
    mid, new_pairing, new_bindings = build(registry, pairing, bindings, owner, jwks)
    # Service is stopped. Backup only the files being changed; never copy issuer keys.
    for source, name in ((cfg / "deployment-mode", "old-mode"), (cfg / "pairing.json", "old-pairing.json"), (cfg / "state/bindings.json", "old-bindings.json")):
        atomic(backup / name, source.read_bytes(), 0o600)
    atomic(backup / "new-bindings.json", dump(new_bindings), 0o600)
    atomic(backup / "mid.json", dump(mid), 0o600)
    atomic(backup / "new-pairing.json", dump(new_pairing), 0o600)
    atomic(backup / "registration-secret", (secrets.token_urlsafe(32) + "\n").encode(), 0o600)
    atomic(backup / "trusted-mid-jwks.json", dump(jwks), 0o600)
    print("MID_MIGRATION_PLAN_VALID")


def apply(cfg, backup):
    require((cfg / "state/bindings.json").read_bytes() == (backup / "old-bindings.json").read_bytes(), "binding state changed after plan")
    require((cfg / "pairing.json").read_bytes() == (backup / "old-pairing.json").read_bytes(), "pairing configuration changed after plan")
    require((cfg / "deployment-mode").read_bytes() == (backup / "old-mode").read_bytes(), "deployment mode changed after plan")
    for name in ("mid.json", "registration-secret", "trusted-mid-jwks.json"):
        require(not (cfg / name).exists(), "MID configuration already exists")
    state = (cfg / "state/bindings.json").stat()
    modefile = (cfg / "deployment-mode").stat()
    for name in ("mid.json", "registration-secret", "trusted-mid-jwks.json"):
        atomic(cfg / name, (backup / name).read_bytes(), 0o640, modefile.st_uid, state.st_gid)
    atomic(cfg / "pairing.json", (backup / "new-pairing.json").read_bytes(), 0o640, modefile.st_uid, state.st_gid)
    atomic(cfg / "state/bindings.json", (backup / "new-bindings.json").read_bytes(), 0o600, state.st_uid, state.st_gid)
    atomic(cfg / "deployment-mode", b"mid\n", 0o600, modefile.st_uid, modefile.st_gid)
    print("MID_CONFIG_APPLIED")


def restore(cfg, backup):
    # Never roll back a newly modified retirement/binding ledger.
    statefile = cfg / "state/bindings.json"
    current = statefile.read_bytes()
    old = (backup / "old-bindings.json").read_bytes()
    new = (backup / "new-bindings.json").read_bytes()
    require(current in (old, new), "binding ledger changed after migration; leave service stopped")
    # Validate all new files before touching the ledger or original configuration.
    for name in ("mid.json", "registration-secret", "trusted-mid-jwks.json"):
        p = cfg / name
        if p.exists():
            require(p.read_bytes() == (backup / name).read_bytes(), "MID config changed after migration; refuse removal")
    # REL-011-A may have relocated the newly migrated registration secret.
    # Only remove its canonical copy when it is still the exact migration
    # seed. A rotated secret already fails the equality check above.
    registration = cfg / "registration-secret"
    relocated = cfg / "state/owner/registration-secret"
    if registration.is_symlink():
        require(os.readlink(registration) == "state/owner/registration-secret"
                and relocated.is_file() and not relocated.is_symlink()
                and relocated.read_bytes() == (backup / "registration-secret").read_bytes(),
                "unexpected Owner registration state; refuse rollback")
    if relocated.exists() or relocated.is_symlink():
        require(relocated.is_file() and not relocated.is_symlink()
                and relocated.read_bytes() == (backup / "registration-secret").read_bytes(),
                "unexpected relocated registration secret")
    modefile = (cfg / "deployment-mode").stat()
    state = statefile.stat()
    atomic(statefile, old, 0o600, state.st_uid, state.st_gid)
    atomic(cfg / "pairing.json", (backup / "old-pairing.json").read_bytes(), 0o640, modefile.st_uid, state.st_gid)
    atomic(cfg / "deployment-mode", (backup / "old-mode").read_bytes(), 0o600, modefile.st_uid, modefile.st_gid)
    for name in ("mid.json", "registration-secret", "trusted-mid-jwks.json"):
        p = cfg / name
        if p.exists():
            p.unlink()
    if relocated.exists():
        require(relocated.is_file() and not relocated.is_symlink()
                and relocated.read_bytes() == (backup / "registration-secret").read_bytes(),
                "unexpected relocated registration secret")
        relocated.unlink()
    print("MID_CONFIG_RESTORED")


if __name__ == "__main__":
    p = argparse.ArgumentParser()
    p.add_argument("command", choices=("prepare", "apply", "restore"))
    p.add_argument("cfg", type=Path)
    p.add_argument("stage", type=Path)
    p.add_argument("backup", type=Path)
    a = p.parse_args()
    if a.command == "prepare":
        prepare(a.cfg, a.stage, a.backup)
    elif a.command == "apply":
        apply(a.cfg, a.backup)
    else:
        restore(a.cfg, a.backup)
