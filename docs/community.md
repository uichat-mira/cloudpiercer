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

已配对设备先用 cloudpiercer status 确认实例。同机并存时，使用解压后的程序并追加 -dir 指向新的绝对路径，后续管理也指定此目录。现有 rc.10 仅首次安装支持 -server，重启已配对服务用 cloudpiercer start。

## 升级和回滚

记录当前摘要、配置和端口。停服后对私有配置与 state 做一致性备份，保留权限。更新 operator.env 的 CP_IMAGE 为新摘要，重复启动命令。验证 /mcp 未携带凭据返回 401、/.well-known/mira-application 返回 404，再用已有账号核对设备与授权。若失败，使用同一目录和项目名切回原兼容摘要。不要覆盖现有状态或恢复已撤销凭据。首次部署可用同一项目的 compose down 停止，保留私有目录。
