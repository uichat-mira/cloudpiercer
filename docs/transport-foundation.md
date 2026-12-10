# Transport foundation — first extraction

Current upstream snapshots (read-only local references):
- Tunnel: https://github.com/SINGING-AKIBA/tunnel/tree/eab32228d73c61d4f03dfdfd2b103cb60c273ad6
- Desktop Commander: https://github.com/wonderwhy-er/DesktopCommanderMCP/tree/d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b (0.3.5, MIT)

## Scope

The first slice adapts Tunnel's four-byte big-endian length framing and full-write loop in internal/msg/msg.go. It deliberately avoids importing Tunnel's full Message, VPN configuration, proxy registry, or dependency graph. The frame layer is payload-agnostic, not a promise of wire compatibility with Tunnel. Limits are explicit: 16 KiB suggested before authentication, 4 MiB maximum. Frame writes must be serialized by the eventual session. Connection deadlines and cancellation are caller responsibilities.

Upstream authorization for development was provided orally per maintainer; written redistribution permission for Tunnel-derived material remains required before public publication. Keep upstream provenance and applicable notices.

## Next transport slice

- Reuse the control + on-demand work-connection pattern in internal/server/server.go and internal/client/client.go where useful; compare with a single multiplexed connection using measurements before committing to a protocol.
- Mandatory verified TLS for control and work streams; no plaintext fallback. Upstream's legacy shared-token path and bare work connections are not acceptable for remote execution.
- Bind every work connection to the authenticated device and the specific session/request; reject late, replayed, and cross-device connections. Bound pending work, concurrent connections and unauthenticated reads; cancel and close on disconnect.
- Reuse bounded jittered reconnect and ownership-safe cleanup. Preserve half-close semantics in byte forwarding; upstream CopyBidirectional closes both ends after either direction finishes, so test delayed replies after EOF before adapting.
- DC stays a local stdio MCP provider; no cloud account dependency, MQTT or Supabase. Validate the official Go SDK's actual supported protocol versions before selecting the gateway contract.
- Do not require WireGuard, UDP, public port forwarding, UI or Mira ID for the first vertical slice. Existing README defines future hosted identity boundary.

## Verification

go test ./...; go vet ./...; go test -race ./...; go test -bench=. -benchmem ./internal/transport

The loopback TCP test verifies real framing only; it does not prove reverse tunneling, authenticated sessions, or end-to-end MCP. Microbenchmarks are not server RSS or network latency.
