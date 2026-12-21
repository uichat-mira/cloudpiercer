#!/usr/bin/env bash
# A single-instance release transaction. Never copy or restore application state.
set -Eeuo pipefail
umask 077
action="${1:?preflight or activate}"
dir="$(realpath "${2:?operator deployment directory}")"
project="${3:?dedicated compose project name}"
candidate="${4:?image digest reference}"
native="${5:--}"
public="${6:-local}"
[[ "$action" == preflight || "$action" == activate ]]
[[ "$project" =~ ^[a-z0-9][a-z0-9_-]*$ ]]
[[ "$public" == local || "$public" == https ]]
[[ "$native" == - || "$native" =~ ^[a-zA-Z0-9][a-zA-Z0-9_.@-]*\.service$ ]]
valid_ref() { [[ "$1" =~ ^[a-z0-9][a-z0-9./:_-]*@sha256:[0-9a-f]{64}$ ]]; }
valid_ref "$candidate" || { echo 'An immutable image digest is required' >&2; exit 1; }
test -f "$dir/compose.yml"
test -f "$dir/operator.env"
record="$dir/current-image"
exec 9>"$dir/release.lock"
flock -n 9 || { echo 'Another release is active' >&2; exit 1; }

compose() {
  local image="$1"; shift
  CP_IMAGE="$image" timeout --kill-after=10s 60s docker compose --project-directory "$dir" \
    --env-file "$dir/operator.env" -f "$dir/compose.yml" -p "$project" "$@"
}
config="$(compose "$candidate" config --format json)"
# Derive the exact health target from the effective Compose command.
read -r host port mode < <(printf '%s' "$config" | python3 -c '
import json, sys, re
s=json.load(sys.stdin)["services"]
assert set(s)=={"server"}, "dedicated server project required"
v=s["server"]; c=v["command"]
assert v["network_mode"]=="host" and v["read_only"] and not v.get("privileged",False)
assert re.fullmatch(r"[1-9][0-9]*:[1-9][0-9]*",str(v["user"])), "non-root service identity required"
host=c[c.index("-public-host")+1]
addr=c[c.index("-http")+1]
assert re.fullmatch(r"[A-Za-z0-9.-]+",host) and re.fullmatch(r"127\.0\.0\.1:[0-9]+",addr)
assert sum(flag in c for flag in ("-mid-config","-registry","-identity")) == 1
if "-identity" in c: assert c[c.index("-identity")+1] == "local"
print(host,addr.split(":")[1],"mid" if "-mid-config" in c else "standalone")
')
test -n "$host" && test -n "$port"
# The immutable digest is safe to reuse after hosted preflight has fetched
# and verified it. Never pull again during activation if it is already local.
if docker image inspect "$candidate" >/dev/null 2>&1; then
  echo "IMAGE_ALREADY_PRESENT $candidate"
else
  echo "Pulling verified image $candidate"
  start=$SECONDS
  # At ~13 KB/s the 14 MB layer needs about 19 minutes. Allow each pull
  # to finish before retrying from zero. Keep both inside the SSH timeout.
  pulled=false
  for attempt in 1 2; do
    if CP_IMAGE="$candidate" timeout --kill-after=10s 1800s docker compose --progress plain --project-directory "$dir" \
      --env-file "$dir/operator.env" -f "$dir/compose.yml" -p "$project" pull server; then
      pulled=true
      break
    else
      code=$?
      echo "IMAGE_PULL_ATTEMPT_FAILED attempt=$attempt exit=$code seconds=$((SECONDS-start))" >&2
    fi
    if [[ "$attempt" == 1 ]]; then sleep 5; fi
  done
  if [[ "$pulled" != true ]]; then
    echo 'IMAGE_PULL_FAILED: active service unchanged; inspect target GHCR connectivity' >&2
    exit "$code"
  fi
  docker image inspect "$candidate" >/dev/null
  echo "IMAGE_PULL_OK seconds=$((SECONDS-start))"
fi
[[ "$action" == activate ]] || exit 0

health() {
  local phase="${1:-baseline}" base="http://127.0.0.1:$port" code bad
  for _ in $(seq 1 15); do
    code="$(curl --noproxy '*' -s --max-time 2 -H "Host: $host" -o /dev/null -w '%{http_code}' "$base/mcp" || true)"
    if [[ "$code" == 401 ]]; then
      bad="$(curl --noproxy '*' -s --max-time 2 -H 'Host: invalid.example' -o /dev/null -w '%{http_code}' "$base/mcp" || true)"
      [[ "$bad" == 403 ]] || return 1
      if [[ "$mode" == mid ]]; then
        curl --noproxy '*' -fsS --max-time 3 -H "Host: $host" "$base/.well-known/mira-application" |
          python3 -c 'import json,sys; d=json.load(sys.stdin); assert d["appId"] and d["services"][0]["resource"] == "https://"+sys.argv[1]+"/mcp"' "$host" || return 1
      fi
      if [[ "$public" == https ]]; then
        code="$(curl -sS --max-time 8 -o /dev/null -w '%{http_code}' "https://$host/mcp")" || return 1
        [[ "$code" == 401 ]] || return 1
      fi
      if [[ -n "${CP_RELEASE_CHECK:-}" ]]; then
        "$CP_RELEASE_CHECK" "${CP_RELEASE_CONFIG:?health check configuration}" "$phase" || return 1
      fi
      return 0
    fi
    sleep 1
  done
  echo 'MCP ingress did not become ready' >&2
  return 1
}
previous=""
if [[ -f "$record" ]]; then
  previous="$(cat "$record")"
  valid_ref "$previous"
  [[ "$native" == - ]] || { echo 'Native cutover already completed' >&2; exit 1; }
  docker image inspect "$previous" >/dev/null || { echo 'Previous image absent; rollback unavailable' >&2; exit 1; }
  cid="$(compose "$previous" ps -q server)"
  [[ -n "$cid" && "$(docker inspect -f '{{.Config.Image}} {{.State.Running}}' "$cid")" == "$previous true" ]]
  health || { echo 'Previous deployment not healthy; inspect before upgrade' >&2; exit 1; }
else
  existing="$(compose "$candidate" ps -aq)"
  [[ -z "$existing" ]] || { echo 'Unrecorded containers; reconcile before release' >&2; exit 1; }
  if [[ "$native" != - ]]; then
    # Native service is a separately authorized initial migration only.
    [[ "$(id -u)" == 0 ]]
    [[ "$(systemctl is-enabled "$native")" == enabled ]]
    systemctl is-active --quiet "$native"
    health || { echo 'Native service not healthy; inspect before cutover' >&2; exit 1; }
  fi
fi

rollback() {
  local code=$?
  trap - EXIT INT TERM
  if [[ "$code" == 0 ]]; then exit 0; fi
  set +e
  echo "Activation failed (exit $code); rolling back without restoring state" >&2
  # Never start the previous process until the failed candidate is gone.
  local remaining
  if ! compose "$candidate" down --timeout 15 || ! remaining="$(compose "$candidate" ps -aq)" || [[ -n "$remaining" ]]; then
    echo 'Rollback refused: candidate shutdown not verified; inspect host' >&2
    exit 1
  fi
  if [[ -n "$previous" ]]; then
    if ! compose "$previous" up -d --no-build --pull never || ! health; then
      echo 'Previous image failed to recover; state preserved' >&2; exit 1
    fi
  elif [[ "$native" != - ]]; then
    if ! timeout 40s systemctl enable --now "$native" || ! health; then
      echo 'Native service failed to recover; state preserved' >&2; exit 1
    fi
  fi
  if [[ -n "$previous" || "$native" != - ]]; then
    echo 'ROLLBACK_OK (previous runtime restored, application state untouched)' >&2
  else
    echo 'Initial activation failed; candidate removed, state preserved' >&2
  fi
  exit "$code"
}
trap rollback EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
if [[ "$native" != - ]]; then
  timeout 40s systemctl disable --now "$native"
  ! systemctl is-active --quiet "$native" || { echo 'Native service still active' >&2; exit 1; }
fi
compose "$candidate" up -d --no-build --pull never
cid="$(compose "$candidate" ps -q server)"
[[ -n "$cid" && "$(docker inspect -f '{{.Config.Image}} {{.State.Running}}' "$cid")" == "$candidate true" ]]
health candidate
# The record is the last successfully activated image, not a state backup.
tmp="$(mktemp "$dir/.image.XXXXXXXX")"
printf '%s\n' "$candidate" > "$tmp"
mv -f "$tmp" "$record"
trap - EXIT INT TERM
echo 'COMPOSE_RELEASE_OK (ingress only; authenticated DC acceptance separate)'
