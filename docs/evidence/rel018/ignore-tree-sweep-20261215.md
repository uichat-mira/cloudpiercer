# REL-018 · Git ignore 与真实进程树资源扫尾

基线 dc98f4a，原版 DC v0.3.5 d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b、内置原版 rg 15.0.0、Go 1.27.5、Node 26.13.1、Mac Darwin arm64。

## 实际差分与修复

用固定上游实际 rg 探针和相同 SDK 原件确认：嵌套 Git 仓库截断外层 gitignore/exclude，不截断独立 .ignore/.rgignore；标准绝对 gitdir 指针与 commondir 使用共同仓库 info/exclude。相同三个新增用例在基线 native 全失败、upstream 全通过（/tmp/rel018-ignore-before.log，exit 1）。修正既有遍历规则和授权根内工作树元数据读取，不更换引擎；保留真实原版断言。原版 rg 探针未在相对 gitdir 或无 commondir 的指针上读取 exclude，不为原版已知行为再造支持。外部未获授权根的 Git 配置不读取；新增两个外部指针负例实际 race PASS，不扩展路径授权。

Mac CP_DC_ORACLE=1 CP_REL018_HEAVY=1（显式 CP_DC_CHECKOUT、CP_DC_NODE）go test -count=1 -v -timeout=180s ./internal/localprovider -run 'TestREL018|TestSharedDifferential' 全部 PASS，17.574s（/tmp/rel018-sweep-after.log），含三个新用例在两端实际通过；vet ./...、Windows amd64 localprovider 测试交叉编译通过，后者不是 Windows 实跑。

## 200000 命中：同工况三轮进程树 RSS

基线 dc98f4a（本次 ignore 修复前；高命中单文件路径未改），使用现有 TestREL018HighHitResources 两端独立实际 MCP SDK 测试，每次检查完整计数、末页、终态，三轮均成功。ps 每轮递归统计测试进程及当时存在的子孙进程 RSS，采样后睡眠20ms（实际间隔含 ps 耗时）。同时刻各进程 RSS 相加的观测峰值，非 PSS，可能重复计入共享页或遗漏短命子进程；包括测试框架、原生 Go/rg 或 Node/DC/rg，非完整生产 Device E2E。

| backend | 峰值 KiB（三轮） | 测试内耗时 s（三轮） |
|---|---|---|
| native | 29872 / 29168 / 29392 | 1.852 / 1.531 / 1.534 |
| upstream | 272608 / 283648 / 288880 | 0.794 / 0.510 / 0.623 |

Go 候选明显降低该场景观察内存，但该场景搜索完成更慢；不能推断所有操作均更快。保留原始 [逐点 CSV 和复现脚本](tree-rss-20261215/)。复现：go test -c -o /tmp/rel018-sweep-provider.test ./internal/localprovider；设置 CP_PROVIDER_TEST_BIN 为该绝对路径、CP_DC_CHECKOUT 与 CP_DC_NODE 指向已构建的固定原版；python3 docs/evidence/rel018/tree-rss-20261215/sample.py。原始完整工具日志保留于 Mac /tmp/rel018-tree-*.log。

## 剩余

宿主全局 Git ignore（含用户自定义 core.excludesFile）、跨授权根 worktree 元数据的合同与边界仍需明确对照；不擅自读取未授权配置。跨平台进程树资源采样、真实 Device 长稳与全面性能判定归 REL-022，平台完整原版脚本对照保留 REL-020 记录。Android Termux 专项暂缓。本提交不切换默认 Provider，不发布生产。
