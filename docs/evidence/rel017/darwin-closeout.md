# REL-017 · Darwin 原生编辑元数据收尾（2026-12-15）

[任务 #11](https://github.com/uichat-mira/cloudpiercer/issues/11)，固定 DC v0.3.5 d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b。继承 [MCP 模糊建议接通](2026-12-15.md) 和 [原始 Go 距离库](library-20261215.md)。本轮仅整改上一轮已定位的 macOS 普通文件编辑；代码候选 [fc66b90](https://github.com/uichat-mira/cloudpiercer/commit/fc66b90fd195a6029b8160d25ae1a7251dc22f0d)，tree 5b94d74a04f18874613e0fc051e7372660a33e29。

## 取舍与实现

- 独立 Mac 生态探针通过原始 `github.com/ebitengine/purego v0.11.3`（Apache-2.0，[LICENSE](purego.LICENSE)）调用 [Apple fcopyfile](https://developer.apple.com/library/archive/documentation/System/Conceptual/ManPages_iPhoneOS/man3/fcopyfile.3.html)，实测两个 O_WRONLY 描述符、COPYFILE_METADATA=7 保留 0644、ACL 和用户 xattr。不引入 CGO、外部命令或另一套编辑器；此依赖仅 Darwin 产品源码使用。符号按需加载，失败直接返回；通过线程内 __error 获取实际 errno。
- 删除旧仅 0600 的 Darwin 分支，复用原有同父目录暂存、写入、sync、rename 提交与授权路径；源句柄保持到元数据复制完成，在提交前关闭。COPYFILE_METADATA 不复制原始内容。原生调用失败即清理暂存，不继续发布。比较源 stat 模式、owner/group、ctime、flags、链接数，并确认暂存模式与 owner/group；不宣称任意特殊文件或所有系统专属扩展属性都能完全等价。已有 UpdateRegular 非编辑语义不改。把剩余 Windows 专用函数归入 Windows 文件，删除 editmode_other.go。
- 原来通用测试中的 0664/0700 必须拒绝的断言，按实际平台行为分流：Darwin 改为成功且原权限/ACL/xattr/owner/group 保留，Linux 旧拒绝断言原样保留到 Linux 专用测试；其他错误/失败断言未删除。新增真实 invalid fd 的 native failure 断言，macOS 26.6（25G72，实机 sw_vers）返回 EINVAL（其他实现可能 EBADF），同时验证未写入/原件身份字节不变且无暂存残留。

## 实测

- [Mac 日志](darwin-closeout.log)：macOS 26.6（25G72），Go 1.27.5 Darwin arm64，初次回归复现 0600 编辑丢 ACL、0640/0644/0755 错误拒绝；改后 0600/0640/0644/0664/0700/0755 六种模式带真实 ACL 和 xattr 均通过，拒绝和建议不改变原件，成功后 mode、owner/group、ACL、测试扩展属性保持，mtime 更新，字节正确；真实 fcopyfile 失败保护原件测试通过。全仓模块校验、vet、race、CGO_ENABLED=0 darwin arm64/amd64 构建及真实 DC stdio / Go SDK 14 个对照场景（含新增普通 0644）命令链退出 0。Mac 测试工作树随后提交 8bc8cb0d9fc01380ada005b707c9b21996e40ab3，tree 与远端候选完全一致；日志开始的 HEAD 为未提交基线。AMD64 为交叉构建而非真机。
- [Windows 真机摘录](darwin-windows-regression.log)：精确候选 fc66b90，Go 1.27.5 amd64，模块校验、vet、localfs/dcgrant/localprovider/dc 四包及 CGO_ENABLED=0 build 均退出 0；此前 1026 组距离、13 个共享场景和编辑原件仍通过。真实 DC 的 Windows Node oracle 本轮未执行。原始日志在工作机 rel017-darwin-windows.log。
- [候选 CI](https://github.com/uichat-mira/cloudpiercer/actions/runs/49465412743) 保存时 Beta Windows native filesystem=success；Go verification=in_progress；不以尚未完成的 job 声称通过。

## 边界

前两轮明确复现的 Mac 普通权限和长文本建议缺陷均已整改；REL-017 本地编辑施工已有验收证据。Linux 现有权限白名单（0600/0640/0644）和 ACL/xattr 限制未改，仍拒绝 0664/0700，本轮没有宣称 Linux 普通文件元数据策略全等价；平台差异需后续 REL-020 核实。Termux 离线、真实 Device/网络验收仍属原后续任务。未修改 dev/prod、生产、Server/MID/授权协议；未自作主张关闭 Issue。
