# REL-014 · 上游测试资产索引与 Mac 复验（2026-12-15）

合同：[二期操作层](../../phase2-provider.md)、[REL-014](https://github.com/uichat-mira/cloudpiercer/issues/8)。后续公共差分入口归 [REL-031](https://github.com/uichat-mira/cloudpiercer/issues/25)。交接代码基线 a20b77f0de0180a2a0e28f98069335dec69d1258；固定上游 [DC 0.3.5 / d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b](https://github.com/wonderwhy-er/DesktopCommanderMCP/tree/d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b)，[MIT 许可](../rel016/LICENSE)。本轮只做测试资产索引和现有编辑基线复验，不修改产品实现。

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

其中 385 个 JS/TS 源文件无 AST parse diagnostics，4,928 个静态断言/检查调用锚点；这不是独立用例数量或通过率。21 个文件（含夹具）关联了已知子集或明确待复验的证据，364 个源码文件是静态初筛，10 个非源码资产仅树清点。不得将初筛直接当成最终纳入/排除决定。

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

原版 Mac 脚本复跑与 Go 重放使用固定源码、同源历史用例，但本轮没有把 Mac 上游响应重新采样成新的逐条差分文件。现有 Linux 原始夹具仍是逐字节 oracle，不替换。没有执行全量上游 suite、真实 Device、其他平台、搜索压力或进程回归。非本轮实际执行的历史证据不得标成此次通过。

## 复现

在独立临时目录准备固定上游源码，不操作已安装生产 DC。以下变量 dc_source 为含固定 Git 对象的 DC 仓库，dc_build 为该提交导出且已 npm ci 与编译的独立目录；先核对 git commit，使用同一固定对象生成索引。

```sh
# 从穿云仓库根执行
node docs/evidence/rel014/inventory.mjs "$dc_source" "$dc_build" > /tmp/rel014-inventory.jsonl
cmp /tmp/rel014-inventory.jsonl docs/evidence/rel014/inventory.jsonl
(cd "$dc_build" && env DESKTOP_COMMANDER_DISABLE_TELEMETRY=1 DC_FLAG_URL=http://127.0.0.1:9/ node test/run-all-tests.js --no-build --out /tmp/rel014-edit-results test-edit-block-line-endings.js test-edit-block-occurrences.js test-edit-block-overlapping-matches.js)
go test -count=1 -v -run '^TestEditExactOracle$' ./internal/localfs/dcgrant
```

保留原版/Go 实跑、静态初筛、环境缺口、实际失败和不适用的不同证据状态。待按原卡逐断言明确剩余适用范围；本记录不是整卡验收，不以 395 或 4928 为测试通过数。
