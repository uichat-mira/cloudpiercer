# Transport foundation — first extraction

Current upstream snapshots (read-only local references):
- Tunnel: https://github.com/SINGING-AKIBA/tunnel/tree/eab32228d73c61d4f03dfdfd2b103cb60c273ad6
- Desktop Commander: https://github.com/wonderwhy-er/DesktopCommanderMCP/tree/d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b (0.3.5, MIT)

## Scope

The first slice adapts Tunnel's four-byte big-endian length framing and full-write loop in internal/msg/msg.go. It deliberately avoids importing Tunnel's full Message, VPN configuration, proxy registry, or dependency graph. The frame layer is payload-agnostic, not a promise of wire compatibility with Tunnel. Initial limits were 16 KiB before authentication and 4 MiB per frame. REL-030 retains 16 KiB control and 4 MiB request bounds, with a separate 16 MiB result bound. Frame writes must be serialized by the eventual session. Connection deadlines and cancellation are caller responsibilities.

Upstream authorization for development was provided orally per maintainer; written redistribution permission for Tunnel-derived material remains required before public publication. Keep upstream provenance and applicable notices.

## Reverse transport slice

- Implemented the control + on-demand work-connection pattern from upstream internal/server/server.go and internal/client/client.go. Multiplexed transport remains unselected pending comparative measurements.
- Mandatory verified TLS for control and work streams; no plaintext fallback. Upstream's legacy shared-token path and bare work connections are not acceptable for remote execution.
- Bind every work connection to the authenticated device and the specific session/request; reject late, replayed, and cross-device connections. Bound pending work, concurrent connections and unauthenticated reads; cancel and close on disconnect.
- Reuse bounded jittered reconnect and ownership-safe cleanup. Preserve half-close semantics in byte forwarding; upstream CopyBidirectional closes both ends after either direction finishes, so test delayed replies after EOF before adapting.
- DC stays a local stdio MCP provider; no cloud account dependency, MQTT or Supabase. Validate the official Go SDK's actual supported protocol versions before selecting the gateway contract.
- Do not require WireGuard, UDP, public port forwarding, UI or Mira ID for the first vertical slice. Existing README defines future hosted identity boundary.

## Verification

go test ./...; go vet ./...; go test -race ./...; go test -bench=. -benchmem ./internal/transport

The loopback TCP test verifies real framing only; it does not prove reverse tunneling, authenticated sessions, or end-to-end MCP. Microbenchmarks are not server RSS or network latency.

## Implemented reverse connection contract

- One outbound persistent TLS 1.3 control connection per verified client certificate. Both control and work connections verify peer certificates. No public listener or service executable is shipped in this slice.
- The transport principal is the SHA-256 fingerprint of the verified leaf certificate, **not** a stable device identity, user ID, enrollment record, or authorization grant. The caller provisions credentials and authorizes access before looking up a session and opening a stream. Hosted identity ownership follows the README; no Mira ID implementation or enrollment database is introduced.
- Control first frame: control; server returns ready with a cryptographically random session nonce. Server sends open with session and single-use 256-bit request nonce. Device opens a new TLS connection, sends work with those nonces, receives ready, then uses the raw TLS byte stream. No automatic work replay.
- Duplicate control sessions are rejected. Work claims require the same verified certificate, live session nonce, pending request and a single claim; expired or disconnected requests are rejected. The caller's context bounds opening; the caller closes successful streams. Cancellation, control disconnect and server shutdown release pending and active streams. The local work handler must cooperate with cancellation and stream closure.
- Limits: 256 accepted connections total, 16 concurrent pending/active work streams per session, 16 KiB control messages, 5 s handshake/first-frame/write limit, 10 s open limit, 15 s heartbeat, 45 s read timeout. Reconnect uses exponential delay capped at 30 s plus up to 1 s jitter.
- This internal prototype is not a public protocol contract or an MCP gateway. No enrollment, CA issuance/rotation/revocation integration, production policy, remote shell, arbitrary port targets or internet deployment. Actual server RSS, network latency, and cross-device benchmarks remain open.
