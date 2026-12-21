#!/usr/bin/env bash
# Exercise the real transaction with a simulated user scheduler and ingress.
set -euo pipefail
repo=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
export HOME=$tmp
mkdir -p "$tmp/bin" "$tmp/.config/systemd/user" "$tmp/cloudpiercer-ce/instance/state"
export PATH="$tmp/bin:$PATH"
cd "$HOME/cloudpiercer-ce"
unit=$HOME/.config/systemd/user/cloudpiercer-ce.service
echo 'ExecStart=%h/cloudpiercer-ce/cloudpiercer-f2cdce0 server -identity local -https-proxy -public-host cpe.tomzlab.cn -work 127.0.0.1:28443' > "$unit"
echo old > cloudpiercer-f2cdce0
echo original >instance/state/ledger
echo "$PWD/cloudpiercer-f2cdce0" >active
cat > "$tmp/bin/systemctl" <<'MOCK'
#!/bin/bash
set -eu
unit=$HOME/.config/systemd/user/cloudpiercer-ce.service
case "$2" in
  show)
    case "$4" in
      MainPID) echo 77 ;;
      FragmentPath) echo "$unit" ;;
      DropInPaths) : ;;
      *) exit 1 ;;
    esac ;;
  stop) rm -f active ;;
  start)
    sed -E "s|^ExecStart=%h([^ ]+) .*|$HOME\\1|" "$unit" >active
    if grep -qx broken "$(cat active)"; then echo revoked >instance/state/ledger; fi ;;
  daemon-reload|is-enabled) : ;;
  *) exit 1 ;;
esac
MOCK
cat > "$tmp/bin/curl" <<'MOCK'
#!/bin/bash
set -eu
case "${!#}" in
  */pair/verify) echo 'action="/auth/local"' ;;
  */mcp) echo 401 ;;
  */mira-application) echo 404 ;;
  */install.*) grep -qx good "$(cat active)" && echo "login -server 'https://cpe.tomzlab.cn'" ;;
  *) exit 1 ;;
esac
MOCK
printf '#!/bin/bash\necho miraops\n' > "$tmp/bin/id"
printf '#!/bin/bash\ncat active\n' > "$tmp/bin/readlink"
printf '#!/bin/bash\nexit 0\n' > "$tmp/bin/sleep"
chmod +x "$tmp/bin/"*
deploy() {
  local stage
  stage=$(mktemp -d .stage.XXXXXXXX)
  echo "$1" > "$stage/cloudpiercer"
  printf '%040d\n' "$2" > "$stage/revision"
  printf 'ghcr.io/uichat-mira/cloudpiercer@sha256:%064d\n' "$2" > "$stage/candidate-ref"
  (cd "$stage" && sha256sum cloudpiercer > SHA256SUMS)
  bash "$repo/scripts/deploy-community.sh" "$stage"
}
deploy good 1
grep -qx good "$(cat active)"
cp "$unit" first
deploy good 1 | grep CE_ALREADY_ACTIVE
if deploy broken 2 > failure.log 2>&1; then exit 1; fi
grep CE_ROLLBACK_OK failure.log
cmp first "$unit"
grep -qx good "$(cat active)"
grep -qx revoked instance/state/ledger
for backup in backups/*/instance.tar; do
  tar -xOf "$backup" instance/state/ledger | grep -qx original
done
echo CE_TRANSACTION_TEST_OK
