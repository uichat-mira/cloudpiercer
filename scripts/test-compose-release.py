"""Actual Compose update failure and rollback, with a disposable local registry.
The deliberately unstartable image never leaves the CI runner.
"""
import hashlib
import importlib.util
import json
import os
from pathlib import Path
import secrets
import shutil
import subprocess
import sys
import tempfile
import time

ROOT = Path(__file__).resolve().parents[1]
spec = importlib.util.spec_from_file_location("fixture", ROOT/"scripts/test-server-image.py")
fixture = importlib.util.module_from_spec(spec)
spec.loader.exec_module(fixture)


def run(*args, **kw):
    return subprocess.run(args, check=True, **kw)


def main(good):
    with tempfile.TemporaryDirectory(prefix="cp-release-") as tmp:
        d = Path(tmp).resolve()
        cfg = d/"config"
        cfg.mkdir(mode=0o700)
        fixture.fixture(cfg)
        project = "cp-release-"+secrets.token_hex(5)
        port, work = fixture.random_port(), fixture.random_port()
        while port == work:
            work = fixture.random_port()
        shutil.copyfile(ROOT/"deploy/compose.yml",d/"compose.yml")
        (d/"operator.env").write_text("\n".join([
            "CP_UID="+str(os.getuid()),"CP_GID="+str(os.getgid()),"CP_CONFIG_DIR="+str(cfg),
            "CP_PUBLIC_HOST="+fixture.HOST,"CP_HTTP_PORT="+str(port),"CP_WORK_PORT="+str(work),
            "CP_AUTH_FLAG=-mid-config","CP_AUTH_FILE=mid.json",""]))
        compose = ["docker","compose","-p",project,"--env-file",str(d/"operator.env"),
                   "-f",str(d/"compose.yml")]
        release = [str(ROOT/"scripts/compose-release.sh"),"activate",str(d),project]
        registry = None
        bad = None
        try:
            run(*release,good)
            status, data, _ = fixture.request(port,"POST","/register",json.dumps({
                "redirect_uris":["https://client.example/callback"],
                "token_endpoint_auth_method":"none","client_name":"Rollback fixture"}))
            assert status == 201
            client = json.loads(data)["client_id"]
            state = cfg/"state"
            files = [state/"owner/owner-bootstrap",state/"owner/registration-secret",
                     state/"bindings.json",state/"oauth-clients.json",state/"oauth-grants.key"]
            hashes = {p:hashlib.sha256(p.read_bytes()).digest() for p in files}
            # A candidate-only contract must not be required of the previous
            # runtime or its recovery. The real transaction runs against the
            # verified image; deliberately fail its candidate-specific hook.
            hook = d/"phase-check.sh"
            phases = d/"phases"
            hook.write_text(
                '#!/usr/bin/env bash\n'
                'set -eu\n'
                'printf "%s\\n" "$2" >> "$1"\n'
                'test "$2" = baseline\n'
            )
            hook.chmod(0o700)
            result = subprocess.run([*release, good], stdout=subprocess.PIPE,
                                    stderr=subprocess.STDOUT, text=True,
                                    env=dict(os.environ, CP_RELEASE_CHECK=str(hook),
                                             CP_RELEASE_CONFIG=str(phases)))
            print(result.stdout)
            assert result.returncode != 0 and "ROLLBACK_OK" in result.stdout
            assert phases.read_text().splitlines() == ["baseline", "candidate", "baseline"]
            assert (d/"current-image").read_text().strip() == good
            assert all(hashlib.sha256(p.read_bytes()).digest() == digest for p,digest in hashes.items())
            print("CANDIDATE_CONTRACT_ROLLBACK_OK")
            # Registry is fixture-only and never reachable outside loopback.
            registry = subprocess.check_output(["docker","run","-d","--rm","-p",
                "127.0.0.1::5000","registry:2.8.3"],text=True).strip()
            endpoint = subprocess.check_output(["docker","port",registry,"5000/tcp"],text=True).strip()
            tag = endpoint+"/bad:fixture"
            context=d/"bad"
            context.mkdir()
            (context/"Dockerfile").write_text('FROM scratch\nENTRYPOINT ["/nonexistent"]\n')
            run("docker","build","-t",tag,str(context))
            for i in range(10):
                push=subprocess.run(["docker","push",tag],stdout=subprocess.PIPE,
                                    stderr=subprocess.STDOUT,text=True)
                if push.returncode == 0:
                    break
                time.sleep(1)
            assert push.returncode == 0, push.stdout
            import re
            digest=re.search(r"digest: (sha256:[0-9a-f]{64})",push.stdout).group(1)
            bad=endpoint+"/bad@"+digest
            result=subprocess.run([*release,bad],stdout=subprocess.PIPE,
                                  stderr=subprocess.STDOUT,text=True)
            print(result.stdout)
            assert result.returncode != 0 and "ROLLBACK_OK" in result.stdout
            assert (d/"current-image").read_text().strip()==good
            assert all(hashlib.sha256(p.read_bytes()).digest()==digest for p,digest in hashes.items())
            # Verify the restored server still recognizes the registered client.
            from urllib.parse import urlencode
            q=urlencode({"client_id":client,"redirect_uri":"https://client.example/callback",
                "response_type":"code","state":"fixture","code_challenge_method":"S256",
                "code_challenge":fixture.b64(hashlib.sha256(b"fixture").digest()),
                "resource":fixture.ORIGIN+"/mcp","scope":"cloudpiercer.access"})
            status, _, location=fixture.request(port,"GET","/authorize?"+q)
            assert status==303 and location.startswith("https://mid.example/v1/oauth/authorize?")
            print("COMPOSE_FAILURE_ROLLBACK_OK: previous digest and DCR retained")
        finally:
            subprocess.run([*compose,"down","--timeout","15"],
                           env=dict(os.environ,CP_IMAGE=good),check=False)
            if registry:
                subprocess.run(["docker","stop",registry],check=False)


if __name__=="__main__":
    main(sys.argv[1])
