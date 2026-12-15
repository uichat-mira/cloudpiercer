# REL-018 · CP 真机收尾检查点（未验收）

- 候选：ca29878d1340f9eb0f0d8189e3fd5bd81cc959af，tree 172f845d2c17a8156f2195c39a963123f451ee54，beta；DC v0.3.5 固定提交 d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b。
- 所有本轮远程工作通过穿云 CP（pilot/Windows），非官方 DC 远控；原版 DC 仅作为合成工作目录中的差分 oracle。
- Mac ARM64：go mod verify、go vet ./...、go test -race ./...、CGO_ENABLED=0 go build ./... 全通过。CP_DC_ORACLE=1 CP_REL018_HEAVY=1 go test -v ./internal/localprovider -run 'TestREL018|TestSharedDifferential' 通过（已构建固定原版 checkout，显式设置 CP_DC_CHECKOUT 和 CP_DC_NODE）。[日志摘录](final-macos.log)；以前各批原版 fixture 日志不重复冒充为本轮执行。
- 新覆盖：不可读目录/文件后继续扫描、精确文件名默认期限内完成、超 32 位 timeout、257 MiB 超长行跳过后仍返回后续匹配、300 字符 pattern；BOM UTF-8、UTF-16 LE/BE、非法 UTF-8 中的合法匹配。真实子进程被 kill 后回收已失效缓存、保留其他活跃缓存；索引写失败不发布未完成行。
- 复用成熟依赖：gofrs/flock v0.12.1（BSD-3-Clause，[许可](flock.LICENSE)），golang.org/x/text v0.35.0（BSD，[许可](x-text.LICENSE)），前者只承担跨平台缓存租约，后者承担 UTF-16 解码，无新增治理服务或外部运行时。
- 实测（独立 Go 测试进程，包含测试框架，不是生产 Device 全链路 RSS）：200,000 命中，约 718ms，峰值 RSS 23,019,520 B（21.95 MiB），索引与结果文件 19,088,895 B（18.20 MiB），95.44 B/命中；独立 257 MiB ASCII 单行测试约 0.20s，峰值 RSS 20,430,848 B（19.48 MiB）。完整结果和末页均核对。重跑：go test -c -o /tmp/cp-rel018-final-provider.test ./internal/localprovider；CP_REL018_HEAVY=1 /usr/bin/time -l /tmp/cp-rel018-final-provider.test -test.v -test.run '^TestREL018HighHitResources$/native$'；超长行用 '^TestREL018ExtremesDifferential$/native/huge-line$'。不以原版子进程 RSS 代替 Go RSS。
- 已删搜索词 255/256 字节及过滤/路径 4096 字节人为上限，保留授权和实际 transport frame 边界。未改 dev/prod 或发布契约。

## 尚未满足整卡验收
- [真实 MCP 差分失败](unicode-regex-gap.log)：给 scope/unicode-digit.txt 写入 U+0662（٢）及换行，pattern 为 \d+，contextLines=0。原版命中 1，Go 命中 0。该临时探针在候选上执行，执行后恢复源码；不把它计入上面绿灯，也不通过限制用户输入解决。Rust regex 与 Go regexp 的 Unicode 字符类/边界等仍存在差异，需要成熟引擎并保持单 Go Device 分发合同；未擅自引入 rg 外部二进制或 CGO。
- 嵌套 Git 根、全局 ignore 边界尚未逐项穷举；超长 UTF-16 解码流的 RSS 未测；写失败注入为关闭 index 文件，并非真实磁盘耗尽测试。Termux 本轮离线。CI 和 Windows 最终结果另附。
- REL-018 保持 open；不把本检查点当作整卡验收或生产交付。

## 同一代码候选的 Windows 和 CI
- CP Windows AMD64，Go 1.27.5，实际 checkout ca29878d1340f9eb0f0d8189e3fd5bd81cc959af。go mod verify、go vet ./...、CP_REL018_HEAVY=1 go test ./internal/localfs ./internal/localfs/dcgrant ./internal/localprovider、CGO_ENABLED=0 go build ./... 串行退出 0；原生三包分别 0.110s、4.370s、5.825s。未运行 Windows 原版 oracle。首次 PowerShell 将正常依赖下载 stderr 误作异常，改为 cmd 原生命令退出码后复验通过。
- [候选 CI](https://github.com/uichat-mira/cloudpiercer/actions/runs/49482014895) success。
