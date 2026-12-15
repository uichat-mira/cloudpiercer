# REL-018 · 实时搜索会话与分页存储（2026-12-15）

任务 #12，固定 DC v0.3.5 d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b。基线 2642c16，候选 [54ce948](https://github.com/uichat-mira/cloudpiercer/commit/54ce9481069e1211664ac4f7a9e096780caf919d)，tree 55414d457a13c8f5e4bee061913f4df7a809da30；Mac 本地 c3ce659 同一树，Windows 精确远端候选。继承 [扫描规模](scale-20261215.md)。

## 实现

- 复用现有 Grant worker 和 MCP SDK；start 等首条结果、结束或 40ms 窗口，发布后脱离初始请求取消（Grant.Close 仍取消并 join）；运行中可读页、尾读和列表；停止保留结果，重复 stop 不改变既有终态；支持 timeout_ms 0/正数，精确文件名默认 1500ms，默认 earlyTermination 100ms 后结束，后两项的专用实测尚缺。区分 completed/stopped/timed_out/max_results/partial/failed；初始返回和分页不泄漏绝对根。
- 结果行存储用已排除在授权目录外的 cfg.StateDir、独占临时目录、追加 JSON 行和固定宽度磁盘索引；无 1024 行/256 KiB 总结果上限。完成后关闭两个文件句柄，读页重新打开；单页 512 KiB 内部序列化预算为 4 MiB MCP 帧留空间，超限明确要求缩短页长，不截断整套结果。保留八个并发扫描槽；完成会话不占扫描槽。读页续期，五分钟闲置回收，Grant.Close 清除保留数据；异常进程退出后的磁盘残留及磁盘满场景仍需验收。
- 前置上下文使用第二独立读取游标回放，删除 1024 行上下文环形缓冲限制。保持原版 100 UTF-16 单位显示边界、现有普通文件检查。没有新增生产依赖。旧的“停止即删除”“超过固定行数必须拒绝”“读页不续期”断言改成原版保留语义，新增稳定前缀和全量逐页不重不漏检查；保留拒绝越权、未授权句柄、取消、worker join、同 grant 并发限制及清理。直接扫描辅助函数仍有原返回预算，不属于公开会话路径。

## 验证

- [Mac 日志](lifecycle-macos.log)：Go 1.27.5 darwin/arm64，mod verify、vet、全仓 race、CGO_ENABLED=0 build、真实原版 stdio 与 Go MCP 差分通过；既有 45 场景加新增三场景：200000 行工作负载运行中读页/列举/主动停止/前缀和尾页保留，10ms 超时明确终态和再次 stop 不改变结果，1500 行上下文共 3001 行的首、中、尾页；两端均通过。完成后的真实行数取决于各自扫描速度，不强求相同的停止瞬间行数。最终额外测试断言五分钟闲置后私有目录无 search-* 残留，Mac targeted race 实际通过。
- [Windows 日志](lifecycle-windows.log)：GitHub fetch 此次成功，精确候选 54ce948，Go 1.27.5 windows/amd64，mod verify、vet、localfs/dcgrant/localprovider/dc 四包全部成功，含新增生命周期、超旧缓冲全页、续期与回收。Windows 未跑原版 Node oracle。
- [CI 49474808073](https://github.com/uichat-mira/cloudpiercer/actions/runs/49474808073)：Go verification、Beta Windows native filesystem、Mira Gate success，发布跳过。

## 剩余不可豁免差距

[真实 Ignore 差分失败](ignore-gap.log)：临时 overlay 用同一 .git 标记目录、.gitignore/.ignore/.rgignore 和四个含 NEEDLE 的文件，原版只返回 keep.txt，Go 返回四个，退出 1。没有降低断言，也未把失败探针混入绿灯。独立下载/读取 go-git v5.19.1 (Apache-2.0) gitignore 匹配器源码；其 filepath.Match、跨平台转义和规则加载需要实测，未引入产品。还需对照原版 ignore 规则优先级、目录及全局规则、显式 glob 优先级和授权边界；不能单凭库名宣称对齐。

另外，当前 Go 的部分错误在首个不可读文件处停止而未继续扫描后续可访问文件；原版超长行 skippedLines、部分正则/编码差异、精确文件名默认超时与提前停止的完整专用验收仍缺；真实大规模高命中率磁盘占用/峰值内存未完成。未宣布 REL-018 完整交付，未改变 Device 单文件分发合同、dev/prod 或生产。