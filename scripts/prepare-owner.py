"""Prepare the private Owner directory on the existing pinned deployment host.

The legacy registration-secret pathname remains an alias to the one mutable
secret, so a binary rollback still reads the current value, never an old key.
"""
import os
import stat
import json
import sys
import base64
import tempfile
from pathlib import Path

ALIAS = "state/owner/registration-secret"


def require(ok, message):
    if not ok:
        raise RuntimeError(message)


def private_dir(path, uid, gid):
    if not path.exists():
        path.mkdir(mode=0o700)
        os.chown(path, uid, gid, follow_symlinks=False)
    info = path.lstat()
    require(stat.S_ISDIR(info.st_mode) and info.st_uid == uid
            and info.st_gid == gid and stat.S_IMODE(info.st_mode) == 0o700,
            "Owner directory must be private and service-owned")


def regular(path):
    info = path.lstat()
    require(stat.S_ISREG(info.st_mode) and info.st_size <= 256,
            "invalid registration file")
    return info


def sync_dir(path):
    fd = os.open(path, os.O_RDONLY | os.O_DIRECTORY)
    try:
        os.fsync(fd)
    finally:
        os.close(fd)


def prepare(cfg, uid, gid, hosted):
    state = cfg / "state"
    info = state.lstat()
    require(stat.S_ISDIR(info.st_mode), "invalid state directory")
    destdir = state / "owner"
    private_dir(destdir, uid, gid)
    if not hosted:
        return
    config = json.loads((cfg / "mid.json").read_text())
    require(config["app_secret_file"] == "registration-secret",
            "unexpected registration secret location; explicit migration required")
    src = cfg / "registration-secret"
    dest = cfg / ALIAS
    if src.is_symlink():
        require(os.readlink(src) == ALIAS, "unexpected registration secret alias")
        info = regular(dest)
        require(info.st_uid == uid and info.st_gid == gid
                and stat.S_IMODE(info.st_mode) == 0o600, "invalid private registration file")
        return
    regular(src)
    raw = src.read_bytes()
    token = raw.strip()
    require(len(token) == 43 and base64.urlsafe_b64encode(
        base64.urlsafe_b64decode(token+b"=")).rstrip(b"=") == token,
        "invalid registration secret")
    if dest.exists() or dest.is_symlink():
        info = regular(dest)
        require(info.st_uid == uid and info.st_gid == gid
                and stat.S_IMODE(info.st_mode) == 0o600 and dest.read_bytes() == raw,
                "conflicting registration file; refuse overwrite")
    else:
        fd, temp = tempfile.mkstemp(prefix=".registration-", dir=destdir)
        try:
            with os.fdopen(fd, "wb") as f:
                os.fchown(f.fileno(), uid, gid)
                os.fchmod(f.fileno(), 0o600)
                f.write(raw)
                f.flush()
                os.fsync(f.fileno())
            os.replace(temp, dest)
            sync_dir(destdir)
        finally:
            if os.path.exists(temp):
                os.unlink(temp)
    # Atomic alias switch. If interrupted before this, identical destination
    # content makes the operation safely repeatable.
    alias_dir = Path(tempfile.mkdtemp(prefix=".owner-alias-", dir=cfg))
    try:
        link = alias_dir / "link"
        link.symlink_to(ALIAS)
        os.replace(link, src)
        sync_dir(cfg)
    finally:
        alias_dir.rmdir()


if __name__ == "__main__":
    import pwd
    cfg, user, mode = Path(sys.argv[1]), sys.argv[2], sys.argv[3]
    who = pwd.getpwnam(user)
    prepare(cfg, who.pw_uid, who.pw_gid, mode == "mid")
    print("OWNER_PRIVATE_STATE_READY")
