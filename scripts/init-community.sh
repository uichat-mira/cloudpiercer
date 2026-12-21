#!/usr/bin/env bash
# Fresh instance only. Mount config/, never its parent containing the root key.
set -euo pipefail
umask 077
export LC_ALL=C
fail() { echo "$*" >&2; exit 1; }
[[ $# == 3 ]] || fail "Usage: $0 HOST NEW_ABSOLUTE_DIRECTORY IMAGE@sha256:DIGEST"
host=$1
base=$2
image=$3
[[ $(id -u) != 0 && $(id -g) != 0 ]] || fail "Run as the non-root service account"
[[ "$host" =~ ^([a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?\.)+[a-zA-Z]{2,63}$ && ${#host} -le 253 ]] || fail "Expected a DNS hostname"
[[ "$image" =~ ^ghcr\.io/uichat-mira/cloudpiercer@sha256:[a-f0-9]{64}$ ]] || fail "Supply the verified Cloudpiercer image digest"
[[ "$base" =~ ^/[a-zA-Z0-9_./-]+$ ]] || fail "Use an absolute path without spaces"
command -v openssl >/dev/null || fail "OpenSSL is required"
mkdir -m 700 "$base" || fail "Use a new directory under an existing private parent"
cd "$base"
base=$(pwd -P)
[[ "$base" =~ ^/[a-zA-Z0-9_./-]+$ ]] || fail "Unsupported resolved path"
cfg=$base/config
mkdir -p config/state/owner
openssl req -new -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes \
    -keyout root.key -out config/ca.pem -days 3650 -subj /CN=Cloudpiercer-Root \
    -addext basicConstraints=critical,CA:TRUE -addext keyUsage=critical,keyCertSign,cRLSign
issue() {
    local role=$1 days=$2
    openssl req -new -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes \
        -keyout "config/$role.key" -out "$role.csr" -subj "/CN=$role"
    openssl x509 -req -in "$role.csr" -CA config/ca.pem -CAkey root.key \
        -days "$days" -extfile "$role.ext" -out "config/$role.pem"
    rm "$role.csr" "$role.ext"
}
cat >issuer.ext <<EOF
basicConstraints=critical,CA:TRUE,pathlen:0
keyUsage=critical,keyCertSign
extendedKeyUsage=clientAuth
EOF
printf 'extendedKeyUsage=serverAuth\nsubjectAltName=DNS:%s\n' "$host" >server.ext
issue issuer 1825
issue server 825
openssl verify -CAfile config/ca.pem -purpose sslserver -verify_hostname "$host" config/server.pem
printf '{"issuer_cert":"%s/issuer.pem","issuer_key":"%s/issuer.key"}\n' "$cfg" "$cfg" >config/pairing.json
echo '{"devices":[],"retired":[]}' >config/state/bindings.json
cat >operator.env <<EOF
CP_IMAGE=$image
CP_UID=$(id -u)
CP_GID=$(id -g)
CP_CONFIG_DIR=$cfg
CP_PUBLIC_HOST=$host
CP_AUTH_FLAG=-identity
CP_AUTH_FILE=local
EOF
echo "Store $base/root.key offline. Start Compose with --env-file $base/operator.env"
