#!/bin/sh
set -eu
if ! command -v node >/dev/null 2>&1 || ! node -e 'const [a,b]=process.versions.node.split(".").map(Number);process.exit(a>22||a===22&&b>=12?0:1)'; then
  echo 'Cloudpiercer DC edition requires Node.js >=22.12 with npm. Install from https://nodejs.org/ and reopen the terminal.' >&2
  exit 1
fi
if [ ! -t 1 ] || [ ! -r /dev/tty ]; then echo 'Run the installer in an interactive terminal.' >&2; exit 1; fi
umask 077
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
curl -fsSL https://cloud-piercer.tomzlab.cn/install.cjs -o "$tmp/install.cjs"
node "$tmp/install.cjs" < /dev/tty
