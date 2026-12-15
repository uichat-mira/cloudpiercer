# REL-015 · 原生路径与授权复验（2026-12-15）

合同：[REL-015](https://github.com/uichat-mira/cloudpiercer/issues/9)，[二期基准](../rel014/README.md)，[公共差分](../rel031/README.md)。固定上游 [DC v0.3.5 / d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b](https://github.com/wonderwhy-er/DesktopCommanderMCP/tree/d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b)，[MIT 许可](../rel016/LICENSE)。不承担 DC 尚未解决的缺陷；本轮只修已复现的 Go 移植差异。

## 实际证据

通过穿云 pilot 操作 Mac Darwin arm64，Go 1.27.5、Node 26.13.1，独立工作区。起点远端 beta d7227565a97774614385811cbb454501d54180e3，Mac 本地等价 Git tree cebda91fb03fb029f04f5a5ee7fe249076aa2c24（本地提交 9ac1ea22167b2e637712b8c26123d81028aeec52）。

- 原版 runner 五模块：test-allowed-directories.js、test-allowed-directories-symlink.js、test-symlink-security.js、test-home-directory.js、test-temp-dir.js，5 passed / 0 failed / 0 skipped checks。独立 HOME、关闭遥测、局部无服务 flag URL。[原版实跑](macos-upstream.log)。
- 既有 Go 路径、grant、文件/编辑/搜索共享接口测试实际通过。原版允许用已授权目录的 link spelling 和真实路径访问，而 Go 丢失 Unix 配置别名；新增 TestConfiguredUnixRootAlias 修复前明确失败（[复现](macos-before.log)）。
- LoadWithRoots 保留经过校验的配置名称，localfs.New 检查 alias 与 pinned handle 是同一对象，再绑定同一 handle。原有 Load（一期默认路径）仍规范化目录；不放宽 grant、不改 DC。复验原名称、真实路径、相对路径读、新建和事后 retarget 不扩大授权。
- TestUnixLinkEscape 取上游链接逃逸场景：绝对/相对外链、遍历、写入外部、凭据目录的配置别名均拒绝，外部原件不变。[两项新测试及既有相关测试](macos-target.log)。
- 全仓 go mod verify、go vet ./...、go test -race -count=1 ./...、CGO_ENABLED=0 go build ./cmd/cloudpiercer、REL-031 实时差分均实际退出 0。[完整回归](macos-verification.log)。日志中仅替换宿主 HOME 前缀；不把 opt-in 一期 E2E 或跨平台测试宣称通过。

## 未完成的行为与环境

- **历史兼容差异（后续修复见下节）**：上游 test-symlink-security.js 的内部绝对链接与内部 dangling link 校验通过；Go os.Root 明确不跟随绝对符号链接，即使目标在授权根内。临时 Go overlay 在 TestUnixLinkEscape 加入根内绝对文件链接读取断言，真实返回 unsupported operation，退出 1（[证据](macos-absolute-link-gap.log)）。未把失败断言改为通过标准。内部绝对 dangling link 的实际写行为未验，不从 validatePath 的绿灯推断写语义。此差异不适用上游未解决问题的豁免，仍需验证兼容方案，同时保留绑定对象及 TOCTOU 边界。未采用不受 Root 约束的路径重开、未新造通用解析器。
- 既有相对链接和已配置的根别名可用，Go 的文件授权始终来自真实显式 grant；原版 unrestricted root、空 allowedDirectories 的语义不替换穿云既定保护路径/显式授权合同；原版 HOME 测试不证明 Go 支持任意宿主 HOME。
- 首轮 Windows 环境历史记录（后续已解决，见下节）：设备通过穿云在线，Node 22.23.3 和 Git 可用；Go 不在 PATH，检查常见路径未发现。独立 E:\tomz\cloudpiercer-rel015-beta 目录尝试克隆当前 beta，GitHub:443 连接失败，未下载/安装 Go，未修改系统环境。没有实际工作机 Go 测试结果。
- 为消除 Windows 编译即通过的误判，现有 beta CI 新增 Windows 原生 filesystem/grant 测试 job，仍仅 dev 发布、prod 部署。其实际失败见下节；托管 Windows 不等于 Tomz 的 Windows 真机。Termux 离线，本轮未测。

## 复跑入口

```sh
# 原版在固定、干净且已构建的独立 checkout 运行
env DESKTOP_COMMANDER_DISABLE_TELEMETRY=1 DC_FLAG_URL=http://127.0.0.1:9/ node test/run-all-tests.js --no-build --out /tmp/rel015-results test-allowed-directories.js test-allowed-directories-symlink.js test-symlink-security.js test-home-directory.js test-temp-dir.js
# Go 仓库根
go test -race -count=1 -v -run '^(TestConfiguredUnixRootAlias|TestUnixLinkEscape|TestPortableGrantBoundaries|TestPortableGrantRoundTrip|TestPrepare)$' ./internal/localfs/dcgrant
go test -count=1 -v ./internal/localfs/... ./internal/dc
```

证据仅支持本轮修复与已执行的测试层次。REL-015 未最终验收或关闭，未操作生产。

## Windows 工作机实际复验（环境续接）

通过穿云 windows 连接 PC-20260104NIFC：官方 Go 1.27.5 windows/amd64 MSI 按 go.dev 发布元数据校验 SHA-256 `aa4ca18ae9a33bf7b2ef598cd761df627b8b20f1eca38b9e45ea57e65fd3d164` 后系统级安装，MSI 退出 0，机器 PATH 已包含 Go。既有 CP 进程仍继承旧 PATH，且隔离环境无 LOCALAPPDATA；本次在测试子进程追加 Go bin 并指定独立 GOCACHE，未重启服务或修改授权。Git 克隆 beta 精确提交 `065495292fd215d089b37fd4b0dcb2a5e279dc46`，依赖下载及 go mod verify 成功。

[Windows 真机路径日志](windows-path-tests.log)：TestRoots、TestPrepare、TestCheckedDirectory、TestValidateTargetsKeepsConfiguredNames、TestPortableGrantBoundaries、TestWindowsGrantPaths、TestAuthorizedJunction、TestWindowsJunctionBoundaries 八个顶层测试均通过，退出 0。不是全仓 Windows 测试通过。

[此前 beta Windows CI](https://github.com/uichat-mira/cloudpiercer/actions/runs/49440840747/job/152189574802) 实际失败：文件写入、编辑等出现 Invalid access to memory location，并发追加结果不完整；继续按 REL-016/017/020 对应合同处理，不归因于环境。修正此前新增 Windows job 未纳入 Mira Gate 的遗漏；beta 要求该 job success，其他分支要求 skipped。链接差异的后续处理见下节，不以此前结果宣称 REL-015 最终验收。

## 根内链接兼容修复

固定上游 `src/tools/filesystem.ts` 的 resolveRealPath/resolveEntryPath 明确支持内部链接及 dangling target。移植其目标语义：请求仍由既有 grant 选定 os.Root，使用 Root.Lstat/Readlink 解析链接组件，绝对目标只映射到同一已授权根的已知名称；不通过不受约束的宿主路径重开文件。保留原版 40 链接限制，先处理真实链接再处理链接目标内的 ..，新建目标解析既有父目录，Move/CreateNew 保留最后一个 entry。跨根链接、挂载和硬链接边界不改变。当前授权根内部普通绝对/相对链接不再因 os.Root 原生限制而失败。

[修复前](macos-links-before.log)：新增 TestUnixLinksWithinGrant 失败；[修复后](macos-links-after.log)：内部绝对/相对文件链接、目录链接、链接链条与 ..、dangling target 写入、编辑保留链接、循环以及原有外部链接拒绝均通过。[Mac 全仓回归](macos-links-full.log)：go mod verify、vet、race、CGO_ENABLED=0 build、Windows dcgrant 测试交叉构建、REL-031 四项实时对照均退出 0。Windows 新增根内 junction 用例的真实执行另记；非验收或生产操作。

## 根内链接修复后的 Windows 真机复验

穿云连接 PC-20260104NIFC，Windows amd64，Go 1.27.5，检出 `e576f09fb0ba09bdb497d26651a2aefc3d463820`。与 Mac 实测 Git tree 一致。九个顶层路径/授权测试全部通过，含新增 TestWindowsLinksWithinGrant（真实 NTFS junction 指向授权根内目录，读取、元数据、新建目录及新建文件），外链拒绝与凭据保护继续通过。[原始测试日志](windows-links-final.log)，退出 0。REL-015 的目标路径复验完成；不宣称 Windows 全量文件写入、编辑或跨设备端到端验收完成。原生 Windows 全仓的既有写入/编辑失败仍归后续 REL-016/017/020 合同，CI 不隐藏失败。当前会话未执行 Issue 关闭或生产发布。
