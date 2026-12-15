# REL-019 · Unix 进程树与枚举

任务 #13，二期 beta。组织规则 revision 2026-09-16.2。施工基线 174a44a2caa976b7e26b0ca461d2be7f75c71aaf，受测源码 91eba79fb8684f563648007f7ea303ca44766b9b。环境：穿云 pilot、macOS 26.6 (25G72)、arm64、Go 1.27.5；原版 Desktop Commander v0.3.5 d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b，Node 26.13.1。原版 MIT 许可见 ../rel016/LICENSE。

## 实现

沿用原版 src/utils/process-tree.ts 的 Unix 父进程快照、SIGTERM、一秒宽限和 SIGKILL 逻辑。不改变宿主进程组、不广播进程组信号、不新增任意 PID 控制入口。复用系统 ps、os.Process、已有 x/sys 信号名、localsession 和 outputlog。快照中附进程启动时间用于检查已观察身份；宽限期间重新扫描已观察树，保留原来的进程组语义。成功返回前核验已观察后代不再运行；直接子进程由唯一 waiter 回收。枚举复用系统 ps，提供 PID、Command、CPU、Memory，不等同于获得进程控制权。原版信号退出与数字退出码分别保留，用户停止原因独立。

## 证据

- CP_DC_ORACLE=1 CP_DC_CHECKOUT=<pinned-checkout> CP_DC_NODE=<node> go test -race -count=1 -timeout=90s -v ./internal/localprocess ./internal/localsession ./internal/outputlog：通过。
- 同一固定上游 process-tree.js 原样运行在 Go shell 启动路径上。与 Go 原生夹具共同执行三级树、忽略 SIGTERM、SIGTERM 宽限期间新生子进程三组场景。每组均从实际 OS 观察 PID 并确认 macOS 已回收；保持原版进程组。后续加入枚举后，go test -race -count=3 -timeout=90s -v ./internal/localprocess 在同样 oracle 环境重复：两套夹具各三轮，18 组树回收全部通过；原版夹具的停止耗时为普通树约 0.03–0.07 秒，需强制结束约 1.04–1.17 秒。三组原版场景均实际执行，未替换原版脚本。Go 的子进程辅助入口在非夹具运行时标记 skip。
- 信号自然退出、用户终止、原有真实交互/退出后读取/双流 UTF-8/取消，均通过；进程枚举以已启动测试 shell 的 PID、命令、CPU、内存字段断言；取消枚举返回 context.Canceled。未采集主机其他进程的命令到证据。
- go mod verify、go vet ./...、go test -race ./...、go test -race -tags=rel019fixture -count=1 -timeout=90s ./internal/outputlog/ptytest、CGO_ENABLED=0 go build -o /tmp/cp-rel019-cli-verify ./cmd/cloudpiercer：退出码 0。普通全仓测试不运行 opt-in Node 夹具；上文独立日志补齐。

## 边界及剩余

使用原版同类 ps 父链机制，并非 OS 级子树沙箱。首次观察前已脱离/重新托管的进程及最终采样和信号之间的竞态无法保证捕获；启动时间的 ps 精度为秒，不能视为无竞争的内核身份凭据。失败的树扫描会报告错误，不能把根进程退出冒充全树终止。尚需验证失败路径和重试、Linux 新实现（等待该源码的 beta CI）、双流 prompt 时序、输入回显清理、原版输出缓冲合同及通用 PTY 适配。当前未注册 MCP 工具或改变 Device 接线、host grant、dev/prod；Windows/Termux 属 REL-020，整卡未关闭。
