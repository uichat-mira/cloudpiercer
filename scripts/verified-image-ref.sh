#!/usr/bin/env bash
# Select the successful dev push for exactly this source revision.
set -euo pipefail
repo="${1:?repository}"
sha="${2:?commit}"
[[ "$sha" =~ ^[0-9a-f]{40}$ ]]
[[ "$repo" == uichat-mira/cloudpiercer ]]
runs="$(gh api --method GET "repos/$repo/actions/workflows/ci.yml/runs" \
  -f branch=dev -f event=push -f head_sha="$sha" -f status=success -f per_page=100)"
id="$(jq -er --arg sha "$sha" \
  '[.workflow_runs[] | select(.head_sha==$sha and .head_branch=="dev" and .event=="push" and .conclusion=="success")] | if length == 1 then .[0].id else error("expected one verified dev push") end' <<<"$runs")"
d="$(mktemp -d)"
trap 'rm -rf "$d"' EXIT
gh run download "$id" --repo "$repo" --name cloudpiercer-verified-image-reference --dir "$d" >&2
ref="$(cat "$d/candidate-ref")"
[[ "$ref" =~ ^ghcr\.io/uichat-mira/cloudpiercer@sha256:[0-9a-f]{64}$ ]]
printf '%s\n' "$ref"
