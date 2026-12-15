# REL-016 · 普通文件操作续测与上游差异（2026-12-15）

基线 [上一轮实测](2026-12-15.md)，固定原版 DC v0.3.5 d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b。通过穿云 Mac pilot 与 Windows 工作机复验。只在 beta 施工，不修改生产、授权、原版或 Device 接入。

## 已修复：同一 grant 内 Windows 跨目录根普通文件移动

旧 renameBetweenRoots 返回 unsupported。将原 TestMoveScope 的 Windows 特例替换为真实同卷跨根成功及原件身份断言，修复前失败；修复后通过，原有越界、取消等负向断言保留。采用现有 x/sys/windows 的 NtCreateFile、NtSetInformationFile，参照 [Microsoft FILE_RENAME_INFORMATION](https://learn.microsoft.com/windows-hardware/drivers/ddi/ntifs/ns-ntifs-_file_rename_information) 和 [Go 标准库 Renameat](https://go.dev/src/internal/syscall/windows/at_windows.go)，两端父目录保持原授权句柄。无复制删除 fallback；保留既有底层普通文件替换契约，不改变 MCP 当前 no-replace 与仅首根相对路径约束。本次没有声称该约束是产品最终要求。

代码候选 [11b2c34](https://github.com/uichat-mira/cloudpiercer/commit/11b2c345fbd039a88a6af87eb0165df567c4c71a)。Windows 本地 d77a8ff5c766fe267d11e406ab5e50d6abbf4d39，tree 25f8a81d20d96571878e84c7eab0270c6fffd314；远端在上一轮证据提交上增加相同两个代码 blob（5e6bafab9aec6ccae8d0b14d17577553a7f1420f、e1ac050ac0eca96f44a92e48c87a9b4f9113adc3），额外差异仅为先前文档。Windows 原生测试实际通过后才提交。

## 本轮执行

- [原版 Mac 12 模块](macos-upstream-files.log)：test-atomic-write、directory-creation、file-info-folder、list-directory-entries、move-file、read-file-large-offsets、read-file-line-breaks、read-file-line-limit、read-file-stream-close、read-multiple-files、svg-text、write-file-line-count，12 passed / 0 failed / 0 skipped checks。包含原版链接、目录及跨卷 move；其中 URL、图片预览等退役功能不作为 Go 要求。固定 checkout 干净，Node 26.13.1，独立 HOME、遥测关闭。命令为原版 node test/run-all-tests.js --no-build 后附上述 12 个 test-*.js。
- [Windows 真机日志摘录](windows-move-regression.log)：Go 1.27.5，模块验证、vet、go test -count=1 -v ./internal/localfs/... ./internal/localprovider ./internal/dc 全部成功；包括三个字节测试、原版 move fixture、跨根成功和文件身份保持、SDK move 与并发目标竞争。不是 Windows 全仓 Server/MID 验收。完整原始日志留工作机 E:\tomz\cloudpiercer-rel015-beta\rel016-move-windows.log。
- [Mac 回归日志](macos-move-regression.log)：远端候选，模块验证、vet、全仓 race、CGO_ENABLED=0 build、REL-031 实时差分，命令链退出 0。Mac 与 Windows 原版底层试验均使用合成文件；日志置换宿主 HOME 前缀。
- [CI 49449779004](https://github.com/uichat-mira/cloudpiercer/actions/runs/49449779004)：Go verification、Beta Windows native filesystem、Mira Gate 均 success，发布跳过。

## 仍不等价的范围

1. 原版 test-move-file.js 通过移动目录、移动链接 entry（而非目标）、跨卷文件和目录迁移及失败清理。Go MoveRegular 明确只接受普通文件且无跨卷 fallback。在 Mac 临时 Go overlay 以真实文件夹与符号链接调用 Grant.MoveFile，两个应成功的原版行为均失败，unsupported operation，退出 1：[实测日志](macos-move-gaps.log)。跨卷差异来自实际原版测试及 Go 源码，未另执行 Go 跨卷实验；不能冒称已实现或作为 DC 未解决缺陷豁免。
2. 同一 grant 的跨目录移动底层已通过，现有隔离 localprovider 仍限制首根相对路径及 no-replace；按 REL-021 接入合同审视，不能把底层测试当成 MCP 跨根能力。显式 Base64 的 Grant API 真机通过，公开 MCP schema/广告与真实 Device 接入未完成。REL-016 原合同含字节 API 及广告；此项不能仅因底层绿灯视为已验收。
3. 原版 12 模块通过不等于所有对应 Go 断言都已迁移；现有文件/目录/read/write/move oracle 与 REL-031 公共差分证明已有子集。Termux 离线，未实测。

本轮测试执行及同卷 Windows 普通文件 move 修复已完成，REL-016 全部上游行为尚未等价，保留任务，不关闭或发布。
