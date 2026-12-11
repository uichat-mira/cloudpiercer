# REL-011 · 穿云 Web 界面

首个切片沿用 Go 单体、现有 MID PKCE 管理会话与独立部署管理认证。
公共首页和品牌资产不包含设备数据或秘密。设备页 /pair/verify 仅在原有管理鉴权后
读取绑定台账与实时已就绪连接；设备短码、指纹核对、配对批准和撤销继续调用原接口。
配对并非访问授权；原配置控制本地设备授权范围，Mira ID 管理账号授权。
本切片没有新增权限编辑、动态创建槽位或独立账号系统，也没有把历史 pilot
变为可撤销的归属设备。

参考狐邮的语义 Token 层和观澜的轻量响应式导航、卡片及账号入口。
穿云使用独立 THE PIERCE 色板与已批准图标（internal/webui/assets），不复制兄弟产品配色。
Go embed 同源提供样式和图标，manifest iconUrl 指向 512 PNG；无客户端框架或脚本。
原 Origin 校验、会话重验、退役台账和无脚本 CSP 保留；仅允许同源样式与图片。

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
