# REL-016 普通本地文件验证

从 [目录切片](README.md) 的 `6f6cc32fae67da509350d2efe2d2243078c7156d` 继续。上游仍为 Desktop Commander 0.3.5，`d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b`，[MIT](LICENSE)。复用同一构建、隔离配置及仅含合成文件的临时根。只调用 handler，未启动服务。下列每批在 Debian 13.7 linux/amd64、Go 1.27.5 实测，Node 24.22.3 只用于采样。

```bash
# 上游构建见 README.md，例为读取样本
bash docs/evidence/rel016/oracle.sh "$run/dc" read > "$run/read.jsonl"
tests='Test(CreateDirectory|ListDirectory|GetFileInfo|Directory|Read|Write|Move|Bytes|Atomic)'
go test -count=1 -run "$tests" ./internal/localfs/...
go test -race -count=1 -run "$tests" ./internal/localfs/...
go vet ./...
# 对 darwin/arm64、windows/amd64、android/arm64 分别交叉编译
CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build ./internal/localfs/...
```

## read_file 和 read_multiple_files

源为 `src/utils/files/text.ts`、`src/tools/filesystem.ts` 和 `src/handlers/filesystem-handlers.ts`，参考 test-read-file-line-breaks、test-read-file-large-offsets、test-read-multiple-files 的普通文本断言。[原版 14 条](read.jsonl) 在 TestReadOracle 全部通过。单读 11 条覆盖混合换行、空文件、UTF-16LE BOM、负偏移、显式零与负长度、超过 10 MiB 的深偏移与尾部。批读 3 条覆盖空数组、重复、有序成功块与缺失项。只从上游缺失项移除含工作区的 stat 路径。授权拒绝按项号报告，未授权路径不回显。定向测试、race、vet 及三项交叉构建通过。

仅普通文件，整数分页，默认 1000 行。单文件最多 16 MiB，单页含状态行最多 1 MiB。每批最多 64 项，单路径 4096 字节，成功取得的输入累计最多 32 MiB，输出最多 2 MiB。按有界完整文件取页，未移植大文件随机定位优化。不返回目录回退列表，不为元数据授权附加正文访问。无效编码、NUL、末组件链接及特殊对象拒绝，未移植二进制探测库、图片、Office、PDF、URL 或 UI。未测实机、协议帧、链接、底层阻塞或外部并发修改。

## write_file

在 4450f95 上继续。采样参数改为 `write`。参考上游 `handleWriteFile`、`TextFileHandler.write/countLines` 和 `test/test-write-file-line-count.js`。[10 条原版响应及落盘状态](write.jsonl) 在 TestWriteOracle 全部通过。对比新建、空文件、非空文件省略 mode 拒绝、append、rewrite、混合换行、50/51 行提示和缺失父目录。保留成功尾随空格及提示内空白。省略 mode 在上游必须真正省略该属性。缺失父目录按 ENOENT 比较。定向测试、race、vet 及三项交叉构建通过。

本地写入只接受 UTF-8 无 NUL，单次正文最多 1 MiB，已有文本及追加结果最多 16 MiB。已有文件须可读可写。读写均保留原始文件换行，只有显示的分页视图统一换行。单 grant 内串行提交，16 次并发追加无丢失。临时父目录句柄内以 0600 创建随机同级文件，写入、同步、关闭后发布。新建以 Link 防覆盖，替换用 Rename。测试在真实临时文件上写入部分数据后注入短写错误或取消，原文件未变，新目标与暂存文件均未留下。未模拟真实磁盘耗尽、掉电、其他程序同时修改或提交后的清理失败。依赖卷支持硬链接，替换会改变 inode，不保留原权限、ACL、其他硬链接关系或扩展属性。提交后结果不明不得重放。

## move_file

在 e4accf0 上继续。采样参数为 `move`，参考固定上游 `handleMoveFile`、`src/tools/filesystem.ts`、`src/utils/rename.ts` 及 test-move-file 的普通改名断言。[6 条原版记录](move.jsonl) 在 TestMoveOracle 全部通过。比较大小写变更、移入已有目录、父目录缺失、覆盖已有普通文件、源缺失与同名操作的成功文本或错误类别，并逐次核对两端实际内容。定向测试、race、vet 及三项交叉构建通过。

仅普通文件。源与目标均经原授权根检查，两个普通非授权临时路径场景均拒绝。相同根走 Root.Rename。Linux 另验证同卷两个已授权根之间通过各自打开的父目录句柄 renameat 改名。Windows 跨根拒绝。未实现跨卷复制删除、Windows 占用重试、目录或链接移动，未测其他程序同时替换目录项。跨卷改名失败直接上报，不再自动执行其他操作。

## 显式本地 Base64

在 2f08e31 上继续。采样参数为 `bytes`。[固定上游两条基线](bytes.jsonl) 对应 `src/utils/files/factory.ts` 与 `binary.ts`。相同的 00 ff 0d 0a 样本，原版只返回二进制提示并拒绝文本改写，字节未变。Go 文本入口明确拒绝此样本，不提供进程提示。Base64 由二期合同新增，原版没有可以对比成功往返的通用字节接口。

显式调用 [Grant.ReadBase64 或 Grant.ReplaceBase64](../../../internal/localfs/dcgrant/bytes.go) 才启用，分别要求 read_file 或 write_file 授权。仅完整单文件，读取返回一次编码的数据与原始字节数，替换返回原始字节数。文件名和文本内容均不触发切换。未登记为 MCP 工具，未改变原 schema 或授权。未应答的写入不得重放。

TestBytesExplicit、TestBytesLimits、TestBytesRejected 全部通过。覆盖 AP8NCg==、空载荷、1/2/3 字节、非 UTF-8、1048575/1048576/1048577 字节、编码长度超 1398104、非标准字符、空白、缺失或错误填充、非零尾位、取消及授权拒绝。逐次核验原文件与缺失目标，复用同一暂存提交逻辑。定向测试、race、vet 和三项交叉编译通过。未运行全仓 race、真实设备或生产，未测传输帧、发现广告、协议接入和外部设备。交叉编译不能证明实机兼容。
