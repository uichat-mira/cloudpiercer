# REL-019 · 输出记录与本地生命周期

[本地会话组件与 #13 验收矩阵](session.md) 汇总宿主交接、状态与游标、并发清理、Linux 真实 PTY 回归和跨平台编译记录，逐项列出仍未验证的行为。

[第三轮 · 固定 Unix 夹具](unix.md) 汇总等待续读、真实 Linux PTY 双向回显、退出和协作回收、前两轮回归及 macOS 仅编译证据。下文保留前两轮的独立范围与受测提交。

## 第一块 · 单条记录和游标

[任务 #13](https://github.com/uichat-mira/cloudpiercer/issues/13) 的第一块，沿用[二期合同](../../phase2-provider.md)。基线 `35b72ba973f0aced7f409d8642e6a34f666f748b`。本轮只验证 [internal/outputlog](../../../internal/outputlog) 对合成文本块、起止时刻和数字退出码的处理。该包和测试均不执行命令。下面的 DC 列来自源码和测试断言，Go 列来自本地合成测试。没有上游运行差分或整卡验收。

### 固定依据与逐项对照

Desktop Commander 0.3.5，提交 `d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b`，© 2024–2025 Eduard Ruzga and Desktop Commander Contributors，[MIT 全文](../rel016/LICENSE)。按原版[行缓冲与分页函数](https://github.com/wonderwhy-er/DesktopCommanderMCP/blob/d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b/src/terminal-manager.ts#L468-L657)移植可独立验证的行为。合成事件及逐页期望保存在[游标测试](../../../internal/outputlog/cursor_test.go)、[保留与清理测试](../../../internal/outputlog/record_test.go)和[并发测试](../../../internal/outputlog/concurrent_test.go)。

| DC 源码或断言 | Go 合成事件与已核对结果 |
|---|---|
| [read-completed-process](https://github.com/wonderwhy-er/DesktopCommanderMCP/blob/d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b/test/test-read-completed-process.js#L25-L67) 的两次退出后首读，[process-pagination 第 5 例](https://github.com/wonderwhy-er/DesktopCommanderMCP/blob/d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b/test/test-process-pagination.js#L178-L194) 的完成状态与用时 | `TestReadCompletedOutput` 在退出通知后分别读到 `SUCCESS MESSAGE` 和 `IMMEDIATE OUTPUT`。合成耗时 250 和 0 毫秒。另测退出码 7、耗时 37 毫秒。读完后仍有退出信息。 |
| [process-pagination 第 1 例](https://github.com/wonderwhy-er/DesktopCommanderMCP/blob/d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b/test/test-process-pagination.js#L63-L83) 的连续读取，[退出后沿用原记录](https://github.com/wonderwhy-er/DesktopCommanderMCP/blob/d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b/src/terminal-manager.ts#L35-L45) | `TestContinueAcrossExit` 先读 tick0、tick1，限一行再读 tick2。退出后继续读 tick3，迟到的 late 单独可读，耗时固定为 129 毫秒。`TestExitBeforeAnyText` 覆盖空记录先退出。 |
| [第 2～4 例](https://github.com/wonderwhy-er/DesktopCommanderMCP/blob/d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b/test/test-process-pagination.js#L92-L172) 的正偏移、尾读和长度限制 | `TestExplicitPagesPreserveCursor` 在 10 行中从 5 读 3 行得到 line5～7，余 2。20 行的 -5 读到 line15～19，限长 2 时只读 line15、16，余 3。100 行从 1 读 10 行，余 89。续读位置一直停在上次消费的两行之后。 |
| [第 7～8 例](https://github.com/wonderwhy-er/DesktopCommanderMCP/blob/d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b/test/test-process-pagination.js#L250-L315) 的复读与末尾 LF | `TestAbsoluteRereadAfterConsumption` 消费 5 行后从 1 复读 data1～3，续读仍为空。`TestTrailingNewlineCounts` 的 `done\n` 只计 1 行，先后续读 1、0 行，-5 返回 1 行。退出后续读和从 1 读 5 行均为空，余 0。 |
| [输出缓冲回归](https://github.com/wonderwhy-er/DesktopCommanderMCP/blob/d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b/test/integration/terminal-output-buffer-leak.js#L90-L119) 要求报告淘汰、保留新标记、限制缓冲 | `TestByteBudgetAndCursorRebase` 填满 256 KiB，退出后追加 `END\n`，淘汰 1 行。已读 3 行的游标从保留区 2 继续，慢读者从 0 继续。尾读可见 END。`TestBlankLineBudgetAndWrap` 用空行使环形缓冲多次回绕，累计淘汰 8193 行且保留新标记。这里验证行游标，未验证原版字符快照和事件循环性能。 |

### 调用与边界

- `New(start)` 建立一份记录，`Append(text)` 按到达顺序写入已解码的普通文本，`RecordExit(at, code)` 只接受一次有效通知。早于起点和重复通知均被拒绝。返回页的 `Exit != nil` 表示已收到通知，即使退出码为 0 或没有输出。耗时用输入时刻之差取整毫秒，无墙钟等待。
- 每次 `Cursor()` 都得到独立进度。`Read(0, length)` 立即续读，正偏移是保留区内从零起算的行号，负偏移先从末尾回推起点，再按行号递增读取。两种显式读取都受长度限制且不推进游标。页上 `ReadFrom` 是起点，`TotalLines` 是当前保留行数，`len(Lines)` 是返回数，`Remaining` 是此次可读范围内的余数，`EvictedLines` 是累计淘汰数。
- [上游参数](https://github.com/wonderwhy-er/DesktopCommanderMCP/blob/d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b/src/tools/schemas.ts#L37-L43) 为可选数值。[工具层](https://github.com/wonderwhy-er/DesktopCommanderMCP/blob/d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b/src/tools/improved-process-tools.ts#L355-L418) 读取配置并可等待。这里只接受整数，省略长度取行缓冲默认的 1000，0 不消费，负长度报错。极端偏移不会溢出，按实际可读行数分配，单页至多 4096 行。
- LF 分行，保留空行、CR 和制表符。未结束的非空行计入总数，同一游标再次续读时不重复返回未变文本。追加内容或补 LF 会重新返回整行。`TestUnfinishedLine` 还覆盖相邻两行同文且恰好分页。本地按行身份区分，第二行可读。上游[注释与判断](https://github.com/wonderwhy-er/DesktopCommanderMCP/blob/d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b/src/terminal-manager.ts#L581-L635)用上次未结束行的文本比较，跨页时旧文本可能仍在，存在抑制同文新行的差异。此处未做 DC 运行验证。
- [上游配额](https://github.com/wonderwhy-er/DesktopCommanderMCP/blob/d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b/src/terminal-manager.ts#L88-L112) 按 JS UTF-16 单元计数，缓冲 50 × 1024²，末段强拆阈值 1024²。本地每块至多 64 KiB，拒绝无效 UTF-8 和 LF、CR、制表符以外的控制字符，整块校验后才写。所有行按 UTF-8 码点边界限 16 KiB。每次追加完成后每份记录最多保留 256 KiB 文本和 4096 行，计入 LF 和强拆分隔符，超限从最旧整行开始淘汰。这是文本预算，另有固定索引、临时块和调用者持有的页，未测总堆占用。
- 每份记录独立加锁，读者只保留行位置和已见长度。`TestIndependentCursorsDuringAppend` 让 4 个读者分别在 24 轮追加中消费 72 行，核对整块可见性和各自进度。`TestSharedCursorConsumesOnce` 验证 16 次并发读取共享游标时各得一行。`Close` 可重复调用，释放记录持有的缓冲，已有及新游标读时均报 `ErrClosed`。另测并发关闭、不同记录隔离和返回页修改不回写。已交给调用者的页由其管理。无全局表、计时器、后台协程或跨记录总量管理。

### 复验范围

[Linux 原始日志](output-linux.log) 对应代码提交 `f7a9bd4f9366dc6cf341e064e879e68e299f24f4`，Debian 13、linux/amd64、Go 1.27.5、CGO_ENABLED=1。使用已缓存的工具链和模块。

```sh
export GOTOOLCHAIN=local GOPROXY=off
gofmt -l internal/outputlog
go list -f "{{.Imports}} {{.TestImports}} {{.XTestImports}}" ./internal/outputlog
go mod verify
go vet ./...
go test -race -cover -count=1 -timeout=30s -v ./internal/outputlog
```

格式无差异，模块校验、全仓 vet 通过。只运行本包 16 个顶层测试和 3 个子测试，均通过，无竞态报告，包内语句覆盖率 100%。未跑全仓运行测试、上游会执行命令的测试、600 MB 压力样本、真实双流解码或其他平台。未实现工具层等待与状态文案、按字符快照、信号退出、会话表、命令执行、交互输入、PID 操作、PTY 或 ConPTY。无 MCP、Device、网络、协议或授权接线。

## 第二块 · 集合级保留与释放

基线 `8eafda08b5628fc35c886d2243536e9cb0023ba8`，代码提交 [`9dcd6a729f1858f1cf381798c6fe9084b21a49be`](https://github.com/uichat-mira/cloudpiercer/commit/9dcd6a729f1858f1cf381798c6fe9084b21a49be)。范围限于 [Collection](../../../internal/outputlog/collection.go) 及其创建的 [Record](../../../internal/outputlog/record.go) 和 [Cursor](../../../internal/outputlog/cursor.go)。独立调用 `New(start)` 仍只应用单条上限。

### 源码依据和本地取舍

- **沿用固定 DC 的行为。** Desktop Commander v0.3.5，`d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b`，[MIT 全文](../rel016/LICENSE)。[退出处理](https://github.com/wonderwhy-er/DesktopCommanderMCP/blob/d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b/src/terminal-manager.ts#L409-L425) 按退出通知到达的先后保留最近 100 条，超额删除最先进入已退出集合的一条。[原记录](https://github.com/wonderwhy-er/DesktopCommanderMCP/blob/d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b/src/terminal-manager.ts#L35-L42) 继续接收迟到文本，[退出后分页](https://github.com/wonderwhy-er/DesktopCommanderMCP/blob/d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b/src/terminal-manager.ts#L537-L565) 延续读取位置。读取和追加均不改变淘汰顺序。这里对照的是源码，未运行原版脚本。
- **本地容量。** 每个 `NewCollection(now)` 另留 8 个未退出名额。满额时 `Open()` 返回 `ErrCapacity`，未退出记录只在有效退出或显式关闭时让出名额。单条 256 KiB 的文本预算乘以 108 条，得到每集合 27 MiB 的保留文本上界。这个推导不含索引、临时分配、调用者已取得的页、其他集合或独立记录。未实测堆峰值。
- **本地过期。** 上述 DC 保留逻辑未见按时间过期。这里从集合接收有效退出通知时起保留 5 分钟，到达期限即失效。`RecordExit(at, code)` 的事件时间用于校验和计算用时，不能改变保留起点。迟到文本和读页不续期。新建、有效退出、访问已到期记录以及显式 `Prune()` 会清除到期项。没有后台定时器，空闲时要由持有者调用 `Prune()` 或 `Close()` 才会主动释放。
- **本地释放。** 同集合的读写、退出和释放共用一把锁。淘汰、到期和 `Record.Close()` 解除缓冲引用，使已有游标、新游标以及写入和退出操作均返回 `ErrClosed`。集合 `Close()` 同时关闭未退出记录并拒绝再创建。关闭可重复，其他集合独立。已交给调用者的页仍归调用者持有。仅用内存对象关联记录，无标识查找、全局表或后台工作。

### T1 合成测试与复跑

[集合测试](../../../internal/outputlog/collection_test.go) 使用注入时钟、普通文本和合成退出通知，无实际等待。[原始日志](collection-linux.log) 对应上述代码提交，Debian 13、linux/amd64、Go 1.27.5、CGO_ENABLED=1，使用已缓存的模块。

| 测试 | 核对结果 |
|---|---|
| `TestCollectionActiveCapacity`、`TestCollectionLastHundredExits` | 8 条未退出和 100 条已退出同时保留。第 9 个未退出申请被拒，仍可读最早退出的记录。第 101 次退出按通知顺序淘汰，创建顺序、事件时间、读页和迟到追加均未改变结果。显式释放中间项可复用一个名额。 |
| `TestCollectionExpiryBoundary`、`TestCollectionExpiryPaths` | 期限前 1 纳秒仍能续读和追加，恰好到期时旧游标读被拒。分别用追加、再次退出、新建、其他记录退出和主动清理触发释放。未到期记录和未退出写者可继续使用。 |
| `TestCollectionCloseIsolation`、`TestCollectionZeroValue` | 关闭后记录副本和游标一同失效，复用变量不会将旧游标指向新输出。独立集合不受影响。零值集合拒绝创建。 |
| 三个 `TestCollectionConcurrent*` | 24 个申请并发争取 8 个名额，8 次并发关闭同一条只归还一个。8 次并发清理合计回收一个到期项，另一记录在清理前后及并发期间的 66 行完整有序。集合关闭与创建、记录关闭、退出、写读、清理竞争后，无可继续使用的旧记录。 |

```sh
export GOTOOLCHAIN=local GOPROXY=off
gofmt -l internal/outputlog
go list -f "{{.Imports}} {{.TestImports}} {{.XTestImports}}" ./internal/outputlog
go mod verify
go vet ./...
go test -race -cover -count=1 -timeout=30s -v ./internal/outputlog
go test -race -count=25 -cpu=1,4 -timeout=30s -run "^TestCollectionConcurrent(AdmissionAndRelease|PruneDuringWrites|Close)$" ./internal/outputlog
```

模块校验和全仓 vet 通过。包内 25 个顶层测试和 8 个子测试通过，其中新增 9 个顶层测试和 5 个子测试。语句覆盖率 99.4%。3 个集合并发用例另在两种并行度下各执行 25 轮，均通过，无竞态报告。

只验证进程内行为。未测默认实时时钟或跨平台运行，并发测试未穷尽调度交错。未跑全仓运行测试、DC 命令、真实进程或 PTY 测试。未实现 PID、执行、交互、终止、设备、MCP 或协议接入，未更改一期运行路径和授权。整卡验收仍需另行授权及相应平台证据。
