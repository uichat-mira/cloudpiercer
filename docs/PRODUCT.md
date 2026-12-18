# 穿云 · 第一阶段产品决策

状态：维护者已确认，2026-12-10；2026-12-14 更新 Server 分发与部署决策。本文是第一阶段产品定位、范围与选型的唯一决策入口；实现合同按后续授权任务冻结。现有可用性证据与历史故障见 [公网纵切与恢复手册](hosted-vertical.md)。

## 1. 产品定位

**穿云（Cloudpiercer）是面向任意智能体、可私有部署的远程计算机操作基础设施。**

第一阶段就是私有化的 Desktop Commander（DC）：用户掌控服务和设备，智能体通过标准 MCP 操作用户授权的计算机，不依赖 DC 官方商业远程服务。私有部署不等于闭源；穿云保持 MIT 开源。

产品原则：**轻量、性能强悍、专注、功能强大。** 自身极轻，所连接的计算机能力极强。功能边界已经足够，不再横向扩张；产品化的重点是易用、可靠、并发与性能。

## 2. 核心用户旅程

1. 部署一个穿云 Server（Mira 官方实例亦可作为用户选择）。
2. 在自己的计算机安装穿云 Device，登录或配对并授予访问权限；设备主动连接服务，无需设备公网 IP、入站端口或手工维护隧道。
3. 将标准远程 MCP 入口连接到智能体，完成所需认证，即可使用授权设备。

目标消费端包括 ChatGPT、Mira Desktop、Mira Mobile、桌面 Codex 等支持相应远程 MCP 与认证方式的客户端。手机是消费端，不意味着 Android/iOS 必须成为受控设备。标准 MCP 并不自动证明所有客户端的认证或工具兼容性；实际验收必须覆盖真实客户端。用户不应被迫理解 TLS、隧道或反向代理。

## 3. 第一阶段功能边界（已冻结）

- 跨网络连接、设备登记/绑定、在线状态、撤销访问、常驻和断线恢复。
- macOS、Windows、Linux 等可运行 Node.js 与 DC 的计算机，集成 DC 的成熟文件、目录、搜索、终端、进程等操作能力；以实际平台和上游支持为准。
- 一个标准 MCP 服务可访问多个已授权设备；工具发现、目标选择、调用和结果回传保持清晰。
- 同时支持多个消费端、多个设备和并行请求：一对一、一对多、多对一、多对多均为常态。多个智能体可以操作同一台机器做不同的事，也可以在不同机器上做同一件事。
- 用户身份、设备归属、客户端授权及访问范围有明确边界；未经授权的设备与工具不可访问。

不做智能体、聊天工作台、多智能体协作平台、任务编排系统、远程桌面/通用设备管理平台或通用 MCP 市场；不重造 DC 的计算机操作工具，不为了展示技术而引入额外基础设施。上层智能体自行决定分工及任务；共享文件和 OS 资源的冲突仍由实际调用者及上层应用处理。

## 4. 既定技术分工：Go + MID

| 组件 | 职责 |
| --- | --- |
| Go Server | 公网连接入口、设备注册表、授权校验、目标路由、并发请求关联与生命周期 |
| Go Device | 出站反向连接、常驻与重连、本地 DC Provider 生命周期、执行边界 |
| Desktop Commander | 直接集成成熟的 MIT 本地 MCP Provider（Node.js/stdio）；不仿制、不重写工具集 |
| Mira ID (MID) | Mira 官方实例可选身份来源；第一方终端复用现行开放平台合同 |
| 标准 MCP | 消费端工具发现、调用、结果与适用的认证协议；不引入专用客户端传输协议 |

