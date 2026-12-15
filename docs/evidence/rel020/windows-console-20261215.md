# REL-020 · Windows stdio 控制台隔离和编码对照

基于 beta 71c58a1947eaf28f9dcf3e80c84ab3483499697a。CI 49527438004 四个必需 job 全部成功（publish skipped）。

## 问题与实现

在 Windows 10 build 19043 amd64、Go 1.27.5、Node 22.23.3、管理员 token 实机上，以固定上游 DC v0.3.5 d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b 的 terminal-manager.ts / utils/shell.ts 实际源代码为依据，比较其 Node spawn (windowsHide:true, redirected stdio, CMD verbatim) 和独立 UTF-8 解码原语。不是完整上游工具套件。

初次对照，PowerShell 默认代码页936、显式 UTF-8 输出均一致；CMD 在 Node 为936、Go 为65001。Go HideWindow 只隐藏窗口；libuv windowsHide 对重定向 stdio 设置 CREATE_NO_WINDOW，不附着调用者控制台。修复仅在普通 Windows stdio launchShell 添加 CREATE_NO_WINDOW，ConPTY 不变。不强制切换代码页、不猜测编码、不重写命令。

参考 libuv 源码与文档：https://docs.libuv.org/en/v1.x/process.html ，Go syscall 实现：https://go.dev/src/syscall/exec_windows.go 。

## 验证

- Windows 隔离工作树 E:\tomz\cloudpiercer-rel020-console-local：74a0423 + 已验证的 71c58a1 代码补丁 + 本次精确补丁。CP_DC_ORACLE=1、CP_DC_NODE=实际 Node 路径，go test -count=1 -v -timeout=90s ./internal/localprocess，13 个顶层用例全部 PASS，17.500s。日志 E:\tomz\rel020-console-final.log。
- 新 opt-in TestWindowsLegacyEncodingDifferential：默认 PowerShell cp936，两边 stdout/stderr 的中文均产生相同四个 U+FFFD；显式 cp65001，两边完整输出晨光；CMD 默认 cp936，两边同样的本地化代码页输出及 ASCII 标记。三组均比较全部非空行（仅去除 CRLF 差别及流间顺序）与真实退出码7；三组 PASS 5.40s。原始编码损失属于上游同样存在的限制，非此次移植新增。
- 原12项 Windows stdio/ConPTY 测试仍通过；连续三次交互、Unicode key、停止、退出后回读及失败路径不变。
- Mac 上 Windows amd64 test 交叉构建及 vet 通过。新用例默认跳过 Node oracle，需显式 CP_DC_ORACLE=1，未声称默认 CI 执行它。

## 剩余

Windows 固定上游完整源码 clone 网络重置，浅拉取持续未完成；已停止本轮相关测试进程，未更改运行中 DC。未完成上游工具级 Windows 全量脚本差分。管理员 token 不是普通用户证据；此前 runas 被现有 DC 拒绝，未绕过。旧 PS5.1 ConPTY ReadLine 中文限制仍保留，不修改用户命令。未关闭 020，未改 dev/prod。
