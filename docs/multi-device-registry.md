# REL-007 — Multi-device registry and explicit routing

Contract: [REL-007](https://github.com/uichat-mira/cloudpiercer/issues/1). Product scope remains [PRODUCT.md](PRODUCT.md). The existing production single-device pilot is unchanged; this is a dev candidate with narrow fixture-only device grants.

## Configuration

Use `server -registry /absolute/path/registry.json` instead of both `-device-pin` and `-token-file`. Other TLS, listener and proxy flags retain their existing meanings. Example (replace placeholders with real operator-controlled pins and token files, never commit credentials):

```json
{
  "devices": [
    {"id": "mac", "pin": "<64 hex SHA-256 leaf certificate fingerprint>"},
    {"id": "linux", "pin": "<different 64 hex SHA-256 leaf certificate fingerprint>"}
  ],
  "consumers": [
    {"token_file": "agent-a.token", "devices": ["mac", "linux"]},
    {"token_file": "agent-b.token", "devices": ["linux"]}
  ]
}
```

Token files contain independent 32-byte random hex tokens; relative paths are relative to the registry file. Keep registry and credential files outside the repository, readable only by authorized operators/service users. Explicit registration, not a second account system: a stable device ID maps to one verified TLS leaf credential; normal CA verification remains mandatory. A CA-signed but unregistered device is rejected before registration. Duplicate IDs, certificate pins, token grants, missing grants, unknown devices and mixed legacy/registry flags are rejected. Registry is immutable for the server lifetime; enrollment, credential rotation/revocation lifecycle and MID are REL-010 work, not implemented here.

## MCP surface

One standard Streamable HTTP endpoint `/mcp`, bearer authentication unchanged. Registry mode uses three stable tools:
- `list_devices`: returns only currently authorized, bound devices, including offline devices. For example:
  ```json
  [{"device_id":"work-a","online":true,"name":"工作站","os":"darwin","arch":"arm64"},
   {"device_id":"work-b","online":false,"name":"工作站","os":"windows","arch":"amd64"}]
  ```
  Use the exact `device_id` for discovery and calls. A display name can change or repeat. The next list reflects the current owner override or reported host name. Without either, the name is `设备 ` plus the last eight ID characters (or the whole ID if shorter). Missing OS or architecture is an empty string. Revoked credentials disappear instead of appearing offline.
- `list_device_tools {device_id}`: actual allowed DC tool schemas from that device.
- `call_device_tool {device_id, name, arguments}`: explicit device ID and unchanged upstream arguments; returns the real provider result.

This is a minimal multi-device routing surface for REL-007. It does not replace DC tools or commit the final multi-device disclosure UX. No shared current device, no offline fallback; missing, unknown or duplicated routing keys are rejected. The request is bound to the specific live transport session, not a reconnecting alias. Device-local fixture authorization still applies. Provider lifecycle and tool disclosure productization are REL-008; [Consumer isolation and cancellation](consumer-isolation.md) are implemented in REL-009.

Legacy `-device-pin` + `-token-file` continues exposing the original `read_file` directly, with the catalog tied to the exact live session. The existing public Host/CORS guard, TLS, nonce, frame limits and reverse-stream concurrency remain intact.

With an authorized local configuration and isolated fixture, use:
```sh
cloudpiercer smoke -url "$MCP_URL" -token-file "$TOKEN_FILE" -device-id mac -fixture "$FIXTURE"
```
Omit `-device-id` for legacy single-device smoke.

## Verification

```sh
go vet ./...
go test -race -count=1 ./...
CGO_ENABLED=0 go build ./cmd/cloudpiercer
CLOUDPIERCER_DC_ENTRY=/absolute/path/to/prepared/dc/dist/index.js go test -race -run '^(TestMultiDeviceRealDC|TestDesktopCommanderVertical)$' -v -count=1 -timeout=110s ./internal/transport
```

The ordinary multi-device integration test executes the actual SDK, mTLS, reverse work streams, registry and HTTP gateway with a restricted test Provider. The opt-in variant substitutes two real DC subprocesses with distinct disposable homes, fixture markers and certificates. Tests cover authorized discovery and calls, unregistered CA-signed certificate rejection, duplicate connection rejection, cross-device fixture/tool rejection, missing/ambiguous targets, offline status and reconnect without disturbing the other device.

The dev verification ran on macOS arm64 with pinned DC v0.3.5. Two independently credentialed device instances ran on one Mac; this is not two physical devices or public WAN acceptance. No change to production or unrestricted tool grant.

## Community references

Reviewed [SelfHostDesktopMCP gateway/server.js](https://github.com/andyching168/SelfHostDesktopMCP/blob/main/gateway/server.js) and [Private Desktop MCP core/mcp-hub.mjs](https://github.com/KFCheems/private-desktop-mcp/blob/main/core/mcp-hub.mjs): explicit target selection, per-device request correlation, online state and authorization. Implementation extends the existing Go registry/SDK rather than copying source or adding another transport. No third-party source was vendored in this change.


### Standard MCP tool annotations

The top-level routed catalog declares the two discovery operations
(`list_devices`, `list_device_tools`) as read-only and the generic
`call_device_tool` operation as potentially destructive and open-world.
The latter may execute any granted DC operation, so it must not advertise
read-only behavior based on a particular argument. The nested device
catalog preserves upstream annotations. These are advisory MCP hints,
not new permissions or client approval decisions. Per-operation top-level
disclosure is a separate routing-contract change; this patch preserves the
existing three-tool interface and device/provider generation boundaries.