沿用已经验证的 Go 官方 MCP SDK、MCP Streamable HTTP、HTTPS/WSS 443、TLS/mTLS、本地 stdio 与既有 Caddy 入口。2026-12-14 维护者确认：Server 正式发布采用 CI 构建 OCI 镜像、GHCR 分发、Docker Compose 主动拉取固定 digest 并启动；原生 Go Server 运行能力保留，Device 继续原生安装和系统常驻。现有 systemd 路径是迁移及回滚基线，不改变传输、身份与授权合同。具体交付与验收由 [REL-012](https://github.com/uichat-mira/cloudpiercer/issues/6) 负责。当前运行与验收证据以 [REL-010 集成记录](mid-integration.md) 为准，不以本产品决策文档替代运行状态。

身份与产品授权体验参考观澜和狐邮已有实现，而不是另建账号系统。Mira 官方实例接入 [Mira ID 开放平台 V1](https://github.com/uichat-mira/cloud-auth/blob/dev/docs/open-platform-protocol-v1.md)；具体实现时先核对 MID 和参考应用的现行代码。MID 证明外部身份；穿云负责自身登录态、业务授权、PAT 生命周期、设备归属及资源路由。不能将登录等同于设备访问权。PAT 签发和消费不依赖身份提供方；上游普通会话失效或服务撤权不等于穿云本地 PAT 撤权。Mira 终端复用既有服务发现和实例级凭据，标准 MCP 适配尽量薄。第三方客户端的标准 MCP OAuth、发现及授权兼容性需要验证，不能假定 MID 的第一方应用合同直接满足所有客户端。

独立自托管仍不强制依赖 Mira 官方云；保留独立可信身份机制的边界，不因此再建设一套完整账号平台。具体实现与验收证据见 [REL-010 集成记录](mid-integration.md)。不同部署实例、消费者、设备和凭据必须可区分；官方 hosted 模式认证失败不得静默降级为 standalone。

## 5. 并发与隔离语义

**设备共享，授权独立，会话隔离，请求并发。**

- 一台设备不因某个智能体连接而被独占；独立消费者的连接、请求 ID、取消、进度与结果正确关联，断开一个消费者不能无故影响其他消费者。
- 每次调用必须解析到一个明确的授权设备；不得依赖跨客户端共享的全局当前设备，不得在设备离线时静默改派到另一台设备。显式设备选择优先；具体 MCP 参数/资源/端点形态留给实现合同决定。
- 优先复用设备上常驻的 DC Provider，避免为每个消费者启动一份 Node/DC。MCP 会话隔离不等于底层 OS 进程、终端、搜索任务或资源句柄隔离；需验证 DC 真实行为，设计明确的资源归属及授权，不能假定共享 Provider 天然安全。
- 请求并发有界，超载及离线明确失败；重连、Provider 重启及凭据撤销正确失效，不自动重放结果不确定的有副作用调用。
- 保持 DC 上游工具 schema 与行为，穿云只承担必要的设备路由、会话关联与执行授权，不代替智能体思考。
- 2026-12-15 维护者决定：治理层忠实兑现用户明确授予的能力，不自行增加业务判断、命令内容审查或行为审批。经证据确认不符合原则且不承担有效授权或必要系统保护的穿云旧逻辑直接退役，不保留兼容双轨；身份、资源归属、撤权、OS 权限及必要系统保护不降级。原生环境和资源约束须有明确依据。上游限制不能自动成为二期合同；一期暂不修改 DC 上游。具体审查证据见 [执行边界审查](execution-boundary.md)。
- 2026-12-14 维护者决定：DC v0.3.5 的 24 项非上报工具均可由设备所有者显式授权；本地统计、调用历史及配置能力保留，不接入官方反馈工具，关闭上游商业遥测。设备自身的工具及路径授权不自动扩大。
- 2026-12-18 维护者决定：账号归属模式下，已有及新签发的 OAuth 和个人令牌共享本账号当前全部已绑定设备。配对后自动加入，移除后立即退出，重新配对仅使用当前有效的设备凭据。各客户端的令牌、到期、撤销及会话句柄仍独立。静态配置的实例沿用明确的设备范围。

## 6. 社区复用与技术纪律

**好代码不问出处、不看名声，以实际质量和许可证为准。能直接集成或合法复用就复用。** 不追求原创率；在 Node 实现中发现成熟算法或结构，可以移植到 Go，避免机械翻译或扩大产品边界。复用时核查具体版本的许可证，保留必要的版权声明、许可文本与来源；未授权代码不得复制分发。

本轮社区调查已读取以下四个 MIT 项目的 README、许可证及部分关键源码（未实际运行或比较性能）：

| 参考项目 | 重点 |
| --- | --- |
| [SelfHostDesktopMCP](https://github.com/andyching168/SelfHostDesktopMCP) | [gateway/server.js](https://github.com/andyching168/SelfHostDesktopMCP/blob/main/gateway/server.js)、[agent/agent.js](https://github.com/andyching168/SelfHostDesktopMCP/blob/main/agent/agent.js)：多设备注册、请求映射、明确路由、工具目录、设备配对和生命周期。整体产品形态优先参考。 |
| [Desktop Relay](https://github.com/HashemKhalifa/desktop-relay) | [src/session.ts](https://github.com/HashemKhalifa/desktop-relay/blob/main/src/session.ts)、[src/upstream.ts](https://github.com/HashemKhalifa/desktop-relay/blob/main/src/upstream.ts)：独立下游 MCP 会话、共享上游 DC、取消和进度、Provider 世代与重启。优先参考会话实现。 |
| [Private Desktop MCP](https://github.com/KFCheems/private-desktop-mcp) | [core/mcp-hub.mjs](https://github.com/KFCheems/private-desktop-mcp/blob/main/core/mcp-hub.mjs)：常驻 WSS 请求复用、manifest 缓存、流式与取消。只取性能和可靠性经验，不引入自研操作工具及额外 transport 模式。 |
| [Better Remote Commander](https://github.com/shahidx0x/better-remote-commander) | 设备配对、撤销、常驻安装、OAuth 体验；不跟随其工具及插件扩张。 |

DC 官方 [本地 MCP](https://github.com/wonderwhy-er/DesktopCommanderMCP) 可直接集成，官方 [Remote Desktop Commander](https://github.com/desktop-commander/remote-desktop-commander) 仓库仅公开文档和分发清单，商业服务实现不是开源代码。参考其用户旅程，不假定获得服务端源码授权。此前研究的无明确许可证 tunnel 不作为可复制代码来源。AMC 未能获取仓库正文，不作为已验证的实现依据。

优先演进已验证的 Go 注册表、心跳、重连、工作流 nonce 和有界并发。独立工作流连接与常驻 WSS 多路复用的性能取舍必须实测，尚未决定重构。除上述已确认的 Server 容器化交付外，没有实证需求，不引入 Redis、MQTT、微服务、额外数据库或新的应用运行时；持久化按真实授权和设备生命周期需求选型。

## 7. 产品化验收方向

以下是已定范围的验收方向，不是已完成结果，也不是新增功能清单：

- 一个 Server、至少两台真实设备、至少两种独立消费者，覆盖四种并发组合；明确证明结果归属、目标正确、授权拒绝及断开互不干扰。
- ChatGPT、Mira 手机端及桌面 Codex 分别完成实际认证、发现与调用；验证 MID 权限和第三方 MCP 兼容边界。
- DC 真实工具调用，设备安装/配对、常驻、重连、撤销及重启恢复；保留公网纵切回归。
- 测量 Go Server/Device 与 DC Provider 的资源占用、端到端延迟、并发和长连接稳定性；区分链路、Provider 与智能体耗时。不虚构性能目标或把社区宣传当作基准。
- 生产部署由 dev → prod 自动完成，按 REL-012 的 GHCR 镜像交付合同演进；遵循 [AGENTS.md](../AGENTS.md) 的双分支例外，不另建繁琐发布阶段。CI 绿灯不能替代产品验收。

本决策不授权建卡、实现、注册线上 MID 应用或晋级 prod。后续任务只围绕已冻结产品边界推进。具体接口、数据模型、设备安装形态、身份实现细节和性能指标由后续调查及任务合同决定。

## 二期合同草案

[原生 Go 操作层合同（REL-014，待审阅）](phase2-provider.md) 记录固定 DC 行为基准、测试证据、Device 本地 Provider 替换与回退条件。当前默认运行路径仍采用一期受管 DC。
