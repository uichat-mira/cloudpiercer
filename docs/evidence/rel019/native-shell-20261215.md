# REL-019 · Unix shell 启动首个切片

任务 #13，二期 beta；组织规则 revision 2026-09-16.2。施工基线 9d417eaa78493c9b198087a1b872a40d4413d3ad，受测代码 791345f8ccc9aa1bd5903bad3700668ed4d2b6f6。使用穿云 pilot，macOS 26.6 (25G72), arm64, Go 1.27.5。上游固定 Desktop Commander v0.3.5 d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b，Node 26.13.1。许可和上游基准见本目录既有记录及 rel016/LICENSE。

## 复用与实现

原有 localsession.Owner / outputlog.Collection 和游标保持不变；不新增输出记录引擎。localprocess.Start 使用标准 os/exec 启动真实 shell，遵循原版 shell.ts 的默认 shell 及 login flag 选择；命令直接交给 shell，不引入命令词法解析。原版 terminal-manager.ts executeCommand 实际使用独立 stdio pipes，不默认分配 PTY。因此本切片保留此行为；原有真实 PTY 夹具另行实测，不把普通管道说成 PTY。通过独立的 x/text UTF-8 decoder 保留两条流的分片状态，io.Pipe 提供背压，已有 Owner 负责输出记录和退出后的读取。输入按原版补 LF，等待/输入超时独立于进程生命周期。仅使用宿主传入的环境，附加原版 TERM；未增加新行为过滤。初始终止只通过所持 os.Process 对象操作自己的直接子进程，不支持按外部 PID 附着或终止。

## 验证

- 基线：go test -race -count=1 -timeout=60s -v ./internal/localsession ./internal/outputlog 通过；go test -race -tags=rel019fixture -count=1 -timeout=90s -v ./internal/outputlog/ptytest 通过。4 组真实 PTY 夹具，包括交互、自然退出、协作取消与截止、并发和回收。此前 macOS 仅交叉编译的缺口已补上。
- 新代码：go test -race -count=10 -timeout=90s -v ./internal/localprocess，7 项 × 10 轮全部通过。真实 shell 交互、等待超时不终止进程、两路 UTF-8 分片、退出码 7、保留游标及尾读、同一 Owner 的两个会话隔离、迟到输出、启动失败及已取消请求释放名额、阻塞输入取消、合法 zsh glob (N)。实测发现 transform.Reader 在半个码点时等待后续数据而延迟有效前缀，改用独立 transform.Writer；写入内核 deadline 可能先于 context timer，修复其返回语义。未放宽断言。
- 原版实跑：在独立 dc-test-home-*、SHELL=/bin/sh、禁遥测、flag 地址为本地无服务端口的环境运行未修改的 test/test-read-completed-process.js 和 test/test-process-exit.js，二者 exit 0。这是上游 oracle 运行证据，不是 Go 已通过其全部工具层断言。
- go mod verify、go vet ./...、go test -race ./...、CGO_ENABLED=0 go build ./cmd/cloudpiercer 全部通过；仅构建一期默认 CLI，不宣称已接入新 Provider。未改 dev/prod 或生产 Device。

## 尚未完成

直接子进程停止不等于完整进程树终止。继续补齐原版 SIGTERM/宽限期/SIGKILL、后代及信号退出语义、进程枚举、双流 prompt 时序和 input echo 清理。现有 outputlog 的控制字符及容量策略、2 秒排空与 5 分钟保留也需与原版对照；原版允许持续运行的会话及迟到输出，不能以本地早期上限冒充原版能力。现有 PTY 测试为真实固定夹具，尚未完成通用 PTY 适配。localprocess 为可信宿主内部组件，未接显式 host grant 或六项工具的完整映射；正式 tool 注册、Device 接线属 REL-021。Windows/Termux 平台适配属 REL-020。Linux 新代码运行需另行取得证据。整卡仍打开。
