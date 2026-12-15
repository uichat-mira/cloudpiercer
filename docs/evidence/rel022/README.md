# REL-022 · 集中验收矩阵

2026-12-14 · [任务 #16][i16] · [一期 REL-013][i7] · [实机方法与原始字段](sampling.md) · [本轮 Linux 日志](linux.log) · [版本核对](sources.log)

**未达到替代或切换条件。** 目前能复核 Linux 组件、内存 SDK 和离线归档。缺少同一完整 Go Device 候选在四个平台和真实客户端上的联调、与 1.5 配对的性能样本以及逐项裁决。实机由 Tomz 另行安排。本轮只运行文末的授权文件微基准及其检查，未复跑旧夹具、连接服务、改变默认路径或执行发布验收。

**历史快照说明（2026-12-15）：** 下列矩阵按原实测版本保留，不是当前进度。后续接入验收、组件缺口及平台范围以 [REL-022 当前合同](https://github.com/uichat-mira/cloudpiercer/issues/16)、[REL-021 交付证据](../rel021/closeout-20261215.md)、[REL-020 平台裁决](https://github.com/uichat-mira/cloudpiercer/issues/14) 为准；正式采样使用 [sampling.md](sampling.md)。

## 版本与判读

- 按 [#15][i15] 以 1.5 [`85cd0e7`][ref] 为**对照锚点**。只读核对 dev [`0b46d0e`][dev] 和专项 [`878b6fc`][e23]。三者的 `dc/runtime.go` 和 `gateway/{bridge,ownership,progress}.go` 一致。dev 的配对、MID 和 registry 另有变化，含[设备子集及 PAT 状态回退限制][pat]。正式对照要重新锁定双方实际运行 SHA 和授权状态。
- 固定 Desktop Commander v0.3.5 `d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b`，见[源码定位][dc]、[MIT][mit]和[冻结目录][catalog]。按[现行一期决策][product]与[1.5 配置][grant]核对授权范围。二期较早草案里的退役设想不构成例外批准。
- 表中短 SHA 链到被测源码，日志链到保存证据的不可变版本。019 主体记录归档于 [`c9355f4`][e19]。020、021 和 023 在提交前采集，日志首行的 HEAD 是父提交。[核对记录](sources.log#L6-L20)逐一对上 020 的 `internal` 树、021 的 `internal/localprovider` 树和 023 的脚本 blob。代码未变只能说明来源一致，不能把旧实测改记到新候选上。
- **实跑通过**只覆盖所列原生操作。**内存模拟**标明替代的事件、宿主或传输，底层可能操作真实临时文件。**仅编译**含跨平台静态检查。**未验证**含缺入口、缺实机或缺对照。**维护者裁决**另记决策与证据，待裁决不算通过。

## 一期可复核的边界

| 来源与平台 | 已观察 | 对照限制 |
|---|---|---|
| [`cb977c6`][c0] · Linux Server + 单 Mac | [公网纵切][pilot]认证后发现和读取固定标记。初始化至调用合计 0.318 s。早期 Server RSS 空闲 9,728、连接尝试时 11,392 KiB | 单次观察，RSS 不含代理和 Mac 的 Node/DC。不能据此计算提速或内存节省 |
| [`1dc51ad`][c1] · Mac arm64、Windows 10 x64、Android arm64 | [REL-013 实机记录][field]中 Mac 公网读取通过。Windows 与 Termux 各自在本地用原版 DC 0.3.5 发现 25 项、读取自己的标记，完成配对申请 | 后两台未接入该公网链路。没有双机并发、搜索、终端或跨版本性能数据 |
| [Mac arm64 隔离记录][isolation] · 一期历史，未列当时被测 SHA | 同机两个 DC 实例、两个授权，实测并发与外来句柄拒绝。相同请求 ID 和进度令牌的取消路由使用确定性测试上游 | 两实例仅一台机器。另有 [SDK OAuth + 实际 DC][mid] 读取、刷新、撤销，但 MID 为协议夹具。两份均按文档版本索引，不推定为 1.5 全链实跑 |

## 分操作、平台与提交核对

本表按 [019][i13]、[020][i14]、[021][i15]、[023][i17] 和 [022 依赖][contract] 分解。下列 Linux 实跑均在隔离的 Linux amd64 环境进行，不涉及真实客户端。右列均待补证。

| 操作 | 平台 · 被测源码 | 状态与原始证据 | 仍需验证 |
|---|---|---|---|
| 019 输出游标与退出 | Linux · [`f7a9bd4`][out] | 内存模拟 · [合成文本、退出][outlog]，零偏移续读，显式偏移和尾读不推进游标，独立读者与字节上限 | 真实调用在退出、尾段排空时的响应与错误 |
| 019 保留、关闭与容量 | Linux · [`9dcd6a7`][set] | 内存模拟 · [注入时钟与并发释放][setlog]。本地上限 8 个在写、100 个完成，5 分钟过期 | 持续负载下的资源归还。过期策略是本地约束 |
| 019 终端回显与退出后分页 | Linux · [`d0bb206`][pty] → [`a5527a8`][session] | 实跑通过 · [原始 PTY][ptylog]和[交接后的 PTY][sespty]，固定夹具 UTF-8 往返、自然退出、5 行续读和尾读、超时与取消、两会话各自回收一个协作子夹具 | 仅限已持有的句柄。缺六个工具的真实调用、多层树回收及完整交互语义 |
| 019 所有者、状态与清理 | Linux · [`a5527a8`][session]、[`87adeb6`][transfer] | 内存模拟 · [并发游标、自然退出与停止竞争、迟到回收][seslog]，[交接竞争与延迟关闭][handoff] | 授权身份与 generation 绑定、跨设备隔离 |
| 019 会话与 PTY | macOS arm64、amd64 · [`a5527a8`][session]、[`87adeb6`][transfer] | 仅编译 · [会话、输出、PTY 测试][sescompile]和[交接补测包][handoffcompile] | 在相应 Mac 上分别核对真实 PTY、退出后分页、取消、回收、并发、race/vet |
| 020 目录、读写、移动与编辑 | Linux · [`63d863f`][e20] | 实跑通过 · [根与目录检查][roots]、[精确与模糊各 21 例][edit]、[文件往返、普通用户拒绝][filelog]，含 Unicode、CRLF 和元数据 | 各目标卷上的原子替换、权限和失败保全 |
| 020 文件名、正文及快照 | Linux · [`63d863f`][e20] | 实跑通过 · [文件名 4 条][searchlog]，正文默认、隐藏、过滤、空、上下文命中 2/4/3/0/1，末例展示 3 行。[六组分页、归属与停止][pages] | 原生平台隐藏与权限差异、真实消费者的取消和结果归属 |
| 020 文件与搜索 | macOS arm64、amd64 · [`63d863f`][e20] | 仅编译 · [Mach-O][macfs] | 授权目录、编辑保全和搜索原生回归 |
| 020 文件与搜索 | Windows amd64、arm64 · [`63d863f`][e20] | 仅编译 · [x64][winfs]、[arm64][winarm]。Linux 上的拼写检查只用合成数据 | 显式授权 junction 根及目标、越界拒绝、子重解析点、混合路径、DACL、隐藏属性与分页 |
| 020 文件与搜索 | Android arm64 · [`63d863f`][e20] | 仅编译 · [Android ELF][androidfs] | 普通用户 Termux 私有卷、API/SELinux、不可读文件整次拒绝、时间元数据降级、编辑和搜索清理 |
| 019/020 终端 | Windows、Termux · [`878b6fc`][e23] | 未验证 · Windows amd64 只有[可移植句柄包编译][sescompile]，见[平台限制][platform] | Windows ConPTY、编码、树回收及取消，Termux 普通用户终端及 OS 限制 |
| 021 发现与拒绝 | Linux · [`dfd8837`][e21] | 内存模拟 · 官方 Go SDK v1.9.1，假宿主。[四种 grant 分别发现 6/1/1/2 项][discovery]，比对名称、输入 schema、注解和授权拒绝 | 真实设备选择、按实际凭据过滤目录、完整 schema 和配置最小披露 |
| 021 读与精确编辑 | Linux · [`dfd8837`][e21] | 内存模拟传输，临时文件实跑通过 · [11 条读页、21 份最终字节][sdkfile]，含 15 次成功、3 次计数拒绝、2 次未命中及 1 次参数错误 | 两次未命中不含模糊建议。仍缺真实客户端展示与错误兼容性 |
| 021 搜索、归属和取消 | Linux · [`dfd8837`][e21] | 内存模拟传输，临时文件实跑通过 · [6 组 × 4 页、独立 grant 隔离][sdksearch]。[取消][sdkcancel]覆盖 SDK 收到请求后进入操作前，以及已完成快照返回预览前 | 运行中远端停止、真实进度、断流与代际更新。同步快照、分页和清理有[明确限制][limits] |
| 021 SDK 测试包 | Windows amd64、macOS arm64、Android arm64 · [`dfd8837`][e21] | 仅编译 · [各目标 vet 与测试程序][sdkcompile] | 三者均缺原生调用。其他架构不类推 |
| 023 候选与前版校验 | Linux · [`878b6fc`][e23] | 实跑通过 · [10 个离线测试][zip]，5 对纯文本 ZIP，校验哈希、清单、依赖声明、损坏和漏项。坏候选被拒后前版仍可核对 | 五个标签只代表 macOS/Linux 各两种架构及 Windows amd64。真实安装包大小、实际运行依赖和恢复可用性均待测 |
| 023 安装与回退 | macOS、Linux、Windows · [`878b6fc`][e23] | 未验证 · [原生清单][install] | 干净安装、配对、常驻、调用、升级失败、回退后身份与授权不变、卸载。Termux 与 Windows arm64 没有该归档样本 |
| 022 进程内读取和搜索 | Linux · [`878b6fc`][e23] + [测试源码](benchmark_test.go) | 实跑通过 · [8 个合成文件，3 项各 5 轮](linux.log#L31-L58)。计时对象为已有授权入口 | 不含传输、客户端、原版对照和冷启动 |
| 022 客户端和综合性能 | 四平台 × ChatGPT、Mira Mobile、桌面 Codex · [`878b6fc`][e23] | 未验证 · [缺 Device 纵切][devicegap]，无可配对的端到端样本 | 按[集中验收表](sampling.md)逐平台、客户端和授权组合另记双方实际 SHA。不能用隔离 SDK 代替 |

## 维护者裁决

按 [`85cd0e7`][grant] 的 12 个文件类和 12 个受信主机类工具逐项对照。[专项原配置](sources.log#L25-L29)列出 12 + 6，隔离 SDK 只实现以下第一行的子集。这三种数量都不能用作某台设备应返回的项数。先按该凭据和所选设备的真实授权比对，再单列候选缺项，禁止自动补授权。

| 操作集合 | 已知差距 | 维护者裁决 |
|---|---|---|
| `read_file`、`edit_block`、`start_search`、`get_more_search_results`、`list_searches`、`stop_search` | 仅 021 隔离入口，支持范围、文本、预览及取消差异见[对照][limits] | 待逐项确定必保范围和可接受差异 |
| `read_multiple_files`、`write_file`、`create_directory`、`list_directory`、`move_file`、`get_file_info` | 有本地操作证据，缺 021 对应入口和客户端回归 | 待逐项确认 |
| `start_process`、`read_process_output`、`interact_with_process`、`force_terminate`、`list_sessions`、`list_processes` | [019 组件边界][sessiongap]只覆盖部分行为，未实现完整调用链 | 待逐项确认平台与宿主授权条件 |
| `kill_process`、`get_config`、`set_config_value`、`get_usage_stats`、`get_recent_tool_calls`、`write_pdf` | 1.5 可显式授权，专项旧配置未列，021 未接入 | 待逐项明确迁移或例外，不能默认退役 |
| `give_feedback_to_desktop_commander` | 仅见于原版 25 项。现行合同排除官方反馈并关闭商业遥测 | 沿用已定边界，仍需核验没有暴露 |

当前没有据此获批的替代例外。每项保留操作、平台、双方 SHA、实证链接、差异与影响、所需修复或例外范围、裁决者、日期及复核条件。未决项保持开放。默认切换、旧运行时退役和生产晋级仍需另行授权。

## 本轮实跑通过 · Linux 本地微基准

[已有基准](sources.log#L30-L37)只覆盖[传输帧][frame]。本轮使用 [`878b6fc`][e23] 的 `internal` 树 `cd81530e701debb2d5168914edddefd005249f15` 和[独立测试文件](benchmark_test.go)，其 Git blob 为 `00eb302aca6c1503885965cc575b57b9d8310601`。Debian 13、Linux 6.18.64、amd64、AMD EPYC 9V74、普通用户、Go 1.27.5。工具链和模块已缓存。在仓库根目录执行以下检查。

```sh
export GOTOOLCHAIN=local GOPROXY=off
gofmt -l docs/evidence/rel022/benchmark_test.go
go mod verify
go vet ./docs/evidence/rel022
go test -race -v -count=1 -timeout=60s -run '^TestREL022Workload$' ./docs/evidence/rel022
go test -run '^$' -bench '^BenchmarkREL022$' -benchmem -cpu=1 -benchtime=500ms -count=5 -timeout=120s ./docs/evidence/rel022
```

[正确性检查](linux.log#L27-L36)只通过 `dcgrant.Prepare` 授予一个临时目录的 `read_file` 与 `start_search`。安装元数据为空文件和固定 JSON，不调用 Node/DC。8 个普通文本各 128 行，每行 64 字节含 LF，每个文件仅第 65 行含 `needle`。逐个核对完整读取文本、名称集合、命中行与展示数。每个子基准单独建目录，`b.Loop` 只计一次授权操作和轻量结果检查，排除准备与关闭。单个 Go 调度处理器，串行复用目录，不清页缓存，不计会话或分页。

| 每次调用 | 各轮平均值的中位数 ns/op | 最小至最大 ns/op | B/op 中位数 | allocs/op 中位数 |
|---|---:|---:|---:|---:|
| `ReadFile` 读 sample-00.txt，偏移 0，默认长度，8 KiB | 54,973 | 26,396–63,105 | 28,097 | 19 |
| `SearchFileNames` 匹配 `*.txt`，8 个名字 | 50,333 | 37,698–62,452 | 3,320 | 72 |
| `SearchText` 扫 64 KiB，零上下文，8 处命中、8 行 | 2,799,076 | 1,838,206–3,551,567 | 86,217 | 176 |

[五轮共 15 条原始样本](linux.log#L37-L61)保留迭代次数与全部数值，仅去掉 CPU 型号行尾的填充空格。各列按五个值排序取第三个，未按迭代数加权。轮间波动明显，这些汇总不提供单请求分位数。MB/s 按逻辑输入字节计算，B/op 是 Go 分配量。无法据此推断磁盘带宽、产品吞吐、RSS、冷启动或相对 DC 的改进。未运行全仓 CI、实际 Device、原版 DC、SEA 或 Bun。

[c0]: https://github.com/uichat-mira/cloudpiercer/commit/cb977c610a3ce0015e38b7b09bf63ff30c593e23
[c1]: https://github.com/uichat-mira/cloudpiercer/commit/1dc51ad8a27d7cbf38ec2ff542a17e64f6bb553f
[ref]: https://github.com/uichat-mira/cloudpiercer/commit/85cd0e703dd94d95179276625e2339acb866e625
[dev]: https://github.com/uichat-mira/cloudpiercer/commit/0b46d0eabcde1f2da8df957c8e0113895fcd9b02
[out]: https://github.com/uichat-mira/cloudpiercer/commit/f7a9bd4f9366dc6cf341e064e879e68e299f24f4
[set]: https://github.com/uichat-mira/cloudpiercer/commit/9dcd6a729f1858f1cf381798c6fe9084b21a49be
[pty]: https://github.com/uichat-mira/cloudpiercer/commit/d0bb206822abe52070f0f887e95f8d79336fd276
[session]: https://github.com/uichat-mira/cloudpiercer/commit/a5527a8db59e5dd391d0084c06db5167d57a83bd
[transfer]: https://github.com/uichat-mira/cloudpiercer/commit/87adeb6ec0e3499cbf959a1e779782b5f21618c4
[e19]: https://github.com/uichat-mira/cloudpiercer/commit/c9355f49ac3375f108e11878b710062d2e8e5f9e
[e20]: https://github.com/uichat-mira/cloudpiercer/commit/63d863f4e7d61cac734b48214bdef4ae2b9e22fb
[e21]: https://github.com/uichat-mira/cloudpiercer/commit/dfd8837b8e212016c8dfc981ba498b71f7b21fc6
[e23]: https://github.com/uichat-mira/cloudpiercer/commit/878b6fc0583eb0eab2dc51cec41b6e66bcfa391f
[i7]: https://github.com/uichat-mira/cloudpiercer/issues/7
[i13]: https://github.com/uichat-mira/cloudpiercer/issues/13
[i14]: https://github.com/uichat-mira/cloudpiercer/issues/14
[i15]: https://github.com/uichat-mira/cloudpiercer/issues/15
[i16]: https://github.com/uichat-mira/cloudpiercer/issues/16
[i17]: https://github.com/uichat-mira/cloudpiercer/issues/17
[field]: https://github.com/uichat-mira/cloudpiercer/issues/7#issuecomment-7598003944
[pat]: https://github.com/uichat-mira/cloudpiercer/blob/0b46d0eabcde1f2da8df957c8e0113895fcd9b02/docs/mid-integration.md?plain=1#L555-L574
[dc]: https://github.com/uichat-mira/cloudpiercer/blob/878b6fc0583eb0eab2dc51cec41b6e66bcfa391f/docs/phase2-provider.md?plain=1#L7-L14
[mit]: https://github.com/uichat-mira/cloudpiercer/blob/878b6fc0583eb0eab2dc51cec41b6e66bcfa391f/docs/evidence/rel016/LICENSE
[catalog]: https://github.com/uichat-mira/cloudpiercer/blob/878b6fc0583eb0eab2dc51cec41b6e66bcfa391f/docs/evidence/rel014/catalog.json
[product]: https://github.com/uichat-mira/cloudpiercer/blob/0b46d0eabcde1f2da8df957c8e0113895fcd9b02/docs/PRODUCT.md?plain=1#L50-L56
[grant]: https://github.com/uichat-mira/cloudpiercer/blob/85cd0e703dd94d95179276625e2339acb866e625/internal/dc/config.go#L21-L34
[pilot]: https://github.com/uichat-mira/cloudpiercer/blob/85cd0e703dd94d95179276625e2339acb866e625/docs/hosted-vertical.md?plain=1#L17-L28
[isolation]: https://github.com/uichat-mira/cloudpiercer/blob/85cd0e703dd94d95179276625e2339acb866e625/docs/consumer-isolation.md?plain=1#L28-L34
[mid]: https://github.com/uichat-mira/cloudpiercer/blob/85cd0e703dd94d95179276625e2339acb866e625/docs/mid-integration.md?plain=1#L517-L540
[contract]: https://github.com/uichat-mira/cloudpiercer/blob/878b6fc0583eb0eab2dc51cec41b6e66bcfa391f/docs/phase2-provider.md?plain=1#L111-L115
[frame]: https://github.com/uichat-mira/cloudpiercer/blob/85cd0e703dd94d95179276625e2339acb866e625/internal/transport/frame_test.go#L129-L154
[outlog]: https://github.com/uichat-mira/cloudpiercer/blob/c9355f49ac3375f108e11878b710062d2e8e5f9e/docs/evidence/rel019/output-linux.log#L20-L61
[setlog]: https://github.com/uichat-mira/cloudpiercer/blob/c9355f49ac3375f108e11878b710062d2e8e5f9e/docs/evidence/rel019/collection-linux.log#L20-L48
[ptylog]: https://github.com/uichat-mira/cloudpiercer/blob/c9355f49ac3375f108e11878b710062d2e8e5f9e/docs/evidence/rel019/pty-linux.log#L104-L137
[sespty]: https://github.com/uichat-mira/cloudpiercer/blob/c9355f49ac3375f108e11878b710062d2e8e5f9e/docs/evidence/rel019/session-linux.log#L67-L99
[seslog]: https://github.com/uichat-mira/cloudpiercer/blob/c9355f49ac3375f108e11878b710062d2e8e5f9e/docs/evidence/rel019/session-linux.log#L28-L57
[handoff]: https://github.com/uichat-mira/cloudpiercer/blob/c9355f49ac3375f108e11878b710062d2e8e5f9e/docs/evidence/rel019/session-transfer.log#L16-L24
[sescompile]: https://github.com/uichat-mira/cloudpiercer/blob/c9355f49ac3375f108e11878b710062d2e8e5f9e/docs/evidence/rel019/session-compile.log#L9-L34
[handoffcompile]: https://github.com/uichat-mira/cloudpiercer/blob/c9355f49ac3375f108e11878b710062d2e8e5f9e/docs/evidence/rel019/session-transfer.log#L25-L36
[sessiongap]: https://github.com/uichat-mira/cloudpiercer/blob/c9355f49ac3375f108e11878b710062d2e8e5f9e/docs/evidence/rel019/session.md?plain=1#L9-L18
[roots]: https://github.com/uichat-mira/cloudpiercer/blob/63d863f4e7d61cac734b48214bdef4ae2b9e22fb/docs/evidence/rel020/linux.log#L37-L103
[edit]: https://github.com/uichat-mira/cloudpiercer/blob/63d863f4e7d61cac734b48214bdef4ae2b9e22fb/docs/evidence/rel020/linux.log#L104-L233
[filelog]: https://github.com/uichat-mira/cloudpiercer/blob/63d863f4e7d61cac734b48214bdef4ae2b9e22fb/docs/evidence/rel020/linux.log#L302-L355
[searchlog]: https://github.com/uichat-mira/cloudpiercer/blob/63d863f4e7d61cac734b48214bdef4ae2b9e22fb/docs/evidence/rel020/linux.log#L419-L442
[pages]: https://github.com/uichat-mira/cloudpiercer/blob/63d863f4e7d61cac734b48214bdef4ae2b9e22fb/docs/evidence/rel020/linux.log#L372-L418
[macfs]: https://github.com/uichat-mira/cloudpiercer/blob/63d863f4e7d61cac734b48214bdef4ae2b9e22fb/docs/evidence/rel020/compile.log#L35-L58
[winfs]: https://github.com/uichat-mira/cloudpiercer/blob/63d863f4e7d61cac734b48214bdef4ae2b9e22fb/docs/evidence/rel020/compile.log#L11-L22
[winarm]: https://github.com/uichat-mira/cloudpiercer/blob/63d863f4e7d61cac734b48214bdef4ae2b9e22fb/docs/evidence/rel020/compile.log#L59-L71
[androidfs]: https://github.com/uichat-mira/cloudpiercer/blob/63d863f4e7d61cac734b48214bdef4ae2b9e22fb/docs/evidence/rel020/compile.log#L23-L34
[platform]: https://github.com/uichat-mira/cloudpiercer/blob/63d863f4e7d61cac734b48214bdef4ae2b9e22fb/docs/evidence/rel020/README.md?plain=1#L49-L53
[discovery]: https://github.com/uichat-mira/cloudpiercer/blob/dfd8837b8e212016c8dfc981ba498b71f7b21fc6/docs/evidence/rel021/linux.log#L62-L85
[sdkfile]: https://github.com/uichat-mira/cloudpiercer/blob/dfd8837b8e212016c8dfc981ba498b71f7b21fc6/docs/evidence/rel021/linux.log#L54-L61
[sdksearch]: https://github.com/uichat-mira/cloudpiercer/blob/dfd8837b8e212016c8dfc981ba498b71f7b21fc6/docs/evidence/rel021/linux.log#L86-L120
[sdkcancel]: https://github.com/uichat-mira/cloudpiercer/blob/dfd8837b8e212016c8dfc981ba498b71f7b21fc6/docs/evidence/rel021/linux.log#L45-L53
[limits]: https://github.com/uichat-mira/cloudpiercer/blob/dfd8837b8e212016c8dfc981ba498b71f7b21fc6/docs/evidence/rel021/README.md?plain=1#L24-L35
[sdkcompile]: https://github.com/uichat-mira/cloudpiercer/blob/dfd8837b8e212016c8dfc981ba498b71f7b21fc6/docs/evidence/rel021/compile.log#L10-L27
[devicegap]: https://github.com/uichat-mira/cloudpiercer/blob/dfd8837b8e212016c8dfc981ba498b71f7b21fc6/docs/evidence/rel021/README.md?plain=1#L55-L59
[zip]: https://github.com/uichat-mira/cloudpiercer/blob/878b6fc0583eb0eab2dc51cec41b6e66bcfa391f/docs/evidence/rel023/linux.log#L42-L78
[install]: https://github.com/uichat-mira/cloudpiercer/blob/878b6fc0583eb0eab2dc51cec41b6e66bcfa391f/docs/evidence/rel023/README.md?plain=1#L40-L55
