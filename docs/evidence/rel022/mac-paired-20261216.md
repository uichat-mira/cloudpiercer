# REL-022 Mac paired CLI evidence — 2026-12-16

Scope: two actual Device processes, one physical Mac, isolated standalone
loopback Server, two independent fixture bearer grants. This is a short paired
read-only smoke/burst comparison, not two physical devices, real ChatGPT/Mira/
Codex acceptance, MID, sustained throughput, long-run RSS or full T4.

## Version and environment

- Candidate RC.1 darwin-arm64 archive from b0cdf0ac3a367a2db8042162c22a8dce9d33045b,
  archive SHA256 bce14dffd4611f743cf1db436cbd7289be359153fbd67780c59bd24be8d39983,
  extracted executable SHA256 b0a96a0a66f4119b628be5645b74c3cff6f1e55204edbd3de377d02c0947a91b.
- Control: git archive of prod 76a491a9825ae37e4a15858de6415cf517a8903b,
  CGO_ENABLED=0 go build -o control ./cmd/cloudpiercer, SHA256
  c1129f28ce890484702e0beea29c0f93ccfea7e852815a6048729ac3b22417c1.
  Same control binary serves Server and smoke on both sides. Build from archive
  lacks embedded Git metadata; source SHA pinned separately.
- DC 0.3.5 source d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b, Node 22.23.2,
  isolated copied dist/index.js prepared via control prepare-dc, SHA256
  4544bd2eaf1d35f69e3b53dff2a7bcc7be04b9562d56aabc0734614159de5a29.
  Installed node_modules shared read-only from the fixed oracle checkout.
- Apple M2, 8 GiB, macOS 26.6 (25G72), Go 1.27.5 arm64. No OS reboot or cache
  flushing; process cold start with fresh state directory. Same hardware and
  loopback transport, alternating sides native/control, control/native,
  native/control. No production changes.

## Workload and reproduction

Follow docs/private-trial.md and docs/multi-device-registry.md: generate a
disposable 1-day CA, server cert with IP SAN 127.0.0.1/serverAuth and two
distinct clientAuth device certs. Each device gets a separate work and state
directory. Create work/fixture.txt with unique marker (REL022 fixture A or B);
grant read_file only. Use two random token files, both explicitly authorized
to a and b, and distinct certificate pins. Never use production credentials.

Start the control Server once:
```sh
control server -work 127.0.0.1:<port> -http 127.0.0.1:<port> \
  -cert server.pem -key server.key -ca ca.pem -registry registry.json
```
For each side and each round, start a then b using that side's executable:
```sh
device-binary device -connect 127.0.0.1:<work-port> \
  -cert a.pem -key a.key -ca ca.pem -dc-config <absolute-config>
control smoke -url http://127.0.0.1:<http-port>/mcp \
  -token-file a.token -device-id a -fixture <absolute-a-work>/fixture.txt
```
Configs use state_dir (fresh per side/round), allowed_directories (one
work directory), working_directory (same work dir) and tools=["read_file"].
Control also specifies absolute prepared entry and node; native omits both.
No explicit native override: RC.1 default is tested. Launch-to-first-correct
smoke measured with monotonic clock, polling failed smoke at 20ms intervals
until success or 20s budget. Failed readiness polls are not included in
success counts or latency samples, and their count was not captured.

Once both devices are ready, sample each Device process tree with ps
-axo pid=,ppid=,rss= (sum root plus recursively discovered descendants, KiB).
Single idle snapshot per process, not peak or time series. Run ten serial
a->a smoke calls, then four separate four-request concurrent batches via
four Python ThreadPoolExecutor workers. Jobs per batch:
1:1 a->a x4; 1:N a->a/a->b twice; N:1 a->a/b->a twice;
N:N a->a,a->b,b->a,b->b. Each smoke launches the SAME control consumer CLI,
initializes SDK, discovers catalog and reads the explicit fixture. Check exit
code and expected marker for every success. Measure monotonic time immediately
before subprocess launch through exit; measure whole batch from scheduling
to all four results. Gracefully interrupt both Device processes before the
next side. Stop isolated Server after the third round. The smoke processes
overlap in scheduling; per-provider execution intervals not instrumented.
Independent credentials do not mean independent client products.

## Results

[Raw samples](mac-paired-smoke-20261216.json), 84 successful reads per side
(6 cold readiness successes, 30 serial, 48 burst), all expected markers.
Ordinary median (average middle values for even n); serial p95 nearest rank.
No failed measured post-readiness reads. Failed polls before readiness not
counted. Short burst rates are not steady-state throughput.

| Metric | Native | Control |
| --- | ---: | ---: |
| Cold first correct smoke, median ms (n=6) | 51.86 | 538.98 |
| Device tree idle RSS median MiB (n=6) | 21.47 | 173.14 |
| Serial complete smoke p50 ms (n=30) | 11.24 | 15.09 |
| Serial complete smoke p95 ms (n=30) | 12.32 | 17.37 |
| 1:1 four-call batch median ms (n=3) | 15.39 | 21.25 |
| 1:N batch | 15.54 | 20.94 |
| N:1 batch | 15.20 | 20.16 |
| N:N batch | 15.02 | 21.32 |

## Local SDK high-hit check, separate layer

Reused TestREL018HighHitResources with the same fixed 200,000-hit fixture:
```sh
go test -c -o /tmp/localprovider.test ./internal/localprovider
export CP_REL018_HEAVY=1 CP_DC_ORACLE=1 CP_DC_CHECKOUT=<fixed-source-checkout> CP_DC_NODE=<node>
/usr/bin/time -l /tmp/localprovider.test -test.v -test.count=1 -test.timeout=90s \
  -test.run '^TestREL018HighHitResources$/^native$'
# Repeat with upstream; alternate order in round 2. Three rounds each.
```
[Observed timing/RSS lines](mac-highhit-20261216.log). All six pass.
Elapsed medians native 1.535s / upstream 0.675s; macOS time -l maximum RSS
medians 26,722,304 / 222,887,936 bytes. This RSS metric is the OS time
command's maximum resident set size, not a synchronized process-tree sum,
and must not be mixed with the separate CLI idle tree samples. Elapsed
includes poll/tail check and GC per existing fixture; not exact search engine
completion instant. First native round slower (4.089s); retained in data.
Raw full logs archived locally alongside CLI samples and checksums.

Remaining: physical multi-device / distinct real MCP clients and formal
network/per-operation latency, long-running throughput/RSS, actual rollback,
paired platform evidence. Windows ordinary-user tree gap remains separate
and is not a prerequisite for these experiments. Android Termux not in scope.
