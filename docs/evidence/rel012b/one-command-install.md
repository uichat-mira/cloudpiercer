# REL-012-B · DC 版一键安装引导（2026-12-15）

[任务 #6](https://github.com/uichat-mira/cloudpiercer/issues/6) · [安装文档](../../device-install.md)

在 dev 基线 7620549efa7d099a57c2f2478cba7e80653265a8 上交付。保持一期 Node/DC Provider，复用原有 pair、prepare-dc、device-check、device-service，不修改二期 beta，不引入新常驻服务框架。

## 实际验证

- Mac ARM64，通过穿云执行，Go 1.27.5。go mod verify、go vet ./...、go test -race -count=1 ./... 退出 0。五平台 CGO_ENABLED=0 build 退出 0（除本机 darwin/arm64 外为交叉构建）。
- sh -n、node --check、node --test scripts/test-device-bootstrap.cjs 通过。三项测试覆盖五目标识别、排除非一期/草稿发行、缺包、非权威资产 URL、SHA-256 不一致。用本机 Node 20.16.0 执行 Unix 引导，明确要求 >=22.12 并退出 1。
- Mac 实际 Node 22.23.5/npm 10.9.9：构建本次 CLI，向 device-setup 提供隔离目录，选择只读写文件/搜索授权，实际 npm 安装 DC 0.3.5（629 packages），准备入口并 DEVICE_CHECK_OK，package-lock.json 存在。随后对故意不可用的 https://127.0.0.1:1 发起配对，明确 connection refused、退出 1，未留下配对目录。该实验未接触任何生产设备身份。
- 使用同一已准备的 DC 安装运行 TestNativeServiceLifecycle 和 TestManagedDCRegistry：真实 Mac LaunchAgent 安装、停止、启动、更新、卸载并保留配对密钥通过；真实 MCP SDK/mTLS/registry/DC 调用及隔离、重连通过。两项是独立的隔离验证，并非一键安装全流程配对验收。
- TestWebUIBrowser 使用真实 Chrome/Playwright，320、390、1280px 的下载页、管理和配对页面无横向溢出，原有配对确认、撤销测试通过。新增安装命令渲染和 GET/HEAD/POST 资产回归。
- 现有 npm 依赖产生弃用提示（上游固定 DC 的传递依赖）；未擅自升级或修改上游依赖。

## 仍待验证

截至本轮 gh release list 返回空列表；没有可以匿名下载的正式/候选包。本次实现不创建标签、不发布设备候选、不部署 prod。需在授权的候选发布后实际验证公网下载、完整短码配对和设备上线；Windows PowerShell 和 Linux 安装完整用户旅程尚待各平台实机证据。Windows/Linux 构建不等价于实际安装。Node.js/npm 仍是一期明确前置条件，不静默安装或修改用户的全局 Node 环境。CI 增加引导合同测试和脚本语法检查，不代表未执行 job 已通过。

