# REL-031 · DC / Go 共享差分入口

任务：[REL-031](https://github.com/uichat-mira/cloudpiercer/issues/25)；上游基准：[REL-014](../rel014/README.md)。固定 Desktop Commander v0.3.5，提交 `d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b`，[MIT 许可](../rel016/LICENSE)。本卡只交付测试入口，不修改原版 DC、不修改 Go Provider 产品实现，也不承担 DC 尚未修复的上游问题（维护者补充合同）。

## 两种执行方式

普通回归从仓库根运行：

```sh
go test -count=1 -v -run '^TestSharedDifferential$' ./internal/localprovider
```

使用冻结的既有 fixture，在 Go Provider 的真实 MCP SDK 内存传输上执行；不需要 Node、npm、DC 或远程设备。正常 beta CI 的 go test -race -count=1 ./... 包含该用例。

按需实时对照：在独立目录检出固定上游版本，保持 tracked source 干净，使用符合其 engines 的 Node 执行 npm ci --ignore-scripts --no-audit --no-fund 与 npm run build。不要使用日常已安装、已打补丁的 DC 或生产配置。

```sh
# DC_CHECKOUT: 固定提交的干净、已构建 checkout；NODE_BIN: 对应 Node 绝对路径
CP_DC_ORACLE=1 CP_DC_CHECKOUT="$DC_CHECKOUT" CP_DC_NODE="$NODE_BIN" \
  go test -count=1 -v -run '^TestSharedDifferential$' ./internal/localprovider
```

实时模式检查 Git HEAD、tracked diff、入口及 Node 可用性。原版通过官方 Go MCP SDK CommandTransport 启动其未修改的 stdio server；Go 仍通过实际本地 Provider MCP session。两者使用独立临时工作根、相同原始输入及断言，原版使用独立 HOME/临时目录、禁用遥测、局部无服务 flag URL。原版日志与返回结果保留于 verbose 日志。缺环境或错误上游版本时显式失败，不回退到快照冒充实跑。

## 首批共同场景

| 场景 | 原始资产 | 比较内容 |
| --- | --- | --- |
| file-page | [REL-016 read.jsonl](../rel016/read.jsonl) / mixed.txt, offset 2, length 2 | 完整分页文本、原始混合换行字节保持不变 |
| edit/exact | [REL-014 21 条编辑原件](../rel014/linux-edit-evidence.zip) 第 1 条 | 精准编辑完整预览、操作后文件原始字节 |
| edit/ambiguous-refusal | 同上第 13 条 | 次数不符提示、原始字节不变；原版此类拒绝是文本结果而非 MCP isError |
| search | [REL-018 linux.jsonl](../rel018/linux.jsonl) / content-default | 真实搜索开始和完成页、命中行、总量、分页与完成状态；默认隐藏项语义 |

搜索中原版可能先返回 RUNNING，Go 当前小样本可直接完成；等待完成页后比较实际结果，保持状态、计数和分页语义。仅消除搜索句柄、临时绝对根、运行耗时以及不稳定的跨文件枚举顺序；Go 本来使用相对路径及省略耗时。MCP SDK 的实现元数据不同，不属于工具正文对照，原始 JSON 仍可审阅。不把运行中的结果当作完成，也不弱化字节、错误或可观察状态断言。

后续模块按相同 sharedCases 与各自已有 Go 测试增加原版 fixture，不另外造测试框架。此入口只证明 T1/T2 代表性行为，既有模块完整性、真实 Device 接入、跨 OS/网络及压力/性能验收仍由原卡承担。

## 负向验证

独立临时 Go overlay 修改 file-page 的期望文本，保持仓库源码及 fixture 不变，执行 native/file-page 子测试：应出现 read_file page 的具体差异且退出非零。示例：

```sh
python3 - <<'PY'
import json, pathlib, tempfile
p = pathlib.Path("internal/localprovider/differential_test.go").resolve()
s = p.read_text()
needle = "row.Result.Content[0].Text)"
assert s.count(needle) == 1
d = pathlib.Path(tempfile.mkdtemp(prefix="cp-rel031-negative-"))
q = d / "differential_test.go"
q.write_text(s.replace(needle, 'row.Result.Content[0].Text + "WRONG_EXPECTATION")', 1))
overlay = d / "overlay.json"
overlay.write_text(json.dumps({"Replace": {str(p): str(q)}}))
print(overlay)
PY
# 使用上一步打印的 overlay 绝对路径
go test -overlay "$OVERLAY" -count=1 -v -run '^TestSharedDifferential$/^native$/^file-page$' ./internal/localprovider
```

对照 checkout 缺失、错误 commit、Node 缺失也必须失败。负向验证后原始源码回归应成功。

## 本轮实测记录

Mac Darwin arm64；Go 1.27.5；原版 Node 26.13.1；beta 原始代码基线 `91fc31d9d0a70270ef0ce43367615effb89e29cd`。通过实际穿云 pilot 连接操作，使用独立授权工作区。上游固定 checkout npm ci 与 npm run build 均退出 0。原版和 Go 的四项共同场景实际通过；首次运行发现测试使用 testing.T.Context 的进程在 cleanup 前被取消，修复测试生命周期后完整复跑退出 0。未修改产品或上游。临时 overlay、缺 checkout、错误 commit、缺 Node 分别返回非零；不改变原始用例。

- [实时对照日志](macos-live.log)（仅将宿主 HOME 前缀置换为占位，原始日志留在实验目录）。
- [差异负向日志](negative.log)。
- [环境负向日志](environment-negative.log)（同样替换宿主 HOME 前缀）。

[全仓 Mac 验证日志](macos-verification.log)：go mod verify、go vet ./...、go test -race -count=1 ./...、CGO_ENABLED=0 go build ./cmd/cloudpiercer 顺序执行，退出 0（构建产物位于独立实验目录）。负向测试后原始快速回归亦退出 0。

beta push 纳入已有 CI 的 check job，原有仅 dev 发布候选和仅 prod 部署的条件保持不变。实时 Node 对照为显式按需入口；不进入普通 Go CI 依赖。
