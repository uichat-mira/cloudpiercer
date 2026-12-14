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
