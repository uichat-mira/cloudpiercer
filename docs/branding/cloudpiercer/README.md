# 穿云 · Cloudpiercer 品牌物料

2026-12-11，维护者确认归档。设计主题：THE PIERCE。以云层的几何负空间及斜向穿透轨迹表达跨网络触及计算的能力。适用于穿云自身，不替代 Mira ID 品牌。

## 资产清单

| 文件 | 用途 |
| --- | --- |
| [cloudpiercer-icon.svg](../../../internal/webui/assets/cloudpiercer-icon.svg) | 512×512 矢量应用图标母版 |
| [cloudpiercer-icon-512.png](../../../internal/webui/assets/cloudpiercer-icon-512.png) | Mira ID 应用图标及常规位图 |
| [cloudpiercer-icon-32.png](../../../internal/webui/assets/cloudpiercer-icon-32.png) | 浏览器小图标 |
| cloudpiercer-mark-white.svg | 深色背景单色图腾 |
| cloudpiercer-mark-navy.svg | 浅色背景单色图腾 |
| cloudpiercer-identity.svg | 品牌展示板、字标组合与缩放参考 |
| cloudpiercer-identity.png | 品牌展示板位图预览 |

以 SVG 为几何母版。仓库 PNG 由同一母版经 Chrome 无界面渲染导出（32px 为缩放版），与设计阶段的位图编码可能不同。保持图形比例及负空间，勿拉伸、加光效或重绘。主图标午夜蓝场色为 #192B48 / #101C30 / #090F1E，银白图形为 #F5F8FF / #BACBE2 / #7891B5；单色版使用 #151F32 或 #FFFFFF。展示板文案及字号是应用参考，不构成新增产品功能或强制 UI 色板。

## Mira ID 接入

后续官方部署接入时，以本目录中的 512×512 PNG 作为应用品牌图标；建议由穿云自身同源 HTTPS 静态路径（例如 /brand/cloudpiercer/icon-v1.png）公开提供，manifest 顶层 iconUrl 指向该完整 HTTPS URL。响应应为 200 image/png，无重定向、无凭据，且符合 MID 体积限制（当前 256 KiB）。纯图标更新可通过原实例可信重新登记刷新；按 [MID V1 协议 §3.3](https://github.com/uichat-mira/cloud-auth/blob/dev/docs/open-platform-protocol-v1.md) 执行，避免把品牌更新与授权变化混在一起。

REL-011 将三份正式图标迁至 Go 嵌入资产目录，仍为唯一母版及派生文件。公开同源图标路径为 /brand/cloudpiercer/icon-v1.png，manifest 声明 iconUrl。应用专属语义 Token 位于同目录 theme.css，以 THE PIERCE 品牌色为基础；参考狐邮和观澜的移动优先结构，不复制其品牌配色。
