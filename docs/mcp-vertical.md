# MCP vertical slice

## Scope and protocol

Go SDK github.com/modelcontextprotocol/go-sdk v1.9.1 provides the standard Streamable HTTP MCP gateway (using the SDK’s native protocol negotiation, including 2026-07-28 and 2025-11-25) and stdio client for a local MCP provider. The device maintains one provider session. Each gateway catalog request or tool invocation travels over a single on-demand, mutually authenticated TLS work stream. The bounded internal request/response frames are not a public MCP protocol.

Provider grants are enforced at the device; the gateway registers only the provider's granted tool definitions, preserving their schemas. No tool grants are inferred from connection identity. The caller of the gateway must authenticate and authorize the consumer and select the appropriate transport session before serving it. The catalog is a snapshot; session replacement, catalog changes and authorization changes require explicit handling before a public deployment.

## Verification

Use the dedicated DC installation prepared as described in [managed-dc.md](managed-dc.md).

The opt-in TestDesktopCommanderVertical uses loopback TCP and HTTP, disposable certificates, a temporary home and a fixture file. It launches the actual DC stdio process, disables telemetry, points feature-flag fetch to loopback, and grants only read_file. No global config or live user files are used.

```sh
CLOUDPIERCER_DC_ENTRY=/absolute/path/to/prepared/desktop-commander/dist/index.js \
  go test -run '^TestDesktopCommanderVertical$' -v -count=1 -timeout=110s ./internal/transport
go test ./...
go test -race ./...
go vet ./...
```

2026-12-10, Mac arm64, Go 1.27.5: actual installed DC 0.3.4 passed list and read_file through standard HTTP MCP 2026-07-28, the TLS reverse stream and local stdio; an ungranted start_process call was rejected. Test body elapsed 0.95 seconds, not a network throughput or per-call benchmark. DC 0.3.5 also passed the same real integration test (0.96 seconds).

## Scope of evidence

This local test is historical and remains a regression, not a substitute for the public deployment, actual device pairing or MID/third-party client acceptance. Current public evidence is recorded in [mid-integration.md](mid-integration.md); provider startup and grants are documented in [managed-dc.md](managed-dc.md). The DC npm dependency is installed separately on the device, not on the Go server.
