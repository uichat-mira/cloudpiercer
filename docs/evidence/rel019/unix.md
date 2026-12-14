# REL-019 · 固定 Unix 夹具的生命周期复验

[任务 #13](https://github.com/uichat-mira/cloudpiercer/issues/13) · [二期合同](../../phase2-provider.md) · [前两轮输出与集合证据](README.md)

基线 `86328b6e83aa5a4f5b7264021ea08395d7ca2e83`。本轮交付[内存游标等待](https://github.com/uichat-mira/cloudpiercer/commit/cf916169899c6cc915c524885006e9cb9ae4fbfd)和[固定 PTY 夹具](https://github.com/uichat-mira/cloudpiercer/commit/d0bb206822abe52070f0f887e95f8d79336fd276)。两份日志均来自代码提交 `d0bb206822abe52070f0f887e95f8d79336fd276`。

| 证据层次 | 结果 | 原始记录 |
|---|---|---|
| T1 进程内回归 | Debian 13、linux/amd64、Go 1.27.5、CGO_ENABLED=1。28 个顶层测试、8 个子测试通过，包括上一轮全部 25 个顶层测试。语句覆盖率 99.5%。3 个集合并发用例和 3 个等待用例在两种并行度下各跑 25 轮，无竞态报告 | [Linux 日志](pty-linux.log) |
| T3 固定本地夹具 | 同一 Linux 环境。带 race 的 4 个顶层测试和 3 个子测试通过。6 个 PTY 父夹具各自回收 1 个固定子夹具。并发容量场景另在两种并行度下各跑 3 轮 | [Linux 日志](pty-linux.log) · [断言](../../../internal/outputlog/ptytest/lifecycle_test.go) |
| macOS 编译 | 在 Linux 上将两个测试包分别编译为 arm64 和 x86_64 Mach-O，CGO_ENABLED=0。只编译，未在 macOS 运行 | [交叉编译日志](pty-darwin-compile.log) |

## 可调用边界

- [ReadNext](../../../internal/outputlog/wait.go) 只等待内存记录的新文本或退出。检查和订阅在同一把锁下进行，多读者共享一次事件通知，不为每个读者开后台任务。时间到或取消返回对应的 Go context 错误，不消费文本、不改变写者状态。记录及集合关闭会唤醒等待者。正偏移和尾读继续走即时 `Read`。
- [驱动](../../../internal/outputlog/ptytest/fixture_test.go) 和[固定角色](../../../internal/outputlog/ptytest/helper_test.go) 只存在于 Linux、Darwin 的 `_test.go`，还需显式标签 `rel019fixture`。初始化先申请集合名额，再建立独立临时工作目录。两处启动都只使用 `os.Executable()` 返回的本次已编译测试二进制，无附加参数，环境仅有固定角色。没有选择命令、可执行文件、工作路径、输入文字或真实 PID 的接口。默认命令的依赖图未引入 outputlog、夹具或 PTY 库。
- 每个父夹具在新会话中获得独立的控制终端，检查三个标准流的终端属性及 29 行、91 列窗口，关闭内核回显和输出换行转换。测试端只向 PTY 写固定的 `晨光 42` 加 LF。父夹具逐字校验后用收到的文本生成回复。读取端按完整 LF 行提交，最多 5 行，每行受 256 字节读取缓冲限制。该小型夹具不处理任意字节流。
- 私有管道只用于就绪确认和生命周期 EOF。父夹具收到关闭通知后关闭自己唯一子夹具的输入端。子夹具从不解释文本，收到 EOF 后自然退出。父夹具在 `Wait` 成功且子夹具状态成功后才写 `child reaped`。测试端等待父夹具、排空 PTY、关闭主端并记录实际退出码，核对旧游标和已关闭的主端。Linux 最后一个从端关闭产生的 EIO 只在没有残行时按流结束处理。
- 读等待和夹具生命周期各自有边界。夹具交互等待上限 8 秒，子夹具和父夹具分别用 12 秒、18 秒的独立看门期限作为异常兜底。正常回收和协作取消均走 EOF 和两级 Wait。没有按进程号枚举、发信号、查找或操作其他进程。

## 逐项验证

| 用例 | 已验证行为 |
|---|---|
| `TestPTYNaturalExitAndPagination` | 先读就绪行，空闲续读的 30 毫秒期限到达，随后仍可双向传递固定 UTF-8 文本。实际退出码 0。保留 5 行。退出后从 1 读 2 行余 2，尾读 -2 限 1 返回第 3 行（从 0 起算）余 1，从 1 复读未移动游标。再续读从 3 取完最后 2 行，下一页为空。独立游标可复读全部。 |
| `TestPTYLifetimeStop` | 等到父子夹具就绪后分别触发取消和 30 毫秒生命周期截止。二者都读到子夹具回收标记，并核对实际退出码 23。23 是本地固定夹具的协作回执。驱动单独保留 `context.Canceled` 和 `context.DeadlineExceeded`。 |
| `TestPTYOwnerReturnsEarly` | 所有者在就绪后提前返回，未显式发输入或结束。子测试清理在返回前完成两级等待、排空和关闭，外层仍可按游标取得退出信息。 |
| `TestPTYConcurrentCapacityAndReap` | 两个真实 PTY 同时存活，另 6 条纯内存记录填满本地 8 个名额。过载在启动前被拒。4 个并发停止请求针对同一夹具，另一个自然完成。结果各自可读，恰好还回 2 个名额，集合关闭后旧游标失效。 |
| `TestReadNext*` | 通过 Go `testing/synctest` 虚拟时钟核对短期限及 50 秒上限。覆盖未结束行续写、补 LF、退出唤醒和迟到文本。共享游标的一行只由一个等待者消费，集合关闭释放另一个等待者。 |

## 固定来源和差异

Desktop Commander v0.3.5，提交 `d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b`，[MIT 原文](../rel016/LICENSE)，© 2024–2025 Eduard Ruzga and Desktop Commander Contributors。本轮静态核对以下来源，未运行上游进程或终端测试。

- [单次等待上限](https://github.com/wonderwhy-er/DesktopCommanderMCP/blob/d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b/src/config.ts#L23)、[getProcessWaitLimit](https://github.com/wonderwhy-er/DesktopCommanderMCP/blob/d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b/src/terminal-manager.ts#L58-L79) 和 [wait-config 断言](https://github.com/wonderwhy-er/DesktopCommanderMCP/blob/d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b/test/test-process-wait-config.js#L43-L50) 给出 50000 毫秒上限，等待超时不终止写者。[工具层](https://github.com/wonderwhy-er/DesktopCommanderMCP/blob/d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b/src/tools/improved-process-tools.ts#L355-L418) 默认读等待 5000 毫秒，仅对运行中的续读等待，超时后仍分页。本地以 context 提供更短期限，并显式返回等待错误，未移植工具层默认参数和响应包装。
- [process-exit](https://github.com/wonderwhy-er/DesktopCommanderMCP/blob/d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b/test/test-process-exit.js#L75-L115) 检查退出后延续读位、未变的未结束行和迟到文本。真实夹具只核对有换行的完整文本，未结束行与迟到文本另用内存事件核对。[进程树原版断言](https://github.com/wonderwhy-er/DesktopCommanderMCP/blob/d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b/test/test-terminate-process-tree.js#L60-L76) 涉及多层进程。本轮只证明一层固定子夹具的协作回收。
- 新增测试依赖 [creack/pty v1.1.24](https://github.com/creack/pty/tree/edfbf75025b0ba4ee17c19f52d9b600fad80a787)，MIT，© 2011 Keith Rarick，[许可全文](creack-pty.LICENSE)。核对了 `start.go`、`run.go`、Linux 和 Darwin 终端分配实现。该版本 go.mod 无额外模块依赖。终端属性及等待使用仓库已有的 [golang.org/x/sys v0.41.0](https://github.com/golang/sys/blob/v0.41.0/LICENSE)。模块摘要见 go.sum 和日志。

## 独立复跑

在允许分配本地 PTY 的隔离 Linux 测试环境、仓库根目录执行。使用 Go 1.27.5、可用的 race 工具链和已缓存的 go.sum 锁定依赖。实际测试关闭了模块代理。

```sh
export GOTOOLCHAIN=local GOPROXY=off
gofmt -l internal/outputlog
go mod verify
go vet ./...
go vet -tags=rel019fixture ./internal/outputlog/...
go test -race -cover -count=1 -timeout=30s -v ./internal/outputlog
go test -race -count=25 -cpu=1,4 -timeout=60s -run "^Test(CollectionConcurrent|ReadNext)" ./internal/outputlog
go test -race -tags=rel019fixture -count=1 -timeout=90s -v ./internal/outputlog/ptytest
go test -tags=rel019fixture -count=3 -cpu=1,4 -timeout=60s -run "^TestPTYConcurrentCapacityAndReap$" ./internal/outputlog/ptytest
```

以下只构建测试二进制。日志中用 `<temp>` 表示临时输出目录。

```sh
out=$(mktemp -d)
for arch in arm64 amd64; do
  GOOS=darwin GOARCH="$arch" CGO_ENABLED=0 go test -c -tags=rel019fixture -o "$out/" ./internal/outputlog/...
  file -b "$out/outputlog.test"
  file -b "$out/ptytest.test"
done
```

未验证 macOS 实机、Windows、复杂进程树、拒绝退出的后代、强制兜底路径、跨流排序、通用终端或 shell。未跑全仓运行测试，未接 MCP、Device、网络、生产或授权协议。以上是固定夹具范围的工程证据，整卡验收和合并仍由负责人另行决定。
