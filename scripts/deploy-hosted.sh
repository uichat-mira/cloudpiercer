#!/usr/bin/env bash
# Only the pinned Mira production host. Preflight does not change live services.
set -Eeuo pipefail
umask 077
action="${1:?preflight or activate}"
stage="$(realpath "${2:?verified release bundle}")"
[[ "$action" == preflight || "$action" == activate ]]
[[ "$(id -u)" == 0 && "$(hostname)" == iZ7xvj4xb6teta6vpwdrm5Z && "$(uname -m)" == x86_64 ]]
svc=mira-dc-poc
home="$(getent passwd "$svc" | cut -d: -f6)"
test "$home" = /var/lib/mira-dc-poc
cfg="$home/.config/cloudpiercer"
[[ "$(realpath "$cfg")" == "$cfg" ]]
test "$(cat "$cfg/deployment-mode")" = mid
uid="$(id -u "$svc")"
gid="$(id -g "$svc")"
[[ "$uid" != 0 && "$gid" != 0 ]]
ref="$(cat "$stage/candidate-ref")"
revision="$(cat "$stage/revision")"
[[ "$ref" =~ ^ghcr\.io/uichat-mira/cloudpiercer@sha256:[0-9a-f]{64}$ && "$revision" =~ ^[0-9a-f]{40}$ ]]
# The identity migration is deliberately not part of this deployment.
# Verify the real existing files, paths and service identity without printing secrets.
python3 - "$cfg" "$uid" "$gid" <<'PY'
import json,sys,stat
from pathlib import Path
p=Path(sys.argv[1]); uid,gid=map(int,sys.argv[2:])
mid=json.loads((p/"mid.json").read_text())
pair=json.loads((p/"pairing.json").read_text())
assert mid["account_owned_devices"] is True and mid["app_secret_file"]=="registration-secret"
assert (p/"registration-secret").is_symlink() and (p/"registration-secret").readlink()==Path("state/owner/registration-secret")
paths=[p/"server.pem",p/"server.key",p/"ca.pem",p/"mid.json",p/"pairing.json",
       p/mid["jwks_file"],p/pair["issuer_cert"],p/pair["issuer_key"],
       p/"state/bindings.json",p/"registration-secret"]
for path in paths:
    real=path.resolve(strict=True)
    assert real.is_relative_to(p) and real.is_file(), "credential/config path outside mount"
for rel in ["state","state/owner"]:
    info=(p/rel).lstat()
    assert stat.S_ISDIR(info.st_mode) and info.st_uid==uid and info.st_gid==gid
    assert info.st_mode & 0o077 == 0, "state directory not private"
for rel in ["state/owner/registration-secret","state/owner/owner.json","state/oauth-clients.json","state/oauth-grants.key","state/oauth-grants.bin"]:
    f=p/rel
    if not f.exists():
        # No new data is synthesized during a deployment.
        continue
    info=f.lstat()
    assert stat.S_ISREG(info.st_mode) and info.st_uid==uid and info.st_mode & 0o077 == 0
PY
for name in server.pem server.key ca.pem mid.json pairing.json registration-secret state/bindings.json; do
  runuser -u "$svc" -- test -r "$cfg/$name"
done
runuser -u "$svc" -- test -w "$cfg/state"
runuser -u "$svc" -- test -w "$cfg/state/owner"
command -v docker >/dev/null || { echo 'Docker Engine missing; install explicitly on target host' >&2; exit 1; }
timeout 15s docker version --format '{{.Server.Version}}'
timeout 15s docker compose version
systemctl is-active --quiet docker
[[ "$(systemctl is-enabled docker)" == enabled ]]
timeout 15s docker info --format 'Docker arch={{.Architecture}} CPUs={{.NCPU}} memory={{.MemTotal}}'
systemctl is-active --quiet caddy
# Verify the currently deployed public chain before cutover.
"$stage/scripts/hosted-smoke.sh" "$cfg" baseline
dir=/opt/cloudpiercer/compose
project=cloudpiercer
tmp="$stage/operator"
mkdir -m 0700 "$tmp"
install -m 0600 "$stage/deploy/compose.yml" "$tmp/compose.yml"
cat > "$tmp/operator.env" <<ENV
CP_UID=$uid
CP_GID=$gid
CP_CONFIG_DIR=$cfg
CP_PUBLIC_HOST=cloud-piercer.tomzlab.cn
CP_AUTH_FLAG=-mid-config
CP_AUTH_FILE=mid.json
CP_WORK_PORT=18443
CP_HTTP_PORT=18444
ENV
# Pull and verify before changing any service. No registry login on host.
"$stage/scripts/compose-release.sh" preflight "$tmp" "$project" "$ref"
test "$(docker image inspect --format '{{index .Config.Labels "org.opencontainers.image.revision"}}' "$ref")" = "$revision"
docker image inspect --format 'IMAGE_READY arch={{.Architecture}} os={{.Os}} size_bytes={{.Size}}' "$ref"
if [[ "$action" == preflight ]]; then
  echo 'TARGET_HOST_PREFLIGHT_OK (no service changes)'
  exit 0
