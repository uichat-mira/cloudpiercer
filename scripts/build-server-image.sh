#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
binary="$(realpath "${1:?verified Linux binary}")"
image="${2:?local image tag}"
revision="$(git rev-parse HEAD)"
context="$(mktemp -d)"
trap 'rm -rf "$context"' EXIT
install -m 0755 "$binary" "$context/cloudpiercer"
install -m 0644 /etc/ssl/certs/ca-certificates.crt "$context/ca-certificates.crt"
install -m 0644 LICENSE "$context/LICENSE"
sha256sum "$context/cloudpiercer" "$context/ca-certificates.crt"
docker build --platform linux/amd64 --build-arg "REVISION=$revision" -f deploy/Dockerfile -t "$image" "$context"
docker image inspect --format 'image={{.Id}} size_bytes={{.Size}} user={{.Config.User}}' "$image"
