# REL-021 · 批量读取、目录与文件元数据

[任务 #15](https://github.com/uichat-mira/cloudpiercer/issues/15) · [原隔离入口](README.md) · [Linux 原始记录](readonly-linux.log) · [仅编译](readonly-compile.log) · [开发期失败与修正](readonly-development.log)

2026-12-14 UTC。仅扩展 [Connect](../../../internal/localprovider/provider.go) 已有的进程内入口。假宿主用 `dcgrant.Prepare` 提供独占的合成临时目录和显式工具清单。官方 Go MCP SDK v1.9.1 经 `NewInMemoryTransports` 执行 `ListTools` 和 `CallTool`，访问真实临时文件。没有 Device 接线、授权变更或外部服务。

- 基线 [`851d97674ea6e0f9871378db2cb49e6888c51b6d`](https://github.com/uichat-mira/cloudpiercer/commit/851d97674ea6e0f9871378db2cb49e6888c51b6d)。日志的 HEAD 是提交前基线，受测 `internal/localprovider` 树为 `d283c9609879d627358b5281a8ceac323d546aa5`。在本次提交用 `git rev-parse HEAD:internal/localprovider` 核对。与 1.5 参考 `85cd0e7` 和 dev `0b46d0e` 的[共享接口只读核对](readonly-linux.log#L1-L9)限于 `dc/runtime.go` 和 `gateway/{bridge,ownership,progress}.go`，不推定其余代码相同。
- 固定 [Desktop Commander v0.3.5](https://github.com/wonderwhy-er/DesktopCommanderMCP/tree/d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b) `d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b`，© 2024–2025 Eduard Ruzga and Desktop Commander Contributors，[MIT](../rel016/LICENSE)。依据 `src/tools/schemas.ts`、`src/handlers/filesystem-handlers.ts` 和 `src/tools/filesystem.ts`。沿用 [REL-016 批读](../rel016/files.md)及[目录与 stat](../rel016/README.md)。直接消费冻结数据，[摘要](readonly-linux.log#L28-L33)列出校验值，未调用上游程序。

## SDK 验证

| 操作 | 覆盖和结果 | 限制与差异 |
|---|---|---|
| [工具发现](readonly-linux.log#L61-L109) | [原版 25 项](../rel014/catalog.json)中选取九项。原四组授权分别返回 6、1、1、2 项。增加九项组合、只授三个新工具及逐项单授，分别返回 9、3、1、1、1 项。比对名称、输入 schema、注解及无输出 schema | 保留 SDK 的默认 `idempotentHint=false`，描述只写本地子集。没有默认新授权。未获授工具不注册，直接调用收到 SDK 参数错误 |
| [read_multiple_files](readonly-linux.log#L110-L114) | [三组原版数据](../rel016/read.jsonl#L12-L14)。空数组返回一个空摘要。其余分别为摘要加 3、2 个成功文本块。重复项、空文件、混合换行、缺失项及顺序逐块核对 | 缺失项去掉上游 stat 的工作区后缀。未授权、目录、URI 与不支持的文本按项号报告不可用，不回显这些路径。局部失败保留摘要和成功页，不设置整批 `isError` |
| [list_directory](readonly-linux.log#L115-L117) | [八条原版记录](../rel016/linux.jsonl#L3-L10)逐字一致。覆盖默认深度 2、1、1.5、3、0、−1、文件目标和未找到标记。空目录保留一个空文本块 | 仅文本，接受省略或 `llm` 来源，拒绝 UI。深度最高 64。根层 101 项完整，子目录显示前 100 项和警告。沿用累计扫描 16,384 项和 1 MiB 展示预算，未在 SDK 层造满这两个上限 |
| [get_file_info](readonly-linux.log#L115-L120) | [两份目录与一份缺失记录](../rel016/linux.jsonl#L11-L13)。对照八行字段，含名为 `icons.png` 的目录。大小和权限按临时对象的 stat 核对，创建时间只检查 UTC 毫秒格式或 `null`。另在普通用户下验证权限 `000` 的文件 | 只取基础元数据。普通文件 `fileType: text` 是 stat 回退，不做内容探测。缺失目标返回 `isError` 和固定文本，不传绝对路径或底层诊断 |
| [拒绝、隔离和限额](readonly-linux.log#L121-L147) | 四种读授权分别拒绝其余三项。两个独立授权并行读取同名文件，只见各自内容、目录和大小。拒绝跨根、受保护路径、未知字段、重复键、空值、错误类型及过长路径 | [处理器](../../../internal/localprovider/files.go)沿用 2 MiB 参数预算和 4,096 字节路径限制。批读验证 64 项成功、65 项整批失败、单文件 16 MiB、每页含状态 1 MiB、累计输入 32 MiB 与整批输出 2 MiB。预算按操作层文本计算，未验证远端序列化帧 |
| [取消](readonly-linux.log#L39-L52)及[回归](readonly-linux.log#L148-L207) | 三个新工具、编辑和搜索均在 SDK 收到请求后、进入操作前取消，客户端和处理器收到取消，同连接其他读取继续。原有[单读 11 条、编辑 21 例](readonly-linux.log#L53-L60)、搜索 6 组 × 4 页及隔离回归通过 | 未模拟阻塞中的系统调用、远程断流、进度或真实凭据撤销。仅验证每个宿主独占授权对象的隔离 |

[开发期记录](readonly-development.log)来自中间工作树。先确认注册前的三项单独发现均失败。首次累计输入测试误用了小文件状态行。依据[已有大文件样本](../rel016/read.jsonl#L10-L11)和 [REL-016 分页实现](../../../internal/localfs/dcgrant/read.go)修正断言，改为完整比对两个 16 MiB 文件页和第三项拒绝摘要。两次读的是同一合成文件，未放宽限额。

## 复跑与未测项

Debian 13，Linux 6.18.64 amd64，UID 1000，Go 1.27.5。模块校验、格式检查、全仓 vet 通过。Provider 的 race 覆盖 20 个顶层和 28 个子测试，无跳过，语句覆盖率 95.6%。在仓库根目录使用已缓存依赖和可用的 race 工具链。

```sh
export GOTOOLCHAIN=local GOPROXY=off
out=$(mktemp -d)
gofmt -l internal/localprovider
go mod verify
go vet ./...
go test -race -count=1 -timeout=120s -v -cover ./internal/localprovider
go test -race -count=1 -cpu=1,3 -shuffle=20261215 -timeout=60s -run '^Test(CancellationThroughSDK|CanceledPreview|IndependentReadGrants|ReadOnlyIsolation|SearchIsolation|SeparateGrantsSameRoot)$' ./internal/localprovider
go test -race -count=1 -timeout=60s -v -run '^Test(GrantConfig|CheckedDirectory|ValidateTargetsKeepsConfiguredNames)$' ./internal/dc
go test -race -count=1 -timeout=60s -v ./internal/gateway
go test -race -count=1 -timeout=150s ./internal/localfs/...
CGO_ENABLED=0 go build ./internal/localprovider
CGO_ENABLED=0 go build -o "$out/cloudpiercer" ./cmd/cloudpiercer
CGO_ENABLED=0 go list -deps ./cmd/cloudpiercer > "$out/deps"
if grep -Fx 'github.com/uichat-mira/cloudpiercer/internal/localprovider' "$out/deps"; then exit 1; fi
```

[默认入口仅编译](readonly-linux.log#L208-L217)，最后的依赖检查以未匹配为通过条件。Windows amd64、macOS arm64、Android arm64 仅在 Linux 上做目标 vet 和 `go test -c`，未执行目标程序。未运行包含进程或网络场景的全仓 race、真实设备、配对、跨设备所有权及 generation、生产或切换测试。未接入写入、系统或进程工具。回退可在关闭隔离会话和 grant 后撤销本次独立提交。一期默认运行路径未改变。
