# REL-017 · edit_block 普通文本精确匹配

[任务 #11](https://github.com/uichat-mira/cloudpiercer/issues/11) 的首个独立切片，起点 `f92d89c21f26382455d8207a3db7683384b80ffa`。2026-12-13，Debian 13.7、Linux amd64、Go 1.27.5。按组织 AGENTS.md 2026-09-16.2、仓库指引和[二期合同](../../phase2-provider.md)核对。仅在合成临时根通过 [Grant.EditBlockExact](../../../internal/localfs/dcgrant/edit.go) 调用，未接入协议、MCP、Device 或一期运行路径。

## 依据与实际对照

已检出 [Desktop Commander v0.3.5 固定提交](https://github.com/wonderwhy-er/DesktopCommanderMCP/tree/d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b)，核对 [MIT 原文](../rel016/LICENSE) 逐字节相同。Copyright (c) 2024-2025 Eduard Ruzga and Desktop Commander Contributors。

- `src/tools/schemas.ts` 的 EditBlockArgsSchema、`src/tools/edit.ts` 的 handleEditBlock 和 performSearchReplace 决定参数校验、非重叠计数、次数提示和首处预览。仅移植普通文本路径。省略次数取 1，空替换可删除。先按 `src/utils/lineEndingHandler.ts` 检测首个换行，无换行时取 LF，只转换搜索和替换串。预览沿用原版的 LF 分行、末尾空行、原替换串 LF 数及前后 10 行上下文。
- 已读 `test/test-edit-block-{line-endings,occurrences,overlapping-matches}.js`，复用其 [Linux 原版执行记录](../rel014/linux-edit-evidence.zip)。本次没有重跑 Node 或重新采样。[Go 测试](../../../internal/localfs/dcgrant/edit_test.go) 从 ZIP 读 fixtures.json，校验 SHA-256、提交和数量。每条独立建根，解码 before_base64，调用后直接比较 after_base64，不统一换行。6 条未写入另核对文件身份、模式和修改时间。
- [本次逐条日志](replay.log) 对应原脚本内序号。21/21 文件结果相同。原版正常返回均为一个 text 且无 isError。Go 在本地层核对文本和结果类别，未生成或验证 MCP 包装。

| 原脚本及序号 | 上游观测 | Go 实测 |
| --- | --- | --- |
| line-endings 1–9、11–12，occurrences 3–5，overlapping-matches 2 | 15 次成功，含 CR、LF、CRLF、混合换行、800 行中第 401 行、上下文和多次替换 | 文件和预览逐字节一致 |
| occurrences 1–2，overlapping-matches 1 | 预期/实际为 1/4、3/1、2/1 | 仅展开原件的 `{FILE}`，3 条提示全文一致，零替换 |
| occurrences 7 | 空 old_string，抛 ZodError | 返回 fs.ErrInvalid，无文本。保留参数失败类别，未复刻 Zod 包装 |
| line-endings 10，occurrences 6 | 零命中，进入 fuzzySearchCore，分别报告 0%、25% | 返回 `Search content not found in <文件名>.` 和 NeedsFuzzy，零替换。未计算相似度、差异、耗时或写日志 |

固定上游的 0.7 用于相似提示。未移植或验证模糊算法、阈值及提示，也不自动替换。以上两条只证明精确未命中和原件不变。

## 执行与复现

以下命令在仓库根运行。修改前已分别跑通 `go test -count=1 ./internal/localfs` 和 `go test -count=1 ./internal/localfs/dcgrant`。只加入回放测试时因缺少 EditBlockExact、EditResult 编译失败。加入实现后下列定向测试、文件层 race、全仓 vet、模块校验及 Linux 构建通过。

```bash
set -eu
run=$(mktemp -d)
# 仅复核源码和许可需要拉取 DC
git init -q "$run/dc"
git -C "$run/dc" fetch --depth=1 https://github.com/wonderwhy-er/DesktopCommanderMCP.git d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b
git -C "$run/dc" checkout -q --detach FETCH_HEAD
cmp "$run/dc/LICENSE" docs/evidence/rel016/LICENSE

go test -count=1 -v -run 'Test(EditExact|AtomicFailure)' ./internal/localfs/... > "$run/replay.log"
grep -E '^(=== RUN   TestEditExactOracle/|    edit_test.go:|--- PASS:|ok[[:space:]]|PASS$)' "$run/replay.log"
go test -race -count=1 ./internal/localfs/...
go vet ./...
go mod verify
CGO_ENABLED=0 go build -o "$run/cloudpiercer" ./cmd/cloudpiercer
```

另测空替换、字面量、UTF-8 BOM、非 BMP、组合字符与预组合字符区分、跨行预览、未指定/零/小数次数、无效文本、限额、缺失文件、取消、工具与目录授权拒绝，以及同一 grant 下 12 次并发编辑无丢失。原有 TestAtomicFailure 验证暂存短写或取消时的清理。未执行全仓 race、真实设备、外部目标或生产验证。

## 文件层限制

- 复用 `edit_block` 既有授权和 [Roots.UpdateRegular](../../../internal/localfs/atomic.go) 的锁、快照与提交。仅普通 UTF-8 无 NUL 文件，拒绝 DC 的 DOCX、PDF、表格和图片专用后缀。未移植通用二进制探测、专用格式或范围编辑。原文及结果各限 16 MiB，两个输入串各限 1 MiB，含状态的预览限 1 MiB。扩张和预览超限均在发布前拒绝。
- 原子替换以 0600 新建同目录文件后改名，无法复制原权限。本切片仅允许已有模式为 0600 的文件，0644 和 0700 回归均验证原件不动。仍会更换 inode，未保证所有者、ACL、扩展属性、硬链接关系或特殊 umask 下的权限保留。文件层未改动，通用权限保留和外部并发修改仍待处理。
- 文件适配仅在 Linux/Darwin 构建标签下提供。本次仅在 Linux 合成目录实测。未测 macOS、Windows、Termux、磁盘耗尽、掉电、跨 grant 写入或其他程序同时修改。未改变原有授权、公开工具和默认运行方式。

后续批次见[只读模糊建议及上游差分](fuzzy.md)。

## Linux 普通权限后续批次

从 `e4e42357cf9ae47eb1f50c9dfa949092fa1711fd` 继续。前文的仅 0600 限制在 Linux 编辑入口扩为 **0600、0640、0644** 三种完整模式。带执行、组写、其他写或特殊位的模式不在集合内。沿用既有 edit_block 工具与目录授权、打开检查、锁、暂存、同步及改名提交。未改变普通写入、追加和 Base64 替换的权限策略，未增加公开调用入口。

[编辑专用检查](../../../internal/localfs/editmode_linux.go) 要求单链接，源与暂存文件均能列出属性且没有可见扩展属性。暂存文件的 UID/GID 必须与原件一致，未调用 chown。只在已打开的暂存描述符上设置许可位并读回验证，随后同步关闭，提交前再检查目标身份、模式、链接数、UID/GID、ctime、大小与修改时间。失败不回退为直接写。**改名会更换 inode**，没有复制属主、ACL、xattr 或硬链接关系，也不保证识别文件系统隐藏的元数据。检查与改名之间仍有时间窗口，未证明可隔离外部写入。

2026-12-13 Debian 13.7 linux/amd64，Go 1.27.5，[本批日志节选](mode.log)。在合成临时目录中，三种模式均验证次数拒绝及模糊提示不改文件，成功后重新读取权限及字节。多链接、用户扩展属性、sticky 位、0664 和 0700 均拒绝。另在 0644 原件上注入短写、取消及暂存扩展属性，原文件身份、修改时间、权限和字节不变，无残留暂存项。两套 21 条原件回放及 8 条建议样本回归通过。未实测不同 UID/GID、真实 ACL、特权位、非 Linux 平台、外部进程并发、异常文件系统或掉电。未运行全仓 race、实机或远程链路。

```bash
set -eu
go test -count=1 -v -run 'Test(EditFuzzy|EditExact|AtomicFailure|EditMode|AtomicMode)' ./internal/localfs/...
go test -count=1 -race ./internal/localfs/...
go vet ./...
CGO_ENABLED=0 go build -o "$(mktemp -d)/cloudpiercer" ./cmd/cloudpiercer
```
