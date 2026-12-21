"""Narrow route migration must preserve the existing site byte-for-byte otherwise."""
import runpy
from pathlib import Path

prepare = runpy.run_path(str(Path(__file__).with_name("prepare-ingress.py")))["prepare"]
old = """cloud-piercer.tomzlab.cn {
    bind 192.0.2.4
    @cloudpiercer path /mcp /device / /pair/verify /auth/login /auth/callback /owner /pair/authorization/revoke /other-existing
    handle @cloudpiercer {
        reverse_proxy 127.0.0.1:18444
    }
    handle {
        respond 404
    }
}
"""
new = prepare(old)
previous = old.replace("/other-existing\n", "/other-existing /install.sh /install.ps1 /install.cjs /download /connect /self-host /pair/connection /pair/authorizations /pair/settings /pair/pat/create /pair/pat/replace /pair/authorization/list /brand/cloudpiercer/copy.js /brand/cloudpiercer/mira-organization.png /brand/cloudpiercer/favicon.svg /brand/cloudpiercer/favicon.ico /brand/cloudpiercer/apple-touch-icon.png /brand/cloudpiercer/site.webmanifest /brand/cloudpiercer/icon-192.png\n")
device_routes = (
    "/device/channels.json /device/install.sh /device/install.ps1 "
    "/device/classic/install.sh /device/classic/install.ps1 "
    "/device/native/install.sh /device/native/install.ps1"
)
expected = previous.replace("icon-192.png\n", f"icon-192.png {device_routes}\n")
installed = expected
previous_release = installed.replace("/device/native/install.ps1\n", "/device/native/install.ps1 /go /api\n")
expected = previous_release.replace("/go /api\n", "/go /api /pair/rename\n")
assert prepare(previous_release) == expected
assert prepare(installed) == expected
assert prepare(previous) == expected
assert new == expected
assert prepare(new) == new
for invalid in [old.replace("18444", "18445"), old.replace(" /owner ", " "),
                old.replace(" /other-existing", " /*"), old + "\nother.example {}\n",
                old.replace("respond 404", "respond 200")]:
    try:
        prepare(invalid)
    except ValueError:
        continue
    raise AssertionError("accepted unexpected ingress configuration")
print("INGRESS_EXACT_ROUTE_MIGRATION_OK")
