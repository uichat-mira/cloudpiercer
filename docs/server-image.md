# Server image delivery — REL-012-A

The first delivery slice builds the Linux AMD64 server executable with the
existing Go CI, packages exactly that executable, the runner CA bundle and
the license into a scratch OCI image, tests the image using Linux Compose,
and publishes the tested dev candidate by commit SHA to GHCR. Candidate
publication does **not** activate production or establish a stable release.
GHCR package visibility and target-host pull access must be verified before
activation. No Node, DC, Chromium or compiler is installed in the image.

The native binary and device runtime are unchanged. Existing production
systemd remains authoritative until the separately authorized migration;
do not start Compose against its live state or ports concurrently.

## Local isolated verification (Linux, Docker Engine + Compose)

From a clean checkout with the current Go toolchain and system CA bundle:

    mkdir -p dist
    CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o dist/cloudpiercer ./cmd/cloudpiercer
    scripts/build-server-image.sh dist/cloudpiercer cloudpiercer-ci:verified
    python3 scripts/test-server-image.py --image cloudpiercer-ci:verified

This test generates disposable certificates, private state and a locally
trusted MID JWKS. It exercises actual container startup, host guard,
MCP authentication rejection, the MID manifest, DCR registration and
reuse after container recreation, including the original Owner and
registration files, grant key and binding ledger. It does not perform
live MID login, device pairing or authenticated DC invocation. The
explicit --binary mode tests the same fixture without a container and
is not container evidence.

## Compose contract (Linux Server only)

Use deploy/compose.yml with the exact immutable GHCR reference emitted by
CI (ghcr.io/uichat-mira/cloudpiercer@sha256:...). Use the existing host Caddy
upstream at 127.0.0.1:18444. Host networking is intentional: the current
Go listeners are loopback-only, and this keeps them loopback-only rather
than broadening the listener contract. Host network is not network
isolation; the process can reach the host network like the prior native
service. No ports are published, no Docker socket, privileged mode or
additional capabilities are granted.

Supply the following environment values in an operator-owned env file
outside source control (only values/paths, not secret contents):

- CP_IMAGE: exact digest reference; do not use latest.
- CP_UID / CP_GID: numeric existing service account identity (nonzero).
- CP_CONFIG_DIR: canonical absolute existing server configuration directory;
  bind to the same path inside the container so absolute issuer paths remain
  valid. All needed credential/config paths must resolve inside this directory.
- CP_PUBLIC_HOST: configured public hostname, matching Caddy and MID.
- CP_AUTH_FLAG / CP_AUTH_FILE: explicitly -mid-config and mid.json for hosted
  mode, -registry and registry.json for independent managed mode, or
  -identity and local for [community accounts](community.md).
- CP_WORK_PORT / CP_HTTP_PORT: normally 18443/18444; only for isolated tests
  choose unused loopback ports. Keep current production ports unchanged.

The configuration mount is read-only, with the existing private state
subdirectory separately writable. Preserve file ownership and modes,
including the registration-secret symlink and all Owner/authorization
files. Do not create a new config, regenerate credentials, reset a ledger,
or copy production secrets into an image. Compose refuses missing bind
directories. The existing standalone/MID config contracts still apply;
this is not a fresh-install generator. Use the existing dedicated device
issuer and offline-root boundary.

For an already prepared, isolated instance:

    docker compose --env-file /path/to/operator.env -f deploy/compose.yml config --quiet
    docker compose --env-file /path/to/operator.env -f deploy/compose.yml pull
    docker compose --env-file /path/to/operator.env -f deploy/compose.yml up -d --no-build
    docker compose --env-file /path/to/operator.env -f deploy/compose.yml ps

Do not run these activation commands against the current live systemd
instance. Production switch/rollback automation, target-host pull and
resource verification, real HTTPS/WSS and DC regression, and revocation
recovery evidence remain REL-012-A work. Keep the old service binary and
unit as the rollback anchor and never overwrite state with a stale backup.

## Publication and rollout separation

CI checks the exact binary/image and publishes a SHA-addressed **candidate**
on dev pushes only, with a separate packages:write job. PRs perform local
image verification without registry credentials. The prod workflow now selects the verified dev CI reference for the exact
promoted commit and performs the guarded Compose transaction. The current
systemd runtime remains authoritative until authorized production activation.

## Digest release transaction (second slice)

The publish job pulls the exact immutable reference back from GHCR with
anonymous access after logout from the temporary registry credentials,
verifies the source revision,
and runs the actual Compose failure/rollback fixture. The fixture uses a
loopback-only disposable registry and a deliberately unstartable image;
it never publishes the broken image to GHCR. Only after the checks succeed
does CI retain the verified reference artifact for promotion.

For a prepared operator directory (compose.yml and operator.env):

    scripts/compose-release.sh preflight /path/to/deploy cloudpiercer IMAGE@sha256:DIGEST
    scripts/compose-release.sh activate /path/to/deploy cloudpiercer IMAGE@sha256:DIGEST

The script serializes releases with a host lock; pulls before interrupting
the running service; checks the configured loopback Host guard and MID
manifest; records the successfully activated digest; and stops the failed
container before recovering the previous image. It never restores a stale
binding or OAuth snapshot. The optional fifth argument is the existing
enabled/active systemd service for initial migration (root only), or "-".
A sixth argument "https" adds a public HTTPS gate. Initial native cutover
requires separate production authorization and real host validation. If
interrupted by host failure or SIGKILL before committing current-image,
inspect the running container and unit before retrying; the script refuses
unrecorded containers. Do not automatically roll back state.

The public GHCR package visibility must permit anonymous pull for community
installations. An authenticated CI pull proves distribution, not anonymous
access or reachability from the production host.

## Hosted rollout

The production workflow repeats Go verification, then selects the reference
artifact from a successful dev push of the same full commit. Missing or
expired references block release. Only prod can run the deployment job;
it streams the small release scripts through the existing pinned SSH
channel rather than uploading a binary or building on the host.

The hosted script verifies the current account-owned MID config, service UID,
private state permissions, Docker/Compose availability, existing ingress
and adjacent service health before cutover. It mounts the existing config
and state paths without copying or regenerating credentials. The native
unit and executable remain rollback anchors. For REL-011-B, the dedicated\nCloudpiercer Caddy site adds only the three explicit UI paths through a\nvalidated, backed-up migration; global and neighboring sites are unchanged.\nFailed activation restores the previous dedicated site. Health
checks execute inside the release transaction before the digest is recorded.
An existing operator configuration that differs from the candidate requires
an explicit migration. Identity/ownership migration inputs from the old
workflow are retired; the current hosted instance is already account-owned.

Observed on the actual production host 2026-12-14: Ubuntu 24.04, Docker
29.1.3, Compose 2.40.3, 22 GB free disk and 663 MiB available memory.
The verified 6f068d3 image (10,492,674 bytes) pulled in six seconds; the
digest and OCI source revision matched. Existing state and credential
paths were checked as the service user, with private 0700 directories
and 0600 state files. Root-only deployment-mode inspection, full hosted
cutover, and authenticated MID/DC smoke remain separate verification
requirements. No production runtime was switched during this preflight.


Before cutover and after rollback, hosted smoke uses the version-independent
baseline contract. The candidate activation additionally checks its new UI
routes and login navigation. Requiring new routes from the prior image would
prevent upgrades and invalidate otherwise healthy rollback targets. The
Compose transaction fixture verifies baseline/candidate/baseline hook
ordering and successful recovery when only the candidate check fails.
