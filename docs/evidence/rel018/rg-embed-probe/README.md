# REL-018 · 单文件嵌入原版 ripgrep 的验证样机

2026-12-15 维护者明确批准将原版 rg 嵌入 Go 可执行文件。单文件发行不要求单进程；终端无需预装 Node/npm/DC/rg。不改变一期默认 Device，也不引入新的业务治理层。本目录为隔离样机，尚未替换原生 Provider 的搜索入口。

资产来自固定 DC v0.3.5 源码提交 d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b 的 package-lock.json：@vscode/ripgrep 1.18.0、rg 15.0.0。assets.json 固定各平台 tarball URL 和 SHA-512 SRI，run.py 校验后只提取 rg 文件，使用 go:embed 直接构建；不调用 PATH 上的 rg。样机运行时在私有临时目录释放二进制并用 exec.CommandContext 调用，正常退出回收目录。保留 MIT wrapper 和 ripgrep 15.0.0 上游许可；正式发行前还须核对完整随包第三方许可。

在装有 Go 1.27.5、Python 3、curl 的开发机运行：

    python3 docs/evidence/rel018/rg-embed-probe/run.py

可指定 --target windows/amd64 或 --target linux/amd64；非本机目标仅交叉构建。--archive 可指定预先下载的固定 tarball，仍须校验。下载发生于构建阶段，不是用户设备安装或运行时依赖。

## 实测
- Mac ARM64：固定 tarball SRI 通过，rg SHA-256 6ef40346bf31fcce79d9614c7745c198542925a0c7d4911e1ffe794c53392ac1 与原 DC 安装文件一致。rg 15.0.0 rev 3a612f88b8。嵌入 4,528,512 B，完整样机 7,327,506 B。原生 .rgignore 排除 skip.txt；通过 Go os.Root 打开的文件作为 stdin 传给 rg，Unicode 正则对 UTF-8 和 UTF-16 LE BOM 的 U+0662 均匹配。
- Windows AMD64：同一锁文件资产 SRI 通过，rg SHA-256 f9dde63498b3193f098355dbec97af99dc4f6b8fa0df5ed04114a03012c042cb；Mac 交叉构建样机 8,494,080 B。尚非 Windows 实机证据。

## 进入生产搜索路径前的门槛
- 原有 os.Root 固定授权目录句柄。将已验证路径直接交给递归 rg 子进程并不等价于固定目录授权；路径可能被替换，原版 ignore 也可能读取祖先目录。样机的递归调用仅在合成目录中证明 rg 自身行为，不能据此声称真实授权安全。
- stdin 探针证明已打开文件的匹配可以复用原版引擎且不传宿主路径。仍需验证适合多文件的执行方案及完整 ignore/目录遍历语义，保留既有会话与磁盘分页，删除被替换的自研路径，不做静默 fallback。
- Android/Termux 不在 DC npm 可选平台资产中，不能将 Linux ARM64 直接视作 Android 二进制。需实机证明。
- 样机大小并不是完整二期 Device 包体。REL-018 未完成验收，不改 dev/prod。
