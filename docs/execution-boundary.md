# REL-028 — 执行边界审查

合同：[PRODUCT.md](PRODUCT.md) §5、[REL-028](https://github.com/uichat-mira/cloudpiercer/issues/22)。本页是源码与运行证据，不是第二份产品授权策略。审查基线 dev/prod `0b46d0eabcde1f2da8df957c8e0113895fcd9b02`，组织 AGENTS revision 2026-09-16.2；DC 固定 0.3.5。以下行号针对基线，文件名链接指向当前实现。

## 穿云自身约束清单

| 实现位置、来源 | 触发/影响、依据 | 处置 |
|---|---|---|
| [Server](../cmd/cloudpiercer/server.go)、[MID gateway](../internal/gateway/mid.go)、internal/mid/{broker,lifecycle,pat,grant_store}.go；REL-010/011/024/025 | 校验身份/令牌、有效期、设备授权快照与当前绑定、撤权；hosted 不降级 standalone；请求超时不得超越授权有效期。防止跨账号/已撤权访问。 | 保留。不把登录等同于设备访问。 |
| [registry.go](../internal/gateway/registry.go) 280–478、[reverse.go](../internal/transport/reverse.go)、[device.go](../internal/transport/device.go)；REL-007/009 | 拒绝无设备、未知/重复路由字段、错误凭据、未授权/离线设备；验证当前 transport session，工作 nonce 与 TLS/mTLS；不静默改派。外层 MCP 参数解析不是 shell 内容解析。 | 保留。原始 arguments 对象传给 Provider，不注入命令或业务限制。 |
| [config.go](../internal/dc/config.go) 21–160、[runtime.go](../internal/dc/runtime.go) 67–100；REL-008，24 工具决策见 PRODUCT §5 | 设备所有者本地显式工具清单，host 工具须 allow_host_execution；实际目录过滤；非空/绝对/规范化目录、拒绝根及 Provider/凭据重叠。限制是设备级授权与私有状态保护，任意 shell 并非目录沙箱。 | 保留；本地文件授权不能用 shell 白名单替代。24 是可授权集合，不能自动扩大既有 18 项。 |
| runtime.go 104–122 authorize；REL-008 | read_file isUrl=true 不在本地文件授权范围，DC URL 分支不做目录校验。 | 保留既有产品范围；不把网络代理混入本地文件工具。 |
| runtime.go 67–93；REL-008 | 用 DC 配置 API 写入目录及遥测，验证版本、目录、遥测与非空 blockedCommands；固定上游默认检查器。穿云未实现独立命令 parser。 | 本期保留现有 Provider 安全机制；已确认上游 (N) 误判，不另加语法特例或绕过。非空列表是一期启动校验，不是二期独立产品要求。 |
| [entry.go](../internal/dc/entry.go) 15–115、config.go 163–192；REL-008 | 固定 DC 版本/Node >=22.12，SHA 校验并显式准备独占安装，移除 eager Chrome 下载，禁止 root；telemetryEnabled=false、禁用商业遥测/反馈。 | 保留明确的运行与供应链保护，不声称任意 shell 被隔离；不增加上游补丁。 |
| config.go 184–192、runtime.go 28–48、entry.go 110–114、cmd/cloudpiercer/service_*.go；REL-008/012 | 私有 HOME/USERPROFILE/TMP 和少量环境继承、cwd=首个授权目录。保护服务状态/凭据，但真实 Mac 应用启动及 Windows 开发环境受损；shell 自身仍由 DC/OS 选择。 | [REL-029](https://github.com/uichat-mira/cloudpiercer/issues/23)：分离运行环境；退役非必要旧路径，保留状态与秘密保护。 |
| [bridge.go](../internal/gateway/bridge.go) 51–214、[ownership.go](../internal/gateway/ownership.go)；REL-009 | 过滤工具、校验 generation/consumer、原生 PID/searchId 归属，进程创建与句柄使用同步，列表只列本凭据签发句柄且未验证存活。工具结果只增加 generation 元数据与提示；不检查命令/进程输入正文。 | 保留身份和资源归属。列表状态、墓碑累积及不确定创建的隔离范围由 [REL-030](https://github.com/uichat-mira/cloudpiercer/issues/24) 修复，不能删除归属校验。 |
| bridge.go 19/217–349、ownership.go 27/75–163、[frame.go](../internal/transport/frame.go) 13、reverse.go；REL-009 | 30s RPC、4 MiB frame、16 个工作流/进度队列、4096 句柄台账、有限目录分页；请求取消与超载拒绝。必要可靠性约束，但上限及恢复范围需实际工作负载证明。 | REL-030；不无条件取消资源保护，不自动重放结果不确定的有副作用调用。 |
| registry.go 390–433、cmd/cloudpiercer/pair*.go | 通用 call_device_tool 的 MCP annotations 如实表达可能有副作用；外部消费端可能有自己的确认策略。配对/授权是设备所有者批准，不是逐命令审批。 | 保留协议声明与授权；未发现穿云另设逐命令审批、内容黑名单/白名单或参数静默降级。 |
| cmd/cloudpiercer/{device,registry,server,smoke}.go、gateway.New；历史公网纵切 | 显式单 fixture/standalone 试验入口与真实集成测试仍有用途，不能被 hosted 模式隐式选中，fixture 只读、managed 需显式 registry。 | 不认定为已废弃的冗余治理；保留明确受限测试/自托管合同，不新增兼容分支。 |

### REL-029 部分交付

在固定 DC 不改动的前提下，已将 cwd 改为显式 `working_directory`（缺省第一授权目录），新增设备所有者可配置的 `execution_path`，传递原生系统/PowerShell 与 locale 环境字段，临时文件采用 Device OS temp，不再强制写入 DC generation HOME。授权、私有状态清理、遥测控制不变。具体配置和上游 HOME 阻塞见 [managed-dc.md](managed-dc.md#execution-environment-rel-029)。DC 0.3.5 的 `dist/config.js` 与 `utils/toolHistory.js` 均直接使用 `os.homedir()`，shell 子进程继承该环境；无独立状态配置。因此完整 HOME/USERPROFILE 与原用户应用配置恢复尚未交付，不以兼容壳或命令改写绕行。二期需要原生分离。

## DC 原生限制（上游，本期不修改）

在 Mac 安装的 0.3.5 dist 中，tools/improved-process-tools.js:137–147 调用 command-manager.js:379–397；解析 Zsh 合法 glob (N) 失败返回 checker error，命令未执行。2026-12-14 已经通过生产 ChatGPT MCP 复现；不是 Server 拒绝。DC tools/filesystem.js validatePath 负责授权目录和路径；扩展名/Office/PDF handler 为上游能力差异。handlers/filesystem-handlers.js 默认读取 1000 行，写入 50 行仅提示（真实 61 行写入成功），对已有非空文件未指定 mode 时拒绝覆盖。search-manager.js 使用实际 ripgrep/Office 搜索、hidden/filter/pagination；terminal-manager.js 使用 native shell、进程环境、stdin、输出缓冲及上游 SSH 参数处理。上述均非穿云自行添加；二期须逐项区分授权、格式、可靠性及不应继承的行为。原生错误直接保留，不从自由文本猜测 errno、退出码或安全原因。

## 错误来源

REL-028 以现有协议的 error 字段区分 device authorization、local grant check、handle state/argument/creation、resource wait/capacity、provider catalog/RPC、transport open/deadline/write/read、request interrupted 及 response decoding 等实际失败阶段。原有笼统 remote tool 包装删除；保持原始原因及 Go 本地 error chain。DC CallToolResult 的 IsError 和 Content 原样转发，不把合法 native checker、OS/path 或 shell failure 改成 HTTP 401/设备离线；原生结果未给出结构化原因时，不声称已自动判定具体 errno。认证 HTTP 401/403 与工具失败分离。无新审批、授权策略或协议分支。

## 验证与边界

- 生产基线真实 pilot/Windows：各 18 项实际授权工具；创建一次性目录、61 行写入、读取、精确编辑、移动、搜索分页和停止均成功；PowerShell 原生数组/管道运行成功；Mac (N) 被 DC 拒绝；HOME/USERPROFILE 与 cwd 实测非原用户环境；list_sessions 含已结束句柄；get_config 未授权拒绝。该证据不是新候选已上线证明。
- 候选 Mac arm64、Go 1.27.5、Node 22.23.5、DC 0.3.5：真实 TestManagedDCRegistry 经 SDK HTTP/mTLS/stdio，断言设备/工具/URL/世代拒绝来源，原生不存在文件、越界目录、Zsh checker 错误文本及 IsError 一致；双独立消费者/外来进程和搜索句柄拒绝、重连失效。默认 Node 20 首次不满足版本要求；改用已安装 Node 22 后通过。
- Windows 候选真机、Linux/Termux、真实外部客户端及生产部署/撤权联合回归须按 REL-027/028 合同记录，未测不算通过。候选测试证据随 Issue 更新。二期合同 REL-014/022 承接本页边界，不把已知上游问题当作等价目标。
