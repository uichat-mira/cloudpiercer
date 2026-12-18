# REL-009 — Concurrent consumers and handle ownership

[Work item](https://github.com/uichat-mira/cloudpiercer/issues/3) · [Product decisions](PRODUCT.md) · [Managed DC](managed-dc.md)

## Consumer boundary

The Go SDK's 2026-07-28 stateless Streamable HTTP protocol uses request-scoped sessions rather than MCP session IDs. Each authenticated registry grant receives a server-generated, opaque consumer identity for the handler lifetime. It is never accepted from an external tool argument or derived from a JSON-RPC ID. Independent clients must have independent credentials; clients sharing a credential share its ownership. MID-issued credential/session identity is REL-010 work. Server restart invalidates earlier ownership; re-create handles rather than guessing identity or reusing old state.

Each request resolves its explicit authorized device, then opens an independent bounded work stream. The existing transport's 16 active/pending work-stream limit per device remains. MCP SDK correlation is retained; progress uses a fresh upstream token per call, a bounded 16-event queue on that work stream, and the original downstream token on its own request. Intermediate progress is best-effort when backpressured. Closing the HTTP request propagates cancellation through the work stream to the SDK call on the device. It does not promise an already-started OS process has stopped or undo side effects. Unknown results must not be replayed. No global consumer selection or shared cancellation map keyed by downstream JSON-RPC ID.

## Native handle ownership

Managed DC associates a process PID or search session ID with the consumer that successfully created it, within the exact provider generation. Generation plus the original native handle are necessary, but not sufficient without matching authenticated ownership. DC 0.3.5 removes structured facts from several public responses, so only its anchored first text header is parsed. Arbitrary process output cannot create an ownership record. For REL-030, process and search ledgers each have a 4096-entry/reservation bound; the original shared quota caused expired search history to exhaust terminal creation. DC 0.3.5 search IDs are monotonic-counter plus timestamp within a provider lifetime. Search entries are reclaimed on explicit native not-found or absence in a successful native listing, including reconciliation when search capacity is reached. Completion and stop alone do not remove a search because DC retains its final results until its periodic cleanup. Native PID tombstones are still retained to prevent reissuing an ambiguous PID. Process creation is synchronized against PID handle operations using the SDK's already-present x/sync dependency; unrelated file/search work and independent PID operations can proceed in parallel. Observed PID recycling invalidates the ambiguous handle. If creation returns a transport error, missing result or unrecognized handle, native PID operations fail closed until the operator re-establishes the provider generation. Other file/search calls and already-running OS work are not automatically terminated. This is a conservative limitation of the upstream native PID API, not a general OS sandbox.

Remote list_sessions filters the actual native active-session snapshot to the authenticated consumer; completed process output remains readable by the original handle while DC retains it. Remote list_searches filters the native listing to owned search IDs and reports status unverified: DC interpolates arbitrary patterns into the text, so only conservative ID presence is interpreted. No foreign pattern or listing content is returned. Listing failure is explicit, never treated as an empty snapshot. Search creation and reconciliation cannot race. Native input schemas remain unchanged. The owner field is internal, carried on verified device work streams. Process/search handles cannot be exchanged across consumers or devices. Host execution remains an explicit trusted grant; an authorized arbitrary shell can access shared OS resources and is not contained by these logical boundaries.

Managed catalogs advertise scoped-handle support. The gateway checks this against the exact live transport session; earlier managed devices lacking the capability are rejected, including calls made without listing tools first. Upgrade managed Server/Device together. The original legacy fixture-only path is retained.

## Verification

```sh
go vet ./...
go test -race -count=1 ./...
CLOUDPIERCER_DC_ENTRY=/absolute/path/to/prepared/dc/dist/index.js go test -race -count=1 -timeout=150s ./...
CGO_ENABLED=0 go build ./cmd/cloudpiercer
```

- TestManagedDCRegistry: distinct real MCP consumers, concurrent calls into one real DC, foreign PID read/terminate and search read rejected, foreign listing filtered, owner follow-up allowed, provider reconnect rejects old generation.
- TestMultiDeviceRealDC: two distinct real DC providers/certificates on the Mac, two independent grants concurrently call both devices, correct fixture result; existing offline/unauthorized/reconnect tests remain.
- TestConcurrentProgressCancellation: deterministic MCP upstream tool (not DC), real SDK/HTTP/mTLS/work streams, equal downstream JSON-RPC IDs and progress tokens, correctly remapped progress; A cancellation reaches only its upstream call and B completes.
- TestNativeHandleOwnership and TestHandleCreationWaitIsCancelable: header parsing, observed reuse, uncertainty quarantine, parallel handle reads and cancellable creation wait.
- Existing transport capacity and disconnection tests retained.

Mac arm64 Go 1.27.5, DC 0.3.5; two device instances on one Mac are not two physical machines. Native Mac and cross-build Linux amd64 checks, not a Windows/Linux runtime or third-party consumer compatibility proof. Real DC does not guarantee progress emission or immediate termination of commands when RPCs cancel; the deterministic upstream test verifies routing and cancellation plumbing. No performance benchmark or production rollout. Independent authenticated credential identity is the current boundary, not arbitrary sessions sharing one token. Full MID and third-party authentication/client verification remain subsequent work.

## References

[Desktop Relay session.ts](https://github.com/HashemKhalifa/desktop-relay/blob/main/src/session.ts) and [upstream.ts](https://github.com/HashemKhalifa/desktop-relay/blob/main/src/upstream.ts): request-local progress, cancellation, generation. [Private Desktop MCP mcp-hub.mjs](https://github.com/KFCheems/private-desktop-mcp/blob/main/core/mcp-hub.mjs): cancel routing. [DesktopCommanderMCP](https://github.com/wonderwhy-er/DesktopCommanderMCP) native session maps and response headers at reviewed d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b / installed npm 0.3.5. No upstream source copied; reuse existing Go SDK and transport.

## REL-030 workload limits

DC 0.3.5 permits native terminal waits up to 50 seconds and reads files up to 10 MiB. The gateway retains 30 seconds for ordinary calls and allows 65 seconds for the three terminal wait operations, including stream opening and delivery. Request frames remain bounded at 4 MiB; result frames at 16 MiB; the local SDK decoder at 32 MiB. Oversized results within the decoder ceiling fail the individual call, with advice to use smaller pages/batches. Above the decoder ceiling the SDK can still disconnect and trigger provider restart. No automatic replay is introduced. Connection/work-stream limits remain unchanged.

For real-provider load regression, run the managed DC integration test with the prepared pinned DC installation and CLOUDPIERCER_REL030_LARGE=1 and CLOUDPIERCER_REL030_LONG=1. These opt-in cases exercise 5 MiB file reads, concurrent consumers, rejection of an 18 MiB aggregate response without losing the provider, and a 34-second terminal wait. Heap snapshots are from the Go test process, not peak or deployed system RSS.

## Native terminal sessions

Native uses the existing numeric `pid` argument as a generation-local session handle. Pass the first ID from the start response to read, interact and force-terminate. The separate OS PID is diagnostic and matches list_processes. IDs start above the OS PID range and are allocated before waiting for initial output. Neither cancellation nor OS PID reuse can redirect a stale handle. Only acknowledged sessions are bound to a consumer. Unknown starts are never replayed and do not block unrelated terminal calls. At capacity the gateway reconciles against the in-process store, including readable completed sessions. An active-only listing cannot establish eviction.

## REL-030 remaining Classic PID limitation and Phase 2 handoff

The pinned DC terminal map is keyed by recyclable OS PID. Its public active list cannot identify a process incarnation, and an acknowledged completion is not proof that a PID will never be reused. The current consumer contract combines device, provider generation, native PID and authenticated owner; a stale call from the same owner cannot be distinguished from a new call to the same PID after reuse. Removing PID tombstones or trusting elapsed time would therefore allow stale operations. Keep the 4096 process-entry ceiling and explicit collision rejection in Phase 1.5; this is a known lifetime limit, not a completed reclamation result. A missing creation result can also hide a late creation, so terminal quarantine cannot be safely lifted on a subsequent list alone. Re-establishing a provider generation invalidates all its earlier handles; it is not a transparent per-consumer recovery and must not be triggered merely to replay a request.

Phase 2 acceptance contract: expose a generation-scoped, non-reused process incarnation identifier that is independent of native OS PID, bind it to the authenticated consumer, and use that identity for read/input/termination. Preserve native PID only as diagnostic information. Retire completed entries only once their result-retention contract expires; bound live/retained entries, not lifetime creation count. Demonstrate same-owner stale-handle denial after forced PID reuse, cross-owner denial, successful unrelated work during unknown creation, bounded terminal recovery without replay/foreign termination, and repeated creation beyond the former 4096 lifetime limit. This contract requires native-provider lifecycle evidence; do not treat Phase 1.5 conservative refusal or simulated reuse as proof of lossless recovery.
