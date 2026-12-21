#!/usr/bin/env bash
# Community runs the Linux binary extracted from the same OCI digest as hosted.
set -Eeuo pipefail
umask 077
origin=https://cpe.tomzlab.cn
smoke() {
  local phase=$1
  local -a get=(curl -fsS --max-time 10 --noproxy '*')
  "${get[@]}" "$origin/pair/verify" | grep -F 'action="/auth/local"' >/dev/null || return 1
  [[ $(curl -sS --max-time 10 -o /dev/null -w '%{http_code}' "$origin/mcp") == 401 ]] || return 1
  [[ $(curl -sS --max-time 10 -o /dev/null -w '%{http_code}' "$origin/.well-known/mira-application") == 404 ]] || return 1
  if [[ "$phase" == candidate ]]; then
    for ext in sh ps1; do
      "${get[@]}" "$origin/install.$ext" | grep -F "login -server '$origin'" >/dev/null || return 1
    done
  fi
}
if [[ "${1:-}" == --smoke ]]; then
  smoke candidate
  echo CE_PUBLIC_HTTPS_OK
  exit 0
fi

[[ $(id -un) == miraops ]]
XDG_RUNTIME_DIR=/run/user/$(id -u)
export XDG_RUNTIME_DIR
cd "$HOME/cloudpiercer-ce"
stage=${1:?release staging directory}
[[ "$stage" =~ ^\.stage\.[[:alnum:]]{8}$ ]]
exec 9>release.lock
flock -n 9
sha=$(cat "$stage/revision")
ref=$(cat "$stage/candidate-ref")
[[ "$sha" =~ ^[a-f0-9]{40}$ && "$ref" =~ ^ghcr\.io/uichat-mira/cloudpiercer@sha256:[a-f0-9]{64}$ ]]
(cd "$stage" && sha256sum -c SHA256SUMS)
unit=cloudpiercer-ce.service
file="$HOME/.config/systemd/user/$unit"
ctl() { systemctl --user "$@"; }
active_binary() {
  local pid
  pid=$(ctl show -p MainPID --value "$unit")
  [[ "$pid" =~ ^[1-9][0-9]*$ ]] && readlink "/proc/$pid/exe"
}
[[ $(ctl show -p FragmentPath --value "$unit") == "$file" ]]
[[ -z $(ctl show -p DropInPaths --value "$unit") ]]
ctl is-enabled --quiet "$unit"
previous=$(active_binary)
[[ "$previous" == "$PWD/cloudpiercer-f2cdce0" || "$previous" == "$PWD/releases/"*/cloudpiercer ]]
grep -F ' server -identity local -https-proxy -public-host cpe.tomzlab.cn ' "$file" >/dev/null
smoke baseline

mkdir -p releases backups
release="releases/${ref##*:}"
if [[ -d "$release" ]]; then
  for f in cloudpiercer candidate-ref revision; do cmp "$stage/$f" "$release/$f"; done
  rm -r "$stage"
else
  chmod 700 "$stage/cloudpiercer"
  mv "$stage" "$release"
fi
if [[ "$previous" == "$PWD/$release/cloudpiercer" ]]; then
  smoke candidate
  echo CE_ALREADY_ACTIVE
  exit 0
fi
backup=$(mktemp -d backups/release.XXXXXXXX)
cp "$file" "$backup/previous.service"
sha256sum "$previous" > "$backup/previous.sha256"
sha256sum -c "$backup/previous.sha256"
sed -E "s|^ExecStart=[^ ]+ |ExecStart=%h/cloudpiercer-ce/$release/cloudpiercer |" "$file" >"$backup/next.service"
grep -F "ExecStart=%h/cloudpiercer-ce/$release/cloudpiercer " "$backup/next.service" >/dev/null
apply_unit() {
  local tmp
  tmp=$(mktemp "$file.XXXXXXXX")
  cp "$1" "$tmp"
  mv -f "$tmp" "$file"
  ctl daemon-reload
  ctl start "$unit"
}
verify() {
  local expect=$1 phase=$2
  for _ in {1..12}; do
    if [[ $(active_binary) == "$expect" ]] && smoke "$phase"; then return 0; fi
    sleep 1
  done
  return 1
}
rollback() {
  local rc=$?
  trap - EXIT INT TERM HUP
  echo "Community activation failed. Restoring previous unit without rewinding state." >&2
  ctl stop "$unit"
  sha256sum -c "$backup/previous.sha256"
  apply_unit "$backup/previous.service"
  verify "$previous" baseline
  echo CE_ROLLBACK_OK
  exit "$rc"
}
trap rollback EXIT
trap 'exit 1' INT TERM HUP
ctl stop "$unit"
tar -cf "$backup/instance.tar" instance
tar -df "$backup/instance.tar"
echo "CE_BACKUP_VERIFIED $backup"
apply_unit "$backup/next.service"
verify "$PWD/$release/cloudpiercer" candidate
trap - EXIT INT TERM HUP
echo "CE_ACTIVE $sha $ref"
