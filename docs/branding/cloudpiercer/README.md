# 穿云 · Cloudpiercer 品牌物料

2026-12-15：采用维护者提供的 CloudPiercer Web 品牌物料 v1.0，黑底、白色 CP 字标、暖白电路云图形。原 SVG 母版及派生文件保留等比缩放，不加阴影或重绘。

- `internal/webui/assets/cloudpiercer-icon.svg`：主标 SVG 母版。
- `cloudpiercer-icon-512.png`：主标 PNG，保留 MID 公共图标路径 `/brand/cloudpiercer/icon-v1.png`（512×512、image/png、无凭据）。
- `cloudpiercer-icon-32.png`：小尺寸 CP 简化标，用于 Web 导航。
- `favicon.svg`、`favicon.ico`、`apple-touch-icon.png`：浏览器及移动端书签图标。
- `site.webmanifest`、`cloudpiercer-icon-192.png`：Web App 安装声明与 192px 图标，复用 512px 主标，独立窗口启动。
- `cloudpiercer-mark-dark.svg`、`cloudpiercer-mark-light.svg`：深浅底无外框标志，预留品牌组合使用。

主标建议 ≥64px，小尺寸使用简化标。色值：黑 `#080808`，白 `#FFFFFF`，深底电路 `#FEF5E7`，浅底电路 `#635A4C`。物料色不是 UI 主题；OD 的 theme.css 保持独立。浅底、单色及简化版是物料包补充方案。Web App 已配置 manifest 与 standalone 模式，不引入离线缓存。

来源：用户交付 cloudpiercer-web-kit(1).zip，SHA256 `317ad7a04f7271bdab828684d170ff4d9f7133665c62a262f6aec54e44fe0102`。此前 THE PIERCE 品牌设计板留作历史参考，不再是当前应用图标母版。MID 登记图标 URL 不变；生产更新后是否需要重新登记刷新，另行验证，不改 MID 授权。

此前公共页脚组织署名采用 Mira 官网 `uichat-mira-docs/public/mira-logo.png`（来源提交 `991c9887353bf52d73facb9f5dad0b1704de93c7`）的等比缩小版本 `internal/webui/assets/mira-organization.png`，保留原色。REL-034 将公共页脚收敛为 Developed by Tomz · Mira Organization，链接 GitHub Organization，不再渲染该图标；既有公开品牌资源路径保留。

下载页 Apple、Linux 单色 SVG 来自 Simple Icons v14.0.0（https://github.com/simple-icons/simple-icons/tree/14.0.0/icons），仅用于识别对应系统；相关品牌商标归各自权利人。
