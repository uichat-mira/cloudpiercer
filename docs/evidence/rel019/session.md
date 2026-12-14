# REL-019 · 宿主已持有的本地会话

[任务 #13](https://github.com/uichat-mira/cloudpiercer/issues/13) · [二期合同](../../phase2-provider.md) · [组件](../../../internal/localsession) · [Linux 原始记录](session-linux.log) · [交接与释放补测](session-transfer.log) · [跨平台编译记录](session-compile.log)

本次只验证内部组件与固定夹具。**整卡仍待验收**。没有接入工具、设备、网络、宿主执行授权或一期入口。Linux 使用原有的真实 PTY 测试夹具。macOS 缺已授权的隔离运行环境。

基线 `ca29805f8495b0400e214c7e877d5eb239b599ae`。保留[组件起点](https://github.com/uichat-mira/cloudpiercer/commit/fe838e537ad1d619dff1f3e865538104cbcf2bd0)和[恢复的夹具与测试](https://github.com/uichat-mira/cloudpiercer/commit/4021b82aba26430b29af2049937de876b83d424f)。[受测实现](https://github.com/uichat-mira/cloudpiercer/commit/a5527a8db59e5dd391d0084c06db5167d57a83bd)为 `a5527a8db59e5dd391d0084c06db5167d57a83bd`。[补测提交](https://github.com/uichat-mira/cloudpiercer/commit/87adeb6ec0e3499cbf959a1e779782b5f21618c4)为 `87adeb6ec0e3499cbf959a1e779782b5f21618c4`，只增加 `transfer_test.go`。以下两批日志分别记录各自的代码版本。

## 验收矩阵

| 合同项 | 在本次边界内验证的行为 | 尚缺证据及原因 |
|---|---|---|
| `start_process` | 宿主用 `Reserve` 预占容量，再用 `Attach` 交接已持有的只读输出与协作关闭端。两个并发交接恰有一个成功。可以有限等待或查询状态。 | 不接受启动请求、可执行文件、参数或外部 PID。未验证创建、公开句柄及主机执行授权。 |
| `read_process_output` | 同一所有者可取得多个独立游标。真实 PTY 就绪后空闲等待读超时仍能完成回显。退出后共 5 行，继续读 2 行余 2，尾读和显式偏移各读 1 行，随后仍能续读末 2 行。另测按字节和行淘汰、到期及错误。 | 没有按 PID 或通过 MCP 读。保留本地 UTF-8、容量和等待错误策略，未对齐整个 DC 响应格式及默认参数。 |
| `interact_with_process` | 只有原固定夹具写入 `晨光 42` 加 LF。真实 PTY 关闭内核回显后收到夹具回复。组件对单流末尾作提示符判断，支持分片、连续提示、普通文本反例、后续文本覆盖与退出清除。 | 组件不提供输入。缺少通用交互、输入回显清理、分离 stdout/stderr 的同轮先后判断及进度路由。 |
| `force_terminate` | 仅关闭已交接的协作端。固定父夹具等自己的一个子夹具退出并写回收标记，宿主再等父夹具。取消与超时分开记录。并发请求共享清理，迟到回收和关闭失败可复查。 | 未做通用信号、强制处置或其他进程控制。单层协作回收无法证明多层、脱离或不协作进程树收尽。 |
| `list_sessions` | `Active` 只复制本对象内已接收且尚未报告退出的句柄与状态。排除预留和已回收记录。停止中仍可见。原所有者可单独查询排空与完成状态。两个真实 PTY 加六个预留只显示两个句柄。 | 不声明 OS 存活。没有设备世代、协议映射或上游公开列表格式。 |
| `list_processes` | 没有实现或调用主机进程枚举。会话所有权来自宿主交接。 | 本轮没有主机级可见性授权，无法验证该工具。 |

## 交接、状态与资源上限

- 可信宿主为每个所有者、每一代创建一个 `Owner`，预先核实资源归属。组件拒绝空、复制或其他所属对象，拒绝同一所有者内重复使用尚在交接中的指针。不同封装指向同一底层资源或跨所有者重复交接，仍由宿主排除。失败的交接由宿主保管。未用的预留可通过 `Stop` 释放。已发出的游标是读取能力，宿主不能转交给其他所有者。
- `Status` 区分 `Reserved`、`Attached`、`Stopping`、`Draining`、`Finished`。状态用时从接收到回收报告为止。输出页用时沿用记录从预留到回收报告的时间。查询不动游标。退出后可持原句柄调用 `Wait` 复查清理结果。新名额不会复用旧句柄。
- 宿主唯一等待者实际回收后只报一次 `Reaped`。只有明确的 `Stopped` 回执才关联首个停止原因。相同退出码 23、无回执时仍按自然退出处理。缺退出码时 `CodeKnown` 为假，关闭输出并保留错误。仅固定测试驱动将约定的 23 解释为回执。
- `Wait` 与 `ReadNext` 单次最多 50 秒，调用者可缩短。观察超时不会停止写者。`Stop` 和整个 `Owner.Close` 各自最多等 4 秒。请求释放或已收到回收报告后给输出 2 秒排空，超时关闭输出并保留 `ErrDrain`。关闭所有者立即撤销读取与准入。允许迟到报告及重复等待。每端只关闭一次。
- 只有回收报告、读取结束和两端关闭返回全部到齐才交还名额。关闭失败会通过 `Wait` 返回，已确认的退出码仍可区分。所有者关闭汇总关闭时仍在清理的错误。宿主提供的关闭方法必须最终返回，输出端关闭须打断读取。遇到永久阻塞或缺失回收报告，调用者有截止时间，未确认清理的名额仍占用，Go 不能强制回收阻塞的外部方法。
- 每个所有者至多 8 个预留或未清理会话，最多保留最近 100 个已完成输出。这里按排空并完成清理的顺序进入保留队列。保留期 5 分钟，按访问、准入、完成或 `Prune` 惰性清理。单记录最多 256 KiB、4096 行、单行 16 KiB，单次读取最多 64 KiB。27 MiB 是集合的文本配额，另有数组、当前读块、每个活动会话 4096 个 UTF-16 单元的提示尾部，以及调用者持有的页。没有常驻清扫任务。

## 证据与复跑

- [Linux 日志](session-linux.log)来自 Debian 13、Linux 6.18.64、amd64、Go 1.27.5，race 开启。12 个组件测试通过，语句覆盖率 96.3%。5 个并发与超时用例在 `-cpu=1,4` 各跑 25 轮。共享等待常量涉及的 3 个续读回归通过。带标签的 4 个 PTY 测试和 3 个子测试通过，6 次父夹具各确认 1 个直接子夹具已回收，主端已关闭。无竞态报告。模块校验、全仓及带标签 vet、一期命令编译和依赖检查通过。
- [补测日志](session-transfer.log)给出新增的两个公开入口用例与包级 vet。并发交接另在两种并行度各跑 25 轮。另一个用例用虚拟时钟阻塞输出关闭，证明即使已收到回收报告也要等关闭返回才还名额，两次等待都能看到迟到错误。合计 14 个不同的组件用例，覆盖率只对应第一批。
- [跨平台日志](session-compile.log)记录在 Linux 上用 `CGO_ENABLED=0` 对 Darwin arm64、amd64 的组件、输出包和 PTY 夹具做静态 vet 与 Mach-O 编译。Windows amd64 只检查可移植的读、关闭和回收报告接口及输出包，生成 PE32+。补测后重新编译增加测试的包。两平台均未实际运行，未证明 Darwin 终端行为或 Windows ConPTY。
- [原有输出记录与集合](README.md)和[原有 Linux 夹具记录](unix.md)保留各自的历史版本与命令。本次未改动 `Record`、`Collection`、游标分页实现、夹具角色、termios、模块依赖或一期入口。未重复运行未改动的全量历史样本，未运行全仓运行时测试或上游启动进程的测试。

在隔离的 Linux 测试环境、仓库根目录执行。需要本地 PTY、race 工具链和已缓存的锁定依赖。下面是合并复跑命令，逐次实际命令、平台和输出见上方三份日志。

```sh
export GOTOOLCHAIN=local GOPROXY=off
go mod verify
go vet ./...
go vet -tags=rel019fixture ./internal/localsession ./internal/outputlog/...
go test -race -cover -count=1 -timeout=30s -v ./internal/localsession
go test -race -count=25 -cpu=1,4 -timeout=60s -run '^Test(ConcurrentOwnersAndCursors|CloseStopReapRace|NaturalExitWinsStopRace|StopDeadlineKeepsSlotUntilReaped|OwnerCloseDeadlineAndLateFailure|CompetingTransfers)$' ./internal/localsession
go test -race -count=1 -timeout=30s -v -run '^TestReadNext' ./internal/outputlog
go test -race -tags=rel019fixture -count=1 -timeout=90s -v ./internal/outputlog/ptytest
```

## 固定上游与差异

Desktop Commander v0.3.5，提交 `d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b`，© 2024–2025 Eduard Ruzga and Desktop Commander Contributors，[MIT 全文](../rel016/LICENSE)。沿用 [creack/pty v1.1.24 许可](creack-pty.LICENSE)。以下为源码和测试断言的静态对照。

- [退出保留](https://github.com/wonderwhy-er/DesktopCommanderMCP/blob/d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b/src/terminal-manager.ts#L409-L425)与[分页](https://github.com/wonderwhy-er/DesktopCommanderMCP/blob/d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b/src/terminal-manager.ts#L537-L565)沿用前期对 [read-completed-process、process-pagination 和 terminal-output-buffer-leak](README.md) 的逐项对照。原版允许退出后继续收块，本地在确认退出后继续排空，清理结束才发布最终页的退出信息。
- [并发停止及活动会话](https://github.com/wonderwhy-er/DesktopCommanderMCP/blob/d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b/src/terminal-manager.ts#L832-L868)与 [list-sessions 断言](https://github.com/wonderwhy-er/DesktopCommanderMCP/blob/d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b/test/test-list-sessions.js#L63-L79)要求区分会话，处理完一条不影响另一条。原版可以重试失败的进程树终止。本地只复查一次交接的结果，不重放释放操作。[树回收断言](https://github.com/wonderwhy-er/DesktopCommanderMCP/blob/d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b/test/test-terminate-process-tree.js#L60-L76)的多层要求尚未验证。
- [提示判断](https://github.com/wonderwhy-er/DesktopCommanderMCP/blob/d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b/src/utils/process-detection.ts#L1-L142)、[状态优先级](https://github.com/wonderwhy-er/DesktopCommanderMCP/blob/d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b/src/terminal-manager.ts#L760-L779)与 [process-state-detection 断言](https://github.com/wonderwhy-er/DesktopCommanderMCP/blob/d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b/test/test-process-state-detection.js#L94-L146)用于单流文本对照。提示只是一项观察，不能触发交互或判定退出。未验证原版双流时序、字符快照和事件循环性能。
