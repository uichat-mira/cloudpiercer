# REL-011 · 穿云 Web 界面

REL-011-B 沿用 Go 单体、现有 MID PKCE 管理会话与独立部署管理认证。
普通用户从首页进入同一管理登录流程；已有本地管理会话时公共首页、下载、连接方法和私有化部署页展示真实登录态、我的设备与退出入口，管理请求仅校验穿云自身会话和资源归属。MID 仅在登录时验证身份；
保留既有会话到期上限，穿云不保存管理登录的 MID 凭据。本地退出独立执行，
不会撤销独立的 MID 服务授权或第三方客户端授权。Owner 保留独立身份，
工作台底部仅显示次级入口。第三方 OAuth 仅在实际 Broker 启用时展示。
客户端公开分发及单独发布授权见 [设备安装指南](device-install.md)。
公共首页和品牌资产不包含设备数据或秘密。设备页 /pair/verify 仅在原有管理鉴权后
读取绑定台账与实时已就绪连接；设备短码、指纹核对、配对批准和撤销继续调用原接口。
配对并非访问授权；原配置控制本地设备授权范围，Mira ID 管理账号授权。
本切片没有新增权限编辑、动态创建槽位或独立账号系统，也没有把历史 pilot
变为可撤销的归属设备。

参考狐邮的语义 Token 层和观澜的轻量响应式导航、卡片及账号入口。
穿云使用独立 THE PIERCE 色板与已批准图标（internal/webui/assets），不复制兄弟产品配色。
Go embed 同源提供样式和图标，manifest iconUrl 指向 512 PNG；无客户端框架或脚本。
原 Origin 校验、本地会话有效性、退役台账和无脚本 CSP 保留；仅允许同源样式与图片。

## 本地浏览器验证

默认 Go 测试覆盖授权边界、资产、真实绑定状态与撤销。
有 Node、Playwright 和 Chromium/Chrome 的开发机可执行（使用已有 Playwright，
不向 Go 服务增加运行时依赖）：

    CLOUDPIERCER_PLAYWRIGHT_MODULE=/absolute/path/to/playwright \
    CLOUDPIERCER_CHROME=/absolute/path/to/chrome \
    CLOUDPIERCER_BROWSER_EVIDENCE=/absolute/path/to/test-evidence \
      go test -count=1 -v ./cmd/cloudpiercer -run '^TestWebUIBrowser$'

该测试使用隔离的真实管理 HTTP handler、绑定文件及配对队列；检查匿名拒绝、
320/390/1280 CSS 像素宽度、同源样式及正式图标加载、浏览器原生表单批准与撤销。
截图仅为测试夹具，不是生产数据。生产 MID 登记、OAuth 实际登录、短票和真实
MCP 工具调用仍需 REL-010 纵切；不能将此浏览器测试当成生产验收。


## 实例管理（REL-011-A）

实例管理员与 MID 普通用户是两种独立身份。启用 HTTPS 代理并传入
`-owner-dir state/owner` 后，首页底部「实例管理」进入 `/owner`。
部署时建立仅服务账号可访问的 0700 私有目录，首次启动在其中生成
0600 的 `owner-bootstrap` 随机一次性初始化凭据。部署者通过自己的
可信服务器管理通道获取该凭据，在 HTTPS 初始化页面设置本地 admin
密码（至少 12 字节）。不提供公开默认口令，不输出初始化凭据到日志、
CI、URL 或聊天；初始化成功后凭据失效。密码使用独立随机盐和
PBKDF2-HMAC-SHA256 600000 轮派生，密码本身不落盘。管理员会话
仅存内存，8 小时到期，退出、改密和服务重启使相应旧会话失效。
实例级限速、精确 Origin、Secure/HttpOnly/SameSite=Strict cookie
及无脚本 CSP 约束管理入口；Owner cookie 不授予 MID 或 MCP 权限。

MID 模式下应用管理展示当前实例 APP_ID、Origin 及登记入口；
AppSecret 默认隐藏，查看或轮换需再次验证管理员密码。
登记凭据不是 OAuth client secret 或消费者令牌。轮换只更新本地登记
证明的秘密，不改变 APP_ID、manifest revision、原有设备绑定及服务
授权；实际应用登记或更新仍须在 MID 我的应用完成，页面不伪造登记状态。
独立部署没有 MID 登记物料。此切片不改变当前普通 MID 用户准入或
设备归属模型（REL-010 负责）。

既有生产部署通过 prepare-owner.py 将原登记秘密的原始内容移入
`state/owner/registration-secret`，根配置原文件名成为指向同一文件的
相对链接。重复部署与旧二进制回滚读取同一当前值，不从旧备份恢复已轮换
的秘密。迁移校验冲突与权限，登记内容不进入日志。正式生产晋级另行授权。

浏览器实测命令沿用上节环境变量，运行：

    go test -count=1 -v ./internal/owner -run '^TestOwnerBrowser$'

测试使用临时目录和本地自签名 HTTPS fixture，仅测试浏览器接受该测试证书；
验证真实初始化、登录、退出与 320/390/1280 布局，不接触真实 MID 或生产秘密。


## Hosted 产品旅程浏览器回归

沿用上述 Playwright、Chrome 与截图环境变量，运行：

    go test -count=1 -v ./cmd/cloudpiercer -run '^TestMIDWebUIBrowser$'

