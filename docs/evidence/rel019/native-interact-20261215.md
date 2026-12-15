# REL-019 · Unix REPL 交互语义

任务 #13，beta，组织规则 2026-09-16.2。基线 0c3e718f134ca62a979671d04c35b7d1fe6307c1，受测源码 28ffb044ec64fc499d78c8082579dcd3d013b232。环境穿云 pilot/macOS 26.6 arm64/Go 1.27.5；固定 DC v0.3.5 d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b、Node 26.13.1。原版许可见 ../rel016/LICENSE。

- 复用原有 outputlog 和 localsession；Unix poll 同批就绪观察，独立 UTF-8 decoder 和 4096 UTF-16 单元的双流尾部，交互使用绝对输出位置和各流快照，不消耗 read cursor。清理仅作用于交互回复；原始输出保留。终端 ESC/NUL/退格等合法 UTF-8 控制字符不再导致会话中止，原非法 UTF-8 拒绝断言保留。
- 38 项原版 test-interact-output-cleaning.js CASES（包括原始 Windows 和 Node 捕获）逐项保持原期望。真实 Go shell 与原版 stderr-prompt-repl.js 验证 Python/Shell/Node 的 prompt-first、output-first、later-output、无新提示符超时、取消及 raw cursor。没有改上游脚本。
- 实测首轮发现相邻两路写入可能被不同 poll 接收；5ms 合并在整仓回归仍有一次失败，最终使用最多25ms 的仅提示符相邻就绪合并，并对 EINTR 重试。此窗口是 Go 平台上的调度取舍，不是原版 libuv event-loop 的严格等价；300ms 后续普通输出仍清除旧提示符。失败日志保留，不以缩短用例或放宽断言解决。
- CP_DC_ORACLE=1 CP_DC_CHECKOUT=<pinned-checkout> CP_DC_NODE=<node> go test -race -count=5 -timeout=120s ./internal/localprocess ./internal/localsession ./internal/outputlog：全部通过（包括原版进程树及 REPL 夹具）。go mod verify、go vet ./...、go test -race ./...、真实 PTY opt-in、CGO_ENABLED=0 go build ./cmd/cloudpiercer：exit 0。
- 原版 test-interact-output-cleaning.js 和 test-process-state-detection.js 在隔离 test home、禁遥测下运行，均 exit 0；后一项包含 300 万行的 33,000,008 字符输出和 75 万行/10 秒流式输出。这是 oracle 基准，不是 Go 已达到相同输出保留量的证据。
- 前一轮源码及证据 0c3e718 的 Linux CI 49496277603 completed success。本轮源码 Linux CI 待查。未修改 dev/prod、Device 接线或 host grant。

剩余：现有 Go 256KiB/4096 行上限、长行与保留期限与原版 50Mi UTF-16 单元/1Mi 单行/最近100完成会话尚有差异；必须补齐容量与压力回归，通用 PTY、失败路径重试、完整六项工具行为尚未收口。现有 native 交互函数为内部宿主组件，不是 MCP 已注册能力。REL-019 保持打开。
