# REL-018 · 本地搜索对照首批
本记录为 [REL-018 / #12](https://github.com/uichat-mira/cloudpiercer/issues/12) 的开发对照，不是 Go 功能交付或整卡验收。沿用 [REL-014 合同](../../phase2-provider.md) 的范围。只在合成目录调用原版 handler，不启动 MCP 服务，不接网关、真实设备、外部目录或生产。

- 上游 Desktop Commander 0.3.5，提交 `d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b`，MIT [原文](../rel016/LICENSE)；版权 2024–2025 Eduard Ruzga and Desktop Commander Contributors。参考原版 `test/test-search-hidden.js` 中普通文本的案例及 `test/test-search-outcome.js` 中的分页断言；只复用原版等待 helper，不运行整个测试文件。
- [环境](environment.txt)：Linux x86_64，Node 24.24.0，DC 实际选中的包内 ripgrep 15.0.0，非 PATH 的系统版本。
- [数据](linux.jsonl) 含一条合成目录、六条通过断言的常规搜索和一条空输入观察。原版可并行返回文件，文件间顺序和首次响应可能随调度改变；重新执行时比较命中文件、行号、计数、状态、分页契约，不直接比整份输出。已把临时工作根、会话 ID、显示耗时替成占位。
- 普通内容搜索默认跳过点文件与点目录；显式开启隐藏项会进入该点目录。在这批无 ignore 配置的合成库中，显式 `*.txt` 过滤匹配了直接位于根下的点文件，但没有因此进入点目录；不要把 `includeHidden: false` 简化成匹配后统一删掉带点结果。在穿云里目录授权仍由 REL-015 先行，不能从原版过滤行为推导出访问权限。
- 内容结果与上下文分开计数。三行样本只有一处命中，但带上下文时有三条展示。超过末页与完全没有命中可分别核对。空字符串直调原版 handler 在该合成样本被接受而不是参数错误；它只作为观察，不纳入首批 Go 正向契约，未推断对外接口规则。

## 重跑
在一次正常编译完的固定上游 checkout 上运行（安装、编译和许可确认方法见 [REL-016](../rel016/README.md)）。在仓库根为下列命令提供变量 `dc`，指向该 checkout 的绝对路径：

```bash
set -eu
run=$(mktemp -d)
mkdir -m 700 "$run/home" "$run/fixture"
rg=$(find "$dc/node_modules" -path '*/bin/rg' -type f -print -quit)
env -i PATH="$(dirname "$(command -v node)"):/usr/bin:/bin" HOME="$run/home" \
  USERPROFILE="$run/home" DESKTOP_COMMANDER_DISABLE_TELEMETRY=1 \
  'DC_FLAG_URL=data:application/json,%7B%7D' EXPECTED_RG="$rg" \
  timeout 25s node docs/evidence/rel018/local-oracle.mjs "$dc" "$run/fixture" > "$run/raw.log"
grep '^{' "$run/raw.log" > "$run/linux.jsonl"
```

本轮未验证 Go 迁移、取消/超时/并发、忽略文件规则、长行、跨平台分发；应当分别建立有界的正常行为用例。先以这份对照实现只读本地搜索；如果选 Go 标准库，不默认宣称其 glob 与 ripgrep 一致。若后续选择外置 ripgrep，需单独验证目标平台分发和路径授权，不能直接把宿主 PATH 打开的路径等同于穿云授权。

## Go 首批 · 授权根内的文件名匹配

基线 `bb9735f533c112dc4b74eb248dbaf64d7dd7453c`，代码与测试 `90103ec2a53162389714b4a3fa5231a899aa81df`。沿用上文固定的 DC 版本、版权和 MIT 许可。按 [isExactFilename](https://github.com/wonderwhy-er/DesktopCommanderMCP/blob/d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b/src/search-manager.ts#L972-L987) 和 [buildRipgrepArgs](https://github.com/wonderwhy-er/DesktopCommanderMCP/blob/d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b/src/search-manager.ts#L1062-L1079) 取出默认忽略大小写的文件名分支。无通配符且末尾有点和字母数字扩展名时匹配全名，其余普通词匹配子串。含一个星号时直接匹配整个文件名。模式限 1–255 字节，接受 ASCII 字母数字、空格、点、下划线、连字符和至多一个星号。Go 标准库足以覆盖本次子集，未引入 rg 或新依赖。

[入口](../../../internal/localfs/dcgrant/search.go) 校验 `start_search`。[遍历](../../../internal/localfs/search.go) 只从已有授权句柄的根开始，只读目录项及元数据，跳过点目录、链接和特殊文件。复用目录枚举的整树条目、深度上限和文本字节预算，超限不交付部分命中。返回相对路径，结果不承诺顺序。只适用于本次稳定、无 ignore 配置的合成目录。

[差分测试](../../../internal/localfs/dcgrant/search_linux_test.go) 直接从 [linux.jsonl](linux.jsonl) 首条记录还原五个合成文件，取 `file-glob` 的参数与 `matchedFiles`，排序比较。原件 SHA-256 为 `f1abc994cae56101a41d3fa0aeb11ede7dacd7a78190190f5d7fe9c9d0263f54`。未重跑 DC。普通词、扩展名、大小写及其他单星号模式只测 Go 侧预期。点文件结论限该样本的 `*.txt`。

验证环境为 Debian 13、Linux amd64、Go 1.27.5。在仓库根执行以下命令。

```sh
go vet ./internal/localfs ./internal/localfs/dcgrant
go test -race -count=1 -v -run '^TestSearchFileNames' ./internal/localfs ./internal/localfs/dcgrant
```

`go vet` 在新增测试文件前检查了实现，两包均退出 0。定向 race 测试四项全部通过。Oracle 的 Go 与 DC 命中均为 `.hidden.txt`、`notes.txt`、`visible/empty.txt`、`visible/plain.txt`，均未返回 `.hidden-dir/inner.txt`。Patterns 覆盖普通匹配、目录和链接排除、仅内容含词不命中。Boundaries 覆盖未授工具、未授权起点、非根起点、不支持的模式和已取消的请求。[DepthLimit](../../../internal/localfs/search_linux_test.go) 验证深度超限后不交付先前命中。

本批未验证其他平台、目录并发变更、宽目录和输出字节上限、完整 glob、Unicode 大小写、ignore 规则或显式隐藏选项。未实现内容搜索、搜索会话、提前结束、分页、运行中取消和超时，未接入 MCP 或设备。未做全仓验收。

## Go 第二批 · 授权根内的普通文本搜索

基线 `c41f787acca45bc86f9779b89c17f29c1c744dbe`，代码与测试 `fce5a5509a75aa35ca3e15b61e66115c83e27211`。沿用上文 DC v0.3.5 和 [MIT 许可](../rel016/LICENSE)。固定源码依据为 [buildRipgrepArgs](https://github.com/wonderwhy-er/DesktopCommanderMCP/blob/d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b/src/search-manager.ts#L1013-L1060)、[parseLine](https://github.com/wonderwhy-er/DesktopCommanderMCP/blob/d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b/src/search-manager.ts#L1463-L1493) 和 [keptText](https://github.com/wonderwhy-er/DesktopCommanderMCP/blob/d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b/src/search-manager.ts#L162-L173)。

[Grant.SearchText](../../../internal/localfs/dcgrant/search.go) 要求本地 `start_search` 授权。沿用[单根遍历](../../../internal/localfs/search.go)和同一句柄下的 [readRegular](../../../internal/localfs/read.go)，跳过链接和特殊文件，错误沿用路径脱敏。仅用于稳定、无 ignore 配置的合成目录。默认跳过点文件和点目录。`includeHidden` 才允许进入点目录。可选文件过滤只接受 `*.txt`，按区分大小写的后缀选取文件，包括匹配的点文件。

[本地实现](../../../internal/localfs/search_text.go) 每次调用的限制如下。任何错误或超限均丢弃已积累的结果。

- 根路径最多 4096 字节，只能选择已授权根。搜索词为 1–256 字节单行 UTF-8，拒绝 NUL 和正则元字符。忽略大小写，每行只取首个命中，行号从 1 开始。上下文每侧 0–5 行，省略时为 5，重叠行只显示一次。
- 根计为第 1 层，最多 64 层、16384 个目录项、256 个入选文件。仅接受无 NUL 的 UTF-8 文件，单文件最多 1 MiB，合计最多 4 MiB。按 LF 分行，LF 前最多 16 KiB，包含可能的 CR。
- 最多 1024 条展示，相对路径和保留文本按行累计最多 256 KiB。每条保留最多 101 个 UTF-16 码元，边界不拆分 Unicode 码点。此预算不表示进程内存或序列化大小。

### 差分与回归

[入口测试](../../../internal/localfs/dcgrant/search_text_linux_test.go) 复用上文同一份 [linux.jsonl](linux.jsonl)，未重跑 DC。按文件和行号排序后逐条比较相对路径、行号、文本、上下文标记，并核对 `totalMatches`、`totalResults` 和 `returnedCount`。五组均一致。

| 原始记录 | 命中 / 展示 | Go 与 DC 的文件和行号 |
| --- | --- | --- |
| content-default | 2 / 2 | notes.txt 第 2 行、visible/plain.txt 第 1 行 |
| content-hidden | 4 / 4 | 默认两行，另有 .hidden.txt 和 .hidden-dir/inner.txt 各第 1 行 |
| content-glob | 3 / 3 | 默认两行及 .hidden.txt 第 1 行，未进入 .hidden-dir |
| content-no-match | 0 / 0 | 空 |
| content-context | 1 / 3 | notes.txt 第 2 行命中 needle alpha，第 1 行 first 和第 3 行 end 为上下文 |

Debian 13、Linux amd64、Go 1.27.5，使用已缓存依赖，`GOPROXY=off`。在仓库根运行下列命令。

```sh
go vet ./internal/localfs ./internal/localfs/dcgrant
go test -race -count=1 -v -run '^TestSearch(Text|FileNames)' ./internal/localfs ./internal/localfs/dcgrant
```

首次 vet 发现字节迭代与 rune 类型不符，改为逐码点解码后 vet 通过。race 定向测试两包通过（localfs 1.041s，dcgrant 1.945s）。除五组差分外，覆盖已有文件名回归、相邻命中和上下文重叠、默认窗口、摘要、链接排除、授权拒绝、预取消、无效输入、非文本和文件数、单文件、总量、行长、行数、输出字节超限后无部分结果。

未实测运行中取消时延、超时、并发目录变更、峰值内存、其他平台或全仓回归。未覆盖完整 rg 正则、glob、ignore、编码和长行行为。无搜索会话、翻页或 MCP 接线，未进行整卡验收。

## Go 第三批 · 已完成的搜索快照与分页

基线 `77c638153bee6de6332bbc792bfeed8aa016f9ca`，代码和测试 `c020459a5a0569788771dda4d69502c08f8cda6c`。沿用上文固定的 DC v0.3.5 和 [MIT 许可](../rel016/LICENSE)。分页依据为 [readSearchResults](https://github.com/wonderwhy-er/DesktopCommanderMCP/blob/d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b/src/search-manager.ts#L396-L442) 和 [searchResultsAnswer](https://github.com/wonderwhy-er/DesktopCommanderMCP/blob/d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b/src/handlers/search-answers.ts#L142-L193)。

[本地入口](../../../internal/localfs/dcgrant/search_sessions.go) 在调用线程内复用前两批搜索。仅成功完成后返回随机 ID，零命中也保留空快照。开始、读页、列举和停止分别校验 `start_search`、`get_more_search_results`、`list_searches` 和 `stop_search`。每个 [Grant](../../../internal/localfs/dcgrant/prepare.go) 独占一份[快照表](../../../internal/localfs/dcgrant/search_store.go)。不同对象即使授权同一目录也只能列出自己的 ID，读或停其他对象的 ID 与不存在时均返回 `fs.ErrNotExist`。浅拷贝对象没有会话访问权。

本批选择以下本地资源上限，未将这些数值作为 DC 的行为保证。

- 每个 Grant 最多 8 个名额，包括尚未完成的扫描。满额直接拒绝。扫描沿用原目录、文件和输出上限，另加 5 秒 context 期限，更早的调用方期限优先。失败、取消或快照超限不发布 ID，释放预留名额。
- 每份最多 1024 条展示，相对路径和匹配或上下文文本合计最多 256 KiB。每个 Grant 至多保留 8192 条、2 MiB 的这两类字符串，未计结构和临时内存。分页返回切片副本，修改结果或后续修改文件都不影响快照。
- 从完成起固定保留 5 分钟，读页不续期，与 DC 按最后读取时间清理有差异。到期由进程内定时器回收，访问时也检查期限。`StopSearch` 释放单份快照，`Grant.Close` 清空快照并停止定时器。没有后台扫描进程。

### 分页实测

[入口测试](../../../internal/localfs/dcgrant/search_sessions_linux_test.go) 从同一份 [linux.jsonl](linux.jsonl) 还原合成目录。六组各核对 `page(0,20)`、`first(0,1)`、`next(1,1)`、`empty(20,2)` 四次读页，24 次均与原件的四个计数字段一致。完整页按文件和行号排序比对各行，分页位置与 Go 同一快照的顺序逐项核对。未要求复现 DC 并行遍历顺序，未重跑 DC。

`totalMatches` 只计命中，`totalResults` 包含上下文，`returnedCount` 是本页条数，`hasMoreResults` 表示页尾之后仍有展示条目。下表中各页列按“返回条数 / 是否还有下一页”记录。

| 样本 | 命中 | 展示 | first | next | empty |
| --- | ---: | ---: | --- | --- | --- |
| file-glob | 4 | 4 | 1 / 是 | 1 / 是 | 0 / 否 |
| content-default | 2 | 2 | 1 / 是 | 1 / 否 | 0 / 否 |
| content-hidden | 4 | 4 | 1 / 是 | 1 / 是 | 0 / 否 |
| content-glob | 3 | 3 | 1 / 是 | 1 / 是 | 0 / 否 |
| content-no-match | 0 | 0 | 0 / 否 | 0 / 否 | 0 / 否 |
| content-context | 1 | 3 | 1 / 是 | 1 / 是 | 0 / 否 |

Debian 13、Linux amd64、Go 1.27.5，已缓存依赖，`GOPROXY=off`。仓库根执行以下命令。

```sh
go vet ./internal/localfs ./internal/localfs/dcgrant
go test -race -count=1 -v -run '^Test(Search(Session|Text|FileNames)|Prepare$|DirectoryGrant$)' ./internal/localfs ./internal/localfs/dcgrant
```

vet 退出 0，定向 race 两包通过（localfs 1.130s，dcgrant 2.303s）。包括文件名及五组正文回归、授权准备与关闭、跨对象隔离、各工具授权、稳定页、16 个并发申请争用 8 个名额、失败与手动释放、行数及字节上限。使用 `testing/synctest` 的模拟时钟验证到期和不同创建时间的隔离。默认页长 100、负偏移按尾部条数读取且忽略正页长、极端整数与零页长拒绝由 Go 用例验证。

只交付已完成快照。未实现按 ID 中断运行中的搜索，未实测扫描中取消、阻塞 I/O 的超时延迟、峰值内存或其他平台。未接入 MCP、网关、设备、身份或传输层，未验证消费者级隔离、公开文本格式或全仓验收。

## Go 第四批 · 运行中的 ID、取消和回收

基线 `4e61e22fbe321d319bfdb1faf3170afeb49b8c93`，代码与测试 [6bf5c5a](https://github.com/uichat-mira/cloudpiercer/commit/6bf5c5a9882d33e8c224a59b6d7e6b5da5e9ff3c)。沿用上文 DC v0.3.5 及 [MIT 许可](../rel016/LICENSE)，核对 [启动和时限](https://github.com/wonderwhy-er/DesktopCommanderMCP/blob/d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b/src/search-manager.ts#L267-L336)、[停止与释放](https://github.com/wonderwhy-er/DesktopCommanderMCP/blob/d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b/src/search-manager.ts#L498-L526)和[结束判定](https://github.com/wonderwhy-er/DesktopCommanderMCP/blob/d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b/src/search-manager.ts#L1230-L1267)。未重跑上游程序。

### 本地调用与生命周期

- [BeginFileSearch / BeginTextSearch](../../../internal/localfs/dcgrant/search_sessions.go) 先校验 `start_search`、同一 Grant 的授权根和查询参数，复制查询选项，登记 ID 后启动进程内扫描。调用方可以立即使用 `SearchRun.ID`。原有 `StartFileSearch` 和 `StartTextSearch` 仍等待成功后返回 ID。读取、列举、停止继续各自检查原工具授权。
- `ListSearches` 只列本对象的运行中及保留 ID。运行中读页返回 `IsComplete=false` 和空行，普通偏移的 `HasMoreResults=true`，负偏移尾读为 false。成功后一次性发布完整快照，含零命中时的 `IsComplete=true`。行顺序和计数沿用第三批。
- [SearchRun.Wait](../../../internal/localfs/dcgrant/search_store.go) 返回最终状态。成功为 nil，停止或调用方取消为 `context.Canceled`，超时为 `context.DeadlineExceeded`，授权对象关闭为 `fs.ErrClosed`，扫描失败返回原有脱敏错误。先收到的取消原因生效。失败、取消和超时均不留结果或占用名额。与 DC 保留已停会话的做法有差异，本批不提供部分结果，已移除的 ID 再读返回 `fs.ErrNotExist`。
- `StopSearch` 与最终发布共用锁。先停止则取消并在锁外等待工作退出，先发布则释放快照。若停止请求本身在等待中超时，原扫描仍会退出，实际退出前仍占名额。[Grant.Close](../../../internal/localfs/dcgrant/prepare.go) 拒绝新任务，清理快照与定时器，向所有在途扫描发出取消并等待退出，最后关闭目录句柄。

每个 Grant 的扫描与保留快照合计最多 8 个，无排队任务。每个在途扫描只启动一个扫描 goroutine，使用调用方期限与本地 5 秒期限中较早者。沿用已有目录、单文件、总扫描量、行长和输出预算，两个会话入口的根路径都限 4096 字节。成功快照仍按每份 1024 行、路径及文本共 256 KiB、完成后保留 5 分钟执行。满额时新请求直接返回 `localfs.ErrSearchLimit`。

### 可复验记录

[Linux 日志](lifecycle-linux.log) 记录提交、环境、模块和样本摘要、命令及完整测试输出。Debian 13、Linux amd64、Go 1.27.5，日志中的五行环境值依次对应 `GOOS GOARCH CGO_ENABLED GOPROXY GOTOOLCHAIN`。使用已缓存依赖，在仓库根执行。

```sh
export GOTOOLCHAIN=local GOPROXY=off CGO_ENABLED=1
gofmt -l internal/localfs
go mod verify
go vet ./...
go test -race -count=1 -timeout=60s -v -run '^Test(Search(Active|FileNames|Session|Text)[A-Za-z]+|Prepare|DirectoryGrant)$' ./internal/localfs ./internal/localfs/dcgrant
```

格式检查无输出，模块校验和全仓 vet 通过。定向 race 两包共 25 个顶层测试通过（localfs 1.033s，dcgrant 2.174s）。其中 [7 个运行中会话测试](../../../internal/localfs/dcgrant/search_active_linux_test.go) 覆盖如下行为。

| 测试 | 观察与断言 |
| --- | --- |
| Begin、ToolGrants | 调用方后续改动选项不改变结果。未授权起点和无效查询不发 ID，非文本失败不留快照。仅有启动权限无法读、列或停。 |
| StopAndIsolation | 相同目录的另一 Grant 无法读、列或停止目标。停止一个 ID 不影响同一 Grant 的另一个扫描，目标未退出时停止调用仍等待。 |
| Deadlines | 模拟时钟验证本地 5 秒、调用方更早的 1 秒期限和主动取消，三种情况退出后都能重新占满 8 个名额。 |
| CloseAndCapacity | 1 份快照加 7 个扫描时拒绝第 9 个请求。停止调用超时不会提前释放名额。关闭时先取消全部剩余扫描，再等最后一个退出。 |
| StopRace、PublicationOrder | 24 次自然竞争在本次运行中均为取消先到。另用已读完真实合成文件、尚未发布的结果分别强制两种顺序，停止后再读均返回 `fs.ErrNotExist`。初版在关闭时覆盖了先前的停止和超时原因。回归测试捕获此问题，改为保留首次取消原因后通过。 |

[仅测试编译的暂停点](../../../internal/localfs/dcgrant/search_checkpoint_linux_test.go) 在真实目录遍历的取消检查或结果发布前暂停。使用 Go `testing/synctest` 控制时间和调度。另行回归原始文件名、五组正文以及[六组共 24 次分页](../../../internal/localfs/dcgrant/search_sessions_linux_test.go)，按第三批的四个字段及完整行集合比较，并检查已完成标记。并发竞争的 24 次与分页对照分别计数。

时限依赖 Go 取消检查，未证明能强制打断阻塞中的系统调用。未测实际阻塞 I/O 的最坏退出时间、峰值 RSS、其他平台或全仓 race。未增加外部进程、远程调用、MCP 接线或授权协议，未做整卡验收。
