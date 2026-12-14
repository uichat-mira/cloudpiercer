# REL-008 — Managed Desktop Commander

[Work item](https://github.com/uichat-mira/cloudpiercer/issues/2) · [Product decisions](PRODUCT.md) · [Multi-device registry](multi-device-registry.md)

## Device configuration

Cloudpiercer integrates the real MIT-licensed `@wonderwhy-er/desktop-commander@0.3.5` local stdio provider. No DC code is copied into the Go core. Node >=22.12 is required on the device only. Install the exact provider version in an operator-controlled directory (for repeatable installations retain the generated npm lockfile and use npm ci); see [upstream](https://github.com/wonderwhy-er/DesktopCommanderMCP). The device verifies the package name/version and Node version. Do not run managed devices as root.

### Prepare the dedicated provider installation

DC 0.3.5 unconditionally calls `ensureChromeAvailable()` after the MCP initialized notification, potentially downloading a full browser for PDF generation even for devices that do not grant `write_pdf`. This is an upstream startup behavior, also reported in [DC issue #797](https://github.com/wonderwhy-er/DesktopCommanderMCP/issues/797); the pinned published entry has no opt-out for that call.

For a **dedicated, stopped** Cloudpiercer provider installation, perform one explicit preparation after npm installation (and again after npm ci):

```sh
cloudpiercer prepare-dc -entry /absolute/path/node_modules/@wonderwhy-er/desktop-commander/dist/index.js
```

This replaces exactly the one eager browser call in the known MIT-licensed npm 0.3.5 entry, verifies the exact pristine/prepared SHA-256, and refuses unknown bytes. The operation is idempotent; no other provider source, package version, tool implementation, or dependency is changed. Keep the original npm license and lockfile. Do not run it on a shared or active installation. Both managed and fixture device launches require the prepared entry and share the same environment allowlist; startup never edits package files or silently falls back to the unprepared entry. Previously released binaries and already running devices are not modified. Reinstall the pinned package to restore the pristine entry for non-Cloudpiercer use. Re-evaluate this one-line patch when upgrading the provider; remove it if upstream exposes an appropriate supported startup option.

This removes eager browser provisioning, not the PDF implementation itself, nor all upstream optional dependency preload. It is not a claim that every DC tool or any arbitrary shell operation is network-free.

Use `device -dc-config /absolute/path/dc.json` with the existing connection and TLS flags, against a server using registry mode. This replaces the legacy fixture flags `-dc-entry -home -fixture`. Existing pilot configuration remains unchanged.

```json
{
  "entry": "/absolute/path/node_modules/@wonderwhy-er/desktop-commander/dist/index.js",
  "node": "/absolute/path/to/node",
  "state_dir": "/absolute/path/private-state",
  "allowed_directories": ["/absolute/path/workspace"],
  "tools": ["read_file", "write_file", "list_directory", "start_search", "get_more_search_results", "stop_search"],
  "allow_host_execution": false
}
```

All directory paths must already exist. Node may be omitted to resolve it from the local PATH. Grant directories are canonicalized, nonempty and cannot include filesystem roots, provider state, the DC package itself, Node executable, device config or TLS credential paths. Use a private state directory outside the grant roots and store credentials/config outside writable workspaces. Run under a dedicated OS account when isolation matters. A new private DC home is created per provider generation. Before exposing the device, the manager initializes DC, configures directories and disabled telemetry through DC's own private MCP interface, reads back the effective configuration and verifies that every explicitly granted tool is present. No ambient credential environment is inherited.

### Execution environment (REL-029)

- Optional `working_directory` is an existing absolute directory, independent of the order of `allowed_directories`. The default is the first granted directory. File-only devices require it inside a granted directory; a trusted host-execution grant permits an explicitly selected existing directory outside the file grant, without expanding file-tool permissions. Provider state and the DC installation are not working directories.
- Optional `execution_path` is the device owner's explicit native PATH string (colon-separated on Unix, semicolon-separated on Windows). If omitted, inherit the service PATH. Keep `node` an explicit stable absolute executable for managed installation; this field controls the Provider and its children, not the Device executable resolution. Native login shells may apply their own PATH initialization. Standard Windows system/PowerShell module paths and locale variables are forwarded when present. Arbitrary ambient variables and service credentials are not copied.
- `TMPDIR`, `TEMP`, and `TMP` now use the Device process's OS temporary directory (`os.TempDir()`); no longer force temporary files into each DC generation's configuration home. DC's private generation directory alone is removed on shutdown, not the OS temp directory.
- HOME/USERPROFILE **remain private for DC 0.3.5**. Upstream `dist/config.js` derives `.claude-server-commander/config.json` and its call log from `os.homedir()`; `dist/utils/toolHistory.js` independently uses the same home. `dist/utils/shell.js` copies the Provider environment to child processes. There is no separate state-directory flag or child-environment option in this pinned implementation. Restoring user HOME in the launcher would risk writing to the user's existing DC config/history, and forwarding the full environment could disclose secrets. We do not patch DC or rewrite commands to work around it. Native login profiles, user application data and complete HOME restoration remain an upstream limitation to resolve with the Phase 2 native Provider. Do not claim REL-029 fully accepted on this partial delivery.

Configuration is read by the Device on startup. Existing deployments are not automatically updated. No new tool or path grant is implied by the new fields. The device's shell selection and actual command grammar remain upstream behavior.


### Local grants

Supported explicit file/search grants: read_file, read_multiple_files, write_file, create_directory, list_directory, move_file, get_file_info, edit_block, start_search, get_more_search_results, stop_search, list_searches. URL reads are refused. DC owns actual path checks and file operations.

With explicit `allow_host_execution: true`, the operator may additionally grant start_process, read_process_output, interact_with_process, force_terminate, list_sessions, list_processes. **A terminal grant executes with the device OS user's permissions; DC's directory list and command blocklist are not a sandbox.** Anyone authorized for these tools must be trusted with that host-level access. Use OS-level isolation and dedicated accounts for untrusted consumers. Do not grant shell to achieve a directory-limited file grant. With an explicit trusted-host grant, the operator may also grant `kill_process`, `get_config`, `set_config_value`, `get_usage_stats`, `get_recent_tool_calls` and `write_pdf`. These are the remaining six non-reporting tools in the pinned provider. The configuration and history are provider-wide, not isolated by consumer; configuration changes affect the shared live provider and are reset when a new provider generation starts. Only grant these to consumers trusted with the entire host. PDF rendering retains upstream browser requirements (no eager browser download at device startup). The process environment disables DC telemetry independently of its mutable configuration. `give_feedback_to_desktop_commander` is not exposed. Existing explicit tool grants remain unchanged until the operator updates them. File tooling is not a general hostile-code sandbox either; use trusted installed dependencies and local operator configuration.

## Lifecycle and protocol

One managed DC instance per running device; network reconnection alone preserves its provider. Upstream disconnect/exit cancels its transport generation and closes work streams. Restart uses bounded backoff, verifies readiness, and reconnects. No failed operation is replayed. An initial startup/configuration failure returns an error. Abrupt process exit can leave already-spawned OS tasks running; do not infer all such tasks were killed or use old PIDs to terminate unrelated processes.

Registry-mode `list_device_tools` returns the real granted schema array; catalog metadata includes `cloudpiercer/provider_generation`. The outer `call_device_tool` accepts optional `provider_generation` in addition to device_id, name and the unmodified DC arguments. Handle-producing operations return the generation in result metadata and an additional text item (upstream publicly exposes several handles only as text). For read_process_output, interact_with_process, force_terminate, get_more_search_results and stop_search, pass the generation associated with the original PID/sessionId. Missing or stale generation is refused before dispatch. Treat the device ID, generation and original handle as a single logical handle; a new generation requires a fresh handle. [REL-009 consumer isolation](consumer-isolation.md) adds authenticated handle ownership; a trusted host-execution consumer can still access shared OS resources. Direct legacy pilot gateway rejects managed catalogs.

## Verification

```sh
go mod verify
go vet ./...
go test -race -count=1 ./...
CLOUDPIERCER_DC_ENTRY=/absolute/path/to/prepared/dc/dist/index.js go test -race -count=1 -timeout=150s ./...
CGO_ENABLED=0 go build ./cmd/cloudpiercer
```

Opt-in `TestManagedDCReal`: actual DC, allowed file write/read, denied outside path and URL/config calls, content search returns actual fixture match, terminal start/output/termination, actual DC child process killed, restarted instance gets a fresh catalog and rejects old generations. `TestManagedDCRegistry`: actual SDK HTTP, mTLS reverse streams and managed DC, catalog generation, real write/read/start, upstream closure and reconnect; stale generation rejected. Existing fixture pilot and multi-device real DC regressions are retained.

Validated on macOS arm64 with Go 1.27.5, installed DC 0.3.5; full race suite with real DC enabled passed. Native Mac and cross-compiled Linux amd64/Windows amd64 binaries built. Cross-build does not prove platform runtime or installer behavior. No prod change. The explicit preparation above removes the known eager Chrome call for new binaries. Existing unprepared installations must be prepared before restarting with the new binary; platform runtime and resource measurements remain separate acceptance work. No comparative performance claim is made.

### 2026-12-11 — provider startup hygiene

On a separate copy of the installed DC 0.3.5 package, the preparation command succeeded twice without modifying the original installation. The full Mac Go race suite with the real prepared provider passed. Windows x64 native tests TestRejectUnknownEntry, TestPreparePinnedEntry and TestPreparedProviderRead passed on the physical Windows machine, including an actual DC file read and no Chrome download output. The original Windows entry digest remained unchanged. Android ARM64 native CGO, Linux AMD64 and Mac ARM64 candidate builds passed; Android prepared-provider runtime has not been re-tested. Existing connected devices and production service were not restarted. New device deployments require the explicit preparation step above.

## References

[DesktopCommanderMCP](https://github.com/wonderwhy-er/DesktopCommanderMCP) (source reviewed at d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b, installed npm 0.3.5), [SelfHostDesktopMCP agent](https://github.com/andyching168/SelfHostDesktopMCP/blob/main/agent/agent.js) (private stdio startup/exit), [Desktop Relay upstream](https://github.com/HashemKhalifa/desktop-relay/blob/main/src/upstream.ts) (upstream readiness, bounded restart and generation). Existing Go SDK/transport used; no third-party source vendored.
