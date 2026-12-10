# Private trial CLI

This standalone, single-device experimental mode is not a hosted Mira ID deployment. It binds only to numeric loopback addresses; an already authorized SSH tunnel may carry the two loopback ports between machines. No firewall, Caddy, DNS, systemd or production service changes are needed. Do not deploy to a shared environment or publicly expose this trial. The feature branch is for isolated development experiments only.

Build (Go 1.27.5):

```sh
CGO_ENABLED=0 go build -trimpath -o cloudpiercer ./cmd/cloudpiercer
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o cloudpiercer-linux ./cmd/cloudpiercer
```

Subcommands:
- server: -work, -http, -cert, -key, -ca, -device-pin (SHA-256 of DER device leaf), -token-file (32 random bytes hex)
- device: -connect, -cert, -key, -ca, -dc-entry, -home (isolated home), -fixture (single disposable file)
- smoke: -url, -token-file, -fixture

Use an external trial CA and distinct server/client TLS 1.3 certificates; server certificate SAN must match 127.0.0.1. Generate short-lived credentials outside the repo with private permissions. Never distribute the CA signing key, device private key, or bearer token via source control. Provide a disposable DC home and config allowing only the fixture directory. The device locally grants only read_file with exactly the configured file path and rejects extra arguments. Do not grant real user file access. Consumer HTTP requires the bearer token on each request, and is only safe over loopback or an existing authenticated, encrypted private tunnel. The single-device certificate pin selects the authorized transport session; it does not provide Mira identity registration.

Evidence 2026-12-10 (Apple M2, Go 1.27.5, actual DC 0.3.5): separate macOS server/device binaries passed authenticated MCP read_file, unauthorized HTTP 401, and denial of an out-of-grant file path. Sample after smoke: server RSS 15152 KiB, device RSS 15056 KiB; CPU 0.3% and 0.2%; excludes DC Node child, is not a load test. CGO-free Linux AMD64 binary built and identified as statically linked ELF, not yet executed on Linux. Disposable local processes and credentials cleaned up after test. Remote SSH authentication is not yet available from the Mac; no cloud deployment performed.

Remaining: cross-machine acceptance, supported Mira Desktop client versions and auth headers, service identity and production authorization, credential rotation/revocation, reconnect-aware catalog refresh and cancellation semantics, load/resource measurements. No production deployment before those gates and normal promotion are satisfied.
