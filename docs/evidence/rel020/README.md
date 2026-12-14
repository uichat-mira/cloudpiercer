# REL-020 · Windows 与 Android Termux 文件和只读搜索

[任务 #14](https://github.com/uichat-mira/cloudpiercer/issues/14) · [二期合同](../../phase2-provider.md) · [Linux 原始记录](linux.log) · [跨平台编译记录](compile.log)

**本轮只有 Linux 实跑。Windows、Termux 实机与整卡综合验收留给维护者。** 当前机器是隔离 Linux 环境，没有获准使用的 Windows 或 Android 测试机。未连接设备、启动终端、接入工具或修改一期默认运行。

基线 `c9355f49ac3375f108e11878b710062d2e8e5f9e`。本次提交一起保存实现、测试与日志。两份原始记录在提交前取得，首个 SHA 是基线，第二个是受测 `internal` 目录的 Git 树 `a9fe422915cdd4f3030ddb6002bab80bc45f1f4f`。在本提交执行 `git rev-parse HEAD:internal` 可复核所有受测实现和测试文件。模块清单、原始 DC 数据和一期入口均未改动。

## 已做的适配

| 部分 | 处理方式 | 降级与限制 |
|---|---|---|
| [授权与连接点](../../../internal/dc/roots.go) | 只在 REL-015 的 `LoadWithRoots` 上保留已批准的 Windows 连接点名称。另用同一校验器对实际目标逐项复核。构造 [Roots](../../../internal/localfs/roots.go) 时核对对象身份，配置名和目标名绑定到同一根句柄。 | 连接点仅限可信配置中的本地盘符目录。请求不解析新的别名。不同对象、受保护目标和文件系统根均拒绝。普通子连接点不会自动获得授权。配置、保护路径和挂载须在准备期间稳定。 |
| [Windows 路径](../../../internal/localfs/winpath.go) | 支持普通相对路径、本地盘符绝对路径、混合分隔符和 Unicode。先排除歧义拼写，再使用 `filepath.Rel`、`IsLocal` 和 `os.Root`。 | 拒绝盘符相对、当前卷根相对、UNC、设备命名空间、附加流和尾随点或空格。保留原版 `~` 和 `~/` 的私有 home 口径，不使用用户 home。Windows 跨授权根移动仍返回不支持，不做复制再删除。 |
| [Windows 写入和编辑](../../../internal/localfs/editmode_windows.go) | 复用 REL-016 的同目录暂存与 REL-017 的精确编辑、只读模糊建议。通过已开的文件句柄读取原件和临时文件的所有者、组、DACL，在写入负载前要求相同。不更改访问控制表。 | 仅允许可核实的普通单链接、默认数据流、普通或归档属性。拒绝其他属性、额外流、多链接及无法确认的元数据。没有对 SACL、任意扩展属性、外部并发改写或掉电恢复作保证。 |
| [Termux 文件](../../../internal/localfs/metadata_linux.go) | Go 的 Android 目标已经选择 Linux 的目录、文件、移动和搜索实现。Android 从打开句柄的 stat 读访问时间，避免直接依赖 `statx`，创建时间返回 `null`。沿用原子写入与模式限制。 | [替换检查](../../../internal/localfs/editmode_linux.go)要求无扩展属性，或仅有相同的系统分配 `security.selinux` 标签。只读标签，不设置标签。未知属性、权限不足、不支持硬链接或原子操作均返回错误，不改用非原子写入。未引入 root、存储授权申请或外部语言运行时。 |
| [只读搜索](../../../internal/localfs/search.go) | 只从指定授权根扫描。Windows 同时识别点名称和系统隐藏属性，跳过子重解析点。文件名正向匹配及正文显式 `*.txt` 可选隐藏文件，只有正文显式开启隐藏项才遍历隐藏目录。结果路径统一用 `/`。 | 系统隐藏属性是本地策略，尚未和 Windows 版 rg 实跑差分。沿用 REL-018 的匹配子集、文件及输出限额、取消、授权对象隔离和快照分页。失败不交付部分结果。 |

每个公开操作仍通过 [dcgrant](../../../internal/localfs/dcgrant/prepare.go) 检查对应工具。当前适配器复用既有安装元数据校验。测试仅创建临时、无执行内容的元数据文件，未调用 Node、DC 或 rg。未改一期的 `dc.Load`、授权协议及服务入口。根句柄不能隔离所有挂载和硬链接，宿主仍需选择可信的本地目录。

## 实际证据

| 平台与层次 | 命令结果 |
|---|---|
| Debian 13，Linux 6.18.64，amd64，UID 1000，Go 1.27.5 | 模块校验、全仓 vet、格式检查、一期入口无 CGO 编译及依赖检查通过。只运行授权根相关的两个 `internal/dc` 测试和两个本地文件包。race 下分别通过 2、9、54 个顶层测试，共 65 个顶层和 113 个子测试，无跳过或竞态报告。 |
| Windows amd64 与 arm64 | 从 Linux 做目标 vet、包构建和两个测试程序的 PE32+ 编译。已编入 [Windows 路径和属性测试](../../../internal/localfs/dcgrant/files_windows_test.go)及[真实连接点测试](../../../internal/localfs/dcgrant/junction_windows_test.go)。未运行。 |
| Android arm64 | 同上，生成使用 `/system/bin/linker64` 的 AArch64 ELF 测试程序。未运行。未证明特定 Android API、SELinux、Termux 包或存储卷的可用性。 |
| Darwin amd64 与 arm64 | 同上，生成 Mach-O。未运行，不能据此声称 macOS 行为回归通过。 |

- [公开入口往返](../../../internal/localfs/dcgrant/portable_test.go)在真实临时授权目录创建 Unicode 路径，编辑 CRLF 文本，移动、读取元数据、验证原始字节和 Base64。正文 1 处命中、3 条展示，分两页返回 2 条和 1 条。搜索前后文件身份、修改时间和内容一致。另测未授权相邻目录、工具缺失、取消与不支持的 URI。
- [普通用户拒绝](../../../internal/localfs/dcgrant/permission_unix_test.go)在先有命中、随后遇到不可读合成文件时验证直接读取、同步扫描和异步扫描均返回权限错误，不带根路径，不残留结果或会话。[暂存拒绝](../../../internal/localfs/atomic_test.go)验证权限检查失败时负载未写，原件及目录保持不变。
- Linux 上另测 Windows 路径拼写、默认流元数据和二次目标校验。这些是纯数据与普通目录句柄检查。Windows 专有的文件身份、连接点、DACL 和隐藏属性仍须实机验证。
- 复用 [REL-016 文件数据](../rel016/files.md)、[14 条目录记录](../rel016/linux.jsonl)、[REL-017 固定 21 条编辑样本](../rel017/README.md)和 [REL-018 记录](../rel018/linux.jsonl)。精确与模糊入口各跑 21 条。文件名命中 4 个。正文默认、含隐藏、显式过滤、无命中、上下文分别得到 2、4、3、0、1 处命中。六组各对照四次读页，共 24 次。未重新执行上游脚本。

依据为 Desktop Commander v0.3.5 [`d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b`](https://github.com/wonderwhy-er/DesktopCommanderMCP/tree/d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b)，© 2024–2025 Eduard Ruzga and Desktop Commander Contributors，[MIT 全文](../rel016/LICENSE)。对照 [home 与路径](https://github.com/wonderwhy-er/DesktopCommanderMCP/blob/d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b/src/tools/filesystem.ts#L139-L145)、[授权及连接点](https://github.com/wonderwhy-er/DesktopCommanderMCP/blob/d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b/src/tools/filesystem.ts#L340-L380)、[编辑](https://github.com/wonderwhy-er/DesktopCommanderMCP/blob/d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b/src/tools/edit.ts#L145) 和[搜索参数](https://github.com/wonderwhy-er/DesktopCommanderMCP/blob/d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b/src/search-manager.ts#L964-L1088)。使用现有 Go 标准库和已锁定的 `golang.org/x/sys v0.41.0`，未新增依赖。

## 复跑与仍需维护者验证的项目

Linux 复跑需要本地 Go 1.27.5、已缓存模块和可用的 race 工具链。以普通用户在仓库根目录执行。日志中还保留了测试程序的目标编译命令与文件格式检查。

```sh
export GOTOOLCHAIN=local GOPROXY=off
go mod verify
go vet ./...
go test -race -count=1 -timeout=60s -v -run '^Test(CheckedDirectory|ValidateTargetsKeepsConfiguredNames)$' ./internal/dc
go test -race -count=1 -timeout=150s -v ./internal/localfs/...
```

下列是实机复验入口，**本轮未执行**。使用含原始夹具的同一提交，在目标原生 Go 环境记录系统版本、`go version`、`go env GOOS GOARCH`、临时卷类型、权限与所有跳过项。无须配置 DC 或启动服务。

- **Windows** 需要普通用户可创建目录连接点及硬链接的本地临时卷。执行 `go test -count=1 -timeout=180s -v ./internal/localfs/...`。专用夹具直接在临时树内创建连接点，不调用 shell。检查显式根的相对、配置名和目标名访问、受保护目标拒绝、未授权子连接点拒绝、隐藏项与替换失败保留。普通符号链接若受系统策略限制，须单列缺口。
- **Termux** 需要非 root、`GOOS=android` 及应用私有的可写临时目录。执行同一条本地文件测试命令，重点检查 `TestPortableGrantRoundTrip`、`TestUnprivilegedScanPermission`、目录元数据、编辑权限、搜索对照及会话释放。无共享存储、内容提供器、跨应用数据或外部卷兼容性结论。系统拒绝时记录原始错误和未通过项，不提权复跑。
- **整卡** 仍缺上述两类原生运行证据。已有 [REL-019 本地会话](../rel019/session.md) 仅管理已交接的句柄。Windows ConPTY、终端编码、进程树、终端取消及 Termux 终端均超出本轮授权，未实现或验证。未进行跨设备、MCP、综合验收或发布。
