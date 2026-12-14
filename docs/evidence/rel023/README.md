# REL-023 · 离线归档校验与回滚演练准备

[任务 #17](https://github.com/uichat-mira/cloudpiercer/issues/17) · [REL-012-B #6](https://github.com/uichat-mira/cloudpiercer/issues/6) · [二期合同](../../phase2-provider.md) · [测试代码](../../../scripts/test-offline-device-archives.py) · [原始结果](linux.log)

后续的 [Device 版本化离线准备工具与实测](versions.md) 使用独立 SemVer 候选标签。本文保留早期合成归档证据和真机清单，原 `device-<SHA>` 仅作历史定位与回滚。

**本次只验证合成归档。** 两份样本分别代表原生候选和前一版。损坏候选后，前一版五个归档可以单独重新核对，摘要保持不变。没有构建、解压、执行、安装或发布真实 Device，没有操作服务、凭据或设备。真实旧版可用性和实际回滚均待验，#17 未完成。

## 已实测

从仓库根目录运行，使用 Python 标准库即可。入口自行建立和清理私有临时目录，不读取用户提供的产物或真实配对目录，不需要联网、Go、Node、npm 或 DC。

```sh
python3 -I -S -B -Werror scripts/test-offline-device-archives.py -v
```

2026-12-14，Debian 13，Linux 6.18.64 x86_64，普通用户，Python 3.12.14，zlib 1.3.2。基线 `dfd8837b8e212016c8dfc981ba498b71f7b21fc6`，测试脚本的 Git blob 为 `ad935e81012d652aaaecc8bd69413a22eaa2b69f`。提交后可用 `git rev-parse HEAD:scripts/test-offline-device-archives.py` 复核。日志保存脚本 SHA-256、两侧模拟版本、完整模拟 revision、清单摘要、依赖声明和每个 ZIP 的文件名、字节数及 SHA-256。

| 目标标签 | 候选 ZIP 字节 | 前一版 ZIP 字节 |
|---|---:|---:|
| darwin-amd64 | 530 | 529 |
| darwin-arm64 | 530 | 529 |
| linux-amd64 | 529 | 528 |
| linux-arm64 | 529 | 528 |
| windows-amd64 | 539 | 538 |

这些数字只描述本次压缩的惰性文本，不能估算产品包体或证明目标平台兼容。**10 项测试通过**，其中包括以下检查。

- 两组各五个 ZIP、五个同名 `.sha256` 及一份本地测试清单。在相同环境独立生成第二套样本，清单和归档摘要可复现。只读校验前后对照文件摘要与修改时间。
- 逐项移走 11 个文件、添加多余文件、整套前一版缺失、前一版校验文件指错对象，均拒绝。首次测试遇到前一版目录缺失时直接抛出文件系统异常，已改为明确的归档集不可用错误并复验。
- 13 个重新计算外层校验和的坏 ZIP 仍被拒绝，覆盖损坏 ZIP、CRC 不符、平台和 revision 不符、额外或重复成员、逐项缺失、空内容、超限及模式错误。
- 测试把清单摘要预先留在两套目录之外的内存中。调换包和校验文件会与原清单冲突，连清单一并替换会与保留摘要冲突。另用重新计算摘要的反例验证清单结构、版本、角色、平台、长度、哈希与依赖声明。该摘要只模拟已核对的输入，无法证明发布者身份或 CI 来源。

## 归档约定与差异

只读参考 `dev` 的 [打包脚本](https://github.com/uichat-mira/cloudpiercer/blob/0b46d0eabcde1f2da8df957c8e0113895fcd9b02/scripts/package-device.py)、[资产核对脚本](https://github.com/uichat-mira/cloudpiercer/blob/0b46d0eabcde1f2da8df957c8e0113895fcd9b02/scripts/prepare-device-release.py)、[CI](https://github.com/uichat-mira/cloudpiercer/blob/0b46d0eabcde1f2da8df957c8e0113895fcd9b02/.github/workflows/ci.yml) 和[发行命名](https://github.com/uichat-mira/cloudpiercer/blob/0b46d0eabcde1f2da8df957c8e0113895fcd9b02/.github/workflows/device-release.yml)。日志另含静态对照，读取 Git 对象中的目标字面量，确认测试、打包脚本与 CI 的五项目标一致。未执行这些脚本或工作流。

- 沿用 `cloudpiercer-device-<os>-<arch>.zip`、两空格的 SHA-256 文件、固定时间戳、Deflate 和四项成员顺序。首项为 `cloudpiercer` 或 `cloudpiercer.exe`，其余为 `LICENSE`、`DEVICE.md` 和 `REVISION`。可执行位仅为 ZIP 内元数据，内容只有固定文本标记和模拟 revision，校验器不提取文件。
- `device-<40 位 SHA>` 的候选及前一版分别使用重复的 `c` 和 `b` 作为模拟值，不对应 Git 提交或发行标签。`fixture-manifest.json` 只服务本测试，不改变现有发行格式。测试上限为清单 16 KiB、ZIP 64 KiB、单成员 4 KiB 和校验文件 256 字节，不适用于真实包。
- 候选声明无额外安装或运行时依赖，申报 Node、npm、DC 或 rg 会被拒绝。前一版分别声明锁文件安装和预处理、Node ≥22.12 与固定 DC 0.3.5。**这里只核对声明。** 当前[常驻预检](https://github.com/uichat-mira/cloudpiercer/blob/0b46d0eabcde1f2da8df957c8e0113895fcd9b02/cmd/cloudpiercer/device_service.go#L173-L195)仍要求稳定的 Node 绝对路径和已准备的 DC。专项分支的 [REL-021](../rel021/README.md) 也只完成进程内验证。实际无外部运行时的安装路径尚未获证。

## 真机验收清单 · 全部待 Tomz 统一安排

沿用 [REL-012-B 安装和生命周期约定](https://github.com/uichat-mira/cloudpiercer/blob/0b46d0eabcde1f2da8df957c8e0113895fcd9b02/docs/device-install.md)。表中每个目标需独立记录结果。Windows arm64、Android 和其他目标不在本次五项矩阵内。历史一期实测不能替代本轮候选验收。

| 平台与架构 | 需准备和复验的差异 |
|---|---|
| macOS Intel、Apple Silicon | 各自匹配架构的干净系统、普通用户 GUI 登录会话、用户 LaunchAgent。检查签名与系统放行条件、私有目录权限、退出登录再登录后的恢复。 |
| Linux amd64、arm64 | 具备 systemd 用户管理器的普通账号。检查无用户管理器时明确失败、登录后恢复和停止后不自启。不得为通过测试修改宿主机 linger 策略。 |
| Windows amd64 | 普通用户交互登录和最低权限计划任务。检查私有目录继承 ACL、拒绝不安全的旧目录、单实例锁、文件占用时更新失败的恢复及登录后恢复。 |

- [ ] **两侧来源与前置**。为每个目标保留可独立取得的已验证一期归档、校验文件、对应锁文件及 Node/DC 恢复条件。候选和前一版分开记录版本、源码 SHA、可信构建记录、签名或校验来源、归档和程序摘要、字节数、架构与许可。复核真实候选仅一个 Go 主程序，核实运行时依赖和外部资产，特别是 rg。另核对真实发行 CI、模块校验、race、vet 与构建证据。本次没有执行这些发行步骤。
- [ ] **新装与授权**。单独使用无 Node/npm/DC、无额外搜索程序的干净环境，验证启动不需要临时下载或隐式回退。使用获准的隔离账号和配对流程，验证最小目录授权、工具发现、已验收工具实调及越权拒绝。配对和凭据目录须在授权工作区之外。记录脱敏结果，不记录令牌或私钥。
- [ ] **常驻与恢复**。核对用户级注册、关闭终端后继续工作、停止和再启动、离线重连、重启并按平台登录后的恢复。每次核验真实连接和获准调用，分别记录系统服务状态与工具就绪状态。
- [ ] **升级与真实回滚**。在独立升级环境先证明一期可用，再验证同一设备升级、正常回退、启动失败恢复以及服务启动后工具不可用时的回退。逐次比对实际运行版本、设备身份、授权范围和已撤销权限，检查旧会话失效。保留外部已验证旧包，防止只依赖托管目录内的备份。不得以还原旧授权状态代替程序回退，失败时停止推进并保存诊断。
- [ ] **卸载**。确认用户级注册、自动启动和托管程序目录移除，配对凭据和本地授权按合同保留。卸载与账号侧撤销分别取证。重新登录后确认不自行恢复。
- [ ] **记录与决策**。逐平台记录 OS 版本、登录条件、双方版本和摘要、依赖实测、每步预期与实测、失败点、回滚后复验和证据位置。[REL-022](https://github.com/uichat-mira/cloudpiercer/issues/16) 必保能力通过或逐项取得维护者例外批准后，默认切换、旧路径退役及生产晋级仍需另行授权。
