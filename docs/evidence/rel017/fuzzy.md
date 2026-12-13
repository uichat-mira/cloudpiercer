# REL-017 未命中时的只读建议

起点 `a69b0834699fb6cc8ae1168e00aa1679d0eec60f`，2026-12-13 Debian 13.7 linux/amd64，Go 1.27.5，Node 24.22.3。上游 [DC v0.3.5](https://github.com/wonderwhy-er/DesktopCommanderMCP/tree/d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b) 的 src/tools/fuzzySearchCore.ts 与 edit.ts，[MIT](../rel016/LICENSE)。未改一期入口。

[Grant.EditBlock](../../../internal/localfs/dcgrant/edit.go) 复用精确路径。仅零命中时，先中止暂存，再用同一快照、原始查询串生成建议。次数不符仍按精确路径拒绝。建议一律零替换，调用者须看 Replacements，不能把返回文本或高相似度当作写入成功。原 EditBlockExact 保留。

[实现](../../../internal/localfs/dcgrant/fuzzy.go) 按 JS UTF-16 单元计算 Levenshtein 距离，重叠二分选较近半段，同距向右，先缩左再缩右，仅接受距离下降。候选不保证唯一或全局最优。相似度为 1 减距离除以两串最大长度，原值 ≥ 0.7 才给差异提示，显示时四舍五入。原版的 69.565% 显示 70% 但仍低于阈值，本次保留该行为。

[实测日志节选](fuzzy.log) 记录两条原版建议与 8 条合成结果。两入口各回放原 ZIP 21 条，落盘字节全相同。line-endings 10 和 occurrences 6 的候选、0% 和 25% 及稳定文本与原件一致，仅展开文件名、省去耗时和本地日志。其余差异沿用[首批记录](README.md)。[合成样本](fuzzy.json) 用固定上游核心和差异函数生成，覆盖阈值两侧、舍入、非 BMP、组合字符、接近的两个候选、两端缩减和 CRLF。Go 按候选或差异、显示百分数、文件字节、身份、模式及修改时间检查。未另跑 Node 完整 handler 或 worker。

仅建议阶段另限输入文件 1 MiB、查询 4096 字节、累计 8,388,608 个距离矩阵单元，检查 context 取消，超限返回 ErrFileLimit，三种超限均已测。没有复刻上游 30 秒 worker。候选切断代理对时拒绝，差异标记按完整码点放置，可能与 JS 切开代理对不同。未测该切断分支、计算中途取消、其他平台或外部并发修改。

从仓库根复现。dc 指向首批说明中检出的固定源码。只采集合成样本需要 Node。

```bash
set -eu
run=$(mktemp -d)
cp "$dc/src/tools/fuzzySearchCore.ts" "$run/core.mts"
sed -n '/^function highlightDifferences(/,/^}/p' "$dc/src/tools/edit.ts" | sed '1s/^/export /' > "$run/diff.mts"
cp docs/evidence/rel017/fuzzy.mjs "$run/"
(cd "$run" && npm install --ignore-scripts --no-audit --no-fund fastest-levenshtein@1.0.16)
node "$run/fuzzy.mjs" > "$run/fuzzy.json"
cmp "$run/fuzzy.json" docs/evidence/rel017/fuzzy.json
go test -count=1 -v -run 'Test(EditFuzzy|EditExact|AtomicFailure)' ./internal/localfs/...
go test -count=1 -race ./internal/localfs/...
go vet ./...
CGO_ENABLED=0 go build -o "$run/cloudpiercer" ./cmd/cloudpiercer
```