测试通过隔离的 HTTPS MID 协议 fixture 执行真实应用 PKCE、会话回查、
绑定台账、普通用户导航、空状态、错误短码、Owner 返回入口和退出。
覆盖两个隔离 subject，320/390/1280 CSS 像素以及深浅色。
上游账号身份和在线 transport 状态属于 fixture；生产 MID 用户与实际
设备在线状态仍须真实端到端验证，不可用截图替代。


## REL-011-B route and interaction refinement

The device workspace renders only the device list and its actions. Management
navigation uses server-side routes: /pair/verify for devices, /pair/connection
for MCP access, /pair/authorizations for third-party grants (when enabled),
and the public /download route for client installation. The original short-code
verification URI remains supported; its code query opens a dedicated review
page. Direct management links retain their destination through MID PKCE login.
Add-device, device revocation and grant details use native HTML popovers with
ordinary form submissions and no client framework or script CSP expansion.

## REL-025 / REL-026 — Unified authorization and product journeys

The account-owned broker supports OAuth and named PATs in one authorization
directory. Creation and replacement are synchronous, authenticated management
operations; neither starts another MID consent. PATs pin explicitly selected
owned device generations and have their own 7/30/90/365-day or permanent
lifecycle. Replacement commits the new digest and old-grant removal atomically.
The result is returned only on issuance; the list contains metadata, never
the token. The permanent duration is days=0 and a zero time in the management
projection, displayed as 永久有效.

PAT issuance uses the authenticated Cloudpiercer subject, independent of
how that subject logged in. Validation, expiry, rotation and revocation are
local; no MID Access/Refresh token, status credential, service revision,
network call or cache is needed. Local device ownership and pinned device
generations are enforced at invocation. MID login remains an identity
provider; standard delegated OAuth keeps its existing contract for now.
Standalone account integration is a separate identity work item.

Existing locally live legacy records migrate without network access, retaining
digest, pins and issued expiry. Locally expired, revoked or ambiguous
rotation records do not migrate. An upstream revocation that was never
observed is not a local PAT revocation under the new contract. The v2 snapshot
envelope prevents older binaries from silently deleting independent PATs.
A rollback target must understand v2 before production activation; never
restore a stale authorization snapshot after users have revoked tokens.

The current Web pages retain existing routes. Origin, authenticated management
session, device selection, one-time JSON copy, no-store and no-referrer are
retained. OpenDesign owns visual redesign; this change only removes redundant
PAT consent and adds the explicit permanent duration.

Browser evidence is produced by TestMIDWebUIBrowser, TestWebUIBrowser,
TestOwnerBrowser and TestBrokerBrowser. The hosted fixture uses real Go
handlers, durable grant and binding files, actual browser PKCE/consent,
a synthetic upstream MID, and fixture device readiness. It covers
320/390/1280 viewport widths, light/dark appearance, selection, actual
clipboard copying, PAT create/replace/revoke and account isolation.
PAT result screenshots mask the synthetic credential. Real MID SSO and
production client interoperability remain separate acceptance evidence.

### Public Web presentation (REL-026)

The public home, download, connection guide and self-hosting pages share
`pubnav` and `pubfooter` in `layout.html`, the public container and page-heading
styles in `theme.css`, and a single instance-aware login entry. The authenticated
console reuses its sidebar and mobile navigation. Static assets are embedded;
CSS and JS URLs are content-versioned. The public download page presents the
REL-023 native Device distribution plan, not a claim that the first release
exists. The exact ingress route migration and candidate smoke checks cover
the new public routes, settings, icons and versioned assets.

Local fixed-port preview scaffolding is kept outside the repository; opt-in
browser tests use ephemeral listeners and execute their assertions normally.

## REL-032 / REL-033

公共产品页复用已验证的本地会话呈现登录状态、账户设置和退出，不改变会话有效期或授权。登录时通过 MID OPS-063 的 application-session/profile 读取权威用户名并校验 subject，随既有本地会话缓存；不保留 MID access token，不显示 UUID。资料读取失败显式提示重试。MID 尚无独立昵称或头像数据。账户中心使用 MID /account。后台四页共享宽版容器，MCP 接入单页提供服务地址、OAuth 配置弹窗和既有令牌/关联服务管理入口。


### 真实 MID 跨仓验证（REL-032）

准备已构建 contracts、安装锁定依赖的 cloud-auth checkout（含 OPS-063），
指定 API 工作目录及 Node 24 的绝对路径，沿用上文 Chrome/Playwright 环境：

    CLOUDPIERCER_REAL_MID_API=/absolute/path/to/cloud-auth/apps/api \
    CLOUDPIERCER_REAL_MID_NODE=/absolute/path/to/node24 \
      go test -count=1 -v ./cmd/cloudpiercer -run '^TestRealMIDAccountProfile$'

此 opt-in 测试启动实际 MID Fastify 路由、SQLite、真实应用登记、OAuth PKCE
及资料 API；两个隔离测试账号经过真实授权与资料读取，在 1280/390 浏览器
视口验证四个公共入口、后台账号、账户管理链接及退出。使用生产同版本源码，
不接触生产账号、数据或凭据。不代表穿云生产部署或真实生产账号验收。
