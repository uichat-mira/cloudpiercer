// REL-014: source-level inventory, not a test runner or a pass report.
// Run against the fixed upstream Git object; TypeScript is DC's existing dev dependency.
import {execFileSync} from 'node:child_process';
import {createRequire} from 'node:module';
import {resolve, basename} from 'node:path';
import {createHash} from 'node:crypto';

const COMMIT = 'd8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b';
const [source, builtCheckout] = process.argv.slice(2).map(x => resolve(x));
if (!source || !builtCheckout) throw new Error('usage: node inventory.mjs <DC git repository> <DC checkout with npm ci>');
const require = createRequire(resolve(builtCheckout, 'package.json'));
const ts = require('typescript');
const git = (...args) => execFileSync('git', ['-C', source, ...args], {maxBuffer: 32 * 1024 * 1024});
const resolved = git('rev-parse', COMMIT + '^{commit}').toString().trim();
if (resolved !== COMMIT) throw new Error('incorrect upstream object');
const entries = git('ls-tree', '-r', '-z', COMMIT, 'test').toString().split('\0').filter(Boolean).map(row => {
  const [metadata, path] = row.split('\t');
  const [mode, type, blob] = metadata.split(' ');
  if (type !== 'blob') throw new Error('unexpected tree entry ' + path);
  return {path, blob, mode};
});
const code = /\.(?:js|mjs|cjs|ts)$/;
const known = {
  'test/test-edit-block-line-endings.js': ['REL-017', 'ordinary LF/CRLF/CR/mixed and exact edit; 12 upstream calls in historical replay; Mac original suite rerun', '../rel014/linux-edit-evidence.zip; ../rel017/README.md; internal/localfs/dcgrant/edit_test.go; macos-edit.log'],
  'test/test-edit-block-occurrences.js': ['REL-017', 'occurrence count, deletion, missing match and invalid empty search; 7 historical upstream calls; Mac original suite rerun', '../rel017/README.md; internal/localfs/dcgrant/edit_test.go; macos-edit.log'],
  'test/test-edit-block-overlapping-matches.js': ['REL-017', 'non-overlapping count and failed edit leaves bytes unchanged; 2 historical upstream calls; Mac original suite rerun', '../rel017/README.md; internal/localfs/dcgrant/edit_test.go; macos-edit.log'],
  'test/test-read-multiple-files.js': ['REL-016', 'mixed text/image/PDF and partial errors: reuse text and ordinary bytes, not PDF/image specialized response; inspect each mixed subcase', '../rel016/files.md; internal/localfs/dcgrant/files_test.go'],
  'test/test-read-file-line-breaks.js': ['REL-016', 'ordinary text line breaks; related DC fixture and Go replay, not full original suite evidence', '../rel016/files.md; internal/localfs/dcgrant/files_test.go'],
  'test/test-read-file-large-offsets.js': ['REL-016', 'large-offset and tail read; related fixture, not full original suite evidence', '../rel016/files.md; internal/localfs/dcgrant/files_test.go'],
  'test/test-write-file-line-count.js': ['REL-016', 'write/append and line counts; related 10-record oracle, not full original suite evidence', '../rel016/files.md; internal/localfs/dcgrant/files_test.go'],
  'test/test-move-file.js': ['REL-016', 'rename/move and resulting file state; related 6-record oracle, not full original suite evidence', '../rel016/files.md; internal/localfs/dcgrant/files_test.go'],
  'test/test-search-hidden.js': ['REL-018', 'ordinary text hidden file and directory filtering; subset replay', '../rel018/README.md; internal/localfs/dcgrant/search_text_test.go'],
  'test/test-search-outcome.js': ['REL-018', 'result count, pagination and lifecycle; subset replay, internal versus public result must be separated', '../rel018/README.md; internal/localfs/dcgrant/search_sessions_test.go'],
  'test/test-search-code-edge-cases.js': ['REL-018', 'empty, long lines, special characters, binary and concurrent search; remaining source assertions need targeted replay', '../rel018/README.md; internal/localfs/dcgrant/search_text_test.go'],
  'test/test-search-long-lines.js': ['REL-018', 'long-line boundary and resource behavior; inspect actual assertion mapping before claiming coverage', '../rel018/README.md'],
  'test/test-search-stopped-not-failed.js': ['REL-018', 'stop versus failure semantics; inspect actual assertion mapping before claiming coverage', '../rel018/README.md; internal/localfs/dcgrant/search_active_test.go'],
  'test/test-process-exit.js': ['REL-019', 'exit, continuation, late output; prior static comparison and Go partial fixture, original suite not yet rerun', '../rel019/unix.md; internal/outputlog/record_test.go'],
  'test/test-process-pagination.js': ['REL-019', 'absolute/tail/continuing cursor and exit; prior synthetic Go assertions, not whole process tool', '../rel019/README.md; internal/outputlog/cursor_test.go'],
  'test/test-process-wait-config.js': ['REL-019', 'wait ceiling and timeout without killing writer; prior static comparison, test public timeout behavior when integrated', '../rel019/unix.md; internal/outputlog/wait_test.go'],
  'test/test-process-state-detection.js': ['REL-019', 'interactive state detection; original assertion review and migration pending', '../rel019/session.md'],
  'test/test-read-completed-process.js': ['REL-019', 'read output of completed process; Go record fixture covers part, real public tool pending', '../rel019/README.md; internal/outputlog/record_test.go'],
  'test/test-terminate-process-tree.js': ['REL-019/020', 'real multi-level tree, ignored signal, late child and OS cleanup; existing one-child cooperative fixture is not full equivalence', '../rel019/unix.md; internal/outputlog/ptytest/lifecycle_test.go'],
  'test/integration/terminal-output-buffer-leak.js': ['REL-019', 'finite ~600 MB stream, bounded memory, eviction, newest output, responsiveness; synthetic Go cap only, original stress replay pending', '../rel019/README.md; internal/outputlog/record_test.go'],
  'test/fixtures/process-tree.js': ['REL-019/020', 'real tree fixture, direct reuse after review of platform and cleanup semantics', '../rel019/unix.md'],
};
// Source-reviewed scope decisions. This is not a migrated-test pass report.
// Other rows remain conservative candidates; each owning card reads the actual assertion before migration.
const semantic = {
  "test/test-kill-process.js": [
    "REL-019/020",
    "mixed",
    "独立任意 PID kill_process 已退役；保留自有会话无效句柄拒绝、强制终止真实子树且不误报成功，绝不发送组广播。",
    "Unix/Windows"
  ],
  "test/test-node-local-timeout.js": [
    "REL-014",
    "not-applicable",
    "Node 内置虚拟 REPL 与负 PID、脚本级 session timeout 不移植；普通终端等待和超时由 REL-019 承担。",
    "原版 Node"
  ],
  "test/test-image-write-file-append.js": [
    "REL-016",
    "adapt-behavior",
    "复用 PNG 字节夹具；错误追加不能破坏现有二进制或报假成功；不移植图片特殊 handler，显式字节模式按二期合同。",
    "目标 OS"
  ],
  "test/test-svg-text.js": [
    "REL-016/017",
    "mixed",
    "本地 SVG 普通文本读写编辑应保留字节，不按扩展名误解码；URL 与 UI 预览专用断言退役。",
    "目标 OS"
  ],
  "test/test-start-process-filtered-env.js": [
    "REL-020",
    "mixed",
    "Windows OpenSSH -V 与真实用户 ProgramData 恢复，保留合法原生环境；node:local 子例退役，不擅自合成路径。",
    "Windows"
  ],
  "test/test-command-environment.js": [
    "REL-019/020",
    "adapt-behavior",
    "Unix 环境不重写，Windows 原生 ProgramData/PATHEXT 与宿主一致，保持源环境不被修改；不盲目照搬上游修复算法。",
    "Unix/Windows"
  ],
  "test/test-default-shell.js": [
    "REL-019/020",
    "adapt-behavior",
    "检测实际已安装 shell，选择的 shell 真正运行命令；保留真实用户环境，DC 旧配置接口不移植。",
    "Unix/Windows"
  ],
  "test/test-command-check-answers.js": [
    "REL-019/020/021",
    "mixed",
    "保留真实失败原因和合法命令可达性；自建 blocklist 拒绝/解析不确定即拒绝不作为二期预期。按 REL-028/029 执行。",
    "Unix/Windows"
  ],
  "test/test-blocked-commands.js": [
    "REL-014",
    "not-applicable",
    "DC 动态 blockedCommands 与命令文字审查非二期产品合同；真正工具/设备/路径/会话授权仍按穿云合同验证。",
    "原版"
  ],
  "test/test-shell-aware-normalization.js": [
    "REL-019/020",
    "mixed",
    "保留原生 shell 路径及合法命令输入行为，parser-only 测试不证明执行；不移植命令审查词法及阻断机制。",
    "Unix/Windows"
  ],
  "test/test-config-corrupt-concurrency.js": [
    "REL-021",
    "adapt-behavior",
    "多进程恢复只保存一次原损坏内容、已授权目录不丢失或扩大；不复制 DC blockedCommands 或遥测字段。",
    "目标 OS"
  ],
  "test/test-config-corrupt-recovery.js": [
    "REL-021",
    "mixed",
    "启动、修改及 watcher 遇损坏配置时保留授权与可追溯恢复证据；DC clientId、welcome、遥测事件不是二期契约。",
    "目标 OS"
  ],
  "test/test-config-stale-lock-recovery.js": [
    "REL-021",
    "adapt-behavior",
    "异常遗留锁不得永久阻止合法更新；按穿云实际锁/状态机制验证，不引入 DC 锁格式。",
    "目标 OS"
  ],
  "test/test-threadpool-launcher-lifetime.js": [
    "REL-014",
    "not-applicable",
    "Node Windows 线程池重启 launcher 与 VM stub、通道及 PID 复用断言不移植；真实 Device 生命周期另由 REL-022 验证。",
    "原版 Node/Windows"
  ],
  "test/repro/run-repro.js": [
    "REL-031",
    "runner",
    "复用原版隔离 runner；退出 0 只表示脚本预期成立，hazard demo 可能恰好表示复现了缺陷。",
    "开发环境"
  ],
  "test/repro/test-bootstrap-threadpool.js": [
    "REL-016/022",
    "adapt-behavior",
    "四个阻塞读取不得让第五个独立文件操作饥饿；不移植 libuv bootstrap 或线程池数值。",
    "原版可运行平台；Go 目标 OS 按阻塞文件能力"
  ],
  "test/repro/test-config-damaged-start.js": [
    "REL-021/022",
    "adapt-behavior",
    "坏配置不得造成永久启动失败或扩大授权；按穿云自己的配置/身份契约，非 DC remote 配置格式。",
    "macOS/Windows/目标 OS"
  ],
  "test/repro/test-config-lock-frozen-holder.js": [
    "REL-021/022",
    "adapt-behavior",
    "恢复或争抢配置写入不得导致崩溃、旧写覆盖新写；按实际持久化模型，不复制 proper-lockfile。",
    "目标 OS"
  ],
  "test/repro/test-config-old-writer.js": [
    "REL-014",
    "not-applicable",
    "旧 DC 0.2.48 原地写配置并存的兼容逻辑非原生目标；保留通用不损坏新状态的测试，由 REL-021 现有配置合同覆盖。",
    "原版 Windows/macOS"
  ],
  "test/repro/test-dc-tracking-gate.js": [
    "REL-021/022",
    "adapt-behavior",
    "独立轻工具不能等待被阻塞的文件调用；移除 usageTracker 而非迁移其接口。",
    "目标 OS"
  ],
  "test/repro/test-env-threadpool-timing.js": [
    "REL-014",
    "not-applicable",
    "Node/libuv 初始化时机与 UV_THREADPOOL_SIZE 专属断言；Go 不依赖该运行时。",
    "原版 Node/Windows 差异"
  ],
  "test/repro/test-exit-after-fetch.js": [
    "REL-022",
    "adapt-behavior",
    "下载后的正常/异常退出不崩溃且退出码正确；不保留 V8 特定错误或远程服务实现。",
    "Windows 优先；本地 fixture"
  ],
  "test/repro/test-interact-join-stall.js": [
    "REL-019",
    "go-native",
    "大缓冲后小交互不反复连接全量输出；复用分阶段负载和相对响应/CPU 证据，不锁死 JS event-loop 数值。",
    "目标终端 OS，隔离压力"
  ],
  "test/repro/test-offline-update-exit.js": [
    "REL-014",
    "not-applicable",
    "DC Supabase 离线更新脚本非二期契约；穿云自身断线及恢复由 REL-022 验证。",
    "原版 Windows"
  ],
  "test/repro/test-pdf-launch-failure-server.js": [
    "REL-014",
    "not-applicable",
    "Chrome/PDF 专用启动失败退役；通用单次工具失败不杀服务归 REL-021/022。",
    "原版 Chrome"
  ],
  "test/repro/test-process-wait-client-cap.js": [
    "REL-019/021",
    "adapt-behavior",
    "大 timeout 的真实静默进程和交互仍须在已冻结客户端期限内返回，进程可后续读取；保留有效期限合同。",
    "目标终端 OS"
  ],
  "test/repro/test-read-abort-frees-thread.js": [
    "REL-016/021",
    "go-native",
    "取消不能只抛超时而遗留读取占用；本地 SSD 时间仅信息，慢阻塞资源另测，保持真实 OS 限制。",
    "目标 OS，隔离阻塞 fixture"
  ],
  "test/repro/test-release-packages-load-telemetry.js": [
    "REL-014",
    "not-applicable",
    "原 npm/MCPB 遥测模块装包不属于原生发行；真实包独立性由 REL-023。",
    "原版 npm/MCPB"
  ],
  "test/repro/test-search-child-config-lock.js": [
    "REL-018/021",
    "adapt-behavior",
    "搜索启动和配置更新不能互相阻塞/崩溃；不移植遥测配置锁和 Office 子场景。",
    "目标 OS"
  ],
  "test/repro/test-search-memory.js": [
    "REL-018",
    "go-native",
    "匹配上限不能掩盖长行、上下文、积压或大项目内存增长；先复用安全有限负载，超大/危害复现显式压力入口。",
    "目标 OS，隔离压力"
  ],
  "test/repro/test-server-threadpool.js": [
    "REL-021/022",
    "adapt-behavior",
    "阻塞 I/O 不应卡死所有消费者；不移植线程池 16/4 或 Node preload 断言。",
    "目标 OS"
  ],
  "test/repro/test-start-process-timeout-block.js": [
    "REL-019/021",
    "adapt-behavior",
    "静默长进程不拖至客户端超时、会话仍存活并可操作；测试实际超时及状态。",
    "目标终端 OS"
  ],
  "test/repro/test-startup-heavy-imports.js": [
    "REL-022/023",
    "adapt-behavior",
    "保留真实 MCP initialize 冷启动测量，不加载 Office/PDF 重包；原 Node 模块解析数量不适用。",
    "四目标平台，性能基准"
  ],
  "test/repro/test-threadpool-starvation.js": [
    "REL-021/022",
    "adapt-behavior",
    "原脚本成功表示复现饥饿；Go 回归必须证明独立操作仍可服务，不照抄退出码。",
    "目标 OS，隔离阻塞"
  ],
  "test/repro/test-withtimeout-leak.js": [
    "REL-016/021",
    "go-native",
    "原脚本成功表示超时后资源泄漏仍发生；Go 应按实际可取消 I/O 验证容量归还，不复制 hazard 成功条件。",
    "目标 OS，隔离阻塞"
  ],
  "test/test-directory-creation.js": [
    "REL-016",
    "adapt-behavior",
    "真实目录存在且为目录；复用临时树与错误断言，原版 Mac 已跑；Go TestCreateDirectory。",
    "目标 OS"
  ],
  "test/test-list-directory-entries.js": [
    "REL-015/016/020",
    "adapt-behavior",
    "链接目录/文件路径和链接重定向竞态；必须不枚举外部 secret.txt，普通文件列表语义；上游允许链接不自动成为穿云授权。Go TestListDirectory、TestAuthorizedJunction 部分。",
    "Mac 实测；Unix symlink/Windows junction 分开"
  ],
  "test/test-allowed-directories-symlink.js": [
    "REL-015/020",
    "adapt-behavior",
    "授权根自身链接和真实路径、外部目录拒绝；只依真实授予和对象归属，不自动开放任何新路径。",
    "Unix symlink/Windows junction"
  ],
  "test/test-atomic-write.js": [
    "REL-016/017/021",
    "go-native",
    "同步临时文件先于 rename，发布后同步目录（支持时）；验证原件、副作用和错误，不锁死 Node 函数。",
    "目标 OS 按文件系统能力"
  ],
  "test/test-edit-block-range-result.js": [
    "REL-014",
    "not-applicable",
    "DOCX range edit 明确失败且原文件不变；专用 DOCX 模式退役；普通文本失败不写入保留在 REL-017。",
    "原版 Office"
  ],
  "test/test-process-wait-config.js": [
    "REL-019/021",
    "mixed",
    "50s 上限与客户端安全余量、较短等待保持；get_config/set_config 的字段/类型/UI 是退役接口，只迁移有效内部配置校验。",
    "目标终端 OS"
  ],
  "test/test-process-state-detection.js": [
    "REL-019",
    "adapt-behavior",
    "stderr/stdout 两种 prompt 到达顺序、后续输出取消 waiting 状态、三百万行下读取成本及交互负载；现有 Go 内存提示不等于真实终端。",
    "Mac 实测；Unix/Windows 对应 shell fixture"
  ],
  "test/test-search-long-lines.js": [
    "REL-018",
    "go-native",
    "结果匹配数正确，保留内容有界；超大行被跳过仍找到普通匹配，并有明确可见跳过说明；当前 Go 子集需验证。",
    "Mac 实测；隔离压力"
  ],
  "test/test-search-stopped-not-failed.js": [
    "REL-018",
    "adapt-behavior",
    "期限停止状态与真正失败区分，部分权限错误不误判整体失败；内部 timed_out 与公开状态分别断言。",
    "Mac 实测；目标 OS"
  ],
  "test/test-read-completed-process.js": [
    "REL-019",
    "adapt-behavior",
    "自然完成及立即退出后仍读到实际输出、无错误；Go TestReadCompletedOutput 只是内存层。",
    "Mac 实测；目标终端 OS"
  ],
  "test/test-config-editor-controller.js": [
    "REL-014",
    "not-applicable",
    "DC config editor UI、tooltip、刷新按钮已退役；不移植 UI。",
    "原版 UI"
  ],
  "test/test-config-bom.js": [
    "REL-021",
    "adapt-behavior",
    "配置 BOM 解析及不丢用户设置按穿云实际配置格式验证；不是兼容旧 DC 文件要求。",
    "Windows 优先"
  ],
  "test/test-config-damaged.js": [
    "REL-021",
    "adapt-behavior",
    "配置不可用不扩大文件授权；恢复不得静默替换信任边界。",
    "目标 OS"
  ],
  "test/test-config-damaged-reset.js": [
    "REL-021",
    "adapt-behavior",
    "损坏配置保留证据及可恢复字段；不继承 DC 默认授权/补写旧字段策略。",
    "目标 OS"
  ],
  "test/test-config-failures.js": [
    "REL-021",
    "adapt-behavior",
    "不可读、缺失、写失败等不覆盖用户状态、不隐瞒错误；具体恢复以现有穿云合同为准。",
    "目标 OS"
  ],
  "test/test-config-lock-compromised.js": [
    "REL-021",
    "adapt-behavior",
    "失去写入所有权不得崩溃或覆盖后写者；不迁移旧 JS lock。",
    "目标 OS"
  ],
  "test/test-config-mutation-recovery.js": [
    "REL-021",
    "adapt-behavior",
    "恢复并发写入时提交后不重放、错误有归属。",
    "目标 OS"
  ],
  "test/test-config-read-mid-write.js": [
    "REL-014",
    "not-applicable",
    "DC 旧版原地写格式兼容非目标；现有穿云状态原子性仍保留。",
    "原版 Windows/macOS"
  ],
  "test/test-config-recovery.js": [
    "REL-021",
    "adapt-behavior",
    "损坏状态处理和有效字段保全；不照搬 DC salvage 算法或授权默认值。",
    "目标 OS"
  ],
  "test/test-config-temp-homes-removed.js": [
    "REL-031",
    "runner",
    "临时测试 HOME 正常及失败后清理；保留隔离运行器行为。",
    "开发环境"
  ],
  "test/test-config-client-id-cross-process.js": [
    "REL-014",
    "not-applicable",
    "DC 运营 client-id 非穿云身份；现有 MID/设备凭据合同独立验收。",
    "原版"
  ],
  "test/test-config-usage-cross-process.js": [
    "REL-014",
    "not-applicable",
    "DC usageStats 退役，不复刻统计落盘。",
    "原版"
  ],
  "test/test-config-cross-process-clobber.js": [
    "REL-021",
    "adapt-behavior",
    "并发保存不能覆盖已授予或撤销的路径等关键状态；不继承旧 DC 统计逻辑。",
    "目标 OS"
  ],
  "test/test-config-watch-cross-process.js": [
    "REL-021",
    "adapt-behavior",
    "已有状态变更可见且无写回循环；不强制迁移旧 watcher，按实际穿云状态机制验证。",
    "目标 OS"
  ],
  "test/test-nonblocking-config-save.js": [
    "REL-021/022",
    "adapt-behavior",
    "轻量工具不得等待统计/配置写，移除遥测门控；共享负载回归。",
    "目标 OS"
  ],
  "test/test-threadpool-size.js": [
    "REL-014",
    "not-applicable",
    "libuv pool 大小和 Node 再启动专属，Go 无此接口。",
    "原版 Node/Windows"
  ],
  "test/test-threadpool-launcher-identity.js": [
    "REL-014",
    "not-applicable",
    "Node 线程池 launcher 身份特定机制退役；穿云 Device 身份按原合同。",
    "原版 Node"
  ],
  "test/test-usage-stats-partial.js": [
    "REL-014",
    "not-applicable",
    "DC usageStats 统计持久化已退役。",
    "原版"
  ],
  "test/test-server-unhandled-rejection.js": [
    "REL-021/022",
    "adapt-behavior",
    "单次异步工具故障不能无故杀死整个服务及其他会话；Go 保留实际错误传播，不模仿 JS unhandledRejection。",
    "目标 OS"
  ],
  "test/test-startup-imports.js": [
    "REL-022/023",
    "adapt-behavior",
    "冷启动与工具就绪的实际时间，禁止引入退役文档包；不比较 Node import 树。",
    "目标 OS"
  ]
};
const macEdit = new Set(['test/test-edit-block-line-endings.js','test/test-edit-block-occurrences.js','test/test-edit-block-overlapping-matches.js']);
const macCore = new Set(["test/test-read-file-line-breaks.js","test/test-read-file-large-offsets.js","test/test-write-file-line-count.js","test/test-directory-creation.js","test/test-list-directory-entries.js","test/test-search-code-edge-cases.js","test/test-search-hidden.js","test/test-search-long-lines.js","test/test-search-outcome.js","test/test-search-stopped-not-failed.js","test/test-process-exit.js","test/test-process-pagination.js","test/test-process-state-detection.js","test/test-read-completed-process.js"]);

