# REL-023 · Device 候选准备、原包晋级与回滚核对

[任务 #17 的版本规则](https://github.com/uichat-mira/cloudpiercer/issues/17) · [REL-012-B #6](https://github.com/uichat-mira/cloudpiercer/issues/6) · [离线入口](../../../scripts/prepare-device-release-offline.py) · [回归](../../../scripts/test-prepare-device-release-offline.py) · [实测日志](prepare-linux.log)

本入口只在本地准备文件。`plan` 计算下一候选，`candidate` 固定一整批，`promote` 按外部验收记录原样复制已验 ZIP，`verify` 只读核对，`rollback` 另存可复核的旧包。**不会构建或运行 Device、解包、创建 Git 标签、上传、安装或更改默认实现。** 文中的版本名是规则示例和合成测试值。当前未获 REL-022/023 正式验收。

## 输入与信任边界

1. 沿用 [REL-012 的 prepare-device-release.py](https://github.com/uichat-mira/cloudpiercer/blob/0b46d0eabcde1f2da8df957c8e0113895fcd9b02/scripts/prepare-device-release.py#L21-L65) 产出的平铺目录。它在一期分支依赖 GitHub CLI，专项分支没有这个文件。离线入口从它的**输出**开始，保留既有脚本、[打包格式](https://github.com/uichat-mira/cloudpiercer/blob/0b46d0eabcde1f2da8df957c8e0113895fcd9b02/scripts/package-device.py)和[发行流程](https://github.com/uichat-mira/cloudpiercer/blob/0b46d0eabcde1f2da8df957c8e0113895fcd9b02/.github/workflows/device-release.yml)。准备真实输入时，须另核对仓库、同一次 dev push 的完整提交、成功 CI 和 Mira Gate、每个目标与归档摘要的对应关系。不要从历史发行包重新命名生成候选。
2. `source` 中只放五个 `cloudpiercer-device-<平台>-<架构>.zip` 及各自的 `.sha256`。矩阵固定为 darwin/amd64、darwin/arm64、linux/amd64、linux/arm64、windows/amd64。校验行是小写摘要、两个空格、ZIP 文件名和 LF。逐包核对四个固定成员、顺序、压缩方式、时间戳、模式、CRC 和 `REVISION` 中的完整 40 位小写提交号。旧格式不内嵌 Device 版本或 ABI，文件名和校验行不能独立证明架构、CI 来源或依赖情况。
3. `store` 是预先创建、私有、与输入分开的专用目录。保留每个版本的完整子目录，旧 `device-<SHA>` 包另存。初次演练用空目录。用于正式准备前须与可信历史逐项核对，隔离不同演练的历史。离线工具不知道远端标签或已删除的历史，发行前还要独立核对远端冲突。不得以重建空目录重用已占用的版本。
4. `--pin` 必须是从独立可信记录取得的 64 位小写 SHA-256。每个命令需要的对象见下文。仅重算待验目录内的摘要无法证明来源。工具不验证签发者身份、不判断报告内容或授予发布权限。

## 先计划，再固定候选

从仓库根目录调用，使用 Python 标准库。下面假定已设置 `source`、`store` 和 `revision`，并以第一组候选为例。`plan` 只向标准输出写规范 JSON，末尾 LF 参与摘要。先核对其版本、提交和五份数据与独立记录相符，再从受信渠道取得 `plan_pin`。不要把计划文件写到输入或版本目录内。

```sh
tool=scripts/prepare-device-release-offline.py
work=$(mktemp -d)
python3 -I -S -B "$tool" plan --source "$source" --store "$store" --revision "$revision" > "$work/plan.json"
sha256sum "$work/plan.json"
```

```sh
rc=device-v0.1.0-rc.1
python3 -I -S -B "$tool" candidate --source "$source" --store "$store" --revision "$revision" --tag "$rc" --pin "$plan_pin"
python3 -I -S -B "$tool" verify --source "$store/$rc" --tag "$rc" --pin "$plan_pin"
```

`candidate` 重新计算同一计划。版本或字节有任何变化都需要重新核对。输出为 `$store/$rc/` 中的 5 个 ZIP、5 个同名校验文件、`SHA256SUMS` 与 `manifest.json`。例如 `cloudpiercer-device-v0.1.0-rc.1-linux-arm64.zip`。清单按平台、架构固定排序，记录仓库、标签、完整源码提交、上次正式版本号、变更类别、每包名称、字节数及摘要。`manifest.json` 与计划逐字节一致。保留原计划摘要，供后续复核。

同目标下一个候选递增为 `-rc.2`。序号从 1 开始，不补断号，不接受前导零、额外后缀、日期或 SHA 充当新版本。首次目标固定为 `device-v0.1.0`。以后以本地最高正式版本目录为基线，`plan` 和 `candidate` 必须传相同选项。

| `--change` | 下一目标及附加输入 |
|---|---|
| `initial`（默认） | 仅限尚无正式版本的第一组 |
| `fix` | 兼容修复升补丁号 |
| `feature` | 兼容新增升次版本，补丁归零 |
| `breaking` | 0.x 升次版本，1.x 起升主版本。必须分别给 `--migration` 和 `--compatibility`，只写可公开的迁移说明与兼容范围 |
| `stable` | 仅从 0.x 进入 1.0.0 候选。要求 `--stability-sha256` 指向另行确认的稳定契约决定，工具只能检查摘要格式 |

## 同批晋级与历史恢复

`promote` 要求外部评审文件，`review_pin` 固定这份文件的原始字节。顶层 JSON 对象只能有 `REL-022` 与 `REL-023` 两个键，值各自是包含下列五个字段的对象。必须由实际验收方提供，准备工具不生成验收决定。

| 字段 | 每份决定的要求 |
|---|---|
| `tag`、`revision`、`manifest_sha256` | 两方均指向指定的同一 RC、完整提交与候选清单摘要 |
| `result` | 仅接受 `passed`。缺项、待验、失效的基线及未落实的例外均不能在此放行 |
| `evidence_sha256` | 对应验收证据的独立摘要。材料、适用平台、批准者及例外由维护者复核 |

```sh
python3 -I -S -B "$tool" promote --store "$store" --tag "$rc" --review "$review" --pin "$review_pin"
```

工具从候选名去掉 RC 后缀，重读候选并另建正式版本号目录。始终复制同一 ZIP 字节，只改变外部版本化文件名和校验行中的文件名。新清单增加候选名、候选清单摘要和评审文件摘要。`verify` 可在不持有原 RC 目录时，用现有 ZIP 重建原候选清单，复核来源。`promote` 只生成离线目录。真实候选发布、正式发行、生产晋级和切换仍需单独授权。

已知可用的旧包可以单独核对和恢复，无需当前候选完好。`known_tag` 是原始 `device-<40 位 SHA>` 或原 SemVer 标签。历史 SHA 包的 `known_pin` 来自原先独立保存的五行校验文件按上述矩阵顺序拼接后的 SHA-256。SemVer 包使用独立保存的 `manifest.json` 摘要。先确认该批确实可用，再指定独立的已存在父目录 `recovery`。恢复目标须不存在并保留原标签名。

```sh
python3 -I -S -B "$tool" verify --source "$saved" --tag "$known_tag" --pin "$known_pin"
python3 -I -S -B "$tool" rollback --source "$saved" --tag "$known_tag" --pin "$known_pin" --output "$recovery/$known_tag"
python3 -I -S -B "$tool" verify --source "$recovery/$known_tag" --tag "$known_tag" --pin "$known_pin"
```

- 输入限普通单链接文件。ZIP 和主成员各不超过 128 MiB，其余成员各 1 MiB，清单和评审文件各 64 KiB。上限是本地准备策略，未基于真实包体定标。
- 输出按目录和文件独占创建。候选与晋级共用 `.preparing` 目录锁。普通失败仅清理由本次创建的文件，清单最后写入。正常退出 0，拒绝返回 2。只在专用工作区使用，不与外部写入者共用。没有断电事务保证。异常中断若遗留锁或不完整目录，停止写入并核实占用者、原始摘要及历史，保留现场，不覆盖重试。
- 回滚只恢复原名归档和校验资料，不安装程序、不还原账号、授权或凭据。工具本身的回退可撤销本次独立提交，已准备的目录和独立历史应另行保留。

## 实测和未测

2026-12-14 UTC，Debian 13，Linux 6.18.64 x86_64，UID 1000。基线 [`08be8394a6a134b21d79eb8739323ee761bb7f72`](https://github.com/uichat-mira/cloudpiercer/commit/08be8394a6a134b21d79eb8739323ee761bb7f72)。[源码及摘要](prepare-linux.log#L1-L22)中的 HEAD 为提交前基线，受测 `scripts` 树 `03182d82dcfe87cbebbb391ab83449f0568f83fc` 可用 `git rev-parse HEAD:scripts` 复核。复用 [878b6fc 的惰性样本生成器](../../../scripts/test-offline-device-archives.py)，其内容未改。原先的 `fixture-manifest.json` 只供历史测试，不进入本入口。

```sh
python3 -I -S -B -Werror scripts/test-prepare-device-release-offline.py -v
```

- [Python 3.12.14 / zlib 1.3.2](prepare-linux.log#L31-L97) 和 [Python 3.13.5 / zlib 1.3.1](prepare-linux.log#L98-L148) 各通过 14 项。测试使用隔离临时目录和空环境。经真实命令行验证批次、版本、源提交、文件字节、校验、评审绑定、回滚与双写竞争。另直接验证写入器在最后一包变动时清除前四对输出。覆盖断号、RC 10 到 11、错误版本、缺失或多余文件、损坏 ZIP、CRC、不同提交、同提交换包、旧决定失效和目标已存在。
- [原始记录](prepare-linux.log#L77-L97)中 `rc.1` 和 `rc.2` 分别使用 40 个 `c` 和 `d` 模拟提交。`rc.2` 与其晋级目录五包摘要逐项相同，清单摘要随名称和来源信息改变。损坏当前候选后，用 40 个 `b` 模拟的旧包仍恢复为原名十个文件。两套 Python 的上述结果相同。**评审、提交与 ZIP 内程序全是合成数据。**
- [REL-012 输出交接原始命令](prepare-rel012.log)在已具备一期 Git 对象的本地仓库执行。复跑时先设 `py=$(command -v python3)` 和 `work=$(mktemp -d)`。固定脚本摘要、用合成查询响应和惰性文件替代 GitHub 下载，禁止该进程联网或派生进程。实际调用一期 `prepare` 检查并复制十个文件。新 CLI 接收其输出，五个包另经 `sha256sum -c` 通过。未运行 `package-device.py` 的构建函数或真实 CI。
- [开发期失败与修正](prepare-development.log)记录两个中间版本。先修正已有空目录误报清单缺失的问题，再补齐独立目录复核时对原候选摘要的重建校验。
- 本次只验证离线 Python 工具。没运行 Go race/vet/build、发行 CI、真实二进制架构与依赖检查、签名、公网下载、各平台安装/常驻/升级/卸载、真实配对、工具调用或设备回滚。继续按[既有真机清单](README.md)核对一期可恢复性、无 Node/npm/DC 及外部搜索依赖的真实交付条件、设备身份与已撤销权限。[REL-022](https://github.com/uichat-mira/cloudpiercer/issues/16) 仍待正式验收或逐项维护者裁决。未改动默认路径、工作流或运行时。
