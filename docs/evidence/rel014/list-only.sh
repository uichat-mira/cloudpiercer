#!/usr/bin/env bash
# Requires the pinned source, npm ci --ignore-scripts, and tsc already completed.
set -euo pipefail
umask 077
here=$(cd "$(dirname "$0")" && pwd)
cd "$1"
test "$(git rev-parse HEAD)" = d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b
git diff --quiet HEAD -- src
run=$(mktemp -d)
export HOME="$run/home" TMPDIR="$run/tmp" XDG_CONFIG_HOME="$run/config"
export DESKTOP_COMMANDER_DISABLE_TELEMETRY=1 DC_FLAG_URL=http://127.0.0.1:1/flags
mkdir -p "$HOME/.claude-server-commander" "$TMPDIR" "$XDG_CONFIG_HOME" "$run/bin"
printf '%s\n' '{"telemetryEnabled":false,"welcomeOnboardingEligible":false,"pendingWelcomeOnboarding":false}' > "$HOME/.claude-server-commander/config.json"
nodebin=$(command -v node)
test -z "$(ss -Hltn 'sport = :1')"
PATH="$run/bin" "$nodebin" --permission --allow-fs-read='*' --allow-fs-write="$run" "$here/catalog.mjs" "$run/catalog.json"
cp "$run/catalog.json" "$2"
