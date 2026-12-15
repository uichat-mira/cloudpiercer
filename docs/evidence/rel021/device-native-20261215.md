# REL-021 · 首条原生 Device 纵切

## 基线与范围

beta 以 808916a 为前置，最新 dev 71115b50933e1c99955cfbd3ff2be8ab514deb29 合入 beta ece6ff3c5f25620049a3f349ab702299a793f74f。同步保留现行 1.5 Device 锁、错误归属、所有权、长等待、安装及协议协商；go.mod 保留二期版本，CI 同时保留两边必需测试及 dev-only 发布条件。未反向合并或发布。

候选入口：cloudpiercer device -native-provider -dc-config <absolute managed grant> 加原有 Device 连接与证书参数。默认不启用；不替换一期服务。仍复用现有 dc.LoadWithRoots 的配置/安装元数据校验（当前需存在 Node/DC 安装路径），但不启动 Node/DC 进程。配置须明确仅授予当前已实现的工具；含未实现工具的配置启动时明确失败，不静默删减或回退。完整单 Go 安装前置留待后续拆除。回滚为停止隔离候选，使用原默认入口与原配置；本轮没有切换生产实例。

通过 SDK in-memory session 连接现有 Gateway.Provider 与 Device.Run，复用 TLS、显式授权、generation、消费者绑定、进度转发入口。持有一个私有根句柄集合与搜索世代；关闭时先排空 Device work 再关闭 SDK 与 grant。原生搜索 ID 使用已有 Go rand.Text 格式，网关同时识别固定上游数字格式及该格式，首行绑定与原归属检查保持不变。相对文件路径采用现行配置 working_directory，仍通过 pinned roots 访问。无新的授权协议、Server 或 MID 服务。

## 实测

Mac darwin/arm64，Go 1.27.5；使用真实 loopback mTLS Device reverse streams、真实 Gateway MCP HTTP 与两独立认证 SDK consumer、临时文件、原生文件/编辑/rg 搜索，不 mock 本地能力；Node/DC 路径仅为不可执行的测试安装元数据。

- go test -race -count=5 -v -timeout=90s ./internal/transport -run '^TestNativeDeviceRegistry$'：五轮通过，3.357s。7 个显式授予工具目录，真实写/精确编辑/读、独立配置 cwd、文件搜索及分页、停止、同/异消费者列表与异消费者/无世代句柄拒绝、受保护文件与未授工具拒绝、新 generation 拒绝旧句柄。停止后只留下既有 search-cache/.lock 容器锁，临时 home、generation lease/rows/executable 全部释放。
- go mod verify、go vet ./...、go test -race -count=1 ./... 全部成功（完整检查进程47.20s）；CGO_ENABLED=0 macOS CLI build、Windows amd64 CLI/test cross-build、Linux arm64 CLI cross-build 成功。
- 原隔离 SDK、文件/编辑、搜索、取消与 gateway 进度转发既有测试保留。此次未执行原生长搜索的远程进度/断流取消专门实验；没有声称实际公网、生产、MID 或真实独立客户端进程联调已验收。

## 剩余

接入六项终端/进程、明确系统信息范围、完整18项实际 schema/行为差分、原生取消/进度及失联、Windows/Linux 真机候选与独立 CLI 启动验证，021 尚未完成。020 普通用户与完整上游 Windows 脚本差分仍须补证。无生产变更。
