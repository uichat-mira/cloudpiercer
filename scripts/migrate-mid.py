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

# REL-010-B: convert the verified interim MID installation into an account-owned
# ledger. The operator explicitly confirms any previously unowned device; a
# consumer grant alone is not proof of ownership. Never transfer a bound owner.
def build_owned(mid_cfg, pairing, bindings, confirmed_owners):
    required = {"app_id", "manifest_revision", "mid_origin", "jwks_file", "app_secret_file", "devices", "consumers"}
    require(required <= set(mid_cfg) <= required | {"external_consumers"}, "unexpected interim MID config")
    require(not mid_cfg.get("external_consumers"), "third-party grants require separate migration")
    require(set(pairing) == {"owner", "slots", "issuer_cert", "issuer_key"}, "unexpected interim pairing config")
    require(set(bindings) == {"devices", "retired"}, "missing authoritative binding ledger")
    require(isinstance(confirmed_owners, dict), "explicit unowned-device mapping required")
    initial = mid_cfg["devices"]
    require(isinstance(initial, list) and all(set(v) == {"id", "pin"} and pin(v["pin"]) for v in initial), "invalid configured devices")
    ids = {v["id"] for v in initial}
    require(len(ids) == len(initial) and all(isinstance(i, str) and re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9_-]{0,63}", i) for i in ids), "invalid device IDs")
    entries = bindings["devices"]
    require(isinstance(entries, list) and all(set(v) in ({"id", "pin"}, {"id", "pin", "owner"}) and pin(v["pin"]) for v in entries), "invalid binding entries")
    require(len(entries) == len(ids) and {v["id"] for v in entries} == ids, "binding inventory differs")
    require(identity(pairing["owner"]) and len(set(pairing["slots"])) == len(pairing["slots"]) and set(pairing["slots"]) <= ids, "invalid managed owner or slots")
    retired = bindings["retired"]
    require(isinstance(retired, list) and all(set(x) == {"id", "pin"} and x["id"] in ids and pin(x["pin"]) and x["pin"] for x in retired), "invalid retirement ledger")
    denied = {x["pin"] for x in retired}
    require(len(denied) == len(retired), "duplicate retired credential")
    active = set()
    unowned = {v["id"] for v in entries if not v.get("owner")}
    require(set(confirmed_owners) == unowned and all(identity(a) for a in confirmed_owners.values()), "confirm exactly the previously unowned device IDs")
    new_devices = []
    owners = {}
    for v in entries:
        if v["pin"]:
            require(v["pin"] not in active and v["pin"] not in denied, "duplicate or retired active pin")
            active.add(v["pin"])
        old = v.get("owner")
        if v["id"] in pairing["slots"]:
            require(old == pairing["owner"], "managed owner differs from pairing configuration")
        owner = old or confirmed_owners[v["id"]]
        require(identity(owner), "invalid owner")
        new_devices.append({**v, "owner": owner})
        owners[v["id"]] = owner
    # Existing account-level resource sets must exactly match owned IDs;
    # changing which verified terminal may consume them is intentional.
    # Shared/cross-account or absent grants must be reconciled explicitly.
    grants = {}
    terminals = set()
    for c in mid_cfg["consumers"]:
        require(set(c) == {"account_id", "mid_device_id", "devices"} and identity(c["account_id"]) and identity(c["mid_device_id"]), "invalid interim consumer grant")
        terminal = (c["account_id"], c["mid_device_id"])
        require(terminal not in terminals, "duplicate consumer grant")
        terminals.add(terminal)
        require(isinstance(c["devices"], list) and len(c["devices"]) > 0 and len(set(c["devices"])) == len(c["devices"]) and set(c["devices"]) <= ids, "invalid grant device set")
        grants.setdefault(c["account_id"], set()).update(c["devices"])
    wanted = {}
    for id, owner in owners.items():
        wanted.setdefault(owner, set()).add(id)
    require(grants == wanted, "existing account-level grant sets differ from confirmed ownership")
    new_mid = {k: v for k, v in mid_cfg.items() if k not in {"devices", "consumers", "external_consumers"}}
    new_mid["account_owned_devices"] = True
    new_pairing = {k: pairing[k] for k in ("issuer_cert", "issuer_key")}
    return new_mid, new_pairing, {"devices": new_devices, "retired": retired}


OWNED_FILES = ("mid.json", "pairing.json", "state/bindings.json")


def owned_files(cfg):
    require(cfg.resolve() == cfg and (cfg / "state").resolve() == cfg / "state", "unexpected config directory link")
    require((cfg / "deployment-mode").read_text().strip() == "mid", "expected existing MID deployment")
    paths = [cfg / name for name in OWNED_FILES]
    require(all(p.is_file() and not p.is_symlink() for p in paths), "unexpected configuration file type")
    return paths


def prepare_owned(cfg, stage, backup):
    paths = owned_files(cfg)
    require(backup.is_dir() and not any(backup.iterdir()), "new empty migration backup required")
    old = [p.read_bytes() for p in paths]
    plan = build_owned(*(json.loads(b) for b in old), read(stage / "owned-device-owners.json"))
    for i, (before, after) in enumerate(zip(old, plan)):
        atomic(backup / f"owned-old-{i}.json", before, 0o600)
        atomic(backup / f"owned-new-{i}.json", dump(after), 0o600)
    print("ACCOUNT_OWNED_MIGRATION_PLAN_VALID")


def switch_owned(cfg, backup, restore=False):
    paths = owned_files(cfg)
    before = [(backup / f"owned-old-{i}.json").read_bytes() for i in range(len(paths))]
    after = [(backup / f"owned-new-{i}.json").read_bytes() for i in range(len(paths))]
    current = [p.read_bytes() for p in paths]
    if restore:
        require(all(c in (a, b) for c, a, b in zip(current, before, after)), "configuration or ledger changed after migration; refuse rollback")
    else:
        require(current == before, "configuration or ledger changed after plan")
    # The caller must stop the service and retain this backup. Each replacement
    # is atomic; restore can recover an interrupted apply, but never a ledger
    # modified by a running owned-mode service.
    for p, content in zip(paths, before if restore else after):
        info = p.stat()
        atomic(p, content, info.st_mode & 0o777, info.st_uid, info.st_gid)
    print("ACCOUNT_OWNED_CONFIG_RESTORED" if restore else "ACCOUNT_OWNED_CONFIG_APPLIED")


if __name__ == "__main__":
    p = argparse.ArgumentParser()
    p.add_argument("command", choices=("prepare", "apply", "restore", "prepare-owned", "apply-owned", "restore-owned"))
    p.add_argument("cfg", type=Path)
    p.add_argument("stage", type=Path)
    p.add_argument("backup", type=Path)
    a = p.parse_args()
    if a.command == "prepare":
        prepare(a.cfg, a.stage, a.backup)
    elif a.command == "apply":
        apply(a.cfg, a.backup)
    elif a.command == "restore":
        restore(a.cfg, a.backup)
    elif a.command == "prepare-owned":
        prepare_owned(a.cfg, a.stage, a.backup)
    else:
        switch_owned(a.cfg, a.backup, restore=a.command == "restore-owned")
