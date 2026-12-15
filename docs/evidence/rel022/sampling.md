# REL-022 · 实机采样与复核表

**全表未验证。** 供 Tomz 在另行批准的隔离环境集中验收，当前没有执行记录。依据 [#7](https://github.com/uichat-mira/cloudpiercer/issues/7)、[#16](https://github.com/uichat-mira/cloudpiercer/issues/16)、[一期验收方向][journey]和[既有消费者边界][boundary]。回到[证据矩阵](README.md)查看可复用的局部结论。

## 固定两侧和真实身份

1. 分配同一隔离 Server、两台不同物理设备 D1/D2、两个持独立凭据的真实客户端 C1/C2。一个凭据开两个窗口只算一个消费者。用合成账号 U 的两份独立授权跑正例，另设账号 V 与独立凭据做跨账号拒绝。两设备在相同相对路径存放不同合成标记，保存映射和预期摘要。仅使用获准的工具与临时目录。
2. 按[矩阵](README.md)依次覆盖 macOS、Windows、标准 Linux x86_64 / ARM64（Android Termux 专项按 [REL-020](https://github.com/uichat-mira/cloudpiercer/issues/14) 裁决暂缓）。ChatGPT、Mira Mobile、桌面 Codex 三者分别留下实际认证、发现、选择、调用和结果。至少两个客户端同时在场，轮换未覆盖者。按平台 × 客户端 × 操作 × 版本分行，缺席、跳过或受 OS 限制都保留原因。
3. 锁定 1.5 对照和获准的 Go 候选，记录真实构建、归档及运行 SHA。保持硬件、网络、客户端、授权、数据和请求顺序可比。两侧依次独立测，按轮交替先后顺序。每轮前复核版本、工具目录、数据摘要和初始状态。缺可用 Device、真实用户链、干净环境或旧版恢复条件，相关格保持未验证。
4. 复核 Owner 初始化与管理、MID 登记、普通账号登录与配对。Owner 不可代用户操作。Mira 新登记有效终端和第三方标准 OAuth 分开留证。按凭据和显式选择的设备核对所获授权、可见工具及 `/mcp`、`/device` 绑定。未配对、无授权、错误目标及绕过发现直接请求未授权工具均应拒绝，无数据泄露。

下表登记实际客户端覆盖面。列头是受控设备平台，手机作为 MCP 消费端不因 Termux 专项暂缓而退出。已有接入及组件证据见 [REL-021](https://github.com/uichat-mira/cloudpiercer/issues/15) 与[历史矩阵](README.md)；下列各格专指本卡正式成对实机对照。实测后每格关联双方 SHA、客户端版本、认证、发现、显式选择、读取、搜索、拒绝及取消的逐项记录。由维护者判断各组合是否必保。

| 消费端 | Linux x86_64 | macOS | Windows | Linux ARM64 |
|---|---|---|---|---|
| ChatGPT | 未验证 | 未验证 | 未验证 | 未验证 |
| Mira Mobile | 未验证 | 未验证 | 未验证 | 未验证 |
| 桌面 Codex | 未验证 | 未验证 | 未验证 | 未验证 |

## 四组并发与故障观察

| 组别 | 同时发生的调用 | 核对点 |
|---|---|---|
| 1:1 | C1 → D1，两项重叠的读取和搜索 | 对照标记、命中与上下文数、页边界、请求和结果关联各自正确 |
| 1:N | C1 → D1、D2，显式选择两台设备读同名文件 | 标记不串，设备下线时明确失败，不能借另一设备完成 |
| N:1 | C1、C2 → D1，各自搜索和取页 | 独立凭据互不可列、读或停对方句柄。取消一方，另一方继续完成 |
| N:N | C1、C2 各自同时访问 D1、D2 | 四段请求按设备、消费者和世代逐一对账。断开任一消费者或设备，无关组合继续可用 |

用同一观测点的请求开始和结束区间证明实际重叠。不能观测重叠的记录不计为并发通过。另行改变授权或连接条件，每次只改变一个因素，记录事件前、在途和恢复后三个时点。

| 场景 | 需要的证据与判定 |
|---|---|
| 拒绝与撤销 | 逐一核对未授权根、工具、其他账号资源和旧句柄。分别测试单客户端撤销、账号撤权、应用停用、设备撤销与凭据更替。记录请求发起、撤销生效、首次拒绝和另一授权仍可用的时间。跨真实票据到期、续期轮换、服务重启和升级后，只有有效授权恢复，撤销不复活。按合同记录生效窗口 |
| 归属与进度 | 搜索及已获准的其他资源分别跟踪消费者、设备、Provider generation 和句柄别名。比较两端发出与收到的进度序列、终态及取消归属。若客户端恰有相同请求 ID 或进度令牌，核对独立映射。不能构造或观察的情形保留缺口。背压可丢中间进度，未产生进度的调用不能证明路由正确 |
| 取消与超时 | 分别观察未开始、处理中、已提交但响应未达。记录取消发出、上游观察、终态、资源归还和另一请求结果。区分超时、取消、成功、未知及断流。客户端结束等待不证明底层停止或已提交的操作被回滚 |
| 断开、重连与不重放 | 分开记录客户端断开、设备重连、Provider 重启与 Server 重启。对获准的可核对操作保留唯一测试标记、请求次数、执行侧受理和完成次数、前后摘要。响应丢失时核对有无重复受理或静默重试，不主动重发未知调用。只有最终文件相同不足以证明没有重放。换代后旧句柄拒绝，新请求重新发现并显式选设备 |
| 负载与恢复 | 记录有界并发下的排队、超限、慢读、断流、重连、空闲及恢复后真实调用。检查挂起请求、搜索、会话、队列和资源在排空后回落。保留每次异常、恢复时间和未清理量。新装、常驻、卸载及实际回退另按 [023 清单][recovery] 逐目标记录 |

## 对照方法

以下为可预先锁定的采样方案，次数和时长均为建议值，没有通过阈值。先核对操作结果，再解释性能。客户端无法保持固定负载时保留实际到达率并单列人工旅程，不与可控负载拼接。完整可复现的 SEA/Bun 才另开对照组。

| 指标 | 采样及计算口径 |
|---|---|
| 安装体积 | 干净环境记录下载归档、解压后文件、完成安装及首次就绪后增量字节，分列 Device、Node/DC、其他依赖、状态与缓存。标明预装共享组件和重复计费处理。合成 ZIP 不参与计算 |
| 冷启动 | 每侧建议 10 次独立启动。记启动请求、Provider 就绪、设备可见、工具发现完成与首次正确结果。分别报告进程冷启、系统冷启、缓存状态和失败。启动到首次成功与首次调用自身耗时分开 |
| RSS 与稳定性 | 每秒按组件采样，覆盖空闲 60 s、预热、稳态、故障、排空后 60 s。分列 Server、Device、Node/DC、原生候选的嵌入 rg 子进程及相关组件；报告同一采样时点的进程树总量，内嵌 Go 不重复计入。报告中位数、峰值、回落和长期趋势。共享页、平台工作集、RSS/PSS 口径不可混算。长稳建议另留至少 2 h，另覆盖真实到期和续期边界，时间不足就注明 |
| 吞吐与时延 | 每操作与并发组合预热 30 s，建议 5 轮各 60 s。记录请求数、并行度、到达方式、成功完成数和实际窗口。成功吞吐按窗口内正确完成数除以秒数，尾部另记排空。延迟按发起批次跟到终态，成功样本升序取第 `ceil(p × n)` 个，报 n、p50、p95、p99、最大值。样本过少标注分辨率。另报拒绝、超时、取消、错误、未知和未完成计数及分母，不删除失败轮 |
| 分段与配对 | 用同一时钟上的单调时差，分别记录客户端工具往返、Server 排队和转发、Device 等待、Provider 操作、链路观测、模型与 UI 时间。跨机只用可校准时间线关联，不直接相减或把残差都算给网络。逐轮列原值及同条件差值，缺一侧、操作不等价或环境变化时不计算相对优劣 |

## 原始数据字段

建议每类按行保存，均带 `run_id`。每轮保留原始记录、校验和、脱敏命令和不可变证据链接。未观察字段填 `null` 并附 `missing_reason`。别名仅用于本批关联，不存令牌、密钥、真实账号、设备标识、文件路径、正文、参数内容或完整配置。

| 粒度 | 必留字段 |
|---|---|
| 运行与环境 | `pair_id, side, round, order, utc_start, clock_error_ms, server_sha, device_sha, provider_version, provider_sha, artifact_sha256, sdk, go, node, device_alias, os_build, arch, cpu, ram_bytes, fs, network, client_alias, client_build, auth_mode, fixture_sha256, workload, cache_state, warmup_s, duration_s, concurrency, timeout_ms, command_redacted` |
| 请求 | `case_id, request_alias, account_alias, credential_alias, client_alias, selected_device, served_device, generation, grant_profile, catalog_digest, tool, handle_alias, expected_digest, observed_digest, input_bytes, output_bytes, matches, displayed, returned, has_more, started_ns, ended_ns, outcome, error_class, attempts, accepted_count, completed_count` |
| 事件 | `request_alias, component, clock_id, utc, mono_ns, event, sequence, progress_alias, generation_before, generation_after, side_effect_state, cleanup_state`。含进度、取消、撤销、失联、就绪、首个成功及分段起止 |
| 资源与分发 | `device_alias, component, utc, mono_ns, metric_kind, bytes, cpu_ms, inflight, queue_depth, open_handles, active_sessions, restarts, reconnects, archive_bytes, installed_bytes, dependency_bytes, state_bytes, rollback_sha` |
| 复核 | `case_id, operation, platform, client_alias, control_sha, candidate_sha, evidence_url, evidence_sha256, expected, observed, status, gap, disposition, reviewer, reviewed_at, scope, revisit_condition`。技术结果与维护者决定分开保存 |

[journey]: https://github.com/uichat-mira/cloudpiercer/blob/0b46d0eabcde1f2da8df957c8e0113895fcd9b02/docs/PRODUCT.md?plain=1#L75-L82
[boundary]: https://github.com/uichat-mira/cloudpiercer/blob/85cd0e703dd94d95179276625e2339acb866e625/docs/consumer-isolation.md?plain=1#L5-L17
[recovery]: https://github.com/uichat-mira/cloudpiercer/blob/878b6fc0583eb0eab2dc51cec41b6e66bcfa391f/docs/evidence/rel023/README.md?plain=1#L40-L55
