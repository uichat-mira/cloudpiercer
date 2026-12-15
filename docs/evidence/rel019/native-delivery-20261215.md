# REL-019 · Unix 终端收尾验证

任务 #13，beta，组织规则 2026-09-16.2。基线 f2b1b45b25cd5892d380d785b44ebc3d974f0b88；源码 ebc7702426556d8e1cb34ed7b10e67f40e15ba6c。穿云 pilot/macOS arm64/Go 1.27.5；固定 DC v0.3.5 d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b、Node 26.13.1。遵循维护者裁决 #13 comment-7729718746，不引入磁盘缓存。

## 收尾实现

- creack/pty v1.1.24 接入通用宿主启动路径（显式选择 PTY），默认普通管道仍与原版 DC 一致；PTY 输入输出分别持有描述符，native poll 处理 EOF/EIO；使用同一 localsession Owner 和 outputlog。
- 删除本地 8 活跃会话/5 分钟期限，沿用原版最近100完成会话的淘汰规则；仍为内存 deque 紧凑块。原有测试中的本地限制断言按原版行为替换，保留并加强真实并发、释放、等待、失效及归属检查。
- 宿主 Sessions 绑定本代原生进程句柄，提供 Launch、ReadOutput、Interact、ForceTerminate、List，以及独立 ListProcesses；不接受任意 PID 终止。启动等待上限50s、初始输出2Mi UTF-16单元/超限回缩1Mi；读超时返回普通页、交互50Mi字符尾及回复行数限制不截断历史。临时响应使用同一 deque 库，不建立第二套持久日志。
- 同时发生的终止合并；若终止失败而进程仍存活，保留会话和 I/O，下次终止重新尝试。原生正常退出立即记录 exit 状态，继承管道的迟到输出继续保留至 EOF；撤销 owner/显式终止仍保留原本的有界清理。无新外部依赖。

## Mac 实际证据

- 真实通用PTY：输入、三路TTY、37x91窗口、中文回显、退出码7、主动终止各5轮race通过（native-pty 日志）；既有真实PTY夹具全部通过。
- 24个活跃记录、超过24小时完成输出（虚拟时钟）、100个完成后按完成次序淘汰，旧游标、并发隔离；真实两个shell的PID枚举、独立终止、完成后读取、限时等待不杀进程，读等待超时返回空页和交互行截断保留历史。新宿主接口测试重复5轮race通过。
- 注入第一次树扫描/信号失败的错误（仅失败调用替身，其余真实进程），继续输入输出，然后真实二次终止并回收。3轮race通过。原版 process-exit.js 的 late-writer 真实夹具，OS退出后超过原来2秒的窗口才触发写入，仍然可读。
- 启用原版夹具和重负载：300万行完整保留；75万行流式回复完整；原版 8Mi x72 ASCII 压力（576MiB）实际进程输出，49MiB保留，527行淘汰，结束标记及快照有效，首次非race采样最大停顿约2ms。此为本地调度采样，不是整机RSS或MCP延迟；不将Go调度与JS event loop等同。
- 未修改原版实际脚本 test-list-sessions.js、test-process-pagination.js、test-process-wait-config.js、test-terminate-process-tree.js、integration/terminal-output-buffer-leak.js 在隔离test home下均exit 0；原版压力576MiB/49MiB，event loop采样3ms。原版 wait-config 中 node:local 与配置管理用例只属原版参照；二期不引入Node运行时。
- 最终源码 go mod verify、go vet ./...、go test -race ./...、固定DC夹具的localprocess race、既有真实PTY fixture、CGO_ENABLED=0 CLI build 全exit 0。重负载在宿主接口包装前的同一核心实现运行；最终接口另外有5轮race回归。

## 接线及边界

本卡交付宿主侧六项核心行为，不代表已注册正式MCP工具或已切换Device。冻结schema及公开结果首行/文本映射、host grant、消费者/世代、传输链路的真实MCP验收归REL-021；Windows ConPTY/Termux归REL-020。原版JS虚拟node:local不在原生Go路径内，不恢复Node运行时；初始输出的分块采样、Unicode标量边界与原版JS逐data事件有细微差异，未声称逐字节时序等价。Unix父链发现前已脱离进程的原版限制保留。实际超大交互输出超过50Mi的逐字符上游差分未全量执行；已执行独立尾部边界单测、真实75万行交互、576Mi输出压力。磁盘混合存储仅记录为优化候选。Linux本提交CI需按实际运行核对。
