# 2026-12-10 — Public HTTPS vertical slice and recovery runbook

## Outcome and evidence

The maintainer accepted the milestone as proof of feasibility: a real MCP client can invoke a real Desktop Commander (DC) tool on a Mac through a lightweight Go gateway on an independently hosted Linux server, without DC's hosted remote transport.

Verified runtime chain:

    MCP Streamable HTTP client
      -> public HTTPS /mcp (Caddy, port 443)
      -> Go Cloudpiercer server
      -> outbound WSS /device (inner mutually authenticated TLS 1.3)
      -> Go device connector on Mac
      -> local DC stdio provider
      -> disposable file on Mac

Baseline: [cb977c6](https://github.com/uichat-mira/cloudpiercer/commit/cb977c610a3ce0015e38b7b09bf63ff30c593e23).
The feature, dev, test and prod refs were all at this revision at the time of acceptance. All associated CI runs passed; [production deployment](https://github.com/uichat-mira/cloudpiercer/actions/runs/48519921626) succeeded.

Independent runtime recheck after the conversation interruption, at approximately 21:08 UTC+8 on 2026-12-10:
- Public HTTPS certificate validation succeeded (TLS verification result 0).
- Unauthenticated /mcp returned 401.
- The real smoke client initialized MCP, discovered read_file, and obtained the expected marker from the actual Mac fixture: "Cloudpiercer live domain proof: real Mac file through Aliyun HTTPS."
- Smoke exited successfully; elapsed wall time 0.318 seconds, including initialization, discovery and invocation. This is one observation, not a per-call latency benchmark or throughput SLA.
- The Mac device process remained active. The official DC remote connector on the Linux host was offline, yet the public MCP call succeeded.
- Earlier observed Linux Go server RSS was 9,728 KiB idle and 11,392 KiB during connection attempts; CPU rounded to 0.0% in those snapshots. These are not load-test results; they exclude Caddy and the separate Mac Node provider.

This is a working single-device pilot, not a generally available hosted product. The public proof used a consumer on the Mac reaching the public Linux endpoint, not an independently provisioned third consumer device. No Mira ID login, multi-tenant routing, general shell or arbitrary file access was accepted.

## Architecture decisions to retain

- Open-source MIT Cloudpiercer; independent self-hosting for any compatible agent. Keep server small and device thin, with local providers on the device. No Node runtime, database, MQTT, Redis, Docker or second execution engine is required by the current Go server.
- Standard MCP is the consumer interface; internal reverse streams are not a new public MCP protocol. Current implementation uses Go MCP SDK v1.9.1 and the explicitly supported protocol version in code.
- The device opens outbound control and on-demand work streams. Preserve verified peer credentials, session ownership, single-use work nonce, bounded frames/concurrency, heartbeat and reconnect. Do not replay failed tool execution automatically.
- Public HTTPS/WSS uses one domain and existing port 443. Both Go listeners are loopback only (18443 reverse transport and 18444 HTTP). Preserve inner mTLS through WSS, explicit public Host validation and bearer authentication for MCP. Device access remains the intersection of the authenticated session and explicit provider grants.
- Mira ID owns account/device identities and bindings for Mira-operated hosted deployments. Cloudpiercer owns resource/session routing and execution authorization, not another enrollment/account system. Independent installations supply their own trusted identities; do not require Mira ID.
- DC v0.3.5 is an installed local MIT provider, not code copied into Cloudpiercer. The separately studied tunnel project did not expose a redistribution license at review time; do not redistribute its implementation without appropriate permission. Preserve provenance of any later reuse.

## Lessons from actual failures

| Observation | Cause / lesson | Resolved behavior |
|---|---|---|
| Direct high-port WAN trial timed out while local listeners and port 443 worked | Reachability is not established by security-group configuration. Arbitrary ingress and a 15-minute trial lifetime made diagnosis harder. | Reuse the existing HTTPS ingress; do not restart the old high-port experiment. |
| Organization deployment secrets empty in private repository on Free organization plan | MIT licensing and repository visibility are different; the intended public repository removes this constraint. | Cloudpiercer is now public, with its own production workflow. Never copy secrets between repos or print them. |
| DC server-side management commands denied | Ordinary device connector identity is not the administrator. Generating workflow files and executing administrative operations are different tasks. | Commit through GitHub; use the existing authorized SSH deployment workflow. Do not bypass DC restrictions. |
| HTTPS reachable but MCP returned 503 | WSS inherited ambient HTTP proxy; TLS handshake measured up to 7.6 s against 5 s handshake/catalog budget. | Direct WSS connection by default; direct HTTPS probes took roughly 37–54 ms in that comparison. If proxy support is needed, make it explicit and test it. |
| After device registered, MCP initialize returned 403 | SDK localhost DNS-rebinding protection rejected the public Host forwarded by Caddy. | Explicit configured public hostname guard, tested against invalid Hosts; SDK localhost guard disabled only in proxy mode with that replacement. Keep cross-origin protection. |
| Deployment workflow green, but tool invocation not yet proven | A 401 HTTPS smoke verifies ingress/auth boundary, not provider availability. | Always run authenticated MCP initialize, list and call with the real provider. Distinguish CI, deployment, protocol and tool results. |

## Recovery without DC

Source of truth: the repository, workflow logs and actual MCP results. Never claim to have inspected a local or remote machine when the management connector is unavailable.

1. Read the current Organization AGENTS.md and this repository's AGENTS.md. Inspect the remote branch HEAD and compare the exact candidate with the last known good commit above. Use current code, not the historical prototype docs.
2. Use the repo's own CI and workflow artifacts for a reproducible build; run `go vet ./...`, `go test -race ./...`, Go module verification and static Linux AMD64 build. The opt-in real DC integration procedure remains in [mcp-vertical.md](mcp-vertical.md).
3. Follow the two-branch repository exception in AGENTS.md: verify dev, promote directly to prod, and let the automatic production workflow deploy. [Deploy Cloudpiercer](../.github/workflows/deploy.yml) is a real release workflow, not the old read-only preflight. It verifies SSH host identity, checksum and target host, backs up binary/unit/Caddy config, installs the non-root systemd service, reloads Caddy, checks existing gateway health and public TLS/401. Remote script attempts rollback on failure. A separate public smoke failure still needs investigation. Do not expose SSH passwords, bearer tokens or signing keys in logs.
4. Inspect Actions logs when SSH/DC is unavailable. Unauthenticated HTTPS 401 plus certificate validation indicates ingress and authentication gate only. Authenticated 503 indicates catalog unavailable; check device connectivity/provider readiness. 403 on initialize indicates Host/Origin/auth boundary; inspect response and code. Diagnose before increasing budgets.
5. Rebuild the Mac client from the selected commit if needed. Its current device mode is long-running, not subject to the old 15-minute trial limit. Start the device on the actual Mac using the existing local credential directory and provider path. The server does not need DC running. If the Mac process stops, or local credentials are missing, only an authorized local operator or available management channel can restore it.
6. Use the exact configured domain, authorized token file and disposable fixture path to re-run the smoke. No need to expose the token or use real personal files. A 401 without credentials is expected; authenticated smoke must return the known fixture marker. Record commit, environment, elapsed time, actual tool result and any gap.

Generic client commands (replace variables with the operator's existing local paths; do not invent credentials). New device builds require the dedicated, stopped DC installation to be [prepared once](managed-dc.md#prepare-the-dedicated-provider-installation) before launch.

```sh
CGO_ENABLED=0 go build -trimpath -o cloudpiercer ./cmd/cloudpiercer
./cloudpiercer device -connect "wss://$PUBLIC_HOST/device" \
  -cert "$CONFIG/device.pem" -key "$CONFIG/device.key" -ca "$CONFIG/ca.pem" \
  -dc-entry "$DC_ENTRY" -home "$FIXTURE_HOME" -fixture "$FIXTURE"
./cloudpiercer smoke -url "https://$PUBLIC_HOST/mcp" \
  -token-file "$CONFIG/token" -fixture "$FIXTURE"
```

Server lifecycle and paths are authoritative in the deployment workflow (systemd `cloudpiercer.service`, `/opt/cloudpiercer/bin/cloudpiercer`, loopback listeners, dedicated Caddy import). Existing deployment credentials stay outside Git. Device private key and CA signing key stay on the authorized machine; the server key stays on the Linux host. The pilot credentials were issued for 90 days on 2026-12-10; rotate before expiration. Do not regenerate blindly or expose general filesystem/command tools to make a test pass.

## Next engineering boundary

The next work is productization, not another proof of WAN reachability. Before calling it a general hosted service, establish:
- durable device install/start/stop/update on supported platforms (Mac device currently manually started; Linux server is systemd managed);
- explicit credential lifecycle, revocation, account/device binding through the current Mira ID contract for Mira-operated hosting, and standalone identity configuration;
- explicit tool/provider authorization, safe provider lifecycle, reconnect/catalog refresh behavior, cancellation and concurrency verification;
- separate client compatibility and independent third-machine acceptance, resource/latency tests, and repeatable release/rollback verification.

Do not extend the one-file pilot into unrestricted remote execution or make a second identity system. Preserve the proven path while iterating.
