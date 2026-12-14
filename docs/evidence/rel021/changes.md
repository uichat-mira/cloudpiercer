# REL-021 · 普通文本写入、建目录与文件移动

[任务 #15](https://github.com/uichat-mira/cloudpiercer/issues/15) · [原隔离入口](README.md) · [只读扩展](readonly.md) · [Linux 原始记录](changes-linux.log) · [仅编译](changes-compile.log)

2026-12-14 UTC。仅在 [Connect](../../../internal/localprovider/provider.go) 已有的进程内测试宿主验证。宿主用 `dcgrant.Prepare` 提供专用临时目录和逐项授权。官方 Go MCP SDK v1.9.1 通过 `NewInMemoryTransports` 执行 `ListTools` 和 `CallTool`。所有文件与配置均为合成样本。未接入 Device，未切换默认 Provider。

- 从 [`02a921e66a005635cd41781688b690fd7989906d`](https://github.com/uichat-mira/cloudpiercer/commit/02a921e66a005635cd41781688b690fd7989906d) 继续。日志中的 HEAD 是提交前基线，受测 `internal/localprovider` 树为 `ada8193aba443cec4003608026bd75cccdb7c92d`。在本次提交执行 `git rev-parse HEAD:internal/localprovider` 即可核对。[共享代码比对](changes-linux.log#L1-L9)限于 `internal/dc/runtime.go` 及 `internal/gateway/{bridge,ownership,progress}.go`，与 1.5 参考 `85cd0e7` 和 dev `0b46d0e` 一致。
- 依据 [REL-014](https://github.com/uichat-mira/cloudpiercer/issues/8) 冻结的 [Desktop Commander v0.3.5](https://github.com/wonderwhy-er/DesktopCommanderMCP/tree/d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b) `d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b`，© 2024–2025 Eduard Ruzga and Desktop Commander Contributors，[MIT](../rel016/LICENSE)。复用 [25 项目录](../rel014/catalog.json)、[REL-016 文件](../rel016/files.md)与[目录样本](../rel016/README.md)。沿用 `src/tools/schemas.ts`、`src/handlers/filesystem-handlers.ts`、`src/tools/filesystem.ts`、`src/utils/files/text.ts`、`src/utils/rename.ts` 对应的既有移植与原始数据。[校验值](changes-linux.log#L28-L35)可复核，未安装或运行上游程序。

## 通过 SDK 操作真实临时文件

[接线前](changes-development.log)三项单授均报不支持。[接线后](changes-linux.log#L179-L251)核对 14 种授权组合。原九项目录条目不变，只有显式授予全部十二项时才能同时发现十二项。输入 schema 和注解对照原版，无输出 schema。描述说明受限子集，SDK 序列化的默认 `idempotentHint=false` 单独核对。

[处理器](../../../internal/localprovider/changes.go)调用原有 `Grant` 方法。[测试](../../../internal/localprovider/changes_test.go)把原始参数交给 SDK，核对单个纯文本块、`isError`、实际文件字节及目录状态。成功文本逐字比较，失败使用固定提示，省去底层路径和请求内容。

| 工具及原始输入 | Linux 结果 | 行为边界 |
|---|---|---|
| [write_file](../rel016/write.jsonl) | [10 条](changes-linux.log#L61-L72)。8 条成功，覆盖新建、空内容、空文件补写、追加、重写、混合换行、50/51 行提示及尾随空格。非空文件未给模式、缺失父目录均拒绝 | 冻结 schema 的 `default: rewrite` 不会补入请求。已有内容必须显式指定 `append` 或 `rewrite`。缺省模式失败时仅给静态提示，不回传原路径或字节数。只接受普通 UTF-8 文本，来源可省略或为 `llm` |
| [create_directory](../rel016/linux.jsonl#L1-L2) | [3 条](changes-linux.log#L73-L77)。创建父目录和叶目录，重复调用保留同一目录。[同名文件](../rel016/linux.jsonl#L14)拒绝，文件身份与内容不变 | 沿用根句柄下的 `MkdirAll`。不提供权限选项。未验证多级创建中途失败时的回退 |
| [move_file](../rel016/move.jsonl) | [6 条](changes-linux.log#L78-L97)。大小写改名、移入已有目录、目标父目录缺失、源缺失、完全同名这 5 条行为与原版相符。第 4 条原版覆盖已有文件，本入口拒绝，源和目标的身份及字节均保留。逐条独立布置前置状态 | 仅第一授权根下的普通相对路径。不同拼写若已解析到现有目标也拒绝。无跨根、复制删除或覆盖选项。按既有 `MoveFile` 执行普通文件改名，不读取正文，不按文本大小或编码分类 |

**防覆盖的适用范围**。底层 [MoveRegular](../../../internal/localfs/move.go) 允许替换已有普通文件。这里在 `move_file` 授权下只通过已绑定的 `Files.FileInfo` 判断路径是否存在，不对外返回元数据。移动期间包内互斥锁覆盖检查到改名，并与本入口的写入、精确编辑和建目录互斥。已有目标即使为空也拒绝，完全同名交给原方法校验。该锁在包内各宿主间共享。宿主必须独占工作区，不能有绕开本入口的写入者。现有 Grant 没有面向外部并发创建的原子防覆盖接口，不应据此在共享写入环境启用。

## 拒绝、隔离和回归

- [授权及拒绝](changes-linux.log#L98-L111)。关掉先前会话后旧连接不能再移动。重新加载同一合成目录的四种单项授权，发现结果只含获授权项。未授权调用和未注册的移除请求得到 SDK 参数错误，原文件未变。另用单根和双根授权核对第二根可读性，两者均拒绝跨根移动与触及受保护样本。28 组拒绝覆盖缺项、空值、重复键、错误类型、未知选项、UI、URI、NUL、非文本、目录和目标冲突。没有新增字节接口或删除工具。
- [写入上限与权限](changes-linux.log#L112-L116)。沿用 2 MiB 参数和每路径 4,096 字节预算。1 MiB 正文与追加后 16 MiB 成功，正文超 1 字节、已有文件或结果超 16 MiB、参数超限均拒绝。普通用户不能靠可写的父目录追加或替换权限 `0400` 的文件。
- [并发和取消](changes-linux.log#L117-L170)。不同目录同名文件互不影响。一个授权并行追加 8 项，每项恰好一次。不同授权对象指向同一临时目录，移动分别与另一次移动、缺省模式写入、建目录竞争同一目标，每组仅一方成功，核对两个源与最终目标。[SDK 收到后、进入处理器前取消](changes-linux.log#L41-L60)覆盖新三项和旧五项，同会话后续请求仍可读取原文件。另以 [1 和 3 个逻辑处理器各重复 5 次](changes-linux.log#L327-L328)检验上述竞争、授权缩减、隔离和取消。
- 原有[单读 11 条与精确编辑 21 例](changes-linux.log#L171-L178)、[批读 3 组、目录、元数据和搜索 6 组 × 4 页](changes-linux.log#L256-L323)回归通过。[授权配置、网关和本地文件层](changes-linux.log#L329-L353)定向 race 通过。底层仍保留原有测试和语义。

## 复跑与剩余范围

Debian 13，Linux 6.18.64 amd64，UID 1000，Go 1.27.5。已缓存依赖，使用仓库根目录和可用的 race 工具链。格式、模块校验、全仓 vet 通过。Provider 的 [race](changes-linux.log#L324-L326) 通过 31 个顶层、60 个子测试，无跳过，语句覆盖率 95.7%。

```sh
export GOTOOLCHAIN=local GOPROXY=off
out=$(mktemp -d)
gofmt -l internal/localprovider
go mod verify
go vet ./...
go test -race -count=1 -timeout=120s -v -cover ./internal/localprovider
go test -race -count=5 -cpu=1,3 -shuffle=20261215 -timeout=90s -run '^Test(MoveDestinationCompetition|ConcurrentAppendThroughSDK|ChangeWorkspaceIsolation|IndependentChangeGrants|CancellationThroughSDK)$' ./internal/localprovider
go test -race -count=1 -timeout=60s -v -run '^Test(GrantConfig|CheckedDirectory|ValidateTargetsKeepsConfiguredNames)$' ./internal/dc
go test -race -count=1 -timeout=60s -v ./internal/gateway
go test -race -count=1 -timeout=150s ./internal/localfs/...
CGO_ENABLED=0 go build ./internal/localprovider
CGO_ENABLED=0 go build -o "$out/cloudpiercer" ./cmd/cloudpiercer
CGO_ENABLED=0 go list -deps ./cmd/cloudpiercer > "$out/deps"
if grep -Fx 'github.com/uichat-mira/cloudpiercer/internal/localprovider' "$out/deps"; then exit 1; fi
```

[默认 CLI 仅编译](changes-linux.log#L354-L366)，最后的依赖检查要求未匹配。Windows amd64、macOS arm64 和 Android arm64 只在 Linux 上做目标 vet 与 `go test -c`。未跑跨平台实机、含进程或网络的全仓 race、真实设备配对、generation、远程取消或进度。未证明阻塞系统调用可中断、发布后可撤销、外部并发写入安全或磁盘故障下的结果。提交状态不明时不可盲目重放。回退时先排空并关闭 SDK 会话和授权，再撤销这一独立提交。代码回退不会撤销已发布的文件变更。
