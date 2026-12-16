# REL-022 · Mac 配对采样和双实例回归 · 2026-12-16

在 Apple M2、8 GiB、macOS 26.6 (25G72)、Go 1.27.5、Node 22.23.2 上采集。仅本机回环网络。以下数据覆盖 29 字节文件的完整 MCP 读取，不能外推到公网、搜索或终端。

- Native 为 ccdb0797c81c5538a8f3160bef48977cdb53e869，darwin arm64 ZIP SHA-256 为 494131f7c48f4688fd8fd38d19a9374e99a2ca706bfba8ede9ee7672a290d43c，解包后可执行文件为 eafac95951b506cdbd9122cd97f34abef3148259a1516a14773ae9cb4a31c40a。
- 1.5 为 76a491a9825ae37e4a15858de6415cf517a8903b，程序为 c1129f28ce890484702e0beea29c0f93ccfea7e852815a6048729ac3b22417c1，DC 0.3.5 为 d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b。沿用[第一轮控制组](../mac-paired-20261216.md)。同一控制程序提供两侧的 Server 与 smoke。
- Native 解包逻辑大小 22,369,643 字节。对照程序 19,046,610 字节，复用此前固定版本实装记录的 provider 195,717,492 字节，Node 另计。没有把共享依赖重复计入。

## 三轮交替测试

| 各轮中位数 | 1.5 | Native |
| --- | ---: | ---: |
| 启动至首次 smoke 成功（ms） | 1199.83 | 57.69 |
| 首次成功后设备进程树 RSS（MiB） | 167.66 | 21.52 |
| 串行 p50 / p95（ms） | 3.68 / 4.94 | 3.21 / 3.54 |
| 四路并发每秒成功读取 | 614.40 | 825.73 |
| 并发 p50 / p95（ms） | 6.00 / 9.31 | 4.67 / 6.83 |

首轮 Native 启动实测 1949.74 ms，慢于同轮对照 1263.01 ms，原因未确定。后两轮分别为 56.87、57.69 ms。各轮重启进程，复用各自目录，未清操作系统缓存。计时包含轮询和 smoke 启动。RSS 取样使用 ps 递归累加设备及子进程，不是物理独占内存或运行峰值。

每轮预热后串行 60 次，再用两份独立测试凭据建立的四个 HTTP 会话持续并发 30 秒，每次均断言返回标记。计入串行及并发共 1.5 侧 54,880 次、Native 侧 73,863 次；不含预热和启动探测。原始记录 [paired.jsonl.gz](paired.jsonl.gz) 解压后 SHA-256 为 50f08e8b2d7b60c47315c20cc2f8329c278018965f794b73a3e88004a57dba5b。[paired.csv](paired.csv) 按轮汇总；p50 取中位数，p95 按升序取第 ceil(0.95N) 项。并发延迟按会话拼接，没有跨会话时间排序。

## 复测

1. 按[私有试验](../../../private-trial.md)和[多设备注册表](../../../multi-device-registry.md)创建隔离目录。使用 ca.pem、server.pem、server.key（127.0.0.1 IP SAN）、device.pem、device.key 和 registry.json。设备名 fixture，token-a、token-b 为两份新的独立授权。仅对 work 目录开放 read_file，work/fixture.txt 内容为 REL022 synthetic read marker 加换行。禁止使用线上凭据。
2. 同目录准备 control.json 和 native.json，分别指向不同的私有 state_dir 和相同的工作目录，使用绝对路径。control 指定准备好的 DC entry 和 node，native 留空。另备二进制目录，含 control 和 native/cloudpiercer。
3. 在隔离目录用 python3 /绝对路径/paired.py /二进制目录 运行，结果写入 persistent-samples.jsonl。每轮顺序见脚本。本机原始文件仅归档数值与组名。

## 并发、故障与身份

[mixed.log](mixed.log) 记录另一次同机混合实验。A 为 1.5，B 为 Native。两份凭据、两台逻辑设备，记号第一位为消费者，第二位为设备。线程在屏障处同时出发，读取各自不同的 fixture.txt。四种组合都有客户端计时交集，不表示底层实际执行时间完全重合。每台设备分别创建搜索、由所有者分页、验证另一消费者不能读取，重启后拒绝旧句柄，再创建和停止新搜索。此处不计为跨物理设备验收。

[tests.log](tests.log) 为本候选的回归结果。设置 CLOUDPIERCER_DC_ENTRY 为已准备的 DC 入口，执行以下命令。

```sh
cases=$(awk '/^--- PASS: / {print $3}' docs/evidence/rel022/ccdb079/tests.log | paste -sd '|' -)
go test -v -race -count=1 -timeout=180s ./internal/transport ./internal/localprovider ./internal/gateway ./internal/mid -run "^($cases)$"
```

独立长稳探针首轮在复用闲置 60 秒的 Python HTTP 连接时出现 BrokenPipeError。对照 Server 的 IdleTimeout 为 45 秒。保留该失败。第二轮令设备先空闲 60 秒，再建立客户端连接开始负载，没有对失败请求加自动重放。长稳数据另计。
