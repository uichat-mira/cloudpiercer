# REL-016 首个切片 · 本地目录与 stat 元数据

对应 [#10](https://github.com/uichat-mira/cloudpiercer/issues/10) 和[二期合同](../../phase2-provider.md)。穿云起点为 `9cfdb07ae61a52931bcdfc964861d208f2ee5bd6`。代码和本记录同一提交。仅在临时目录调用 [dcgrant.Grant 的三个方法](../../../internal/localfs/dcgrant/directory.go)。每次按工具名核对 Tools，再由 REL-015 的 Files 选择已验证的 os.Root。没有接入 Server、Device 或 MCP。

## 源码及复现

Desktop Commander 0.3.5，固定提交 [d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b](https://github.com/wonderwhy-er/DesktopCommanderMCP/tree/d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b)。[原版 MIT 许可](LICENSE) 与该提交逐字节相同。版权归 2024–2025 Eduard Ruzga and Desktop Commander Contributors。

移植来源为 `src/tools/filesystem.ts` 的 createDirectory、listDirectory、getFileInfo，`src/handlers/filesystem-handlers.ts` 的三个同名 handler 和 formatValue。参数参考 `src/tools/schemas.ts` 及 [REL-014 发现记录](../rel014/catalog.json)。对照 `test/test-directory-creation.js`、`test/test-list-directory-entries.js`、`test/test-file-info-folder.js` 的普通目录与文件断言。使用本地 handler 复现，未运行包含链接切换或启动 stdio 服务的全套原脚本。

2026-12-13 在 Debian 13.7 linux/amd64 云容器执行，Go 1.27.5，Node 24.22.3，npm 11.19.1。下列命令从仓库根运行。只有重采上游结果需要 Node。原版的 HOME、配置、工作区均隔离，明确只授权合成工作区，关闭遥测，使用内联空 flag 数据，未授予 Node 子进程权限。

```bash
set -eu
run=$(mktemp -d)
git init -q "$run/dc"
git -C "$run/dc" fetch --depth=1 https://github.com/wonderwhy-er/DesktopCommanderMCP.git d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b
git -C "$run/dc" checkout -q --detach FETCH_HEAD
(cd "$run/dc" && npm ci --cache "$run/cache" --ignore-scripts --no-audit --no-fund && ./node_modules/.bin/tsc -p tsconfig.json)
cmp "$run/dc/LICENSE" docs/evidence/rel016/LICENSE
bash docs/evidence/rel016/oracle.sh "$run/dc" > "$run/linux.jsonl"
```

[本次 14 条原版记录](linux.jsonl) 只将错误里的临时根替换为 `<WORK>`。Linux [TestDirectoryOracle](../../../internal/localfs/dcgrant/oracle_linux_test.go) 直接回放该文件，14/14 通过。原版每条只有一个 text 内容，12 次成功未带 isError，两次错误为 true。

| 调用 | 实测结果及比较方法 |
| --- | --- |
| create_directory ×3 | 缺失父目录与重复创建成功，响应逐字相同。碰到同名文件，原版 EEXIST 对应 Go fs.ErrExist |
| list_directory ×8 | 默认 2，显式 1、1.5、3、0、−1，以及单文件和缺失路径。逐字相同，包括空文本、顺序、类型标记和 `[NOT_FOUND]` |
| get_file_info ×3 | somedir 与 icons.png 两个目录都是八行，按新临时目录的实际大小、创建时间替换这两项后全文相同。缺失目标的 ENOENT 对应 fs.ErrNotExist |

## Go 验证

```bash
tests='Test(CreateDirectory|ListDirectory|GetFileInfo|Directory)'
go test -count=1 -v -run "$tests" ./internal/localfs/...
go test -race -count=1 -run "$tests" ./internal/localfs/...
go vet ./...
go mod verify
CGO_ENABLED=0 go build -o /tmp/rel016-cloudpiercer ./cmd/cloudpiercer
```

先写用例时三个方法尚不存在，定向测试编译失败。补充预算断言后发现第一行被多计一个分隔符，修正后 9 组测试及 race 均通过，vet、模块校验及 Linux 构建通过。另测普通非授权临时目录、缺少对应工具授权、取消、关闭、并发、普通文件 stat、子目录截断及部分结果。未运行全仓 race 或实机链路。

另以 `CGO_ENABLED=0 GOOS=<os> GOARCH=<arch> go build ./internal/localfs/...` 交叉编译，darwin/arm64、windows/amd64、android/arm64 均通过。仅证明编译，未在 macOS、Windows 或 Android Termux 实机执行。

## 本切片的边界

- 新目录请求 0700。创建和元数据失败返回去路径的 Go 错误，不复制原版的绝对路径或协议包装。列举时授权根内的缺失与访问拒绝保留文本标记。特殊对象、无效输入和未知 I/O 错误不返回伪成功。
- 子目录按上游只展示排序后的前 100 项，根层不做该截断。此次另设每次深度 64、累计扫描 16384 项（含隐藏项）、文本 1 MiB 的本地预算。超限整次报错，不代表协议帧上限有变动。取消在调用前、读批次与遍历时检查，不保证撤销已发生的目录创建。
- 普通文件沿用原版 stat 回退的 `fileType: text`，不代表探测过内容。只取基础字段，未读正文、计算行数或判断二进制及专用格式。Linux 用已有 x/sys 的 O_PATH 与同一描述符上的 statx，文件系统不提供时间时输出 null，statx 失败返回错误。Linux 元数据不支持末组件是符号链接的请求。
- 沿用 REL-015 的根与平台限制。未测试链接、挂载、特殊文件、真实 OS 拒绝、极端规模或底层调用中途取消。未实现或验证其他 REL-016 操作、协议、UI、生产运行时和远程调用。
[普通文件后续批次](files.md)
