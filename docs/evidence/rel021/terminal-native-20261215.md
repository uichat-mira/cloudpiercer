# REL-021 · 原生终端六项接线与 junction 回归

## 变更与边界

以 d4afc64 的首条 Device 纵切为基线。上一轮同步 dev 后，CI 49533559439 的 Windows junction 默认 cwd 用例失败；53c2949 修复默认路径映射，但 CI 49534948356 新增的 junction 子目录 cwd 回归仍失败。Windows 10 真机独立探针确认 os.Stat(alias/notes) 成功而 filepath.EvalSymlinks(alias/notes) 返回找不到路径。将 cwd 校验置于授权根固定及目标排除之后，先映射已固定的根名称，再调用原有 cwd 校验；普通 Load 保留原路径检查。未降低文件授权、受保护路径或 cwd 限制。

候选 Device 按实际显式 host grant 复用 REL-019/020 的 Sessions，注册固定 DC v0.3.5 的 start_process、read_process_output、interact_with_process、force_terminate、list_sessions、list_processes。上游 catalog 原件不改；18 项候选目录，使用冻结 schema 与公开文本头，不发内部结构化状态。Node 虚拟会话 node:local 不支持，普通 stdio 默认不变，无新增 PTY schema。复用 1.5 配置的 cwd/子进程环境，未引入命令内容审查、另一套会话管理或独立网关。SDK/Device 停止后关闭 Sessions、释放 grant；进程创建结果未知走现有 Gateway 不确定句柄处理。保留 read 游标、等待上限、输出截断及真实退出状态。详细 verbose_timing 当前仅给真实总耗时，未复刻上游事件级诊断。仍使用原有 grant 安装元数据，未切换生产。回退为停止隔离候选并沿用现有 DC 默认入口。

## 实际验证

- Windows 10 amd64、Go 1.27.5，管理员 token，隔离工作树 E:\tomz\cloudpiercer-rel021-junction，从 74a0423 应用当前 dc/localfs/go.mod/go.sum 精确差异（其余不是完整候选树）。TestAuthorizedJunction 通过（默认 cwd、显式 alias 子目录及两种绝对路径）；go test -count=1 -v -timeout=90s ./internal/localfs/... 全部通过，dcgrant 6.854s，日志 E:\tomz\rel021-junction-full.log。未把此结果冒充 Windows 全链路验证。
- Mac darwin/arm64 Go 1.27.5：真实 loopback mTLS Gateway/Device + 两独立 SDK consumer，go test -race -count=2 -v -timeout=90s ./internal/transport -run '^TestNative(Device|Terminal)Registry$' 全部通过，5.202s。两轮 7 项文件授权与两轮 18 项主机授权：实际目录逐项与冻结 25 项快照比对 schema/annotation，仅去掉描述、SDK 默认 hint 与已批准 base64 扩展；六个终端工具实际调用，两次连续交互、exit 7、退出后回读、主机进程列表、停止及跨消费者/缺失世代/旧世代拒绝；验证 cwd 中的真实已编辑文件与服务环境 canary 不继承；文件、搜索及缓存清理回归。默认文件 grant 不授终端，退役 get_config 不授。不是完整 DC 原版工具结果差分。
- go vet ./...、go mod verify、go test -race -count=1 ./... 全部通过，完整检查进程46.29s；CGO_ENABLED=0 macOS 原生、Windows amd64 和 Linux arm64 CLI 构建成功。beta ARM64/Windows CI 增加真实 native Device/terminal 测试入口，不删已有必需检查。

## 未验收

Windows/Linux 的完整候选纵切需实际 CI 运行证据；远程进度、取消/断流和所有 18 项工具逐行为对照仍待补齐，系统信息按现有授权发现字段核验；独立 CLI/公网多设备、单 Go 无 Node 安装由后续验证与分发承接。020 普通用户 Windows 与完整原版脚本差分缺口仍在。未关闭任务，未切换 dev/prod。
