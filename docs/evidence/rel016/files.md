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
