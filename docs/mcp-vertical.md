# MCP vertical slice

## Scope and protocol

Go SDK github.com/modelcontextprotocol/go-sdk v1.9.1 provides the standard Streamable HTTP MCP gateway (2026-07-28) and stdio client for a local MCP provider. The device maintains one provider session. Each gateway catalog request or tool invocation travels over a single on-demand, mutually authenticated TLS work stream. The bounded internal request/response frames are not a public MCP protocol.

Provider grants are enforced at the device; the gateway registers only the provider's granted tool definitions, preserving their schemas. No tool grants are inferred from connection identity. The caller of the gateway must authenticate and authorize the consumer and select the appropriate transport session before serving it. The catalog is a snapshot; session replacement, catalog changes and authorization changes require explicit handling before a public deployment.

## Verification

The opt-in TestDesktopCommanderVertical uses loopback TCP and HTTP, disposable certificates, a temporary home and a fixture file. It launches the actual DC stdio process, disables telemetry, points feature-flag fetch to loopback, and grants only read_file. No global config or live user files are used.

```sh
CLOUDPIERCER_DC_ENTRY=/absolute/path/to/desktop-commander/dist/index.js \
  go test -run '^TestDesktopCommanderVertical$' -v -count=1 -timeout=110s ./internal/transport
go test ./...
go test -race ./...
go vet ./...
```

2026-12-10, Mac arm64, Go 1.27.5: actual installed DC 0.3.4 passed list and read_file through standard HTTP MCP 2026-07-28, the TLS reverse stream and local stdio; an ungranted start_process call was rejected. Test body elapsed 0.95 seconds, not a network throughput or per-call benchmark. DC 0.3.5 also passed the same real integration test (0.96 seconds).

## Non-goals and gaps

This is a local integration prototype, not a production or public service. The private trial CLI is documented in private-trial.md. No publicly exposed endpoint, Mira ID implementation, hosted consumer identity adapter or persisted authorization policy is shipped. The integration test is opt-in and default test runs do not prove actual DC interoperability. Device credential lifecycle, reconnect-aware gateway routing, catalog refresh, interruption of in-flight provider calls on consumer cancellation, richer MCP capabilities, remote resource measurements and cross-machine E2E remain open. Do not expose this handler before implementing a real authentication and authorization boundary. No DC source is copied; the DC npm dependency is installed separately on the device, not on the Go server.
