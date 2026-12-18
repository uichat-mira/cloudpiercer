#!/usr/bin/env bash
# Public unauthenticated gates are not authenticated MCP/DC acceptance.
set -euo pipefail
cfg="${1:?existing configuration directory}"
phase="${2:-baseline}"
[[ "$phase" == baseline || "$phase" == candidate ]]
host=cloud-piercer.tomzlab.cn
origin="https://$host"
ip="$(ip -4 route get 1.1.1.1 | awk '{for(i=1;i<=NF;i++) if($i=="src") {print $(i+1); exit}}')"
test -n "$ip"
fetch() { curl --noproxy '*' -sS --max-time 5 --resolve "$host:443:$ip" "$@"; }
status() {
  local actual
  actual="$(fetch -o /dev/null -w '%{http_code}' "$origin$1")" || return 1
  if [[ "$actual" != "$2" ]]; then
    echo "HOSTED_SMOKE_FAILED phase=$phase route=$1 expected=$2 actual=$actual" >&2
    return 1
  fi
}
systemctl is-active --quiet caddy
status /mcp 401
status /pair/verify 303
# New route contracts apply only to the candidate, never to the previous
# runtime during preflight or rollback.
if [[ "$phase" == candidate ]]; then
  status /pair/connection 303
  status /pair/authorizations 303
  status /pair/settings 303
  # An unauthenticated rename must reach the management auth gate, not Caddy's 404.
  rename_status="$(fetch -X POST -o /dev/null -w '%{http_code}' "$origin/pair/rename")"
  if [[ "$rename_status" != 403 ]]; then
    echo "HOSTED_SMOKE_FAILED phase=$phase route=/pair/rename expected=403 actual=$rename_status" >&2
    exit 1
  fi
  status /download 200
  for installer in /install.sh /install.ps1 /install.cjs; do
    status "$installer" 200
    fetch -f "$origin$installer" | grep -F "Cloudpiercer" >/dev/null
  done
  status /connect 200
  status /self-host 200
  for asset in favicon.svg favicon.ico apple-touch-icon.png mira-organization.png copy.js; do
    status "/brand/cloudpiercer/$asset" 200
  done
  status /brand/cloudpiercer/site.webmanifest 200
  status /brand/cloudpiercer/icon-192.png 200
  fetch -f "$origin/" | grep -F 'rel="manifest" href="/brand/cloudpiercer/site.webmanifest"' >/dev/null
  fetch -f "$origin/brand/cloudpiercer/site.webmanifest" | python3 -c 'import json,sys; d=json.load(sys.stdin); assert d["display"]=="standalone" and d["start_url"]=="/" and {i["sizes"] for i in d["icons"]}=={"192x192","512x512"}'
  css_url="$(fetch -f "$origin/download" | sed -n 's/.*href="\(\/brand\/cloudpiercer\/theme.css?v=[a-f0-9]*\)".*/\1/p')"
  test -n "$css_url"
  status "$css_url" 200
  status /__cloudpiercer_unknown_route 404
  fetch -f "$origin/download" | grep -F "https://github.com/uichat-mira/cloudpiercer/releases" >/dev/null
  status /auth/login 303
  fetch -D - -o /dev/null "$origin/auth/login" | tr -d '\r' | grep -iFx 'location: /pair/verify' >/dev/null
  fetch -f "$origin/" | grep -F 'href="/pair/verify"' >/dev/null
  fetch -f "$origin/owner" | grep -F 'href="/pair/verify"' >/dev/null
fi
status /owner 200
status /owner/application 303
for asset in / /brand/cloudpiercer/theme.css /brand/cloudpiercer/icon-v1.png /brand/cloudpiercer/icon-32.png; do
  result="$(fetch -f -o /dev/null -w '%{http_code} %{content_type}' "$origin$asset")"
  case "$asset:$result" in
    /:200\ text/html*|*.css:200\ text/css*|*.png:200\ image/png) ;;
    *) echo 'Web asset check failed' >&2; exit 1 ;;
  esac
done
fetch -f "$origin/.well-known/mira-application" | python3 -c \
  'import json,sys; d=json.load(sys.stdin); cfg=json.load(open(sys.argv[1])); assert d["appId"]==cfg["app_id"] and d["services"][0]["resource"]==sys.argv[2]+"/mcp" and "appSecret" not in d' "$cfg/mid.json" "$origin"
fetch -f "$origin/.well-known/oauth-protected-resource/mcp" | python3 -c \
  'import json,sys; d=json.load(sys.stdin); o=sys.argv[1]; assert d["resource"]==o+"/mcp" and d["authorization_servers"]==[o] and "cloudpiercer.access" in d["scopes_supported"]' "$origin"
fetch -f "$origin/.well-known/oauth-authorization-server" | python3 -c \
  'import json,sys; d=json.load(sys.stdin); o=sys.argv[1]; assert d["issuer"]==o and d["authorization_endpoint"]==o+"/authorize" and d["token_endpoint"]==o+"/token" and d["registration_endpoint"]==o+"/register" and "S256" in d["code_challenge_methods_supported"] and d["authorization_response_iss_parameter_supported"] is True' "$origin"
fetch -D - -o /dev/null "$origin/mcp" | grep -i '^www-authenticate:' | grep -F "resource_metadata=\"$origin/.well-known/oauth-protected-resource/mcp\"" >/dev/null
curl --noproxy '*' -fsS --max-time 5 http://127.0.0.1:3000/api/status >/dev/null
echo 'HOSTED_INGRESS_AND_NEIGHBOR_SMOKE_OK'