function classify(path, imports, identifiers) {
  const name = basename(path);
  const routes = [];
  const candidate = (owner, mode, reason) => ({owner, mode, reason});
  if (semantic[path]) {
    const [owner, mode, reason, platform] = semantic[path];
    return {...candidate(owner, mode, reason), platform, ...(known[path] ? {evidence: known[path][2]} : {})};
  }
  if (known[path]) {
    const [owner, reason, evidence] = known[path];
    return {...candidate(owner, path.includes('/fixtures/') ? 'fixture' : 'mapped-subset', reason), evidence};
  }
  if (!code.test(path)) return candidate('REL-014', 'support-review', 'non-source asset; preserve reference where a retained test needs it');
  if (/^test\/helpers\//.test(path) || /^test\/fixtures\//.test(path)) {
    return candidate('REL-031 or owning module', 'support-review', 'helper/fixture; reuse only as needed by retained tests; not a standalone pass');
  }
  if (/^(?:run-|ci-|cross-test|coverage-|combined-coverage|check-coverage|map-copied|modified-test)/.test(name) || /^(?:test-(?:ci-|review-|run-ci|run-coverage|runner-|node-test-runner|select-tests|test-lists|skip-reporting|check-coverage|combined-coverage|coverage-areas|cross-test|map-copied|openai-review|claude-review))/.test(name)) {
    return candidate('REL-031', 'upstream-runner-review', 'upstream test/CI infrastructure, not a Device behavior requirement; use existing runner where useful');
  }
  if (/^test\/docker\//.test(path) || /(?:installer|install-script|setup-claude|uninstall-claude|package-ships|root-mcpb-manifest|release-alpha-promotion|offline-update|device-rollouts|ripgrep-install-folders|remote-launchers)/.test(name)) {
    return candidate('REL-023', 'non-equivalent-review', 'DC installer/package/remote rollout is not the native Device installer; extract only transferable packaging/failure behavior');
  }
  if (/(?:^test-(?:mqtt-|remote-)|^mqtt-enrollment|^remote-launchers|remote-device|remote-report|remote-supabase|threadpool-remote-dispatch)/.test(name)) {
    return candidate('REL-022', 'non-equivalent-review', 'upstream remote service is retired; do not port its protocol; consider transferable lifecycle regression only');
  }
  if (/(?:telemetry|track-installation|tracking|^test-ab-test|feature-flags|^test-redact)/.test(name)) {
    return candidate('REL-014', 'exclude-candidate', 'upstream telemetry/flags/analytics excluded; inspect for mixed retained privacy or error assertions');
  }
  if (/(?:^test-(?:pdf-|docx-|excel-|markdown-|html-preview|file-preview|widget-|ui-event|welcome-onboarding)|search-office|edit-block-range-result|write-pdf)/.test(name)) {
    return candidate('REL-014', 'exclude-candidate', 'specialized documents/UI out of scope; inspect mixed ordinary byte/file scenarios before exclusion');
  }
  if (/(?:command-check|blocked-command|blocklist|command-paths|command-runuser|command-user-shell|bash-grouped|brace-expansion|cmd-|inline-shells|posix-|powershell-parser|powershell-host|runuser-script|session-blocked|normalization-caller|shell-aware)/.test(name)) {
    return candidate('REL-019/020', 'boundary-review', 'command checker/native shell corpus: do not inherit unauthorized rejections; preserve actual authorization, native syntax and error provenance per REL-028/029');
  }
  if (/(?:allowed-directories|allowed-drive-root|symlink-security|home-directory|temp-dir)/.test(name)) routes.push('REL-015');
  if (/(?:edit-block|fuzzy|atomic-write)/.test(name)) routes.push('REL-017');
  if (/(?:search|ripgrep)/.test(name)) routes.push('REL-018');
  if (/(?:read-file|readfile|read-multiple|write-file|file-info|directory-creation|list-directory|move-file|rename-|line-count|file-handlers|enhanced_read|strip-null|svg-text|utf16|image-write|negative-offset)/.test(name)) routes.push('REL-016');
  if (/(?:process|terminal|repl|prompt-detection|interact-|list-sessions|output-buffer|shell|command-environment|program-|start-process|node-local|withtimeout|spawn-error)/.test(name)) routes.push('REL-019');
  if (/(?:windows|powershell|utf16|signal-process-group|cmd-|posix-)/.test(name)) routes.push('REL-020');
  if (/(?:client-results|conditional-tools|error-sanitization|system-info-path|transport-tool|still-loading-answers)/.test(name)) routes.push('REL-021');
  if (routes.length === 0) {
    for (const spec of imports) {
      if (/\/(?:filesystem|file-handlers|text-file|rename)/.test(spec)) routes.push('REL-016');
      if (/\/(?:edit-search-handlers|edit\.js|fuzzySearchCore)/.test(spec)) routes.push('REL-017');
      if (/\/(?:search-manager|search-handlers|search-answers|ripgrep)/.test(spec)) routes.push('REL-018');
      if (/\/(?:terminal-manager|improved-process-tools|process\.js|terminal-handlers)/.test(spec)) routes.push('REL-019');
    }
  }
  if (routes.length) return candidate([...new Set(routes)].join('/'), path.includes('/repro/') || path.includes('/integration/') ? 'regression-review' : 'migration-review', 'candidate from filename/imports; read original assertions, choose direct fixture or Go-native replay; no execution claim');
  return candidate('REL-014', 'review', 'mixed/unknown or upstream-specific implementation; inspect original source before deciding retain/exclude');
}
for (const entry of entries) {
  if (!code.test(entry.path)) {
    console.log(JSON.stringify({...entry, ...classify(entry.path, [], []), kind: 'asset', review: 'tree-only'}));
    continue;
  }
  const bytes = git('cat-file', 'blob', entry.blob);
  const source = bytes.toString('utf8');
  const sf = ts.createSourceFile(entry.path, source, ts.ScriptTarget.Latest, true, entry.path.endsWith('.ts') ? ts.ScriptKind.TS : ts.ScriptKind.JS);
  const imports = new Set(), assertions = [], testNames = [], identifiers = new Set();
  function line(node) { return sf.getLineAndCharacterOfPosition(node.getStart(sf)).line + 1; }
  function visit(node) {
    if ((ts.isImportDeclaration(node) || ts.isExportDeclaration(node)) && node.moduleSpecifier && ts.isStringLiteralLike(node.moduleSpecifier)) imports.add(node.moduleSpecifier.text);
    if (ts.isCallExpression(node)) {
      const fn = node.expression.getText(sf);
      if ((fn === 'require' || fn === 'import') && node.arguments[0] && ts.isStringLiteralLike(node.arguments[0])) imports.add(node.arguments[0].text);
      if (/^(?:assert(?:\.|$)|expect(?:\.|$)|check(?:$|[A-Z])|verify(?:$|[A-Z])|strictEqual$|deepStrictEqual$|ok$)/.test(fn)) assertions.push({line: line(node), call: fn, label: node.arguments.filter(ts.isStringLiteralLike).map(x => x.text).at(-1)?.slice(0, 200)});
      if (/^(?:test|it|describe|test\.skip|test\.only)$/.test(fn) && node.arguments[0] && ts.isStringLiteralLike(node.arguments[0])) testNames.push({line: line(node), name: node.arguments[0].text.slice(0, 200)});
      if (/^(?:handle[A-Z]|startProcess|readProcessOutput|interactWithProcess|forceTerminate|listSessions|listProcesses|callTool)/.test(fn)) identifiers.add(fn);
    }
    ts.forEachChild(node, visit);
  }
  visit(sf);
  const kind = entry.path.includes('/helpers/') ? 'helper' : entry.path.includes('/fixtures/') ? 'fixture' : entry.path.includes('/repro/') ? 'repro' : entry.path.includes('/integration/') ? 'integration' : entry.path.includes('/docker/') ? 'docker' : /^(?:test[-_.]|test\.js|.*\.test\.js)/.test(basename(entry.path)) ? 'test' : 'runner/support';
  console.log(JSON.stringify({...entry, kind, sha256: createHash('sha256').update(bytes).digest('hex'), ...classify(entry.path, [...imports], [...identifiers]), review: semantic[entry.path] ? 'source-reviewed-scope' : known[entry.path] ? 'mapped-known-subset' : 'static-triage-not-assertion-acceptance', upstreamRun: macEdit.has(entry.path) ? 'macos-edit-results.json: pass' : macCore.has(entry.path) ? 'macos-core-results.json: pass' : 'not run this round', imports: [...imports], calls: [...identifiers], testNames, assertions, parseDiagnostics: sf.parseDiagnostics.length}));
}
