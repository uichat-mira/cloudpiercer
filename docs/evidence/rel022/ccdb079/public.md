# REL-022 · 双物理设备公网实测

2026-12-16，时间为 UTC+8。使用原有穿云 HTTPS 入口、两台独立 Native 设备和两个独立 OAuth 客户端。未换 Server、未更改既有客户端权限。两端使用 ccdb0797c81c5538a8f3160bef48977cdb53e869 的 [同批产物](https://github.com/uichat-mira/cloudpiercer/actions/runs/49725413691)。

| 设备 | 系统及服务 | Native ZIP SHA-256 |
| --- | --- | --- |
| 0 | macOS arm64 LaunchAgent | 494131f7c48f4688fd8fd38d19a9374e99a2ca706bfba8ede9ee7672a290d43c |
| 1 | Windows x64 Task Scheduler，交互桌面 | 116fc5825ccb76cefca2c93761bd119c631340cce37e02224f6393d15660c197 |

## 复测与判定

1. 两台机器各用独立私有安装目录执行 cloudpiercer login -dir <绝对路径>，各自授予临时目录，关闭主机执行。各创建同名 proof.txt，内容分别为 MAC-022-ccdb079 和 WINDOWS-022-ccdb079。分别在 Mira ID 下核对指纹并批准。通过 status 和服务端 list_devices 双向核验。原 ChatGPT 授权仍只显示旧设备，对新设备的发现请求被拒绝。
2. Mac 上客户端 0 使用 @modelcontextprotocol/sdk 1.32.2 的 StreamableHTTPClientTransport，客户端 1 直接使用 Node 22.23.2 fetch 实现 Streamable HTTP 协议 2025-11-25。两个原生客户端分别注册、PKCE S256 授权、各自仅选择新设备。依次 initialize、tools/list、list_devices 和 list_device_tools。各见两台设备，每台 12 项工具，无 start_process。临时回调页首版因浏览器空闲预连接阻塞，改用并发处理，并在三条闲置连接同时存在时验证三次 HTTP 200。
3. 1:1 并发读文件和按标记搜索；N:1 并发分页和创建第二个搜索。跨客户端读页或停止被拒绝。原消费者可读到 proof.txt，停止后另一消费者仍可分页。1:N 双设备读取、N:N 两消费者 × 两设备读取三批。逐次断言只包含目标标记。日志的交集是客户端调用区间，不能推断底层执行时长。
4. Mac 使用测试 CLI restart。重连后旧搜索句柄因世代变化被拒绝，两个消费者仍能分别正确读取。两台机器都拒绝访问授权目录上级的合成文件。客户端 0 在 read_file 开始 20 ms 后用 AbortController 取消，客户端 1 的并发读及客户端 0 下一次读成功。该观察证明客户端取消和相互隔离；后端取消与不重放另见 [传输与 SDK 回归](tests.log)，未将一次客户端取消推断为底层已中止。
5. 依次撤销客户端 1 和 0。每次对原令牌请求 tools/list 均得到 HTTP 401；第一次撤销后，客户端 0 仍可读两台设备。两份本地临时令牌已删除。

## Windows 运行异常

测试任务首次于 13:59:59 调度，14:05:07 仍有连接心跳。14:07 左右设备发现返回离线，任务 Ready、LastTaskResult 0，CLI 显示 not running locally。用户确认未手动停止。未发现对应应用崩溃，任务历史未开启。任务未设置执行时限，无电池停机条件。返回码 0 不能说明结束原因。

只启动该测试任务后，14:07:28 的新进程恢复公网连接，随后完成上述测试。保留首次失败记录及恢复后的 [原始输出](public.log)。一次恢复不足以判定持续运行可靠性。
