# REL-014 · 上游测试资产索引与 Mac 复验（2026-12-15）

合同：[二期操作层](../../phase2-provider.md)、[REL-014](https://github.com/uichat-mira/cloudpiercer/issues/8)。后续公共差分入口归 [REL-031](https://github.com/uichat-mira/cloudpiercer/issues/25)。交接代码基线 a20b77f0de0180a2a0e28f98069335dec69d1258；固定上游 [DC 0.3.5 / d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b](https://github.com/wonderwhy-er/DesktopCommanderMCP/tree/d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b)，[MIT 许可](../rel016/LICENSE)。本轮只做测试资产索引、适用范围审阅与原版/Go 基线复验，不修改产品实现。

## 全树清点

[inventory.jsonl](inventory.jsonl) 逐条记录固定 Git 树的路径、blob、源码 SHA-256、测试类型、候选工作项与复用路线、已知证据；使用 DC 自己的 TypeScript 开发依赖提取 import、调用名、测试名和断言源码行号。不是复制测试框架，不引入生产依赖。源码锚点须结合实际断言阅读，特别是条件、循环、辅助函数和自定义断言。

| 类别 | 文件数 |
| --- | ---: |
| 主测试文件 | 272 |
| 辅助模块 | 44 |
| 夹具源码 | 26 |
| 历史问题复现目录 | 21 |
| runner / 支持源码 | 13 |
| 集成目录 | 6 |
| Docker 目录 | 3 |
| 非源码资产 | 10 |
| 总计 | 395 |

其中 385 个 JS/TS 源文件无 AST parse diagnostics，4,928 个静态断言/检查调用锚点；这不是独立用例数量或通过率。65 个源码文件已结合上游源码片段明确适用范围及迁移方式（含 repro 目录全部 21 个文件，含 runner）；16 个文件关联已有行为映射或夹具，304 个源码文件仍为按文件与断言锚点的候选分流，10 个非源码资产仅树清点。全部资产有归属及下一步处理方式，零未分流条目。不得把范围审阅或初筛当成全量断言逐条审阅、迁移完成或通过。

- adapt-behavior / go-native / mixed：已审阅源码范围，分别按公开行为适配、原生断言移植、混合子场景拆分处理；不把源码审阅记作 Go 测试通过。
- not-applicable / runner：明确不适用的原版专有行为或独立测试基础设施；通用回归意图仍按条目所列工作项承接。
- mapped-subset / fixture：已有部分行为映射，按 evidence 及具体断言核查，不能把关联文件全量记为通过。
- migration-review / regression-review：候选保留测试，按原能力卡补全语义审阅、适配及实际运行。优先真实历史缺陷、长行/并发/取消/子进程树等。
- boundary-review：命令语法与治理边界按 REL-028/029/030 判断，不把上游误拒绝合法命令当作兼容目标。
- exclude-candidate / non-equivalent-review：上游运营、文档专用、官方远程或分发实现候选退出；混合脚本仍须辨别其中保留的通用行为。
- upstream-runner-review / support-review / review：测试设施、夹具或尚未决定的混合场景；不计为能力覆盖。

REL-015～020 按各自原卡复核相应条目并承接测试迁移，REL-031 建立共享执行入口，REL-021/022/023 分别处理 Device 接入、综合真实环境及分发。现有 Linux 文件、编辑、搜索和终端证据见各原卡，不重新生成无变化夹具。

## 本轮实测

Mac Darwin arm64，Node v26.13.1，npm 11.20.0，固定提交导出的独立源码目录，npm ci --ignore-scripts --no-audit --no-fund 与 npm run build 实际退出 0；原版 runner 的每个测试使用其隔离 HOME，遥测关闭，flag 指向本机无服务端口。

| 实际命令 | 结果 | 证据 |
| --- | --- | --- |
| 原版 line-endings / occurrences / overlapping-matches | 3 个测试模块通过，0 失败、0 跳过检查 | [runner 日志](macos-edit.log)、[JSON](macos-edit-results.json) |
| Go TestEditExactOracle，交接代码 a20b77f | 21 个固定 Linux 原始字节对照子例通过；Mac 原生运行 | [Go 日志](macos-go-edit.log) |

原版 Mac 脚本复跑与 Go 重放使用固定源码、同源历史用例，但本轮没有把 Mac 上游响应重新采样成新的逐条差分文件。现有 Linux 原始夹具仍是逐字节 oracle，不替换。没有执行全量上游 suite、真实 Device 或其他平台。第二批原版复跑如下。非本轮实际执行的历史证据不得标成此次通过。

## 第二批 Mac 复验与范围决策

同一隔离源码目录、同一上游提交，沿用原版 runner 的临时 HOME、关闭遥测、局部无服务 flag 地址。第二批原版文件、搜索和进程相关 14 个模块实际退出 0，runner 报告 14 passed、0 failed、0 skipped checks；耗时约 77 秒。与第一批合计 **17 个原版测试模块通过**。本次包括长行、停止与失败区分、进程退出后读取、分页、交互状态检测；未运行全部上游脚本，也未重采样 Go 差分夹具。

- [原版第二批日志](macos-core.log)、[runner JSON](macos-core-results.json)。
- [Go 原生五包日志](macos-go-core.log)：localfs、localfs/dcgrant、localprovider、localsession、outputlog，实际命令 go test -count=1 ./internal/localfs/... ./internal/localprovider ./internal/localsession ./internal/outputlog/...，五包均退出成功。不是全部仓库测试，不含真实 Device 接入、带标签终端夹具或 Windows/Termux 验收。
- Go 文件、编辑、搜索既有夹具与原版单独复跑的共同语义应继续核验；不将两边各自绿灯冒充新采样的逐条差分。REL-031 接入同一输入的公共差分入口。

范围决定已进入唯一清单 inventory.jsonl（生成源 inventory.mjs）。优先处理的具体测试、行为与责任卡：

| 范围 | 复用要求及责任 |
| --- | --- |
| 路径、文件、目录 | REL-015/016/020：原版真实临时目录、行数、分页、字节、部分失败、symlink/junction 及竞态测试。链接指向外部不得泄露；不把 DC 对链接的允许自动等同穿云授权。普通 SVG 文本保留，UI/URL 特殊模式不移植；错误追加不得破坏二进制。 |
| 编辑 | REL-017：原版 21 条字节对照、模糊提示、重叠次数、拒绝时原件不变、实际原子提交。DOCX range 专用场景不迁移。 |
| 搜索 | REL-018：命中、过滤、隐藏项、长行、分页、限额、状态、取消、并发，尤其 test-search-memory.js 的资源边界。内部结构化状态与客户端公开响应分开验证。 |
| 进程与终端 | REL-019/020：真实 shell、prompt 到达顺序、续读、退出后读取、终止子树、缓冲 eviction、交互负载。独立任意 PID kill_process 和 node:local 不移植；保留自己会话的实际终止和回收。 |
| 配置、授权、协议与独立性 | REL-021/022：坏配置、并发写、异常锁等通用风险按穿云现有配置/身份契约验收，不恢复旧 DC 配置格式、命令审查、遥测或 libuv 线程池；阻塞调用不应拖住独立消费者。 |
| 测试设施与分发 | REL-031 复用现有 runner、fixture、临时 HOME；REL-023 按原生发行方式验收，不照搬 DC npm/MCPB 安装或商业远程服务。 |

21 个 repro 目录文件均已有具体路径、行为、平台提示和处理方式。特别注意 test-threadpool-starvation.js、test-withtimeout-leak.js 是 hazard demonstration：原版返回 0 可能表示**缺陷被复现**，绝不能直接作为 Go 应通过的同名断言。保留其故障机制与可观察结果，原生回归应验证修正后的行为。高负载与可能长时间占用资源的场景不进入普通快速检查。

304 个候选源码仍须由所属模块在实际移植前逐断言确认；它们包括测试设施、退役功能候选及通用行为候选，不意味着 304 个独立缺陷或全都要迁移。REL-014 交付冻结的全量清单和可复验基准；全量断言迁移、真实差分和各平台验收分别归 REL-015～023、REL-031，不能将本轮基准交付视作二期验收。

## 复现

在独立临时目录准备固定上游源码，不操作已安装生产 DC。以下变量 dc_source 为含固定 Git 对象的 DC 仓库，dc_build 为该提交导出且已 npm ci 与编译的独立目录；先核对 git commit，使用同一固定对象生成索引。

```sh
# 从穿云仓库根执行
node docs/evidence/rel014/inventory.mjs "$dc_source" "$dc_build" > /tmp/rel014-inventory.jsonl
cmp /tmp/rel014-inventory.jsonl docs/evidence/rel014/inventory.jsonl
(cd "$dc_build" && env DESKTOP_COMMANDER_DISABLE_TELEMETRY=1 DC_FLAG_URL=http://127.0.0.1:9/ node test/run-all-tests.js --no-build --out /tmp/rel014-edit-results test-edit-block-line-endings.js test-edit-block-occurrences.js test-edit-block-overlapping-matches.js)
go test -count=1 -v -run '^TestEditExactOracle$' ./internal/localfs/dcgrant
```

保留原版/Go 实跑、静态初筛、环境缺口、实际失败和不适用的不同证据状态。基准与责任分流已形成可执行、可追溯交付，后续按原卡核对候选断言；本记录不是二期整体验收，不以 395 或 4928 为测试通过数。
