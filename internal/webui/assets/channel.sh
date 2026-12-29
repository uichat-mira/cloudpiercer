#!/bin/sh
set -eu
(
  [ -t 1 ] && [ -r /dev/tty ] || { echo 'Use an interactive terminal.' >&2; exit 1; }
  {{if eq .Channel "classic"}}node -e 'const [a,b]=process.versions.node.split(".").map(Number);process.exit(a>22||a===22&&b>=12?0:1)' && command -v npm >/dev/null || { echo 'Classic requires Node.js >=22.12 and npm.' >&2; exit 1; }
  {{end}}case "$(uname -s)" in
    Darwin) os=darwin ;;
    Linux)
      os=linux
      if [ -n "${PREFIX:-}" ] && [ -x /system/bin/getprop ]; then os=android; fi ;;
    *) echo 'Unsupported OS' >&2; exit 1 ;;
  esac
  case "$(uname -m)" in
    arm64|aarch64) arch=arm64 ;;
    x86_64) arch=amd64 ;;
    *) echo 'Unsupported architecture' >&2; exit 1 ;;
  esac
  case "$os-$arch" in
{{range .Downloads}}{{if ne .Platform "windows"}}    {{.Platform}}-{{.Arch}})
      url='{{.URL}}'
      mirror='{{.Mirror}}'
      digest='{{.SHA256}}' ;;
{{end}}{{end}}    *) echo 'No matching archive' >&2; exit 1 ;;
  esac
  umask 077
  tmp=$(mktemp -d)
  trap 'rm -rf "$tmp"' EXIT
  zip="$tmp/device.zip"
  # Give a progressing mobile transfer time to finish, but fail on stalls.
  limit=300
  if [ "$os" = android ]; then limit=900; fi
  fetch() { curl --proto '=https' --proto-redir '=https' -fsSL --connect-timeout 15 --max-time "$limit" --speed-limit 256 --speed-time 60 "$1" -o "$zip"; }
  if ! fetch "$url"; then
    [ -n "$mirror" ] || exit 1
    fetch "$mirror"
  fi
  if command -v sha256sum >/dev/null; then
    actual=$(sha256sum < "$zip")
  else
    actual=$(shasum -a 256 < "$zip")
  fi
  [ "${actual%% *}" = "$digest" ] || { echo 'SHA-256 mismatch' >&2; exit 1; }
  if [ "$os" = android ] && ! command -v unzip >/dev/null; then pkg install -y unzip; fi
  unzip -q "$zip" -d "$tmp"
  [ "$(cat "$tmp/REVISION")" = '{{.Revision}}' ] || { echo 'Revision mismatch' >&2; exit 1; }
  chmod 700 "$tmp/cloudpiercer"
  if [ "$os" = android ]; then
    {{if eq .Channel "native"}}server='{{if .Server}}{{.Server}}{{else}}https://cloud-piercer.tomzlab.cn{{end}}'
    printf '%s\n' 'Android · Termux' '1 前台连接（默认）  保留终端，Ctrl+C 断开。已配对可直接恢复。' '2 后台服务  需要 termux-services 和运行 sv 的权限。'
    printf '选择连接方式 [1/2]，直接回车选 1 > '
    IFS= read -r mode < /dev/tty
    case "$mode" in
      ''|1) "$tmp/cloudpiercer" login -foreground -server "$server" < /dev/tty; exit 0 ;;
      2) ;;
      *) echo '已取消。请选择 1 或 2。' >&2; exit 1 ;;
    esac
    {{end}}if ! command -v sv >/dev/null; then pkg install -y termux-services; fi
    . "$PREFIX/etc/profile.d/start-services.sh"
    {{if eq .Channel "native"}}"$tmp/cloudpiercer" login -server "$server" < /dev/tty
    exit 0
    {{end}}fi
  "$tmp/cloudpiercer" {{.Command}}{{if .Server}} -server '{{.Server}}'{{end}} < /dev/tty
)
