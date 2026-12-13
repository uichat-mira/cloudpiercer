# REL-018 · 本地搜索对照首批
本记录为 [REL-018 / #12](https://github.com/uichat-mira/cloudpiercer/issues/12) 的开发对照，不是 Go 功能交付或整卡验收。沿用 [REL-014 合同](../../phase2-provider.md) 的范围。只在合成目录调用原版 handler，不启动 MCP 服务，不接网关、真实设备、外部目录或生产。

- 上游 Desktop Commander 0.3.5，提交 `d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b`，MIT [原文](../rel016/LICENSE)；版权 2024–2025 Eduard Ruzga and Desktop Commander Contributors。参考原版 `test/test-search-hidden.js` 中普通文本的案例及 `test/test-search-outcome.js` 中的分页断言；只复用原版等待 helper，不运行整个测试文件。
- [环境](environment.txt)：Linux x86_64，Node 24.24.0，DC 实际选中的包内 ripgrep 15.0.0，非 PATH 的系统版本。
- [数据](linux.jsonl) 含一条合成目录、六条通过断言的常规搜索和一条空输入观察。原版可并行返回文件，文件间顺序和首次响应可能随调度改变；重新执行时比较命中文件、行号、计数、状态、分页契约，不直接比整份输出。已把临时工作根、会话 ID、显示耗时替成占位。
- 普通内容搜索默认跳过点文件与点目录；显式开启隐藏项会进入该点目录。在这批无 ignore 配置的合成库中，显式 `*.txt` 过滤匹配了直接位于根下的点文件，但没有因此进入点目录；不要把 `includeHidden: false` 简化成匹配后统一删掉带点结果。在穿云里目录授权仍由 REL-015 先行，不能从原版过滤行为推导出访问权限。
- 内容结果与上下文分开计数。三行样本只有一处命中，但带上下文时有三条展示。超过末页与完全没有命中可分别核对。空字符串直调原版 handler 在该合成样本被接受而不是参数错误；它只作为观察，不纳入首批 Go 正向契约，未推断对外接口规则。

## 重跑
在一次正常编译完的固定上游 checkout 上运行（安装、编译和许可确认方法见 [REL-016](../rel016/README.md)）。在仓库根为下列命令提供变量 `dc`，指向该 checkout 的绝对路径：

```bash
set -eu
run=$(mktemp -d)
mkdir -m 700 "$run/home" "$run/fixture"
rg=$(find "$dc/node_modules" -path '*/bin/rg' -type f -print -quit)
env -i PATH="$(dirname "$(command -v node)"):/usr/bin:/bin" HOME="$run/home" \
  USERPROFILE="$run/home" DESKTOP_COMMANDER_DISABLE_TELEMETRY=1 \
  'DC_FLAG_URL=data:application/json,%7B%7D' EXPECTED_RG="$rg" \
  timeout 25s node docs/evidence/rel018/local-oracle.mjs "$dc" "$run/fixture" > "$run/raw.log"
grep '^{' "$run/raw.log" > "$run/linux.jsonl"
```

本轮未验证 Go 迁移、取消/超时/并发、忽略文件规则、长行、跨平台分发；应当分别建立有界的正常行为用例。先以这份对照实现只读本地搜索；如果选 Go 标准库，不默认宣称其 glob 与 ripgrep 一致。若后续选择外置 ripgrep，需单独验证目标平台分发和路径授权，不能直接把宿主 PATH 打开的路径等同于穿云授权。
