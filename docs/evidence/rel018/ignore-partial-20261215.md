# REL-018 · Ignore 与文件级部分失败（2026-12-15）

任务 #12；固定上游 DC v0.3.5 d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b。
候选 [f3aeb24](https://github.com/uichat-mira/cloudpiercer/commit/f3aeb24d746380adb3e2c9467593ab96ec96e1fc)，tree e7c9cbf70bbe1e7fbf2d7d77dd6fef8f4ae033b0。基于 8c0460b；本轮使用 Mac/Windows 原生 DC 远程入口（CP 直连工具未出现在本线程）。

## 实现及验证

- 在现有授权根句柄内加载 .git/info/exclude、.gitignore、.ignore、.rgignore，按 ripgrep 的类别与目录优先级匹配；祖先规则、显式正/负 glob、非 Git 目录、显式文件及被排除目录的遍历按实测处理。复用既有 doublestar v4，不增加生产依赖。保留既有文件身份检查与授权范围。
- go-git v5.19.1 gitignore 源码已调查：使用 filepath.Match，Windows 转义语义和 globstar 实现存在兼容风险，未引入。新增八组公共 SDK 夹具，对照真实 DC；花括号探针初次发现原版忽略匹配支持 brace alternatives，修正实现及期望至真实上游结果，保留严格断言。
- 内容搜索中单个文件读取失败时继续扫描后续文件并保留首个错误；结果存储写入失败、取消和结果上限仍立即终止。普通用户真实 chmod 0 探针：两端均返回 a.txt/c.txt；原版权限警告与 Go partial 警告文字不同，但均明确可能不完整。既有未授权路径与取消断言保留。
- [Mac 日志](ignore-partial-macos.log)：Go 1.27.5 darwin/arm64；mod verify、全仓 vet/race/CGO_ENABLED=0 build 均通过。公共差分、REL-018 内容、文件名、生命周期、规模、八组 ignore 和 Unix 部分失败的真实原版/Go SDK 差分全部通过；日志尾部最终标记 REL018_MAC_VALIDATION_OK。
- [Windows 日志摘录](ignore-partial-windows.log)：精确候选及树，Go 1.27.5 windows/amd64；mod verify、vet、四包回归、八组原生 SDK ignore 验证通过，命令退出 0。Windows Node oracle 未运行。
- [候选 CI](https://github.com/uichat-mira/cloudpiercer/actions/runs/49477169572) success。

## 仍未完成的整卡验收

此轮覆盖仓库内规则和普通文件读取失败，不声称完整 ripgrep 等价。授权根之外的祖先/全局 ignore、嵌套 Git worktree 指针、畸形 ignore 文件和所有 glob 边缘未完成验证；目录读取错误仍需继续遍历语义。超长行 skippedLines、正则/编码差异、精确文件名默认超时及提前结束专项、真实高命中率峰值 RSS/磁盘占用、异常退出残留/磁盘满仍需验证。未改变生产分支、Device 分发或任务卡状态。
