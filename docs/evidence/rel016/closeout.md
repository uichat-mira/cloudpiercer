# REL-016 · 文件与目录收口

2026-12-15，维护者授权生态实验后按零新增生产依赖收口。代码候选 [2b30f42](https://github.com/uichat-mira/cloudpiercer/commit/2b30f425a205f149d8eab710478eff21cab127bc)；固定 DC v0.3.5 `d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b`，[许可证](LICENSE)。[既有 12 项原版文件模块与移动差异](move-and-final-baseline.md)、[Windows 文件替换实测](2026-12-15.md)仍为证据，不作为新代码分支。

## 取舍

通过 CP pilot 与 windows 独立实验，固定 `otiai10/copy v1.14.1`（MIT）、`go-billy/v6 v6.0.0-beta.1`（Apache-2.0）。前者 Root.FS 模式在两台设备失败、目标路径链接可写到夹具根之外、失败留部分复制；后者能使用 os.Root 但不解决根内绝对目录链接。普通路径复制不是其安全漏洞，只是不符合现有句柄模型。保留 Go 原生 Rename 与 os.CopyFS 遍历思路、DC src/utils/rename.ts 暂存发布流程。不引入这些库；go.mod/go.sum 无变化。原始生态探针及日志保留独立 cloudpiercer-ecosystem-rel016 工作区，不进入生产源码。

## 实现与删除

- 以 Roots.Move 替换旧 MoveRegular，原生同卷 rename 支持文件、目录、链接 entry；不同根使用现有 Unix renameat / Windows handle rename。仅遇真实 EXDEV/ERROR_NOT_SAME_DEVICE 时复制到目标卷独占暂存目录，保留链接不跟随、文件字节、权限模式和访问/修改时间，成功发布后删除源。失败清理暂存；发布后若源删除失败明确报告部分结果。跨卷不是原子事务；不承诺外部程序并发改写源树时完整快照或所有平台专属 ACL/扩展属性等价。
- 删除 MCP 首根相对路径及额外 no-replace 限制和全局 moveGuard；实际 grant 仍校验两端。使用原生替换语义，原有六条 move fixture 直接验收，授权拒绝保留。旧测试的“必须拒绝合法目录/覆盖/跨授权根”不是 DC 合同，替换成有效行为与边界断言，而非跳过。
- 显式字节模式：read_file/write_file 参数 `encoding: "base64"`，写 content 为标准 padded Base64，完整替换且不支持 append；读为单文本 JSON `{"encoding":"base64","data":"...","size":4}`。原文本默认和原版目录快照不变。已有 1 MiB raw 上限、严格格式与权限检查，实测 0 字节、二进制、1 MiB、超限/非法/越界且原件不变。普通 MCP handler 的请求限制和现行 transport.MaxFrameSize (4 MiB) 未更改；未把本地 SDK 测试冒充真实 Device/网络帧验收。

## 证据

- [Mac 最终日志](macos-closeout.log)：Go 1.27.5 darwin/arm64，本地 983b2fa997d6253839896c9957ac9bc4622abca6 的产品代码 blob 与远端候选相同；差异为历史证据和 Windows 专用夹具父目录。全仓模块校验、vet、race、CGO_ENABLED=0 build、REL-031 原版/Go 4 项实时对照退出 0。独立 APFS/HFS+ 测试卷，真实 EXDEV，文件与目录、相对/悬空链接保留、访问与修改时间、源删除、不可读文件失败清理、发布失败清理均通过；磁盘镜像已卸载。Unix 同卷 link entry 测试及 byte SDK 已在前一轮同产品候选通过。
- [Windows 最终日志](windows-closeout.log)：精确远端提交 2b30f42，Go 1.27.5 windows/amd64，真实 C/E 两卷测试通过（文件与目录、原件删除、两个时间戳）；同卷跨根 junction 保留，锁定文件失败清理，六条 move oracle、跨授权根、覆盖、byte SDK 均通过。localfs、dcgrant、localprovider、dc 四包全部通过，vet/build 退出 0。第一次 junction 失败为 fixture 的 sub 目录未创建，补齐夹具后原断言通过。Windows 跨卷 junction 未单独实测，不能宣称已验收。
- [候选 CI](https://github.com/uichat-mira/cloudpiercer/actions/runs/49457685329)：Go verification、Beta Windows native filesystem、Mira Gate success，发布 skipped。CI 的实际第二磁盘测试按需，前述真机已实际执行。

REL-016 本地七工具施工收口；Termux 离线，Windows 全仓 Server/MID 的其他私有状态权限问题仍不属于本卡。正式 Device 接入、远程传输、实机全平台综合验收由 REL-021/022/023 承担；不宣称二期整体可发布。未改 dev/prod、生产、授权协议及上游。
