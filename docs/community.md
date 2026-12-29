# 穿云社区版

同一服务端镜像使用本地多用户账号。无需 Mira ID、上游 JWKS 或第三方登录。客户端仍可使用穿云自己的 OAuth 和 PAT。已有官方实例保留原配置，两个实例各自持有账号、授权和设备记录。

## 首次部署

从仓库根目录运行。Linux AMD64 主机需要 Bash、OpenSSL 1.1.1 或更新版本、Docker Compose 和独立的非 root 服务账号。将 IMAGE_DIGEST 设置为 [已验证镜像的完整引用](server-image.md)，替换示例域名。配置目录须位于仓库外，父目录由服务账号独占。

    base="$HOME/cloudpiercer-ce"
    bash scripts/init-community.sh ce.example.org "$base" "$IMAGE_DIGEST"

脚本只接受新目录。它在目录下生成 operator.env、私有 config/ 和根私钥 root.key。将 root.key 移至离线介质，妥善备份。仅 config/ 挂入容器。设备传输证书绑定指定域名，服务端证书有效期 825 天，中间 CA 有效期 1825 天。到期前用原信任根续签，勿重新初始化。

    docker compose -p cloudpiercer-ce --env-file "$base/operator.env" -f deploy/compose.yml up -d

HTTPS 反代保留 Host，指向 127.0.0.1:18444，支持 /device 的 WebSocket 升级及 /mcp 流式响应。公网入口使用受信任的 HTTPS 证书。设备反向通道默认使用 127.0.0.1:18443。多实例需使用独立项目名和目录，并在 operator.env 设置不同的 CP_WORK_PORT 与 CP_HTTP_PORT。

访问 /owner，在服务器私下读取 config/state/owner/owner-bootstrap 并初始化管理员。进入用户管理创建个人账号，默认关闭公开注册。普通用户从 /pair/verify 登录，在设置中修改密码。管理员可禁用、恢复和重置密码。重置后重新登录并重新授权客户端。

## 设备安装

从实例的 /download 或 /connect 复制命令。Unix 使用 curl -fsSL https://ce.example.org/install.sh | sh，Windows PowerShell 使用 irm https://ce.example.org/install.ps1 | iex。请替换域名。脚本从发布页下载并校验原生包，首次登录携带实例地址。手动解压时使用 ./cloudpiercer login -server https://ce.example.org。

已配对设备先用 cloudpiercer status 确认实例。同机并存时，使用解压后的程序并追加 -dir 指向新的绝对路径，后续管理也指定此目录。从 rc.11 起，已配对设备再次执行 login 时可指定原实例的 -server 地址。若地址与已有配对不一致，客户端会拒绝切换。启动已配对服务用 cloudpiercer start。

Android ARM64 设备可在 Termux 中运行本实例的安装命令。选 1 或直接回车，前台连接期间保留终端，按 Ctrl+C 断开。若已配对但 sv 无法执行，再次运行同一命令选 1 即可恢复原身份与授权。旧版程序会保留，下次连接仍可运行安装命令。选 2 依赖 termux-services。

## 升级和回滚

记录当前摘要、配置和端口。停服后对私有配置与 state 做一致性备份，保留权限。更新 operator.env 的 CP_IMAGE 为新摘要，重复启动命令。验证 /mcp 未携带凭据返回 401、/.well-known/mira-application 返回 404，再用已有账号核对设备与授权。若失败，使用同一目录和项目名切回原兼容摘要。不要覆盖现有状态或恢复已撤销凭据。首次部署可用同一项目的 compose down 停止，保留私有目录。

## 托管示范实例的发布

官方 deploy.yml 和社区 deploy-ce.yml 分别监听 prod 和手动触发，按同一个提交读取唯一成功的 dev push 产物。保留已验证的原提交，禁止重新构建或传入自选镜像。CI 引用产物保留 30 天，缺失或有歧义时停止部署。官方 workflow 只接受 prod。社区环境 community 使用 TX_DEPLOY 凭据、单独的发布锁和固定主机指纹。只有手动选择当前 dev 分支时才允许在腾讯云提前验收候选。

    gh workflow run deploy-ce.yml --ref dev

腾讯云保留已有的用户级 cloudpiercer-ce.service。执行器按摘要拉取 Linux AMD64 镜像，核对提交标签，提取 /cloudpiercer 并经固定主机密钥的 SSH 发送。主机以 miraops 校验文件，按镜像摘要存放 releases 目录。服务仍使用原有 instance，Caddy 入口与账号目录均不变。官方版使用同一镜像的 Compose 部署。

每次切换先保存旧单元及程序校验值，停服后备份并比对 instance。候选必须通过运行路径、HTTPS、本地登录入口、MCP 未授权响应、MID 入口关闭及安装脚本检查。失败时恢复旧单元和旧程序，保留当前账号与授权状态。外网复核在主机事务提交后运行，若仅外部网络检查失败，先检查网络和主机状态，勿盲目回滚。不得把 HTTP 401 当作授权工具调用通过。

人工恢复时在 miraops 的 ~/cloudpiercer-ce 目录中选择本次日志记录的 backups/release.*，先校验 sha256sum -c "$backup/previous.sha256"。确认旧版能读取当前数据后停服，恢复 previous.service 至 ~/.config/systemd/user/cloudpiercer-ce.service，依次运行 systemctl --user daemon-reload 和 systemctl --user start cloudpiercer-ce，复核运行版本及 HTTPS。instance.tar 含私密数据，仅用于灾难恢复，不自动回灌。保留最近可恢复版本和私有备份，定期检查磁盘。
