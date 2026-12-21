"""Isolated account-owned MID configuration; no production credentials or MID calls.
Tests actual DCR persistence through container recreation, and Owner state,
loopback/public Host constraints and the image's read-only configuration mount.
"""
import argparse
import base64
import hashlib
import http.client
import json
import os
from pathlib import Path
import secrets
import socket
import subprocess
import tempfile
import time
from urllib.parse import urlencode

ROOT = Path(__file__).resolve().parents[1]
HOST = "piercer.example"
ORIGIN = "https://" + HOST


def run(*args, **kw):
    return subprocess.run(args, check=True, **kw)


def quiet(*args, **kw):
    return run(*args, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, **kw)


def random_port():
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        return sock.getsockname()[1]


def b64(raw):
    return base64.urlsafe_b64encode(raw).decode().rstrip("=")


def fixture(cfg):
    state = cfg / "state"
    state.mkdir(mode=0o700)
    (state / "owner").mkdir(mode=0o700)
    # Disposable offline root key lives outside the mounted server directory.
    with tempfile.TemporaryDirectory() as ca:
        ca = Path(ca)
        root_key = ca / "root.key"
        quiet("openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes",
              "-keyout", str(root_key), "-out", str(cfg/"ca.pem"), "-days", "1",
              "-subj", "/CN=Cloudpiercer Test Root", "-addext",
              "basicConstraints=critical,CA:TRUE", "-addext",
              "keyUsage=critical,keyCertSign,cRLSign")
        for name, extensions in [
            ("server", "basicConstraints=critical,CA:FALSE\nextendedKeyUsage=serverAuth\nsubjectAltName=DNS:piercer.example,IP:127.0.0.1\n"),
            ("issuer", "basicConstraints=critical,CA:TRUE,pathlen:0\nkeyUsage=critical,keyCertSign,cRLSign\nextendedKeyUsage=clientAuth\n"),
        ]:
            ext = ca / "ext"
            ext.write_text(extensions)
            csr = ca / "request.pem"
            quiet("openssl", "req", "-new", "-newkey", "rsa:2048", "-nodes",
                  "-keyout", str(cfg/(name+".key")), "-out", str(csr),
                  "-subj", "/CN="+name)
            quiet("openssl", "x509", "-req", "-in", str(csr), "-CA", str(cfg/"ca.pem"),
                  "-CAkey", str(root_key), "-CAcreateserial", "-out", str(cfg/(name+".pem")),
                  "-days", "1", "-extfile", str(ext))
    (cfg/"ca.srl").unlink(missing_ok=True)
    (state/"bindings.json").write_text('{"devices":[],"retired":[]}\n')
    (state/"owner"/"registration-secret").write_text(b64(secrets.token_bytes(32))+"\n")
    (cfg/"registration-secret").symlink_to("state/owner/registration-secret")
    # An actual Ed25519 public key, never used to mint production credentials.
    key = subprocess.check_output(["openssl", "genpkey", "-algorithm", "ED25519"])
    der = subprocess.check_output(["openssl", "pkey", "-pubout", "-outform", "DER"], input=key)
    (cfg/"jwks.json").write_text(json.dumps({"keys":[{"kty":"OKP","crv":"Ed25519","use":"sig",
        "alg":"EdDSA","kid":"fixture","x":b64(der[-32:])}]}))
    (cfg/"mid.json").write_text(json.dumps({"app_id":"fixture-cloudpiercer","jwks_file":"jwks.json",
        "app_secret_file":"registration-secret","mid_origin":"https://mid.example",
        "manifest_revision":1,"account_owned_devices":True}))
    (cfg/"pairing.json").write_text(json.dumps({"issuer_cert":str(cfg/"issuer.pem"),
                                                "issuer_key":str(cfg/"issuer.key")}))
    for path in cfg.rglob("*"):
        if path.is_file() and not path.is_symlink():
            path.chmod(0o600)


def request(port, method, path, body=None, host=HOST):
    conn = http.client.HTTPConnection("127.0.0.1", port, timeout=3)
    try:
        headers = {"Host":host}
        if body is not None:
            headers["Content-Type"] = "application/json"
        conn.request(method, path, body=body, headers=headers)
        res = conn.getresponse()
        return res.status, res.read(), res.getheader("Location")
    finally:
        conn.close()


def ready(port):
    for _ in range(30):
        try:
            status, _, _ = request(port, "GET", "/mcp")
            if status == 401:
                return
        except OSError:
            pass
        time.sleep(1)
    raise RuntimeError("server did not reach authenticated ingress")