fi
# Serialize initial installation of the operator directory as well as the
# release transaction. Existing configuration is never overwritten silently.
exec 8>/run/lock/cloudpiercer-hosted-release.lock
flock -n 8
install -d -m 0700 "$dir"
for name in compose.yml operator.env; do
  if [[ -e "$dir/$name" ]]; then
    cmp -s "$tmp/$name" "$dir/$name" || { echo "Existing $name changed; explicit config migration required" >&2; exit 1; }
  else
    install -m 0600 "$tmp/$name" "$dir/$name"
  fi
done
native=cloudpiercer.service
if [[ -f "$dir/current-image" ]]; then
  native=-
  [[ "$(systemctl is-enabled cloudpiercer.service 2>/dev/null || true)" == disabled ]]
  if systemctl is-active --quiet cloudpiercer.service; then
    echo "Native service still active; refusing concurrent runtime" >&2
    exit 1
  fi
else
  test -x /opt/cloudpiercer/bin/cloudpiercer
  test -f /etc/systemd/system/cloudpiercer.service
fi
# Extend only the dedicated site's exact-path matcher; leave the global
# Caddyfile and every neighboring site unchanged. A failed activation
# restores the previous site after the Compose rollback.
site=/etc/caddy/cloudpiercer.caddy
caddyfile=/etc/caddy/Caddyfile
test -f "$site" && test ! -L "$site" && test "$(stat -c %u "$site")" = 0
grep -Fxq 'import /etc/caddy/cloudpiercer.caddy' "$caddyfile"
python3 "$stage/scripts/prepare-ingress.py" "$site" "$stage/candidate-site"
if ! cmp -s "$site" "$stage/candidate-site"; then
  backup="$(mktemp -d /var/backups/cloudpiercer-ingress.XXXXXXXX)"
  cp -a -- "$site" "$backup/site"
  install_site() {
    local source="$1" tmpfile
    tmpfile="$(mktemp /etc/caddy/.cloudpiercer.XXXXXXXX)" || return 1
    cp -a -- "$source" "$tmpfile" || return 1
    chmod --reference="$backup/site" "$tmpfile" || return 1
    chown --reference="$backup/site" "$tmpfile" || return 1
    mv -f -- "$tmpfile" "$site"
  }
  restore_ingress() {
    local status=$?
    trap - EXIT
    if [[ "$status" != 0 ]]; then
      if install_site "$backup/site" && caddy validate --config "$caddyfile" --adapter caddyfile >/dev/null && systemctl reload caddy; then
        echo 'CLOUDPIERCER_INGRESS_ROLLBACK_OK' >&2
      else
        echo "Ingress recovery failed; backup: $backup" >&2
      fi
    fi
    exit "$status"
  }
  trap restore_ingress EXIT
  install_site "$stage/candidate-site"
  caddy validate --config "$caddyfile" --adapter caddyfile
  systemctl reload caddy
  echo 'CLOUDPIERCER_EXACT_UI_ROUTES_READY'
fi
CP_RELEASE_CHECK="$stage/scripts/hosted-smoke.sh" CP_RELEASE_CONFIG="$cfg" \
  "$stage/scripts/compose-release.sh" activate "$dir" "$project" "$ref" "$native" https
trap - EXIT
docker stats --no-stream --format 'Container {{.Name}} CPU={{.CPUPerc}} memory={{.MemUsage}}' \
  "$(CP_IMAGE="$ref" docker compose --project-directory "$dir" --env-file "$dir/operator.env" -f "$dir/compose.yml" -p "$project" ps -q server)"
