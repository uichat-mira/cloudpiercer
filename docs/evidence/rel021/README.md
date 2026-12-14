# REL-021 · 进程内文件、精确编辑和只读搜索

[任务 #15](https://github.com/uichat-mira/cloudpiercer/issues/15) · [二期合同](../../phase2-provider.md) · [Linux 实测](linux.log) · [交叉编译](compile.log)

本文保留 [第一批六项工具](https://github.com/uichat-mira/cloudpiercer/commit/dfd8837b8e212016c8dfc981ba498b71f7b21fc6)的记录。后续三个只读工具的授权、多个文本块和空文本响应见[只读扩展与回归](readonly.md)。写入、建目录和受限移动见[普通文件变更与防覆盖边界](changes.md)。

**仅覆盖 #15 的隔离入口。** [Connect](../../../internal/localprovider/provider.go) 借用假宿主独占的 `dcgrant.Prepare` 授权，用仓库已有的官方 Go MCP SDK v1.9.1 和 `NewInMemoryTransports` 连接一对会话。测试经 `ClientSession.ListTools` 和 `CallTool` 操作临时文件。没有新增命令入口、监听器、Device 或网关接线。默认命令的无 CGO 依赖树不含此包。

基线为 `63d863f4e7d61cac734b48214bdef4ae2b9e22fb`。恢复中断前的暂存实现后，测试改为单独验证多种授权子集，移除了测试对网关目录检查的直接调用。下列证据均来自最终版本。日志开头的 HEAD 是提交前的基线，受测包的 Git 树为 `9c210f023f215b7efa784cafed73f445b50b3f7f`，可在本次提交上用 `git rev-parse HEAD:internal/localprovider` 核对。

## 与现行授权和执行入口的只读对照

| 参考版本 | 对接时须保留的行为及差异 |
|---|---|
| [1.5 期生产参考](https://github.com/uichat-mira/cloudpiercer/tree/85cd0e703dd94d95179276625e2339acb866e625) `85cd0e703dd94d95179276625e2339acb866e625` | 对比专项基线，配对入口增加设备锁，受信主机工具集合扩大，外层路由增加注解。专项分支另有 REL-015 的 `LoadWithRoots` 句柄绑定。测试仍只借用该句柄和本次明确授予的工具。 |
| [复验时的 dev](https://github.com/uichat-mira/cloudpiercer/tree/0b46d0eabcde1f2da8df957c8e0113895fcd9b02) `0b46d0eabcde1f2da8df957c8e0113895fcd9b02` | 相对生产参考，配对管理发生变化，`gateway/mid.go` 和 `registry.go` 可按显式选择的已授权设备子集检查委托和凭据绑定。Device 入口、DC 配置和下列四个文件保持一致。没有合并或改动任一参考版本。 |

两个参考版本和专项基线的 `internal/dc/runtime.go` 与 `internal/gateway/{bridge,ownership,progress}.go` 内容一致。受管 Device 仍走 `dc.Load → Config.Run/Start → Provider.ServeWork`，在发布就绪前校验配置和目录。网关按实际授权过滤目录，校验请求、消费者和 generation，从首个文本项第一行绑定句柄，按请求分发进度和取消。这里仅验证对应的 SDK 会话类型和搜索首行格式。共享接口变更仍须先与一期负责人协调。

## 基准与实际差异

源自 [Desktop Commander v0.3.5](https://github.com/wonderwhy-er/DesktopCommanderMCP/tree/d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b) 固定提交 `d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b`，依据 `src/tools/schemas.ts`、`src/handlers/search-{handlers,answers}.ts`、`src/server.ts` 和 `src/utils/internal-facts.ts`。保留[上游 MIT 许可](../rel016/LICENSE)。本次直接复用已留存的四份数据，SHA-256 见 Linux 日志，未运行 Node、上游测试或任何命令工具。

| 验证 | Linux amd64 实测 |
|---|---|
| [发现及拒绝](../../../internal/localprovider/provider_test.go) | 从[冻结的 25 项](../rel014/catalog.json)仅提取 `read_file`、`edit_block`、`start_search`、`get_more_search_results`、`list_searches`、`stop_search`。六项全授、仅读、仅编辑、仅启动和取页分别返回 6、1、1、2 项，逐项比对名称、输入 schema、无输出 schema 和注解。SDK 显式序列化默认 `idempotentHint=false`。说明文字限定本地子集。数量随授权变化。 |
| [读取和编辑](../../../internal/localprovider/files_test.go) | [单文件读取](../rel016/read.jsonl) 11 条文本逐字相同。[编辑夹具](../rel014/linux-edit-evidence.zip) 21 条最终文件逐字节相同。15 条成功预览和 3 条次数不符的文本相同。2 条精确未命中省去模糊建议。空旧串对应 1 条参数错误。另测空替换、CRLF 和写后读回。 |
| [搜索分页](../../../internal/localprovider/search_test.go) | [六组上游记录](../rel018/linux.jsonl)各比整页、首项、次项、越末页，共 24 页。覆盖文件名、默认及显式隐藏、文本筛选、零结果和一处命中显示三行。对齐会话 ID、根相对路径并略去运行时长，比较公开分页文本和全量行集合，再按本快照顺序验证页位置。负偏移尾读另测。 |
| [隔离与取消](../../../internal/localprovider/cancel_test.go) | 不同根及同根的独立授权均不能互列、互取或互停。编辑后旧快照稳定。测试 SDK 收到请求后、交给操作层前取消，客户端及处理器均收到取消，文件和列表不变，同连接的其他读取仍可用。另以真实已完成快照单测返回预览前取消的清理。单核和三核调度下的定向 race 均通过。 |

## 运行边界

- [假宿主](../../../internal/localprovider/provider_test.go)只在 `t.TempDir` 创建不可执行的安装元数据、独立状态目录、受保护标记和唯一授权的工作目录。宿主为每个隔离实例准备独立且不可变的 Grant。工具逐次沿用 `dcgrant` 检查。不同消费者不得复用同一 Grant，SDK 连接本身不提供消费者身份。
- 空授权或含未实现工具的授权无法建立会话。未注册工具走 SDK 参数错误。已注册工具的越界访问、无效输入和不支持选项通过固定错误文本与 `isError` 报告，不回显底层错误。精确编辑次数不符及未命中保留上游的普通文本拒绝。结果只含一个文本项，SDK 元数据只允许固定 `serverInfo`，搜索内部计数不作为结构化数据发送。
- 单次参数 JSON 上限 2 MiB。拒绝重复键、未知字段、显式 null、错误大小写、URL 模式、UI 和结构化文档操作。读取只用整数分页。编辑只对既有普通文本做精确替换。文件、编辑和预览沿用操作层上限。
- 搜索只接受已授权根、简单文件名或普通正文词，忽略大小写。正文支持 0 至 5 行上下文、隐藏选项及 `*.txt` 筛选。拒绝自选超时、结果上限、提前停止策略、正则扩展和未支持的模式。启动同步等待快照，具备取页授权才预览前 10 项。省略根路径、查询和计时信息，列举仅返回此授权的 ID。失效或外来 ID 统一报错。
- 直接复用每份授权最多 8 个搜索、5 秒扫描、5 分钟保留、每快照最多 1024 行及 256 KiB 文件名和匹配文本预算。取消恰逢快照已发布、预览尚未返回时，仅有停止授权才立即尝试释放。否则沿用到期或 Grant 关闭清理。取消不回滚已提交编辑，也不重放结果未知的调用。

## 复跑与剩余验收

2026-12-14，Debian 13，Linux 6.18.64，amd64，普通用户，Go 1.27.5。仓库根目录已有模块缓存时可直接运行以下命令。完整命令和结果见 [linux.log](linux.log)，含只读接口差分、独立网关单元回归、默认入口依赖检查及不同调度下的 race。

```bash
set -eu
export GOTOOLCHAIN=local GOPROXY=off
out=$(mktemp -d)
go mod verify
go vet ./...
go test -race -count=1 -timeout=120s -cover -v ./internal/localprovider
go test -race -count=1 -timeout=60s -v ./internal/gateway
go test -race -count=1 -timeout=60s -v -run '^Test(GrantConfig|CheckedDirectory|ValidateTargetsKeepsConfiguredNames)$' ./internal/dc
go test -race -count=1 -timeout=150s ./internal/localfs/...
CGO_ENABLED=0 go build ./internal/localprovider
CGO_ENABLED=0 go build -o "$out/cloudpiercer" ./cmd/cloudpiercer
```

Linux 上述检查通过，新包语句覆盖率 94.8%。Windows/amd64、macOS/arm64、Android/arm64 仅做目标 vet 和测试程序编译，未实跑。未运行含进程、网络和设备场景的全仓测试。

真实 Device 入口、配对和凭据撤销、`/mcp` 与 `/device`、消费者跨设备授权、generation 更新与旧句柄失效、进度和远程断流取消、已提交操作的结果未知、运行中扫描的 SDK 停止时序均待后续验证。终端、进程、系统信息和其余工具未接入。综合替代范围留给 [REL-022](https://github.com/uichat-mira/cloudpiercer/issues/16)。

**回退**时由测试宿主停止发起调用、排空并关闭 SDK 两端，再关闭 Grant。代码和证据在同一独立提交，可整体回退。没有切换默认 Provider、生产配置或部署，真实 Device 的切换和回退仍待单独验收。