def test(args, local=False):
    with tempfile.TemporaryDirectory(prefix="cloudpiercer-image-") as d:
        cfg = Path(d).resolve()
        if local:
            base = cfg / "community"
            init = ["bash", str(ROOT / "scripts/init-community.sh"), HOST, str(base),
                    "ghcr.io/uichat-mira/cloudpiercer@sha256:" + "a" * 64]
            run(*init)
            settings = dict(line.split("=", 1) for line in (base / "operator.env").read_text().splitlines())
            cfg = base / "config"
            assert settings["CP_CONFIG_DIR"] == str(cfg)
            assert settings["CP_PUBLIC_HOST"] == HOST
            assert not (cfg / "root.key").exists()
            assert (base / "root.key").stat().st_mode & 0o077 == 0
        else:
            fixture(cfg)
        port, work = random_port(), random_port()
        while port == work:
            work = random_port()
        env = dict(os.environ, CP_IMAGE=args.image or "native-fixture",
                   CP_UID=str(os.getuid()), CP_GID=str(os.getgid()),
                   CP_CONFIG_DIR=str(cfg), CP_PUBLIC_HOST=HOST,
                   CP_HTTP_PORT=str(port), CP_WORK_PORT=str(work),
                   CP_AUTH_FLAG="-mid-config", CP_AUTH_FILE="mid.json")
        if local:
            # Use the actual CI image, never the placeholder digest in the fixture.
            settings.pop("CP_IMAGE")
            env.update(settings)
        assert os.getuid() != 0, "fixture requires nonroot user"
        compose = ["docker","compose","-p","cp-image-"+secrets.token_hex(5),
                   "-f",str(ROOT/"deploy/compose.yml")]
        process = None

        def start():
            nonlocal process
            if args.binary:
                process = subprocess.Popen([args.binary,"server","-https-proxy","-public-host",HOST,
                    "-work",f"127.0.0.1:{work}","-http",f"127.0.0.1:{port}",
                    "-cert","server.pem","-key","server.key","-ca","ca.pem",
                    env["CP_AUTH_FLAG"],env["CP_AUTH_FILE"],"-device-bindings","state/bindings.json",
                    "-pair-config","pairing.json","-owner-dir","state/owner"], cwd=cfg)
            else:
                run(*compose,"up","-d","--no-build","--pull","never",env=env)
                cid = subprocess.check_output([*compose,"ps","-q","server"],env=env,text=True).strip()
                info = json.loads(subprocess.check_output(["docker","inspect",cid]))[0]
                assert info["Config"]["User"] == f"{os.getuid()}:{os.getgid()}"
                assert info["HostConfig"]["ReadonlyRootfs"] and not info["HostConfig"]["Privileged"]
                mounts = {m["Destination"]:m["RW"] for m in info["Mounts"]}
                assert mounts[str(cfg)] is False and mounts[str(cfg/"state")] is True
            ready(port)

        def stop():
            nonlocal process
            if args.binary:
                if process:
                    process.terminate()
                    process.wait(timeout=15)
                    process = None
            else:
                run(*compose,"down","--timeout","15",env=env)

        def authorize(client):
            q = urlencode({"client_id":client,"redirect_uri":"https://client.example/callback",
                "response_type":"code","state":"fixture","code_challenge_method":"S256",
                "code_challenge":b64(hashlib.sha256(b"fixture").digest()),
                "resource":ORIGIN+"/mcp","scope":"cloudpiercer.access"})
            status, _, location = request(port,"GET","/authorize?"+q)
            assert status == 303 and location.startswith("https://mid.example/v1/oauth/authorize?")

        try:
            start()
            assert request(port,"GET","/mcp",host="wrong.example")[0] == 403
            if local:
                for attempt in range(2):
                    assert request(port,"GET","/.well-known/mira-application")[0]==404
                    code,data,_=request(port,"GET","/pair/verify")
                    assert code==200 and b'action="/auth/local"' in data and b'Mira ID' not in data
                    users=cfg/"state/owner/users.json"
                    assert json.loads(users.read_bytes())["Registration"] is False
                    if attempt==0:
                        bootstrap=(cfg/"state/owner/owner-bootstrap").read_bytes()
                        stop()
                        before = {p: p.read_bytes() for p in base.rglob("*") if p.is_file()}
                        assert subprocess.run(init, stderr=subprocess.DEVNULL).returncode != 0
                        assert all(p.read_bytes() == data for p, data in before.items())
                        start()
                assert bootstrap==(cfg/"state/owner/owner-bootstrap").read_bytes()
                print("LOCAL_RECREATE_OK: no MID configuration, same owner and local login")
                return
            for route in ("/pair/verify", "/pair/connection", "/pair/authorizations"):
                code, _, location = request(port,"GET",route)
                assert code == 303 and location.startswith("https://mid.example/v1/oauth/authorize?"), route
            code, data, _ = request(port,"GET","/download")
            assert code == 200 and b"https://github.com/uichat-mira/cloudpiercer/releases" in data
            assert b"actions/workflows/ci.yml" not in data
            for route in ("/connect", "/self-host"):
                code, data, _ = request(port,"GET",route)
                assert code == 200 and b'href="/pair/verify"' in data, route
            assert request(port,"GET","/auth/login")[::2] == (303, "/pair/verify")
            for route in ("/", "/owner"):
                code, data, _ = request(port,"GET",route)
                assert code == 200 and b'href="/pair/verify"' in data, route
            print("SERVER_UI_ROUTES_OK")
            status, data, _ = request(port,"GET","/.well-known/mira-application")
            assert status == 200 and json.loads(data)["appId"] == "fixture-cloudpiercer"
            status, data, _ = request(port,"POST","/register",json.dumps({
                "redirect_uris":["https://client.example/callback"],
                "token_endpoint_auth_method":"none","client_name":"Container fixture"}))
            assert status == 201
            client = json.loads(data)["client_id"]
            authorize(client)
            state = cfg/"state"
            paths = [state/"owner/owner-bootstrap",state/"owner/registration-secret",
                     state/"bindings.json",state/"oauth-clients.json",state/"oauth-grants.key"]
            hashes = {p:hashlib.sha256(p.read_bytes()).digest() for p in paths}
            stop()
            start()
            authorize(client)
            assert all(hashlib.sha256(p.read_bytes()).digest() == digest for p,digest in hashes.items())
            print("SERVER_RECREATE_OK: same MID identity, private Owner state and DCR across recreation")
        except Exception:
            if not args.binary:
                subprocess.run([*compose,"logs","--tail","80"],env=env,check=False)
            raise
        finally:
            stop()


if __name__ == "__main__":
    p = argparse.ArgumentParser()
    group = p.add_mutually_exclusive_group(required=True)
    group.add_argument("--image")
    group.add_argument("--binary", help="native fixture preflight only; not container evidence")
    args = p.parse_args()
    test(args)
    test(args, local=True)
