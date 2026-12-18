"""Extend only the existing dedicated hosted Cloudpiercer exact-path matcher."""
import ipaddress
from pathlib import Path
import re
import sys

NEW_ROUTES = ("/install.sh", "/install.ps1", "/install.cjs", "/download", "/connect", "/self-host", "/pair/connection", "/pair/authorizations", "/pair/settings", "/pair/pat/create", "/pair/pat/replace", "/pair/authorization/list", "/brand/cloudpiercer/copy.js", "/brand/cloudpiercer/mira-organization.png", "/brand/cloudpiercer/favicon.svg", "/brand/cloudpiercer/favicon.ico", "/brand/cloudpiercer/apple-touch-icon.png", "/brand/cloudpiercer/site.webmanifest", "/brand/cloudpiercer/icon-192.png",
              "/device/channels.json", "/device/install.sh", "/device/install.ps1",
              "/device/classic/install.sh", "/device/classic/install.ps1",
              "/device/native/install.sh", "/device/native/install.ps1", "/go", "/api", "/pair/rename")
BASE_ROUTES = {"/", "/mcp", "/device", "/pair/verify", "/auth/login",
               "/auth/callback", "/owner", "/pair/authorization/revoke"}


def prepare(source):
    # Recognize the dedicated site installed by the preceding release workflow.
    # Refuse an independently modified site rather than rewrite unknown config.
    match = re.fullmatch(
        r"cloud-piercer\.tomzlab\.cn[ \t]*\{\s*"
        r"bind[ \t]+([0-9.]+)\s*"
        r"@cloudpiercer[ \t]+path[ \t]+(/[A-Za-z0-9./_-]*(?:[ \t]+/[A-Za-z0-9./_-]*)*)[ \t]*\n"
        r"\s*handle[ \t]+@cloudpiercer[ \t]*\{\s*"
        r"reverse_proxy[ \t]+127\.0\.0\.1:18444\s*\}\s*"
        r"handle[ \t]*\{\s*respond[ \t]+404\s*\}\s*\}\s*", source)
    if not match:
        raise ValueError("Unexpected dedicated Caddy site; manual review required")
    ipaddress.IPv4Address(match.group(1))
    routes = match.group(2).split()
    if len(set(routes)) != len(routes) or not BASE_ROUTES.issubset(routes):
        raise ValueError("Unexpected existing route allowlist")
    extra = [route for route in NEW_ROUTES if route not in routes]
    if not extra:
        return source
    return source[:match.end(2)] + " " + " ".join(extra) + source[match.end(2):]


if __name__ == "__main__":
    if len(sys.argv) != 3:
        raise SystemExit("usage: prepare-ingress.py existing-site candidate-site")
    Path(sys.argv[2]).write_text(prepare(Path(sys.argv[1]).read_text()))
